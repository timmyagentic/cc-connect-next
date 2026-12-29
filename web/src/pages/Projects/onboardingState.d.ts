import type { FeishuSetupSaveResponse, FeishuSetupVerifyToolsResponse } from '@/api/setup';
import type { RuntimeHealthResponse, RuntimeProjectHealth } from '@/api/status';

export const FEISHU_TOOLS_VERIFY_TIMEOUT_MS: number;

export type WebOnboardingReadiness =
  | { complete: true; reason: 'ready' }
  | { complete: false; reason: 'allow_from_closed' | 'lark_cli_not_ready' | 'lark_cli_unknown' };

export type VerifyLarkCLIToolsOutcome =
  | { outcome: 'ready'; data: FeishuSetupVerifyToolsResponse }
  | { outcome: 'not_ready'; status: string; reason: string; remediation: string }
  | { outcome: 'binding_mismatch'; status: string; reason: string; remediation: string }
  | { outcome: 'unknown'; status: string; reason: string; remediation: string }
  | { outcome: 'cancelled' };

export function evaluateWebOnboardingReadiness(
  saved: Partial<FeishuSetupSaveResponse> | null | undefined,
): WebOnboardingReadiness;

export function verifyLarkCLIToolsOnce(options: {
  verifyFn: (opts?: { signal?: AbortSignal }) => Promise<FeishuSetupVerifyToolsResponse>;
  target: TargetBotIdentity;
  timeoutMs?: number;
  signal?: AbortSignal;
}): Promise<VerifyLarkCLIToolsOutcome>;

export function applyLarkCLIToolsOutcome(
  saved: FeishuSetupSaveResponse,
  outcome: VerifyLarkCLIToolsOutcome,
): FeishuSetupSaveResponse;

export type TargetBotStatus =
  | 'ready'
  | 'starting'
  | 'standby'
  | 'unavailable'
  | 'not_loaded'
  | 'mismatched_bot'
  | 'mismatched_domain'
  | 'service_unreachable';

export interface TargetBotIdentity {
  project: string;
  platformType: string;
  bindingFingerprint: string;
}

export interface TargetBotEvaluation {
  status: Exclude<TargetBotStatus, 'service_unreachable'>;
  reason?: string;
  matchedProject?: RuntimeProjectHealth;
}

export interface VerifyTargetBotProgress {
  status: TargetBotStatus;
  reason?: string;
  health?: RuntimeHealthResponse;
}

export type VerifyTargetBotOutcome =
  | { outcome: 'ready'; health: RuntimeHealthResponse; lastStatus: 'ready'; lastReason: '' }
  | { outcome: 'unavailable'; health: RuntimeHealthResponse; lastStatus: 'unavailable'; reason: string }
  | { outcome: 'timeout'; lastStatus: TargetBotStatus; lastReason: string }
  | { outcome: 'cancelled'; lastStatus: TargetBotStatus; lastReason: string };

export function evaluateTargetBotHealth(
  health: RuntimeHealthResponse | null | undefined,
  target: TargetBotIdentity,
): TargetBotEvaluation;

export function verifyTargetBotOnline(options: {
  fetchHealth: (opts?: { signal?: AbortSignal }) => Promise<RuntimeHealthResponse>;
  target: TargetBotIdentity;
  pollIntervalMs?: number;
  timeoutMs?: number;
  requestTimeoutMs?: number;
  signal?: AbortSignal;
  now?: () => number;
  sleep?: (ms: number, signal?: AbortSignal) => Promise<void>;
  onProgress?: (progress: VerifyTargetBotProgress) => void;
}): Promise<VerifyTargetBotOutcome>;

export const FEISHU_SAVE_TIMEOUT_MS: number;

export type SaveFeishuOutcome<T> =
  | { outcome: 'saved'; data: T }
  | { outcome: 'rejected'; error: string }
  | { outcome: 'uncertain'; error: string }
  | { outcome: 'cancelled' };

export function classifySaveError(err: unknown): 'rejected' | 'uncertain';

export function saveFeishuWithTimeout<T>(options: {
  saveFn: (opts?: { signal?: AbortSignal }) => Promise<T>;
  timeoutMs?: number;
  signal?: AbortSignal;
}): Promise<SaveFeishuOutcome<T>>;

export function validateNewProjectDraft(
  name: string,
  workDir: string,
  existingNames?: string[],
): { ok: true } | { ok: false; errorKey: string };

export function isSafeBotOpenUrl(rawUrl: string | undefined, platformType: string): boolean;
