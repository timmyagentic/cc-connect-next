package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func cronManagement(t *testing.T, h *ScheduledHistory, job *CronJob) (*ManagementServer, *CronScheduler, http.Handler) {
	t.Helper()
	store, err := NewCronStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store.SetHistory(h)
	if err := store.Add(job); err != nil {
		t.Fatal(err)
	}
	cs := NewCronScheduler(store)
	m := NewManagementServer(0, "test-only", nil)
	m.SetCronScheduler(cs)
	return m, cs, m.buildHandler(http.NewServeMux())
}

func cronRequest(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/cron/"+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-only")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func readCronRuns(t *testing.T, handler http.Handler, path string) []cronRun {
	t.Helper()
	w := cronRequest(handler, http.MethodGet, path, "")
	var response struct {
		Data struct {
			Available bool      `json:"available"`
			Runs      []cronRun `json:"runs"`
		} `json:"data"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || !response.Data.Available || strings.Contains(w.Body.String(), "private-fixture") {
		t.Fatalf("invalid or overexposed history response: %d %s", w.Code, w.Body)
	}
	return response.Data.Runs
}

func TestManagementCronSchedulesUsesLiveNextRunAndOmitsPrivateDefinitions(t *testing.T) {
	job := &CronJob{ID: "report", Project: "test", Enabled: true, CronExpr: "CRON_TZ=America/New_York 0 15 * * *",
		SessionKey: "private-fixture", Exec: "private-fixture", WorkDir: "private-fixture", LastError: "private-fixture"}
	_, cs, handler := cronManagement(t, nil, job)
	if err := cs.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cs.Stop)
	get := func() cronSchedule {
		w := cronRequest(handler, "GET", "schedules?project=test", "")
		var response struct{ Data struct{ Jobs []cronSchedule } }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response.Data.Jobs) != 1 || strings.Contains(w.Body.String(), "private-fixture") {
			t.Fatalf("invalid or overexposed schedules: %d %s", w.Code, w.Body)
		}
		return response.Data.Jobs[0]
	}
	row := get()
	if row.NextRun == nil || !row.NextRun.Equal(cs.NextRun(job.ID)) || row.NextRun.Hour() != 15 || row.LastRun != nil {
		t.Fatalf("invalid next or zero last run: %+v", row)
	}
	if err := cs.DisableJob(job.ID); err != nil {
		t.Fatal(err)
	}
	if get().NextRun != nil {
		t.Fatal("a disabled task cannot have a next run")
	}
	w := cronRequest(handler, "GET", "report/runs?project=test", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"available":false`) || cs.Store().history != nil {
		t.Fatalf("history must remain disabled: %s", w.Body)
	}
}

func TestManagementCronRunsRequiresAuthenticationAndScopesByProjectKindAndJob(t *testing.T) {
	h := newTestScheduledHistory(t)
	job := cronModelJob("report", "")
	job.Prompt, job.SessionKey = "private-fixture", "private-fixture"
	_, _, handler := cronManagement(t, h, job)
	const path = "report/runs?project=test"
	for _, url := range []string{"schedules", path, "report/runs/bad/retry"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/cron/"+url, nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s: %d", url, w.Code)
		}
	}
	if w := cronRequest(handler, "GET", "report/runs?project=other", ""); w.Code != 404 {
		t.Fatalf("wrong project: %d", w.Code)
	}
	other := cloneCronJob(job)
	other.Project = "other"
	h.begin("cron", other, other.SessionKey, false)
	h.begin("timer", job, job.SessionKey, false)
	h.begin("cron", cronModelJob("elsewhere", ""), "test:user", false)
	if got := readCronRuns(t, handler, path); len(got) != 0 {
		t.Fatalf("unrelated history: %+v", got)
	}
	r := h.begin("cron", job, job.SessionKey, true)
	r.executionStarted()
	r.finish("timed_out", errors.New("private-fixture"))
	r.executionFinished(nil)
	legacy := h.begin("cron", job, job.SessionKey, false)
	legacy.finish("failed", errors.New("private-fixture"))
	runs := readCronRuns(t, handler, path)
	if len(runs) != 2 || runs[0].CanRetry || runs[0].Delivery != "unknown" || runs[1].Trigger != "manual" ||
		runs[1].WaitMS == nil || runs[1].ExecutionMS == nil || runs[1].Scheduler != "timed_out" || runs[1].Execution != "succeeded" || runs[1].Delivery != "unknown" || runs[1].CanRetry {
		t.Fatalf("wrong run projections: %+v", runs)
	}
	for range cronRunsPageSize {
		h.begin("cron", job, job.SessionKey, true)
	}
	first := readCronRuns(t, handler, path)
	if len(first) != cronRunsPageSize || len(readCronRuns(t, handler, path+"&before="+first[len(first)-1].ID)) != 2 {
		t.Fatal("cursor skipped or repeated runs")
	}
	_ = h.Close()
	if w := cronRequest(handler, "GET", path, ""); w.Code != 503 || strings.Contains(w.Body.String(), "sql:") {
		t.Fatalf("storage failure must be safely retryable: %s", w.Body)
	}
}

func TestManagementCronRunRetryClaimsOnlyLatestConfirmedPreflightOnce(t *testing.T) {
	h := newTestScheduledHistory(t)
	job := cronModelJob("report", "")
	job.Mute = true
	m, cs, handler := cronManagement(t, h, job)
	cs.runJob(cloneCronJob(job), false) // project not yet registered, cannot have dispatched
	engine, _ := newCronModelEngine(t, &cronModelAgent{}, "")
	m.RegisterEngine(job.Project, engine)
	cs.RegisterEngine(job.Project, engine)
	const path = "report/runs?project=test"
	failed := readCronRuns(t, handler, path)[0]
	if !failed.CanRetry || failed.Reason != "project" || failed.Delivery != "not_sent" {
		t.Fatalf("expected safe preflight failure: %+v", failed)
	}
	url := "report/runs/" + failed.ID + "/retry"
	if w := cronRequest(handler, "POST", url, `{"project":"test"}`); w.Code != 400 {
		t.Fatalf("missing confirmation: %d", w.Code)
	}
	const confirm = `{"project":"test","confirm":true}`
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for range 2 {
		wg.Go(func() { codes <- cronRequest(handler, "POST", url, confirm).Code })
	}
	wg.Wait()
	got := map[int]bool{<-codes: true}
	got[<-codes] = true
	if !got[202] || !got[409] {
		t.Fatalf("concurrent retries: %v", got)
	}
	waitAnswerProfileTest(t, "completed retry", func() bool {
		return historyCount(t, h, "SELECT count(*) FROM runs WHERE trigger='retry' AND scheduler_status='succeeded'") == 1
	})
	runs := readCronRuns(t, handler, path)
	if len(runs) != 2 || runs[0].SessionID == "" || runs[0].Terminal != "succeeded" || runs[0].Delivery != "muted" || runs[0].CanRetry || runs[1].CanRetry {
		t.Fatalf("wrong result or replay allowed: %+v", runs)
	}
	if w := cronRequest(handler, "POST", url, confirm); w.Code != 409 {
		t.Fatalf("stale run retried: %s", w.Body)
	}
}

func TestManagementCronRunRetryRejectsEditedOrUncertainRun(t *testing.T) {
	h := newTestScheduledHistory(t)
	job := cronModelJob("report", "")
	m, cs, handler := cronManagement(t, h, job)
	cs.runJob(cloneCronJob(job), false)
	engine, _ := newCronModelEngine(t, &cronModelAgent{}, "")
	m.RegisterEngine(job.Project, engine)
	cs.RegisterEngine(job.Project, engine)
	const path = "report/runs?project=test"
	id := readCronRuns(t, handler, path)[0].ID
	if err := cs.UpdateJob(job.ID, "prompt", "different definition"); err != nil {
		t.Fatal(err)
	}
	assertBlocked := func(id string) {
		t.Helper()
		if readCronRuns(t, handler, path)[0].CanRetry {
			t.Fatal("offered an unsafe retry")
		}
		if w := cronRequest(handler, "POST", "report/runs/"+id+"/retry", `{"project":"test","confirm":true}`); w.Code != 409 {
			t.Fatalf("unsafe retry: %s", w.Body)
		}
	}
	assertBlocked(id)
	r := h.begin("cron", cs.Store().Snapshot(job.ID), job.SessionKey, false)
	r.executionStarted()
	r.recordShellDelivery(nil, context.DeadlineExceeded)
	r.executionFinished(errors.New("shell: exit code 7: private-fixture"))
	r.finish("failed", errors.New("private-fixture"))
	assertBlocked(r.id)
	if got := readCronRuns(t, handler, path)[0]; got.Reason != "exit" || got.Delivery != "unknown" {
		t.Fatalf("wrong failure category: %+v", got)
	}
}

func TestScheduledHistoryRecoveryDoesNotLeaveTimedOutExecutionRunning(t *testing.T) {
	h := newTestScheduledHistory(t)
	job := cronModelJob("late", "")
	r := h.begin("cron", job, job.SessionKey, false)
	r.executionStarted()
	r.finish("timed_out", context.DeadlineExceeded)
	h.processID = "next-process"
	h.RecoverInterrupted()
	runs, err := queryCronRuns(t.Context(), h.db, job, "", 1)
	if err != nil || len(runs) != 1 || runs[0].Scheduler != "timed_out" || runs[0].Execution != "unknown" || runs[0].ExecutionFinish != "" {
		t.Fatalf("restart invented an execution state: %+v, %v", runs, err)
	}
	if _, err := time.Parse(time.RFC3339Nano, runs[0].FinishedAt); err != nil {
		t.Fatal(err)
	}
}

func TestManagementCronMoveDoesNotExposePreviousProjectRuntime(t *testing.T) {
	h := newTestScheduledHistory(t)
	job := cronModelJob("report", "")
	_, cs, handler := cronManagement(t, h, job)
	old := cs.Store().Snapshot(job.ID)
	cs.runJob(old, false)
	if err := cs.UpdateJob(job.ID, "project", "other"); err != nil {
		t.Fatal(err)
	}
	assertClean := func() {
		t.Helper()
		if cs.schedules("other")[0].LastRun != nil || len(readCronRuns(t, handler, "report/runs?project=other")) != 0 {
			t.Fatal("another project's run leaked across a job move")
		}
	}
	assertClean()
	cs.runJob(old, false) // a previously captured worker finishing after the edit
	assertClean()
}

func TestManagementCronRetryBlockedByConcurrentExecution(t *testing.T) {
	h := newTestScheduledHistory(t)
	job := cronModelJob("report", "")
	m, cs, handler := cronManagement(t, h, job)
	active := h.begin("cron", job, job.SessionKey, true)
	active.executionStarted()
	cs.runJob(cloneCronJob(job), false)
	engine, _ := newCronModelEngine(t, &cronModelAgent{}, "")
	m.RegisterEngine(job.Project, engine)
	cs.RegisterEngine(job.Project, engine)
	failed := readCronRuns(t, handler, "report/runs?project=test")[0]
	if failed.CanRetry {
		t.Fatal("a second execution is still active")
	}
	w := cronRequest(handler, "POST", "report/runs/"+failed.ID+"/retry", `{"project":"test","confirm":true}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("retry during execution: %s", w.Body)
	}
}

func TestManagementCronDeliveryRequiresTerminalEvidence(t *testing.T) {
	h := newTestScheduledHistory(t)
	job := cronModelJob("report", "")
	m, cs, handler := cronManagement(t, h, job)
	engine, platform := newCronModelEngine(t, &cronModelAgent{}, "")
	m.RegisterEngine(job.Project, engine)
	cs.RegisterEngine(job.Project, engine)
	cs.runJob(cloneCronJob(job), true)
	const path = "report/runs?project=test"
	got := readCronRuns(t, handler, path)[0]
	if got.Delivery != "sent" || got.SessionID == "" || len(platform.getSent()) == 0 {
		t.Fatalf("confirmed send: %+v", got)
	}
	for _, tc := range []struct {
		delivery turnDelivery
		want     string
	}{
		{turnDelivery{}, "unconfirmed"},
		{turnDelivery{completed: true}, "unknown"},
		{turnDelivery{completed: true, isSilent: true}, "muted"},
	} {
		r := h.begin("cron", job, job.SessionKey, true)
		r.executionStarted()
		r.recordTurnDelivery(&tc.delivery, nil)
		r.executionFinished(nil)
		r.finish("succeeded", nil)
		if got := readCronRuns(t, handler, path)[0]; got.Delivery != tc.want || got.CanRetry {
			t.Fatalf("wrong delivery: %+v", got)
		}
	}
}

func TestManagementCronCanRetryRequiresCurrentTargetAndOverrides(t *testing.T) {
	for _, tc := range []struct {
		name            string
		model           string
		requireSnapshot bool
	}{
		{"target", "", true},
		{"overrides", "unsupported", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestScheduledHistory(t)
			job := cronModelJob("report", tc.model)
			m, cs, handler := cronManagement(t, h, job)
			p := &replyTargetSnapshotPlatform{stubPlatformEngine: stubPlatformEngine{n: "test"}, requireSnapshot: tc.requireSnapshot}
			e := NewEngine(job.Project, &stubAgent{}, []Platform{p}, "", LangEnglish)
			t.Cleanup(func() { _ = e.Stop() })
			m.RegisterEngine(job.Project, e)
			cs.RegisterEngine(job.Project, e)
			cs.runJob(cloneCronJob(job), false)
			const path = "report/runs?project=test"
			run := readCronRuns(t, handler, path)[0]
			if run.Reason != tc.name || run.CanRetry {
				t.Errorf("unresolved preflight offered a retry: %+v", run)
			}
			if w := cronRequest(handler, "POST", "report/runs/"+run.ID+"/retry", `{"project":"test","confirm":true}`); w.Code != 409 {
				t.Fatalf("retry not rejected: %s", w.Body)
			}
			if tc.requireSnapshot {
				e.rememberReplyTarget(p, &Message{SessionKey: job.SessionKey, ReplyCtx: "restored"})
				if !readCronRuns(t, handler, path)[0].CanRetry {
					t.Fatal("restoring the target did not restore retry eligibility")
				}
			}
			if historyCount(t, h, "SELECT count(*) FROM runs") != 1 || len(p.getSent()) != 0 || len(e.sessions.AllSessions()) != 0 {
				t.Fatal("checking eligibility must not execute or create a session")
			}
		})
	}
}

func TestManagementCronResultRequiresCurrentVisibleReply(t *testing.T) {
	e, _ := newCronModelEngine(t, &cronModelAgent{}, "")
	s := e.sessions.GetOrCreateActive("test:user")
	s.SetAgentInfo("same", "test", "")
	r := cronRun{ccSession: s.ID, agentSession: "same", Execution: "succeeded", ExecutionStart: historyTime()}
	s.AddHistory("user", "task")
	s.AddHistory("assistant", "answer")
	r.ExecutionFinish = historyTime()
	if r.resultSession(e) != s.ID {
		t.Fatal("missing visible answer")
	}
	s.SetAgentInfo("other", "test", "")
	if r.resultSession(e) != "" {
		t.Error("past agent identity is not evidence of a visible result")
	}
	s.SetAgentInfo("same", "test", "")
	for range 200 {
		s.AddHistory("assistant", "later turn")
	}
	if r.resultSession(e) != "" {
		t.Error("the answer is outside the visible chat window")
	}
	s.ClearHistory()
	if r.resultSession(e) != "" {
		t.Error("empty chat linked as a result")
	}
	s.AddHistory("assistant", "new chat")
	r.ExecutionFinish = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	if r.resultSession(e) != "" {
		t.Error("later chat linked as an old result")
	}
	s.AddHistory("assistant", "another answer")
	r.ExecutionFinish = historyTime()
	if r.resultSession(e) != "" {
		t.Error("ambiguous answers linked as a single result")
	}
}

func TestCronMuteActionsSerializeWithRetryReservation(t *testing.T) {
	job := cronModelJob("report", "")
	_, cs, _ := cronManagement(t, nil, job)
	e, p := newCronModelEngine(t, &cronModelAgent{}, "")
	e.SetCronScheduler(cs)
	for _, action := range []func(){
		func() { e.executeCardAction("/cron", "mute report", job.SessionKey) },
		func() { e.executeCardAction("/cron", "unmute report", job.SessionKey) },
		func() { e.cmdCronMute(p, &Message{SessionKey: job.SessionKey}, []string{job.ID}, true) },
	} {
		cs.editMu.Lock()
		before := cs.Store().Snapshot(job.ID).Mute
		started, done := make(chan struct{}), make(chan struct{})
		go func() { close(started); action(); close(done) }()
		<-started
		select {
		case <-done:
			t.Error("mute completed inside a retry reservation")
		case <-time.After(30 * time.Millisecond):
		}
		cs.editMu.Unlock()
		<-done
		if cs.Store().Snapshot(job.ID).Mute == before {
			t.Fatal("mute action did not apply after the reservation")
		}
	}
}
