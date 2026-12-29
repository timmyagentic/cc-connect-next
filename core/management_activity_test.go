package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func activityRequest(handler http.Handler, method, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/v1/activity", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func activityReader(t *testing.T, e *Engine) func() activityOverview {
	t.Helper()
	m := NewManagementServer(0, "test-only", nil)
	m.RegisterEngine("demo", e)
	handler := m.buildHandler(http.NewServeMux())
	return func() activityOverview {
		t.Helper()
		w := activityRequest(handler, http.MethodGet, "test-only")
		var resp struct {
			OK   bool             `json:"ok"`
			Data activityOverview `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || !resp.OK || w.Code != 200 {
			t.Fatalf("activity: status=%d err=%v", w.Code, err)
		}
		for _, forbidden := range []string{"private-", "test-only", "0001-01-01", "message_id", "session_key", "tool_input"} {
			if strings.Contains(w.Body.String(), forbidden) {
				t.Fatalf("activity published %q", forbidden)
			}
		}
		return resp.Data
	}
}

func newActivityTestEngine(t *testing.T) *Engine {
	t.Helper()
	e := newTestEngine()
	t.Cleanup(func() {
		if err := e.Stop(); err != nil {
			t.Errorf("stop test engine: %v", err)
		}
	})
	return e
}

func TestMgmtActivityAuthAndIdleSessions(t *testing.T) {
	m := NewManagementServer(0, "test-only", nil)
	handler := m.buildHandler(http.NewServeMux())
	if code := activityRequest(handler, http.MethodGet, "").Code; code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET: %d", code)
	}
	if code := activityRequest(handler, http.MethodPost, "test-only").Code; code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", code)
	}
	e := newActivityTestEngine(t)
	s := e.sessions.NewSession("private-chat", "private-title")
	s.AddHistory("user", "private-history")
	s.TouchUserActivity()
	e.ensureInteractiveStateForQueueing("private-chat", e.platforms[0], nil)
	data := activityReader(t, e)()
	if data.Tasks == nil || data.Recent == nil || data.Bots == nil || len(data.Tasks)+len(data.Recent)+len(data.Bots) != 0 {
		t.Fatalf("idle selection must yield three empty arrays: %+v", data)
	}
}

// External boundaries only: the real Engine controls timing, permissions,
// delivery, session ownership and queue adoption in these tests.
type activitySession struct {
	stubAgentSession
	events chan Event
	send   func() error
}

func (s *activitySession) Events() <-chan Event { return s.events }
func (s *activitySession) Send(string, []ImageAttachment, []FileAttachment) error {
	if s.send != nil {
		return s.send()
	}
	return nil
}

func activityMessage(id, text string) *Message {
	return &Message{MessageID: "private-" + id, SessionKey: "test:private-room", Platform: "test", UserID: "private-user", Content: text, ReplyCtx: "private-context"}
}

func TestMgmtActivityStartupFailureAndLateSend(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		startFailure, earlyResult bool
		stage                     string
	}{
		{"no backend", true, false, "agent_start"},
		{"send failed", false, false, "prompt_send"},
		{"terminal before failed send", false, true, "prompt_send"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newCUJEnv(t)
			p := newCUJToolPlatform("test", "private-binding")
			read := activityReader(t, env.engine)
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			if tc.startFailure {
				env.agent.failStartCount = 3
				env.agent.failStartErr = errors.New("private-start-error")
			} else {
				s := &activitySession{events: make(chan Event, 1)}
				s.send = func() error {
					if tc.earlyResult {
						s.events <- Event{Type: EventResult, Done: true, Content: "private-answer"}
					}
					<-release
					return errors.New("private-send-error")
				}
				env.engine.agent = &controllableAgent{nextSession: s}
			}
			env.engine.ReceiveMessage(p, activityMessage("first", "private-request"))
			if !tc.startFailure {
				env.waitFor("send started", time.Second, func() bool {
					d := read()
					return len(d.Tasks) == 1 && (tc.earlyResult && len(p.getSent()) > 0 || !tc.earlyResult && d.Tasks[0].State == "starting")
				})
				d := read()
				if len(d.Recent) != 0 || len(d.Bots) != 1 || d.Bots[0].ReceivedAt.IsZero() || !d.Bots[0].SubmittedAt.IsZero() || !d.Bots[0].RepliedAt.IsZero() {
					t.Fatalf("unconfirmed delivery counted as success: %+v", d)
				}
				unblock()
			}
			env.waitFor("failed", 2*time.Second, func() bool { return env.engine.updates().activeCount() == 0 })
			d := read()
			if len(d.Tasks) != 0 || len(d.Recent) != 1 || d.Recent[0].State != "failed" || len(d.Bots) != 1 || d.Bots[0].FailureStage != tc.stage || d.Bots[0].FailedAt.IsZero() || !d.Bots[0].SubmittedAt.IsZero() || !d.Bots[0].RepliedAt.IsZero() {
				t.Fatalf("unexpected failure: %+v", d)
			}
		})
	}
}

type activityRichPlatform struct {
	*stubRichCardSilentPlatform
	fail bool
}

func (p *activityRichPlatform) RuntimeBindingID() string { return "private-binding" }
func (p *activityRichPlatform) UpdateMessage(ctx context.Context, handle any, content string) error {
	if p.fail {
		return errors.New("private-platform-error")
	}
	return p.stubRichCardSilentPlatform.UpdateMessage(ctx, handle, content)
}
func (p *activityRichPlatform) SendPreviewStart(ctx context.Context, reply any, content string) (any, error) {
	if p.fail && strings.Contains(content, "status=done") {
		return nil, errors.New("private-fallback-error")
	}
	return p.stubRichCardSilentPlatform.SendPreviewStart(ctx, reply, content)
}

func TestMgmtActivityConfirmedRichReplyOnly(t *testing.T) {
	for _, tc := range []struct {
		name, answer, state, stage string
		fail, replied              bool
	}{
		{"final card", "private-answer", "completed", "", false, true},
		{"silent", "NO_REPLY", "completed", "", false, false},
		{"empty placeholder", "", "completed", "", false, false},
		{"initial card only", "private-answer", "failed", "platform_delivery", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newCUJEnv(t)
			p := &activityRichPlatform{stubRichCardSilentPlatform: &stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "test"}}, fail: tc.fail}
			s := newCUJAgentSession()
			s.reply = tc.answer
			env.engine.agent = &controllableAgent{nextSession: s}
			env.engine.SetDisplayConfig(DisplayCfg{CardMode: "rich"})
			read := activityReader(t, env.engine)
			env.engine.ReceiveMessage(p, activityMessage("first", "private-request"))
			env.waitFor("card completed", 2*time.Second, func() bool { return env.engine.updates().activeCount() == 0 })
			d := read()
			if len(d.Tasks) != 0 || len(d.Recent) != 1 || d.Recent[0].State != tc.state || len(d.Bots) != 1 || d.Bots[0].FailureStage != tc.stage || d.Bots[0].RepliedAt.IsZero() == tc.replied || d.Bots[0].SubmittedAt.IsZero() {
				t.Fatalf("unexpected terminal card result: %+v", d)
			}
			env.engine.ReceiveMessage(p, &Message{MessageID: "private-first", Recalled: true})
			if d := read(); len(d.Recent)+len(d.Tasks)+len(d.Bots) != 0 {
				t.Fatalf("recalled result retained: %+v", d)
			}
		})
	}
}

func TestMgmtActivityWorkspaceIsolationAndBoundedHistory(t *testing.T) {
	e := newActivityTestEngine(t)
	read := activityReader(t, e)
	p := newCUJToolPlatform("test", "private-bot")
	one, two := NewSessionManager(""), NewSessionManager("")
	s1, s2 := one.GetOrCreateActive("private-key"), two.GetOrCreateActive("private-key")
	e.sessions.NewSession("private-key", "private-title")
	a := e.startActivity(p, "same", s1, one, "/private-first", nil, time.Now())
	b := e.startActivity(&stubPlatformEngine{n: "test"}, "same", s2, two, "/private-second", nil, time.Now())
	a.sent(nil)
	b.sent(nil)
	d := read()
	if len(d.Tasks) != 2 || !d.Tasks[0].Scoped || !d.Tasks[1].Scoped || d.Tasks[0].SessionID != d.Tasks[1].SessionID || d.Tasks[0].Label == d.Tasks[1].Label || len(d.Bots) != 1 {
		t.Fatalf("workspace/bot collision: %+v", d)
	}
	e.activity.recall(p, "same")
	a.complete(true)
	if d := read(); len(d.Tasks) != 1 || d.Tasks[0].BindingFingerprint != "" || len(d.Bots)+len(d.Recent) != 0 {
		t.Fatalf("recall crossed bindings or revived a turn: %+v", d)
	}
	b.complete(true)
	for i := 0; i < recentActivityLimit+1; i++ {
		a := e.startActivity(p, fmt.Sprint(i), s1, one, "", nil, time.Now())
		a.fail("agent_error")
	}
	d = read()
	if len(d.Recent) != recentActivityLimit || !d.Recent[0].Scoped || d.Recent[0].FinishedAt.Before(d.Recent[len(d.Recent)-1].FinishedAt) || d.Recent[len(d.Recent)-1].State != "failed" {
		t.Fatalf("recent activity not bounded/newest-first: %+v", d)
	}
}

func TestMgmtActivityConcurrentSnapshotsKeepIndependentTurns(t *testing.T) {
	e := newActivityTestEngine(t)
	read := activityReader(t, e)
	p := newCUJToolPlatform("test", "private-bot")
	const n = 12
	var ready, done sync.WaitGroup
	ready.Add(n)
	done.Add(n)
	start := make(chan struct{})
	for i := range n {
		go func() {
			defer done.Done()
			id := fmt.Sprintf("private-%d", i)
			s := e.sessions.GetOrCreateActive(id)
			e.activity.received(p, id)
			a := e.startActivity(p, id, s, e.sessions, "", nil, time.Now())
			a.sent(nil)
			ready.Done()
			<-start
			for j := range 50 {
				a.queued(j % 3)
				a.phase("running")
			}
			if i%2 == 0 {
				e.activity.recall(p, id)
			}
			a.complete(true)
			a.fail("agent_error") // a late writer must not change a terminal record
		}()
	}
	ready.Wait()
	initial := read()
	close(start)
	for range 8 {
		d := read()
		if len(d.Tasks)+len(d.Recent) > n {
			t.Fatal("duplicated a turn across snapshot boundaries")
		}
	}
	done.Wait()
	final := read()
	if len(initial.Tasks) != n || len(initial.Bots) != 1 || len(final.Tasks) != 0 || len(final.Recent) != n/2 {
		t.Fatalf("lost concurrent turn or retained a recall: %d -> %d live, %d recent", len(initial.Tasks), len(final.Tasks), len(final.Recent))
	}
	for _, task := range final.Recent {
		if task.State != "completed" || task.Queued != 0 || task.FinishedAt.Before(task.StartedAt) {
			t.Fatalf("invalid terminal task: %+v", task)
		}
	}
}

func TestMgmtActivityRecoveryShutdownAndEarlyRecall(t *testing.T) {
	e := newTestEngine()
	p := newCUJToolPlatform("test", "private-bot")
	s := e.sessions.GetOrCreateActive("private-room")
	read := activityReader(t, e)
	e.activity.received(p, "early")
	e.activity.recall(p, "early")
	late := e.startActivity(p, "early", s, e.sessions, "", nil, time.Now())
	late.sent(nil)
	late.complete(true)
	r := &chatRecovery{resuming: true, state: chatRecoveryState{Native: json.RawMessage(`{}`)}}
	a := e.startActivity(p, "resumed", s, e.sessions, "", r, time.Now())
	if d := read(); len(d.Tasks) != 1 || d.Tasks[0].State != "recovering" || len(d.Recent)+len(d.Bots) != 0 {
		t.Fatalf("recall or recovery fabricated milestones: %+v", d)
	}
	a.sent(nil)
	a.complete(true)
	if d := read(); len(d.Bots) != 1 || !d.Bots[0].ReceivedAt.IsZero() || !d.Bots[0].SubmittedAt.IsZero() || d.Bots[0].RepliedAt.IsZero() {
		t.Fatalf("native recovery is not a new send: %+v", d)
	}
	stuck := e.startActivity(p, "stuck", s, e.sessions, "", nil, time.Now())
	stuck.phase("stopping")
	stuck.phase("running")
	if d := read(); len(d.Tasks) != 1 || d.Tasks[0].State != "stopping" {
		t.Fatalf("stopping regressed: %+v", d)
	}
	if err := e.Stop(); err != nil {
		t.Fatal(err)
	}
	stuck.sent(nil)
	stuck.complete(true)
	if d := read(); len(d.Tasks) != 0 || len(d.Recent) != 1 || len(d.Bots) != 1 || !d.Bots[0].SubmittedAt.IsZero() {
		t.Fatalf("late callback after stop: %+v", d)
	}
}

func TestMgmtActivityScheduledWorkExcluded(t *testing.T) {
	env := newCUJEnv(t)
	e := env.engine
	p := newCUJToolPlatform("test", "private-bot")
	msg := activityMessage("scheduled", "private-scheduled-task")
	msg.scheduledResult = &scheduledTurnResult{}
	s := e.sessions.GetOrCreateActive(msg.SessionKey)
	if !s.TryLock() {
		t.Fatal("session already busy")
	}
	e.processInteractiveMessageWith(p, msg, s, e.agent, e.sessions, msg.SessionKey, "", msg.SessionKey)
	d := activityReader(t, e)()
	if len(p.getSent()) == 0 || len(d.Tasks)+len(d.Recent)+len(d.Bots) != 0 {
		t.Fatalf("scheduled work reported as user chat: %+v", d)
	}
}

func TestMgmtActivityAgentErrorDrainsNextTurnWithItsOwnBinding(t *testing.T) {
	env := newCUJEnv(t)
	e := env.engine
	e.SetBusyMessageMode(BusyMessageModeQueue)
	s := &activitySession{events: make(chan Event, 2)}
	e.agent = &controllableAgent{nextSession: s}
	p, q := newCUJToolPlatform("test", "private-one"), newCUJToolPlatform("test", "private-two")
	read := activityReader(t, e)
	e.ReceiveMessage(p, activityMessage("one", "private-prompt"))
	waitRunning := func(bot *cujToolPlatform) {
		env.waitFor("running", 2*time.Second, func() bool {
			d := read()
			return len(d.Tasks) == 1 && d.Tasks[0].State == "running" && d.Tasks[0].BindingFingerprint == BindingFingerprint(bot.bindingID)
		})
	}
	waitRunning(p)
	e.ReceiveMessage(q, activityMessage("two", "private-followup"))
	s.events <- Event{Type: EventError, Error: errors.New("private-error")}
	waitRunning(q)
	s.events <- Event{Type: EventResult, Content: "private-answer", Done: true}
	env.waitFor("queue drained", 2*time.Second, func() bool { return e.updates().activeCount() == 0 })
	d := read()
	if len(d.Tasks) != 0 || len(d.Recent) != 2 || d.Recent[0].State != "completed" || d.Recent[1].State != "failed" || len(d.Bots) != 2 {
		t.Fatalf("queue after error: %+v", d)
	}
	for _, bot := range d.Bots {
		if bot.BindingFingerprint == BindingFingerprint(p.bindingID) {
			if bot.FailureStage != "agent_error" || !bot.RepliedAt.IsZero() {
				t.Fatalf("wrong failed bot: %+v", bot)
			}
		} else if bot.FailureStage != "" || bot.RepliedAt.IsZero() {
			t.Fatalf("wrong successor bot: %+v", bot)
		}
	}
}

func TestMgmtActivitySteerRequiresConfirmedSubmission(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{{"accepted", nil}, {"unknown", ErrSteerOutcomeUnknown}} {
		t.Run(tc.name, func(t *testing.T) {
			env := newCUJEnv(t)
			e := env.engine
			p := newCUJToolPlatform("test", "private-bot")
			s := newSteerableSession("private-agent-id")
			s.steerErr = tc.err
			e.agent = &controllableAgent{nextSession: s}
			read := activityReader(t, e)
			e.ReceiveMessage(p, activityMessage("one", "private-prompt"))
			env.waitFor("first send", 2*time.Second, func() bool {
				d := read()
				return len(d.Bots) == 1 && !d.Bots[0].SubmittedAt.IsZero()
			})
			before := read()
			e.ReceiveMessage(p, activityMessage("steer", "private-supplement"))
			env.waitFor("steer settled", 2*time.Second, func() bool {
				return len(s.getSteerCalls()) == 1 && e.updates().activeCount() == 1
			})
			after := read()
			if len(after.Tasks) != 1 || after.Tasks[0].Queued != 0 || !after.Tasks[0].StartedAt.Equal(before.Tasks[0].StartedAt) || len(after.Bots) != 1 || !after.Bots[0].RepliedAt.IsZero() || after.Bots[0].SubmittedAt.After(before.Bots[0].SubmittedAt) != (tc.err == nil) {
				t.Fatalf("steer changed task or invented success: %+v", after)
			}
			s.events <- Event{Type: EventResult, Done: true, Content: "private-answer"}
			env.waitFor("turn finished", 2*time.Second, func() bool { return e.updates().activeCount() == 0 })
			if d := read(); len(d.Recent) != 1 || d.Recent[0].State != "completed" {
				t.Fatalf("steer created a new task: %+v", d)
			}
		})
	}
}

type activityStreamWriter struct {
	*httptest.ResponseRecorder
	frames chan string
	done   <-chan struct{}
}

func (w *activityStreamWriter) FlushError() error {
	frame := w.Body.String()
	w.Body.Reset()
	select {
	case w.frames <- frame:
		return nil
	case <-w.done:
		return context.Canceled
	}
}

func TestMgmtActivityEventsRequireAuthCoalesceAndDisconnect(t *testing.T) {
	const path = "/api/v1/activity/events"
	m := NewManagementServer(0, "test-only", nil)
	a, b := newActivityTestEngine(t), newActivityTestEngine(t)
	m.RegisterEngine("private-one", a)
	m.RegisterEngine("private-two", b)
	h := m.buildHandler(http.NewServeMux())
	for _, tc := range []struct {
		method, token string
		code          int
	}{
		{http.MethodGet, "", http.StatusUnauthorized},
		{http.MethodPost, "test-only", http.StatusMethodNotAllowed},
	} {
		r := httptest.NewRequest(tc.method, path, nil)
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("events %s status: %d", tc.method, w.Code)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	r.Header.Set("Authorization", "Bearer test-only")
	w := &activityStreamWriter{ResponseRecorder: httptest.NewRecorder(), frames: make(chan string), done: ctx.Done()}
	exited := make(chan struct{})
	go func() { defer close(exited); h.ServeHTTP(w, r) }()
	next := func() {
		t.Helper()
		select {
		case frame := <-w.frames:
			if frame != "data: changed\n\n" {
				t.Fatalf("unexpected SSE payload %q", frame)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing invalidation")
		}
	}
	next()
	if got := w.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("stream type: %s", got)
	}
	// Flood both trackers while the client is not reading. Only one wakeup
	// may be pending, and neither tracker should wait on the client.
	published := make(chan struct{})
	go func() {
		defer close(published)
		p := newCUJToolPlatform("test", "private-bot")
		s := a.sessions.GetOrCreateActive("private-room")
		turn := a.startActivity(p, "private-id", s, a.sessions, "", nil, time.Now())
		for range 1000 {
			turn.phase("running")
			b.activity.notify()
		}
		turn.sent(nil)
		turn.complete(true)
	}()
	select {
	case <-published:
	case <-time.After(time.Second):
		t.Fatal("slow SSE consumer blocked engine")
	}
	next()
	select {
	case <-w.frames:
		t.Fatal("burst sent an extra frame")
	case <-time.After(80 * time.Millisecond):
	}
	b.markPlatformReady(b.platforms[0])
	next()
	cancel()
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("subscription did not exit after disconnect")
	}
	for _, e := range []*Engine{a, b} {
		e.activity.mu.Lock()
		n := len(e.activity.watchers)
		e.activity.mu.Unlock()
		if n != 0 {
			t.Fatalf("leaked %d subscriptions", n)
		}
	}
}

func TestMgmtActivitySignalTransitions(t *testing.T) {
	e := newActivityTestEngine(t)
	p := newCUJToolPlatform("test", "private-bot")
	s := e.sessions.GetOrCreateActive("private-room")
	changes := make(chan struct{}, 1)
	e.activity.subscribe(changes)
	defer e.activity.unsubscribe(changes)
	check := func(label string) {
		t.Helper()
		select {
		case <-changes:
		default:
			t.Fatalf("no signal for %s", label)
		}
	}
	a := e.startActivity(p, "private-id", s, e.sessions, "", nil, time.Now())
	check("start")
	a.sent(nil)
	check("submission")
	a.queued(1)
	check("queue")
	a.phase("approval")
	check("approval")
	a.complete(true)
	check("completion")
	e.activity.recall(p, "private-id")
	check("recall")
	e.markPlatformReady(p)
	check("connected")
	e.markPlatformUnavailable(p)
	check("disconnected")
}

type activityHeartbeatPlatform struct{ *cujToolPlatform }

func (p *activityHeartbeatPlatform) ReconstructReplyCtx(key string) (any, error) { return key, nil }

func TestMgmtActivityExcludesHeartbeatButTracksQueuedUser(t *testing.T) {
	env := newCUJEnv(t)
	e := env.engine
	s := newSteerableSession("private-agent-id")
	p := &activityHeartbeatPlatform{newCUJToolPlatform("test", "private-bot")}
	e.platforms = []Platform{p}
	e.agent = &controllableAgent{nextSession: s}
	e.SetBusyMessageMode(BusyMessageModeQueue)
	read := activityReader(t, e)
	msg := activityMessage("user", "private-request")
	done := make(chan error, 1)
	go func() { done <- e.ExecuteHeartbeat(msg.SessionKey, "private-heartbeat", true) }()
	env.waitFor("heartbeat sent", 2*time.Second, func() bool { return len(s.getSendCalls()) == 1 })
	if d := read(); len(d.Tasks)+len(d.Recent)+len(d.Bots) != 0 {
		t.Fatalf("synthetic heartbeat counted as chat: %+v", d)
	}
	e.ReceiveMessage(p, msg)
	if d := read(); d.QueuedTotal != 1 || len(d.Tasks) != 0 || len(d.Bots) != 1 || !d.Bots[0].SubmittedAt.IsZero() {
		t.Fatalf("user queued behind heartbeat was lost or counted as running: %+v", d)
	}
	e.ReceiveMessage(p, activityMessage("discard", "private-discard"))
	if d := read(); d.QueuedTotal != 2 {
		t.Fatalf("second queued input not counted: %+v", d)
	}
	e.ReceiveMessage(p, &Message{MessageID: "private-discard", Recalled: true})
	if d := read(); d.QueuedTotal != 1 {
		t.Fatalf("queued recall not deducted: %+v", d)
	}
	s.events <- Event{Type: EventResult, Content: "private-background", Done: true}
	env.waitFor("queued user sent", 2*time.Second, func() bool {
		d := read()
		return len(d.Tasks) == 1 && d.Tasks[0].State == "running" && len(s.getSendCalls()) == 2
	})
	if d := read(); d.QueuedTotal != 0 || len(d.Recent) != 0 || len(d.Bots) != 1 || !d.Bots[0].RepliedAt.IsZero() || d.Bots[0].SubmittedAt.IsZero() {
		t.Fatalf("heartbeat overwrote user evidence: %+v", d)
	}
	s.events <- Event{Type: EventResult, Content: "private-actual-answer", Done: true}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("heartbeat did not finish draining")
	}
	if d := read(); len(d.Tasks) != 0 || len(d.Recent) != 1 || d.Recent[0].State != "completed" || len(d.Bots) != 1 || d.Bots[0].RepliedAt.IsZero() {
		t.Fatalf("missing real queued user turn: %+v", d)
	}
}

func TestMgmtActivityQueuedTotalSurvivesPlaceholderTransferAndDrop(t *testing.T) {
	e := newActivityTestEngine(t)
	read := activityReader(t, e)
	p := newCUJToolPlatform("test", "private-bot")
	states := make([]*interactiveState, 2)
	for i := range states {
		key := fmt.Sprintf("test:private-%d", i)
		e.ensureInteractiveStateForQueueing(key, p, nil)
		s := e.sessions.GetOrCreateActive(key)
		msg := activityMessage(key, "private-queued")
		msg.SessionKey = key
		if !e.queueMessageForBusySession(p, msg, key, s) {
			t.Fatal("queue admission failed")
		}
		old := e.interactiveStates[key]
		states[i] = &interactiveState{}
		adoptPendingFromPlaceholder(old, states[i])
		old.markStopped()
	}
	if d := read(); d.QueuedTotal != 2 || len(d.Tasks) != 0 {
		t.Fatalf("wrong queued total after transfer: %+v", d)
	}
	states[0].markStopped()
	e.notifyDroppedQueuedMessages(states[0], context.Canceled)
	if d := read(); d.QueuedTotal != 1 {
		t.Fatalf("cancellation counted twice: %+v", d)
	}
	e.notifyDroppedQueuedMessages(states[1], context.Canceled)
	if d := read(); d.QueuedTotal != 0 {
		t.Fatalf("dropped messages retained: %+v", d)
	}
}
