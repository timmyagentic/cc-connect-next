package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigureFeishuProject_FirstRunDefaultsAndFailClosedOwner(t *testing.T) {
	prev := ConfigPath
	t.Cleanup(func() { ConfigPath = prev })

	t.Run("fresh empty config writes clean defaults with verified owner and no mentions or yolo injection", func(t *testing.T) {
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
		if proj.Agent.Options["mode"] != nil {
			t.Fatalf("must not force agent mode override, got %v", proj.Agent.Options["mode"])
		}
		opts := proj.Platforms[0].Options
		if opts["allow_from"] != "ou_owner_1" {
			t.Fatalf("allow_from = %v, want ou_owner_1", opts["allow_from"])
		}
		if opts["allow_chat"] != nil {
			t.Fatalf("must not default allow_chat to mentions, got %v", opts["allow_chat"])
		}
		if opts["group_context"] != nil {
			t.Fatalf("must not enable group_context by default, got %v", opts["group_context"])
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
