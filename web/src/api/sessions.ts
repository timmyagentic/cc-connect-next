import api from './client';

export interface LastMessage {
  role: string;
  content: string;
  timestamp: string;
}

export interface Session {
  id: string;
  session_key: string;
  name: string;
  platform: string;
  agent_type: string;
  active: boolean;
  live: boolean;
  busy: boolean;
  can_continue?: boolean;
  created_at: string;
  updated_at: string;
  history_count: number;
  last_message: LastMessage | null;
  supports_scheduled_delivery?: boolean;
  scheduled_delivery_reason?: string;
  user_name?: string;
  chat_name?: string;
}

export interface SessionDetail extends Session {
  agent_session_id: string;
  history: { role: string; content: string; timestamp: string }[];
}

function sessionsPath(project: string) {
  // The management router splits the decoded path at '/' before resolving the project.
  if (!project || project === '.' || project === '..' || project.includes('/')) throw new Error('Invalid project');
  return `/projects/${encodeURIComponent(project)}/sessions`;
}

export const listSessions = (project: string, signal?: AbortSignal) =>
  api.get<{ sessions: Session[]; active_keys: Record<string, string> }>(sessionsPath(project), undefined, { signal });
export const getSession = (project: string, id: string, historyLimit?: number, signal?: AbortSignal) =>
  api.get<SessionDetail>(`${sessionsPath(project)}/${encodeURIComponent(id)}`, historyLimit ? { history_limit: String(historyLimit) } : undefined, { signal });
export const switchSession = (project: string, sessionKey: string, sessionId: string) =>
  api.post<{ message: string; active_session_id: string }>(`${sessionsPath(project)}/switch`, {
    session_key: sessionKey,
    session_id: sessionId,
  });
