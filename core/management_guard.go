package core

import (
	"errors"
	"slices"
)

// reserveIdleWindow uses the same admission lock as normal, scheduled and update
// work. A status read followed by a channel send alone races a newly admitted turn.
// Usually all engines share a coordinator. Never wait for an active turn here.
func (m *ManagementServer) reserveIdleWindow() (func(bool), bool) {
	m.mu.RLock()
	seen := make(map[*UpdateCoordinator]bool)
	var coordinators []*UpdateCoordinator
	for _, e := range m.engines {
		if e == nil {
			continue
		}
		c := e.updates()
		if !seen[c] {
			seen[c] = true
			coordinators = append(coordinators, c)
		}
	}
	m.mu.RUnlock()
	reserved := coordinators[:0]
	release := func(restarting bool) {
		for _, c := range reserved {
			c.mu.Lock()
			c.restartPending = restarting
			c.draining = restarting
			c.signalLocked()
			c.mu.Unlock()
		}
	}
	for _, c := range coordinators {
		c.mu.Lock()
		if c.active != 0 || c.draining || c.restartPending || c.operation != nil {
			c.mu.Unlock()
			release(false)
			return nil, false
		}
		c.draining = true
		c.restartPending = true
		c.signalLocked()
		c.mu.Unlock()
		reserved = append(reserved, c)
	}
	return release, true
}

var (
	errManagementBusy           = errors.New("session busy")
	errManagementSessionMissing = errors.New("session not found")
	ErrSettingsChanged          = errors.New("settings changed; refresh before saving")
)

// Management IDs belong to the root store. Workspace routing either chooses
// another store (which can reuse the same ID) or consumes input for setup.
// A GET must not resolve, initialize or bind a workspace to find out which.
func (e *Engine) managementSessionRoutable(key string) bool {
	return key != "" && !e.multiWorkspace && e.sendWorkDirForSession(key) == ""
}

// A browser that opened an empty chat must not silently adopt a session
// selected by a different client since the page was loaded.
func (sm *SessionManager) createFirstSession(key string) *Session {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if sm.activeSession[key] != "" {
		return nil
	}
	s := sm.createLocked(key, "default")
	_ = sm.saveLocked() // Same best-effort persistence as GetOrCreateActive.
	return s
}

// The caller reserves the update coordinator's idle window through cleanup.
// Select an exact, project-local ID, never a display name or a row number.
func (e *Engine) switchManagementSession(key, id string) (*Session, error) {
	sm := e.sessions
	if !e.managementSessionRoutable(key) {
		return nil, errManagementSessionMissing
	}
	// A pending turn must never get redirected while its input is being adopted.
	// Capture the previous state; cleanup must never tear down a newer generation.
	ik := e.interactiveKeyForSessionKey(key)
	e.interactiveMu.Lock()
	prev := e.interactiveStates[ik]
	closing := e.sessionClosePending(ik)
	e.interactiveMu.Unlock()
	if closing {
		return nil, errManagementBusy
	}
	target, changed, err := sm.switchManagementID(key, id)
	if err == nil && changed && prev != nil {
		e.cleanupInteractiveState(ik, prev)
		// /stop can detach the same state for asynchronous close. Keep the
		// admission fence until that close finishes too.
		if e.sessionClosePending(ik) && !e.awaitSessionClose(ik) {
			return nil, errors.New("session close did not finish")
		}
	}
	return target, err
}

func (sm *SessionManager) switchManagementID(key, id string) (*Session, bool, error) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	s := sm.sessions[id]
	if s == nil || !slices.Contains(sm.userSessions[key], id) {
		return nil, false, errManagementSessionMissing
	}
	prior := sm.activeSession[key]
	if old := sm.sessions[prior]; s.Busy() || (old != nil && old.Busy()) {
		return nil, false, errManagementBusy
	}
	if prior == id {
		return s, false, nil
	}
	s.mu.Lock()
	activated := s.ExplicitActivatedAt
	s.mu.Unlock()
	sm.activeSession[key] = id
	s.MarkExplicitlyActivated()
	if err := sm.saveLocked(); err != nil {
		if prior == "" {
			delete(sm.activeSession, key)
		} else {
			sm.activeSession[key] = prior
		}
		s.mu.Lock()
		s.ExplicitActivatedAt = activated
		s.mu.Unlock()
		return nil, false, err
	}
	return s, true, nil
}
