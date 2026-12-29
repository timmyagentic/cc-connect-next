package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type welcomeTestAgent struct {
	stubAgent
	displayName string
	workDir     string
	mode        string
	modes       []PermissionModeInfo
	startCalls  int
}

func (a *welcomeTestAgent) CLIBinaryName() string  { return "codex" }
func (a *welcomeTestAgent) CLIDisplayName() string { return a.displayName }
func (a *welcomeTestAgent) GetWorkDir() string     { return a.workDir }
func (a *welcomeTestAgent) SetWorkDir(dir string)  { a.workDir = dir }
func (a *welcomeTestAgent) SetMode(mode string)    { a.mode = mode }
func (a *welcomeTestAgent) GetMode() string        { return a.mode }
func (a *welcomeTestAgent) PermissionModes() []PermissionModeInfo {
	return a.modes
}
func (a *welcomeTestAgent) StartSession(ctx context.Context, sessionID string) (AgentSession, error) {
	a.startCalls++
	return a.stubAgent.StartSession(ctx, sessionID)
}

type welcomeCardPlatform struct {
	stubCardPlatform
	mu            sync.Mutex
	cardErr       error
	repliedCards  []*Card
	sentCards     []*Card
	welcomeSource DirectWelcomeCallbacks
}

func (p *welcomeCardPlatform) SetDirectWelcomeCallbacks(cb DirectWelcomeCallbacks) {
	p.mu.Lock()
	p.welcomeSource = cb
	p.mu.Unlock()
}

func (p *welcomeCardPlatform) ReplyCard(ctx context.Context, rctx any, card *Card) error {
	p.mu.Lock()
	err := p.cardErr
	if err == nil {
		p.repliedCards = append(p.repliedCards, card)
	}
	p.mu.Unlock()
	if err != nil {
		return err
	}
	return p.stubCardPlatform.ReplyCard(ctx, rctx, card)
}

func (p *welcomeCardPlatform) SendCard(ctx context.Context, rctx any, card *Card) error {
	p.mu.Lock()
	err := p.cardErr
	if err == nil {
		p.sentCards = append(p.sentCards, card)
	}
	p.mu.Unlock()
	if err != nil {
		return err
	}
	return p.stubCardPlatform.SendCard(ctx, rctx, card)
}

func (p *welcomeCardPlatform) getCards() (sent, replied []*Card) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]*Card(nil), p.sentCards...), append([]*Card(nil), p.repliedCards...)
}

func newWelcomeCodexAgent(mode string) *welcomeTestAgent {
	return &welcomeTestAgent{
		displayName: "Codex",
		workDir:     "/Users/secret-owner/private/repo-path",
		mode:        mode,
		modes: []PermissionModeInfo{
			{Key: "suggest", Name: "Suggest", NameZh: "建议", Desc: "Read-only sandbox; asks before tool calls", DescZh: "只读沙箱；执行前询问确认"},
			{Key: "full-auto", Name: "Full Auto", NameZh: "全自动", Desc: "Workspace-write sandbox, no approval prompts", DescZh: "工作区可写沙箱，不弹审批"},
			{Key: "yolo", Name: "YOLO", NameZh: "YOLO 模式", Desc: "Broad filesystem and network access without approvals; configured macOS privacy rules still apply", DescZh: "无需审批，广泛访问文件系统和网络；已配置的 macOS 隐私规则仍然生效"},
		},
	}
}

func TestStartCommand_DispatchesAndRendersTruthfulWelcomeCard(t *testing.T) {
	ag := newWelcomeCodexAgent("yolo")
	p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
	e := NewEngine("billing-service", ag, []Platform{p}, "", LangChinese)

	e.ReceiveMessage(p, &Message{
		SessionKey: "chat:dm1:u1",
		Platform:   "chat",
		UserID:     "u1",
		Content:    "/start",
		ReplyCtx:   "dm1",
		IsDirect:   true,
	})

	_, replied := p.getCards()
	if len(replied) != 1 {
		t.Fatalf("expected 1 replied welcome card, got %d (sent text=%v)", len(replied), p.getSent())
	}
	if ag.startCalls != 0 {
		t.Fatalf("/start must not start an agent session, got %d starts", ag.startCalls)
	}
	if e.sessions.HasPriorConversation("chat:dm1:u1") {
		t.Fatal("/start must not record prior conversation or mutate history")
	}

	rendered := replied[0].RenderText()
	for _, want := range []string{
		"本机 Codex",
		"billing-service",
		"Full Access",
		"`yolo`",
		"macOS 隐私规则",
		"目录结构",
		"git 提交",
		"TODO",
		"/status",
		"/help",
		"/start",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("welcome card missing %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "YOLO 模式") {
		t.Fatalf("welcome card should use consistent Full Access label instead of YOLO 模式:\n%s", rendered)
	}
	if strings.Contains(rendered, ag.workDir) || strings.Contains(rendered, "/Users/") {
		t.Fatalf("welcome card leaked absolute workDir path:\n%s", rendered)
	}

	buttons := replied[0].CollectButtons()
	if len(buttons) != 1 || len(buttons[0]) != 2 {
		t.Fatalf("expected 1 row of 2 concise buttons, got %#v", buttons)
	}
	if buttons[0][0].Data != "cmd:/status" || buttons[0][1].Data != "cmd:/help" {
		t.Fatalf("unexpected welcome buttons: %#v", buttons[0])
	}
}

func TestStartCommand_GroupChatDoesNotLeakPrivateDetails(t *testing.T) {
	ag := newWelcomeCodexAgent("yolo")
	p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
	e := NewEngine("secret-billing-project", ag, []Platform{p}, "", LangChinese)

	e.ReceiveMessage(p, &Message{
		SessionKey: "chat:grp1:u1",
		Platform:   "chat",
		GroupID:    "grp1",
		UserID:     "u1",
		Content:    "/start",
		ReplyCtx:   "grp1",
		IsDirect:   false,
	})

	_, repliedCards := p.getCards()
	if len(repliedCards) != 0 {
		t.Fatalf("group /start should not send private DM welcome card, got %d", len(repliedCards))
	}
	sent := p.getSent()
	if len(sent) != 1 {
		t.Fatalf("expected 1 brief group reply, got %d", len(sent))
	}
	if strings.Contains(sent[0], "secret-billing-project") || strings.Contains(sent[0], "Full Access") || strings.Contains(sent[0], "yolo") {
		t.Fatalf("group /start leaked private project or permission details: %s", sent[0])
	}
	if !strings.Contains(sent[0], "/help") {
		t.Fatalf("expected /help hint in group greeting when enabled: %s", sent[0])
	}

	// When /help is disabled, group /start must not advertise /help either.
	e.SetDisabledCommands([]string{"help"})
	p.clearSent()
	e.ReceiveMessage(p, &Message{
		SessionKey: "chat:grp1:u1",
		Platform:   "chat",
		GroupID:    "grp1",
		UserID:     "u1",
		Content:    "/start",
		ReplyCtx:   "grp1",
		IsDirect:   false,
	})
	sent = p.getSent()
	if len(sent) != 1 || strings.Contains(sent[0], "/help") {
		t.Fatalf("group /start advertised disabled /help: %v", sent)
	}
}

func TestWelcome_TruthfulUnknownMultiProjectAndMultiWorkspacePermissions(t *testing.T) {
	t.Run("unknown project and no ModeSwitcher never guesses", func(t *testing.T) {
		p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
		e := NewEngine("", &stubAgent{}, []Platform{p}, "", LangEnglish)

		if err := p.welcomeSource.SendWelcome(p, DirectWelcomeEvent{
			Platform:   "chat",
			SessionKey: "chat:dm:u1",
			ChannelKey: "dm",
			UserID:     "u1",
			ReplyCtx:   "dm",
		}); err != nil {
			t.Fatalf("SendWelcome error = %v", err)
		}
		sent, _ := p.getCards()
		if len(sent) != 1 {
			t.Fatalf("expected 1 sent card, got %d", len(sent))
		}
		text := sent[0].RenderText()
		if !strings.Contains(text, e.i18n.T(MsgWelcomeProjectUnknown)) {
			t.Errorf("expected unknown project label, got:\n%s", text)
		}
		if !strings.Contains(text, e.i18n.T(MsgWelcomePermissionUnknown)) {
			t.Errorf("expected unknown permission label, got:\n%s", text)
		}
	})

	t.Run("ambiguous multi-project omits single-project buttons and never guesses", func(t *testing.T) {
		ag := newWelcomeCodexAgent("full-auto")
		p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
		e := NewEngine("proj-a", ag, []Platform{p}, "", LangChinese)

		if err := p.welcomeSource.SendWelcome(p, DirectWelcomeEvent{
			Platform:          "chat",
			SessionKey:        "chat:dm:u1",
			ChannelKey:        "dm",
			UserID:            "u1",
			ReplyCtx:          "dm",
			AmbiguousProjects: true,
		}); err != nil {
			t.Fatalf("SendWelcome error = %v", err)
		}
		sent, _ := p.getCards()
		if len(sent) != 1 {
			t.Fatalf("expected 1 sent card, got %d", len(sent))
		}
		text := sent[0].RenderText()
		if strings.Contains(text, "proj-a") || strings.Contains(text, "full-auto") {
			t.Fatalf("ambiguous multi-project welcome must not guess project or mode:\n%s", text)
		}
		if !strings.Contains(text, e.i18n.T(MsgWelcomeProjectMulti)) || !strings.Contains(text, e.i18n.T(MsgWelcomePermissionMulti)) {
			t.Fatalf("expected multi-project truthful copy:\n%s", text)
		}
		if sent[0].HasButtons() {
			t.Fatalf("ambiguous multi-project card should omit single-project buttons, got %#v", sent[0].CollectButtons())
		}
	})

	t.Run("multi-workspace reads existing workspace agent mode and never falls back to root mode", func(t *testing.T) {
		baseDir := t.TempDir()
		bindingPath := baseDir + "/bindings.json"
		rootAgent := newWelcomeCodexAgent("yolo") // root has Full Access
		p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
		e := NewEngine("ws-proj", rootAgent, []Platform{p}, "", LangChinese)
		e.SetMultiWorkspace(baseDir, bindingPath)

		// Unbound channel -> must NOT show root yolo mode.
		unbound := e.renderWelcomeCard("dm_unbound", "u1", false).RenderText()
		if !strings.Contains(unbound, "暂未绑定仓库") || !strings.Contains(unbound, "未知（待确认）") {
			t.Fatalf("unbound multi-workspace should report unbound + unknown permission:\n%s", unbound)
		}
		if strings.Contains(unbound, "Full Access") || strings.Contains(unbound, "yolo") || strings.Contains(unbound, baseDir) {
			t.Fatalf("unbound multi-workspace leaked root mode or baseDir:\n%s", unbound)
		}

		// Bound channel whose workspace agent is NOT initialized in pool -> still unknown, must not initialize pool or show root mode!
		wsPath := "/Users/private/secret-workspace"
		e.workspaceBindings.Bind("project:ws-proj", "dm_bound", "DM", wsPath)
		boundUninitialized := e.renderWelcomeCard("dm_bound", "u1", false).RenderText()
		if !strings.Contains(boundUninitialized, "已绑定工作区") || !strings.Contains(boundUninitialized, "未知（待确认）") {
			t.Fatalf("uninitialized bound workspace should show unknown permission:\n%s", boundUninitialized)
		}
		if strings.Contains(boundUninitialized, "Full Access") || strings.Contains(boundUninitialized, "yolo") || strings.Contains(boundUninitialized, "/Users/private") {
			t.Fatalf("uninitialized bound workspace leaked root mode or path:\n%s", boundUninitialized)
		}
		if e.workspacePool.Get(wsPath) != nil {
			t.Fatal("welcome rendering must not initialize workspace state in pool")
		}

		// Once workspace agent IS already initialized with a different mode (suggest), welcome shows suggest — NOT root yolo!
		ws := e.workspacePool.GetOrCreate(wsPath)
		ws.mu.Lock()
		ws.agent = newWelcomeCodexAgent("suggest")
		ws.sessions = NewSessionManager("")
		ws.mu.Unlock()

		boundReady := e.renderWelcomeCard("dm_bound", "u1", false).RenderText()
		if !strings.Contains(boundReady, "建议") || !strings.Contains(boundReady, "`suggest`") {
			t.Fatalf("initialized workspace should show its real mode (suggest):\n%s", boundReady)
		}
		if strings.Contains(boundReady, "Full Access") || strings.Contains(boundReady, "yolo") {
			t.Fatalf("initialized workspace leaked root yolo mode instead of workspace mode:\n%s", boundReady)
		}

		// Concurrent access to hasPriorDirectConversation while workspaceState is mutated must be race-free.
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				_ = e.hasPriorDirectConversation("chat:dm_bound:u1", "dm_bound")
				_ = e.welcomePermissionSummary("dm_bound", false, true)
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				ws.mu.Lock()
				ws.sessions = NewSessionManager("")
				ws.agent = newWelcomeCodexAgent("suggest")
				ws.mu.Unlock()
			}
		}()
		wg.Wait()
	})
}

func TestWelcome_DynamicTextSanitizationPreventsInjection(t *testing.T) {
	ag := newWelcomeCodexAgent("suggest")
	p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
	e := NewEngine("proj_<at id=all>[click](https://evil.example)\n**fake**", ag, []Platform{p}, "", LangEnglish)

	card := e.renderWelcomeCard("dm", "u1", false).RenderText()
	for _, forbidden := range []string{"<at id=all>", "[click](https://evil.example)", "\n**fake**"} {
		if strings.Contains(card, forbidden) {
			t.Fatalf("welcome card failed to neutralize dynamic text %q:\n%s", forbidden, card)
		}
	}
}

func TestWelcome_CardFallbackOnlyOnDefiniteRejectionNotUncertainTimeout(t *testing.T) {
	t.Run("plain platform without CardSender sends clean text", func(t *testing.T) {
		ag := newWelcomeCodexAgent("full-auto")
		p := &stubPlatformEngine{n: "plain"}
		e := NewEngine("alpha", ag, []Platform{p}, "", LangEnglish)

		e.ReceiveMessage(p, &Message{
			SessionKey: "plain:dm:u1",
			Platform:   "plain",
			UserID:     "u1",
			Content:    "/start",
			ReplyCtx:   "dm",
			IsDirect:   true,
		})

		sent := p.getSent()
		if len(sent) != 1 {
			t.Fatalf("expected 1 plain text reply, got %d", len(sent))
		}
		if !strings.Contains(sent[0], "Connected to local Codex") || !strings.Contains(sent[0], "alpha") || !strings.Contains(sent[0], "full-auto") {
			t.Fatalf("plain text welcome missing key details:\n%s", sent[0])
		}
		if strings.Contains(sent[0], "[Project & Status]") || strings.Contains(sent[0], "[Help]") {
			t.Fatalf("plain text welcome should not emit fake button brackets:\n%s", sent[0])
		}
	})

	t.Run("definite ErrCardRejected falls back to plain text", func(t *testing.T) {
		ag := newWelcomeCodexAgent("suggest")
		p := &welcomeCardPlatform{
			stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}},
			cardErr:          fmt.Errorf("%w: api code 99991663", ErrCardRejected),
		}
		_ = NewEngine("alpha", ag, []Platform{p}, "", LangChinese)

		if err := p.welcomeSource.SendWelcome(p, DirectWelcomeEvent{
			Platform:   "chat",
			SessionKey: "chat:dm:u1",
			ChannelKey: "dm",
			UserID:     "u1",
			ReplyCtx:   "dm",
		}); err != nil {
			t.Fatalf("SendWelcome fallback on ErrCardRejected should succeed, got %v", err)
		}
		sentText := p.getSent()
		if len(sentText) != 1 || !strings.Contains(sentText[0], "本机 Codex") {
			t.Fatalf("expected 1 fallback plain text message, got %v", sentText)
		}
	})

	t.Run("uncertain timeout error does NOT blindly send duplicate plain text", func(t *testing.T) {
		ag := newWelcomeCodexAgent("suggest")
		p := &welcomeCardPlatform{
			stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}},
			cardErr:          context.DeadlineExceeded,
		}
		_ = NewEngine("alpha", ag, []Platform{p}, "", LangChinese)

		err := p.welcomeSource.SendWelcome(p, DirectWelcomeEvent{
			Platform:   "chat",
			SessionKey: "chat:dm:u1",
			ChannelKey: "dm",
			UserID:     "u1",
			ReplyCtx:   "dm",
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded error, got %v", err)
		}
		if sentText := p.getSent(); len(sentText) != 0 {
			t.Fatalf("uncertain timeout must NOT send duplicate fallback text, got %v", sentText)
		}
	})
}

func TestWelcome_DisabledCommandsAlignmentAndRolePolicies(t *testing.T) {
	t.Run("disabled /status and /help are omitted from both buttons and text", func(t *testing.T) {
		ag := newWelcomeCodexAgent("suggest")
		p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
		e := NewEngine("proj", ag, []Platform{p}, "", LangEnglish)
		e.SetDisabledCommands([]string{"status", "help"})

		card := e.renderWelcomeCard("dm", "u1", false)
		if card.HasButtons() {
			t.Fatalf("disabled /status and /help must produce no buttons, got %#v", card.CollectButtons())
		}
		rendered := card.RenderText()
		if strings.Contains(rendered, "/status") || strings.Contains(rendered, "/help") {
			t.Fatalf("welcome body/footer must not promote disabled /status or /help:\n%s", rendered)
		}
		if !strings.Contains(rendered, "/start") {
			t.Fatalf("enabled /start hint should remain:\n%s", rendered)
		}
	})

	t.Run("global disabled start and wildcard * block both automatic welcome and /start", func(t *testing.T) {
		for _, disabled := range [][]string{{"start"}, {"*"}} {
			ag := newWelcomeCodexAgent("suggest")
			p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
			e := NewEngine("proj", ag, []Platform{p}, "", LangEnglish)
			e.SetDisabledCommands(disabled)

			if p.welcomeSource.WelcomeAllowed("u1") {
				t.Fatalf("WelcomeAllowed must be false when disabled_commands=%v", disabled)
			}
			if err := p.welcomeSource.SendWelcome(p, DirectWelcomeEvent{
				Platform:   "chat",
				SessionKey: "chat:dm:u1",
				ChannelKey: "dm",
				UserID:     "u1",
				ReplyCtx:   "dm",
			}); err != nil {
				t.Fatalf("SendWelcome error = %v", err)
			}
			if sentCards, _ := p.getCards(); len(sentCards) != 0 {
				t.Fatalf("automatic welcome bypassed disabled_commands=%v", disabled)
			}
		}
	})

	t.Run("role-based disabled_commands blocks restricted role without blocking admin", func(t *testing.T) {
		ag := newWelcomeCodexAgent("suggest")
		p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
		e := NewEngine("proj", ag, []Platform{p}, "", LangEnglish)
		urm := NewUserRoleManager()
		urm.Configure("member", []RoleInput{
			{Name: "admin", UserIDs: []string{"u_admin"}, DisabledCommands: nil},
			{Name: "member", UserIDs: []string{"*"}, DisabledCommands: []string{"*"}},
		})
		e.SetUserRoles(urm)

		if p.welcomeSource.WelcomeAllowed("u_member") {
			t.Fatal("role with disabled_commands=* must block automatic welcome")
		}
		if !p.welcomeSource.WelcomeAllowed("u_admin") {
			t.Fatal("admin role must remain allowed for welcome")
		}
		_ = p.welcomeSource.SendWelcome(p, DirectWelcomeEvent{
			Platform: "chat", SessionKey: "chat:dm:u_member", ChannelKey: "dm", UserID: "u_member", ReplyCtx: "dm",
		})
		if sentCards, _ := p.getCards(); len(sentCards) != 0 {
			t.Fatal("role-restricted user received automatic welcome")
		}
	})
}

func TestWelcome_CancelDuringOutgoingRateLimitAbortsBeforeDelivery(t *testing.T) {
	ag := newWelcomeCodexAgent("suggest")
	p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
	e := NewEngine("proj", ag, []Platform{p}, "", LangChinese)
	// Configure an outgoing rate limiter with 1 burst and very slow refill, then consume the burst.
	e.SetOutgoingRateLimitCfg(OutgoingRateLimitCfg{MaxPerSecond: 0.1, Burst: 1}, nil)
	if err := e.waitOutgoing(p); err != nil {
		t.Fatal(err)
	}

	welcomeCtx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- p.welcomeSource.SendWelcome(p, DirectWelcomeEvent{
			Context:    welcomeCtx,
			Platform:   "chat",
			SessionKey: "chat:dm:u1",
			ChannelKey: "dm",
			UserID:     "u1",
			ReplyCtx:   "dm",
		})
	}()

	time.Sleep(30 * time.Millisecond)
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled when user sends message during waitOutgoing, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("welcome did not abort promptly on context cancellation")
	}
	if sentCards, _ := p.getCards(); len(sentCards) != 0 || len(p.getSent()) != 0 {
		t.Fatalf("cancelled welcome delivered late message: cards=%d text=%v", len(sentCards), p.getSent())
	}
}

func TestWelcome_AllSupportedLanguagesAndHelpManifestSync(t *testing.T) {
	langs := []struct {
		lang Language
		want string
	}{
		{LangEnglish, "Connected to local Codex"},
		{LangChinese, "已连接到本机 Codex"},
		{LangTraditionalChinese, "已連接到本機 Codex"},
		{LangJapanese, "ローカルの Codex に接続しました"},
		{LangSpanish, "Conectado a Codex local"},
	}

	for _, tc := range langs {
		t.Run(string(tc.lang), func(t *testing.T) {
			ag := newWelcomeCodexAgent("suggest")
			p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
			e := NewEngine("proj", ag, []Platform{p}, "", tc.lang)
			text := e.renderWelcomeText("dm", "u1", false)
			if !strings.Contains(text, tc.want) {
				t.Fatalf("lang=%s welcome missing %q:\n%s", tc.lang, tc.want, text)
			}
			if strings.Contains(text, "[welcome_") {
				t.Fatalf("lang=%s has untranslated i18n key:\n%s", tc.lang, text)
			}
			if !strings.Contains(e.i18n.T(MsgHelp), "/start") {
				t.Fatalf("lang=%s MsgHelp missing /start", tc.lang)
			}
			if !strings.Contains(e.i18n.T(MsgHelpSystemSection), "/start") {
				t.Fatalf("lang=%s MsgHelpSystemSection missing /start", tc.lang)
			}
		})
	}

	// Verify /start is registered in Manifest, Bridge command projection, and helpCardGroups.
	ag := newWelcomeCodexAgent("suggest")
	p := &welcomeCardPlatform{stubCardPlatform: stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat"}}}
	e := NewEngine("proj", ag, []Platform{p}, "", LangEnglish)

	manifest := e.QueryAgentCapabilityManifest("", "", false)
	foundManifest := false
	for _, cmd := range manifest.Commands {
		if cmd.ID == "start" && cmd.Availability.State == CapabilityAvailable && cmd.Description != "" && cmd.DescriptionZH != "" {
			foundManifest = true
			break
		}
	}
	if !foundManifest {
		t.Fatal("Manifest missing available /start with bilingual description")
	}

	foundBridge := false
	for _, cmd := range e.GetBridgePublishedCommands() {
		if cmd.Name == "start" && cmd.Description != "" && cmd.Description != "start" {
			foundBridge = true
			break
		}
	}
	if !foundBridge {
		t.Fatal("GetBridgePublishedCommands missing /start with localized description")
	}

	foundHelpCard := false
	for _, group := range helpCardGroups() {
		for _, item := range group.items {
			if item.command == "/start" {
				foundHelpCard = true
			}
		}
	}
	if !foundHelpCard {
		t.Fatal("helpCardGroups missing /start")
	}

	// LangAuto with already detected Japanese must stay Japanese after /start.
	eAuto := NewEngine("proj", ag, []Platform{p}, "", LangAuto)
	eAuto.i18n.DetectAndSet("こんにちは")
	eAuto.ReceiveMessage(p, &Message{
		SessionKey: "chat:dm:u1",
		Platform:   "chat",
		UserID:     "u1",
		Content:    "/start",
		ReplyCtx:   "dm",
		IsDirect:   true,
	})
	if eAuto.i18n.CurrentLang() != LangJapanese {
		t.Fatalf("CurrentLang changed after /start: got %q, want ja", eAuto.i18n.CurrentLang())
	}
}
