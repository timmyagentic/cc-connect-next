import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webRoot = path.join(__dirname, '..', 'src');

async function loadOnboardingHelpers() {
  const modPath = path.join(webRoot, 'pages', 'Projects', 'onboardingState.js');
  return import(pathToFileURL(modPath).href);
}

test('evaluateTargetBotHealth strictly matches target project, domain, and binding fingerprint', async () => {
  const { evaluateTargetBotHealth } = await loadOnboardingHelpers();

  const health = {
    ready: false,
    started_at: '2026-12-29T01:20:00Z',
    uptime_seconds: 5,
    projects: [
      {
        name: 'existing-proj',
        ready: true,
        platforms: [
          { name: 'feishu', state: 'ready', binding_fingerprint: 'fp_existing_feishu' },
          { name: 'lark', state: 'starting', binding_fingerprint: 'fp_existing_lark_new' },
        ],
      },
      {
        name: 'new-proj',
        ready: false,
        platforms: [
          { name: 'feishu', state: 'unavailable', binding_fingerprint: 'fp_new_down', reason: 'invalid credentials' },
          { name: 'lark', state: 'standby', binding_fingerprint: 'fp_new_standby', reason: 'standby' },
          { name: 'lark', state: 'ready', binding_fingerprint: 'fp_new_lark_ok' },
        ],
      },
    ],
  };

  // Multi-project: another project being ready must NOT satisfy a missing project.
  assert.equal(
    evaluateTargetBotHealth(health, {
      project: 'unloaded-proj',
      platformType: 'feishu',
      bindingFingerprint: 'fp_existing_feishu',
    }).status,
    'not_loaded',
  );

  // Add mode on existing project: existing ready bot with different fingerprint must NOT match.
  const mismatchBot = evaluateTargetBotHealth(health, {
    project: 'existing-proj',
    platformType: 'feishu',
    bindingFingerprint: 'fp_second_feishu_bot',
  });
  assert.equal(mismatchBot.status, 'mismatched_bot');

  // Dual-domain mismatch: feishu is ready, target is lark with same fingerprint -> must NOT match.
  const mismatchDomain = evaluateTargetBotHealth(health, {
    project: 'existing-proj',
    platformType: 'lark',
    bindingFingerprint: 'fp_existing_feishu',
  });
  assert.equal(mismatchDomain.status, 'mismatched_domain');

  // Empty fingerprint must never match.
  assert.equal(
    evaluateTargetBotHealth(health, {
      project: 'existing-proj',
      platformType: 'feishu',
      bindingFingerprint: '',
    }).status,
    'not_loaded',
  );

  // Starting, standby, and unavailable states are reported accurately.
  assert.equal(
    evaluateTargetBotHealth(health, {
      project: 'existing-proj',
      platformType: 'lark',
      bindingFingerprint: 'fp_existing_lark_new',
    }).status,
    'starting',
  );
  assert.equal(
    evaluateTargetBotHealth(health, {
      project: 'new-proj',
      platformType: 'lark',
      bindingFingerprint: 'fp_new_standby',
    }).status,
    'standby',
  );
  const down = evaluateTargetBotHealth(health, {
    project: 'new-proj',
    platformType: 'feishu',
    bindingFingerprint: 'fp_new_down',
  });
  assert.equal(down.status, 'unavailable');
  assert.equal(down.reason, 'invalid credentials');

  // Exact match on project + lark domain + binding fingerprint succeeds even if another bot is unavailable.
  assert.equal(
    evaluateTargetBotHealth(health, {
      project: 'new-proj',
      platformType: 'lark',
      bindingFingerprint: 'fp_new_lark_ok',
    }).status,
    'ready',
  );
});

test('verifyTargetBotOnline transitions through restart downtime and stops cleanly on ready, unavailable, timeout, or cancel', async () => {
  const { verifyTargetBotOnline } = await loadOnboardingHelpers();

  const target = {
    project: 'shop',
    platformType: 'lark',
    bindingFingerprint: 'fp_shop_lark',
  };

  // 1. Happy path: unreachable during restart -> not_loaded -> starting -> ready.
  const sequence = [
    () => Promise.reject(new Error('Failed to fetch')),
    () => Promise.resolve({ ready: true, projects: [{ name: 'other', ready: true, platforms: [{ name: 'feishu', state: 'ready', binding_fingerprint: 'fp_other' }] }] }),
    () => Promise.resolve({ ready: false, projects: [{ name: 'shop', ready: false, platforms: [{ name: 'lark', state: 'starting', binding_fingerprint: 'fp_shop_lark' }] }] }),
    () => Promise.resolve({ ready: true, projects: [{ name: 'shop', ready: true, platforms: [{ name: 'lark', state: 'ready', binding_fingerprint: 'fp_shop_lark' }] }] }),
  ];
  let idx = 0;
  const seen = [];
  let now = 0;
  const resOk = await verifyTargetBotOnline({
    fetchHealth: () => sequence[idx++](),
    target,
    pollIntervalMs: 100,
    timeoutMs: 1000,
    now: () => now,
    sleep: async (ms) => { now += ms; },
    onProgress: (p) => seen.push(p.status),
  });
  assert.equal(resOk.outcome, 'ready');
  assert.deepEqual(seen, ['service_unreachable', 'not_loaded', 'starting', 'ready']);

  // 2. Fail fast on unavailable with real reason.
  const resDown = await verifyTargetBotOnline({
    fetchHealth: async () => ({
      ready: false,
      projects: [{ name: 'shop', ready: false, platforms: [{ name: 'lark', state: 'unavailable', binding_fingerprint: 'fp_shop_lark', reason: 'ws handshake 403' }] }],
    }),
    target,
    pollIntervalMs: 100,
    timeoutMs: 1000,
    now: () => 0,
    sleep: async () => {},
  });
  assert.equal(resDown.outcome, 'unavailable');
  assert.equal(resDown.reason, 'ws handshake 403');

  // 3. Timeout never reports ready (regression against 3s blind setTimeout).
  now = 0;
  const resTimeout = await verifyTargetBotOnline({
    fetchHealth: async () => Promise.reject(new Error('ECONNREFUSED')),
    target,
    pollIntervalMs: 100,
    timeoutMs: 350,
    now: () => now,
    sleep: async (ms) => { now += ms; },
  });
  assert.equal(resTimeout.outcome, 'timeout');
  assert.equal(resTimeout.lastStatus, 'service_unreachable');

  // 4. Abort stops polling cleanly.
  const ac = new AbortController();
  ac.abort();
  const resAbort = await verifyTargetBotOnline({
    fetchHealth: async () => { throw new Error('should not be called'); },
    target,
    pollIntervalMs: 100,
    timeoutMs: 1000,
    signal: ac.signal,
  });
  assert.equal(resAbort.outcome, 'cancelled');

  // 5. Regression: hanging fetchHealth is aborted by hard deadline & never hangs forever.
  let seenSignal = null;
  const startedAt = Date.now();
  const resHangTimeout = await verifyTargetBotOnline({
    fetchHealth: ({ signal } = {}) => {
      seenSignal = signal;
      return new Promise(() => {});
    },
    target,
    pollIntervalMs: 50,
    timeoutMs: 80,
    requestTimeoutMs: 60,
  });
  const elapsedMs = Date.now() - startedAt;
  assert.equal(resHangTimeout.outcome, 'timeout');
  assert.equal(resHangTimeout.lastStatus, 'service_unreachable');
  assert.ok(seenSignal && seenSignal.aborted, 'hanging fetchHealth must receive an AbortSignal that aborts on timeout');
  assert.ok(elapsedMs < 1000, `hard deadline took too long: ${elapsedMs}ms`);

  // 6. Regression: external cancel aborts in-flight hanging fetchHealth and ignores late responses.
  const cancelAc = new AbortController();
  let resolveLate;
  const lateProgress = [];
  let inFlightSignal = null;
  const promiseCancel = verifyTargetBotOnline({
    fetchHealth: ({ signal } = {}) => {
      inFlightSignal = signal;
      return new Promise((resolve) => { resolveLate = resolve; });
    },
    target,
    pollIntervalMs: 50,
    timeoutMs: 5000,
    requestTimeoutMs: 5000,
    signal: cancelAc.signal,
    onProgress: (p) => lateProgress.push(p),
  });
  await new Promise((r) => setTimeout(r, 15));
  cancelAc.abort();
  // Resolve late after abort; must be ignored cleanly.
  resolveLate({ ready: true, projects: [{ name: 'shop', ready: true, platforms: [{ name: 'lark', state: 'ready', binding_fingerprint: 'fp_shop_lark' }] }] });
  const resCancelInFlight = await promiseCancel;
  assert.equal(resCancelInFlight.outcome, 'cancelled');
  assert.ok(inFlightSignal && inFlightSignal.aborted, 'external abort must propagate to in-flight fetchHealth');
  assert.equal(lateProgress.length, 0, 'late response after cancel must never emit progress');

  // 7. Regression: unconditional total deadline stops even when lastStatus === 'not_loaded' (timeout=1000, poll=1000).
  let fakeNow = 0;
  let calls = 0;
  const resBoundary = await verifyTargetBotOnline({
    fetchHealth: async () => {
      calls += 1;
      if (calls === 1) {
        return { ready: false, projects: [] };
      }
      return {
        ready: true,
        projects: [{ name: 'shop', ready: true, platforms: [{ name: 'lark', state: 'ready', binding_fingerprint: 'fp_shop_lark' }] }],
      };
    },
    target,
    pollIntervalMs: 1000,
    timeoutMs: 1000,
    now: () => fakeNow,
    sleep: async (ms) => { fakeNow += ms; },
  });
  assert.equal(calls, 1, 'must not issue a second request once total deadline is reached');
  assert.equal(resBoundary.outcome, 'timeout');
  assert.equal(resBoundary.lastStatus, 'not_loaded');

  // 8. Regression: a response arriving after total deadline must never succeed as ready.
  let lateClock = 0;
  const resLateReady = await verifyTargetBotOnline({
    fetchHealth: async () => {
      lateClock = 1200;
      return {
        ready: true,
        projects: [{ name: 'shop', ready: true, platforms: [{ name: 'lark', state: 'ready', binding_fingerprint: 'fp_shop_lark' }] }],
      };
    },
    target,
    pollIntervalMs: 500,
    timeoutMs: 1000,
    now: () => lateClock,
    sleep: async () => {},
  });
  assert.equal(resLateReady.outcome, 'timeout');
});

test('saveFeishuWithTimeout distinguishes hanging timeout, disconnect, late response, cancel, 5xx uncertain, definite 4xx rejection, and normal success', async () => {
  const { FEISHU_SAVE_TIMEOUT_MS, saveFeishuWithTimeout, classifySaveError } = await loadOnboardingHelpers();

  // Default timeout covers server synchronous budget (fetchSetupBot 3x10s + prepareFirstLarkCLI 30s + headroom)
  // while remaining strictly bounded.
  assert.ok(
    FEISHU_SAVE_TIMEOUT_MS >= 60_000 && FEISHU_SAVE_TIMEOUT_MS <= 90_000,
    `FEISHU_SAVE_TIMEOUT_MS=${FEISHU_SAVE_TIMEOUT_MS} must cover server budget (60s..90s)`,
  );

  // 1. Normal success path does not regress.
  let seenNormalSignal = null;
  const okRes = await saveFeishuWithTimeout({
    saveFn: async ({ signal } = {}) => {
      seenNormalSignal = signal;
      return { project: 'beta', config_saved: true, restart_required: true };
    },
    timeoutMs: 1000,
  });
  assert.equal(okRes.outcome, 'saved');
  assert.equal(okRes.data.project, 'beta');
  assert.ok(seenNormalSignal && !seenNormalSignal.aborted);

  // 2. Hanging save times out cleanly with small budget, aborts signal, and ignores late resolution.
  let hangSignal = null;
  let resolveLateSave;
  const hangRes = await saveFeishuWithTimeout({
    saveFn: ({ signal } = {}) => {
      hangSignal = signal;
      return new Promise((resolve) => { resolveLateSave = resolve; });
    },
    timeoutMs: 50,
  });
  resolveLateSave({ project: 'beta', config_saved: true });
  assert.equal(hangRes.outcome, 'uncertain');
  assert.ok(hangSignal && hangSignal.aborted, 'hanging save must abort its fetch signal on deadline');

  // 3. Network disconnect (TypeError / no HTTP status) is classified as uncertain, never definite failure.
  const disconnectRes = await saveFeishuWithTimeout({
    saveFn: async () => {
      throw new TypeError('Failed to fetch');
    },
    timeoutMs: 1000,
  });
  assert.equal(disconnectRes.outcome, 'uncertain');

  // 4. All 5xx and 408 cannot guarantee server did not persist; conservatively classified as uncertain.
  for (const status of [408, 500, 502, 503, 504]) {
    assert.equal(classifySaveError(Object.assign(new Error('server/gateway error'), { status })), 'uncertain');
    const res5xx = await saveFeishuWithTimeout({
      saveFn: async () => {
        throw Object.assign(new Error('internal error'), { status });
      },
      timeoutMs: 1000,
    });
    assert.equal(res5xx.outcome, 'uncertain');
  }

  // 5. Definite 4xx client/validation rejections are distinguished as rejected.
  for (const status of [400, 403, 409, 422]) {
    const rej = await saveFeishuWithTimeout({
      saveFn: async () => {
        throw Object.assign(new Error('unsupported platform'), { status });
      },
      timeoutMs: 1000,
    });
    assert.equal(rej.outcome, 'rejected');
    assert.equal(rej.error, 'unsupported platform');
  }

  // 6. External cancel aborts in-flight save and isolates late resolution.
  const ac = new AbortController();
  let cancelSignal = null;
  let resolveAfterCancel;
  const cancelPromise = saveFeishuWithTimeout({
    saveFn: ({ signal } = {}) => {
      cancelSignal = signal;
      return new Promise((resolve) => { resolveAfterCancel = resolve; });
    },
    timeoutMs: 5000,
    signal: ac.signal,
  });
  await new Promise((r) => setTimeout(r, 10));
  ac.abort();
  resolveAfterCancel({ project: 'beta', config_saved: true });
  const cancelRes = await cancelPromise;
  assert.equal(cancelRes.outcome, 'cancelled');
  assert.ok(cancelSignal && cancelSignal.aborted);
});

test('validateNewProjectDraft catches duplicates and invalid inputs before QR scan', async () => {
  const { validateNewProjectDraft, isSafeBotOpenUrl } = await loadOnboardingHelpers();

  assert.equal(validateNewProjectDraft('', '/repo', []).errorKey, 'setup.validationProjectRequired');
  assert.equal(validateNewProjectDraft('alpha', '/repo', ['alpha', 'beta']).errorKey, 'setup.validationProjectExists');
  assert.equal(validateNewProjectDraft('gamma', '', ['alpha']).errorKey, 'setup.validationWorkDirRequired');
  assert.equal(validateNewProjectDraft('gamma', '   ', ['alpha']).errorKey, 'setup.validationWorkDirRequired');
  assert.equal(validateNewProjectDraft('gamma', '/Users/me/gamma', ['alpha']).ok, true);

  assert.equal(isSafeBotOpenUrl('https://applink.feishu.cn/client/bot/open?appId=cli_abc123', 'feishu'), true);
  assert.equal(isSafeBotOpenUrl('https://applink.larksuite.com/client/bot/open?appId=cli_abc123', 'lark'), true);
  assert.equal(isSafeBotOpenUrl('https://applink.feishu.cn/client/bot/open?appId=cli_abc123', 'lark'), false);
  assert.equal(isSafeBotOpenUrl('javascript:alert(1)', 'feishu'), false);
  assert.equal(isSafeBotOpenUrl('', 'feishu'), false);
});

test('evaluateWebOnboardingReadiness and verifyLarkCLIToolsOnce gate completion on false, repair, binding mismatch, unknown, timeout, and abort', async () => {
  const {
    evaluateWebOnboardingReadiness,
    verifyLarkCLIToolsOnce,
    applyLarkCLIToolsOutcome,
  } = await loadOnboardingHelpers();

  const target = {
    project: 'alpha',
    platformType: 'feishu',
    bindingFingerprint: 'fp-bot-a',
  };
  const savedUnready = {
    project: 'alpha',
    platform_type: 'feishu',
    binding_fingerprint: 'fp-bot-a',
    allow_from_closed: false,
    config_saved: true,
    restart_required: true,
    lark_cli_ready: false,
    lark_cli_status: 'missing',
    lark_cli_reason: 'official lark-cli is not installed',
    lark_cli_remediation: 'Install @larksuite/cli',
    message: 'saved',
  };

  // 1. lark_cli_ready=false, unknown/omitted, or allow_from_closed all fail closed.
  assert.deepEqual(evaluateWebOnboardingReadiness(savedUnready), {
    complete: false,
    reason: 'lark_cli_not_ready',
  });
  assert.deepEqual(
    evaluateWebOnboardingReadiness({ ...savedUnready, lark_cli_ready: undefined }),
    { complete: false, reason: 'lark_cli_unknown' },
  );
  assert.deepEqual(
    evaluateWebOnboardingReadiness({ ...savedUnready, lark_cli_ready: true, allow_from_closed: true }),
    { complete: false, reason: 'allow_from_closed' },
  );
  assert.deepEqual(
    evaluateWebOnboardingReadiness({ ...savedUnready, lark_cli_ready: true }),
    { complete: true, reason: 'ready' },
  );

  // 2. Still not ready -> stays blocked and updates sanitized remediation.
  const stillBad = await verifyLarkCLIToolsOnce({
    target,
    verifyFn: async () => ({
      project: 'alpha',
      platform_type: 'feishu',
      binding_fingerprint: 'fp-bot-a',
      binding_matched: true,
      lark_cli_ready: false,
      lark_cli_status: 'unbound',
      lark_cli_reason: 'no lark-cli profile is bound for this bot',
      lark_cli_remediation: 'Run cc-connect-next lark-cli setup --project alpha',
    }),
  });
  assert.equal(stillBad.outcome, 'not_ready');
  const mergedBad = applyLarkCLIToolsOutcome(savedUnready, stillBad);
  assert.equal(mergedBad.lark_cli_ready, false);
  assert.equal(evaluateWebOnboardingReadiness(mergedBad).complete, false);

  // 3. Binding mismatch (explicit binding_matched=false OR mismatched fingerprint/domain even if server said ready) MUST fail closed.
  const mismatchExplicit = await verifyLarkCLIToolsOnce({
    target,
    verifyFn: async () => ({
      project: 'alpha',
      platform_type: 'feishu',
      binding_fingerprint: 'fp-bot-a',
      binding_matched: false,
      lark_cli_ready: true,
      lark_cli_status: 'binding_mismatch',
      lark_cli_reason: 'configured bot binding changed',
    }),
  });
  assert.equal(mismatchExplicit.outcome, 'binding_mismatch');
  assert.equal(evaluateWebOnboardingReadiness(applyLarkCLIToolsOutcome(savedUnready, mismatchExplicit)).complete, false);

  const mismatchWrongBot = await verifyLarkCLIToolsOnce({
    target,
    verifyFn: async () => ({
      project: 'alpha',
      platform_type: 'feishu',
      binding_fingerprint: 'fp-other-bot',
      binding_matched: true,
      lark_cli_ready: true,
      lark_cli_status: 'ready',
    }),
  });
  assert.equal(mismatchWrongBot.outcome, 'binding_mismatch');
  assert.equal(evaluateWebOnboardingReadiness(applyLarkCLIToolsOutcome(savedUnready, mismatchWrongBot)).complete, false);

  // 4. Unknown (network error, timeout, or malformed response) stays blocked and preserves remediation.
  const networkUnknown = await verifyLarkCLIToolsOnce({
    target,
    verifyFn: async () => {
      throw new Error('ECONNREFUSED');
    },
  });
  assert.equal(networkUnknown.outcome, 'unknown');
  const mergedUnknown = applyLarkCLIToolsOutcome(savedUnready, networkUnknown);
  assert.equal(mergedUnknown.lark_cli_ready, false);
  assert.equal(mergedUnknown.lark_cli_remediation, 'Install @larksuite/cli');

  let timedOutSignal = null;
  const timeoutRes = await verifyLarkCLIToolsOnce({
    target,
    timeoutMs: 25,
    verifyFn: ({ signal } = {}) => {
      timedOutSignal = signal;
      return new Promise(() => {});
    },
  });
  assert.equal(timeoutRes.outcome, 'unknown');
  assert.equal(timeoutRes.status, 'timeout');
  assert.ok(timedOutSignal && timedOutSignal.aborted);

  // 5. External cancellation aborts promptly and returns cancelled without mutating saved state.
  const ac = new AbortController();
  let abortSignal = null;
  const cancelPromise = verifyLarkCLIToolsOnce({
    target,
    timeoutMs: 5000,
    signal: ac.signal,
    verifyFn: ({ signal } = {}) => {
      abortSignal = signal;
      return new Promise(() => {});
    },
  });
  ac.abort();
  const cancelRes = await cancelPromise;
  assert.equal(cancelRes.outcome, 'cancelled');
  assert.ok(abortSignal && abortSignal.aborted);
  assert.equal(applyLarkCLIToolsOutcome(savedUnready, cancelRes), savedUnready);

  // 6. After local repair, read-only re-verify matching exact target unlocks ready.
  const repaired = await verifyLarkCLIToolsOnce({
    target,
    verifyFn: async () => ({
      project: 'alpha',
      platform_type: 'feishu',
      binding_fingerprint: 'fp-bot-a',
      binding_matched: true,
      lark_cli_ready: true,
      lark_cli_status: 'ready',
    }),
  });
  assert.equal(repaired.outcome, 'ready');
  const mergedReady = applyLarkCLIToolsOutcome(savedUnready, repaired);
  assert.equal(mergedReady.lark_cli_ready, true);
  assert.equal(mergedReady.lark_cli_reason, '');
  assert.deepEqual(evaluateWebOnboardingReadiness(mergedReady), { complete: true, reason: 'ready' });
});

test('Web onboarding components never blind-wait 3s, thread AbortSignal, support resume without re-scan, and distinguish fail-closed', () => {
  const setupQR = fs.readFileSync(path.join(webRoot, 'pages', 'Projects', 'PlatformSetupQR.tsx'), 'utf8');
  const projectList = fs.readFileSync(path.join(webRoot, 'pages', 'Projects', 'ProjectList.tsx'), 'utf8');
  const projectDetail = fs.readFileSync(path.join(webRoot, 'pages', 'Projects', 'ProjectDetail.tsx'), 'utf8');

  // Regression: no blind 3000ms setTimeout claiming completion after restart.
  assert.doesNotMatch(setupQR, /setTimeout\(\s*\(\)\s*=>\s*onComplete\(\)\s*,\s*3000\s*\)/);
  // Regression: ProjectDetail Add Platform modal must not pop up a second restart modal after PlatformSetupQR completes.
  const addPlatformBlock = projectDetail.slice(projectDetail.indexOf('<PlatformSetupQR'));
  const modalEnd = addPlatformBlock.indexOf('</Modal>');
  assert.ok(modalEnd > 0);
  assert.doesNotMatch(addPlatformBlock.slice(0, modalEnd), /setShowRestartModal\(true\)/);
  // Uses real health verification helper with AbortSignal propagation.
  assert.match(setupQR, /verifyTargetBotOnline/);
  assert.match(setupQR, /getHealth\(\{\s*signal\s*\}\)/);
  // Both ProjectList and ProjectDetail support resuming saved bot without re-scanning,
  // persist savedResult across any close path (X/Esc/backdrop) via onSaved,
  // disable modal close while saving, and reset cancelledRef on StrictMode remount.
  assert.match(setupQR, /useEffect\(\(\) => \{\s*cancelledRef\.current = false;/);
  assert.match(setupQR, /onSaved\?\.\(saveOutcome\.data\)/);
  assert.match(setupQR, /saveFeishuWithTimeout/);
  assert.doesNotMatch(setupQR, /timeoutMs:\s*20000/);
  // save_uncertain view must never offer a rescan/retry button.
  const uncertainStart = setupQR.indexOf("phase === 'save_uncertain'");
  const savedStart = setupQR.indexOf("phase === 'saved'");
  assert.ok(uncertainStart > 0 && savedStart > uncertainStart);
  const uncertainBlock = setupQR.slice(uncertainStart, savedStart);
  assert.doesNotMatch(uncertainBlock, /handleRetryScan|startFeishuFlow/);
  assert.match(projectList, /initialSaved=\{resumeSaved\}/);
  assert.match(projectList, /onSaved=/);
  assert.match(projectList, /disableClose=\{savingSetup\}/);
  assert.match(projectList, /allow_from_closed/);
  assert.match(projectDetail, /initialSaved=\{resumePlatformSaved\}/);
  assert.match(projectDetail, /onSaved=/);
  assert.match(projectDetail, /disableClose=\{savingPlatformSetup\}/);
  assert.match(projectDetail, /allow_from_closed/);
  // Required lark-cli gate: tools_pending phase must NEVER show DM/first-task/Done or call onComplete({ ready: true }),
  // must preserve pending resume via onComplete({ ready: false, saved: savedResult }), and must use read-only verify-tools.
  assert.match(setupQR, /setupFeishuVerifyTools/);
  assert.match(setupQR, /verifyLarkCLIToolsOnce/);
  assert.match(setupQR, /evaluateWebOnboardingReadiness\(savedResult\)\.complete/);
  const toolsPendingStart = setupQR.indexOf("{phase === 'tools_pending'");
  const readyStart = setupQR.indexOf("{phase === 'ready'");
  assert.ok(toolsPendingStart > 0 && readyStart > toolsPendingStart);
  const toolsPendingBlock = setupQR.slice(toolsPendingStart, readyStart);
  assert.doesNotMatch(toolsPendingBlock, /openBotDM|firstTaskPrompt|ready:\s*true/);
  assert.match(toolsPendingBlock, /handleRecheckTools/);
  assert.match(toolsPendingBlock, /onComplete\(\{\s*ready:\s*false,\s*saved:\s*savedResult\s*\}\)/);
  assert.match(projectList, /pendingLarkCliBanner/);
  assert.match(projectDetail, /pendingLarkCliBanner/);
});

test('all shipped Web locales include complete onboarding keys and matching placeholders', () => {
  const localesDir = path.join(webRoot, 'i18n', 'locales');
  const en = JSON.parse(fs.readFileSync(path.join(localesDir, 'en.json'), 'utf8'));
  const requiredKeys = [
    'stepProject',
    'stepScan',
    'stepSaveRestart',
    'stepReady',
    'scopeSummaryTitle',
    'fullAccessRiskTitle',
    'fullAccessRiskBody',
    'accessScopeNotice',
    'dualDomainNotice',
    'savedNotOnlineTitle',
    'savedNotOnlineHint',
    'savedFailClosedTitle',
    'savedFailClosedHint',
    'restartAndVerify',
    'checkStatus',
    'restartLater',
    'restartErrorTitle',
    'restartErrorNextStep',
    'verifyingServiceUnreachable',
    'verifyingNotLoaded',
    'verifyingMismatchedBot',
    'verifyingMismatchedDomain',
    'verifyingStarting',
    'verifyingStandby',
    'verifyUnavailableTitle',
    'verifyTimeoutTitle',
    'verifyTimeoutUnreachableHint',
    'verifyTimeoutPendingHint',
    'checkAgainNoRescan',
    'restartAgain',
    'readyTitle',
    'readyPendingLarkCliTitle',
    'larkCliNotReadyTitle',
    'larkCliBindingMismatchHint',
    'larkCliUnknownReason',
    'recheckLarkCli',
    'pendingLarkCliBanner',
    'readySubtitle',
    'openBotDM',
    'firstTaskPrompt',
    'noAutoSendNote',
    'allowScopeOwnerOnly',
    'allowScopeGroupAndApp',
    'allowScopeClosed',
    'allowScopeConfigured',
    'validationProjectRequired',
    'validationProjectExists',
    'validationWorkDirRequired',
    'progressLabel',
    'openAuthLink',
    'pendingRestartBanner',
    'pendingFailClosedBanner',
    'resumeVerification',
    'restartTimeoutError',
    'saveUncertainTitle',
    'saveUncertainBody',
    'done',
  ];

  const extractPlaceholders = (s) => Array.from(s.matchAll(/\{\{(\w+)\}\}/g)).map((m) => m[1]).sort();

  const files = fs.readdirSync(localesDir).filter((f) => f.endsWith('.json'));
  assert.ok(files.length >= 6, `expected >=6 locales, got ${files.length}`);
  for (const key of requiredKeys) {
    assert.equal(typeof en?.setup?.[key], 'string', `en.json missing setup.${key}`);
  }
  for (const file of files) {
    const data = JSON.parse(fs.readFileSync(path.join(localesDir, file), 'utf8'));
    for (const key of requiredKeys) {
      assert.equal(typeof data?.setup?.[key], 'string', `${file} missing setup.${key}`);
      assert.ok(data.setup[key].trim().length > 0, `${file} has empty setup.${key}`);
      assert.deepEqual(
        extractPlaceholders(data.setup[key]),
        extractPlaceholders(en.setup[key]),
        `${file} placeholder mismatch for setup.${key}`,
      );
    }
  }
});
