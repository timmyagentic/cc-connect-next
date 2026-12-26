//go:build !no_feishu

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
	"github.com/timmyagentic/cc-connect-next/daemon"
)

func firstSetupTestDir(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, "shop-web")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	dir, _ = os.Getwd()
	prev := config.ConfigPath
	t.Cleanup(func() { config.ConfigPath = prev })
	config.ConfigPath = filepath.Join(home, ".cc-connect-next", "config.toml")
	return config.ConfigPath, dir
}

func TestFeishuSetup_FirstRunAndRetryPrintBotLinkAndManualStartWithoutAutoDaemon(t *testing.T) {
	for _, tc := range []struct {
		name           string
		seedStarter    bool
		ownerOpenID    string
		wantAllowFrom  string
		wantManualBind bool
	}{
		{
			name:          "empty home with verified owner",
			seedStarter:   false,
			ownerOpenID:   "ou_owner",
			wantAllowFrom: "ou_owner",
		},
		{
			name:          "untouched starter replaced cleanly with verified owner",
			seedStarter:   true,
			ownerOpenID:   "ou_owner",
			wantAllowFrom: "ou_owner",
		},
		{
			name:           "unverified bot open_id falls back to fail-closed placeholder with manual binding guidance",
			seedStarter:    false,
			ownerOpenID:    "ou_bot", // same as bot open_id -> untrusted
			wantAllowFrom:  config.PlaceholderFeishuAllowFrom,
			wantManualBind: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, dir := firstSetupTestDir(t)
			// An unrelated project-local config.toml must never receive bot credentials.
			localCfg := filepath.Join(dir, "config.toml")
			if err := os.WriteFile(localCfg, []byte("title = 'local website'\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.seedStarter {
				if err := bootstrapConfig(path); err != nil {
					t.Fatal(err)
				}
			}

			scans := 0
			deps := feishuSetupDeps{
				register: func(registrationFlowOptions) (*registrationFlowResult, error) {
					scans++
					return &registrationFlowResult{
						AppID:       "cli_shop",
						AppSecret:   "sec_shop",
						OwnerOpenID: tc.ownerOpenID,
						Platform:    "feishu",
					}, nil
				},
				botInfo: func(_, _, _ string) setupBot {
					return setupBot{openID: "ou_bot", name: "Shop Bot"}
				},
				interactive: func() bool { return false },
			}

			var firstOut bytes.Buffer
			if err := executeFeishuSetup(nil, feishuSetupModeAuto, &firstOut, strings.NewReader(""), deps); err != nil {
				t.Fatalf("first setup failed: %v", err)
			}
			if scans != 1 {
				t.Fatalf("scans = %d, want 1", scans)
			}
			// Verify local project config.toml was never touched.
			if raw, _ := os.ReadFile(localCfg); string(raw) != "title = 'local website'\n" {
				t.Fatal("unrelated local config.toml was modified")
			}
			// Verify no background daemon metadata was auto-installed.
			if _, err := daemon.LoadMeta(); err == nil {
				t.Fatal("feishu setup must not auto-install a background daemon")
			}

			outStr := firstOut.String()
			for _, want := range []string{
				"Shop Bot",
				"https://applink.feishu.cn/client/bot/open?appId=cli_shop",
				"cc-connect-next --config",
				"cc-connect-next daemon install --config",
			} {
				if !strings.Contains(outStr, want) {
					t.Fatalf("missing %q in setup output:\n%s", want, outStr)
				}
			}
			if strings.Contains(outStr, "后台已连接") || strings.Contains(outStr, "Connected in the background") {
				t.Fatalf("must not claim background service is connected:\n%s", outStr)
			}
			if tc.wantManualBind {
				if !strings.Contains(outStr, "allow_from") {
					t.Fatalf("expected manual allow_from binding guidance:\n%s", outStr)
				}
				if core.AllowList(config.PlaceholderFeishuAllowFrom, "ou_anyone") {
					t.Fatal("fail-closed allow_from placeholder must never permit any user")
				}
			}

			cfg, err := config.Load(path)
			if err != nil {
				t.Fatalf("Load config failed: %v", err)
			}
			if len(cfg.Projects) != 1 || cfg.Projects[0].Name != "shop-web" {
				t.Fatalf("unexpected projects: %+v", cfg.Projects)
			}
			opts := cfg.Projects[0].Platforms[0].Options
			if opts["allow_from"] != tc.wantAllowFrom {
				t.Fatalf("allow_from = %v, want %q", opts["allow_from"], tc.wantAllowFrom)
			}
			if opts["allow_chat"] != nil || opts["group_context"] != nil {
				t.Fatalf("unexpected group options: %+v", opts)
			}

			// Re-running setup on an already-configured project is read-only and still prints the bot link & steps.
			beforeRetry, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var retryOut bytes.Buffer
			if err := executeFeishuSetup(nil, feishuSetupModeAuto, &retryOut, strings.NewReader(""), deps); err != nil {
				t.Fatalf("retry setup failed: %v", err)
			}
			if scans != 1 {
				t.Fatalf("retry must not re-run QR registration, got scans=%d", scans)
			}
			afterRetry, _ := os.ReadFile(path)
			if !bytes.Equal(beforeRetry, afterRetry) {
				t.Fatal("retry modified already-configured config.toml")
			}
			if !strings.Contains(retryOut.String(), "https://applink.feishu.cn/client/bot/open?appId=cli_shop") {
				t.Fatalf("retry must still print bot link:\n%s", retryOut.String())
			}
		})
	}
}

func TestFeishuBind_RebindNeverClaimsRunningServiceReadyOrMutatesDaemon(t *testing.T) {
	path, dir := firstSetupTestDir(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	initial := `[[projects]]
name = "shop"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_botA"
app_secret = "sec_a"
allow_from = "ou_old_owner"
`
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	// Simulate an already-running daemon for bot A via lock file + daemon.Meta.
	lockPath := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".lock")
	if err := os.WriteFile(lockPath, []byte("4242"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := daemon.SaveMeta(&daemon.Meta{
		ConfigPath:  path,
		WorkDir:     filepath.Dir(path),
		InstalledAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	deps := feishuSetupDeps{
		validateApp: func(appID, appSecret, platformType string) (string, error) {
			return "feishu", nil
		},
		botInfo: func(appID, _, _ string) setupBot {
			return setupBot{openID: "ou_bot_b", name: "Bot B"}
		},
		interactive: func() bool { return false },
	}

	// Ordinary `feishu setup --app <different>` must refuse to silently replace bot A.
	var blocked bytes.Buffer
	if err := executeFeishuSetup([]string{"--app", "cli_botB:sec_b"}, feishuSetupModeAuto, &blocked, strings.NewReader(""), deps); err == nil {
		t.Fatal("ordinary feishu setup must refuse replacing an already-configured bot")
	}

	// Explicit `feishu bind` replaces bot A with bot B, leaves running daemon untouched, and tells user to restart manually.
	var out bytes.Buffer
	if err := executeFeishuSetup([]string{"--app", "cli_botB:sec_b"}, feishuSetupModeBind, &out, strings.NewReader(""), deps); err != nil {
		t.Fatalf("explicit feishu bind failed: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Projects[0].Platforms[0].Options["app_id"]; got != "cli_botB" {
		t.Fatalf("app_id = %v, want cli_botB", got)
	}
	if lockData, err := os.ReadFile(lockPath); err != nil || string(lockData) != "4242" {
		t.Fatalf("running process lock was touched: data=%q err=%v", string(lockData), err)
	}
	if meta, err := daemon.LoadMeta(); err != nil || meta.InstalledAt != "2026-01-01T00:00:00Z" {
		t.Fatalf("existing daemon metadata was mutated: %+v err=%v", meta, err)
	}
	outStr := out.String()
	if !strings.Contains(outStr, "https://applink.feishu.cn/client/bot/open?appId=cli_botB") ||
		!strings.Contains(outStr, "cc-connect-next daemon restart") {
		t.Fatalf("expected bot B link and manual restart instruction:\n%s", outStr)
	}
	if strings.Contains(outStr, "后台已连接") || strings.Contains(outStr, "Connected in the background") {
		t.Fatalf("must never report running service ready after rebind:\n%s", outStr)
	}
}

func TestFeishuSetup_GroupOnlyWithoutVerifiedOwnerRejected(t *testing.T) {
	path, dir := firstSetupTestDir(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	initial := `[[projects]]
name = "group-only"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "your-feishu-app-id"
app_secret = "your-feishu-app-secret"
group_only = true
`
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	deps := feishuSetupDeps{
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{AppID: "cli_grp", AppSecret: "sec_grp", Platform: "feishu"}, nil
		},
		botInfo:     func(_, _, _ string) setupBot { return setupBot{openID: "ou_bot", name: "GrpBot"} },
		interactive: func() bool { return false },
	}
	var out bytes.Buffer
	if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err == nil {
		t.Fatal("expected group_only=true without verified owner to fail before saving")
	}
	after, _ := os.ReadFile(path)
	if string(after) != initial {
		t.Fatal("config must remain untouched when group_only setup is rejected")
	}
}

func TestFeishuSetup_MultiPlatformTargetsExplicitPlatformIndex(t *testing.T) {
	path, dir := firstSetupTestDir(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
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
allow_from = "ou_first_owner"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "your-feishu-app-id"
app_secret = "your-feishu-app-secret"
`
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	deps := feishuSetupDeps{
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{
				AppID:       "cli_second",
				AppSecret:   "sec_second",
				OwnerOpenID: "ou_second_owner",
				Platform:    "lark",
			}, nil
		},
		botInfo:     func(_, _, _ string) setupBot { return setupBot{openID: "ou_lark_bot", name: "Lark Two"} },
		interactive: func() bool { return false },
	}

	var out bytes.Buffer
	if err := executeFeishuSetup([]string{"--project", "multi", "--platform-index", "2"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil {
		t.Fatalf("setup for --platform-index 2 failed: %v", err)
	}
	if !strings.Contains(out.String(), "https://applink.larksuite.com/client/bot/open?appId=cli_second") {
		t.Fatalf("expected second platform Lark link, got:\n%s", out.String())
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Projects[0].Platforms[0].Options["app_id"] != "cli_first" ||
		cfg.Projects[0].Platforms[0].Options["allow_from"] != "ou_first_owner" {
		t.Fatalf("platform #1 was unexpectedly modified: %+v", cfg.Projects[0].Platforms[0].Options)
	}
	if cfg.Projects[0].Platforms[1].Options["app_id"] != "cli_second" ||
		cfg.Projects[0].Platforms[1].Options["allow_from"] != "ou_second_owner" {
		t.Fatalf("platform #2 was not updated accurately: %+v", cfg.Projects[0].Platforms[1].Options)
	}

	// Subsequent read-only `feishu setup --platform-index 2` prints platform #2's link, not platform #1's.
	var secondView bytes.Buffer
	if err := executeFeishuSetup([]string{"--project", "multi", "--platform-index", "2"}, feishuSetupModeAuto, &secondView, strings.NewReader(""), deps); err != nil {
		t.Fatalf("read-only setup --platform-index 2 failed: %v", err)
	}
	if !strings.Contains(secondView.String(), "cli_second") || strings.Contains(secondView.String(), "cli_first") {
		t.Fatalf("expected only second platform in output:\n%s", secondView.String())
	}
}
