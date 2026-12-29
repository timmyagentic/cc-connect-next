//go:build !no_feishu

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
	"github.com/timmyagentic/cc-connect-next/daemon"
)

func writeConfiguredProjectFixture(t *testing.T, path, content string) []byte {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return []byte(content)
}

func assertFileUnchanged(t *testing.T, path string, before []byte) {
	t.Helper()
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("config file changed unexpectedly:\n--- before ---\n%s\n--- after ---\n%s", before, after)
	}
}

func TestFeishuNew_RefusesConfiguredTargetBeforeExternalSideEffects(t *testing.T) {
	t.Run("configured single project refused before QR scan", func(t *testing.T) {
		path, dir := firstSetupTestDir(t)
		initial := `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
mode = "suggest"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_existing"
app_secret = "sec_existing"
allow_from = "ou_existing"
`
		before := writeConfiguredProjectFixture(t, path, initial)

		scans, codexChecks, botLookups, starts := 0, 0, 0, 0
		deps := feishuSetupDeps{
			checkCodex: func(string, bool) error { codexChecks++; return nil },
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				scans++
				return nil, errors.New("unexpected QR registration")
			},
			botInfo: func(_, _, _ string, _ bool) setupBot {
				botLookups++
				return setupBot{openID: "ou_bot_new", name: "New Bot"}
			},
			start:       func(string, feishuSetupTarget) error { starts++; return nil },
			interactive: func() bool { return false },
		}

		for _, args := range [][]string{{"--project", "alpha"}, nil} {
			var out bytes.Buffer
			err := executeFeishuSetup(args, feishuSetupModeNew, &out, strings.NewReader(""), deps)
			if err == nil {
				t.Fatalf("args=%v: expected feishu new to refuse already-configured project", args)
			}
			for _, want := range []string{"alpha", "cli_existing", "feishu add", "feishu bind"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("args=%v: error %q missing %q", args, err.Error(), want)
				}
			}
		}
		if scans != 0 || codexChecks != 0 || botLookups != 0 || starts != 0 {
			t.Fatalf("external side effects ran on refused feishu new: scans=%d codex=%d bot=%d starts=%d", scans, codexChecks, botLookups, starts)
		}
		assertFileUnchanged(t, path, before)
	})

}

func TestFeishuNew_ProtectsSlotsAndHandlesFirstUse(t *testing.T) {
	t.Run("configured multi-bot slot refused with platform-index hint", func(t *testing.T) {
		path, dir := firstSetupTestDir(t)
		initial := `[[projects]]
name = "multi"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_first"
app_secret = "sec_first"
allow_from = "ou_first"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "cli_second"
app_secret = "sec_second"
allow_from = "ou_second"
`
		before := writeConfiguredProjectFixture(t, path, initial)
		scans := 0
		deps := feishuSetupDeps{
			tools: newReadyFakeLarkCLI(),
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				scans++
				return &registrationFlowResult{AppID: "cli_third", AppSecret: "sec_third", OwnerOpenID: "ou_third", Platform: "lark"}, nil
			},
		}

		var out bytes.Buffer
		err := executeFeishuSetup([]string{"--project", "multi", "--platform-index", "2"}, feishuSetupModeNew, &out, strings.NewReader(""), deps)
		if err == nil {
			t.Fatal("expected refusal for already-configured slot #2")
		}
		for _, want := range []string{"cli_second", "feishu add", "feishu bind", "--platform-index 2"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q missing %q", err.Error(), want)
			}
		}
		if scans != 0 {
			t.Fatalf("scans = %d, want 0", scans)
		}
		assertFileUnchanged(t, path, before)
	})

	t.Run("TOCTOU race: concurrent configuration during QR scan is refused at write time", func(t *testing.T) {
		path, dir := firstSetupTestDir(t)
		initial := `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "your-feishu-app-id"
app_secret = "your-feishu-app-secret"
`
		writeConfiguredProjectFixture(t, path, initial)

		var racedBytes []byte
		deps := feishuSetupDeps{
			tools: newReadyFakeLarkCLI(),
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				// Another actor binds the slot while the user is scanning the QR code.
				raced := strings.Replace(initial, "your-feishu-app-id", "cli_raced", 1)
				raced = strings.Replace(raced, "your-feishu-app-secret", "sec_raced", 1)
				raced += "allow_from = \"ou_raced\"\n"
				if err := os.WriteFile(path, []byte(raced), 0o600); err != nil {
					t.Fatal(err)
				}
				racedBytes = []byte(raced)
				return &registrationFlowResult{
					AppID:       "cli_from_qr",
					AppSecret:   "sec_from_qr",
					OwnerOpenID: "ou_qr",
					Platform:    "feishu",
				}, nil
			},
			botInfo: func(_, _, _ string, _ bool) setupBot {
				return setupBot{openID: "ou_bot_qr", name: "QR Bot"}
			},
		}

		var out bytes.Buffer
		err := executeFeishuSetup([]string{"--project", "alpha"}, feishuSetupModeNew, &out, strings.NewReader(""), deps)
		if err == nil || !strings.Contains(err.Error(), "already has a configured bot") {
			t.Fatalf("expected write-time overwrite protection error, got: %v", err)
		}
		assertFileUnchanged(t, path, racedBytes)
	})

	t.Run("TOCTOU race: concurrent creation of new project during QR scan is refused at write time", func(t *testing.T) {
		path, dir := firstSetupTestDir(t)
		initial := `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_alpha"
app_secret = "sec_alpha"
allow_from = "ou_alpha"
`
		writeConfiguredProjectFixture(t, path, initial)

		var racedBytes []byte
		deps := feishuSetupDeps{
			tools: newReadyFakeLarkCLI(),
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				raced := initial + `
[[projects]]
name = "beta"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_beta_raced"
app_secret = "sec_beta_raced"
allow_from = "ou_beta_raced"
`
				if err := os.WriteFile(path, []byte(raced), 0o600); err != nil {
					t.Fatal(err)
				}
				racedBytes = []byte(raced)
				return &registrationFlowResult{
					AppID:       "cli_beta_qr",
					AppSecret:   "sec_beta_qr",
					OwnerOpenID: "ou_qr",
					Platform:    "lark",
				}, nil
			},
			botInfo: func(_, _, _ string, _ bool) setupBot {
				return setupBot{openID: "ou_bot_qr", name: "Beta QR"}
			},
		}

		var out bytes.Buffer
		err := executeFeishuSetup([]string{"--project", "beta"}, feishuSetupModeNew, &out, strings.NewReader(""), deps)
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("expected create-only race protection error, got: %v", err)
		}
		assertFileUnchanged(t, path, racedBytes)
	})

	t.Run("legitimate first-time new, new second project, and unbound slot still succeed", func(t *testing.T) {
		path, dir := firstSetupTestDir(t)
		starts := 0
		deps := feishuSetupDeps{
			tools:      newReadyFakeLarkCLI(),
			checkCodex: func(string, bool) error { return nil },
			start:      func(string, feishuSetupTarget) error { starts++; return nil },
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				return &registrationFlowResult{
					AppID:       "cli_firstnew1",
					AppSecret:   "sec_first_new",
					OwnerOpenID: "ou_first_new",
					Platform:    "feishu",
				}, nil
			},
			botInfo: func(_, _, _ string, _ bool) setupBot {
				return setupBot{openID: "ou_bot_1", name: "First New Bot"}
			},
		}

		// 1. Fresh first-time `feishu new` works end-to-end.
		var out bytes.Buffer
		if err := executeFeishuSetup(nil, feishuSetupModeNew, &out, strings.NewReader(""), deps); err != nil {
			t.Fatalf("first-time feishu new failed: %v", err)
		}
		if starts != 1 || !strings.Contains(out.String(), "https://applink.feishu.cn/client/bot/open?appId=cli_firstnew1") {
			t.Fatalf("first-time feishu new did not complete readiness: starts=%d out=%s", starts, out.String())
		}

		// 2. Creating a second project with `feishu new --project proj-b` succeeds without restarting service or touching proj 1.
		deps.register = func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{
				AppID:       "cli_second_proj",
				AppSecret:   "sec_second_proj",
				OwnerOpenID: "ou_second_proj",
				Platform:    "lark",
			}, nil
		}
		deps.botInfo = func(_, _, _ string, _ bool) setupBot {
			return setupBot{openID: "ou_bot_2", name: "Second Proj Bot"}
		}
		out.Reset()
		if err := executeFeishuSetup([]string{"--project", "proj-b", "--platform-type", "lark"}, feishuSetupModeNew, &out, strings.NewReader(""), deps); err != nil {
			t.Fatalf("feishu new for second project failed: %v", err)
		}
		if starts != 1 {
			t.Fatalf("second project must not auto-start service, starts=%d", starts)
		}

		// 3. Filling an explicitly unbound placeholder slot with `feishu new --platform-index 2` succeeds.
		unboundSlot := `[[projects]]
name = "multi"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_slot1"
app_secret = "sec_slot1"
allow_from = "ou_slot1"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "your-feishu-app-id"
app_secret = "your-feishu-app-secret"
`
		writeConfiguredProjectFixture(t, path, unboundSlot)
		deps.register = func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{
				AppID:       "cli_slot2_new",
				AppSecret:   "sec_slot2_new",
				OwnerOpenID: "ou_slot2_new",
				Platform:    "lark",
			}, nil
		}
		out.Reset()
		if err := executeFeishuSetup([]string{"--project", "multi", "--platform-index", "2"}, feishuSetupModeNew, &out, strings.NewReader(""), deps); err != nil {
			t.Fatalf("feishu new on unbound slot #2 failed: %v", err)
		}
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Projects[0].Platforms[0].Options["app_id"] != "cli_slot1" ||
			cfg.Projects[0].Platforms[1].Options["app_id"] != "cli_slot2_new" ||
			cfg.Projects[0].Platforms[1].Options["allow_from"] != "ou_slot2_new" {
			t.Fatalf("unexpected platforms after unbound slot fill: %+v", cfg.Projects[0].Platforms)
		}
		if !strings.Contains(out.String(), "--platform-index 2") {
			t.Fatalf("receipt for slot #2 should reference --platform-index 2:\n%s", out.String())
		}
	})

	t.Run("feishu setup --app mismatch now points to feishu add or feishu bind, not feishu new", func(t *testing.T) {
		path, dir := firstSetupTestDir(t)
		initial := `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_existing"
app_secret = "sec_existing"
allow_from = "ou_existing"
`
		before := writeConfiguredProjectFixture(t, path, initial)
		var out bytes.Buffer
		err := executeFeishuSetup([]string{"--project", "alpha", "--app", "cli_other:sec_other"}, feishuSetupModeAuto, &out, strings.NewReader(""), feishuSetupDeps{})
		if err == nil {
			t.Fatal("expected mismatch error")
		}
		if !strings.Contains(err.Error(), "feishu add") || !strings.Contains(err.Error(), "feishu bind") || strings.Contains(err.Error(), "feishu new") {
			t.Fatalf("unexpected mismatch hint: %v", err)
		}
		assertFileUnchanged(t, path, before)
	})
}

func TestFeishuAdd_AppendsOnceAcrossFeishuAndLarkPreservingExistingState(t *testing.T) {
	path, dirA := firstSetupTestDir(t)
	dirB := filepath.Join(filepath.Dir(dirA), "beta-repo")
	if err := os.MkdirAll(dirB, 0o700); err != nil {
		t.Fatal(err)
	}
	// Create a sibling session store file to confirm `feishu add` never touches sessions or daemon state.
	sessionFile := filepath.Join(filepath.Dir(path), "sessions", "alpha.json")
	if err := os.MkdirAll(filepath.Dir(sessionFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessionFile, []byte(`{"sessions":["s1"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".lock")
	if err := os.WriteFile(lockPath, []byte("7777"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := daemon.SaveMeta(&daemon.Meta{
		ConfigPath:  path,
		WorkDir:     filepath.Dir(path),
		InstalledAt: "2026-12-29T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	initial := `[log]
level = "info"

[[projects]]
name = "alpha"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "` + dirA + `"
mode = "suggest"

[projects.display]
reply_footer = false

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_alpha_feishu1"
app_secret = "sec_alpha_1"
allow_from = "ou_alpha_1"
group_reply_all = false

[[projects]]
name = "beta"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "` + dirB + `"
mode = "yolo"

[[projects.platforms]]
type = "lark"

[projects.platforms.options]
app_id = "cli_beta_lark1"
app_secret = "sec_beta_1"
allow_from = "ou_beta_1"
`
	writeConfiguredProjectFixture(t, path, initial)

	starts := 0
	// 1. Append a Lark bot to `alpha` via QR onboarding (with verified owner; even if soleVisibleUser is returned, add must NOT widen to "*").
	depsQR := feishuSetupDeps{
		tools: newReadyFakeLarkCLI(),
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{
				AppID:       "cli_alpha_lark2",
				AppSecret:   "sec_alpha_2",
				OwnerOpenID: "ou_alpha_2",
				Platform:    "lark",
			}, nil
		},
		botInfo: func(appID, _, platformType string, checkVisibility bool) setupBot {
			if checkVisibility {
				t.Fatal("feishu add must never check app visibility to widen access")
			}
			if appID != "cli_alpha_lark2" || platformType != "lark" {
				t.Fatalf("unexpected botInfo args: %q %q", appID, platformType)
			}
			return setupBot{openID: "ou_bot_lark2", name: "Alpha Lark Bot", soleVisibleUser: "ou_alpha_2"}
		},
		start:       func(string, feishuSetupTarget) error { starts++; return nil },
		interactive: func() bool { return true }, // even interactive add must not silently prompt to alter project display/lark-cli
	}

	var out bytes.Buffer
	if err := executeFeishuSetup([]string{"--project", "alpha"}, feishuSetupModeAdd, &out, strings.NewReader(""), depsQR); err != nil {
		t.Fatalf("feishu add (QR Lark) failed: %v", err)
	}
	receipt := out.String()
	for _, want := range []string{
		"Appended Feishu/Lark bot #2",
		"alpha",
		"Slot:     #2",
		"cli_alpha_lark2",
		"Platform: lark",
		"Alpha Lark Bot",
		"allow_from: ou_alpha_2",
		"not confirmed online yet",
		"cc-connect-next daemon restart",
		"cc-connect-next feishu setup --project alpha --platform-index 2",
	} {
		if !strings.Contains(receipt, want) {
			t.Fatalf("add receipt missing %q:\n%s", want, receipt)
		}
	}
	for _, forbid := range []string{"cli_alpha_feishu1", "/client/bot/open", "后台已连接", "Connected in the background", "是否套用以上推荐配置"} {
		if strings.Contains(receipt, forbid) {
			t.Fatalf("add receipt must not contain %q:\n%s", forbid, receipt)
		}
	}

	// 2. Append a third Feishu bot to `alpha` via `--app` credentials -> must fail closed (no owner identity).
	depsCreds := feishuSetupDeps{
		tools: newReadyFakeLarkCLI(),
		validateApp: func(appID, appSecret, platformType string) (string, error) {
			if appID != "cli_alpha_feishu3" || appSecret != "sec_alpha_3" || platformType != "feishu" {
				t.Fatalf("unexpected validateApp args: %q %q %q", appID, appSecret, platformType)
			}
			return "feishu", nil
		},
		botInfo: func(appID, _, platformType string, checkVisibility bool) setupBot {
			if checkVisibility {
				t.Fatal("credential add must not check visibility")
			}
			return setupBot{openID: "ou_bot_feishu3", name: "Alpha Third Bot"}
		},
		start: func(string, feishuSetupTarget) error { starts++; return nil },
	}
	out.Reset()
	if err := executeFeishuSetup([]string{"--project", "alpha", "--platform-type", "feishu", "--app", "cli_alpha_feishu3:sec_alpha_3"}, feishuSetupModeAdd, &out, strings.NewReader(""), depsCreds); err != nil {
		t.Fatalf("feishu add (--app Feishu) failed: %v", err)
	}
	receipt3 := out.String()
	for _, want := range []string{
		"Appended Feishu/Lark bot #3",
		"Slot:     #3",
		"cli_alpha_feishu3",
		"Platform: feishu",
		"allow_from: " + config.PlaceholderFeishuAllowFrom,
	} {
		if !strings.Contains(receipt3, want) {
			t.Fatalf("credential add receipt missing %q:\n%s", want, receipt3)
		}
	}
	if strings.Contains(receipt3, "/client/bot/open") || strings.Contains(receipt3, "ou_alpha_1") || strings.Contains(receipt3, "ou_alpha_2") {
		t.Fatalf("credential add receipt leaked DM link or old owner:\n%s", receipt3)
	}

	// 3. Omitting --project inside beta's exact work_dir unambiguously appends to beta.
	t.Chdir(dirB)
	depsBeta := feishuSetupDeps{
		tools: newReadyFakeLarkCLI(),
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{
				AppID:       "cli_beta_feishu2",
				AppSecret:   "sec_beta_2",
				OwnerOpenID: "ou_beta_2",
				Platform:    "feishu",
			}, nil
		},
		botInfo: func(_, _, _ string, _ bool) setupBot {
			return setupBot{openID: "ou_bot_beta2", name: "Beta Feishu 2"}
		},
		start: func(string, feishuSetupTarget) error { starts++; return nil },
	}
	out.Reset()
	if err := executeFeishuSetup(nil, feishuSetupModeAdd, &out, strings.NewReader(""), depsBeta); err != nil {
		t.Fatalf("feishu add in beta dir failed: %v", err)
	}
	if !strings.Contains(out.String(), "cc-connect-next feishu setup --project beta --platform-index 2") {
		t.Fatalf("beta add receipt missing slot #2 verify command:\n%s", out.String())
	}

	// Verify final config state in full.
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load final config failed: %v", err)
	}
	if len(cfg.Projects) != 2 {
		t.Fatalf("projects count = %d, want 2", len(cfg.Projects))
	}

	alpha := cfg.Projects[0]
	if alpha.Name != "alpha" || alpha.Agent.Options["work_dir"] != dirA || alpha.Agent.Options["mode"] != "suggest" {
		t.Fatalf("alpha agent settings altered: %+v", alpha.Agent)
	}
	if alpha.Display.ReplyFooter == nil || *alpha.Display.ReplyFooter != false {
		t.Fatalf("alpha display settings altered: %+v", alpha.Display)
	}
	if len(alpha.Platforms) != 3 {
		t.Fatalf("alpha platforms count = %d, want 3 (each add appends exactly once)", len(alpha.Platforms))
	}
	if alpha.Platforms[0].Type != "feishu" || alpha.Platforms[0].Options["app_id"] != "cli_alpha_feishu1" || alpha.Platforms[0].Options["allow_from"] != "ou_alpha_1" || alpha.Platforms[0].Options["group_reply_all"] != false {
		t.Fatalf("alpha bot #1 altered: %+v", alpha.Platforms[0])
	}
	if alpha.Platforms[1].Type != "lark" || alpha.Platforms[1].Options["app_id"] != "cli_alpha_lark2" || alpha.Platforms[1].Options["allow_from"] != "ou_alpha_2" {
		t.Fatalf("alpha bot #2 mismatch: %+v", alpha.Platforms[1])
	}
	if alpha.Platforms[2].Type != "feishu" || alpha.Platforms[2].Options["app_id"] != "cli_alpha_feishu3" || alpha.Platforms[2].Options["allow_from"] != config.PlaceholderFeishuAllowFrom {
		t.Fatalf("alpha bot #3 mismatch: %+v", alpha.Platforms[2])
	}
	if core.AllowList(alpha.Platforms[2].Options["allow_from"].(string), "ou_alpha_1") ||
		core.AllowList(alpha.Platforms[2].Options["allow_from"].(string), "ou_alpha_2") {
		t.Fatal("fail-closed bot #3 must reject existing owners from other bots")
	}

	beta := cfg.Projects[1]
	if beta.Name != "beta" || beta.Agent.Options["work_dir"] != dirB || beta.Agent.Options["mode"] != "yolo" || len(beta.Platforms) != 2 {
		t.Fatalf("beta mismatch: %+v", beta)
	}
	if beta.Platforms[0].Type != "lark" || beta.Platforms[0].Options["app_id"] != "cli_beta_lark1" || beta.Platforms[0].Options["allow_from"] != "ou_beta_1" {
		t.Fatalf("beta bot #1 altered: %+v", beta.Platforms[0])
	}
	if beta.Platforms[1].Type != "feishu" || beta.Platforms[1].Options["app_id"] != "cli_beta_feishu2" || beta.Platforms[1].Options["allow_from"] != "ou_beta_2" {
		t.Fatalf("beta bot #2 mismatch: %+v", beta.Platforms[1])
	}

	// Verify daemon, lock, and session files were never touched.
	if starts != 0 {
		t.Fatalf("feishu add must never auto-start/restart daemon, starts=%d", starts)
	}
	if raw, err := os.ReadFile(lockPath); err != nil || string(raw) != "7777" {
		t.Fatalf("daemon lock modified: %q err=%v", string(raw), err)
	}
	if meta, err := daemon.LoadMeta(); err != nil || meta.InstalledAt != "2026-12-29T00:00:00Z" {
		t.Fatalf("daemon meta modified: %+v err=%v", meta, err)
	}
	if raw, err := os.ReadFile(sessionFile); err != nil || string(raw) != `{"sessions":["s1"]}` {
		t.Fatalf("session file modified: %q err=%v", string(raw), err)
	}
}

func TestFeishuAdd_FailsClosedWithoutVerifiedOwnerAndNeverInheritsOldUsers(t *testing.T) {
	for _, tc := range []struct {
		name        string
		ownerOpenID string
		botOpenID   string
		soleVisible string
		wantAllow   string
	}{
		{
			name:        "missing scanner open_id",
			ownerOpenID: "",
			botOpenID:   "ou_bot_2",
			wantAllow:   config.PlaceholderFeishuAllowFrom,
		},
		{
			name:        "bot lookup unavailable cannot verify owner",
			ownerOpenID: "ou_unverified",
			botOpenID:   "",
			wantAllow:   config.PlaceholderFeishuAllowFrom,
		},
		{
			name:        "spoofed bot-as-owner rejected",
			ownerOpenID: "ou_bot_2",
			botOpenID:   "ou_bot_2",
			wantAllow:   config.PlaceholderFeishuAllowFrom,
		},
		{
			name:        "verified owner stays owner-only and never widens to wildcard",
			ownerOpenID: "ou_verified_2",
			botOpenID:   "ou_bot_2",
			soleVisible: "ou_verified_2",
			wantAllow:   "ou_verified_2",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, dir := firstSetupTestDir(t)
			initial := `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_first"
app_secret = "sec_first"
allow_from = "ou_first_owner"
`
			writeConfiguredProjectFixture(t, path, initial)

			deps := feishuSetupDeps{
				tools: newReadyFakeLarkCLI(),
				register: func(registrationFlowOptions) (*registrationFlowResult, error) {
					return &registrationFlowResult{
						AppID:       "cli_second",
						AppSecret:   "sec_second",
						OwnerOpenID: tc.ownerOpenID,
						Platform:    "feishu",
					}, nil
				},
				botInfo: func(_, _, _ string, checkVis bool) setupBot {
					if checkVis {
						t.Fatal("add must never run app-visibility widening")
					}
					return setupBot{openID: tc.botOpenID, name: "Second Bot", soleVisibleUser: tc.soleVisible}
				},
			}

			var out bytes.Buffer
			if err := executeFeishuSetup([]string{"--project", "alpha"}, feishuSetupModeAdd, &out, strings.NewReader(""), deps); err != nil {
				t.Fatalf("feishu add failed: %v", err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Projects[0].Platforms[0].Options["allow_from"]; got != "ou_first_owner" {
				t.Fatalf("existing bot #1 allow_from changed to %v", got)
			}
			got2, _ := cfg.Projects[0].Platforms[1].Options["allow_from"].(string)
			if got2 != tc.wantAllow {
				t.Fatalf("new bot allow_from = %q, want %q", got2, tc.wantAllow)
			}
			if core.AllowList(got2, "ou_first_owner") {
				t.Fatalf("new bot inherited first bot's user ou_first_owner (allow_from=%q)", got2)
			}
			if strings.Contains(out.String(), "/client/bot/open") {
				t.Fatalf("add receipt must not expose premature DM link:\n%s", out.String())
			}
		})
	}
}

func TestFeishuAdd_RejectsInvalidTargetsConflictsDuplicatesAndFailuresLosslessly(t *testing.T) {
	t.Run("missing config file is never created", func(t *testing.T) {
		path, _ := firstSetupTestDir(t)
		scans := 0
		deps := feishuSetupDeps{
			tools: newReadyFakeLarkCLI(),
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				scans++
				return &registrationFlowResult{AppID: "cli_x", AppSecret: "sec_x", Platform: "feishu"}, nil
			},
		}
		var out bytes.Buffer
		if err := executeFeishuSetup([]string{"--project", "alpha"}, feishuSetupModeAdd, &out, strings.NewReader(""), deps); err == nil {
			t.Fatal("expected error when config does not exist")
		}
		if scans != 0 {
			t.Fatalf("scans = %d, want 0", scans)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("feishu add created config file unexpectedly: %v", err)
		}
	})

	t.Run("untouched starter config rejected without mutation", func(t *testing.T) {
		path, _ := firstSetupTestDir(t)
		if err := bootstrapConfig(path); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := executeFeishuSetup([]string{"--project", config.StarterProjectName}, feishuSetupModeAdd, &out, strings.NewReader(""), feishuSetupDeps{}); err == nil {
			t.Fatal("expected error on untouched starter config")
		}
		assertFileUnchanged(t, path, before)
	})

	t.Run("wrong project, ambiguous target, conflicting flags, duplicate app, and external failures leave config byte-identical", func(t *testing.T) {
		path, dirA := firstSetupTestDir(t)
		dirB := filepath.Join(filepath.Dir(dirA), "beta-dir")
		otherDir := filepath.Join(filepath.Dir(dirA), "unrelated-dir")
		for _, d := range []string{dirB, otherDir} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}

		twoProjects := `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dirA + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_alpha"
app_secret = "sec_alpha"
allow_from = "ou_alpha"

[[projects]]
name = "beta"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dirB + `"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "cli_beta"
app_secret = "sec_beta"
allow_from = "ou_beta"

[[projects]]
name = "legacy"
[projects.agent]
type = "claudecode"
[projects.agent.options]
work_dir = "` + otherDir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_legacy"
app_secret = "sec_legacy"
allow_from = "ou_legacy"
`
		before := writeConfiguredProjectFixture(t, path, twoProjects)

		scans, validates := 0, 0
		noCallDeps := feishuSetupDeps{
			tools: newReadyFakeLarkCLI(),
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				scans++
				return &registrationFlowResult{AppID: "cli_unused", AppSecret: "sec", Platform: "feishu"}, nil
			},
			validateApp: func(_, _, _ string) (string, error) {
				validates++
				return "feishu", nil
			},
		}

		// Pre-checkable rejections (zero external calls).
		preCheckCases := []struct {
			name string
			cwd  string
			args []string
			want string
		}{
			{"nonexistent project", dirA, []string{"--project", "missing"}, "not found"},
			{"platform-index 0 rejected", dirA, []string{"--project", "alpha", "--platform-index", "0"}, "--platform-index"},
			{"platform-index 1 rejected", dirA, []string{"--project", "alpha", "--platform-index", "1"}, "--platform-index"},
			{"platform-index 2 rejected", dirA, []string{"--project", "alpha", "--platform-index", "2"}, "--platform-index"},
			{"set-allow-from-empty rejected", dirA, []string{"--project", "alpha", "--set-allow-from-empty"}, "--set-allow-from-empty"},
			{"qr-image with --app rejected", dirA, []string{"--project", "alpha", "--app", "cli_new:sec_new", "--qr-image", "qr.png"}, "--qr-image"},
			{"duplicate app via --app rejected before validateApp", dirA, []string{"--project", "alpha", "--app", "cli_alpha:sec_other"}, "already binds"},
			{"unsupported agent rejected before QR", dirA, []string{"--project", "legacy"}, "unsupported agent"},
			{"ambiguous omitted project from unrelated dir", t.TempDir(), nil, "--project"},
			{"conflicting recommended flags", dirA, []string{"--project", "alpha", "--recommended", "--no-recommended"}, "cannot be combined"},
			{"conflicting lark-cli flags", dirA, []string{"--project", "alpha", "--lark-cli", "--no-lark-cli"}, "cannot be combined"},
			{"mixed app and app-id flags", dirA, []string{"--project", "alpha", "--app", "cli_a:sec_a", "--app-id", "cli_a", "--app-secret", "sec_a"}, "not both"},
		}
		for _, tc := range preCheckCases {
			t.Run(tc.name, func(t *testing.T) {
				t.Chdir(tc.cwd)
				var out bytes.Buffer
				err := executeFeishuSetup(tc.args, feishuSetupModeAdd, &out, strings.NewReader(""), noCallDeps)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err = %v, want substring %q", err, tc.want)
				}
				assertFileUnchanged(t, path, before)
			})
		}
		if scans != 0 || validates != 0 {
			t.Fatalf("pre-checkable failures ran external calls: scans=%d validates=%d", scans, validates)
		}

		// Duplicate app returned by QR scan -> rejected at config write time without changing config.
		t.Run("duplicate app returned by QR scan rejected losslessly", func(t *testing.T) {
			t.Chdir(dirA)
			var out bytes.Buffer
			err := executeFeishuSetup([]string{"--project", "alpha"}, feishuSetupModeAdd, &out, strings.NewReader(""), feishuSetupDeps{
				tools: newReadyFakeLarkCLI(),
				register: func(registrationFlowOptions) (*registrationFlowResult, error) {
					return &registrationFlowResult{AppID: "cli_alpha", AppSecret: "sec_dup", OwnerOpenID: "ou_x", Platform: "feishu"}, nil
				},
				botInfo: func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot_dup"} },
			})
			if err == nil || !strings.Contains(err.Error(), "already binds") {
				t.Fatalf("expected duplicate app error, got: %v", err)
			}
			assertFileUnchanged(t, path, before)
		})

		// QR onboarding failure -> lossless + helpful tip pointing to `feishu add --project alpha --app`.
		t.Run("QR onboarding failure leaves config unchanged", func(t *testing.T) {
			t.Chdir(dirA)
			var out bytes.Buffer
			err := executeFeishuSetup([]string{"--project", "alpha"}, feishuSetupModeAdd, &out, strings.NewReader(""), feishuSetupDeps{
				tools: newReadyFakeLarkCLI(),
				register: func(registrationFlowOptions) (*registrationFlowResult, error) {
					return nil, errors.New("timed out")
				},
			})
			if err == nil || !strings.Contains(err.Error(), "feishu add --project alpha --app") {
				t.Fatalf("unexpected QR error: %v", err)
			}
			assertFileUnchanged(t, path, before)
		})

		// Credential validation failure -> lossless.
		t.Run("validateApp failure leaves config unchanged", func(t *testing.T) {
			t.Chdir(dirA)
			var out bytes.Buffer
			err := executeFeishuSetup([]string{"--project", "alpha", "--app", "cli_bad:sec_bad"}, feishuSetupModeAdd, &out, strings.NewReader(""), feishuSetupDeps{
				tools: newReadyFakeLarkCLI(),
				validateApp: func(_, _, _ string) (string, error) {
					return "", errors.New("invalid secret")
				},
			})
			if err == nil || !strings.Contains(err.Error(), "validation failed") {
				t.Fatalf("unexpected validateApp error: %v", err)
			}
			assertFileUnchanged(t, path, before)
		})
	})

	t.Run("sole project from another directory requires explicit --project", func(t *testing.T) {
		path, dirA := firstSetupTestDir(t)
		sole := `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dirA + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_alpha"
app_secret = "sec_alpha"
allow_from = "ou_alpha"
`
		before := writeConfiguredProjectFixture(t, path, sole)
		t.Chdir(t.TempDir())
		var out bytes.Buffer
		err := executeFeishuSetup(nil, feishuSetupModeAdd, &out, strings.NewReader(""), feishuSetupDeps{})
		if err == nil || !strings.Contains(err.Error(), "--project alpha") {
			t.Fatalf("expected explicit --project alpha requirement, got: %v", err)
		}
		assertFileUnchanged(t, path, before)
	})

	t.Run("two projects sharing same work_dir is ambiguous without --project", func(t *testing.T) {
		path, sharedDir := firstSetupTestDir(t)
		shared := `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + sharedDir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_alpha"
app_secret = "sec_alpha"
allow_from = "ou_alpha"

[[projects]]
name = "alpha-clone"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + sharedDir + `"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "cli_clone"
app_secret = "sec_clone"
allow_from = "ou_clone"
`
		before := writeConfiguredProjectFixture(t, path, shared)
		var out bytes.Buffer
		err := executeFeishuSetup(nil, feishuSetupModeAdd, &out, strings.NewReader(""), feishuSetupDeps{})
		if err == nil || !strings.Contains(err.Error(), "multiple projects use this directory") {
			t.Fatalf("expected shared-dir ambiguity error, got: %v", err)
		}
		assertFileUnchanged(t, path, before)
	})

	t.Run("project with unconfigured starter placeholder rejected before QR", func(t *testing.T) {
		path, dir := firstSetupTestDir(t)
		unfinished := `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "your-feishu-app-id"
app_secret = "your-feishu-app-secret"
`
		before := writeConfiguredProjectFixture(t, path, unfinished)
		var out bytes.Buffer
		err := executeFeishuSetup([]string{"--project", "alpha"}, feishuSetupModeAdd, &out, strings.NewReader(""), feishuSetupDeps{})
		if err == nil || !strings.Contains(err.Error(), "starter placeholders") {
			t.Fatalf("expected starter placeholder rejection, got: %v", err)
		}
		assertFileUnchanged(t, path, before)
	})

	t.Run("TOCTOU race: concurrent deletion of target project during QR scan never recreates project", func(t *testing.T) {
		path, dir := firstSetupTestDir(t)
		initial := `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_alpha"
app_secret = "sec_alpha"
allow_from = "ou_alpha"

[[projects]]
name = "beta"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "cli_beta"
app_secret = "sec_beta"
allow_from = "ou_beta"
`
		writeConfiguredProjectFixture(t, path, initial)

		onlyBeta := `[[projects]]
name = "beta"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "cli_beta"
app_secret = "sec_beta"
allow_from = "ou_beta"
`
		var out bytes.Buffer
		err := executeFeishuSetup([]string{"--project", "alpha"}, feishuSetupModeAdd, &out, strings.NewReader(""), feishuSetupDeps{
			tools: newReadyFakeLarkCLI(),
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				if err := os.WriteFile(path, []byte(onlyBeta), 0o600); err != nil {
					t.Fatal(err)
				}
				return &registrationFlowResult{AppID: "cli_late", AppSecret: "sec_late", OwnerOpenID: "ou_late", Platform: "feishu"}, nil
			},
			botInfo: func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot_late"} },
		})
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected not found error after concurrent deletion, got: %v", err)
		}
		assertFileUnchanged(t, path, []byte(onlyBeta))
	})
}

func TestFeishuAdd_RecommendedAndMultiBotBindTargetExactSlot(t *testing.T) {
	path, dir := firstSetupTestDir(t)
	initial := `[[projects]]
name = "alpha"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "` + dir + `"
mode = "suggest"

[projects.display]
reply_footer = false

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_first"
app_secret = "sec_first"
allow_from = "ou_first"
group_reply_all = true
`
	writeConfiguredProjectFixture(t, path, initial)

	// 1. `feishu add --recommended` applies recommended settings to the NEW slot #2 without modifying slot #1 or explicit display settings.
	proc := newReadyFakeLarkCLI()
	var out bytes.Buffer
	err := executeFeishuSetup([]string{"--project", "alpha", "--recommended"}, feishuSetupModeAdd, &out, strings.NewReader(""), feishuSetupDeps{
		tools: proc,
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{AppID: "cli_second", AppSecret: "sec_second", OwnerOpenID: "ou_second", Platform: "lark"}, nil
		},
		botInfo: func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot_2", name: "Bot Two"} },
	})
	if err != nil {
		t.Fatalf("feishu add --recommended failed: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	proj := cfg.Projects[0]
	if proj.Display.ReplyFooter == nil || *proj.Display.ReplyFooter != false {
		t.Fatalf("explicit display.reply_footer was overwritten: %+v", proj.Display)
	}
	if proj.Platforms[0].Options["group_reply_all"] != true || proj.Platforms[0].Options["done_emoji"] != nil || proj.Platforms[0].Options["allow_from"] != "ou_first" {
		t.Fatalf("slot #1 was modified by --recommended on add: %+v", proj.Platforms[0].Options)
	}
	if proj.Platforms[1].Options["done_emoji"] != "Done" || proj.Platforms[1].Options["group_reply_all"] != false || proj.Platforms[1].Options["allow_from"] != "ou_second" {
		t.Fatalf("slot #2 did not receive recommended profile cleanly: %+v", proj.Platforms[1].Options)
	}

	previous := proj.FeishuToolProfileForApp("cli_second")
	if previous == "" {
		t.Fatal("new slot has no verified bot profile")
	}

	// 2. Explicit `feishu bind --platform-index 2` replaces slot #2 only and prints slot #2 verify command.
	out.Reset()
	err = executeFeishuSetup([]string{"--project", "alpha", "--platform-index", "2", "--app", "cli_second_rot:sec_rot", "--no-recommended"}, feishuSetupModeBind, &out, strings.NewReader(""), feishuSetupDeps{
		tools:       proc,
		validateApp: func(_, _, _ string) (string, error) { return "lark", nil },
		botInfo:     func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot_rot", name: "Bot Two Rotated"} },
	})
	if err != nil {
		t.Fatalf("feishu bind --platform-index 2 failed: %v", err)
	}
	cfg, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Projects[0].Platforms[0].Options["app_id"] != "cli_first" || cfg.Projects[0].Platforms[1].Options["app_id"] != "cli_second_rot" {
		t.Fatalf("unexpected platforms after slot #2 bind: %+v", cfg.Projects[0].Platforms)
	}
	replacement := cfg.Projects[0].FeishuToolProfileForApp("cli_second_rot")
	if replacement == "" || replacement == previous || cfg.Projects[0].FeishuToolProfileForApp("cli_second") != "" {
		t.Fatal("explicit rebind reused the old app's profile")
	}
	if !strings.Contains(out.String(), "cc-connect-next feishu setup --project alpha --platform-index 2") {
		t.Fatalf("rebind receipt for slot #2 should include --platform-index 2:\n%s", out.String())
	}
}

// Exercise the CLI, the persisted TOML and the per-bot runtime together. A
// failed profile check happens after saving the QR registration; fixing the
// tools must not repeat registration or change the first bot's permissions.
func TestFeishuAdd_RequiredSkillsAndSlotScopedRepair(t *testing.T) {
	path, dir := firstSetupTestDir(t)
	before := writeConfiguredProjectFixture(t, path, `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "`+dir+`"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_first"
app_secret = "fixture_first"
allow_from = "ou_first"
lark_cli_profile = "pinned-first"
`)
	proc := newReadyFakeLarkCLI(
		larkCLIProfile{Name: "personal", AppID: "cli_personal", Active: true, Effective: true},
		larkCLIProfile{Name: "pinned-first", AppID: "cli_first"},
	)
	scans := 0
	deps := feishuSetupDeps{
		tools: proc,
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			scans++
			return &registrationFlowResult{AppID: "cli_second", AppSecret: "fixture_second", OwnerOpenID: "ou_second", Platform: "lark"}, nil
		},
		botInfo: func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot_second"} },
	}
	var out bytes.Buffer
	appendBot := func() error {
		out.Reset()
		return executeFeishuSetup([]string{"--config", path, "--project", "alpha"}, feishuSetupModeAdd, &out, strings.NewReader(""), deps)
	}
	proc.outdated = true
	if err := appendBot(); err == nil || !strings.Contains(err.Error(), "lark-cli") || scans != 0 {
		t.Fatalf("incompatible CLI must stop before QR: scans=%d err=%v", scans, err)
	}
	assertFileUnchanged(t, path, before)
	proc.outdated = false
	proc.whoamiIdentity = "user"
	err := appendBot()
	if err == nil || !strings.Contains(err.Error(), "no need to scan again") || !strings.Contains(err.Error(), "--platform-index 2") || scans != 1 {
		t.Fatalf("expected a repair instruction for the saved second bot, scans=%d err=%v", scans, err)
	}
	readProject := func() config.ProjectConfig {
		t.Helper()
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		p := cfg.Projects[0]
		if len(p.Platforms) != 2 || p.FeishuToolProfileForApp("cli_first") != "pinned-first" || p.Platforms[0].Options["allow_from"] != "ou_first" || p.Platforms[1].Options["allow_from"] != "ou_second" || p.Platforms[1].Type != "lark" {
			t.Fatal("appending or repairing the second bot changed the binding or access scope")
		}
		return p
	}
	if readProject().FeishuToolProfileForApp("cli_second") != "" {
		t.Fatal("unverified profile was persisted")
	}
	proc.whoamiIdentity = "bot"
	if code := runLarkCLICommand([]string{"setup", "--config", path, "--project", "alpha", "--platform-index", "2"}, &out, &out, proc); code != 0 {
		t.Fatalf("repair exit %d: %s", code, out.String())
	}
	proj := readProject()
	second := proj.FeishuToolProfileForApp("cli_second")
	if second == "" || second == "pinned-first" || second == "personal" || scans != 1 || len(proc.profiles) != 3 || !proc.profiles[0].Active {
		t.Fatalf("repair did not reuse the correct profile: %q, scans=%d", second, scans)
	}
	rt := newProjectLarkCLIRuntime(proj, proc)
	for _, tc := range []struct{ brand, app, profile string }{{"feishu", "cli_first", "pinned-first"}, {"lark", "cli_second", second}} {
		spec := rt.ResolvePlatformTools(t.Context(), &boundTestPlatform{name: tc.brand, bindingID: tc.app})
		if !slices.Contains(spec.Env, "LARKSUITE_CLI_PROFILE="+tc.profile) || !strings.Contains(spec.PromptBrief, "lark-cli skills read") {
			t.Fatalf("wrong profile or missing Skills brief for %s", tc.app)
		}
		for _, tool := range spec.Tools {
			if strings.Contains(tool.Availability.Reason, tc.profile) || strings.Contains(tool.Availability.Reason, tc.app) {
				t.Fatal("public capability reason contains private binding details")
			}
		}
	}
}
