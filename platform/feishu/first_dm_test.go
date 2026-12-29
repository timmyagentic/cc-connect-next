package feishu

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	callback "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/timmyagentic/cc-connect-next/core"
)

type firstDMTestAgent struct {
	name        string
	displayName string
	mode        string
	workDir     string
	mu          sync.Mutex
	prompts     []string
}

func (a *firstDMTestAgent) Name() string           { return a.name }
func (a *firstDMTestAgent) CLIBinaryName() string  { return "codex" }
func (a *firstDMTestAgent) CLIDisplayName() string { return a.displayName }
func (a *firstDMTestAgent) GetWorkDir() string     { return a.workDir }
func (a *firstDMTestAgent) SetWorkDir(dir string)  { a.workDir = dir }
func (a *firstDMTestAgent) SetMode(mode string)    { a.mode = mode }
func (a *firstDMTestAgent) GetMode() string        { return a.mode }
func (a *firstDMTestAgent) PermissionModes() []core.PermissionModeInfo {
	return []core.PermissionModeInfo{
		{Key: "suggest", Name: "Suggest", NameZh: "建议", Desc: "Read-only sandbox", DescZh: "只读沙箱"},
		{Key: "full-auto", Name: "Full Auto", NameZh: "全自动", Desc: "Workspace-write sandbox", DescZh: "工作区可写沙箱"},
		{Key: "yolo", Name: "YOLO", NameZh: "YOLO 模式", Desc: "Broad filesystem and network access without approvals; configured macOS privacy rules still apply", DescZh: "无需审批，广泛访问文件系统和网络；已配置的 macOS 隐私规则仍然生效"},
	}
}
func (a *firstDMTestAgent) ListSessions(context.Context) ([]core.AgentSessionInfo, error) {
	return nil, nil
}
func (a *firstDMTestAgent) Stop() error { return nil }
func (a *firstDMTestAgent) StartSession(_ context.Context, _ string) (core.AgentSession, error) {
	return &firstDMTestSession{agent: a, events: make(chan core.Event, 4)}, nil
}

func (a *firstDMTestAgent) recordedPrompts() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.prompts...)
}

type firstDMTestSession struct {
	agent  *firstDMTestAgent
	events chan core.Event
}

func (s *firstDMTestSession) Send(prompt string, _ []core.ImageAttachment, _ []core.FileAttachment) error {
	s.agent.mu.Lock()
	s.agent.prompts = append(s.agent.prompts, prompt)
	s.agent.mu.Unlock()
	s.events <- core.Event{Type: core.EventResult, Content: "task-done:" + prompt, Done: true}
	return nil
}
func (s *firstDMTestSession) RespondPermission(string, core.PermissionResult) error { return nil }
func (s *firstDMTestSession) Events() <-chan core.Event                             { return s.events }
func (s *firstDMTestSession) CurrentSessionID() string                              { return "sid-first-dm" }
func (s *firstDMTestSession) Alive() bool                                           { return true }
func (s *firstDMTestSession) Close() error                                          { return nil }

type capturedFeishuCreate struct {
	ReceiveIDType string
	ReceiveID     string
	MsgType       string
	Content       string
	UUID          string
}

func newCapturedFeishuAPI(t *testing.T, failFirstInteractive bool) (*Platform, func() []capturedFeishuCreate) {
	t.Helper()
	var mu sync.Mutex
	var created []capturedFeishuCreate
	var failedOnce atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
			writeJSON(t, w, map[string]any{"code": 0, "tenant_access_token": "t-fixture", "expire": 7200})
		case r.Method == http.MethodPost && r.URL.Path == "/open-apis/im/v1/messages":
			var body struct {
				ReceiveID string `json:"receive_id"`
				MsgType   string `json:"msg_type"`
				Content   string `json:"content"`
				UUID      string `json:"uuid"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if failFirstInteractive && body.MsgType == "interactive" && failedOnce.CompareAndSwap(false, true) {
				writeJSON(t, w, map[string]any{"code": 230099, "msg": "card rejected"})
				return
			}
			mu.Lock()
			created = append(created, capturedFeishuCreate{
				ReceiveIDType: r.URL.Query().Get("receive_id_type"),
				ReceiveID:     body.ReceiveID,
				MsgType:       body.MsgType,
				Content:       body.Content,
				UUID:          body.UUID,
			})
			mu.Unlock()
			writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"message_id": "om_welcome"}})
		case strings.HasPrefix(r.URL.Path, "/open-apis/im/v1/messages/") && strings.HasSuffix(r.URL.Path, "/reply"):
			var body struct {
				MsgType string `json:"msg_type"`
				Content string `json:"content"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			created = append(created, capturedFeishuCreate{
				ReceiveIDType: "reply",
				ReceiveID:     r.URL.Path,
				MsgType:       body.MsgType,
				Content:       body.Content,
			})
			mu.Unlock()
			writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"message_id": "om_reply"}})
		default:
			writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{}})
		}
	}))
	t.Cleanup(srv.Close)

	return &Platform{client: lark.NewClient("cli_fixture", "secret", lark.WithOpenBaseUrl(srv.URL))}, func() []capturedFeishuCreate {
		mu.Lock()
		defer mu.Unlock()
		return append([]capturedFeishuCreate(nil), created...)
	}
}

func makeP2PEnteredEvent(appID, eventID, chatID, openID, lastMsgID, lastMsgTime string) *larkim.P2ChatAccessEventBotP2pChatEnteredV1 {
	createTime := strconv.FormatInt(time.Now().UnixMilli(), 10)
	return &larkim.P2ChatAccessEventBotP2pChatEnteredV1{
		EventV2Base: &larkevent.EventV2Base{
			Header: &larkevent.EventHeader{
				EventID:    eventID,
				AppID:      appID,
				CreateTime: createTime,
			},
		},
		Event: &larkim.P2ChatAccessEventBotP2pChatEnteredV1Data{
			ChatId:                &chatID,
			OperatorId:            &larkim.UserId{OpenId: &openID},
			LastMessageId:         &lastMsgID,
			LastMessageCreateTime: &lastMsgTime,
		},
	}
}

func makeP2PCreatedEvent(appID, uuid, chatID, userOpenID, opOpenID string) *larkim.P1P2PChatCreatedV1 {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	var op *larkim.P1OperatorV1
	if opOpenID != "<nil>" {
		op = &larkim.P1OperatorV1{OpenId: opOpenID}
	}
	return &larkim.P1P2PChatCreatedV1{
		EventBase: &larkevent.EventBase{
			UUID: uuid,
			Ts:   ts,
		},
		Event: &larkim.P1P2PChatCreatedV1Data{
			AppID:    appID,
			ChatID:   chatID,
			Operator: op,
			User:     &larkim.P1UserV1{OpenId: userOpenID},
		},
	}
}

func waitForCondition(t *testing.T, desc string, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func unwrapFeishuPlatform(t *testing.T, raw core.Platform) *Platform {
	t.Helper()
	switch v := raw.(type) {
	case *interactivePlatform:
		return v.Platform
	case *Platform:
		return v
	default:
		t.Fatalf("unexpected platform type %T", raw)
		return nil
	}
}

func newWiredFeishuFirstDM(t *testing.T, opts map[string]any, lang core.Language, mode string, client *lark.Client) (core.Platform, *Platform, *core.Engine, *firstDMTestAgent) {
	t.Helper()
	project, _ := opts["cc_project"].(string)
	raw, err := New(opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	p := unwrapFeishuPlatform(t, raw)
	p.client = client
	p.botOpenID = "ou_bot"
	p.userNameCache.Store("ou_alice", "Alice")
	p.userNameCache.Store("ou_bob", "Bob")
	p.chatNameCache.Store("oc_dm_alice", "Alice DM")

	ag := &firstDMTestAgent{
		name:        "codex",
		displayName: "Codex",
		mode:        mode,
		workDir:     "/Users/timmy/secret/private-project",
	}
	e := core.NewEngine(project, ag, []core.Platform{raw}, "", lang)
	p.handler = e.ReceiveMessage
	t.Cleanup(func() {
		_ = p.Stop()
		_ = e.Stop()
	})
	return raw, p, e, ag
}

func TestFirstDM_AuthorizedEmptyEntrySendsCardOnceAndSurvivesRestart(t *testing.T) {
	dataDir := t.TempDir()
	api, captured := newCapturedFeishuAPI(t, false)
	opts := map[string]any{
		"app_id":      "cli_welcome_1",
		"app_secret":  "fixture",
		"allow_from":  "ou_alice",
		"cc_project":  "codex-app",
		"cc_data_dir": dataDir,
	}

	_, p1, _, ag1 := newWiredFeishuFirstDM(t, opts, core.LangChinese, "yolo", api.client)

	if err := p1.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_welcome_1", "ev_1", "oc_dm_alice", "ou_alice", "", "")); err != nil {
		t.Fatalf("onSharedP2PChatEntered error = %v", err)
	}
	waitForCondition(t, "first welcome card", 2*time.Second, func() bool { return len(captured()) == 1 })
	p1.firstDMWG.Wait()

	msgs := captured()
	if msgs[0].ReceiveIDType != "chat_id" || msgs[0].ReceiveID != "oc_dm_alice" || msgs[0].MsgType != "interactive" {
		t.Fatalf("unexpected welcome payload target: %+v", msgs[0])
	}
	for _, want := range []string{"本机 Codex", "codex-app", "Full Access", "yolo", "cmd:/status", "cmd:/help", `"cc_project":"codex-app"`, `"cc_direct_user":"ou_alice"`} {
		if !strings.Contains(msgs[0].Content, want) {
			t.Errorf("welcome card JSON missing %q:\n%s", want, msgs[0].Content)
		}
	}
	if strings.Contains(msgs[0].Content, ag1.workDir) || strings.Contains(msgs[0].Content, "/Users/") {
		t.Fatalf("welcome card leaked workDir path: %s", msgs[0].Content)
	}
	if len(ag1.recordedPrompts()) != 0 {
		t.Fatalf("welcome must not trigger agent prompts: %v", ag1.recordedPrompts())
	}

	// Verify persisted marker path uses hashes only — no raw user/chat IDs or paths.
	markerPath := p1.firstDMMarkerPath("ou_alice")
	info, err := os.Stat(markerPath)
	if err != nil {
		t.Fatalf("expected persisted marker file at %s: %v", markerPath, err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("marker file mode = %o, want 0600", info.Mode().Perm())
	}
	for _, forbidden := range []string{"ou_alice", "oc_dm_alice", "codex-app", "cli_welcome_1"} {
		if strings.Contains(markerPath, forbidden) {
			t.Fatalf("marker path leaked %q: %s", forbidden, markerPath)
		}
	}

	// Replay + companion p2p_chat_create must NOT send a second welcome.
	_ = p1.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_welcome_1", "ev_2", "oc_dm_alice", "ou_alice", "", ""))
	_ = p1.onSharedP1P2PChatCreated(context.Background(), makeP2PCreatedEvent("cli_welcome_1", "u_1", "oc_dm_alice", "ou_alice", "ou_alice"))
	p1.firstDMWG.Wait()
	if len(captured()) != 1 {
		t.Fatalf("replayed or companion events sent duplicate welcomes: %d", len(captured()))
	}

	// Simulated process restart with a fresh Platform reading the same dataDir.
	_, p2, _, _ := newWiredFeishuFirstDM(t, opts, core.LangChinese, "yolo", api.client)
	_ = p2.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_welcome_1", "ev_3", "oc_dm_alice", "ou_alice", "", ""))
	_ = p2.onSharedP1P2PChatCreated(context.Background(), makeP2PCreatedEvent("cli_welcome_1", "u_2", "oc_dm_alice", "ou_alice", "ou_alice"))
	p2.firstDMWG.Wait()
	if len(captured()) != 1 {
		t.Fatalf("restart must not send duplicate welcome, got %d", len(captured()))
	}
}

func TestFirstDM_P2PChatCreateAndRejections(t *testing.T) {
	api, captured := newCapturedFeishuAPI(t, false)
	opts := map[string]any{
		"app_id":      "cli_reject_test",
		"app_secret":  "fixture",
		"allow_from":  "ou_alice",
		"cc_project":  "demo",
		"cc_data_dir": t.TempDir(),
	}
	_, p, _, _ := newWiredFeishuFirstDM(t, opts, core.LangEnglish, "full-auto", api.client)

	// 1. Unauthorized user -> silent drop.
	_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_reject_test", "ev_unauth", "oc_dm", "ou_stranger", "", ""))
	_ = p.onSharedP1P2PChatCreated(context.Background(), makeP2PCreatedEvent("cli_reject_test", "u_unauth", "oc_dm", "ou_stranger", "ou_stranger"))

	// 2. Missing identity / missing chatID -> silent drop.
	_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_reject_test", "ev_noid", "oc_dm", "", "", ""))
	_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_reject_test", "ev_nochat", "", "ou_alice", "", ""))

	// 3. Missing or mismatched app_id -> silent drop.
	_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("", "ev_noapp", "oc_dm", "ou_alice", "", ""))
	noHeader := makeP2PEnteredEvent("cli_reject_test", "ev_nohdr", "oc_dm", "ou_alice", "", "")
	noHeader.EventV2Base = nil
	_ = p.onSharedP2PChatEntered(context.Background(), noHeader)
	_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_other_app", "ev_wrongapp", "oc_dm", "ou_alice", "", ""))
	_ = p.onSharedP1P2PChatCreated(context.Background(), makeP2PCreatedEvent("", "u_noapp", "oc_dm", "ou_alice", "ou_alice"))
	_ = p.onSharedP1P2PChatCreated(context.Background(), makeP2PCreatedEvent("cli_other_app", "u_wrongapp", "oc_dm", "ou_alice", "ou_alice"))

	// 4. Bot-initiated or nil-operator p2p_chat_create -> silent drop.
	_ = p.onSharedP1P2PChatCreated(context.Background(), makeP2PCreatedEvent("cli_reject_test", "u_bot", "oc_dm", "ou_alice", "ou_bot"))
	_ = p.onSharedP1P2PChatCreated(context.Background(), makeP2PCreatedEvent("cli_reject_test", "u_emptyop", "oc_dm", "ou_alice", ""))
	_ = p.onSharedP1P2PChatCreated(context.Background(), makeP2PCreatedEvent("cli_reject_test", "u_nilop", "oc_dm", "ou_alice", "<nil>"))

	// 5. Stale pre-restart event -> silent drop.
	stale := makeP2PEnteredEvent("cli_reject_test", "ev_stale", "oc_dm", "ou_alice", "", "")
	stale.EventV2Base.Header.CreateTime = strconv.FormatInt(core.StartTime.Add(-time.Minute).UnixMilli(), 10)
	_ = p.onSharedP2PChatEntered(context.Background(), stale)

	p.firstDMWG.Wait()
	if len(captured()) != 0 {
		t.Fatalf("expected 0 welcomes for rejected events, got %d: %+v", len(captured()), captured())
	}

	// 6. group_only=true -> silent drop even for allow_from user.
	optsGroupOnly := map[string]any{
		"app_id":      "cli_group_only",
		"app_secret":  "fixture",
		"allow_from":  "ou_alice",
		"group_only":  true,
		"cc_project":  "group-proj",
		"cc_data_dir": t.TempDir(),
	}
	_, pGroupOnly, _, _ := newWiredFeishuFirstDM(t, optsGroupOnly, core.LangEnglish, "suggest", api.client)
	_ = pGroupOnly.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_group_only", "ev_go", "oc_dm", "ou_alice", "", ""))
	pGroupOnly.firstDMWG.Wait()
	if len(captured()) != 0 {
		t.Fatalf("group_only platform must not send first-dm welcome, got %d", len(captured()))
	}

	// 7. Placeholder allow_from -> fail-closed silent drop.
	optsPlaceholder := map[string]any{
		"app_id":      "cli_placeholder",
		"app_secret":  "fixture",
		"allow_from":  "your-feishu-open-id",
		"cc_project":  "locked",
		"cc_data_dir": t.TempDir(),
	}
	_, pLocked, _, _ := newWiredFeishuFirstDM(t, optsPlaceholder, core.LangEnglish, "suggest", api.client)
	_ = pLocked.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_placeholder", "ev_lock", "oc_dm", "ou_alice", "", ""))
	pLocked.firstDMWG.Wait()
	if len(captured()) != 0 {
		t.Fatalf("placeholder allow_from must block welcome, got %d", len(captured()))
	}

	// 8. Disabled /start (including *) -> silent drop on automatic welcome.
	_, pDisabled, eDisabled, _ := newWiredFeishuFirstDM(t, map[string]any{
		"app_id":      "cli_disabled_start",
		"app_secret":  "fixture",
		"allow_from":  "ou_alice",
		"cc_project":  "disabled-proj",
		"cc_data_dir": t.TempDir(),
	}, core.LangEnglish, "suggest", api.client)
	eDisabled.SetDisabledCommands([]string{"*"})
	_ = pDisabled.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_disabled_start", "ev_dis", "oc_dm", "ou_alice", "", ""))
	pDisabled.firstDMWG.Wait()
	if len(captured()) != 0 {
		t.Fatalf("disabled_commands=* must block automatic welcome, got %d", len(captured()))
	}

	// 9. Valid user-initiated p2p_chat_create -> succeeds once!
	_ = p.onSharedP1P2PChatCreated(context.Background(), makeP2PCreatedEvent("cli_reject_test", "u_valid", "oc_dm_alice", "ou_alice", "ou_alice"))
	waitForCondition(t, "valid p2p_chat_create welcome", 2*time.Second, func() bool { return len(captured()) == 1 })
	p.firstDMWG.Wait()
	if !strings.Contains(captured()[0].Content, "Connected to local Codex") || !strings.Contains(captured()[0].Content, "demo") {
		t.Fatalf("unexpected p2p_chat_create welcome content: %s", captured()[0].Content)
	}
}

func TestFirstDM_ReturningUserWithVisibleHistoryIsSuppressed(t *testing.T) {
	api, captured := newCapturedFeishuAPI(t, false)
	opts := map[string]any{
		"app_id":      "cli_returning",
		"app_secret":  "fixture",
		"allow_from":  "ou_alice",
		"cc_project":  "demo",
		"cc_data_dir": t.TempDir(),
	}
	_, p, _, _ := newWiredFeishuFirstDM(t, opts, core.LangChinese, "suggest", api.client)

	// Returning user opens chat with existing last_message_id -> suppressed & remembered.
	_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_returning", "ev_ret_1", "oc_dm_alice", "ou_alice", "om_old_msg", "1700000000000"))
	p.firstDMWG.Wait()
	if len(captured()) != 0 {
		t.Fatalf("returning user must not receive automatic welcome, got %d", len(captured()))
	}

	// Even if a subsequent enter event has empty last_message_id (e.g. cleared client view), still suppressed!
	_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_returning", "ev_ret_2", "oc_dm_alice", "ou_alice", "", ""))
	p.firstDMWG.Wait()
	if len(captured()) != 0 {
		t.Fatalf("returning user should remain suppressed after being recorded, got %d", len(captured()))
	}
}

func TestFirstDM_CrossBotAndCrossDomainIsolation(t *testing.T) {
	dataDir := t.TempDir()
	api, captured := newCapturedFeishuAPI(t, false)

	_, bot1, _, _ := newWiredFeishuFirstDM(t, map[string]any{
		"app_id":      "cli_bot_1",
		"app_secret":  "fixture",
		"allow_from":  "ou_alice",
		"cc_project":  "same-proj",
		"cc_data_dir": dataDir,
	}, core.LangChinese, "suggest", api.client)

	_, bot2, _, _ := newWiredFeishuFirstDM(t, map[string]any{
		"app_id":      "cli_bot_2",
		"app_secret":  "fixture",
		"allow_from":  "ou_alice",
		"cc_project":  "same-proj",
		"cc_data_dir": dataDir,
	}, core.LangEnglish, "full-auto", api.client)

	_, larkBot, _, _ := newWiredFeishuFirstDM(t, map[string]any{
		"app_id":      "cli_bot_1",
		"app_secret":  "fixture",
		"domain":      lark.LarkBaseUrl,
		"allow_from":  "ou_alice",
		"cc_project":  "same-proj",
		"cc_data_dir": dataDir,
	}, core.LangEnglish, "suggest", api.client)

	_ = bot1.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_bot_1", "ev_b1", "oc_1", "ou_alice", "", ""))
	waitForCondition(t, "bot1 welcome", 2*time.Second, func() bool { return len(captured()) == 1 })
	bot1.firstDMWG.Wait()

	_ = bot2.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_bot_2", "ev_b2", "oc_2", "ou_alice", "", ""))
	waitForCondition(t, "bot2 welcome", 2*time.Second, func() bool { return len(captured()) == 2 })
	bot2.firstDMWG.Wait()

	_ = larkBot.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_bot_1", "ev_lark", "oc_3", "ou_alice", "", ""))
	waitForCondition(t, "larkBot welcome", 2*time.Second, func() bool { return len(captured()) == 3 })
	larkBot.firstDMWG.Wait()
}

func TestFirstDM_ConcurrentStormSendsExactlyOnce(t *testing.T) {
	api, captured := newCapturedFeishuAPI(t, false)
	opts := map[string]any{
		"app_id":      "cli_race",
		"app_secret":  "fixture",
		"allow_from":  "ou_alice",
		"cc_project":  "race-proj",
		"cc_data_dir": t.TempDir(),
	}
	_, p, _, _ := newWiredFeishuFirstDM(t, opts, core.LangChinese, "suggest", api.client)

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(2)
		idx := i
		go func() {
			defer wg.Done()
			_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_race", "ev_enter_"+strconv.Itoa(idx), "oc_dm_alice", "ou_alice", "", ""))
		}()
		go func() {
			defer wg.Done()
			_ = p.onSharedP1P2PChatCreated(context.Background(), makeP2PCreatedEvent("cli_race", "ev_create_"+strconv.Itoa(idx), "oc_dm_alice", "ou_alice", "ou_alice"))
		}()
	}
	wg.Wait()
	p.firstDMWG.Wait()

	if got := len(captured()); got != 1 {
		t.Fatalf("concurrent p2p events sent %d welcomes, want exactly 1", got)
	}
}

func TestFirstDM_SharedAppMultiProjectDisjointAndAmbiguous(t *testing.T) {
	t.Run("disjoint allow_from welcomes only matching project", func(t *testing.T) {
		dataDir := t.TempDir()
		api, captured := newCapturedFeishuAPI(t, false)

		_, projA, _, _ := newWiredFeishuFirstDM(t, map[string]any{
			"app_id":      "cli_shared_1",
			"app_secret":  "fixture",
			"allow_from":  "ou_alice",
			"cc_project":  "proj-a",
			"cc_data_dir": dataDir,
		}, core.LangChinese, "suggest", api.client)
		_, projB, _, _ := newWiredFeishuFirstDM(t, map[string]any{
			"app_id":      "cli_shared_1",
			"app_secret":  "fixture",
			"allow_from":  "ou_bob",
			"cc_project":  "proj-b",
			"cc_data_dir": dataDir,
		}, core.LangEnglish, "full-auto", api.client)
		group := &sharedWSGroup{platforms: []*Platform{projA, projB}}
		projA.sharedGroup, projB.sharedGroup = group, group

		_ = projA.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_shared_1", "ev_bob", "oc_dm_bob", "ou_bob", "", ""))
		waitForCondition(t, "proj-b welcome", 2*time.Second, func() bool { return len(captured()) == 1 })
		projB.firstDMWG.Wait()

		if !strings.Contains(captured()[0].Content, "proj-b") || !strings.Contains(captured()[0].Content, "full-auto") || strings.Contains(captured()[0].Content, "proj-a") {
			t.Fatalf("disjoint shared app sent wrong project welcome: %s", captured()[0].Content)
		}
	})

	t.Run("both projects eligible sends single non-guessing welcome", func(t *testing.T) {
		dataDir := t.TempDir()
		api, captured := newCapturedFeishuAPI(t, false)

		_, projA, _, _ := newWiredFeishuFirstDM(t, map[string]any{
			"app_id":      "cli_shared_2",
			"app_secret":  "fixture",
			"allow_from":  "ou_alice",
			"cc_project":  "proj-a",
			"cc_data_dir": dataDir,
		}, core.LangChinese, "suggest", api.client)
		_, projB, _, _ := newWiredFeishuFirstDM(t, map[string]any{
			"app_id":      "cli_shared_2",
			"app_secret":  "fixture",
			"allow_from":  "ou_alice",
			"cc_project":  "proj-b",
			"cc_data_dir": dataDir,
		}, core.LangChinese, "full-auto", api.client)
		group := &sharedWSGroup{platforms: []*Platform{projA, projB}}
		projA.sharedGroup, projB.sharedGroup = group, group

		_ = projA.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_shared_2", "ev_ambig", "oc_dm_alice", "ou_alice", "", ""))
		waitForCondition(t, "single ambiguous welcome", 2*time.Second, func() bool { return len(captured()) == 1 })
		projA.firstDMWG.Wait()
		projB.firstDMWG.Wait()

		content := captured()[0].Content
		if strings.Contains(content, "proj-a") || strings.Contains(content, "proj-b") || strings.Contains(content, "suggest") || strings.Contains(content, "full-auto") {
			t.Fatalf("ambiguous multi-project welcome guessed project or mode: %s", content)
		}
		if !strings.Contains(content, "多个项目共用此机器人") {
			t.Fatalf("expected multi-project notice in welcome: %s", content)
		}
		if strings.Contains(content, `"tag":"button"`) {
			t.Fatalf("ambiguous multi-project welcome must not render single-project buttons: %s", content)
		}

		// Replay must not send again.
		_ = projA.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_shared_2", "ev_ambig_2", "oc_dm_alice", "ou_alice", "", ""))
		projA.firstDMWG.Wait()
		if len(captured()) != 1 {
			t.Fatalf("expected still 1 welcome after replay, got %d", len(captured()))
		}
	})
}

func TestFirstDM_FirstTaskWithoutEventAndQueuedWelcomeCancellation(t *testing.T) {
	t.Run("first task without P2P event executes once and suppresses late event", func(t *testing.T) {
		api, captured := newCapturedFeishuAPI(t, false)
		opts := map[string]any{
			"app_id":      "cli_task_race",
			"app_secret":  "fixture",
			"allow_from":  "ou_alice",
			"cc_project":  "task-proj",
			"cc_data_dir": t.TempDir(),
		}
		_, p, _, ag := newWiredFeishuFirstDM(t, opts, core.LangChinese, "suggest", api.client)

		if err := p.onMessage(context.Background(), makeSharedTestEvent("om_first_task", "oc_dm_alice", "p2p", "ou_alice", false)); err != nil {
			t.Fatalf("onMessage error = %v", err)
		}
		waitForCondition(t, "first task executed once", 2*time.Second, func() bool {
			return len(ag.recordedPrompts()) == 1 && len(captured()) >= 1
		})
		if prompts := ag.recordedPrompts(); len(prompts) != 1 || prompts[0] != "check this" {
			t.Fatalf("first task prompt altered or duplicated: %v", prompts)
		}
		for _, msg := range captured() {
			if strings.Contains(msg.Content, "已连接到本机") {
				t.Fatalf("first real task without P2P event must not be hijacked by auto-welcome: %+v", msg)
			}
		}

		// Delayed P2P enter event arriving AFTER the first task must NOT send a late welcome.
		beforeCount := len(captured())
		_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_task_race", "ev_late", "oc_dm_alice", "ou_alice", "", ""))
		p.firstDMWG.Wait()
		if len(captured()) != beforeCount {
			t.Fatalf("late P2P event sent welcome after user already started a task: %+v", captured()[beforeCount:])
		}
	})

	t.Run("user task arriving while welcome waits on outgoing rate limit cancels late welcome", func(t *testing.T) {
		api, _ := newCapturedFeishuAPI(t, false)
		_, p2, _, ag2 := newWiredFeishuFirstDM(t, map[string]any{
			"app_id":      "cli_rl_race_2",
			"app_secret":  "fixture",
			"allow_from":  "ou_alice",
			"cc_project":  "rl-proj-2",
			"cc_data_dir": t.TempDir(),
		}, core.LangChinese, "suggest", api.client)
		enteredSend := make(chan struct{})
		aborted := make(chan bool, 1)
		p2.SetDirectWelcomeCallbacks(core.DirectWelcomeCallbacks{
			SendWelcome: func(_ core.Platform, ev core.DirectWelcomeEvent) error {
				close(enteredSend)
				<-ev.Context.Done()
				aborted <- true
				return ev.Context.Err()
			},
		})
		_ = p2.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_rl_race_2", "ev_rl_2", "oc_dm_alice", "ou_alice", "", ""))
		select {
		case <-enteredSend:
		case <-time.After(time.Second):
			t.Fatal("welcome goroutine did not start")
		}
		// Now user sends their real first task -> must immediately cancel queued welcome AND run task!
		if err := p2.onMessage(context.Background(), makeSharedTestEvent("om_race_task", "oc_dm_alice", "p2p", "ou_alice", false)); err != nil {
			t.Fatalf("onMessage error = %v", err)
		}
		select {
		case <-aborted:
		case <-time.After(time.Second):
			t.Fatal("real inbound P2P message did not cancel queued welcome")
		}
		waitForCondition(t, "real task runs after cancelling welcome", 2*time.Second, func() bool {
			return len(ag2.recordedPrompts()) == 1
		})
		p2.firstDMWG.Wait()
	})

	t.Run("group chat message does not suppress later first DM", func(t *testing.T) {
		api2, captured2 := newCapturedFeishuAPI(t, false)
		_, pBob, _, _ := newWiredFeishuFirstDM(t, map[string]any{
			"app_id":      "cli_grp_then_dm",
			"app_secret":  "fixture",
			"allow_from":  "ou_bob",
			"cc_project":  "grp-proj",
			"cc_data_dir": t.TempDir(),
		}, core.LangChinese, "suggest", api2.client)
		_ = pBob.onMessage(context.Background(), makeSharedTestEvent("om_grp_bob", "oc_team", "group", "ou_bob", true))
		waitForCondition(t, "group reply", 2*time.Second, func() bool { return len(captured2()) >= 1 })
		beforeDM := len(captured2())

		_ = pBob.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_grp_then_dm", "ev_bob_dm", "oc_dm_bob", "ou_bob", "", ""))
		waitForCondition(t, "bob first DM welcome after group chat", 2*time.Second, func() bool { return len(captured2()) == beforeDM+1 })
		pBob.firstDMWG.Wait()
		if !strings.Contains(captured2()[beforeDM].Content, "已连接到本机 Codex") {
			t.Fatalf("expected welcome after group chat, got: %s", captured2()[beforeDM].Content)
		}
	})
}

func TestFirstDM_CardDisabledAndCardFallbackToPlainText(t *testing.T) {
	t.Run("enable_feishu_card=false sends plain text welcome", func(t *testing.T) {
		api, captured := newCapturedFeishuAPI(t, false)
		_, p, _, _ := newWiredFeishuFirstDM(t, map[string]any{
			"app_id":             "cli_plain",
			"app_secret":         "fixture",
			"allow_from":         "ou_alice",
			"enable_feishu_card": false,
			"cc_project":         "plain-proj",
			"cc_data_dir":        t.TempDir(),
		}, core.LangEnglish, "suggest", api.client)

		_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_plain", "ev_plain", "oc_dm_alice", "ou_alice", "", ""))
		waitForCondition(t, "plain text welcome", 2*time.Second, func() bool { return len(captured()) == 1 })
		p.firstDMWG.Wait()

		if captured()[0].MsgType != larkim.MsgTypeText {
			t.Fatalf("enable_feishu_card=false must send plain text welcome, got: %+v", captured()[0])
		}
		if !strings.Contains(captured()[0].Content, "Connected to local Codex") || !strings.Contains(captured()[0].Content, "plain-proj") {
			t.Fatalf("unexpected plain welcome: %s", captured()[0].Content)
		}
	})

	t.Run("definite Feishu card API rejection falls back to plain text", func(t *testing.T) {
		api, captured := newCapturedFeishuAPI(t, true)
		_, p, _, _ := newWiredFeishuFirstDM(t, map[string]any{
			"app_id":      "cli_fallback",
			"app_secret":  "fixture",
			"allow_from":  "ou_alice",
			"cc_project":  "fallback-proj",
			"cc_data_dir": t.TempDir(),
		}, core.LangChinese, "suggest", api.client)

		_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_fallback", "ev_fb", "oc_dm_alice", "ou_alice", "", ""))
		waitForCondition(t, "fallback plain text welcome", 2*time.Second, func() bool { return len(captured()) == 1 })
		p.firstDMWG.Wait()

		if captured()[0].MsgType != larkim.MsgTypeText {
			t.Fatalf("expected plain text fallback message, got: %+v", captured()[0])
		}
		if !strings.Contains(captured()[0].Content, "fallback-proj") {
			t.Fatalf("fallback message missing project name: %s", captured()[0].Content)
		}
	})
}

func TestFirstDM_UnwritableStorageFailsClosedWithoutBlockingTasksOrStart(t *testing.T) {
	// Place a regular file where dataDir is expected so durable marker creation fails.
	badDataDir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(badDataDir, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}

	api, captured := newCapturedFeishuAPI(t, false)
	_, p, _, ag := newWiredFeishuFirstDM(t, map[string]any{
		"app_id":      "cli_bad_dir",
		"app_secret":  "fixture",
		"allow_from":  "ou_alice",
		"cc_project":  "bad-dir-proj",
		"cc_data_dir": badDataDir,
	}, core.LangChinese, "suggest", api.client)

	// Automatic welcome must fail closed (skip) when durable dedup cannot be established.
	_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_bad_dir", "ev_bd1", "oc_dm_alice", "ou_alice", "", ""))
	p.firstDMWG.Wait()
	if len(captured()) != 0 {
		t.Fatalf("unwritable dedup storage must fail closed without sending automatic welcome, got %d", len(captured()))
	}

	// Real user message must NOT be blocked by unwritable dedup storage.
	if err := p.onMessage(context.Background(), makeSharedTestEvent("om_bd_task", "oc_dm_alice", "p2p", "ou_alice", false)); err != nil {
		t.Fatalf("onMessage error = %v", err)
	}
	waitForCondition(t, "real task succeeds despite unwritable dedup dir", 2*time.Second, func() bool {
		return len(ag.recordedPrompts()) == 1
	})

	// Explicit /start must still work!
	startEv := makeSharedTestEvent("om_bd_start", "oc_dm_alice", "p2p", "ou_alice", false)
	body := `{"text":"/start"}`
	startEv.Event.Message.Content = &body
	if err := p.onMessage(context.Background(), startEv); err != nil {
		t.Fatalf("onMessage(/start) error = %v", err)
	}
	waitForCondition(t, "explicit /start reply succeeds despite unwritable dedup dir", 2*time.Second, func() bool {
		for _, m := range captured() {
			if strings.Contains(m.Content, "bad-dir-proj") && strings.Contains(m.Content, "本机 Codex") {
				return true
			}
		}
		return false
	})
}

func TestFirstDM_CardButtonsReuseExistingPermissionChecks(t *testing.T) {
	ip, msgCh := newAllowFromTestPlatform(t, "ou_alice")
	ip.allowChat = "oc_only_group"
	ip.BindProject("welcome-proj")

	btnValues := func(action string) map[string]any {
		return map[string]any{
			"action":         action,
			"session_key":    "feishu:oc_dm_alice:ou_alice",
			"cc_project":     "welcome-proj",
			"cc_direct_user": "ou_alice",
		}
	}

	// Unauthorized user clicking button -> blocked.
	_, _ = ip.onCardAction(&callback.CardActionTriggerEvent{
		Event: &callback.CardActionTriggerRequest{
			Operator: &callback.Operator{OpenID: "ou_attacker"},
			Action:   &callback.CallBackAction{Value: btnValues("cmd:/status")},
			Context:  &callback.Context{OpenChatID: "oc_dm_alice", OpenMessageID: "om_w1"},
		},
	})
	waitNoMessage(t, msgCh, 100*time.Millisecond, "unauthorized user clicking welcome button")

	// Authorized other user clicking Alice's bound direct welcome card -> blocked.
	ip.allowFrom = "ou_alice,ou_other"
	_, _ = ip.onCardAction(&callback.CardActionTriggerEvent{
		Event: &callback.CardActionTriggerRequest{
			Operator: &callback.Operator{OpenID: "ou_other"},
			Action:   &callback.CallBackAction{Value: btnValues("cmd:/status")},
			Context:  &callback.Context{OpenChatID: "oc_dm_alice", OpenMessageID: "om_w1"},
		},
	})
	waitNoMessage(t, msgCh, 100*time.Millisecond, "different operator clicking Alice's direct welcome card")

	// Bound owner Alice clicking Status & Help buttons (even when allow_chat restricts groups) -> dispatched!
	for _, action := range []string{"cmd:/status", "cmd:/help"} {
		_, err := ip.onCardAction(&callback.CardActionTriggerEvent{
			Event: &callback.CardActionTriggerRequest{
				Operator: &callback.Operator{OpenID: "ou_alice"},
				Action:   &callback.CallBackAction{Value: btnValues(action)},
				Context:  &callback.Context{OpenChatID: "oc_dm_alice", OpenMessageID: "om_w1"},
			},
		})
		if err != nil {
			t.Fatalf("onCardAction(%s) error = %v", action, err)
		}
		msg := waitAnyMessage(t, msgCh, 2*time.Second, action)
		if msg.Content != strings.TrimPrefix(action, "cmd:") || !msg.IsDirect || !msg.IsCardAction || msg.UserID != "ou_alice" {
			t.Fatalf("unexpected dispatched message for %s: %+v", action, msg)
		}
	}
}

func TestFirstDM_DroppedResponseRetryUsesStableUUIDWithoutTextFallback(t *testing.T) {
	for _, enableCard := range []bool{true, false} {
		name := "interactive_card"
		if !enableCard {
			name = "plain_text"
		}
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var attempts []capturedFeishuCreate

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
					w.Header().Set("Content-Type", "application/json")
					writeJSON(t, w, map[string]any{"code": 0, "tenant_access_token": "t-fixture", "expire": 7200})
					return
				}
				if r.Method == http.MethodPost && r.URL.Path == "/open-apis/im/v1/messages" {
					var body struct {
						ReceiveID string `json:"receive_id"`
						MsgType   string `json:"msg_type"`
						Content   string `json:"content"`
						UUID      string `json:"uuid"`
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					mu.Lock()
					attempts = append(attempts, capturedFeishuCreate{
						ReceiveIDType: r.URL.Query().Get("receive_id_type"),
						ReceiveID:     body.ReceiveID,
						MsgType:       body.MsgType,
						Content:       body.Content,
						UUID:          body.UUID,
					})
					attemptNum := len(attempts)
					mu.Unlock()

					// Simulate server accepting the first request but dropping the TCP
					// connection before the client receives the HTTP response (EOF).
					if attemptNum == 1 {
						if hj, ok := w.(http.Hijacker); ok {
							if conn, _, err := hj.Hijack(); err == nil {
								_ = conn.Close()
								return
							}
						}
					}
					w.Header().Set("Content-Type", "application/json")
					writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"message_id": "om_idempotent"}})
					return
				}
				w.Header().Set("Content-Type", "application/json")
				writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{}})
			}))
			defer srv.Close()

			client := lark.NewClient("cli_eof_retry", "secret", lark.WithOpenBaseUrl(srv.URL))
			_, p, _, _ := newWiredFeishuFirstDM(t, map[string]any{
				"app_id":             "cli_eof_retry",
				"app_secret":         "fixture",
				"allow_from":         "ou_alice",
				"enable_feishu_card": enableCard,
				"cc_project":         "eof-proj",
				"cc_data_dir":        t.TempDir(),
			}, core.LangChinese, "suggest", client)

			_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_eof_retry", "ev_eof", "oc_dm_alice", "ou_alice", "", ""))
			waitForCondition(t, "idempotent retry completes", 5*time.Second, func() bool {
				mu.Lock()
				defer mu.Unlock()
				return len(attempts) == 2
			})
			p.firstDMWG.Wait()

			mu.Lock()
			got := append([]capturedFeishuCreate(nil), attempts...)
			mu.Unlock()

			if len(got) != 2 {
				t.Fatalf("expected exactly 2 transport attempts (1 dropped + 1 retry), got %d: %+v", len(got), got)
			}
			wantType := larkim.MsgTypeInteractive
			if !enableCard {
				wantType = larkim.MsgTypeText
			}
			for i, req := range got {
				if req.MsgType != wantType {
					t.Fatalf("attempt %d msg_type = %q, want %q (must not blindly switch to text)", i+1, req.MsgType, wantType)
				}
				if req.UUID == "" {
					t.Fatalf("attempt %d sent empty uuid on automatic welcome", i+1)
				}
			}
			if got[0].UUID != got[1].UUID {
				t.Fatalf("retry changed idempotency uuid: attempt1=%q attempt2=%q", got[0].UUID, got[1].UUID)
			}
		})
	}
}

func TestFirstDM_NonCardAPIErrorsDoNotDegradeToPlainText(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		msg  string
	}{
		{name: "permanent destination rejection 230002", code: 230002, msg: "Bot is NOT in the chat"},
		{name: "rate limit 230020", code: 230020, msg: "rate limited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var msgTypes []string

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
					writeJSON(t, w, map[string]any{"code": 0, "tenant_access_token": "t-fixture", "expire": 7200})
					return
				}
				if r.Method == http.MethodPost && r.URL.Path == "/open-apis/im/v1/messages" {
					var body struct {
						MsgType string `json:"msg_type"`
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					mu.Lock()
					msgTypes = append(msgTypes, body.MsgType)
					mu.Unlock()
					writeJSON(t, w, map[string]any{"code": tc.code, "msg": tc.msg})
					return
				}
				writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{}})
			}))
			defer srv.Close()

			client := lark.NewClient("cli_noncard_err", "secret", lark.WithOpenBaseUrl(srv.URL))
			_, p, _, _ := newWiredFeishuFirstDM(t, map[string]any{
				"app_id":      "cli_noncard_err",
				"app_secret":  "fixture",
				"allow_from":  "ou_alice",
				"cc_project":  "err-proj",
				"cc_data_dir": t.TempDir(),
			}, core.LangChinese, "suggest", client)

			_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_noncard_err", "ev_err", "oc_dm_alice", "ou_alice", "", ""))
			p.firstDMWG.Wait()

			mu.Lock()
			got := append([]string(nil), msgTypes...)
			mu.Unlock()

			if len(got) != 1 || got[0] != larkim.MsgTypeInteractive {
				t.Fatalf("non-card error %d must not fall back to plain text, got attempts: %v", tc.code, got)
			}
		})
	}
}

func TestFirstDM_AtomicClaimCancelAndRollbackPreserveRealEngagement(t *testing.T) {
	t.Run("markFirstDMEngaged immediately after claimForWelcome cancels before send", func(t *testing.T) {
		dataDir := t.TempDir()
		raw, err := New(map[string]any{
			"app_id":      "cli_atomic_claim",
			"app_secret":  "fixture",
			"allow_from":  "ou_alice",
			"cc_project":  "atomic-proj",
			"cc_data_dir": dataDir,
		})
		if err != nil {
			t.Fatal(err)
		}
		p := unwrapFeishuPlatform(t, raw)
		p.BindProject("atomic-proj")

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		// Claim installs cancel atomically with the marker.
		claimed, err := p.claimForWelcome("ou_alice", cancel)
		if err != nil || !claimed {
			t.Fatalf("claimForWelcome = (%v, %v), want (true, nil)", claimed, err)
		}

		// Real P2P message arrives immediately (e.g. /whoami without creating session history).
		p.markFirstDMEngaged("ou_alice")
		if ctx.Err() == nil {
			t.Fatal("markFirstDMEngaged failed to cancel welcome context installed by claimForWelcome")
		}

		// Even if a multi-project rollback runs after real engagement, it must NOT
		// remove the real engagement state or marker file!
		p.rollbackWelcomeClaim("ou_alice")
		p.firstDMWG.Wait()
		if _, err := os.Stat(p.firstDMMarkerPath("ou_alice")); err != nil {
			t.Fatalf("rollbackWelcomeClaim removed marker after real engagement: %v", err)
		}
		again, err := p.claimForWelcome("ou_alice", nil)
		if err != nil || again {
			t.Fatalf("subsequent welcome claim after real engagement = (%v, %v), want (false, nil)", again, err)
		}
	})

	t.Run("real P2P command before welcome suppresses late welcome without session history", func(t *testing.T) {
		api, captured := newCapturedFeishuAPI(t, false)
		_, p, _, _ := newWiredFeishuFirstDM(t, map[string]any{
			"app_id":      "cli_cmd_first",
			"app_secret":  "fixture",
			"allow_from":  "ou_alice",
			"cc_project":  "cmd-proj",
			"cc_data_dir": t.TempDir(),
		}, core.LangChinese, "suggest", api.client)

		// User sends /whoami first (does not create session history).
		cmdEv := makeSharedTestEvent("om_whoami_first", "oc_dm_alice", "p2p", "ou_alice", false)
		body := `{"text":"/whoami"}`
		cmdEv.Event.Message.Content = &body
		if err := p.onMessage(context.Background(), cmdEv); err != nil {
			t.Fatalf("onMessage(/whoami) error = %v", err)
		}
		waitForCondition(t, "whoami reply", 2*time.Second, func() bool { return len(captured()) == 1 })

		// Late P2P enter event must still be suppressed by markFirstDMEngaged!
		_ = p.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_cmd_first", "ev_after_whoami", "oc_dm_alice", "ou_alice", "", ""))
		p.firstDMWG.Wait()
		if len(captured()) != 1 {
			t.Fatalf("late P2P event sent welcome after user already ran /whoami: %+v", captured())
		}
	})

	t.Run("rollback before real engagement still persists engagement across restart", func(t *testing.T) {
		dataDir := t.TempDir()
		api, captured := newCapturedFeishuAPI(t, false)
		opts := map[string]any{
			"app_id":      "cli_rb_before_engage",
			"app_secret":  "fixture",
			"allow_from":  "ou_alice",
			"cc_project":  "rb-proj",
			"cc_data_dir": dataDir,
		}
		_, p1, _, _ := newWiredFeishuFirstDM(t, opts, core.LangChinese, "suggest", api.client)

		claimed, err := p1.claimForWelcome("ou_alice", nil)
		if err != nil || !claimed {
			t.Fatalf("claimForWelcome = (%v, %v), want (true, nil)", claimed, err)
		}
		// Rollback completes before real engagement arrives.
		p1.rollbackWelcomeClaim("ou_alice")
		if _, err := os.Stat(p1.firstDMMarkerPath("ou_alice")); !os.IsNotExist(err) {
			t.Fatalf("expected rolled-back marker to be removed before real engagement, stat err=%v", err)
		}

		// User then runs a history-less command (/whoami), triggering markFirstDMEngaged.
		cmdEv := makeSharedTestEvent("om_whoami_after_rb", "oc_dm_alice", "p2p", "ou_alice", false)
		body := `{"text":"/whoami"}`
		cmdEv.Event.Message.Content = &body
		if err := p1.onMessage(context.Background(), cmdEv); err != nil {
			t.Fatalf("onMessage(/whoami) error = %v", err)
		}
		waitForCondition(t, "whoami reply", 2*time.Second, func() bool { return len(captured()) == 1 })
		p1.firstDMWG.Wait()
		if _, err := os.Stat(p1.firstDMMarkerPath("ou_alice")); err != nil {
			t.Fatalf("expected engagement marker on disk after /whoami: %v", err)
		}

		// A fresh Platform after restart must NOT mis-fire an automatic welcome.
		_, p2, _, _ := newWiredFeishuFirstDM(t, opts, core.LangChinese, "suggest", api.client)
		// Calling rollback on a platform that does NOT hold a welcome claim must not delete the existing marker.
		p2.rollbackWelcomeClaim("ou_alice")
		if _, err := os.Stat(p2.firstDMMarkerPath("ou_alice")); err != nil {
			t.Fatalf("rollback without held claim deleted existing marker: %v", err)
		}
		_ = p2.onSharedP2PChatEntered(context.Background(), makeP2PEnteredEvent("cli_rb_before_engage", "ev_after_restart", "oc_dm_alice", "ou_alice", "", ""))
		p2.firstDMWG.Wait()
		if len(captured()) != 1 {
			t.Fatalf("restarted bot sent welcome to /whoami user: %+v", captured())
		}
	})

	t.Run("concurrent rollbackWelcomeClaim and markFirstDMEngaged never lose disk marker across restart", func(t *testing.T) {
		for iter := 0; iter < 30; iter++ {
			dataDir := t.TempDir()
			opts := map[string]any{
				"app_id":      "cli_rb_race",
				"app_secret":  "fixture",
				"allow_from":  "ou_alice",
				"cc_project":  "rb-race-proj",
				"cc_data_dir": dataDir,
			}
			raw1, err := New(opts)
			if err != nil {
				t.Fatal(err)
			}
			p1 := unwrapFeishuPlatform(t, raw1)
			p1.BindProject("rb-race-proj")

			_, cancel := context.WithCancel(context.Background())
			claimed, err := p1.claimForWelcome("ou_alice", cancel)
			if err != nil || !claimed {
				t.Fatalf("iter %d: claimForWelcome = (%v, %v)", iter, claimed, err)
			}

			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				p1.rollbackWelcomeClaim("ou_alice")
			}()
			go func() {
				defer wg.Done()
				<-start
				p1.markFirstDMEngaged("ou_alice")
			}()
			close(start)
			wg.Wait()
			cancel()
			p1.firstDMWG.Wait()

			if _, err := os.Stat(p1.firstDMMarkerPath("ou_alice")); err != nil {
				t.Fatalf("iter %d: engagement marker lost after concurrent rollback + engage: %v", iter, err)
			}

			// Restarted platform must see the marker and suppress welcome.
			raw2, err := New(opts)
			if err != nil {
				t.Fatal(err)
			}
			p2 := unwrapFeishuPlatform(t, raw2)
			p2.BindProject("rb-race-proj")
			reclaimed, err := p2.claimForWelcome("ou_alice", nil)
			if err != nil || reclaimed {
				t.Fatalf("iter %d: restarted claimForWelcome = (%v, %v), want (false, nil)", iter, reclaimed, err)
			}
		}
	})
}
