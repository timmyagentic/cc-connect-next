import api from './client';

export interface GlobalSettings {
  language: string;
  attachment_send: string;
  log_level: string;
  idle_timeout_mins: number;
  thinking_messages: boolean;
  thinking_max_len: number;
  tool_messages: boolean;
  tool_max_len: number;
  stream_preview_enabled: boolean;
  stream_preview_interval_ms: number;
  rate_limit_max_messages: number;
  rate_limit_window_secs: number;
}

export type SettingsSnapshot = GlobalSettings & { revision: string };
export type SettingsPatch = Partial<GlobalSettings> & { revision: string };
export type ApplyReport = Record<'live' | 'reload' | 'restart', string[]>;

const readOptions = (signal: AbortSignal) => ({ signal: AbortSignal.any([signal, AbortSignal.timeout(15000)]) });
export const getGlobalSettings = (signal: AbortSignal) =>
  api.get<SettingsSnapshot>('/settings', undefined, readOptions(signal));
export const updateGlobalSettings = (body: SettingsPatch) =>
  api.request<SettingsSnapshot & { apply: ApplyReport }>('PATCH', '/settings', body, undefined, { signal: AbortSignal.timeout(15000) });
export const getConfigSummary = (signal: AbortSignal) =>
  api.get<{ redacted: true; content: string }>('/config?redacted=1', undefined, readOptions(signal));
