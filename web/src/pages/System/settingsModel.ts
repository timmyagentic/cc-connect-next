import type { ApplyReport, GlobalSettings, SettingsPatch, SettingsSnapshot } from '@/api/settings';
import { globalSettingsContract as contract } from '../../generated/configContract.ts';

export type Field = { key: keyof GlobalSettings; label: string; hint?: boolean } & (
  | { options: readonly string[] }
  | { min: number }
  | { toggle: true }
);

// Only these fields are editable. GET can also include settings owned by other clients.
export const groups: { title: string; fields: Field[] }[] = [
  { title: 'general', fields: [
    { key: 'language', label: 'language', options: contract.language.allowedValues },
    { key: 'attachment_send', label: 'attachmentSend', hint: true, options: ['', ...contract.attachmentSend.allowedValues] },
    { key: 'idle_timeout_mins', label: 'idleTimeout', hint: true, min: 0 },
  ] },
  { title: 'display', fields: [
    { key: 'thinking_messages', label: 'thinkingMessages', hint: true, toggle: true },
    { key: 'thinking_max_len', label: 'thinkingMaxLen', hint: true, min: 0 },
    { key: 'tool_messages', label: 'toolMessages', hint: true, toggle: true },
    { key: 'tool_max_len', label: 'toolMaxLen', hint: true, min: 0 },
  ] },
  { title: 'streamPreview', fields: [
    { key: 'stream_preview_enabled', label: 'streamPreviewEnabled', hint: true, toggle: true },
    { key: 'stream_preview_interval_ms', label: 'streamPreviewInterval', hint: true, min: 0 },
  ] },
  { title: 'rateLimit', fields: [
    { key: 'rate_limit_max_messages', label: 'rlMaxMessages', hint: true, min: 0 },
    { key: 'rate_limit_window_secs', label: 'rlWindowSecs', hint: true, min: 1 },
  ] },
  { title: 'log', fields: [{ key: 'log_level', label: 'logLevel', options: contract.logLevel.allowedValues }] },
];

export const fields = groups.flatMap(group => group.fields);

// The management API accepts int32 values and converts idle time to nanoseconds.
export const maxValue = (field: Field) => field.key === 'idle_timeout_mins' ? 153722867 : 2147483647;

export function validField(field: Field, value: unknown) {
  if ('options' in field) return typeof value === 'string' && field.options.includes(value);
  if ('min' in field) return typeof value === 'number' && Number.isSafeInteger(value) && value >= field.min && value <= maxValue(field);
  return typeof value === 'boolean';
}

export function validSettings(value: SettingsSnapshot | null): value is SettingsSnapshot {
  if (!value || typeof value.revision !== 'string' || !value.revision.trim()) return false;
  return fields.every(field => validField(field, value[field.key]));
}

export function settingsPatch(saved: SettingsSnapshot | null, draft: SettingsSnapshot | null): SettingsPatch | null {
  if (!validSettings(saved) || !validSettings(draft)) return null;
  const changes = fields.filter(({ key }) => saved[key] !== draft[key]);
  if (!changes.length) return null;
  return { revision: saved.revision, ...Object.fromEntries(changes.map(({ key }) => [key, draft[key]])) };
}

export const modes = ['live', 'reload', 'restart'] as const;

export function validSave(result: SettingsSnapshot & { apply: ApplyReport }, patch: SettingsPatch) {
  if (!validSettings(result) || !modes.every(mode => Array.isArray(result.apply?.[mode]))) return false;
  const reported = modes.flatMap(mode => result.apply[mode]);
  const edited = fields.filter(field => field.key in patch);
  return reported.length === edited.length && edited.every(({ key }) => {
    // Clearing attachment_send reads back as its effective default.
    const expected = key === 'attachment_send' && patch[key] === '' ? contract.attachmentSend.defaultValue : patch[key];
    return reported.includes(key) && result[key] === expected;
  });
}

// Never render the unparsed response. Older servers may ignore the redacted query flag.
export function readSummary(data: { redacted: boolean; content: string }) {
  if (data?.redacted !== true || typeof data.content !== 'string') throw new Error('Invalid summary');
  const summary = JSON.parse(data.content);
  if (!summary || typeof summary !== 'object' || Array.isArray(summary)) throw new Error('Invalid summary');
  for (const [key, value] of Object.entries(summary)) {
    const field = fields.find(item => item.key === key);
    if (!field || !validField(field, value)) throw new Error('Unexpected summary field');
  }
  return JSON.stringify(summary, null, 2);
}
