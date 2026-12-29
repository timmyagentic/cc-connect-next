import type { Session, SessionDetail, getSession, switchSession } from '@/api/sessions';
import type { BridgeConfig, SessionSelected } from '@/hooks/useBridgeSocket';

export class SessionSelectionError extends Error {
  code: 'changed' | 'unavailable' | 'bridgeRequired' | 'busy';
}

export function readSessionId(search: string): string | null;
export function loadChatSession(project: string, sessions: Session[], requestedId: string | null, read: typeof getSession): Promise<SessionDetail | null>;
export function requireActiveSession(target: Pick<Session, 'id' | 'session_key'>, detail: SessionDetail): void;
export function confirmsSelection(frame: SessionSelected, project: string, key: string, previousId: string): boolean;
export function isSwitchBusy(sessions: Session[], target: Session): boolean;
export function activatePreview(project: string, target: Session, options: {
  signal: AbortSignal;
  getConfig: () => Promise<BridgeConfig | null>;
  switchSession: typeof switchSession;
  getSession: typeof getSession;
}): Promise<{ detail: SessionDetail; bridgeCfg: BridgeConfig }>;

export interface SessionKeyRecord {
  session_key: string;
  active?: boolean;
  can_continue?: boolean;
}

export function selectDefaultWebSession<T extends SessionKeyRecord>(
  sessions: readonly T[],
  webSessionKey: string,
): T | null;

export function loadSelectedSession<T extends SessionKeyRecord & { id: string }, R>(
  projectName: string,
  session: T,
  switchSession: (project: string, sessionKey: string, sessionID: string) => Promise<unknown>,
  getSession: (project: string, sessionID: string, historyLimit: number) => Promise<R>,
): Promise<R>;
