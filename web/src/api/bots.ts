import api from './client';

export interface BotBinding {
  project: string;
  platform: string;
  binding_fingerprint: string;
}

export interface Bot extends BotBinding {
  name: string;
  app_id: string;
  avatar_url?: string;
  open_url?: string;
  work_dir: string;
  configured: boolean;
  loaded: boolean;
  state: 'ready' | 'standby' | 'starting' | 'unavailable' | 'not_loaded' | 'unknown';
  reason?: string;
  allow_from?: string;
  allow_chat?: string;
  group_context?: boolean;
  thread_isolation?: string;
  group_only?: boolean;
  group_reply_all?: boolean;
  group_reply_all_chat_count?: number;
  group_shared_session?: boolean;
  settings_pending?: boolean;
  platform_index?: number;
  default_config?: boolean;
  tools_state?: 'ready' | 'unavailable' | 'unknown';
  tools_pending?: boolean;
}

export interface DiagnosticCheck {
  id: string;
  state: 'ok' | 'warning' | 'error' | 'unknown' | 'skipped';
  detail?: string;
  remediation?: string;
}

export function listBots(signal?: AbortSignal): Promise<{ bots: Bot[] }> {
  return api.get('/bots', undefined, { signal });
}

export function runDiagnostics(
  { project, platform, binding_fingerprint }: BotBinding,
  signal: AbortSignal,
): Promise<{ checks: DiagnosticCheck[] }> {
  // Never post the whole bot, which can include directory and access rules.
  return api.post('/diagnostics', { project, platform, binding_fingerprint }, { signal });
}
