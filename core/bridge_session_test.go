package core

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBridge_ExpectedSessionIDRejectsStaleMessagesAndActions(t *testing.T) {
	bs, url := startTestBridge(t, "")
	bp := bs.NewPlatform("demo")
	e := NewEngine("demo", &stubAgent{}, []Platform{bp}, "", LangEnglish)
	t.Cleanup(func() { _ = e.Stop() })
	bs.RegisterEngine("demo", e, bp)
	key := "bridge:web-admin:demo"
	previous := e.sessions.NewSession(key, "first")
	active := e.sessions.NewSession(key, previous.ID) // a display name is not an ID
	var delivered atomic.Int32
	bp.handler = func(_ Platform, msg *Message) {
		delivered.Add(1)
		_ = bp.Reply(context.Background(), msg.ReplyCtx, msg.Content)
	}
	bp.navHandler = func(string, string) *Card {
		delivered.Add(1)
		return nil
	}
	conn := dialWS(t, url, nil)
	register(t, conn, "web", []string{"text", "card"})

	for _, tc := range []struct {
		project, key string
		expected     any
		action       string
	}{
		{"demo", key, previous.ID, ""},
		{"demo", key, nil, ""},
		{"demo", key, 1, ""},
		{"demo", key, "", ""},
		{"demo", key, "s", ""},
		{"gone", key, active.ID, ""}, // do not fall back to the only engine
		{"demo", "missing", active.ID, ""},
		{"demo", key, previous.ID, "cmd:/new"},
		{"demo", key, previous.ID, "perm:allow"},
		{"demo", key, previous.ID, "askq:yes"},
		{"demo", key, previous.ID, "act:/model"},
	} {
		kind := "message"
		if tc.action != "" {
			kind = "card_action"
		}
		mustWriteJSON(t, conn, map[string]any{
			"type": kind, "project": tc.project, "session_key": tc.key, "expected_session_id": tc.expected,
			"user_id": "test", "content": "stale", "action": tc.action, "msg_id": "same-id",
		})
		got := readMsg(t, conn)
		if got["type"] != "error" || got["code"] != "session_changed" || got["session_key"] != tc.key {
			t.Fatalf("guard for %+v: got %v, want session_changed", tc, got)
		}
	}
	if delivered.Load() != 0 || e.sessions.ActiveSessionID(key) != active.ID || e.sessions.ActiveSessionID("missing") != "" {
		t.Fatal("a rejected request was delivered or changed an active session")
	}

	// Rejections must not consume the dedup ID. Guarded message and card
	// dispatch still work, and omitting the field keeps first-contact routing.
	for _, payload := range []map[string]any{
		{"type": "message", "project": "demo", "session_key": key, "expected_session_id": active.ID, "user_id": "test", "msg_id": "same-id", "content": "ok"},
		{"type": "card_action", "project": "demo", "session_key": key, "expected_session_id": active.ID, "action": "cmd:ok"},
		{"type": "message", "session_key": "new", "user_id": "test", "msg_id": "first", "content": "ok"},
		{"type": "card_action", "session_key": "legacy", "action": "cmd:ok"},
	} {
		mustWriteJSON(t, conn, payload)
		got := readMsg(t, conn)
		if got["type"] != "reply" || got["content"] != "ok" || got["session_key"] != payload["session_key"] {
			t.Fatalf("accepted %v: unexpected frame %v", payload, got)
		}
	}
}

func TestBridge_ExpectedSessionIDRecheckedAfterReceipt(t *testing.T) {
	bs, url := startTestBridge(t, "")
	bp := bs.NewPlatform("demo")
	e := NewEngine("demo", &stubAgent{}, []Platform{bp}, "", LangEnglish)
	t.Cleanup(func() { _ = e.Stop() })
	bs.RegisterEngine("demo", e, bp)
	const key = "bridge:web-admin:demo"
	inbox := make(chan *Message, 1)
	bp.handler = func(_ Platform, msg *Message) { inbox <- msg }
	conn := dialWS(t, url, nil)
	register(t, conn, "web", []string{"text", "card"})

	// Pause between WS receipt and Engine admission, without relying on sleeps.
	for _, action := range []string{"", "cmd:/new", "perm:allow", "askq:yes"} {
		active := e.sessions.NewSession(key, "active")
		kind := "card_action"
		if action == "" {
			kind = "message"
		}
		mustWriteJSON(t, conn, map[string]any{
			"type": kind, "project": "demo", "session_key": key, "expected_session_id": active.ID,
			"user_id": "test", "content": "continue", "action": action,
		})
		var msg *Message
		select {
		case msg = <-inbox:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for guarded message")
		}
		if !e.sessions.DeleteByID(active.ID) {
			t.Fatal("failed to remove target")
		}
		if action == "askq:yes" {
			// A late rejection must not be sent to a replacement web adapter.
			conn = dialWS(t, url, nil)
			register(t, conn, "web", []string{"text", "card"})
			e.ReceiveMessage(bp, msg)
			mustWriteJSON(t, conn, map[string]any{"type": "ping"})
			if got := readMsg(t, conn); got["type"] != "pong" {
				t.Fatalf("replacement client received a stale reply: %v", got)
			}
		} else {
			e.ReceiveMessage(bp, msg)
			if got := readMsg(t, conn); got["code"] != "session_changed" {
				t.Fatalf("deleted target for %q: got %v", action, got)
			}
		}
		if msg.sessionGuard != nil || len(e.sessions.AllSessions()) != 0 {
			t.Fatal("rejected message retained its callback or created a replacement session")
		}
	}
}

func TestMessageSessionGuard_ExactTargetSurvivesIdleUnlessUserStartsNew(t *testing.T) {
	for _, content := range []string{"continue", "/new continue"} {
		t.Run(content, func(t *testing.T) {
			p := &stubPlatformEngine{n: "test"}
			e := NewEngine("demo", &resultAgent{session: newResultAgentSession("answer")}, []Platform{p}, "", LangEnglish)
			t.Cleanup(func() { _ = e.Stop() })
			e.SetResetOnIdle(time.Hour)
			const key = "test:chat:user"
			old := e.sessions.GetOrCreateActive(key)
			old.AddHistory("user", "context")
			old.mu.Lock()
			old.LastUserActivity = time.Now().Add(-2 * time.Hour)
			old.mu.Unlock()
			msg := &Message{
				SessionKey: key, Platform: "test", UserID: "test", Content: content, ReplyCtx: "reply",
				sessionGuard: &messageSessionGuard{target: old, reject: func() { t.Error("valid session rejected") }},
			}
			e.ReceiveMessage(p, msg)
			if got := waitForPlatformSend(p, 1, 2*time.Second); len(got) != 1 || got[0] != "answer" {
				t.Fatalf("unexpected reply: %v", got)
			}
			same := e.sessions.ActiveSessionID(key) == old.ID
			if same != (content == "continue") || msg.sessionGuard != nil {
				t.Fatal("wrong active session or retained admission callback")
			}
		})
	}
}

func TestSessionSwitch_AdmissionFencesOldCloseInBothDirections(t *testing.T) {
	for _, initiator := range []string{"/new", "act:/new", "management"} {
		t.Run(initiator, func(t *testing.T) {
			const key = "test:group:user"
			p := &stubPlatformEngine{n: "test"}
			e := NewEngine("demo", &resultAgent{session: newResultAgentSession("received")}, []Platform{p}, "", LangEnglish)
			t.Cleanup(func() { _ = e.Stop() })
			m := NewManagementServer(0, "", nil)
			m.RegisterEngine("demo", e)
			b := e.sessions.NewSession(key, "B")
			b.AddHistory("user", "keep B")
			a := e.sessions.NewSession(key, "A")
			process := newBlockingCloseSession("old-A")
			release := sync.OnceFunc(func() { close(process.releaseClose) })
			defer release()
			e.interactiveStates[key] = &interactiveState{agentSession: process, platform: p, stopCh: make(chan struct{})}
			switchToB := func() int {
				body := `{"session_key":"` + key + `","session_id":"` + b.ID + `"}`
				w := httptest.NewRecorder()
				m.handleProjectSessionSwitch(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), e)
				return w.Code
			}
			message := func(text string) *Message {
				return &Message{SessionKey: key, UserID: "test", Content: text, Platform: "test", ReplyCtx: "reply"}
			}
			done := make(chan int, 1)
			go func() {
				switch initiator {
				case "management":
					done <- switchToB()
					return
				case "/new":
					msg := message("/new")
					msg.sessionGuard = &messageSessionGuard{target: a, reject: func() { t.Error("unexpected rejection") }}
					e.ReceiveMessage(p, msg)
				default:
					e.handleCardNav(initiator, key)
				}
				done <- http.StatusOK
			}()
			select {
			case <-process.closeStarted:
			case <-time.After(2 * time.Second):
				t.Fatal("old process never started closing")
			}
			if switchToB() != http.StatusConflict {
				t.Fatal("management switched while the old session was closing")
			}
			if initiator == "management" {
				for _, text := range []string{"first", "supplement", "/new"} {
					e.ReceiveMessage(p, message(text))
				}
				e.handleCardNav("act:/new", key)
				if err := e.executeScheduledJob(scheduledJobSpec{sessionKey: key}); !errors.Is(err, errUpdateAdmissionClosed) {
					t.Fatalf("scheduled reuse during switch: %v", err)
				}
				if b.Busy() || e.sessions.ActiveSessionID(key) != b.ID || len(p.getSent()) != 3 {
					t.Fatal("a message entered B or the old queue during close")
				}
			}
			release()
			select {
			case code := <-done:
				if code != http.StatusOK {
					t.Fatalf("initial operation failed: %d", code)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("old close never released admission")
			}
			if h := b.GetHistory(0); len(h) != 1 || h[0].Content != "keep B" {
				t.Fatalf("old session operation changed B: %#v", h)
			}
			if initiator == "management" {
				e.ReceiveMessage(p, message("after close"))
				if replies := waitForPlatformSend(p, 4, 2*time.Second); len(replies) != 4 || replies[3] != "received" {
					t.Fatalf("ordinary chat did not resume: %v", replies)
				}
				if h := b.GetHistory(0); len(h) != 3 || h[1].Content != "after close" {
					t.Fatalf("wrong session after admission reopened: %#v", h)
				}
			}
		})
	}
}

func TestBridge_TracksOnlySessionsSelectedByThisConnection(t *testing.T) {
	bs, url := startTestBridge(t, "")
	bp := bs.NewPlatform("demo")
	e := NewEngine("demo", &stubListAgent{sessions: []AgentSessionInfo{{ID: "agent-history", Summary: "history"}}}, []Platform{bp}, "", LangEnglish)
	t.Cleanup(func() { _ = e.Stop() })
	bs.RegisterEngine("demo", e, bp)
	key := "bridge:web-admin:demo"
	old := e.sessions.NewSideSession(key, "old")
	old.SetAgentSessionID("agent-history", "stub")
	conn := dialWS(t, url, nil)
	registerWithMetadata(t, conn, "web", []string{"text", "card"}, map[string]any{"session_selection": true})
	id := ""
	for _, step := range []struct{ command, reason string }{
		{"/current", "created"}, {"/new", "new"}, {"/switch 1", "switch"}, {"act:/new", "new"}, {"act:/switch 1", "switch"},
	} {
		payload := map[string]any{"type": "message", "session_key": key, "project": "demo", "user_id": "test", "content": step.command}
		if id != "" {
			payload["expected_session_id"] = id
		}
		if strings.HasPrefix(step.command, "act:") {
			payload["type"], payload["action"] = "card_action", step.command
		}
		if step.reason == "switch" {
			old.AddHistory("user", "preserve")
		}
		mustWriteJSON(t, conn, payload)
		ack := readMsg(t, conn)
		if ack["type"] != "session_selected" || ack["previous_session_id"] != id || ack["reason"] != step.reason || ack["project"] != "demo" || ack["session_key"] != key {
			t.Fatalf("%s: invalid confirmation %v", step.command, ack)
		}
		id = ack["session_id"].(string)
		if id != e.sessions.ActiveSessionID(key) || (step.reason == "switch" && (id != old.ID || len(old.GetHistory(0)) == 0)) {
			t.Fatalf("%s: wrong session or erased history", step.command)
		}
		if reply := readMsg(t, conn); reply["type"] != "reply" && reply["type"] != "card" {
			t.Fatalf("%s: unexpected response %v", step.command, reply)
		}
	}
	other := e.sessions.NewSession(key, "other client")
	for _, expected := range []string{id, ""} {
		payload := map[string]any{"type": "message", "session_key": key, "project": "demo", "user_id": "test", "content": "/new"}
		if expected != "" {
			payload["expected_session_id"] = expected
		}
		mustWriteJSON(t, conn, payload)
		if got := readMsg(t, conn); got["code"] != "session_changed" || e.sessions.ActiveSessionID(key) != other.ID {
			t.Fatalf("silently followed external change: %v", got)
		}
	}
}

func TestBridge_RootHistoryCannotEnterWorkspaceSetup(t *testing.T) {
	e := newTestEngine()
	const key = "bridge:web-admin:demo"
	root := e.sessions.GetOrCreateActive(key)
	if !e.managementSessionRoutable(key) {
		t.Fatal("ordinary root chat should be available")
	}
	e.multiWorkspace = true
	if e.managementSessionRoutable(key) {
		t.Fatal("root history must remain read-only in workspace mode")
	}
	if _, err := e.switchManagementSession(key, root.ID); !errors.Is(err, errManagementSessionMissing) {
		t.Fatalf("root switch in workspace mode: %v", err)
	}
	rejected := false
	e.ReceiveMessage(&stubPlatformEngine{n: "test"}, &Message{
		SessionKey: key, UserID: "test", Content: "continue",
		sessionGuard: &messageSessionGuard{target: root, reject: func() { rejected = true }},
	})
	if !rejected || len(e.initFlows) != 0 {
		t.Fatal("stale prompt entered workspace initialization")
	}
	e.multiWorkspace = false
	e.bindSendWorkDir(key, t.TempDir())
	if e.managementSessionRoutable(key) {
		t.Fatal("redirected chat must not use an old root ID")
	}
}
