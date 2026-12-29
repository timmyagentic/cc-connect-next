import assert from "node:assert/strict";
import { after, afterEach, before, beforeEach, test } from "node:test";
import { readFileSync } from "node:fs";

import worker from "../../feedback-relay/src/compat.js";
import {reportHash, submitReport} from "../../feedback-relay/src/diagnostic.js";

let originalFetch;
let calls;
let privateKeyPEM;
let publicKey;

function base64URLJSON(value) {
  return JSON.parse(Buffer.from(value, "base64url").toString("utf8"));
}

before(async () => {
  const pair = await crypto.subtle.generateKey(
    {
      name: "RSASSA-PKCS1-v1_5",
      modulusLength: 2048,
      publicExponent: new Uint8Array([1, 0, 1]),
      hash: "SHA-256",
    },
    true,
    ["sign", "verify"],
  );
  publicKey = pair.publicKey;
  const bytes = Buffer.from(await crypto.subtle.exportKey("pkcs8", pair.privateKey));
  privateKeyPEM = [
    "-----BEGIN PRIVATE KEY-----",
    ...bytes.toString("base64").match(/.{1,64}/g),
    "-----END PRIVATE KEY-----",
  ].join("\n");
});

after(() => {
  privateKeyPEM = undefined;
  publicKey = undefined;
});

function relayEnv() {
  const records = new Map();
  return {
    GITHUB_APP_ID: "123",
    GITHUB_APP_INSTALLATION_ID: "456",
    GITHUB_APP_PRIVATE_KEY: privateKeyPEM,
    GITHUB_REPO: "timmyagentic/cc-connect-next",
    GITHUB_LABEL: "user-feedback",
    RATE_LIMITER: {async limit() { return {success: true}; }},
    FEEDBACK_REPORTS: {getByName(name) {
      return {async submit(value, token) {
        const store = {
          async get() { return records.get(name); },
          async put(record) { records.set(name, structuredClone(record)); },
        };
        return submitReport(store, value, (path, init) => fetch(`https://api.github.com${path}`, {
          ...init, headers: {...init?.headers, authorization: `Bearer ${token}`}, redirect: "manual",
        }), "timmyagentic/cc-connect-next", "user-feedback", await reportHash(value));
      }};
    }},
  };
}

beforeEach(() => {
  originalFetch = globalThis.fetch;
  calls = [];
  globalThis.fetch = async (url, init = {}) => {
    calls.push({url: String(url), init});
    if (String(url).endsWith("/app/installations/456/access_tokens")) {
      return Response.json({
        token: "ghs_123_test_installation_token",
        expires_at: new Date(Date.now() + 60 * 60 * 1000).toISOString(),
      });
    }
    if (String(url).includes("/search/issues")) {
      return Response.json({items: []});
    }
    return Response.json({html_url: "https://github.com/timmyagentic/cc-connect-next/issues/7"});
  };
});

afterEach(() => {
  globalThis.fetch = originalFetch;
});

test("legacy schema-1 clients are translated before the strict Foundation relay", async () => {
  const response = await worker.fetch(new Request("https://relay.example/v1/feedback", {
    method: "POST",
    headers: {"content-type": "application/json"},
    body: JSON.stringify({
      schema: 1,
      install_id: "legacy-install-identifier",
      version: "v0.2.0",
      os: "darwin",
      arch: "arm64",
      agent: "codex",
      title: "Legacy startup failure",
      body: "The old client explicitly submitted this redacted report.",
    }),
  }), relayEnv());

  assert.equal(response.status, 200);
  const issueRequest = calls.find((call) => call.url.endsWith("/repos/timmyagentic/cc-connect-next/issues"));
  assert.ok(issueRequest, "translated request did not reach the configured repository");
  assert.equal(issueRequest.init.headers.authorization, "Bearer ghs_123_test_installation_token");
  const issue = JSON.parse(issueRequest.init.body);
  assert.match(issue.title, /Legacy startup failure/);
  assert.doesNotMatch(issue.body, /legacy-install-identifier/);
});

test("mints a repository-scoped GitHub App installation token with a valid RS256 JWT", async () => {
  const response = await worker.fetch(new Request("https://relay.example/v1/feedback", {
    method: "POST",
    headers: {"content-type": "application/json"},
    body: JSON.stringify({
      schema: 1,
      user_approved: true,
      environment: {product: "cc-connect-next", version: "v0.3.0", agent: "codex"},
      description: "GitHub App authentication",
    }),
  }), relayEnv());
  assert.equal(response.status, 200);

  const tokenRequest = calls.find((call) => call.url.endsWith("/app/installations/456/access_tokens"));
  assert.ok(tokenRequest, "installation token endpoint was not called");
  assert.equal(tokenRequest.init.method, "POST");
  const tokenBody = JSON.parse(tokenRequest.init.body);
  assert.deepEqual(tokenBody, {
    repositories: ["cc-connect-next"],
    permissions: {issues: "write"},
  });

  const jwt = tokenRequest.init.headers.authorization.replace(/^Bearer /, "");
  const [encodedHeader, encodedPayload, encodedSignature] = jwt.split(".");
  assert.deepEqual(base64URLJSON(encodedHeader), {alg: "RS256", typ: "JWT"});
  const payload = base64URLJSON(encodedPayload);
  assert.equal(payload.iss, "123");
  assert.equal(payload.exp - payload.iat, 600);
  assert.ok(payload.iat <= Math.floor(Date.now() / 1000));
  assert.ok(payload.exp <= Math.floor(Date.now() / 1000) + 10 * 60);
  assert.equal(
    await crypto.subtle.verify(
      "RSASSA-PKCS1-v1_5",
      publicKey,
      Buffer.from(encodedSignature, "base64url"),
      new TextEncoder().encode(`${encodedHeader}.${encodedPayload}`),
    ),
    true,
  );
});

test("structured clients pass through unchanged", async () => {
  const response = await worker.fetch(new Request("https://relay.example/v1/feedback", {
    method: "POST",
    headers: {"content-type": "application/json"},
    body: JSON.stringify({
      schema: 1,
      user_approved: true,
      environment: {product: "cc-connect-next", version: "v0.3.0", agent: "codex"},
      description: "Structured report",
    }),
  }), relayEnv());
  assert.equal(response.status, 200);
});

test("invalid UTF-8 fails before token minting or report delivery", async () => {
  const prefix = Buffer.from('{"schema":1,"user_approved":true,"environment":{"product":"cc-connect-next"},"description":"');
  const body = Buffer.concat([prefix, Buffer.from([0xff]), Buffer.from('"}')]);
  const response = await worker.fetch(new Request("https://relay.example/v1/feedback", {
    method: "POST", headers: {"content-type": "application/json"}, body,
  }), relayEnv());
  assert.equal(response.status, 400);
  assert.equal(calls.length, 0, "invalid encoding reached GitHub authentication");
});

test("GitHub App token minting cannot redirect the signed JWT", async () => {
  const response = await worker.fetch(new Request("https://relay.example/v1/feedback", {
    method: "POST", headers: {"content-type": "application/json"},
    body: JSON.stringify({
      schema: 1, user_approved: true, environment: {product: "cc-connect-next"},
      description: "Bounded report",
    }),
  }), relayEnv());
  assert.equal(response.status, 200);
  const request = calls.find((call) => call.url.includes("/access_tokens"));
  assert.ok(request);
  assert.equal(new Request(request.url, request.init).redirect, "manual");
});

test("legacy compatibility remains bounded and rejects expanded client control", async () => {
  const attacker = await worker.fetch(new Request("https://relay.example/v1/feedback", {
    method: "POST",
    headers: {"content-type": "application/json"},
    body: JSON.stringify({
      schema: 1,
      title: "Client title",
      body: "Client body",
      repo: "attacker/repository",
    }),
  }), relayEnv());
  assert.equal(attacker.status, 400);

  const oversized = await worker.fetch(new Request("https://relay.example/v1/feedback", {
    method: "POST",
    headers: {"content-type": "application/json"},
    body: "x".repeat(100 * 1024),
  }), relayEnv());
  assert.equal(oversized.status, 413);
  assert.equal(calls.filter((call) => call.url.includes("/access_tokens")).length, 0);
});

test("rate limits before minting an installation token", async () => {
  const env = relayEnv();
  env.RATE_LIMITER = {async limit() { return {success: false}; }};
  const response = await worker.fetch(new Request("https://relay.example/v1/feedback", {
    method: "POST",
    headers: {"content-type": "application/json", "cf-connecting-ip": "192.0.2.1"},
    body: JSON.stringify({
      schema: 1,
      user_approved: true,
      environment: {product: "cc-connect-next"},
      description: "Should be rate limited",
    }),
  }), env);
  assert.equal(response.status, 429);
  assert.equal(calls.length, 0);
});

test("maps GitHub App authentication failure to a bounded response without leaking credentials", async () => {
  const logs = [];
  const originalConsoleError = console.error;
  console.error = (value) => logs.push(JSON.parse(value));
  globalThis.fetch = async (url) => {
    calls.push({url: String(url)});
    return new Response("private upstream detail", {status: 401});
  };
  try {
    const response = await worker.fetch(new Request("https://relay.example/v1/feedback", {
      method: "POST",
      headers: {"content-type": "application/json"},
      body: JSON.stringify({
        schema: 1,
        user_approved: true,
        environment: {product: "cc-connect-next"},
        description: "Auth failure",
      }),
    }), relayEnv());
    assert.equal(response.status, 502);
    assert.deepEqual(await response.json(), {error: "github app authentication failed"});
    assert.equal(JSON.stringify(logs).includes("private upstream detail"), false);
    assert.equal(JSON.stringify(logs).includes(privateKeyPEM), false);
  } finally {
    console.error = originalConsoleError;
  }
});

test("rejects missing App configuration and malformed successful token responses", async () => {
  const originalConsoleError = console.error;
  console.error = () => {};
  try {
    const missing = relayEnv();
    delete missing.GITHUB_APP_ID;
    const missingResponse = await worker.fetch(new Request("https://relay.example/v1/feedback", {
      method: "POST",
      headers: {"content-type": "application/json"},
      body: JSON.stringify({
        schema: 1,
        user_approved: true,
        environment: {product: "cc-connect-next"},
        description: "Missing configuration",
      }),
    }), missing);
    assert.equal(missingResponse.status, 500);
    assert.equal(calls.length, 0);

    globalThis.fetch = async (url) => {
      calls.push({url: String(url)});
      return Response.json({token: "", expires_at: new Date(Date.now() + 60 * 60 * 1000).toISOString()});
    };
    const malformedResponse = await worker.fetch(new Request("https://relay.example/v1/feedback", {
      method: "POST",
      headers: {"content-type": "application/json"},
      body: JSON.stringify({
        schema: 1,
        user_approved: true,
        environment: {product: "cc-connect-next"},
        description: "Malformed token response",
      }),
    }), relayEnv());
    assert.equal(malformedResponse.status, 502);
    assert.deepEqual(await malformedResponse.json(), {error: "github app authentication failed"});
    assert.equal(calls.some((call) => call.url.includes("/search/issues")), false);
  } finally {
    console.error = originalConsoleError;
  }
});

function diagnosticRequest(value) {
  return new Request("https://relay.example/v2/feedback", {
    method: "POST", headers: {"content-type": "application/json", "cf-connecting-ip": "192.0.2.7"}, body: JSON.stringify(value),
  });
}

test("v2 approval and rate checks precede App authentication and durable dispatch", async () => {
  const value = {schema: 2, user_approved: true, report_id: "1234567890abcdef1234567890abcdef", environment: {product: "cc-connect-next"}, description: "owned report"};
  const env = relayEnv();
  let limits = 0;
  env.RATE_LIMITER = {async limit({key}) { assert.equal(key, "ip:192.0.2.7"); limits++; return {success: false}; }};
  assert.equal((await worker.fetch(diagnosticRequest({...value, user_approved: false}), env)).status, 400);
  assert.equal((await worker.fetch(diagnosticRequest({...value, body: "untrusted content"}), env)).status, 400);
  assert.equal(limits, 0);
  assert.equal((await worker.fetch(diagnosticRequest(value), env)).status, 429);
  assert.equal(limits, 1);
  assert.equal(calls.length, 0);
});

test("the long-turn CUJ approved payload reaches the GitHub issue intact and retries once per report", {skip: !process.env.CCN_FEEDBACK_CUJ_PAYLOAD}, async () => {
  const payload = JSON.parse(readFileSync(process.env.CCN_FEEDBACK_CUJ_PAYLOAD, "utf8"));
  assert.equal(payload.schema, 2);
  assert.equal(payload.user_approved, true);
  assert.equal(payload.environment.version, "v0.0.0-feedback-test");
  assert.equal(payload.diagnostic.request, "Find why the overnight export never finishes");
  assert.ok(Date.parse(payload.diagnostic.occurred_at) - Date.parse(payload.diagnostic.started_at) >= 2 * 60 * 60 * 1000);
  const env = relayEnv();
  let limits = 0;
  env.RATE_LIMITER = {async limit() { limits++; return {success: true}; }};
  const first = await worker.fetch(diagnosticRequest(payload), env);
  assert.equal(first.status, 200, await first.clone().text());
  const repeated = await worker.fetch(diagnosticRequest(payload), env);
  assert.equal(repeated.status, 200);
  assert.equal((await repeated.json()).deduplicated, true);
  assert.equal(limits, 2, "the host and Foundation double-charged a single request");
  const issueRequests = calls.filter(call => call.url.endsWith("/repos/timmyagentic/cc-connect-next/issues"));
  assert.equal(issueRequests.length, 1);
  const issue = JSON.parse(issueRequests[0].init.body);
  assert.ok(issue.title.startsWith("[feedback] codex-on-lark: "));
  assert.ok(issue.body.includes("- Product: codex-on-lark\n"));
  for (const text of ["Original request", payload.diagnostic.request, "max_turn_time", '"phase": "agent_error"', payload.environment.version, payload.report_id]) {
    assert.ok(issue.body.includes(text), `missing diagnostic content: ${text}`);
  }
  assert.doesNotMatch(issue.body, /INJECTED_CONTEXT_MUST_STAY_PRIVATE|test:alice/);
  assert.equal((await worker.fetch(diagnosticRequest({...payload, description: "mutated approval"}), env)).status, 409);
  assert.equal(calls.filter(call => call.url.endsWith("/repos/timmyagentic/cc-connect-next/issues")).length, 1);
});
