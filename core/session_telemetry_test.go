package core

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestSlowAgentSend_ExcludesWaitingForResult(t *testing.T) {
	for _, tc := range []struct {
		name     string
		slowSend bool
	}{
		{"fast send, slow result", false},
		{"slow send, fast result", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				logs, restore := captureSlog(t)
				defer restore()
				p := &stubPlatformEngine{n: "test"}
				as := newBlockingSendSession("agent-session")
				e := NewEngine("test", &resultAgent{session: as}, []Platform{p}, "", LangEnglish)
				defer e.cancel()
				msg := &Message{SessionKey: "test:sender", Content: "task", ReplyCtx: "ctx"}
				s := e.sessions.GetOrCreateActive(msg.SessionKey)
				if !s.TryLock() {
					t.Fatal("session already busy")
				}
				go func() {
					<-as.sendStarted
					if tc.slowSend {
						time.Sleep(slowAgentSend + time.Second)
					}
					close(as.unblock)
					if !tc.slowSend {
						time.Sleep(slowAgentSend + time.Second)
					}
					as.events <- Event{Type: EventResult, Content: "done", Done: true}
				}()
				e.processInteractiveMessage(p, msg, s)
				if got := p.getSent(); len(got) != 1 || got[0] != "done" {
					t.Fatalf("unexpected reply: %v", got)
				}
				if strings.Contains(logs.String(), `"msg":"slow agent send"`) != tc.slowSend {
					t.Errorf("unexpected send diagnostics: %s", logs)
				}
			})
		})
	}
}

func TestProcessInteractiveEvents_OmitsRemovedTokenTelemetry(t *testing.T) {
	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })

	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	t.Cleanup(e.cancel)
	sessionKey := "test:user1"
	session := e.sessions.GetOrCreateActive(sessionKey)
	agentSession := newControllableSession("s1")
	state := &interactiveState{agentSession: agentSession, platform: p, replyCtx: "ctx-1"}
	e.interactiveStates[sessionKey] = state

	agentSession.events <- Event{Type: EventResult, Done: false, Metadata: map[string]any{"compaction_continue": true}}
	agentSession.events <- Event{Type: EventResult, Content: "done", Done: true}
	e.processInteractiveEvents(state, session, e.sessions, sessionKey, "m1", time.Now(), nil, nil, nil)

	if got := p.getSent(); len(got) != 1 || got[0] != "done" {
		t.Fatalf("sent = %#v, want the completed reply after compaction", got)
	}

	var sawCompaction, sawCompletion bool
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode log record: %v", err)
		}
		for _, field := range []string{"input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"} {
			if _, ok := record[field]; ok {
				t.Errorf("log %q still contains removed token telemetry %q", record["msg"], field)
			}
		}
		switch record["msg"] {
		case "EventResult: non-terminal result event, continuing event loop":
			sawCompaction = true
		case "turn complete":
			sawCompletion = true
			if record["response_len"] != float64(len("done")) || record["session"] != session.ID {
				t.Errorf("completion log lost response diagnostics: %#v", record)
			}
		}
	}
	if !sawCompaction || !sawCompletion {
		t.Fatalf("compaction log = %t, completion log = %t; want both", sawCompaction, sawCompletion)
	}
}
