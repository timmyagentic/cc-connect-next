package core

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type preflightBlockedUpdateService struct {
	applied bool
}

func (s *preflightBlockedUpdateService) Prepare(context.Context) (PreparedUpdate, error) {
	return PreparedUpdate{
		Available: true,
		Release:   ReleaseInfo{TagName: "v9.9.9", Channel: "stable"},
	}, nil
}

func (s *preflightBlockedUpdateService) Apply(context.Context, PreparedUpdate) (UpdateResult, error) {
	s.applied = true
	return UpdateResult{Updated: true}, nil
}

func TestInstallPreparedUpdate_PreflightBlockPreservesServiceWithoutCallingApply(t *testing.T) {
	prevVer := CurrentVersion
	CurrentVersion = "v0.5.0"
	t.Cleanup(func() { CurrentVersion = prevVer })

	p := &stubPlatformEngine{n: "feishu"}
	agent := &cujAgent{}
	e := NewEngine("upgrade-preflight", agent, []Platform{p}, filepath.Join(t.TempDir(), "sessions.json"), LangEnglish)
	svc := &preflightBlockedUpdateService{}
	e.SetUpdateService(svc)
	e.SetUpdatePreflightFunc(func(context.Context) error {
		return errors.New("required dependency missing; existing service preserved")
	})
	plan := PreparedUpdate{
		Available: true,
		Release:   ReleaseInfo{TagName: "v9.9.9", Channel: "stable"},
	}
	msg := &Message{SessionKey: "feishu:dm1", Platform: "feishu", UserID: "admin1", IsDirect: true}
	e.installPreparedUpdate(p, msg, "tok-1", plan, svc, nil)

	if svc.applied {
		t.Fatal("service.Apply must not run when upgrade preflight fails")
	}
	sent := strings.Join(p.getSent(), "\n")
	if !strings.Contains(sent, "required dependency missing") {
		t.Fatalf("expected preflight failure message, got: %q", sent)
	}
}

func TestEngine_ConcurrentMultiBotSessionIsolation(t *testing.T) {
	platA := newCUJToolPlatform("feishu", "app-a")
	platB := newCUJToolPlatform("lark", "app-b")
	agent := &cujEnvRecordingAgent{cujAgent: &cujAgent{}}
	e := NewEngine("concurrent-bots", agent, []Platform{platA, platB}, filepath.Join(t.TempDir(), "sessions.json"), LangEnglish)
	e.SetPlatformToolRuntime(&cujToolRuntime{
		resolutions: map[string]PlatformToolSessionSpec{
			"app-a": {
				Env:         []string{"BOT_PROFILE=prof-a"},
				PathDirs:    []string{"/opt/tools-a/bin"},
				PromptBrief: "[tool]\napp-a",
				Tools: []AgentToolCapability{{
					ID: "external-cli", Invocation: "ext-cli --as bot",
					Description: "External bot CLI", DescriptionZH: "外部机器人 CLI",
					Availability: available("ready for app-a", "app-a 已就绪"),
				}},
			},
			"app-b": {
				Env:         []string{"BOT_PROFILE=prof-b"},
				PathDirs:    []string{"/opt/tools-b/bin"},
				PromptBrief: "[tool]\napp-b",
				Tools: []AgentToolCapability{{
					ID: "external-cli", Invocation: "ext-cli --as bot",
					Description: "External bot CLI", DescriptionZH: "外部机器人 CLI",
					Availability: available("ready for app-b", "app-b 已就绪"),
				}},
			},
		},
	})
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Stop() }()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		e.ReceiveMessage(platA, &Message{SessionKey: "feishu:chatA", Platform: "feishu", UserID: "u1", Content: "work A"})
	}()
	go func() {
		defer wg.Done()
		e.ReceiveMessage(platB, &Message{SessionKey: "lark:chatB", Platform: "lark", UserID: "u2", Content: "work B"})
	}()
	wg.Wait()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(platA.getSent()) >= 1 && len(platB.getSent()) >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(platA.getSent()) < 1 || len(platB.getSent()) < 1 {
		t.Fatalf("did not receive replies: A=%v B=%v", platA.getSent(), platB.getSent())
	}

	envs := agent.capturedEnvs()
	if len(envs) != 2 {
		t.Fatalf("expected 2 concurrent sessions, got %d", len(envs))
	}
	hasA, hasB := false, false
	for _, env := range envs {
		if slices.Contains(env, "BOT_PROFILE=prof-a") && !slices.Contains(env, "BOT_PROFILE=prof-b") {
			hasA = true
		}
		if slices.Contains(env, "BOT_PROFILE=prof-b") && !slices.Contains(env, "BOT_PROFILE=prof-a") {
			hasB = true
		}
	}
	if !hasA || !hasB {
		t.Fatalf("concurrent multi-bot envs collided: %#v", envs)
	}

	manifest := e.QueryAgentCapabilityManifest("feishu:chatA", "", false)
	foundTool := false
	for _, tool := range manifest.Tools {
		if tool.ID == "external-cli" && tool.Availability.State == CapabilityAvailable && strings.Contains(tool.Availability.Reason, "app-a") {
			foundTool = true
		}
	}
	if !foundTool {
		t.Fatalf("manifest missing session-bound external tool: %+v", manifest.Tools)
	}
}

type busyIsolationSession struct {
	id         string
	env        []string
	events     chan Event
	mu         sync.Mutex
	alive      bool
	sends      []string
	steers     []string
	preGate    chan struct{} // if non-nil, Send blocks here BEFORE returning (contextSending=true)
	preSignal  chan struct{} // closed once Send enters preGate
	turnGate   chan struct{} // if non-nil, EventResult waits on this channel after Send returns
	turnSignal chan struct{} // closed once first Send starts
	steerHit   chan string
}

func (s *busyIsolationSession) Send(prompt string, _ []ImageAttachment, _ []FileAttachment) error {
	s.mu.Lock()
	s.sends = append(s.sends, prompt)
	preGate := s.preGate
	preSig := s.preSignal
	turnGate := s.turnGate
	turnSig := s.turnSignal
	s.preGate = nil
	s.preSignal = nil
	s.turnGate = nil
	s.turnSignal = nil
	s.mu.Unlock()

	if preSig != nil {
		close(preSig)
	}
	if preGate != nil {
		<-preGate
	}
	if turnSig != nil {
		close(turnSig)
	}
	// Match real Codex app-server: Send submits the turn and returns promptly
	// (clearing contextSending) while the turn stays in flight until EventResult.
	s.events <- Event{Type: EventText, Content: "working:" + s.id}
	if turnGate != nil {
		go func() {
			<-turnGate
			s.mu.Lock()
			alive := s.alive
			if alive {
				s.events <- Event{Type: EventResult, Content: "done:" + s.id, Done: true, SessionID: s.id}
			}
			s.mu.Unlock()
		}()
		return nil
	}
	s.events <- Event{Type: EventResult, Content: "done:" + s.id, Done: true, SessionID: s.id}
	return nil
}

func (s *busyIsolationSession) Steer(prompt string, _ []ImageAttachment, _ []FileAttachment) error {
	s.mu.Lock()
	s.steers = append(s.steers, prompt)
	hit := s.steerHit
	s.mu.Unlock()
	if hit != nil {
		select {
		case hit <- prompt:
		default:
		}
	}
	return nil
}

func (s *busyIsolationSession) RespondPermission(string, PermissionResult) error { return nil }
func (s *busyIsolationSession) Events() <-chan Event                             { return s.events }
func (s *busyIsolationSession) CurrentSessionID() string                         { return s.id }
func (s *busyIsolationSession) Alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alive
}
func (s *busyIsolationSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alive {
		s.alive = false
		close(s.events)
	}
	return nil
}

type busyIsolationAgent struct {
	mu           sync.Mutex
	currentEnv   []string
	sessions     []*busyIsolationSession
	firstPreGate chan struct{}
	firstPreSig  chan struct{}
	firstSendGat chan struct{} // applied to session 0 turn completion
	firstSendSig chan struct{}
	steerHit     chan string
}

func (a *busyIsolationAgent) Name() string               { return "codex-like" }
func (a *busyIsolationAgent) SupportsPerTurnModel() bool { return true }
func (a *busyIsolationAgent) ListSessions(context.Context) ([]AgentSessionInfo, error) {
	return nil, nil
}
func (a *busyIsolationAgent) Stop() error { return nil }
func (a *busyIsolationAgent) SetSessionEnv(env []string) {
	a.mu.Lock()
	a.currentEnv = append([]string(nil), env...)
	a.mu.Unlock()
}

func (a *busyIsolationAgent) StartSession(_ context.Context, _ string) (AgentSession, error) {
	a.mu.Lock()
	idx := len(a.sessions)
	env := append([]string(nil), a.currentEnv...)
	var preGate, preSig, turnGate, turnSig chan struct{}
	if idx == 0 {
		preGate = a.firstPreGate
		preSig = a.firstPreSig
		turnGate = a.firstSendGat
		turnSig = a.firstSendSig
		a.firstPreGate = nil
		a.firstPreSig = nil
		a.firstSendGat = nil
		a.firstSendSig = nil
	}
	steerHit := a.steerHit
	a.mu.Unlock()

	s := &busyIsolationSession{
		id:         "sess-" + string(rune('0'+idx)),
		env:        env,
		events:     make(chan Event, 16),
		alive:      true,
		preGate:    preGate,
		preSignal:  preSig,
		turnGate:   turnGate,
		turnSignal: turnSig,
		steerHit:   steerHit,
	}
	a.mu.Lock()
	a.sessions = append(a.sessions, s)
	a.mu.Unlock()
	return s, nil
}

func (a *busyIsolationAgent) snapshotSessions() []*busyIsolationSession {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]*busyIsolationSession(nil), a.sessions...)
}

func newBusyMultiBotRuntime() *cujToolRuntime {
	return &cujToolRuntime{
		resolutions: map[string]PlatformToolSessionSpec{
			"app-a": {
				Env:         []string{"BOT_PROFILE=prof-a"},
				PromptBrief: "[tool]\napp-a",
			},
			"app-b": {
				Env:         []string{"BOT_PROFILE=prof-b"},
				PromptBrief: "[tool]\napp-b",
			},
			"app-unbound": {
				Env:         []string{"BOT_PROFILE=__sentinel__"},
				PromptBrief: "[tool]\nunbound",
			},
		},
	}
}

func waitPresentationOpen(t *testing.T, e *Engine, key string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		e.interactiveMu.Lock()
		st := e.interactiveStates[key]
		e.interactiveMu.Unlock()
		if st != nil {
			st.mu.Lock()
			open := st.presentationOpen && !st.contextSending && st.agentSession != nil && st.agentSession.Alive()
			st.mu.Unlock()
			if open {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for presentationOpen on %s", key)
}

func waitSentContains(t *testing.T, p *cujToolPlatform, substr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(strings.Join(p.getSent(), "\n"), substr) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q on %s; got: %v", substr, p.bindingID, p.getSent())
}

func TestEngine_ReceiveMessage_BusyMultiBotIsolation_SteerQueueStartupAndPS(t *testing.T) {
	const sharedKey = "feishu:oc_shared:u1"

	t.Run("busy_steer_and_fifo_queue_isolation", func(t *testing.T) {
		platA := newCUJToolPlatform("feishu", "app-a")
		platB := newCUJToolPlatform("feishu", "app-b")
		platU := newCUJToolPlatform("feishu", "app-unbound")
		sendGate := make(chan struct{})
		sendSig := make(chan struct{})
		agent := &busyIsolationAgent{firstSendGat: sendGate, firstSendSig: sendSig}
		e := NewEngine("busy-iso", agent, []Platform{platA, platB, platU}, filepath.Join(t.TempDir(), "sessions.json"), LangEnglish)
		e.SetBusyMessageMode(BusyMessageModeSteer)
		e.SetPlatformToolRuntime(newBusyMultiBotRuntime())
		if err := e.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = e.Stop() }()

		e.ReceiveMessage(platA, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "turn from A"})
		<-sendSig
		waitPresentationOpen(t, e, sharedKey)

		// While A is busy in steer mode, B and unbound U send normal messages on the SAME sessionKey.
		e.ReceiveMessage(platB, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "turn from B"})
		e.ReceiveMessage(platU, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "turn from U"})

		// Neither B nor U may steer into A's live process.
		sessA := agent.snapshotSessions()[0]
		sessA.mu.Lock()
		steersDuringA := len(sessA.steers)
		sessA.mu.Unlock()
		if steersDuringA != 0 {
			t.Fatalf("other bots steered into A's live process: %v", sessA.steers)
		}

		close(sendGate)
		waitSentContains(t, platA, "done:sess-0")
		waitSentContains(t, platB, "done:sess-1")
		waitSentContains(t, platU, "done:sess-2")

		sessions := agent.snapshotSessions()
		if len(sessions) != 3 {
			t.Fatalf("expected 3 isolated backend sessions (A, B, U), got %d", len(sessions))
		}
		wantProfiles := []string{"BOT_PROFILE=prof-a", "BOT_PROFILE=prof-b", "BOT_PROFILE=__sentinel__"}
		wantBriefs := []string{"[tool]\napp-a", "[tool]\napp-b", "[tool]\nunbound"}
		wantBodies := []string{"turn from A", "turn from B", "turn from U"}
		for i, s := range sessions {
			if !slices.Contains(s.env, wantProfiles[i]) {
				t.Fatalf("session %d env = %v, want %s", i, s.env, wantProfiles[i])
			}
			s.mu.Lock()
			sends := append([]string(nil), s.sends...)
			steers := append([]string(nil), s.steers...)
			s.mu.Unlock()
			if len(steers) != 0 {
				t.Fatalf("session %d unexpected steers: %v", i, steers)
			}
			if len(sends) != 1 || !strings.Contains(sends[0], wantBriefs[i]) || !strings.Contains(sends[0], wantBodies[i]) {
				t.Fatalf("session %d sends = %q, want brief %q and body %q", i, sends, wantBriefs[i], wantBodies[i])
			}
		}
	})

	t.Run("explicit_ps_rejects_other_bot_and_keeps_same_bot_steer", func(t *testing.T) {
		platA := newCUJToolPlatform("feishu", "app-a")
		platB := newCUJToolPlatform("feishu", "app-b")
		platU := newCUJToolPlatform("feishu", "app-unbound")
		sendGate := make(chan struct{})
		sendSig := make(chan struct{})
		steerHit := make(chan string, 4)
		agent := &busyIsolationAgent{firstSendGat: sendGate, firstSendSig: sendSig, steerHit: steerHit}
		e := NewEngine("busy-ps", agent, []Platform{platA, platB, platU}, filepath.Join(t.TempDir(), "sessions.json"), LangEnglish)
		e.SetBusyMessageMode(BusyMessageModeSteer)
		e.SetPlatformToolRuntime(newBusyMultiBotRuntime())
		if err := e.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = e.Stop() }()

		e.ReceiveMessage(platA, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "turn from A"})
		<-sendSig
		waitPresentationOpen(t, e, sharedKey)

		// B and U try explicit /ps while A is running: must be rejected cleanly without touching A.
		e.ReceiveMessage(platB, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "/ps hijack from B"})
		e.ReceiveMessage(platU, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "/ps hijack from U"})

		sessA := agent.snapshotSessions()[0]
		sessA.mu.Lock()
		if len(sessA.steers) != 0 {
			sessA.mu.Unlock()
			t.Fatalf("other bots hijacked A via /ps: %v", sessA.steers)
		}
		sessA.mu.Unlock()
		if len(platB.getSent()) == 0 || len(platU.getSent()) == 0 {
			t.Fatalf("expected safe rejection replies to B/U; got B=%v U=%v", platB.getSent(), platU.getSent())
		}

		// Same bot A can still /ps into its own in-flight turn.
		e.ReceiveMessage(platA, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "/ps supplement from A"})
		select {
		case got := <-steerHit:
			if !strings.Contains(got, "supplement from A") {
				t.Fatalf("unexpected steer prompt: %q", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("same-bot /ps did not steer into A")
		}

		close(sendGate)
		waitSentContains(t, platA, "done:sess-0")
		if len(agent.snapshotSessions()) != 1 {
			t.Fatalf("expected only A's single session, got %d", len(agent.snapshotSessions()))
		}
	})

	t.Run("same_bot_busy_steer_continuity", func(t *testing.T) {
		platA := newCUJToolPlatform("feishu", "app-a")
		sendGate := make(chan struct{})
		sendSig := make(chan struct{})
		steerHit := make(chan string, 4)
		agent := &busyIsolationAgent{firstSendGat: sendGate, firstSendSig: sendSig, steerHit: steerHit}
		e := NewEngine("busy-same", agent, []Platform{platA}, filepath.Join(t.TempDir(), "sessions.json"), LangEnglish)
		e.SetBusyMessageMode(BusyMessageModeSteer)
		e.SetPlatformToolRuntime(newBusyMultiBotRuntime())
		if err := e.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = e.Stop() }()

		e.ReceiveMessage(platA, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "first from A"})
		<-sendSig
		waitPresentationOpen(t, e, sharedKey)

		e.ReceiveMessage(platA, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "followup from A"})
		select {
		case got := <-steerHit:
			if !strings.Contains(got, "followup from A") {
				t.Fatalf("unexpected steer prompt: %q", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("same-bot busy message did not steer into A")
		}

		close(sendGate)
		waitSentContains(t, platA, "done:sess-0")
		if len(agent.snapshotSessions()) != 1 {
			t.Fatalf("same-bot steer should reuse session 0, got %d sessions", len(agent.snapshotSessions()))
		}
	})

	t.Run("startup_period_other_bot_isolated_same_bot_steers", func(t *testing.T) {
		platA := newCUJToolPlatform("feishu", "app-a")
		platB := newCUJToolPlatform("feishu", "app-b")
		preGate := make(chan struct{})
		preSig := make(chan struct{})
		sendGate := make(chan struct{})
		sendSig := make(chan struct{})
		steerHit := make(chan string, 4)
		agent := &busyIsolationAgent{
			firstPreGate: preGate,
			firstPreSig:  preSig,
			firstSendGat: sendGate,
			firstSendSig: sendSig,
			steerHit:     steerHit,
		}
		e := NewEngine("busy-startup", agent, []Platform{platA, platB}, filepath.Join(t.TempDir(), "sessions.json"), LangEnglish)
		e.SetBusyMessageMode(BusyMessageModeSteer)
		e.SetPlatformToolRuntime(newBusyMultiBotRuntime())
		if err := e.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = e.Stop() }()

		e.ReceiveMessage(platA, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "startup turn A"})
		<-preSig

		// While A is in startup/contextSending (before Send returns or presentation opens),
		// both B and A send busy messages on the exact same sessionKey.
		e.ReceiveMessage(platB, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "startup msg from B"})
		e.ReceiveMessage(platA, &Message{SessionKey: sharedKey, Platform: "feishu", UserID: "u1", Content: "startup supplement from A"})

		// Release A's Send so presentation opens and delayed startup steers flush.
		close(preGate)
		<-sendSig

		select {
		case got := <-steerHit:
			if !strings.Contains(got, "startup supplement from A") {
				t.Fatalf("wrong startup supplement steered into A: %q", got)
			}
			if strings.Contains(got, "startup msg from B") {
				t.Fatalf("B's startup message leaked into A's steer: %q", got)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("same-bot startup supplement did not steer into A")
		}

		close(sendGate)
		waitSentContains(t, platA, "done:sess-0")
		waitSentContains(t, platB, "done:sess-1")

		sessions := agent.snapshotSessions()
		if len(sessions) != 2 {
			t.Fatalf("expected 2 isolated sessions (A then B), got %d", len(sessions))
		}
		if !slices.Contains(sessions[0].env, "BOT_PROFILE=prof-a") || !slices.Contains(sessions[1].env, "BOT_PROFILE=prof-b") {
			t.Fatalf("session envs mismatched: s0=%v s1=%v", sessions[0].env, sessions[1].env)
		}
		sessions[0].mu.Lock()
		for _, st := range sessions[0].steers {
			if strings.Contains(st, "startup msg from B") {
				sessions[0].mu.Unlock()
				t.Fatalf("B leaked into A's steers: %v", sessions[0].steers)
			}
		}
		sessions[0].mu.Unlock()
		sessions[1].mu.Lock()
		if len(sessions[1].sends) != 1 || !strings.Contains(sessions[1].sends[0], "startup msg from B") || !strings.Contains(sessions[1].sends[0], "[tool]\napp-b") {
			sessions[1].mu.Unlock()
			t.Fatalf("B session sends = %q", sessions[1].sends)
		}
		sessions[1].mu.Unlock()
	})
}

type dynamicToolRuntime struct {
	mu           sync.Mutex
	spec         PlatformToolSessionSpec
	blockOnAppID string
	probeEntered chan struct{}
	probeRelease chan struct{}
}

func (r *dynamicToolRuntime) ResolvePlatformTools(_ context.Context, p Platform) PlatformToolSessionSpec {
	r.mu.Lock()
	blockID := r.blockOnAppID
	entered := r.probeEntered
	release := r.probeRelease
	r.mu.Unlock()

	if blockID != "" && p != nil {
		if b, ok := p.(PlatformBinding); ok && b.RuntimeBindingID() == blockID {
			r.mu.Lock()
			r.blockOnAppID = ""
			r.mu.Unlock()
			if entered != nil {
				close(entered)
			}
			if release != nil {
				<-release
			}
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	return r.spec
}

func TestEngine_LiveSessionRefreshesOnToolRecoveryAndProbeDoesNotHoldInteractiveMu(t *testing.T) {
	t.Run("recycles_live_session_when_profile_recovers_from_sentinel", func(t *testing.T) {
		platA := newCUJToolPlatform("feishu", "app-a")
		agent := &busyIsolationAgent{}
		rt := &dynamicToolRuntime{
			spec: PlatformToolSessionSpec{
				Env:         []string{"BOT_PROFILE=__sentinel__"},
				PromptBrief: "[tool]\nunavailable",
			},
		}
		e := NewEngine("tool-refresh", agent, []Platform{platA}, filepath.Join(t.TempDir(), "sessions.json"), LangEnglish)
		e.SetPlatformToolRuntime(rt)
		if err := e.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = e.Stop() }()

		const key = "feishu:oc_refresh:u1"
		e.ReceiveMessage(platA, &Message{SessionKey: key, Platform: "feishu", UserID: "u1", Content: "turn 1 broken"})
		waitSentContains(t, platA, "done:sess-0")

		// Simulate operator fixing lark-cli profile (TTL elapsed / /doctor refreshed).
		rt.mu.Lock()
		rt.spec = PlatformToolSessionSpec{
			Env:         []string{"BOT_PROFILE=prof-a"},
			PromptBrief: "[tool]\nready-a",
		}
		rt.mu.Unlock()

		e.ReceiveMessage(platA, &Message{SessionKey: key, Platform: "feishu", UserID: "u1", Content: "turn 2 recovered"})
		waitSentContains(t, platA, "done:sess-1")

		// Turn 3 with unchanged ready spec must reuse sess-1 without recycling again.
		e.ReceiveMessage(platA, &Message{SessionKey: key, Platform: "feishu", UserID: "u1", Content: "turn 3 steady"})
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			sessions := agent.snapshotSessions()
			if len(sessions) == 2 {
				sessions[1].mu.Lock()
				n := len(sessions[1].sends)
				sessions[1].mu.Unlock()
				if n >= 2 {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
		}

		sessions := agent.snapshotSessions()
		if len(sessions) != 2 {
			t.Fatalf("expected exactly 2 sessions (sentinel -> recovered -> steady reuse), got %d", len(sessions))
		}
		if !slices.Contains(sessions[0].env, "BOT_PROFILE=__sentinel__") {
			t.Fatalf("session 0 env = %v, want sentinel", sessions[0].env)
		}
		if !slices.Contains(sessions[1].env, "BOT_PROFILE=prof-a") {
			t.Fatalf("session 1 env = %v, want prof-a", sessions[1].env)
		}
		sessions[1].mu.Lock()
		if len(sessions[1].sends) != 2 || !strings.Contains(sessions[1].sends[0], "[tool]\nready-a") {
			sessions[1].mu.Unlock()
			t.Fatalf("session 1 sends = %q, want ready-a brief on recovered turn", sessions[1].sends)
		}
		sessions[1].mu.Unlock()
	})

	t.Run("slow_cli_probe_does_not_block_interactiveMu_for_other_sessions", func(t *testing.T) {
		platSlow := newCUJToolPlatform("feishu", "app-slow")
		platOther := newCUJToolPlatform("feishu", "app-other")
		probeEntered := make(chan struct{})
		probeRelease := make(chan struct{})
		rt := &dynamicToolRuntime{
			spec: PlatformToolSessionSpec{
				Env:         []string{"BOT_PROFILE=prof-ok"},
				PromptBrief: "[tool]\nok",
			},
			blockOnAppID: "app-slow",
			probeEntered: probeEntered,
			probeRelease: probeRelease,
		}
		agent := &busyIsolationAgent{}
		e := NewEngine("probe-lock", agent, []Platform{platSlow, platOther}, filepath.Join(t.TempDir(), "sessions.json"), LangEnglish)
		e.SetPlatformToolRuntime(rt)
		if err := e.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = e.Stop() }()

		e.ReceiveMessage(platSlow, &Message{SessionKey: "feishu:oc_slow:u1", Platform: "feishu", UserID: "u1", Content: "slow start"})
		select {
		case <-probeEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for slow probe to start")
		}

		// While platSlow is blocked inside ResolvePlatformTools, interactiveMu must be free
		// and /stop on another session must complete without waiting for the probe.
		stopDone := make(chan struct{})
		go func() {
			e.ReceiveMessage(platOther, &Message{SessionKey: "feishu:oc_other:u2", Platform: "feishu", UserID: "u2", Content: "/stop"})
			close(stopDone)
		}()
		select {
		case <-stopDone:
		case <-time.After(500 * time.Millisecond):
			close(probeRelease)
			t.Fatal("other session /stop was blocked by slow external CLI probe holding interactiveMu")
		}

		close(probeRelease)
		waitSentContains(t, platSlow, "done:sess-0")
	})
}
