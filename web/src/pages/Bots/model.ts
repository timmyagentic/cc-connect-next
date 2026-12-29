import type { ActivitySnapshot } from '@/api/activity';
import type { Bot, BotBinding, DiagnosticCheck } from '@/api/bots';
import { turnDestination } from '../overview.ts';
import { isSafeBotOpenUrl } from '../Projects/onboardingState.js';

export function botQuery({ project, platform, binding_fingerprint }: BotBinding) {
  return new URLSearchParams({ project, platform, bot: binding_fingerprint }).toString();
}

export function matchesBot(bot: Bot, item: Partial<BotBinding>) {
  return !!bot.binding_fingerprint && bot.binding_fingerprint === item.binding_fingerprint &&
    bot.platform === item.platform && bot.project === item.project;
}

// Pick the actual turn before checking if it is linkable: a workspace session ID
// may collide with a project session, so never fall back to an older turn.
export function botTurnDestination(bot: Bot, snapshot: ActivitySnapshot) {
  const task = [...(snapshot.tasks || []), ...(snapshot.recent || [])].find(item => matchesBot(bot, item));
  return task ? turnDestination(task) : null;
}

// Do not fall back to the first bot on a stale link, ambiguous identity or partial query.
export function resolveBots(bots: Bot[], params: URLSearchParams) {
  const keys = ['project', 'platform', 'bot'];
  const hasTarget = keys.some(key => params.has(key));
  const unique = new Map<string, Bot | null>();
  for (const bot of bots) {
    const key = botQuery(bot);
    const invalid = !bot.binding_fingerprint || !bot.project || !bot.platform ||
      bot.reason === 'ambiguous_binding' || bot.reason === 'unknown_binding';
    unique.set(key, invalid || unique.has(key) ? null : bot);
  }
  const choices = [...unique.values()].filter((bot): bot is Bot => !!bot);
  const query = new URLSearchParams();
  for (const key of keys) {
    if (params.getAll(key).length === 1) query.set(key, params.get(key)!);
  }
  const selected = hasTarget ? unique.get(query.toString()) : bots.length === 1 ? choices[0] : undefined;
  return { hasTarget, choices, selected, unique };
}

export function botName(bot: Bot) {
  return bot.name || [bot.project, bot.app_id].filter(Boolean).join(' · ');
}

// Match the adapter’s unsigned, public avatar policy. Do not forward signed URLs.
const avatarPattern = /^https:\/\/(?:[a-z0-9-]+\.)*(?:feishucdn\.com|larksuitecdn\.com|feishu\.cn|larksuite\.com)\/[A-Za-z0-9_./~-]+\.(?:png|jpg|jpeg|webp)$/;

export function safeAvatar(url?: string) {
  return url && url.length <= 1024 && !url.includes('..') && avatarPattern.test(url) ? url : undefined;
}

export function canOpenBot(bot: Bot) {
  if (bot.group_only || bot.allow_from === 'closed' || !bot.open_url ||
      !['feishu', 'lark'].includes(bot.platform) || !isSafeBotOpenUrl(bot.open_url, bot.platform)) return false;
  const url = new URL(bot.open_url);
  return !url.port && url.searchParams.get('appId') === bot.app_id &&
    bot.open_url === `${url.origin}/client/bot/open?appId=${bot.app_id}`;
}

export function botState(bot: Bot) {
  if (bot.state === 'unknown') return 'unknown';
  if (bot.loaded === false) return 'not_loaded';
  if (bot.loaded !== true) return 'unknown';
  return oneOf(['ready', 'standby', 'starting', 'unavailable'], bot.state) || 'unknown';
}

// A policy may be omitted when the service cannot safely project the rules.
// Only the explicit wildcard is evidence that there is no local restriction.
export function accessScope(value?: string) {
  if (value === '*') return { key: 'unrestricted' } as const;
  if (value === 'closed' || value === 'restricted') return { key: value } as const;
  const items = typeof value === 'string' ? value.split(',').map(s => s.trim()) : [];
  if (!items.length || items.some(item => !item || item === '*')) return { key: 'unknown' } as const;
  return { key: 'allowList', count: items.length } as const;
}

export function oneOf<T extends string>(keys: readonly T[], value?: string): T | undefined {
  return keys.find(key => key === value);
}

const checks = [
  'bot_connection', 'codex_runtime', 'codex_login', 'work_dir', 'mac_accessibility',
  'mac_screen_recording', 'lark_cli', 'lark_identity', 'lark_skills',
] as const;
const reasons = [
  'standby', 'starting', 'connection_failed', 'identity_unavailable', 'not_loaded', 'ambiguous_binding', 'unknown_binding',
] as const;
const details = [
  ...reasons, 'runtime_unavailable', 'unsupported', 'timeout', 'login_failed', 'directory_unavailable',
  'not_configured', 'not_granted', 'not_probed', 'not_macos', 'missing', 'broken', 'outdated', 'unbound',
  'ambiguous', 'mismatch', 'error', 'profile_pending',
] as const;
const remedies = [
  'check_connection', 'restart_service', 'check_binding', 'check_runtime', 'check_login',
  'check_directory', 'check_permissions', 'check_tools', 'check_profile',
] as const;

export function botReason(bot: Bot) {
  return oneOf(reasons, bot.reason);
}

// Rebuild the report exclusively from known enum values. Never copy the directory,
// identities, user data, raw API errors or unrecognized fields into the clipboard.
export function diagnosticRows(data: DiagnosticCheck[]) {
  return checks.map(id => {
    const matches = data.filter(check => check?.id === id);
    const check = matches.length === 1 ? matches[0] : undefined;
    return {
      id,
      state: oneOf(['ok', 'warning', 'error', 'skipped'], check?.state) || 'unknown',
      detail: oneOf(details, check?.detail),
      remediation: oneOf(remedies, check?.remediation),
    } as const;
  });
}

export function diagnosticReport(data: DiagnosticCheck[]) {
  return diagnosticRows(data).map(({ id, state, detail, remediation }) =>
    [id, state, detail, remediation].filter(Boolean).join(' · '),
  ).join('\n');
}

export type SavedToolCheck = 'checking' | 'verified' | 'unavailable' | 'unknown' | 'stale';

// verify-tools reads disk only. A running profile must have its own evidence,
// even when the saved profile passed verification a moment ago.
export function toolEvidence(bot: Bot, check?: SavedToolCheck, refreshFailed = false) {
  const saved = bot.configured ? check ?? 'unknown' : 'not_configured';
  if (refreshFailed || check === 'stale') return { saved, runtime: 'unknown', restart: false } as const;
  if (bot.loaded === false) return { saved, runtime: 'not_loaded', restart: bot.configured } as const;
  const cached = bot.loaded === true ? oneOf(['ready', 'unavailable'], bot.tools_state) : undefined;
  const runtime = bot.tools_pending && cached !== 'unavailable' ? 'pending' : cached ?? 'unknown';
  return { saved, runtime, restart: !!bot.tools_pending } as const;
}

// Only offer a pasteable command when the server knows the exact default-config
// slot. Restrict project names rather than guessing the operator's shell dialect.
export function repairCommand(bot: Bot) {
  const slot = bot.platform_index;
  if (bot.configured !== true || bot.default_config !== true || !slot || !Number.isSafeInteger(slot) || slot < 1 ||
    !bot.binding_fingerprint || !bot.app_id || bot.reason === 'ambiguous_binding' || bot.reason === 'unknown_binding' ||
    !/^[\p{L}\p{N}_][\p{L}\p{N}_. -]*$/u.test(bot.project) || bot.project.trim() !== bot.project) return;
  return `codex-on-lark lark-cli setup --project "${bot.project}" --platform-index ${slot}`;
}
