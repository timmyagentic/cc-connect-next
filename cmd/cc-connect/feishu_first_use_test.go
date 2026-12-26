//go:build !no_feishu && !no_codex

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
)

func testSetupBot(_, _, _ string) setupBot { return setupBot{"ou_bot", "Shop Assistant"} }

func firstSetupDirectory(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, "shop-web")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	dir, _ = os.Getwd()
	previous := config.ConfigPath
	t.Cleanup(func() { config.ConfigPath = previous })
	config.ConfigPath = filepath.Join(home, ".cc-connect-next", "config.toml")
	return config.ConfigPath, dir
}

func TestFeishuFirstTaskAndRetry(t *testing.T) {
	for _, bootstrap := range []bool{true, false} {
		t.Run(map[bool]string{true: "generated template", false: "empty home"}[bootstrap], func(t *testing.T) {
			path, dir := firstSetupDirectory(t)
			if bootstrap {
				if err := bootstrapConfig(path); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			var scans, starts int
			deps := feishuSetupDeps{
				check: func(d string) error {
					if d != dir {
						t.Fatal("wrong working directory")
					}
					return nil
				},
				register: func(registrationFlowOptions) (*registrationFlowResult, error) {
					scans++
					return &registrationFlowResult{AppID: "cli_shop", AppSecret: "test-secret", OwnerOpenID: "ou_owner", Platform: "feishu"}, nil
				},
				botInfo: testSetupBot,
				start: func(p, n string) error {
					starts++
					cfg, err := config.Load(p)
					if err != nil {
						t.Fatal(err)
					}
					if p != path || len(cfg.Projects) != 1 || len(config.FindStarterPlaceholders(cfg)) != 0 {
						t.Fatal("incomplete or duplicate configuration")
					}
					proj := cfg.Projects[0]
					if proj.Name != n || proj.Agent.Options["work_dir"] != dir || proj.Agent.Options["mode"] != "yolo" || proj.Agent.Options["backend"] != "app_server" || cfg.ResolveBusyMessageMode(&proj) != "steer" {
						t.Fatal("wrong project defaults")
					}
					opts := proj.Platforms[0].Options
					if opts["allow_from"] != "ou_owner" || opts["allow_chat"] != "mentions" || opts["group_context"] != true || opts["group_reply_all"] != false || proj.AdminFrom != "" {
						t.Fatal("new bot must start private")
					}
					opts["cc_data_dir"], opts["cc_project"] = cfg.DataDir, n
					if _, err = core.CreatePlatform("feishu", opts); err != nil {
						t.Fatal(err)
					}
					if starts == 1 {
						return errors.New("service not ready")
					}
					return nil
				},
			}
			if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, deps); err == nil || strings.Contains(out.String(), "后台已连接") {
				t.Fatal("failed readiness passed as connected")
			}
			if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, deps); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "https://applink.feishu.cn/client/bot/open?appId=cli_shop") {
				t.Fatal("missing direct chat on retry")
			}
			if scans != 1 || starts != 2 || !strings.Contains(out.String(), "私聊") {
				t.Fatal("retry must reuse saved registration and start the same project")
			}
			for _, bad := range []string{"/whoami", "/version", "doctor", "lark-cli", "[Y/n]", "test-secret", "CCN-", "--recommended"} {
				if strings.Contains(out.String(), bad) {
					t.Errorf("unexpected first run detail %q", bad)
				}
			}
		})
	}
}

func TestFeishuWebAndCLIShareNewProjectDefaults(t *testing.T) {
	path, dir := firstSetupDirectory(t)
	req := core.FeishuSetupSaveRequest{ProjectName: "shop", WorkDir: dir, PlatformType: "lark", AppID: "cli_shop", AppSecret: "test-secret", CreateOnly: true}
	receipt, err := saveWebFeishuSetup(req, testSetupBot)
	if err != nil || receipt.PairingCode == "" {
		t.Fatalf("unverified Web binding needs a code: %v", err)
	}
	if receipt.BotName != "Shop Assistant" || receipt.BotURL != "https://applink.larksuite.com/client/bot/open?appId=cli_shop" {
		t.Fatal("missing Lark chat target")
	}
	reopened, err := config.RenewFeishuPairing("shop", "cli_shop")
	if err != nil || reopened != receipt.PairingCode {
		t.Fatal("reopening pending pairing changed the challenge")
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte(receipt.PairingCode)) {
		t.Fatal("failed to persist a safe binding")
	}
	if _, err = saveWebFeishuSetup(req, testSetupBot); err == nil {
		t.Fatal("name collision silently rebound a bot")
	}
	req.CreateOnly = false
	if _, err = saveWebFeishuSetup(req, testSetupBot); err == nil {
		t.Fatal("existing platform silently replaced")
	}
	web, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	config.ConfigPath = filepath.Join(t.TempDir(), "other.toml")
	cli, err := planFeishuSetup(config.ConfigPath, "shop", dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	result, err := saveFeishuSetup(cli, registrationFlowResult{AppID: req.AppID, AppSecret: req.AppSecret, Platform: "lark"}, feishuInstallOptions{})
	if err != nil || result.PairingCode == "" {
		t.Fatalf("unverified CLI binding needs a code: %v", err)
	}
	other, err := config.Load(config.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []*config.Config{web, other} {
		o := cfg.Projects[0].Platforms[0].Options
		if !config.PendingFeishuOwner(o["allow_from"].(string)) {
			t.Fatal("unpaired project was authorized")
		}
		delete(o, "allow_from")
	}
	if !reflect.DeepEqual(web.Projects, other.Projects) {
		t.Fatal("Web and CLI defaults diverged")
	}
}

func TestFeishuUnverifiedOwnerNeverOpensAccess(t *testing.T) {
	path, _ := firstSetupDirectory(t)
	var out bytes.Buffer
	deps := feishuSetupDeps{check: func(string) error { return nil }, register: func(registrationFlowOptions) (*registrationFlowResult, error) {
		return &registrationFlowResult{AppID: "cli_shop", AppSecret: "test-secret", OwnerOpenID: "ou_bot", Platform: "feishu"}, nil
	}, botInfo: testSetupBot, start: func(_, _ string) error { return nil }}
	for range 2 {
		if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, deps); err != nil {
			t.Fatal(err)
		}
	}
	codes := regexp.MustCompile(`CCN-[A-Z2-7]{16}`).FindAllString(out.String(), -1)
	if len(codes) != 2 || codes[0] != codes[1] {
		t.Fatal("an unexpired challenge must survive a setup retry")
	}
	claim := func(user, code string) error { return config.ClaimFeishuPairing("shop-web", "cli_shop", user, code) }
	if claim("ou_first", "invalid") == nil || claim("*", codes[1]) == nil || claim("ou_a,ou_b", codes[1]) == nil {
		t.Fatal("stale or invalid identity accepted")
	}
	if err := claim("ou_me", codes[1]); err != nil {
		t.Fatal(err)
	}
	if claim("ou_other", codes[1]) == nil {
		t.Fatal("replayed token replaced the owner")
	}
	if _, err := config.RenewFeishuPairing("shop-web", "cli_shop"); err == nil {
		t.Fatal("retry reopened binding")
	}
	cfg, err := config.Load(path)
	if err != nil || cfg.Projects[0].Platforms[0].Options["allow_from"] != "ou_me" {
		t.Fatal("wrong owner after restart")
	}
}

func TestFeishuSetupPreservesExistingChoices(t *testing.T) {
	path, dir := firstSetupDirectory(t)
	if err := bootstrapConfig(path); err != nil {
		t.Fatal(err)
	}
	old := `# local overrides
[[projects]]
name="mine"
[projects.agent]
type="codex"
[projects.agent.options]
work_dir="/old"
mode="full-auto"
backend="exec"
model="my-model"
[projects.display]
card_mode="legacy"
reply_footer=false
[projects.references]
normalize_agents=[]
[[projects.platforms]]
type="feishu"
[projects.platforms.options]
app_id="cli_existing"
app_secret="test-secret"
allow_from="ou_kept"
allow_chat="oc_team"
group_reply_all=true
group_context=false
thread_isolation=false
`
	if err := os.WriteFile(path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, feishuSetupDeps{}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != old {
		t.Fatal("ordinary setup rewrote a working bot")
	}
	if err := executeFeishuSetup([]string{"--recommended"}, feishuSetupModeAuto, &out, feishuSetupDeps{}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Projects[0]
	o := p.Platforms[0].Options
	if p.Agent.Options["work_dir"] != "/old" || p.Agent.Options["mode"] != "full-auto" || p.Agent.Options["backend"] != "exec" || p.Agent.Options["model"] != "my-model" || *p.Display.CardMode != "legacy" || *p.Display.ReplyFooter || len(p.References.NormalizeAgents) > 0 || o["allow_from"] != "ou_kept" || o["allow_chat"] != "oc_team" || o["group_reply_all"] != true || o["group_context"] != false || o["thread_isolation"] != false {
		t.Fatal("an explicit setting was overwritten")
	}
	if _, err := saveWebFeishuSetup(core.FeishuSetupSaveRequest{ProjectName: "another", AppID: "cli_other", AppSecret: "second", WorkDir: dir, PlatformType: "feishu", CreateOnly: true}, testSetupBot); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(path)
	if err != nil || len(cfg.Projects) != 2 || cfg.Projects[1].Agent.Options["mode"] != "yolo" || cfg.Projects[1].Agent.Options["model"] != nil {
		t.Fatal("new project inherited the old configuration")
	}
}

func TestFirstUseNeverWritesUnrelatedProjectConfig(t *testing.T) {
	path, dir := firstSetupDirectory(t)
	local := filepath.Join(dir, "config.toml")
	for _, body := range []string{"", "[[projects]]\nname='website'\n"} {
		if err := os.WriteFile(local, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		found, err := feishuConfigPath("")
		if err != nil || found != path {
			t.Fatal("a project config would receive bot credentials")
		}
	}
	if err := bootstrapConfig(path); err != nil {
		t.Fatal(err)
	}
	target, err := planFeishuSetup(path, "custom", dir, 0)
	if err != nil || !target.first {
		t.Fatal("unused starter was treated as a second project")
	}
	saved, err := saveFeishuSetup(target, registrationFlowResult{AppID: "cli_example", AppSecret: "sample", OwnerOpenID: "ou_me"}, feishuInstallOptions{})
	if err != nil || saved.ProjectName != "custom" {
		t.Fatalf("failed to complete starter: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil || len(cfg.Projects) != 1 || len(config.FindStarterPlaceholders(cfg)) != 0 {
		t.Fatal("left behind an unconfigured starter project")
	}
	if err := config.AddPlatformToProject("manual", config.PlatformConfig{Type: "feishu", Options: map[string]any{"app_id": "cli_manual", "app_secret": "example"}}, dir, ""); err == nil {
		t.Fatal("manual API bypassed owner pairing")
	}
	if err := config.AddPlatformToProject("manual", config.PlatformConfig{Type: "feishu", Options: map[string]any{"app_id": "cli_manual", "app_secret": "example", "allow_from": "ou_example"}}, dir, ""); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(path)
	if err != nil || len(cfg.Projects) != 2 || cfg.Projects[1].Platforms[0].Options["allow_chat"] != "mentions" || cfg.Projects[1].Agent.Options["mode"] != "yolo" {
		t.Fatalf("wrong manual project policy: %v", err)
	}
}

func TestFirstUseFailedChecksDoNotRegisterOrStart(t *testing.T) {
	path, _ := firstSetupDirectory(t)
	var out bytes.Buffer
	unavailable := errors.New("no local Codex")
	err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, feishuSetupDeps{check: func(string) error { return unavailable }})
	if !errors.Is(err, unavailable) {
		t.Fatalf("expected preflight failure: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("created a partial configuration")
	}
}

func TestFirstUseSettingsCannotRestoreAnOldPairing(t *testing.T) {
	path, dir := firstSetupDirectory(t)
	receipt, err := saveWebFeishuSetup(core.FeishuSetupSaveRequest{ProjectName: "shop", WorkDir: dir, AppID: "cli_test", AppSecret: "test", CreateOnly: true}, testSetupBot)
	if err != nil {
		t.Fatal(err)
	}
	configBefore, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	stale := configBefore.Projects[0].Platforms[0].Options["allow_from"].(string)
	details := config.GetProjectConfigDetails("shop")["platform_configs"].([]map[string]any)[0]
	if _, ok := details["allow_from"]; ok || details["pairing_pending"] != true {
		t.Fatal("pairing verifier was exposed to the settings form")
	}
	if err := config.ClaimFeishuPairing("shop", "cli_test", "ou_bound", receipt.PairingCode); err != nil {
		t.Fatal(err)
	}
	if _, err := config.RenewFeishuPairing("shop", "cli_test"); err == nil {
		t.Fatal("reopened a paired project")
	}
	if err := config.SaveProjectSettings("shop", config.ProjectSettingsUpdate{PlatformAllowFrom: map[string]string{"feishu": stale}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil || cfg.Projects[0].Platforms[0].Options["allow_from"] != "ou_bound" {
		t.Fatal("stale settings restored an unpaired identity")
	}
	result, err := config.SaveFeishuPlatformCredentials(config.FeishuCredentialUpdateOptions{ProjectName: "shop", AppID: "cli_another", AppSecret: "new", PairOwner: true})
	if err != nil || result.PairingCode == "" || result.PairingCode == receipt.PairingCode {
		t.Fatal("app-scoped owner or old challenge survived rebind")
	}
}

func TestFeishuFirstUseMentionsKeepsPrivateOwner(t *testing.T) {
	for _, owner := range []string{"", "*", "ou_one,ou_two"} {
		if err := core.ValidatePlatformOptions("feishu", map[string]any{"app_id": "cli_example", "app_secret": "test", "allow_from": owner, "allow_chat": "mentions"}); err == nil {
			t.Fatalf("unsafe DM scope %q", owner)
		}
	}
}

func TestFirstSetupBotLinkWithoutMetadata(t *testing.T) {
	r := setupReceipt(feishuSetupTarget{appID: "cli_1234"}, setupBot{}, "sample-code")
	if r.BotURL != "https://applink.feishu.cn/client/bot/open?appId=cli_1234" {
		t.Fatal("no public chat link")
	}
	for _, id := range []string{"", "cli_A&code=private", "cli_X#target", "cli_test\n"} {
		if setupReceipt(feishuSetupTarget{appID: id}, setupBot{}, "").BotURL != "" {
			t.Fatal("invalid bot link")
		}
	}
	if name := setupReceipt(feishuSetupTarget{}, setupBot{name: "hello\n\x1bworld"}, "").BotName; name != "helloworld" {
		t.Fatal("unsafe display name")
	}
}

func TestRefreshExpiredPairingIsOneTimeAndScoped(t *testing.T) {
	path, dir := firstSetupDirectory(t)
	req := core.FeishuSetupSaveRequest{ProjectName: "shop", WorkDir: dir, PlatformType: "feishu", AppID: "cli_shop", AppSecret: "test-secret", CreateOnly: true}
	first, err := saveWebFeishuSetup(req, testSetupBot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.RenewFeishuPairing("other", req.AppID); err == nil {
		t.Fatal("returned a code to another project")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	expired := regexp.MustCompile(`pair:v2:[0-9]+:`).ReplaceAllLiteral(data, []byte("pair:v2:1:"))
	if bytes.Equal(expired, data) {
		t.Fatal("no pending setup")
	}
	if err := os.WriteFile(path, expired, 0600); err != nil {
		t.Fatal(err)
	}
	renewed, err := config.RenewFeishuPairing(req.ProjectName, req.AppID)
	if err != nil || renewed == first.PairingCode || renewed == "" {
		t.Fatal("could not recover expired code")
	}
	if config.ClaimFeishuPairing(req.ProjectName, req.AppID, "ou_owner", first.PairingCode) == nil {
		t.Fatal("old code accepted")
	}
	if err := config.ClaimFeishuPairing(req.ProjectName, req.AppID, "ou_owner", renewed); err != nil {
		t.Fatal(err)
	}
	if _, err := config.RenewFeishuPairing(req.ProjectName, req.AppID); err == nil {
		t.Fatal("paired project reopened")
	}
}

func TestFirstUseUnsupportedRuntimeStopsBeforeScan(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS default policy")
	}
	path, dir := firstSetupDirectory(t)
	stub := filepath.Join(dir, "codex")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nif [ \"$1\" = --version ];then echo 'codex-cli 0.162.0';fi\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_CLI_PATH", stub)
	err := executeFeishuSetup(nil, feishuSetupModeAuto, io.Discard, feishuSetupDeps{check: checkFirstCodex, register: func(registrationFlowOptions) (*registrationFlowResult, error) { t.Fatal("QR started"); return nil, nil }})
	if err == nil || !strings.Contains(err.Error(), "0.163.0") {
		t.Fatalf("preflight missed incompatible CLI: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("registration touched config")
	}
}

func TestFeishuFirstSetup_StartFailureStillPrintsPairingCodeAndBotLink(t *testing.T) {
	_, _ = firstSetupDirectory(t)
	startErr := errors.New("systemd unavailable")
	deps := feishuSetupDeps{
		check: func(string) error { return nil },
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{AppID: "cli_shop", AppSecret: "test-secret", Platform: "feishu"}, nil
		},
		botInfo: testSetupBot,
		start:   func(_, _ string) error { return startErr },
	}

	var firstOut bytes.Buffer
	err := executeFeishuSetup(nil, feishuSetupModeAuto, &firstOut, deps)
	if !errors.Is(err, startErr) {
		t.Fatalf("expected start failure to be returned, got: %v", err)
	}
	if strings.Contains(firstOut.String(), "后台已连接") || strings.Contains(firstOut.String(), "Connected in the background") {
		t.Fatalf("must not report ready when start failed: %s", firstOut.String())
	}
	if !strings.Contains(firstOut.String(), "https://applink.feishu.cn/client/bot/open?appId=cli_shop") {
		t.Fatalf("missing bot link on failed first start: %s", firstOut.String())
	}
	firstCodes := regexp.MustCompile(`CCN-[A-Z2-7]{16}`).FindAllString(firstOut.String(), -1)
	if len(firstCodes) != 1 {
		t.Fatalf("missing pairing code on failed first start: %s", firstOut.String())
	}

	var retryOut bytes.Buffer
	err = executeFeishuSetup(nil, feishuSetupModeAuto, &retryOut, deps)
	if !errors.Is(err, startErr) {
		t.Fatalf("expected retry start failure to be returned, got: %v", err)
	}
	if strings.Contains(retryOut.String(), "后台已连接") || strings.Contains(retryOut.String(), "Connected in the background") {
		t.Fatalf("retry must not report ready when start still fails: %s", retryOut.String())
	}
	if !strings.Contains(retryOut.String(), "https://applink.feishu.cn/client/bot/open?appId=cli_shop") {
		t.Fatalf("missing bot link on failed retry: %s", retryOut.String())
	}
	retryCodes := regexp.MustCompile(`CCN-[A-Z2-7]{16}`).FindAllString(retryOut.String(), -1)
	if len(retryCodes) != 1 || retryCodes[0] != firstCodes[0] {
		t.Fatalf("retry must recover the same live pairing code even when start fails; first=%v retry=%v", firstCodes, retryCodes)
	}
	if err := config.ClaimFeishuPairing("shop-web", "cli_shop", "ou_me", retryCodes[0]); err != nil {
		t.Fatalf("printed pairing code should claim ownership: %v", err)
	}
}

func TestFeishuSetup_SecondPendingPlatformRecoversViaPlatformIndex(t *testing.T) {
	path, _ := firstSetupDirectory(t)
	cfg := `[[projects]]
name = "multi"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "/tmp/multi"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_first"
app_secret = "sec-first"
allow_from = "ou_first_owner"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "cli_second"
app_secret = "sec-second"
allow_from = "pair"
`
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := executeFeishuSetup([]string{"--project", "multi", "--platform-index", "2"}, feishuSetupModeAuto, &out, feishuSetupDeps{}); err != nil {
		t.Fatalf("expected --platform-index 2 to recover second pending bot: %v", err)
	}
	if !strings.Contains(out.String(), "https://applink.larksuite.com/client/bot/open?appId=cli_second") {
		t.Fatalf("expected second bot link, got: %s", out.String())
	}
	codes := regexp.MustCompile(`CCN-[A-Z2-7]{16}`).FindAllString(out.String(), -1)
	if len(codes) != 1 {
		t.Fatalf("expected one pairing code for second platform, got: %s", out.String())
	}
	if err := config.ClaimFeishuPairing("multi", "cli_second", "ou_second_owner", codes[0]); err != nil {
		t.Fatalf("code must pair second platform: %v", err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Projects[0].Platforms[0].Options["allow_from"] != "ou_first_owner" ||
		loaded.Projects[0].Platforms[1].Options["allow_from"] != "ou_second_owner" {
		t.Fatalf("unexpected allow_from values: %+v", loaded.Projects[0].Platforms)
	}
}
