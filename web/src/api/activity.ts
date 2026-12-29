import api from './client';

export type TaskState = 'starting' | 'running' | 'approval' | 'input' | 'recovering' | 'stopping' | 'completed' | 'failed' | 'stopped';

export interface TaskActivity {
  project: string;
  session_id: string;
  platform: string;
  binding_fingerprint?: string;
  label?: string;
  scoped?: boolean;
  state: TaskState;
  started_at?: string;
  updated_at?: string;
  finished_at?: string;
  queued: number;
}

export interface BotActivity {
  project: string;
  platform: string;
  binding_fingerprint: string;
  received_at?: string;
  submitted_at?: string;
  replied_at?: string;
  failure_stage?: string;
  failed_at?: string;
}

export interface ActivitySnapshot {
  queued_total?: number;
  tasks: TaskActivity[];
  recent: TaskActivity[];
  bots: BotActivity[];
}

export interface RecentSession {
  project: string;
  id: string;
  platform?: string;
  updated_at: string;
}

export const recentSessions = (signal?: AbortSignal) =>
  api.get<{ sessions: RecentSession[] }>('/activity/sessions', undefined, { signal });

export const getActivity = (signal?: AbortSignal) =>
  api.get<ActivitySnapshot>('/activity', undefined, { signal });

// A same-origin authenticated fetch keeps management credentials out of URLs.
// The server only invalidates a snapshot. Never interpret data as an action.
export async function watchActivity(signal: AbortSignal, invalidate: () => void) {
  const response = await fetch('/api/v1/activity/events', {
    signal, cache: 'no-store', redirect: 'error',
    headers: { Accept: 'text/event-stream', Authorization: `Bearer ${api.getToken()}` },
  });
  if (!response.ok || !response.body || !response.headers.get('content-type')?.startsWith('text/event-stream')) {
    await response.body?.cancel();
    return;
  }
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
  let pending = '';
  try {
    while (!signal.aborted) {
      const { value, done } = await reader.read();
      if (done) return;
      const lines = (pending + value).split('\n');
      pending = lines.pop() || '';
      if (pending.length > 256) return;
      if (lines.some(line => line.trim() === 'data: changed')) invalidate();
    }
  } finally {
    reader.releaseLock();
  }
}
