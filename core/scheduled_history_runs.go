package core

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// A receipt is positive evidence at a specific boundary. In particular, an
// absent execution_started_at (possibly a failed write) cannot authorize a
// retry. The additive table leaves v1 runs without a receipt unconfirmed.
func (r *scheduledRun) recordReceipt(preflight, terminal, delivery string) {
	if r == nil {
		return
	}
	_, err := r.history.db.Exec(`INSERT INTO run_receipts
 (run_id,preflight_error,terminal_status,delivery_status) VALUES(?,?,?,?)`, r.id, preflight, terminal, delivery)
	historyWarning("record scheduled receipt", err)
}

// Capture the agent's own terminal result separately: a failed final send can
// prevent the engine from committing the turn without undoing the agent's work.
func (r *scheduledRun) recordTurnDelivery(d *turnDelivery, cause error) {
	if r == nil {
		return
	}
	terminal := "succeeded"
	if cause != nil {
		terminal = "failed"
	}
	_, muted := d.platform.(*mutePlatform)
	delivery := "sent"
	switch {
	case muted || d.isSilent:
		delivery = "muted"
	case !d.completed:
		delivery = "unconfirmed"
	case !d.replied:
		// The finalizer can succeed without sending any terminal content.
		delivery = "unknown"
	}
	r.recordReceipt("", terminal, delivery)
}

func (r *scheduledRun) recordShellDelivery(p Platform, err error) {
	if r == nil {
		return
	}
	status := "sent"
	if _, muted := p.(*mutePlatform); muted {
		status = "muted"
	} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		status = "unknown"
	} else if err != nil {
		status = "unconfirmed"
	}
	r.recordReceipt("", "", status)
}

// Expose only native observations and fixed reason codes. Diagnostics can
// contain command output even after credential redaction; never return them.
type cronRun struct {
	ID              string `json:"run_id"`
	Trigger         string `json:"trigger"`
	StartedAt       string `json:"started_at"`
	FinishedAt      string `json:"scheduler_finished_at,omitempty"`
	WaitMS          *int64 `json:"scheduler_duration_ms,omitempty"`
	Scheduler       string `json:"scheduler_status"`
	Execution       string `json:"execution_status"`
	ExecutionStart  string `json:"execution_started_at,omitempty"`
	ExecutionFinish string `json:"execution_finished_at,omitempty"`
	ExecutionMS     *int64 `json:"execution_duration_ms,omitempty"`
	Terminal        string `json:"terminal_status,omitempty"`
	Delivery        string `json:"delivery_status"`
	Reason          string `json:"reason,omitempty"`
	SessionID       string `json:"session_id,omitempty"`
	CanRetry        bool   `json:"can_retry"`

	ccSession, agentSession string
}

type runQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func runValue(value string, known ...string) string {
	if slices.Contains(known, value) {
		return value
	}
	return "unknown"
}

func queryCronRuns(ctx context.Context, db runQuerier, job *CronJob, before string, limit int) ([]cronRun, error) {
	// Use insertion order, not a lexical sort of variable-precision RFC3339Nano
	// timestamps. The cursor must itself belong to this project and task.
	rows, err := db.QueryContext(ctx, `SELECT r.run_id,r.trigger,r.started_at,
 COALESCE(r.scheduler_finished_at,''),r.scheduler_duration_ms,r.scheduler_status,
 r.execution_status,COALESCE(r.execution_started_at,''),COALESCE(r.execution_finished_at,''),r.execution_duration_ms,
 COALESCE(f.terminal_status,''),COALESCE(f.delivery_status,''),COALESCE(f.preflight_error,''),
 COALESCE(r.cc_session_id,''),COALESCE(r.agent_session_id,''),r.version_id,
 COALESCE(substr(r.execution_error,1,256),''),
 CASE WHEN f.preflight_error<>'' THEN EXISTS (
  SELECT 1 FROM runs active WHERE active.kind='cron' AND active.project=r.project AND active.job_id=r.job_id
  AND (active.scheduler_status='running' OR active.execution_status='running')
 ) ELSE 0 END
 FROM runs r LEFT JOIN run_receipts f ON f.run_id=r.run_id
 WHERE r.kind='cron' AND r.project=? AND r.job_id=?
 AND (?='' OR r.rowid < (SELECT rowid FROM runs WHERE run_id=? AND kind='cron' AND project=r.project AND job_id=r.job_id))
 ORDER BY r.rowid DESC LIMIT ?`, job.Project, job.ID, before, before, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	runs := make([]cronRun, 0, limit)
	for rows.Next() {
		var r cronRun
		var preflight, version, diagnostic string
		var active bool
		if err := rows.Scan(&r.ID, &r.Trigger, &r.StartedAt, &r.FinishedAt, &r.WaitMS, &r.Scheduler,
			&r.Execution, &r.ExecutionStart, &r.ExecutionFinish, &r.ExecutionMS, &r.Terminal, &r.Delivery,
			&preflight, &r.ccSession, &r.agentSession, &version, &diagnostic, &active); err != nil {
			return nil, err
		}
		r.Trigger = runValue(r.Trigger, "scheduled", "manual", "retry")
		r.Scheduler = runValue(r.Scheduler, "running", "succeeded", "failed", "interrupted", "timed_out")
		r.Execution = runValue(r.Execution, "not_started", "running", "succeeded", "failed")
		r.Terminal = runValue(r.Terminal, "", "succeeded", "failed")
		r.Delivery = runValue(r.Delivery, "sent", "muted", "not_sent", "unconfirmed")
		r.Reason = r.failureReason(preflight, diagnostic)
		if before == "" && len(runs) == 0 && !active {
			r.CanRetry = r.retryable(job, version, preflight)
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

func (r cronRun) failureReason(preflight, diagnostic string) string {
	if r.Scheduler == "failed" && r.Execution == "not_started" {
		return runValue(preflight, "project", "overrides", "target")
	}
	if r.Delivery == "unconfirmed" && (r.Terminal == "succeeded" || r.Execution == "succeeded") {
		return "delivery"
	}
	if r.Execution == "failed" || r.Terminal == "failed" {
		switch {
		case strings.HasPrefix(diagnostic, "shell: exit code "):
			return "exit"
		case strings.HasPrefix(diagnostic, "shell: start: "):
			return "start"
		case strings.HasPrefix(diagnostic, "session ") && strings.HasSuffix(diagnostic, " is busy"):
			return "busy"
		case strings.Contains(diagnostic, "context deadline exceeded"):
			return "deadline"
		case strings.Contains(diagnostic, "empty response"):
			return "empty"
		}
		return "execution"
	}
	return ""
}

func (r cronRun) retryable(job *CronJob, version, preflight string) bool {
	if r.Trigger == "unknown" || r.Scheduler != "failed" || r.Execution != "not_started" || r.Delivery != "not_sent" ||
		r.ExecutionMS != nil || r.WaitMS == nil ||
		r.ExecutionStart != "" || r.ExecutionFinish != "" || r.Terminal != "" || r.ccSession != "" || r.agentSession != "" ||
		!slices.Contains([]string{"project", "target", "overrides"}, preflight) || job.LastError == "" {
		return false
	}
	// Even if history was temporarily disabled, a later runtime mark or a
	// changed task definition invalidates the old retry affordance.
	start, startErr := time.Parse(time.RFC3339Nano, r.StartedAt)
	end, endErr := time.Parse(time.RFC3339Nano, r.FinishedAt)
	if startErr != nil || endErr != nil || job.LastRun.Before(start) || job.LastRun.After(end) {
		return false
	}
	_, _, _, current, _, err := historyDefinition("cron", job)
	return err == nil && current == version
}

var errCronRetryUnsafe = errors.New("run cannot be retried")

// Reserve a new attempt before dispatch. The next request, including a repeat
// after a lost response, will see the new row and cannot claim the same run.
func (h *ScheduledHistory) reserveCronRetry(ctx context.Context, job *CronJob, id string, ready func(*CronJob) bool) (*scheduledRun, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	latest, err := queryCronRuns(ctx, tx, job, "", 1)
	if err != nil {
		return nil, err
	}
	if len(latest) == 0 || latest[0].ID != id || !latest[0].CanRetry || !ready(job) {
		return nil, errCronRetryUnsafe
	}
	newID, err := scheduledHistoryID()
	if err != nil {
		return nil, err
	}
	started := time.Now()
	_, err = tx.ExecContext(ctx, `INSERT INTO runs
 (run_id,kind,job_id,version_id,process_id,project,session_key,trigger,started_at,scheduler_status,execution_status)
 SELECT ?,kind,job_id,version_id,?,project,session_key,'retry',?,'running','not_started' FROM runs WHERE run_id=?`,
		newID, h.processID, started.UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &scheduledRun{history: h, id: newID, started: started}, nil
}
