package core

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// Keep scheduling and run inspection behind the same management authentication
// as editing a job. The editor's full job definitions are not history DTOs.
func (m *ManagementServer) registerRunRoutes(mux *http.ServeMux, prefix string) {
	mux.HandleFunc(prefix+"/cron/schedules", m.wrap(m.handleCronSchedules))
	mux.HandleFunc(prefix+"/cron/{job}/runs", m.wrap(m.handleCronRuns))
	mux.HandleFunc(prefix+"/cron/{job}/runs/{run}/retry", m.wrap(m.handleRetryCronRun))
}

type cronSchedule struct {
	ID              string     `json:"id"`
	Project         string     `json:"project"`
	Description     string     `json:"description"`
	CronExpr        string     `json:"cron_expr"`
	Enabled         bool       `json:"enabled"`
	Shell           bool       `json:"shell"`
	Silent          bool       `json:"silent"`
	Mute            bool       `json:"mute"`
	Model           string     `json:"model,omitempty"`
	ReasoningEffort string     `json:"reasoning_effort,omitempty"`
	Backend         string     `json:"backend,omitempty"`
	LastRun         *time.Time `json:"last_run,omitempty"`
	LastFailed      bool       `json:"last_failed,omitempty"`
	NextRun         *time.Time `json:"next_run,omitempty"`
}

func (m *ManagementServer) handleCronSchedules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		mgmtError(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	cs := m.cronScheduler
	if cs == nil {
		mgmtError(w, http.StatusServiceUnavailable, "cron scheduler not available")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	mgmtJSON(w, http.StatusOK, map[string]any{"jobs": cs.schedules(r.URL.Query().Get("project"))})
}

func (cs *CronScheduler) schedules(project string) []cronSchedule {
	// Snapshot both the mapping and the live scheduler once, not once per row.
	// Parsing an expression relative to the request time is wrong for @every.
	cs.editMu.Lock()
	defer cs.editMu.Unlock()
	cs.mu.RLock()
	nextByID := make(map[string]time.Time, len(cs.entries))
	entries := cs.cron.Entries()
	byEntry := make(map[cron.EntryID]time.Time, len(entries))
	for _, entry := range entries {
		byEntry[entry.ID] = entry.Next
	}
	for id, entry := range cs.entries {
		nextByID[id] = byEntry[entry]
	}
	cs.mu.RUnlock()

	cs.store.mu.Lock()
	defer cs.store.mu.Unlock()
	out := make([]cronSchedule, 0, len(cs.store.jobs))
	for _, job := range cs.store.jobs {
		if project != "" && project != job.Project {
			continue
		}
		description := strings.TrimSpace(job.Description)
		if job.Exec != "" && strings.Contains(description, strings.TrimSpace(job.Exec)) {
			description = ""
		}
		row := cronSchedule{
			ID: job.ID, Project: job.Project, Description: redactFeedbackText(description),
			CronExpr: job.CronExpr, Enabled: job.Enabled, Shell: job.IsShellJob(),
			Silent: cs.IsSilent(job), Mute: job.Mute,
			Model: redactFeedbackText(job.Model), ReasoningEffort: redactFeedbackText(job.ReasoningEffort), Backend: redactFeedbackText(job.Backend),
		}
		if !job.LastRun.IsZero() {
			last := job.LastRun
			row.LastRun, row.LastFailed = &last, job.LastError != ""
		}
		if next := nextByID[job.ID]; job.Enabled && !next.IsZero() {
			next = next.In(cronDisplayLocation(job.CronExpr))
			row.NextRun = &next
		}
		out = append(out, row)
	}
	return out
}

const cronRunsPageSize = 20

func (m *ManagementServer) cronRunTarget(w http.ResponseWriter, r *http.Request, project string) (*CronJob, *ScheduledHistory) {
	w.Header().Set("Cache-Control", "no-store")
	if m.cronScheduler == nil {
		mgmtError(w, http.StatusServiceUnavailable, "cron scheduler not available")
		return nil, nil
	}
	store := m.cronScheduler.Store()
	job := store.Snapshot(r.PathValue("job"))
	if job == nil || project == "" || job.Project != project {
		mgmtError(w, http.StatusNotFound, "cron job not found")
		return nil, nil
	}
	return job, store.history
}

func (m *ManagementServer) handleCronRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		mgmtError(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	job, history := m.cronRunTarget(w, r, r.URL.Query().Get("project"))
	if job == nil {
		return
	}
	if history == nil {
		mgmtJSON(w, http.StatusOK, map[string]any{"available": false, "runs": []cronRun{}})
		return
	}
	runs, err := queryCronRuns(r.Context(), history.db, job, r.URL.Query().Get("before"), cronRunsPageSize+1)
	if err != nil {
		mgmtError(w, http.StatusServiceUnavailable, "run history unavailable")
		return
	}
	more := len(runs) > cronRunsPageSize
	if more {
		runs = runs[:cronRunsPageSize]
	}
	m.mu.RLock()
	engine := m.engines[job.Project]
	m.mu.RUnlock()
	for i := range runs {
		runs[i].SessionID = runs[i].resultSession(engine)
		// Probe only the latest, proven preflight failure. This shares the
		// read-only manual preflight, not the dispatch or chat creation path.
		runs[i].CanRetry = runs[i].CanRetry && engine != nil && m.cronScheduler.retryReady(job)
	}
	mgmtJSON(w, http.StatusOK, map[string]any{"available": true, "runs": runs, "has_more": more})
}

// The ordinary manual trigger tolerates a legacy, unresolvable target until
// dispatch. Retrying an old attempt must fail closed even in that case.
func (cs *CronScheduler) retryReady(job *CronJob) bool {
	cs.mu.RLock()
	engine := cs.engines[job.Project]
	cs.mu.RUnlock()
	if engine == nil {
		return false
	}
	_, _, _, err := engine.resolvePlatformSessionTarget(job.SessionKey)
	return err == nil && cs.validateManualJob(job) == nil
}

// Match the current agent identity, not a past binding. The Web chat preview
// loads only 200 entries. An empty, evicted or ambiguous answer is not a result.
func (r cronRun) resultSession(engine *Engine) string {
	if engine == nil || r.ccSession == "" || r.agentSession == "" || r.Execution != "succeeded" {
		return ""
	}
	s := engine.sessions.FindByID(r.ccSession)
	if s == nil {
		return ""
	}
	start, startErr := time.Parse(time.RFC3339Nano, r.ExecutionStart)
	end, endErr := time.Parse(time.RFC3339Nano, r.ExecutionFinish)
	if startErr != nil || endErr != nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.AgentSessionID != r.agentSession {
		return ""
	}
	const visible = 200
	var result string
	for _, entry := range s.History[max(0, len(s.History)-visible):] {
		if entry.Timestamp.Before(start) || entry.Timestamp.After(end) || entry.Role != "assistant" || strings.TrimSpace(entry.Content) == "" || isSilentReply(entry.Content) {
			continue
		}
		if result != "" {
			return ""
		}
		result = s.ID
	}
	return result
}

func (m *ManagementServer) handleRetryCronRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		mgmtError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	var req struct {
		Project string `json:"project"`
		Confirm bool   `json:"confirm"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || !req.Confirm {
		mgmtError(w, http.StatusBadRequest, "confirmation required")
		return
	}
	cs := m.cronScheduler
	if cs == nil {
		mgmtError(w, http.StatusServiceUnavailable, "cron scheduler not available")
		return
	}
	// Serialize the snapshot and reservation with edits and removals. The
	// worker subsequently uses only this validated snapshot, as RunJobNow does.
	cs.editMu.Lock()
	defer cs.editMu.Unlock()
	job, history := m.cronRunTarget(w, r, req.Project)
	if job == nil {
		return
	}
	if history == nil {
		mgmtError(w, http.StatusConflict, "run cannot be retried")
		return
	}
	run, err := history.reserveCronRetry(r.Context(), job, r.PathValue("run"), cs.retryReady)
	if errors.Is(err, errCronRetryUnsafe) {
		mgmtError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		mgmtError(w, http.StatusServiceUnavailable, "run history unavailable")
		return
	}
	go cs.runJobAttempt(job, true, run)
	mgmtJSON(w, http.StatusAccepted, map[string]string{"run_id": run.id, "status": "triggered"})
}
