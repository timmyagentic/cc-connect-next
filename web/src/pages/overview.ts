import type { ActivitySnapshot, TaskActivity } from '../api/activity';
import type { Bot } from '../api/bots';

export function inspectSession(project: string, id: string) {
  return `/chat/${encodeURIComponent(project)}?${new URLSearchParams({ session: id })}`;
}

export function turnDestination(task: TaskActivity) {
  if (!task.project || !task.session_id || task.scoped) return null;
  return inspectSession(task.project, task.session_id);
}

export function summarizeActivity(snapshot?: ActivitySnapshot, bots?: Bot[]) {
  const active = snapshot?.tasks;
  const attention = active?.filter(task => task.state === 'approval' || task.state === 'input');
  const executing = active?.filter(task => task.state !== 'approval' && task.state !== 'input');
  const queue = snapshot?.queued_total ?? active?.reduce((total, task) => total + task.queued, 0);
  const issues = bots?.filter(b => !b.configured || !b.loaded || b.state !== 'ready' || b.tools_state === 'unavailable' || b.settings_pending);
  const online = bots?.filter(b => b.configured && b.loaded && b.state === 'ready').length;
  return { attention, executing, queue, issues, online };
}

export function elapsed(seconds: number) {
  if (!Number.isFinite(seconds) || seconds < 0) return '—';
  const s = Math.floor(seconds);
  return [Math.floor(s / 3600), Math.floor((s % 3600) / 60), s % 60]
    .slice(s >= 3600 ? 0 : 1).map(n => String(n).padStart(2, '0')).join(':');
}
