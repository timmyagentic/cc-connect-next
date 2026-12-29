import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import { getSession, listSessions, switchSession, type Session, type SessionDetail } from '@/api/sessions';
import { fetchBridgeConfig, type BridgeConfig, type SessionSelected } from '@/hooks/useBridgeSocket';
import {
  activatePreview, confirmsSelection, isSwitchBusy, loadChatSession, requireActiveSession, SessionSelectionError,
} from './sessionSelection.js';

interface View {
  phase: 'loading' | 'failed' | 'preview' | 'switching' | 'live';
  sessions: Session[];
  detail: SessionDetail | null;
  bridgeCfg: BridgeConfig | null;
  issue?: string;
}

const initial: View = { phase: 'loading', sessions: [], detail: null, bridgeCfg: null };

function failure(error: unknown, fallback: string) {
  if (error instanceof SessionSelectionError) return error.code;
  if (error instanceof ApiError) {
    if (error.status === 403) return 'restricted';
    if (error.status === 404) return 'unavailable';
    if (error.status === 409) return 'busy';
  }
  return fallback;
}

// A browser back/forward navigation can unmount the view while a switch POST
// is in flight. Read the next active Web session only after that POST settles.
const pendingSwitches = new Map<string, Promise<void>>();

export function useChatSession(project: string, requestedId: string | null) {
  const [view, setView] = useState<View>(initial);
  const [sending, setSending] = useState(false);
  const sendingRef = useRef(false);
  const [confirming, setConfirming] = useState(false);
  const confirmedId = useRef<string | undefined>(undefined);
  const revision = useRef(0);
  const lifetime = useRef<AbortSignal | null>(null);

  useLayoutEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    lifetime.current = signal;
    async function load() {
      let sessions: Session[] = [];
      try {
        await pendingSwitches.get(project);
        signal.throwIfAborted();
        const result = await listSessions(project, signal);
        sessions = [...result.sessions].sort((a, b) =>
          (b.updated_at || b.created_at || '').localeCompare(a.updated_at || a.created_at || ''));
        const detail = await loadChatSession(project, sessions, requestedId,
          (name, id, limit) => getSession(name, id, limit, signal));
        signal.throwIfAborted();
        // Registering another Web bridge replaces the existing adapter. A
        // preview must not even connect, including previews of Web history.
        const preview = requestedId !== null;
        const bridgeCfg = preview ? null : await fetchBridgeConfig();
        if (!signal.aborted) setView({ phase: preview ? 'preview' : 'live', sessions, detail, bridgeCfg });
      } catch (error) {
        if (!signal.aborted) setView({ ...initial, sessions, phase: 'failed', issue: failure(error, 'loadFailed') });
      }
    }
    void load();
    return () => controller.abort();
  }, [project, requestedId]);

  const { phase, sessions, detail } = view;
  const busy = detail && isSwitchBusy(sessions, detail);

  function continueSession() {
    const signal = lifetime.current;
    if (!signal || signal.aborted || phase !== 'preview' || !detail || busy || pendingSwitches.has(project)) return;
    setView({ ...view, phase: 'switching', issue: undefined });
    const pending = activatePreview(project, detail, {
      signal, getConfig: fetchBridgeConfig, switchSession,
      getSession: (name, id, limit) => getSession(name, id, limit, signal),
    }).then((result) => {
      if (!signal.aborted) setView({ phase: 'live', sessions, ...result });
    }).catch((error) => {
      if (signal.aborted) return;
      const issue = failure(error, 'switchFailed');
      if (issue === 'restricted' || issue === 'unavailable' || issue === 'changed') {
        setView({ ...initial, phase: 'failed', sessions, issue });
      } else {
        setView({ ...view, issue });
      }
    }).finally(() => { pendingSwitches.delete(project); });
    pendingSwitches.set(project, pending);
  }

  const sessionChanged = useCallback(() => {
    revision.current++;
    setConfirming(false);
    setView((current) => ({ ...initial, phase: 'failed', sessions: current.sessions, issue: 'changed' }));
  }, []);

  // A first /new can produce consecutive created + new confirmations. Apply
  // their IDs in wire order but commit only the latest verified history.
  const sessionSelected = useCallback(async (frame: SessionSelected) => {
    const signal = lifetime.current;
    if (phase !== 'live' || !signal || signal.aborted) return;
    const key = detail?.session_key ?? `bridge:web-admin:${project}`;
    if (!confirmsSelection(frame, project, key, confirmedId.current ?? detail?.id ?? '')) {
      sessionChanged();
      return;
    }
    confirmedId.current = frame.session_id;
    const version = ++revision.current;
    setConfirming(true);
    try {
      const next = await getSession(project, frame.session_id, 200, signal);
      if (signal.aborted || revision.current !== version) return;
      requireActiveSession({ id: frame.session_id, session_key: key }, next);
      // Messages for fresh sessions are already being streamed locally.
      const selected = frame.reason === 'switch' ? next : { ...next, history: [] };
      setView(current => ({ ...current, detail: selected, sessions: [next, ...current.sessions.filter(s => s.id !== next.id)] }));
      setConfirming(false);
    } catch {
      if (!signal.aborted && revision.current === version) sessionChanged();
    }
  }, [phase, project, detail, sessionChanged]);

  // The preflight protects older daemons. A supporting Bridge additionally
  // checks expected_session_id at dispatch if the mapping changed in transit.
  async function sendIfCurrent(send: () => void) {
    const signal = lifetime.current;
    if (!signal || signal.aborted || phase !== 'live' || confirming || sendingRef.current) return;
    const version = revision.current;
    sendingRef.current = true;
    setSending(true);
    try {
      if (detail) requireActiveSession(detail, await getSession(project, detail.id, 1, signal));
      if (!signal.aborted && revision.current === version) send();
    } catch (error) {
      if (!signal.aborted && revision.current === version) setView({ ...initial, phase: 'failed', sessions, issue: failure(error, 'verifyFailed') });
    } finally {
      sendingRef.current = false;
      if (!signal.aborted) setSending(false);
    }
  }

  return { ...view, busy, continueSession, sending, sendIfCurrent, sessionChanged, sessionSelected, confirming };
}
