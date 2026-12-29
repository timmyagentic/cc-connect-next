package core

import (
	"io"
	"net/http"
	"sort"
	"time"
)

// An allowlist, not a projection of Session or feedback diagnostics. Even a
// session name may be derived from the user's first prompt.
type activityTask struct {
	Project   string `json:"project"`
	SessionID string `json:"session_id"`
	activityRoute
	Scoped     bool      `json:"scoped,omitempty"`
	Label      string    `json:"label,omitempty"`
	State      string    `json:"state"`
	StartedAt  time.Time `json:"started_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
	Queued     int       `json:"queued"`
}

type activityBot struct {
	Project string `json:"project"`
	activityRoute
	ReceivedAt   time.Time `json:"received_at,omitzero"`
	SubmittedAt  time.Time `json:"submitted_at,omitzero"`
	RepliedAt    time.Time `json:"replied_at,omitzero"`
	FailureStage string    `json:"failure_stage,omitempty"`
	FailedAt     time.Time `json:"failed_at,omitzero"`
}

type activityOverview struct {
	QueuedTotal int            `json:"queued_total"`
	Tasks       []activityTask `json:"tasks"`
	Recent      []activityTask `json:"recent"`
	Bots        []activityBot  `json:"bots"`
}

func (m *ManagementServer) registerActivityRoutes(mux *http.ServeMux, prefix string) {
	mux.HandleFunc(prefix+"/activity", m.wrap(m.handleActivity))
	mux.HandleFunc(prefix+"/activity/events", m.wrap(m.handleActivityEvents))
}

// The stream never carries a snapshot or identifiers. Subscribe before the
// first flush so a client fetching its initial snapshot cannot miss a change.
func (m *ManagementServer) handleActivityEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		mgmtError(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	changes := make(chan struct{}, 1)
	m.mu.RLock()
	for _, e := range m.engines {
		if e != nil {
			e.activity.subscribe(changes)
			defer e.activity.unsubscribe(changes)
		}
	}
	m.mu.RUnlock()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	for {
		if _, err := io.WriteString(w, "data: changed\n\n"); err != nil {
			return
		}
		if err := controller.Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-changes:
		}
		// A one-shot window coalesces streaming deltas without delaying the
		// first event, spinning when idle or starving a continuously busy UI.
		select {
		case <-r.Context().Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
		select {
		case <-changes:
		default:
		}
	}
}

func (m *ManagementServer) handleActivity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		mgmtError(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	out := activityOverview{Tasks: []activityTask{}, Recent: []activityTask{}, Bots: []activityBot{}}
	m.mu.RLock()
	for project, e := range m.engines {
		if e != nil {
			e.activity.snapshot(project, &out)
		}
	}
	m.mu.RUnlock()
	sort.Slice(out.Tasks, func(i, j int) bool { return out.Tasks[i].StartedAt.After(out.Tasks[j].StartedAt) })
	sort.Slice(out.Recent, func(i, j int) bool { return out.Recent[i].FinishedAt.After(out.Recent[j].FinishedAt) })
	if len(out.Recent) > recentActivityLimit {
		out.Recent = out.Recent[:recentActivityLimit]
	}
	sort.Slice(out.Bots, func(i, j int) bool {
		a, b := out.Bots[i], out.Bots[j]
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		if a.Platform != b.Platform {
			return a.Platform < b.Platform
		}
		return a.BindingFingerprint < b.BindingFingerprint
	})
	mgmtJSON(w, http.StatusOK, out)
}
