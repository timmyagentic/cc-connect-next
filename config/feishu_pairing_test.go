package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPairingExpiryAndScope(t *testing.T) {
	pending, code := newFeishuPairing("one", "app", "test")
	if code == "" || activeFeishuCode(pending, "one", "app", "test") != code || strings.Contains(pending, code) {
		t.Fatal("challenge was not recoverable or stored in plaintext")
	}
	if activeFeishuCode(pending, "two", "app", "test") == code || activeFeishuCode(pending, "one", "other", "test") == code || activeFeishuCode(pending, "one", "app", "changed") == code {
		t.Fatal("challenge crossed a bot or project boundary")
	}
	for _, v := range []string{"pair", "pair:v2:1:expired", "pair:v2:bad:broken", "ou_bound"} {
		if activeFeishuCode(v, "one", "app", "test") != "" {
			t.Fatal("inactive pairing accepted")
		}
	}
}

func TestValidate_RejectsSharedAppIDWithAllowChatMentions(t *testing.T) {
	t.Run("shared app_id with both allow_chat=mentions rejected", func(t *testing.T) {
		cfg := &Config{
			Projects: []ProjectConfig{
				{Name: "a", Agent: AgentConfig{Type: "codex"}, Platforms: []PlatformConfig{{Type: "feishu", Options: map[string]any{"app_id": "cli_shared", "app_secret": "s", "allow_from": "ou_a", "allow_chat": "mentions"}}}},
				{Name: "b", Agent: AgentConfig{Type: "codex"}, Platforms: []PlatformConfig{{Type: "feishu", Options: map[string]any{"app_id": "cli_shared", "app_secret": "s", "allow_from": "ou_b", "allow_chat": "mentions"}}}},
			},
		}
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected Validate to reject shared app_id with allow_chat=mentions")
		}
	})

	t.Run("shared app_id with one allow_chat=mentions and one explicit allow_chat rejected", func(t *testing.T) {
		cfg := &Config{
			Projects: []ProjectConfig{
				{Name: "a", Agent: AgentConfig{Type: "codex"}, Platforms: []PlatformConfig{{Type: "feishu", Options: map[string]any{"app_id": "cli_shared", "app_secret": "s", "allow_from": "ou_a", "allow_chat": "mentions"}}}},
				{Name: "b", Agent: AgentConfig{Type: "codex"}, Platforms: []PlatformConfig{{Type: "feishu", Options: map[string]any{"app_id": "cli_shared", "app_secret": "s", "allow_from": "ou_b", "allow_chat": "oc_team_b"}}}},
			},
		}
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected Validate to reject mixed shared app_id with allow_chat=mentions")
		}
	})

	t.Run("shared app_id with explicit routing and no mentions stays valid", func(t *testing.T) {
		cfg := &Config{
			Projects: []ProjectConfig{
				{Name: "a", Agent: AgentConfig{Type: "codex"}, Platforms: []PlatformConfig{{Type: "feishu", Options: map[string]any{"app_id": "cli_shared", "app_secret": "s", "allow_from": "ou_a", "allow_chat": "oc_team_a"}}}},
				{Name: "b", Agent: AgentConfig{Type: "codex"}, Platforms: []PlatformConfig{{Type: "feishu", Options: map[string]any{"app_id": "cli_shared", "app_secret": "s", "allow_from": "ou_b", "allow_chat": "oc_team_b"}}}},
			},
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("expected explicit shared routing to remain valid, got: %v", err)
		}
	})

	t.Run("same app_id on different domains stays valid", func(t *testing.T) {
		cfg := &Config{
			Projects: []ProjectConfig{
				{Name: "a", Agent: AgentConfig{Type: "codex"}, Platforms: []PlatformConfig{{Type: "feishu", Options: map[string]any{"app_id": "cli_shared", "app_secret": "s", "allow_from": "ou_a", "allow_chat": "mentions"}}}},
				{Name: "b", Agent: AgentConfig{Type: "codex"}, Platforms: []PlatformConfig{{Type: "lark", Options: map[string]any{"app_id": "cli_shared", "app_secret": "s", "allow_from": "ou_b", "allow_chat": "mentions"}}}},
			},
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("expected distinct domains to remain valid, got: %v", err)
		}
	})
}

func TestSaveFeishuCredentials_RejectsSharedAppIDWithMentions(t *testing.T) {
	prev := ConfigPath
	t.Cleanup(func() { ConfigPath = prev })
	ConfigPath = filepath.Join(t.TempDir(), "config.toml")

	initial := `[[projects]]
name = "proj-a"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "/tmp/a"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_shared"
app_secret = "sec-a"
allow_from = "ou_alice"
allow_chat = "mentions"
`
	if err := os.WriteFile(ConfigPath, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}

	_, err := ConfigureFeishuProject(
		EnsureProjectWithFeishuOptions{ProjectName: "proj-b", PlatformType: "feishu", AgentType: "codex", WorkDir: "/tmp/b", CreateOnly: true},
		FeishuCredentialUpdateOptions{ProjectName: "proj-b", PlatformType: "feishu", AppID: "cli_shared", AppSecret: "sec-b", OwnerOpenID: "ou_bob", PairOwner: true},
	)
	if err == nil {
		t.Fatal("expected ConfigureFeishuProject to reject binding a shared app_id with allow_chat=mentions")
	}
	after, err := os.ReadFile(ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != initial {
		t.Fatal("config must remain untouched when shared app_id binding is rejected")
	}
}

func TestSaveFeishuCredentials_RejectsGroupOnlyWithPendingPairing(t *testing.T) {
	prev := ConfigPath
	t.Cleanup(func() { ConfigPath = prev })
	ConfigPath = filepath.Join(t.TempDir(), "config.toml")

	initial := `[[projects]]
name = "group-proj"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "/tmp/g"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "your-feishu-app-id"
app_secret = "your-feishu-app-secret"
group_only = true
`
	if err := os.WriteFile(ConfigPath, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := SaveFeishuPlatformCredentials(FeishuCredentialUpdateOptions{
		ProjectName: "group-proj",
		AppID:       "cli_grp",
		AppSecret:   "sec-grp",
		PairOwner:   true,
	}); err == nil {
		t.Fatal("expected SaveFeishuPlatformCredentials to reject group_only=true without a verified owner")
	}
	after, err := os.ReadFile(ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), "pair:v2:") || string(after) != initial {
		t.Fatalf("config should not be mutated on contradictory group_only pairing; got:\n%s", string(after))
	}

	// Verified owner with group_only=true must still succeed without issuing a pairing code.
	res, err := SaveFeishuPlatformCredentials(FeishuCredentialUpdateOptions{
		ProjectName: "group-proj",
		AppID:       "cli_grp",
		AppSecret:   "sec-grp",
		OwnerOpenID: "ou_verified",
		PairOwner:   true,
	})
	if err != nil {
		t.Fatalf("verified owner with group_only=true should succeed: %v", err)
	}
	if res.PairingCode != "" || res.AllowFrom != "ou_verified" {
		t.Fatalf("expected verified allow_from without pairing code, got %+v", res)
	}

	// Renewing a pending pairing on a hand-edited group_only=true platform must also fail.
	handEdited := `[[projects]]
name = "group-proj"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_grp"
app_secret = "sec-grp"
allow_from = "pair"
group_only = true
`
	if err := os.WriteFile(ConfigPath, []byte(handEdited), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RenewFeishuPairing("group-proj", "cli_grp"); err == nil {
		t.Fatal("expected RenewFeishuPairing to reject group_only=true platform")
	}
}
