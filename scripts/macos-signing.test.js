"use strict";

const assert = require("node:assert/strict");
const { execFileSync, spawnSync } = require("node:child_process");
const crypto = require("node:crypto");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");
const { tag } = require("./check-release-version.js").readReleaseVersion();

test("npm installs the exact signed release bytes without changing identity", {
  skip: process.platform !== "darwin" || !process.env.CCN_TEST_MACOS_RELEASE_DIR,
}, (t) => {
  const { verifyMacOSBinary } = require("./macos-signing.js");
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "ccn-npm-signed-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const arch = process.arch === "arm64" ? "arm64" : "amd64";
  const binaryName = `codex-on-lark-${tag}-darwin-${arch}`;
  const dist = path.resolve(process.env.CCN_TEST_MACOS_RELEASE_DIR);
  const packageDir = path.join(root, "package");
  fs.mkdirSync(packageDir);
  for (const file of ["install.js", "package.json"]) {
    fs.copyFileSync(path.join(__dirname, "..", "npm", file), path.join(packageDir, file));
  }
  // Replace only the external HTTP boundary; run the shipped installer unchanged.
  const preload = path.join(root, "local-downloads.cjs");
  fs.writeFileSync(preload, `
    const fs = require("node:fs"), path = require("node:path");
    const { Readable } = require("node:stream"), { EventEmitter } = require("node:events");
    require("node:https").get = (url, options, callback) => {
      const name = path.basename(new URL(url).pathname);
      if (!["checksums.txt", ${JSON.stringify(binaryName + ".tar.gz")}].includes(name)) throw Error("Unexpected fixture URL");
      const response = Readable.from([fs.readFileSync(path.join(${JSON.stringify(dist)}, name))]);
      response.statusCode = 200; response.headers = {};
      setImmediate(() => callback(response));
      return new EventEmitter();
    };
  `);
  execFileSync(process.execPath, ["--require", preload, path.join(packageDir, "install.js")], { stdio: "pipe" });
  const installed = path.join(packageDir, "bin", "codex-on-lark");
  assert.deepEqual(fs.readFileSync(installed), fs.readFileSync(path.join(dist, binaryName)));
  verifyMacOSBinary(installed);
});

test("Issue166 release signing refuses missing and ad hoc identities", () => {
  for (const identity of ["", "-"]) {
    const result = spawnSync(process.execPath, [path.join(__dirname, "sign-macos-release.js")], {
      encoding: "utf8", env: { ...process.env, MACOS_SIGN_IDENTITY: identity },
    });
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /Developer ID Application/);
  }
});

test("Issue166 isolated keychain discovers its identity and restores the search list on every exit", (t) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "ccn-keychain-test-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const bin = path.join(root, "tools");
  fs.mkdirSync(bin);
  fs.writeFileSync(path.join(bin, "uname"), "#!/bin/sh\necho Darwin\n", { mode: 0o755 });
  const fingerprint = "1234567890ABCDEF1234567890ABCDEF12345678";
  fs.writeFileSync(path.join(bin, "security"), `#!${process.execPath}
    const fs = require("node:fs"), path = require("node:path");
    const args = process.argv.slice(2), command = args[0];
    const state = JSON.parse(fs.readFileSync(process.env.CCN_TEST_KEYCHAIN_STATE, "utf8"));
    fs.appendFileSync(process.env.CCN_TEST_SECURITY_LOG, command + "\\n");
    if (command === "list-keychains") {
      const index = args.indexOf("-s");
      if (index < 0) process.stdout.write(state.search.map(p => "    " + JSON.stringify(p)).join("\\n") + "\\n");
      else state.search = args.slice(index + 1);
    }
    if (command === "import") {
      if (args[1].endsWith("certificate.p12") && process.env.CCN_TEST_SCENARIO === "import-failure") process.exit(1);
      if (args[1].endsWith("DeveloperIDG2CA.cer")) state.intermediate = true;
    }
    if (command === "find-identity") {
      if (process.env.CCN_TEST_SCENARIO !== "missing-identity" && state.intermediate && state.search.includes(process.env.MACOS_SIGN_KEYCHAIN)) {
        process.stdout.write('  1) ${fingerprint} "Developer ID Application: Fixture (4356B4HF9R)"\\n     1 valid identities found\\n');
      } else process.stdout.write("     0 valid identities found\\n");
    }
    fs.writeFileSync(process.env.CCN_TEST_KEYCHAIN_STATE, JSON.stringify(state));
  `, { mode: 0o755 });
  fs.writeFileSync(path.join(bin, "codesign"), `#!${process.execPath}
    const fs = require("node:fs");
    const state = JSON.parse(fs.readFileSync(process.env.CCN_TEST_KEYCHAIN_STATE, "utf8"));
    fs.appendFileSync(process.env.CCN_TEST_SECURITY_LOG, "codesign-probe\\n");
    if (!state.intermediate || !state.search.includes(process.env.MACOS_SIGN_KEYCHAIN) || process.env.MACOS_SIGN_IDENTITY !== "${fingerprint}") process.exit(1);
  `, { mode: 0o755 });
  for (const scenario of ["success", "import-failure", "missing-identity", "child-failure", "empty-search-list"]) {
    const log = path.join(root, `security-${scenario}.log`);
    const stateFile = path.join(root, `state-${scenario}.json`);
    const marker = path.join(root, `child-${scenario}`);
    const original = scenario === "empty-search-list" ? [] : ["/tmp/Existing Keychain.keychain-db", '/tmp/Keychain "quotes".keychain-db'];
    fs.writeFileSync(stateFile, JSON.stringify({ search: original, intermediate: false }));
    const env = { ...process.env, PATH: `${bin}${path.delimiter}${process.env.PATH}`, RUNNER_TEMP: root,
      CCN_TEST_SECURITY_LOG: log, CCN_TEST_KEYCHAIN_STATE: stateFile, CCN_TEST_SCENARIO: scenario,
      MACOS_CERTIFICATE_P12_BASE64: Buffer.from("fixture certificate").toString("base64"),
      MACOS_CERTIFICATE_PASSWORD: "fixture password", MACOS_SIGN_IDENTITY: "Developer ID Application" };
    const command = `
      if (process.env.MACOS_CERTIFICATE_P12_BASE64 || process.env.MACOS_CERTIFICATE_PASSWORD) process.exit(2);
      if (!process.env.MACOS_SIGN_KEYCHAIN || process.env.MACOS_SIGN_IDENTITY !== "${fingerprint}") process.exit(3);
      require("node:fs").writeFileSync(${JSON.stringify(marker)}, "started");
      if (process.env.CCN_TEST_SCENARIO === "child-failure") process.exit(17);
    `;
    const result = spawnSync("bash", [path.join(__dirname, "with-macos-signing-keychain.sh"), process.execPath, "-e", command], { env, encoding: "utf8" });
    const expected = scenario === "child-failure" ? 17 : ["import-failure", "missing-identity"].includes(scenario) ? 1 : 0;
    assert.equal(result.status, expected, `${scenario}: ${result.stderr}`);
    assert.match(fs.readFileSync(log, "utf8"), /delete-keychain/);
    assert.deepEqual(JSON.parse(fs.readFileSync(stateFile, "utf8")).search, original, scenario);
    const shouldStart = ["success", "child-failure", "empty-search-list"].includes(scenario);
    assert.equal(fs.existsSync(marker), shouldStart, "unusable signing identities must fail before builds");
    if (shouldStart) assert.match(fs.readFileSync(log, "utf8"), /codesign-probe/);
    assert.deepEqual(fs.readdirSync(root).filter((name) => name.startsWith("ccn-signing.")), []);
    assert.doesNotMatch(result.stdout + result.stderr, /fixture certificate|fixture password/);
  }
});

test("Developer ID builds preserve identity and reject tampering", {
  skip: process.platform !== "darwin" || !process.env.CCN_TEST_MACOS_SIGN_IDENTITY,
}, (t) => {
  const { identifier, codesign, verifyMacOSBinary, verifyCompatibleMacOSBinaries } = require("./macos-signing.js");
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "ccn-signed-builds-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const binaries = ["A", "B"].map((version) => {
    const binary = path.join(root, version);
    const plist = path.join(root, "Info.plist");
    fs.writeFileSync(plist, `<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>${identifier}</string></dict></plist>`);
    execFileSync("cc", ["-x", "c", "-o", binary, `-Wl,-sectcreate,__TEXT,__info_plist,${plist}`, "-"], {
      input: `#include <stdio.h>\nint main(void) { puts("version ${version}"); return 0; }\n`,
      stdio: ["pipe", "pipe", "pipe"],
    });
    codesign(["--force", "--sign", process.env.CCN_TEST_MACOS_SIGN_IDENTITY, "--identifier", identifier, "--timestamp", "--options", "runtime", "--entitlements", path.join(__dirname, "lark-entitlements.plist"), binary]);
    return binary;
  });
  const [a, b] = verifyCompatibleMacOSBinaries(...binaries);
  assert.notEqual(a.cdhash, b.cdhash, "the test must cover different executable code hashes");
  assert.equal(execFileSync(binaries[0], { encoding: "utf8" }).trim(), "version A");
  assert.equal(execFileSync(binaries[1], { encoding: "utf8" }).trim(), "version B");
  // A rename (as used by installers) preserves the signed bytes and identity.
  const installed = path.join(root, "codex-on-lark");
  fs.renameSync(binaries[1], installed);
  verifyCompatibleMacOSBinaries(binaries[0], installed);
  const bytes = fs.readFileSync(installed);
  bytes[4096] ^= 1;
  fs.writeFileSync(installed, bytes);
  assert.throws(() => verifyMacOSBinary(installed), /signature/);
});

test("Issue166 release gate rejects checksum-valid ad hoc macOS archives", {
  skip: process.platform !== "darwin",
}, (t) => {
  const dist = fs.mkdtempSync(path.join(os.tmpdir(), "ccn-issue166-"));
  t.after(() => fs.rmSync(dist, { recursive: true, force: true }));
  const manifest = [];
  for (const name of ["codex-on-lark", "cc-connect-next"]) for (const platform of ["linux", "darwin", "windows"]) {
    for (const arch of ["amd64", "arm64"]) {
      const binary = `${name}-${tag}-${platform}-${arch}${platform === "windows" ? ".exe" : ""}`;
      const binaryPath = path.join(dist, binary);
      if (platform === "darwin") {
        fs.copyFileSync("/usr/bin/true", binaryPath);
        execFileSync("codesign", ["--force", "--sign", "-", "--identifier", "a.out", binaryPath], { stdio: "pipe" });
      } else {
        fs.writeFileSync(binaryPath, "fixture", { mode: 0o755 });
      }
      const archive = `${binary.replace(/\.exe$/, "")}${platform === "windows" ? ".zip" : ".tar.gz"}`;
      if (platform === "windows") {
        execFileSync("zip", ["-q", archive, binary], { cwd: dist });
      } else {
        execFileSync("tar", ["czf", archive, binary], { cwd: dist });
      }
      const hash = crypto.createHash("sha256").update(fs.readFileSync(path.join(dist, archive))).digest("hex");
      manifest.push(`${hash}  ${archive}`);
    }
  }
  fs.writeFileSync(path.join(dist, "checksums.txt"), manifest.join("\n") + "\n");
  const result = spawnSync(process.execPath, [path.join(__dirname, "check-release-assets.js"), dist, "--require-macos-signatures"], { encoding: "utf8" });
  assert.notEqual(result.status, 0, "unsigned/ad hoc archives must never pass the publication gate");
  assert.match(result.stderr, /signature|Developer ID|ad hoc/i);
});

test("CI delegates both Darwin targets and keeps manual checks non-publishing", () => {
  const workflow = fs.readFileSync(path.join(__dirname, "../.github/workflows/release.yml"), "utf8");
  assert.doesNotMatch(workflow, /MACOS_CERTIFICATE_|secrets\.APPLE_/);
  for (const arch of ["amd64", "arm64"]) assert.ok(workflow.includes("profile: lark-" + arch));
  assert.match(workflow, /publish:\n    if: github.event_name == 'push' && github.ref_type == 'tag'/);
  assert.ok(workflow.indexOf("verifyCompatibleMacOSBinaries") < workflow.indexOf("make release-archives"));
});

test("legacy npm uses the same installer with an independent command and package identity", (t) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "lark-upgrade-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const dir = path.join(root, "legacy");
  require("./legacy-npm").prepare(dir);
  const pkg = require(path.join(dir, "package.json"));
  assert.equal(pkg.name, "cc-connect-next");
  assert.deepEqual(pkg.bin, { "cc-connect-next": "run.js" });
  assert.equal("v" + pkg.version, tag);
  for (const file of ["install.js", "run.js"]) {
    assert.deepEqual(fs.readFileSync(path.join(dir, file)), fs.readFileSync(path.join(__dirname, "../npm", file)));
  }
});
