package core

import (
	"net/http"
	"slices"
	"strings"
	"time"
)

// Keep the landing page independent of /sessions, which returns message
// previews for every conversation in a project. Omit titles and aliases:
// both can contain the first user message.
type recentSessionRef struct {
	Project  string    `json:"project"`
	ID       string    `json:"id"`
	Platform string    `json:"platform,omitempty"`
	Updated  time.Time `json:"updated_at"`
}

func (m *ManagementServer) handleRecentSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		mgmtError(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	m.mu.RLock()
	managers := make(map[string]*SessionManager, len(m.engines))
	for name, e := range m.engines {
		managers[name] = e.sessions
	}
	m.mu.RUnlock()
	const limit = 6
	refs := make([]recentSessionRef, 0, limit+1)
	for name, sm := range managers {
		keys, _ := sm.SessionKeyMap()
		for _, s := range sm.AllSessions() {
			if r.Context().Err() != nil {
				return
			}
			s.mu.Lock()
			id, aid, updated := s.ID, s.AgentSessionID, s.UpdatedAt
			empty := len(s.History) == 0 && aid == ""
			s.mu.Unlock()
			if keys[id] == "" || empty || (len(refs) == limit && updated.Before(refs[limit-1].Updated)) {
				continue
			}
			ref := recentSessionRef{Project: name, ID: id, Platform: extractPlatformName(keys[id]), Updated: updated}
			idx, _ := slices.BinarySearchFunc(refs, ref, func(a, b recentSessionRef) int {
				if cmp := b.Updated.Compare(a.Updated); cmp != 0 {
					return cmp
				}
				if cmp := strings.Compare(a.Project, b.Project); cmp != 0 {
					return cmp
				}
				return strings.Compare(a.ID, b.ID)
			})
			refs = slices.Insert(refs, idx, ref)
			if len(refs) > limit {
				refs = refs[:limit]
			}
		}
	}
	mgmtJSON(w, http.StatusOK, map[string]any{"sessions": refs})
}
