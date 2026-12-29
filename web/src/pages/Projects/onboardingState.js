const SAFE_BOT_APP_ID_RE = /^cli_[A-Za-z0-9]+$/;

// Synchronous upper bound for POST /api/v1/setup/feishu/save:
// fetchSetupBot (up to 3 x 10s HTTP calls) + prepareFirstLarkCLI (30s) + config write headroom.
export const FEISHU_SAVE_TIMEOUT_MS = 75_000;

// Bounded deadline for read-only POST /api/v1/setup/feishu/verify-tools re-checks.
export const FEISHU_TOOLS_VERIFY_TIMEOUT_MS = 20_000;

/**
 * Decide whether a saved Feishu/Lark onboarding target (whose live bot transport
 * is already online) satisfies all required completion gates.
 * Fails closed when allow_from is closed OR when required official lark-cli
 * readiness is false or unknown/missing.
 */
export function evaluateWebOnboardingReadiness(saved) {
  if (!saved || typeof saved !== 'object') {
    return { complete: false, reason: 'lark_cli_unknown' };
  }
  if (saved.allow_from_closed) {
    return { complete: false, reason: 'allow_from_closed' };
  }
  if (saved.lark_cli_ready === true) {
    return { complete: true, reason: 'ready' };
  }
  if (saved.lark_cli_ready === false) {
    return { complete: false, reason: 'lark_cli_not_ready' };
  }
  return { complete: false, reason: 'lark_cli_unknown' };
}

/**
 * Run read-only POST /api/v1/setup/feishu/verify-tools once with a hard bounded
 * deadline and AbortSignal. Strictly checks that the returned project, domain,
 * and binding fingerprint match the original target before trusting readiness.
 */
export async function verifyLarkCLIToolsOnce({
  verifyFn,
  target,
  timeoutMs = FEISHU_TOOLS_VERIFY_TIMEOUT_MS,
  signal,
}) {
  const projectName = (target?.project || '').trim();
  const platformType = (target?.platformType || '').trim().toLowerCase();
  const bindingFingerprint = (target?.bindingFingerprint || '').trim();
  if (!projectName || !platformType || !bindingFingerprint) {
    return {
      outcome: 'binding_mismatch',
      status: 'binding_mismatch',
      reason: 'target bot identity is incomplete',
      remediation: '',
    };
  }
  if (signal?.aborted) {
    return { outcome: 'cancelled' };
  }
  try {
    const data = await raceWithAbortAndDeadline(verifyFn, timeoutMs, signal);
    if (signal?.aborted) {
      return { outcome: 'cancelled' };
    }
    if (!data || typeof data !== 'object') {
      return {
        outcome: 'unknown',
        status: 'unknown',
        reason: 'empty verification response',
        remediation: '',
      };
    }
    const respProject = String(data.project || '').trim();
    const respPlatform = String(data.platform_type || '').trim().toLowerCase();
    const respFingerprint = String(data.binding_fingerprint || '').trim();
    const identityMatches =
      data.binding_matched === true &&
      respProject === projectName &&
      respPlatform === platformType &&
      respFingerprint === bindingFingerprint;

    if (!identityMatches) {
      return {
        outcome: 'binding_mismatch',
        status: String(data.lark_cli_status || 'binding_mismatch'),
        reason: String(data.lark_cli_reason || ''),
        remediation: String(data.lark_cli_remediation || ''),
      };
    }
    if (data.lark_cli_ready === true) {
      return { outcome: 'ready', data };
    }
    if (data.lark_cli_ready === false) {
      return {
        outcome: 'not_ready',
        status: String(data.lark_cli_status || 'not_ready'),
        reason: String(data.lark_cli_reason || ''),
        remediation: String(data.lark_cli_remediation || ''),
      };
    }
    return {
      outcome: 'unknown',
      status: String(data.lark_cli_status || 'unknown'),
      reason: String(data.lark_cli_reason || ''),
      remediation: String(data.lark_cli_remediation || ''),
    };
  } catch (err) {
    if (signal?.aborted) {
      return { outcome: 'cancelled' };
    }
    return {
      outcome: 'unknown',
      status: err?.name === 'TimeoutError' ? 'timeout' : 'unknown',
      reason: err?.message || String(err || ''),
      remediation: '',
    };
  }
}

/**
 * Merge a read-only verifyLarkCLIToolsOnce outcome onto a saved onboarding
 * snapshot without ever forging lark_cli_ready=true on non-ready outcomes.
 */
export function applyLarkCLIToolsOutcome(saved, outcome) {
  if (!saved || !outcome || outcome.outcome === 'cancelled') {
    return saved;
  }
  if (outcome.outcome === 'ready') {
    return {
      ...saved,
      lark_cli_ready: true,
      lark_cli_status: String(outcome.data?.lark_cli_status || 'ready'),
      lark_cli_reason: '',
      lark_cli_remediation: '',
    };
  }
  return {
    ...saved,
    lark_cli_ready: false,
    lark_cli_status: outcome.status || outcome.outcome,
    lark_cli_reason: outcome.reason || saved.lark_cli_reason || '',
    lark_cli_remediation: outcome.remediation || saved.lark_cli_remediation || '',
  };
}

/**
 * @typedef {'ready' | 'starting' | 'standby' | 'unavailable' | 'not_loaded' | 'mismatched_bot' | 'mismatched_domain' | 'service_unreachable'} TargetBotStatus
 */

/**
 * Evaluate whether a runtime health snapshot proves the exact target
 * (project + platform domain + binding fingerprint) is connected and ready.
 * Never treats another project, another bot, another domain, or standby/starting
 * as ready.
 */
export function evaluateTargetBotHealth(health, target) {
  const projectName = (target?.project || '').trim();
  const platformType = (target?.platformType || '').trim().toLowerCase();
  const bindingFingerprint = (target?.bindingFingerprint || '').trim();

  if (!projectName || !platformType || !bindingFingerprint) {
    return { status: 'not_loaded' };
  }

  const projects = Array.isArray(health?.projects) ? health.projects : [];
  const proj = projects.find((p) => p && p.name === projectName);
  if (!proj) {
    return { status: 'not_loaded' };
  }

  const platforms = Array.isArray(proj.platforms) ? proj.platforms : [];
  const exact = platforms.find(
    (pl) =>
      pl &&
      String(pl.name || '').toLowerCase() === platformType &&
      pl.binding_fingerprint === bindingFingerprint,
  );
  if (exact) {
    switch (exact.state) {
      case 'ready':
        return { status: 'ready', matchedProject: proj };
      case 'unavailable':
        return { status: 'unavailable', reason: exact.reason || '', matchedProject: proj };
      case 'standby':
        return { status: 'standby', reason: exact.reason || '', matchedProject: proj };
      default:
        return { status: 'starting', reason: exact.reason || '', matchedProject: proj };
    }
  }

  // Same binding fingerprint loaded under a different domain (e.g. feishu vs lark).
  const wrongDomain = platforms.find(
    (pl) =>
      pl &&
      pl.binding_fingerprint === bindingFingerprint &&
      String(pl.name || '').toLowerCase() !== platformType,
  );
  if (wrongDomain) {
    return { status: 'mismatched_domain', matchedProject: proj };
  }

  // Same domain loaded on this project, but only for a different bot binding.
  const wrongBot = platforms.find(
    (pl) => pl && String(pl.name || '').toLowerCase() === platformType,
  );
  if (wrongBot) {
    return { status: 'mismatched_bot', matchedProject: proj };
  }

  return { status: 'not_loaded', matchedProject: proj };
}

function defaultSleep(ms, signal) {
  return new Promise((resolve) => {
    if (signal?.aborted || ms <= 0) {
      resolve();
      return;
    }
    const timer = setTimeout(() => {
      cleanup();
      resolve();
    }, ms);
    const onAbort = () => {
      clearTimeout(timer);
      cleanup();
      resolve();
    };
    const cleanup = () => {
      signal?.removeEventListener('abort', onAbort);
    };
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

function raceWithAbortAndDeadline(runAttempt, attemptTimeoutMs, outerSignal) {
  const attemptController = new AbortController();
  let timedOut = false;
  let timer = null;

  return new Promise((resolve, reject) => {
    let settled = false;
    const finish = (fn, value) => {
      if (settled) return;
      settled = true;
      if (timer !== null) clearTimeout(timer);
      outerSignal?.removeEventListener('abort', onOuterAbort);
      fn(value);
    };

    const onOuterAbort = () => {
      attemptController.abort();
      const err = new Error('Verification cancelled');
      err.name = 'AbortError';
      finish(reject, err);
    };

    if (outerSignal?.aborted) {
      onOuterAbort();
      return;
    }
    outerSignal?.addEventListener('abort', onOuterAbort, { once: true });

    if (attemptTimeoutMs > 0) {
      timer = setTimeout(() => {
        timedOut = true;
        attemptController.abort();
        const err = new Error('Health request timed out');
        err.name = 'TimeoutError';
        finish(reject, err);
      }, attemptTimeoutMs);
    }

    Promise.resolve()
      .then(() => runAttempt({ signal: attemptController.signal }))
      .then(
        (res) => {
          if (outerSignal?.aborted || timedOut) return;
          finish(resolve, res);
        },
        (err) => {
          if (outerSignal?.aborted && !timedOut) {
            const abortErr = new Error('Verification cancelled');
            abortErr.name = 'AbortError';
            finish(reject, abortErr);
            return;
          }
          finish(reject, err);
        },
      );
  });
}

/**
 * Poll GET /api/v1/health within a hard bounded timeout until the exact target
 * bot becomes ready, fails (unavailable), times out, or is cancelled.
 * Threads an AbortSignal into fetchHealth so hanging HTTP requests abort
 * promptly and late responses can never leak into caller state.
 */
export async function verifyTargetBotOnline({
  fetchHealth,
  target,
  pollIntervalMs = 1500,
  timeoutMs = 30000,
  requestTimeoutMs = 5000,
  signal,
  now = () => Date.now(),
  sleep = defaultSleep,
  onProgress,
}) {
  const start = now();
  let lastStatus = 'not_loaded';
  let lastReason = '';
  let attempts = 0;

  while (true) {
    if (signal?.aborted) {
      return { outcome: 'cancelled', lastStatus, lastReason };
    }

    const elapsedBefore = now() - start;
    const remainingBefore = timeoutMs - elapsedBefore;
    if (attempts > 0 && remainingBefore <= 0) {
      return { outcome: 'timeout', lastStatus, lastReason };
    }
    if (timeoutMs <= 0 && attempts > 0) {
      return { outcome: 'timeout', lastStatus, lastReason };
    }
    attempts += 1;

    const perAttemptBudget = Math.max(
      1,
      Math.min(requestTimeoutMs, remainingBefore > 0 ? remainingBefore : 1),
    );

    try {
      const health = await raceWithAbortAndDeadline(fetchHealth, perAttemptBudget, signal);
      if (signal?.aborted) {
        return { outcome: 'cancelled', lastStatus, lastReason };
      }
      if (timeoutMs > 0 && now() - start > timeoutMs) {
        return { outcome: 'timeout', lastStatus, lastReason };
      }
      const evaluation = evaluateTargetBotHealth(health, target);
      lastStatus = evaluation.status;
      lastReason = evaluation.reason || '';
      onProgress?.({ status: lastStatus, reason: lastReason, health });

      if (evaluation.status === 'ready') {
        return { outcome: 'ready', health, lastStatus: 'ready', lastReason: '' };
      }
      if (evaluation.status === 'unavailable') {
        return { outcome: 'unavailable', health, lastStatus: 'unavailable', reason: lastReason };
      }
    } catch (err) {
      if (signal?.aborted) {
        return { outcome: 'cancelled', lastStatus, lastReason };
      }
      lastStatus = 'service_unreachable';
      lastReason = err?.message || String(err || '');
      onProgress?.({ status: lastStatus, reason: lastReason });
      if (err?.name === 'TimeoutError' && now() - start >= timeoutMs) {
        return { outcome: 'timeout', lastStatus, lastReason };
      }
    }

    const elapsed = now() - start;
    if (elapsed >= timeoutMs) {
      return { outcome: 'timeout', lastStatus, lastReason };
    }

    const waitMs = Math.min(pollIntervalMs, Math.max(0, timeoutMs - elapsed));
    await sleep(waitMs, signal);
  }
}

export function classifySaveError(err) {
  if (!err || err.name === 'TimeoutError' || err.name === 'AbortError') {
    return 'uncertain';
  }
  const status = typeof err.status === 'number' ? err.status : 0;
  // Any 5xx or 408/0 cannot guarantee the server did not persist before failing;
  // conservatively treat them as uncertain so the UI never encourages a duplicate scan.
  if (status === 0 || status === 408 || status >= 500) {
    return 'uncertain';
  }
  if (status >= 400 && status < 500) {
    return 'rejected';
  }
  return 'uncertain';
}

/**
 * Run POST /api/v1/setup/feishu/save with a bounded deadline and AbortSignal.
 * Distinguishes definite 4xx client rejections from timeout/disconnect/5xx
 * outcomes where the server may have already persisted the bot.
 */
export async function saveFeishuWithTimeout({
  saveFn,
  timeoutMs = FEISHU_SAVE_TIMEOUT_MS,
  signal,
}) {
  if (signal?.aborted) {
    return { outcome: 'cancelled' };
  }
  try {
    const data = await raceWithAbortAndDeadline(saveFn, timeoutMs, signal);
    if (signal?.aborted) {
      return { outcome: 'cancelled' };
    }
    return { outcome: 'saved', data };
  } catch (err) {
    if (signal?.aborted) {
      return { outcome: 'cancelled' };
    }
    const kind = classifySaveError(err);
    return {
      outcome: kind === 'rejected' ? 'rejected' : 'uncertain',
      error: err?.message || String(err || ''),
    };
  }
}

export function validateNewProjectDraft(name, workDir, existingNames = []) {
  const trimmedName = (name || '').trim();
  const trimmedDir = (workDir || '').trim();
  if (!trimmedName) {
    return { ok: false, errorKey: 'setup.validationProjectRequired' };
  }
  const existingSet = new Set(
    (existingNames || []).map((n) => String(n || '').trim().toLowerCase()),
  );
  if (existingSet.has(trimmedName.toLowerCase())) {
    return { ok: false, errorKey: 'setup.validationProjectExists' };
  }
  if (!trimmedDir) {
    return { ok: false, errorKey: 'setup.validationWorkDirRequired' };
  }
  return { ok: true };
}

export function isSafeBotOpenUrl(rawUrl, platformType) {
  if (typeof rawUrl !== 'string' || !rawUrl.trim()) return false;
  try {
    const parsed = new URL(rawUrl);
    if (parsed.protocol !== 'https:') return false;
    const expectedHost =
      String(platformType || '').toLowerCase() === 'lark'
        ? 'applink.larksuite.com'
        : 'applink.feishu.cn';
    if (parsed.hostname !== expectedHost) return false;
    if (parsed.pathname !== '/client/bot/open') return false;
    const appId = parsed.searchParams.get('appId') || '';
    return SAFE_BOT_APP_ID_RE.test(appId);
  } catch {
    return false;
  }
}
