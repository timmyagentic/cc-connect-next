package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConfigureFeishuProject_FirstRunDefaultsAndFailClosedOwner(t *testing.T) {
	prev := ConfigPath
	t.Cleanup(func() { ConfigPath = prev })

	t.Run("fresh Codex project uses starter defaults with verified owner", func(t *testing.T) {
		home := t.TempDir()
		workDir := filepath.Join(home, "shop-web")
		if err := os.Mkdir(workDir, 0o700); err != nil {
			t.Fatal(err)
		}
		ConfigPath = filepath.Join(home, ".cc-connect-next", "config.toml")

		res, err := ConfigureFeishuProject(
			EnsureProjectWithFeishuOptions{
				ProjectName:  "shop-web",
				PlatformType: "feishu",
				CreateOnly:   true,
				WorkDir:      workDir,
			},
			FeishuCredentialUpdateOptions{
				ProjectName:     "shop-web",
				PlatformType:    "feishu",
				AppID:           "cli_shop",
				AppSecret:       "sec_shop",
				OwnerOpenID:     "ou_owner_1",
				WorkDir:         workDir,
				ProtectExisting: true,
				FailClosedOwner: true,
			},
		)
		if err != nil {
			t.Fatalf("ConfigureFeishuProject failed: %v", err)
		}
		if res.AllowFrom != "ou_owner_1" {
			t.Fatalf("AllowFrom = %q, want %q", res.AllowFrom, "ou_owner_1")
		}

		cfg, err := Load(ConfigPath)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if len(cfg.Projects) != 1 || cfg.Projects[0].Name != "shop-web" {
			t.Fatalf("unexpected projects: %+v", cfg.Projects)
		}
		if len(FindStarterPlaceholders(cfg)) != 0 {
			t.Fatalf("expected no remaining placeholders, got %+v", FindStarterPlaceholders(cfg))
		}
		proj := cfg.Projects[0]
		if proj.Agent.Options["work_dir"] != workDir {
			t.Fatalf("work_dir = %v, want %q", proj.Agent.Options["work_dir"], workDir)
		}
		if proj.Agent.Options["mode"] != "yolo" || proj.Agent.Options["backend"] != "app_server" || proj.Agent.Options["app_server_url"] != "stdio" {
			t.Fatal("missing Codex Full Access or app-server defaults")
		}
		opts := proj.Platforms[0].Options
		if opts["allow_from"] != "ou_owner_1" {
			t.Fatalf("allow_from = %v, want ou_owner_1", opts["allow_from"])
		}
		if opts["allow_chat"] != nil {
			t.Fatalf("must not default allow_chat to mentions, got %v", opts["allow_chat"])
		}
		if opts["group_context"] != true || opts["group_reply_all"] != false {
			t.Fatal("expected group context with mentions only")
		}
	})

	t.Run("unverified owner writes fail-closed placeholder without blocking global startup preflight", func(t *testing.T) {
		home := t.TempDir()
		workDir := filepath.Join(home, "shop-web")
		if err := os.Mkdir(workDir, 0o700); err != nil {
			t.Fatal(err)
		}
		ConfigPath = filepath.Join(home, ".cc-connect-next", "config.toml")

		res, err := ConfigureFeishuProject(
			EnsureProjectWithFeishuOptions{
				ProjectName:  "shop-web",
				PlatformType: "feishu",
				CreateOnly:   true,
				WorkDir:      workDir,
				AgentType:    StarterAgentType,
			},
			FeishuCredentialUpdateOptions{
				ProjectName:     "shop-web",
				PlatformType:    "feishu",
				AppID:           "cli_shop",
				AppSecret:       "sec_shop",
				OwnerOpenID:     "", // unverified
				WorkDir:         workDir,
				ProtectExisting: true,
				FailClosedOwner: true,
			},
		)
		if err != nil {
			t.Fatalf("ConfigureFeishuProject failed: %v", err)
		}
		if res.AllowFrom != PlaceholderFeishuAllowFrom || IsFeishuOwner(res.AllowFrom) {
			t.Fatalf("AllowFrom = %q, want fail-closed sentinel %q", res.AllowFrom, PlaceholderFeishuAllowFrom)
		}

		cfg, err := Load(ConfigPath)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if placeholders := FindStarterPlaceholders(cfg); len(placeholders) != 0 {
			t.Fatalf("unverified allow_from sentinel must not trigger global startup refusal for other projects, got %+v", placeholders)
		}
	})
}

func TestSaveFeishuCredentials_GroupOnlyRequiresExplicitOwner(t *testing.T) {
	prev := ConfigPath
	t.Cleanup(func() { ConfigPath = prev })
	ConfigPath = filepath.Join(t.TempDir(), "config.toml")

	initial := `[[projects]]
name = "group-proj"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "/tmp/group-proj"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "your-feishu-app-id"
app_secret = "your-feishu-app-secret"
group_only = true
`
	if err := os.WriteFile(ConfigPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := SaveFeishuPlatformCredentials(FeishuCredentialUpdateOptions{
		ProjectName:     "group-proj",
		AppID:           "cli_group",
		AppSecret:       "sec_group",
		FailClosedOwner: true,
	}); err == nil {
		t.Fatal("expected group_only=true without verified owner to be rejected before saving")
	}
	after, err := os.ReadFile(ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != initial || strings.Contains(string(after), PlaceholderFeishuAllowFrom) {
		t.Fatalf("config must remain untouched after rejecting contradictory group_only setup:\n%s", string(after))
	}

	// Verified owner with group_only=true succeeds cleanly.
	res, err := SaveFeishuPlatformCredentials(FeishuCredentialUpdateOptions{
		ProjectName:     "group-proj",
		AppID:           "cli_group",
		AppSecret:       "sec_group",
		OwnerOpenID:     "ou_verified",
		FailClosedOwner: true,
	})
	if err != nil {
		t.Fatalf("expected verified owner with group_only=true to succeed: %v", err)
	}
	if res.AllowFrom != "ou_verified" {
		t.Fatalf("AllowFrom = %q, want ou_verified", res.AllowFrom)
	}
}

func TestCodexFeishuNewProjectDefaultsMatchStarter(t *testing.T) {
	starter, err := Load(writeConfigForTest(t, StarterConfigTOML()))
	if err != nil {
		t.Fatal(err)
	}
	want := starter.Projects[0]
	for _, entry := range []string{"setup", "web-qr", "web-manual"} {
		t.Run(entry, func(t *testing.T) {
			writeTestConfig(t, "")
			const dir = "/tmp/my project"
			var err error
			if entry == "web-manual" {
				err = AddPlatformToProject("demo", PlatformConfig{
					Type: "lark", Options: map[string]any{"allow_from": "ou_owner", "app_id": "cli_demo", "app_secret": "test"},
				}, dir, "codex")
			} else {
				_, err = ConfigureFeishuProject(EnsureProjectWithFeishuOptions{
					ProjectName: "demo", PlatformType: "lark", AgentType: "codex", WorkDir: dir, CreateOnly: entry == "setup",
				}, FeishuCredentialUpdateOptions{
					ProjectName: "demo", PlatformType: "lark", AppID: "cli_demo", AppSecret: "test",
					OwnerOpenID: "ou_owner", FailClosedOwner: true,
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			got := cfg.Projects[0]
			if got.Agent.Options["work_dir"] != dir || got.Platforms[0].Options["allow_from"] != "ou_owner" || cfg.ResolveBusyMessageMode(&got) != BusyMessageModeSteer {
				t.Fatal("project binding or steering differs")
			}
			got.Agent.Options["work_dir"] = PlaceholderWorkDir
			if !reflect.DeepEqual(got.Agent.Options, want.Agent.Options) || !reflect.DeepEqual(got.Display, want.Display) || !reflect.DeepEqual(got.References, want.References) {
				t.Fatal("agent or presentation differs from starter")
			}
			for key, v := range want.Platforms[0].Options {
				if key != "app_id" && key != "app_secret" && !reflect.DeepEqual(got.Platforms[0].Options[key], v) {
					t.Errorf("%s differs from starter", key)
				}
			}
		})
	}
}

func TestFeishuProfilePreservesExplicitSettings(t *testing.T) {
	writeTestConfig(t, `[display]
reply_footer = false
[[projects]]
name = "old"
[projects.agent]
type = "codex"
[projects.agent.options]
mode = "suggest"
[projects.display]
tool_messages = true
[projects.references]
normalize_agents = []
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
group_context = false
group_reply_all = true
`)
	if _, err := ApplyRecommendedFeishuProfile(RecommendedFeishuProfileOptions{ProjectName: "old"}); err != nil {
		t.Fatal(err)
	}
	cfg := readTestConfig(t)
	p := cfg.Projects[0]
	opts := p.Platforms[0].Options
	if p.Agent.Options["mode"] != "suggest" || p.Display.ReplyFooter != nil || !*p.Display.ToolMessages || len(p.References.NormalizeAgents) != 0 ||
		opts["group_context"] != false || opts["group_reply_all"] != true || opts["done_emoji"] != "Done" {
		t.Fatal("explicit settings lost or missing defaults not filled")
	}
}

func TestFeishuToolProfileFollowsOnlyTheVerifiedBinding(t *testing.T) {
	prev := ConfigPath
	t.Cleanup(func() { ConfigPath = prev })
	ConfigPath = filepath.Join(t.TempDir(), "config.toml")
	credentials := FeishuCredentialUpdateOptions{ProjectName: "shop", PlatformType: "feishu", AppID: "cli_first", AppSecret: "fixture"}
	if _, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{
		ProjectName: "shop", WorkDir: t.TempDir(), CreateOnly: true,
	}, credentials); err != nil {
		t.Fatal(err)
	}
	if err := SaveFeishuToolProfile("shop", "cli_first", "shop-tools"); err != nil {
		t.Fatal(err)
	}
	load := func() *Config {
		t.Helper()
		cfg, err := Load(ConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := load()
	if got := cfg.Projects[0].FeishuToolProfile(); got != "shop-tools" {
		t.Fatalf("verified profile = %q", got)
	}
	cfg.Projects[0].Platforms[0].Options["app_id"] = "cli_edited"
	if cfg.Projects[0].FeishuToolProfile() != "" {
		t.Fatal("editing app_id must invalidate the old profile at startup")
	}
	credentials.AppSecret = "rotated"
	if _, err := SaveFeishuPlatformCredentials(credentials); err != nil {
		t.Fatal(err)
	}
	cfg = load()
	if cfg.Projects[0].FeishuToolProfile() != "shop-tools" {
		t.Fatal("same-app credential rotation lost the profile")
	}
	cfg.Projects[0].Agent.Options["env"] = map[string]any{"LARKSUITE_CLI_PROFILE": "manual", "OTHER": "keep"}
	cfg.Projects[0].Agent.Options["append_system_prompt"] = "Keep my instructions."
	if cfg.Projects[0].FeishuToolProfile() != "" {
		t.Fatal("manual settings must take precedence")
	}
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	credentials.AppID = "cli_second"
	if _, err := SaveFeishuPlatformCredentials(credentials); err != nil {
		t.Fatal(err)
	}
	if err := SaveFeishuToolProfile("shop", "cli_first", "late-result"); err == nil {
		t.Fatal("accepted a delayed result after the bot changed")
	}
	p := load().Projects[0]
	if p.LarkCLIAppID != "" || p.LarkCLIProfile != "" || p.FeishuToolProfile() != "" {
		t.Fatal("the rebind must remove the managed tool binding")
	}
	env, _ := p.Agent.Options["env"].(map[string]any)
	if env["LARKSUITE_CLI_PROFILE"] != "manual" || env["OTHER"] != "keep" || p.Agent.Options["append_system_prompt"] != "Keep my instructions." {
		t.Fatal("rebind changed user settings")
	}
}

func TestFeishuToolProfileRejectsIncompleteConfig(t *testing.T) {
	for _, pair := range [][2]string{{"cli_test", ""}, {"", "shop"}, {"cli_test", "a\nb"}} {
		cfg := &Config{Projects: []ProjectConfig{{Name: "shop", Agent: AgentConfig{Type: StarterAgentType}, LarkCLIAppID: pair[0], LarkCLIProfile: pair[1]}}}
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "lark_cli") {
			t.Fatalf("incomplete tool binding: %v", err)
		}
	}
}
