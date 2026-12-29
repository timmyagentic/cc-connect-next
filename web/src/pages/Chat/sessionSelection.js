/**
 * Pick the persistent session used by the default Web chat transport.
 * External IM sessions remain available in the drawer, but must never be
 * rendered as if they were the Web session unless the user selects one.
 *
 * @template {{ session_key: string, active?: boolean, can_continue?: boolean }} T
 * @param {readonly T[]} sessions
 * @param {string} webSessionKey
 * @returns {T | null}
 */
export function selectDefaultWebSession(sessions, webSessionKey) {
  const matching = sessions.filter((s) => s.session_key === webSessionKey && s.can_continue !== false);
  return matching.find((session) => session.active === true) ?? matching.find((session) => session.active == null) ?? null;
}

export class SessionSelectionError extends Error {
  constructor(code) {
    super(code);
    this.code = code;
  }
}

// Only an absent parameter opens Web chat. Empty or ambiguous links are invalid previews.
export function readSessionId(search) {
  const ids = new URLSearchParams(search).getAll('session');
  if (!ids.length) return null;
  return ids.length === 1 ? ids[0] : '';
}

function requireSameSession(target, detail) {
  if (!detail || detail.id !== target.id || detail.session_key !== target.session_key) {
    throw new SessionSelectionError('changed');
  }
}

export function requireActiveSession(target, detail) {
  requireSameSession(target, detail);
  if (!detail.session_key || detail.active !== true || detail.can_continue === false) throw new SessionSelectionError('changed');
}

// Follow an acknowledged choice on this connection, never a different client's
// activation discovered through polling, a reply, or a changed list position.
export function confirmsSelection(frame, project, key, previousId) {
  return frame.type === 'session_selected' && frame.project === project && frame.session_key === key &&
    frame.previous_session_id === previousId && typeof frame.session_id === 'string' && frame.session_id !== '' &&
    (previousId ? frame.reason === 'new' || frame.reason === 'switch' : frame.reason === 'created');
}

// Navigation and the drawer use only this read path, even for the already active session.
export async function loadChatSession(project, sessions, requestedId, getSession) {
  const preview = requestedId !== null;
  const target = preview
    ? sessions.find((s) => requestedId && s.id === requestedId)
    : selectDefaultWebSession(sessions, `bridge:web-admin:${project}`);
  if (!target) {
    if (preview) throw new SessionSelectionError('unavailable');
    return null;
  }
  const detail = await getSession(project, target.id, 200);
  requireSameSession(target, detail);
  if (!preview) {
    if (detail.can_continue === false) return null;
    requireActiveSession(target, detail);
  }
  return detail;
}

export function isSwitchBusy(sessions, target) {
  return target.busy === true || sessions.some((s) =>
    s.session_key === target.session_key && s.active && s.busy);
}

/**
 * Explicit continuation only. The bridge routes by session_key, so activate
 * first, then fetch the authoritative history for that id.
 *
 * @template {{ id: string, session_key: string }} T
 * @template R
 * @param {string} projectName
 * @param {T} session
 * @param {(project: string, sessionKey: string, sessionID: string) => Promise<unknown>} switchSession
 * @param {(project: string, sessionID: string, historyLimit: number) => Promise<R>} getSession
 * @returns {Promise<R>}
 */
export async function loadSelectedSession(projectName, session, switchSession, getSession) {
  await switchSession(projectName, session.session_key, session.id);
  return getSession(projectName, session.id, 200);
}

export async function activatePreview(project, target, { signal, getConfig, switchSession, getSession }) {
  if (!target.session_key || target.can_continue === false) throw new SessionSelectionError('unavailable');
  if (target.busy) throw new SessionSelectionError('busy');
  const bridgeCfg = await getConfig();
  signal.throwIfAborted();
  if (!bridgeCfg) throw new SessionSelectionError('bridgeRequired');

  const detail = await loadSelectedSession(project, target, async (name, key, id) => {
    // A POST already in flight may succeed after navigation. Never retry or
    // compensate it automatically, and never grant write access to a stale view.
    const result = await switchSession(name, key, id);
    signal.throwIfAborted();
    if (result?.active_session_id !== id) throw new SessionSelectionError('changed');
  }, getSession);
  signal.throwIfAborted();
  requireActiveSession(target, detail);
  return { detail, bridgeCfg };
}
