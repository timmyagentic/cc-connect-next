//go:build !no_feishu

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/daemon"
)

func firstSetupTestDir(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LANG", "zh_CN.UTF-8")
	dir := filepath.Join(home, "shop-web")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	dir, _ = os.Getwd()
	prev := config.ConfigPath
	t.Cleanup(func() { config.ConfigPath = prev })
	config.ConfigPath = filepath.Join(home, ".codex-on-lark", "config.toml")
	return config.ConfigPath, dir
}

func TestFeishuSetup_FirstQRStartsOnceAfterBindingAndRetryIsReadOnly(t *testing.T) {
	for _, tc := range []struct {
		name           string
		seedStarter    bool
		ownerOpenID    string
		wantAllowFrom  string
		wantUnverified bool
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
			name:           "missing scanner stays closed without guessing",
			wantAllowFrom:  config.PlaceholderFeishuAllowFrom,
			wantUnverified: true,
		},
		{
			name:           "unverified owner stays closed without starting",
			seedStarter:    false,
			ownerOpenID:    "ou_bot", // same as bot open_id -> untrusted
			wantAllowFrom:  config.PlaceholderFeishuAllowFrom,
			wantUnverified: true,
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

			scans, starts := 0, 0
			deps := feishuSetupDeps{
				checkCodex: func(workDir string, privacy bool) error {
					if workDir != dir || !privacy || scans != 0 {
						t.Fatal("Codex check must precede registration in the project directory")
					}
					return nil
				},
				start: func(file string, target feishuSetupTarget) error {
					starts++
					if file != path || target.project != "shop-web" || target.platform != "feishu" || target.appID != "cli_shop" {
						t.Fatal("service started for the wrong binding")
					}
					if _, err := config.Load(file); err != nil {
						t.Fatal(err)
					}
					return nil
				},
				register: func(registrationFlowOptions) (*registrationFlowResult, error) {
					scans++
					return &registrationFlowResult{
						AppID:       "cli_shop",
						AppSecret:   "sec_shop",
						OwnerOpenID: tc.ownerOpenID,
						Platform:    "feishu",
					}, nil
				},
				botInfo: func(_, _, _ string, _ bool) setupBot {
					return setupBot{openID: "ou_bot", name: "Shop Bot"}
				},
				interactive: func() bool { return tc.seedStarter },
			}

			var firstOut bytes.Buffer
			err := executeFeishuSetup([]string{"--no-lark-cli"}, feishuSetupModeAuto, &firstOut, strings.NewReader(""), deps)
			if (err != nil) != tc.wantUnverified {
				t.Fatalf("unexpected setup result: %v", err)
			}
			if scans != 1 {
				t.Fatalf("scans = %d, want 1", scans)
			}
			// Verify local project config.toml was never touched.
			if raw, _ := os.ReadFile(localCfg); string(raw) != "title = 'local website'\n" {
				t.Fatal("unrelated local config.toml was modified")
			}
			outStr := firstOut.String()
			if strings.Contains(outStr, "是否套用以上推荐配置") || !strings.Contains(outStr, "Full Access") || strings.Contains(outStr, "daemon install") {
				t.Fatal("first use should not require setup decisions")
			}
			if tc.wantUnverified {
				if starts != 0 || strings.Contains(outStr, "/client/bot/open") || core.AllowList(config.PlaceholderFeishuAllowFrom, "ou_anyone") {
					t.Fatal("unverified owner must not start or offer a live chat")
				}
			} else if starts != 1 || !strings.Contains(outStr, "Shop Bot") || !strings.Contains(outStr, "https://applink.feishu.cn/client/bot/open?appId=cli_shop") {
				t.Fatalf("expected a ready link after service startup: %s", outStr)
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
			if opts["allow_chat"] != nil || opts["group_context"] != true || opts["group_reply_all"] != false {
				t.Fatalf("unexpected group options: %+v", opts)
			}

			// Completed and unverified-owner setups stay read-only on retry.
			priorStarts := starts
			beforeRetry, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var retryOut bytes.Buffer
			if err := executeFeishuSetup(nil, feishuSetupModeAuto, &retryOut, strings.NewReader(""), deps); (err != nil) != tc.wantUnverified {
				t.Fatalf("unexpected retry result: %v", err)
			}
			if scans != 1 || starts != priorStarts {
				t.Fatalf("retry must not re-run QR registration, got scans=%d", scans)
			}
			afterRetry, _ := os.ReadFile(path)
			if !bytes.Equal(beforeRetry, afterRetry) {
				t.Fatal("retry modified already-configured config.toml")
			}
			if strings.Contains(retryOut.String(), "/client/bot/open") {
				t.Fatalf("unverified read-only retry must not expose a live DM link:\n%s", retryOut.String())
			}
			if !tc.wantUnverified && !strings.Contains(retryOut.String(), "cli_shop") {
				t.Fatalf("read-only retry should retain saved bot identity:\n%s", retryOut.String())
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
		botInfo: func(appID, _, _ string, _ bool) setupBot {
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
	if !strings.Contains(outStr, "cli_botB") ||
		!strings.Contains(outStr, "codex-on-lark daemon restart") {
		t.Fatalf("expected bot B identity and manual restart instruction:\n%s", outStr)
	}
	if strings.Contains(outStr, "/client/bot/open") || strings.Contains(outStr, "后台已连接") || strings.Contains(outStr, "Connected in the background") {
		t.Fatalf("must never report running service ready or offer a DM link after unverified rebind:\n%s", outStr)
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
		botInfo:     func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot", name: "GrpBot"} },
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
		botInfo:     func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_lark_bot", name: "Lark Two"} },
		interactive: func() bool { return false },
	}

	var out bytes.Buffer
	if err := executeFeishuSetup([]string{"--project", "multi", "--platform-index", "2"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil {
		t.Fatalf("setup for --platform-index 2 failed: %v", err)
	}
	if !strings.Contains(out.String(), "cli_second") || !strings.Contains(out.String(), "Platform: lark") || strings.Contains(out.String(), "/client/bot/open") {
		t.Fatalf("expected saved Lark platform #2 receipt without premature DM link, got:\n%s", out.String())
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

func TestFeishuSetup_SecondProjectUsesOwnCodexDefaultsWithoutBlockingExistingProject(t *testing.T) {
	path, dirB := firstSetupTestDir(t)
	dirA := filepath.Join(filepath.Dir(dirB), "existing-custom")
	if err := os.Mkdir(dirA, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	existing := `[[projects]]
name = "proj-a"
[projects.agent]
type = "claudecode"
[projects.agent.options]
work_dir = "` + dirA + `"
mode = "plan"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_projA"
app_secret = "sec_projA"
allow_from = "ou_owner_a"
`
	if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	deps := feishuSetupDeps{
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			// Simulate unverified owner on the newly added second project.
			return &registrationFlowResult{
				AppID:     "cli_projB",
				AppSecret: "sec_projB",
				Platform:  "feishu",
			}, nil
		},
		botInfo:     func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot_b", name: "Bot B"} },
		interactive: func() bool { return false },
	}

	var out bytes.Buffer
	if err := executeFeishuSetup([]string{"--project", "proj-b"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil {
		t.Fatalf("adding proj-b failed: %v", err)
	}
	if strings.Contains(out.String(), "后台已连接") || strings.Contains(out.String(), "Connected in the background") {
		t.Fatalf("must not claim unbound bot is connected:\n%s", out.String())
	}
	if !strings.Contains(out.String(), config.PlaceholderFeishuAllowFrom) {
		t.Fatalf("expected output to warn about fail-closed placeholder:\n%s", out.String())
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(cfg.Projects) != 2 {
		t.Fatalf("projects count = %d, want 2", len(cfg.Projects))
	}
	// Existing proj-a must remain untouched with its original claudecode + plan settings.
	projA := cfg.Projects[0]
	if projA.Name != "proj-a" || projA.Agent.Type != "claudecode" || projA.Agent.Options["mode"] != "plan" || projA.Platforms[0].Options["allow_from"] != "ou_owner_a" {
		t.Fatalf("existing proj-a was altered: %+v", projA)
	}
	// Newly added proj-b must use default StarterAgentType (codex) and must NOT inherit proj-a's claudecode/plan.
	projB := cfg.Projects[1]
	if projB.Name != "proj-b" || projB.Agent.Type != config.StarterAgentType || projB.Agent.Options["mode"] != "yolo" || projB.Agent.Options["work_dir"] != dirB {
		t.Fatalf("proj-b inherited old project agent/mode or lost work_dir: %+v", projB)
	}
	allowB, _ := projB.Platforms[0].Options["allow_from"].(string)
	if allowB != config.PlaceholderFeishuAllowFrom {
		t.Fatalf("proj-b allow_from = %q, want %q", allowB, config.PlaceholderFeishuAllowFrom)
	}
	// Whole-instance startup preflight must NOT refuse to start proj-a just because proj-b's owner is unbound.
	if refusal := starterPlaceholderRefusal(path, config.FindStarterPlaceholders(cfg)); refusal != "" {
		t.Fatalf("unbound proj-b must not block whole-instance startup for proj-a: %s", refusal)
	}
	// proj-b stays fail-closed for all real users, while proj-a still allows its owner.
	if core.AllowList(allowB, "ou_owner_a") || core.AllowList(allowB, "ou_anyone") {
		t.Fatal("unbound proj-b must reject all real users")
	}
	if !core.AllowList(projA.Platforms[0].Options["allow_from"].(string), "ou_owner_a") {
		t.Fatal("existing proj-a must keep allowing its owner")
	}
}

func TestFeishuSetup_SameAppIDOnConfiguredProjectIsReadOnlyAndPreservesLegacyAllowFrom(t *testing.T) {
	newLegacyConfig := func(t *testing.T) (string, string) {
		t.Helper()
		path, dir := firstSetupTestDir(t)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		// Legacy config intentionally omits allow_from.
		raw := `[[projects]]
name = "legacy"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_original"
app_secret = "fixture"
`
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		return path, raw
	}

	newFailDeps := func(t *testing.T) feishuSetupDeps {
		t.Helper()
		return feishuSetupDeps{
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				t.Fatal("unexpected QR registration on already-configured project")
				return nil, nil
			},
			validateApp: func(appID, appSecret, platformType string) (string, error) {
				t.Fatalf("unexpected validateApp call for %s on read-only setup", appID)
				return "feishu", nil
			},
			botInfo: func(_, _, _ string, _ bool) setupBot {
				t.Fatal("unexpected botInfo call on read-only setup")
				return setupBot{}
			},
			interactive: func() bool { return false },
		}
	}

	for _, tc := range []struct {
		name     string
		args     []string
		wantHint bool
	}{
		{name: "no credentials", args: nil},
		{name: "same app via --app", args: []string{"--app", "cli_original:fixture"}, wantHint: true},
		{name: "same app via --app-id and --app-secret", args: []string{"--app-id", "cli_original", "--app-secret", "rotated-secret"}, wantHint: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, initial := newLegacyConfig(t)
			var out bytes.Buffer
			if err := executeFeishuSetup(tc.args, feishuSetupModeAuto, &out, strings.NewReader(""), newFailDeps(t)); err != nil {
				t.Fatalf("expected read-only setup to succeed, got: %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != initial {
				t.Fatalf("read-only setup mutated config bytes:\n--- got ---\n%s\n--- want ---\n%s", string(after), initial)
			}
			if !strings.Contains(out.String(), "cli_original") || strings.Contains(out.String(), "/client/bot/open") {
				t.Fatalf("expected saved bot identity without unverified DM link in read-only receipt:\n%s", out.String())
			}
			if tc.wantHint && !strings.Contains(out.String(), "feishu bind") {
				t.Fatalf("expected hint to use feishu bind for updating credentials:\n%s", out.String())
			}
		})
	}

	t.Run("different app_id is still rejected", func(t *testing.T) {
		path, initial := newLegacyConfig(t)
		var out bytes.Buffer
		if err := executeFeishuSetup([]string{"--app", "cli_different:other"}, feishuSetupModeAuto, &out, strings.NewReader(""), newFailDeps(t)); err == nil {
			t.Fatal("expected different app_id to be rejected by ordinary feishu setup")
		}
		after, _ := os.ReadFile(path)
		if string(after) != initial {
			t.Fatal("rejected setup must not modify config")
		}
	})

	t.Run("same app with --recommended preserves legacy allow_from and credentials", func(t *testing.T) {
		path, _ := newLegacyConfig(t)
		var out bytes.Buffer
		if err := executeFeishuSetup([]string{"--app", "cli_original:rotated", "--recommended"}, feishuSetupModeAuto, &out, strings.NewReader(""), newFailDeps(t)); err != nil {
			t.Fatalf("setup --app same --recommended failed: %v", err)
		}
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		opts := cfg.Projects[0].Platforms[0].Options
		if opts["app_id"] != "cli_original" || opts["app_secret"] != "fixture" {
			t.Fatalf("credentials were modified: %+v", opts)
		}
		if _, hasAllowFrom := opts["allow_from"]; hasAllowFrom {
			t.Fatalf("legacy omitted allow_from must not be overwritten, got %v", opts["allow_from"])
		}
		if opts["done_emoji"] == nil {
			t.Fatalf("expected --recommended profile settings to be applied: %+v", opts)
		}
	})

	t.Run("explicit feishu bind still updates secret", func(t *testing.T) {
		path, _ := newLegacyConfig(t)
		var out bytes.Buffer
		deps := feishuSetupDeps{
			validateApp: func(appID, appSecret, platformType string) (string, error) { return "feishu", nil },
			botInfo:     func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot", name: "Legacy Bot"} },
			interactive: func() bool { return false },
		}
		if err := executeFeishuSetup([]string{"--app", "cli_original:rotated-secret"}, feishuSetupModeBind, &out, strings.NewReader(""), deps); err != nil {
			t.Fatalf("explicit feishu bind failed: %v", err)
		}
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Projects[0].Platforms[0].Options["app_secret"]; got != "rotated-secret" {
			t.Fatalf("explicit bind did not update app_secret: got %v", got)
		}
	})
}

func TestFirstQRDoesNotPromiseChatBeforeReady(t *testing.T) {
	path, _ := firstSetupTestDir(t)
	var out bytes.Buffer
	failed := errors.New("not ready")
	deps := feishuSetupDeps{
		checkCodex: func(string, bool) error { return failed },
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{AppID: "cli_demo", AppSecret: "fixture", Platform: "lark", OwnerOpenID: "ou_user"}, nil
		},
		botInfo: func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot"} },
		start:   func(string, feishuSetupTarget) error { return failed },
	}
	run := func() {
		err := executeFeishuSetup([]string{"--no-lark-cli"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
		if !errors.Is(err, failed) || strings.Contains(out.String(), "/client/bot/open") {
			t.Fatalf("unexpected receipt %q, error %v", out.String(), err)
		}
	}
	run()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("signed-out Codex must stop before registration")
	}
	deps.checkCodex = func(string, bool) error { return nil }
	run()
	if _, err := config.Load(path); err != nil {
		t.Fatalf("service failure lost the binding: %v", err)
	}
}

func TestFeishuSetup_ReportsReceiptWriteFailureWithoutRebinding(t *testing.T) {
	path, _ := firstSetupTestDir(t)
	scans := 0
	deps := feishuSetupDeps{
		checkCodex: func(string, bool) error { return nil },
		start:      func(string, feishuSetupTarget) error { return nil },
		botInfo:    func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot"} },
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			scans++
			return &registrationFlowResult{AppID: "cli_shop", AppSecret: "fixture", OwnerOpenID: "ou_owner", Platform: "feishu"}, nil
		},
	}
	reader, out := io.Pipe()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"first setup", "retry"} {
		err := executeFeishuSetup([]string{"--no-lark-cli"}, feishuSetupModeAuto, out, strings.NewReader(""), deps)
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("%s: expected receipt error, got %v", step, err)
		}
		if _, err := config.Load(path); err != nil || scans != 1 {
			t.Fatalf("%s: losing output must preserve the saved binding, scans=%d, err=%v", step, scans, err)
		}
	}
}

func TestFeishuSetup_ProjectLarkCLI(t *testing.T) {
	for _, tc := range []string{"reuse", "unavailable", "skipped"} {
		t.Run(tc, func(t *testing.T) {
			path, _ := firstSetupTestDir(t)
			writeMigrationFixture(t, path, `[[projects]]
name = "existing"
[projects.agent]
type = "codex"
[projects.agent.options]
env.LARKSUITE_CLI_PROFILE = "personal"
append_system_prompt = "Keep this."
`)
			proc := &fakeLarkCLIProcess{
				lookPaths: []string{"lark-cli"}, lookErrs: []error{nil},
				results: []fakeLarkCLIResult{
					{stdout: `[{"name":"personal","appId":"cli_personal","active":true},{"name":"project","appId":"cli_alpha","user":"Test","tokenStatus":"valid"}]`},
					{stdout: `{"profile":"project","appId":"cli_alpha","identity":"bot","available":true,"defaultAs":"user"}`},
				},
			}
			args := []string{"--project", "alpha"}
			switch tc {
			case "skipped":
				args = append(args, "--no-lark-cli")
			case "unavailable":
				proc.results[1].err = errors.New("fixture-secret")
			}
			t.Setenv("LANG", "en_US.UTF-8")
			deps := feishuSetupDeps{
				tools:       proc,
				interactive: func() bool { return true },
				register: func(registrationFlowOptions) (*registrationFlowResult, error) {
					return &registrationFlowResult{AppID: "cli_alpha", AppSecret: "fixture-secret", OwnerOpenID: "ou_owner", Platform: "feishu"}, nil
				},
				botInfo: func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot"} },
			}
			var out bytes.Buffer
			if err := executeFeishuSetup(args, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), "是否现在安装") || strings.Contains(out.String(), "fixture-secret") {
				t.Fatal("unexpected prompt or secret in receipt")
			}
			if strings.Contains(out.String(), "lark-cli is unavailable") != (tc == "unavailable") {
				t.Fatal("tool warning must appear only when preparation fails")
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			old := buildAgentOptions(cfg.DataDir, cfg.Projects[0])
			if old["append_system_prompt"] != "Keep this." || old["env"].(map[string]any)["LARKSUITE_CLI_PROFILE"] != "personal" {
				t.Fatal("existing options changed")
			}
			opts := buildAgentOptions(cfg.DataDir, cfg.Projects[1])
			if tc == "skipped" {
				if len(proc.calls) != 0 || opts["env"] != nil {
					t.Fatal("explicit opt-out ignored")
				}
				return
			}
			if len(proc.calls) != 2 || strings.Join(proc.calls[0].args, " ") != "profile list" || strings.Join(proc.calls[1].args, " ") != "--profile project whoami --as bot" {
				t.Fatal("reuse should only list profiles and verify the selected bot")
			}
			if tc == "unavailable" {
				if opts["env"] != nil || opts["append_system_prompt"] != nil {
					t.Fatal("attached an unverified profile")
				}
			} else if opts["env"].(map[string]any)["LARKSUITE_CLI_PROFILE"] != "project" || !strings.Contains(opts["append_system_prompt"].(string), "--as bot") {
				t.Fatal("verified profile missing on the new project")
			}
			if tc == "reuse" {
				t.Run("rebind drops previous bot profile", func(t *testing.T) {
					deps.validateApp = func(_, _, _ string) (string, error) { return "feishu", nil }
					args := []string{"--project", "alpha", "--app", "cli_new:fixture", "--no-lark-cli", "--no-recommended"}
					if err := executeFeishuSetup(args, feishuSetupModeBind, &out, strings.NewReader(""), deps); err != nil {
						t.Fatal(err)
					}
					rebound, err := config.Load(path)
					if err != nil {
						t.Fatal(err)
					}
					agent := buildAgentOptions(rebound.DataDir, rebound.Projects[1])
					if rebound.Projects[1].Platforms[0].Options["app_id"] != "cli_new" || agent["env"] != nil || agent["append_system_prompt"] != nil {
						t.Fatal("new bot inherited the previous bot's automatic tool identity or instructions")
					}
					if len(proc.calls) != 2 {
						t.Fatal("rebinding with --no-lark-cli must not run tools")
					}
				})
			}
		})
	}
}

func TestFeishuSetup_ResumeInterruptedFirstQR(t *testing.T) {
	path, _ := firstSetupTestDir(t)
	// The second invocation must use the saved binding without registering again.
	checks, scans, starts := 0, 0, 0
	deps := feishuSetupDeps{
		checkCodex: func(string, bool) error {
			checks++
			return nil
		},
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			scans++
			return &registrationFlowResult{AppID: "cli_demo", AppSecret: "fixture", Platform: "lark", OwnerOpenID: "ou_owner"}, nil
		},
		botInfo: func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot"} },
		start: func(file string, target feishuSetupTarget) error {
			starts++
			if file != path || target.project != "shop-web" || target.platform != "lark" || target.appID != "cli_demo" {
				t.Fatal("wrong binding on retry")
			}
			if starts == 1 {
				return errors.New("interrupted")
			}
			return nil
		},
	}
	var out bytes.Buffer
	run := func() error {
		out.Reset()
		return executeFeishuSetup([]string{"--no-lark-cli"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
	}
	if run() == nil || starts != 1 || strings.Contains(out.String(), "/client/bot/open") {
		t.Fatal("expected an interrupted first start without a link")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A stale marker must not start a different bot with the same config path.
	changed := bytes.Replace(before, []byte("cli_demo"), []byte("cli_other"), 1)
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil || starts != 1 || strings.Contains(out.String(), "后台已连接") {
		t.Fatal("retried an unrelated binding")
	}
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil || starts != 2 || !strings.Contains(out.String(), "https://applink.larksuite.com/client/bot/open?appId=cli_demo") || strings.Contains(out.String(), "daemon install") {
		t.Fatalf("retry did not finish startup: starts=%d err=%v receipt=%s", starts, err, &out)
	}
	if err := run(); err != nil || scans != 1 || starts != 2 || checks != 2 {
		t.Fatalf("expected one scan and two checked starts: scans=%d starts=%d checks=%d err=%v", scans, starts, checks, err)
	}
	if strings.Contains(out.String(), "already connected") || strings.Contains(out.String(), "daemon install") {
		t.Fatal("a saved config alone cannot prove readiness or authorize reinstallation")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("config changed on retry")
	}
}

func TestRenamePreservesPendingFeishuSetupScope(t *testing.T) {
	current, dir := firstSetupTestDir(t)
	old := filepath.Join(os.Getenv("HOME"), ".cc-connect-next", "config.toml")
	if err := os.MkdirAll(filepath.Dir(old), 0700); err != nil {
		t.Fatal(err)
	}
	target := feishuSetupTarget{project: "demo", workDir: dir, agent: config.StarterAgentType, platform: "feishu", appID: "cli_demo", allowFrom: "ou_owner"}
	target.markPendingStart(old)
	if target.hasPendingStart(current) {
		t.Fatal("independent paths must not share pending setup")
	}
	if err := prepareUpgrade([]string{"feishu", "setup"}); err != nil {
		t.Fatal(err)
	}
	path, err := feishuConfigPath("")
	if err != nil || !target.hasPendingStart(path) {
		t.Fatalf("lost pending setup after upgrade: %s, %v", path, err)
	}
	changed := target
	changed.allowFrom = "*"
	if changed.hasPendingStart(path) || target.hasPendingStart(filepath.Join(filepath.Dir(path), "other.toml")) {
		t.Fatal("pending setup leaked to another sender scope or config")
	}
	target.clearPendingStart(path)
	if target.hasPendingStart(old) {
		t.Fatal("completed setup still pending under legacy path")
	}
}
