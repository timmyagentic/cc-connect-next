package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Fixtures for the Codex + Feishu/Lark write-path boundaries. Each test checks
// that a rejected write leaves config.toml byte-for-byte unchanged.

const singleBotProjectFixture = `[[projects]]
name = "alpha"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "/tmp/alpha"
mode = "suggest"

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_alpha"
app_secret = "alpha_secret"
allow_from = "ou_alpha_owner"
`

const legacyAgentProjectFixture = `[[projects]]
name = "legacy"

[projects.agent]
type = "claudecode"

[projects.agent.options]
work_dir = "/tmp/legacy"

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_legacy"
app_secret = "legacy_secret"
allow_from = "ou_legacy_owner"
`

func assertConfigUnchanged(t *testing.T, path string, before []byte) {
	t.Helper()
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("rejected write modified config:\n--- before\n%s\n--- after\n%s", before, after)
	}
}

func fixtureBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestConfigureFeishuProject_AddPlatformAppendsBotWithoutTouchingExistingBinding(t *testing.T) {
	path := writeConfigFixture(t, singleBotProjectFixture)
	patchConfigPath(t, path)

	saved, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{
		ProjectName:  "alpha",
		PlatformType: "lark",
		AddPlatform:  true,
		WorkDir:      "/tmp/ignored",
	}, FeishuCredentialUpdateOptions{
		ProjectName:     "alpha",
		PlatformType:    "lark",
		AppID:           "cli_beta",
		AppSecret:       "beta_secret",
		OwnerOpenID:     "ou_beta_owner",
		FailClosedOwner: true,
	})
	if err != nil {
		t.Fatalf("ConfigureFeishuProject(add) error = %v", err)
	}
	if saved.Created || !saved.AddedPlatform || saved.PlatformAbsIndex != 1 || saved.FeishuPlatformIndex != 2 {
		t.Fatalf("saved = %+v, want existing project, added second feishu/lark platform", saved)
	}
	cfg := readConfigFixture(t, path)
	proj := cfg.Projects[0]
	if len(proj.Platforms) != 2 {
		t.Fatalf("platforms = %#v, want original plus appended bot", proj.Platforms)
	}
	first, second := proj.Platforms[0].Options, proj.Platforms[1].Options
	if proj.Platforms[0].Type != "feishu" || first["app_id"] != "cli_alpha" || first["app_secret"] != "alpha_secret" || first["allow_from"] != "ou_alpha_owner" {
		t.Fatalf("existing binding changed: %#v", proj.Platforms[0])
	}
	if proj.Platforms[1].Type != "lark" || second["app_id"] != "cli_beta" || second["app_secret"] != "beta_secret" || second["allow_from"] != "ou_beta_owner" {
		t.Fatalf("appended binding = %#v", proj.Platforms[1])
	}
	if proj.Agent.Options["work_dir"] != "/tmp/alpha" || proj.Agent.Options["mode"] != "suggest" {
		t.Fatalf("project agent options changed: %#v", proj.Agent.Options)
	}
}

func TestConfigureFeishuProject_AddPlatformWithoutVerifiedOwnerFailsClosed(t *testing.T) {
	path := writeConfigFixture(t, singleBotProjectFixture)
	patchConfigPath(t, path)

	if _, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{ProjectName: "alpha", AddPlatform: true},
		FeishuCredentialUpdateOptions{ProjectName: "alpha", AppID: "cli_beta", AppSecret: "beta_secret", FailClosedOwner: true}); err != nil {
		t.Fatal(err)
	}
	cfg := readConfigFixture(t, path)
	if got := cfg.Projects[0].Platforms[1].Options["allow_from"]; got != PlaceholderFeishuAllowFrom {
		t.Fatalf("appended allow_from = %v, want fail-closed placeholder", got)
	}
}

func TestConfigureFeishuProject_AddPlatformRejectsDuplicateAndMissingProject(t *testing.T) {
	path := writeConfigFixture(t, singleBotProjectFixture)
	patchConfigPath(t, path)
	before := fixtureBytes(t, path)

	_, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{ProjectName: "alpha", AddPlatform: true},
		FeishuCredentialUpdateOptions{ProjectName: "alpha", AppID: "cli_alpha", AppSecret: "other", FailClosedOwner: true})
	if err == nil || !strings.Contains(err.Error(), "already binds") {
		t.Fatalf("duplicate bot error = %v", err)
	}
	assertConfigUnchanged(t, path, before)

	_, err = ConfigureFeishuProject(EnsureProjectWithFeishuOptions{ProjectName: "missing", AddPlatform: true},
		FeishuCredentialUpdateOptions{ProjectName: "missing", AppID: "cli_beta", AppSecret: "beta", FailClosedOwner: true})
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing project error = %v", err)
	}
	assertConfigUnchanged(t, path, before)
}

func TestConfigureFeishuProject_CreateOnlyRefusesExistingProject(t *testing.T) {
	path := writeConfigFixture(t, singleBotProjectFixture)
	patchConfigPath(t, path)
	before := fixtureBytes(t, path)

	_, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{ProjectName: "alpha", CreateOnly: true, AgentType: StarterAgentType, WorkDir: "/tmp/other"},
		FeishuCredentialUpdateOptions{ProjectName: "alpha", AppID: "cli_beta", AppSecret: "beta", FailClosedOwner: true})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("create-only error = %v", err)
	}
	assertConfigUnchanged(t, path, before)
}

func TestFeishuBindingWritesRejectUnsupportedProjectAgent(t *testing.T) {
	path := writeConfigFixture(t, legacyAgentProjectFixture)
	patchConfigPath(t, path)
	before := fixtureBytes(t, path)

	if _, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{ProjectName: "legacy"},
		FeishuCredentialUpdateOptions{ProjectName: "legacy", AppID: "cli_new", AppSecret: "new", FailClosedOwner: true}); err == nil || !strings.Contains(err.Error(), "unsupported agent") {
		t.Fatalf("ConfigureFeishuProject(legacy) error = %v", err)
	}
	if _, err := SaveFeishuPlatformCredentials(FeishuCredentialUpdateOptions{ProjectName: "legacy", AppID: "cli_new", AppSecret: "new"}); err == nil || !strings.Contains(err.Error(), "unsupported agent") {
		t.Fatalf("SaveFeishuPlatformCredentials(legacy) error = %v", err)
	}
	if err := AddPlatformToProject("legacy", PlatformConfig{Type: "feishu", Options: map[string]any{"app_id": "cli_new", "app_secret": "new"}}, "", ""); err == nil || !strings.Contains(err.Error(), "unsupported agent") {
		t.Fatalf("AddPlatformToProject(legacy) error = %v", err)
	}
	if _, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{ProjectName: "fresh", AgentType: "gemini"},
		FeishuCredentialUpdateOptions{ProjectName: "fresh", AppID: "cli_new", AppSecret: "new", FailClosedOwner: true}); err == nil || !strings.Contains(err.Error(), "unsupported agent") {
		t.Fatalf("ConfigureFeishuProject(new gemini) error = %v", err)
	}
	assertConfigUnchanged(t, path, before)
}

func TestAddPlatformToProject_AppendFailsClosedAndRejectsDuplicateApp(t *testing.T) {
	path := writeConfigFixture(t, singleBotProjectFixture)
	patchConfigPath(t, path)
	before := fixtureBytes(t, path)

	if err := AddPlatformToProject("alpha", PlatformConfig{Type: "feishu", Options: map[string]any{"app_id": "cli_alpha", "app_secret": "x"}}, "", ""); err == nil || !strings.Contains(err.Error(), "already binds") {
		t.Fatalf("duplicate app error = %v", err)
	}
	assertConfigUnchanged(t, path, before)

	if err := AddPlatformToProject("alpha", PlatformConfig{Type: "lark", Options: map[string]any{"app_id": "cli_gamma", "app_secret": "gamma"}}, "", ""); err != nil {
		t.Fatal(err)
	}
	cfg := readConfigFixture(t, path)
	plats := cfg.Projects[0].Platforms
	if len(plats) != 2 || plats[1].Options["allow_from"] != PlaceholderFeishuAllowFrom || plats[0].Options["allow_from"] != "ou_alpha_owner" {
		t.Fatalf("platforms = %#v, want appended fail-closed bot and untouched original", plats)
	}
}

func TestSaveProjectSettings_RejectsUnsupportedAgentAndAmbiguousAllowFrom(t *testing.T) {
	twoBots := singleBotProjectFixture + `
[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_beta"
app_secret = "beta_secret"
allow_from = "ou_beta_owner"
`
	path := writeConfigFixture(t, twoBots)
	patchConfigPath(t, path)
	before := fixtureBytes(t, path)

	bad := "claudecode"
	if err := SaveProjectSettings("alpha", ProjectSettingsUpdate{AgentType: &bad}); err == nil || !strings.Contains(err.Error(), "unsupported agent") {
		t.Fatalf("unsupported agent error = %v", err)
	}
	assertConfigUnchanged(t, path, before)

	if err := SaveProjectSettings("alpha", ProjectSettingsUpdate{PlatformAllowFrom: map[string]string{"feishu": "*"}}); err == nil || !strings.Contains(err.Error(), "different allow_from") {
		t.Fatalf("ambiguous allow_from error = %v", err)
	}
	assertConfigUnchanged(t, path, before)

	footer := false
	if err := SaveProjectSettings("alpha", ProjectSettingsUpdate{ReplyFooter: &footer}); err != nil {
		t.Fatalf("unrelated settings save error = %v", err)
	}
	cfg := readConfigFixture(t, path)
	if cfg.Projects[0].Platforms[0].Options["allow_from"] != "ou_alpha_owner" || cfg.Projects[0].Platforms[1].Options["allow_from"] != "ou_beta_owner" {
		t.Fatalf("allow_from lists changed by unrelated save: %#v", cfg.Projects[0].Platforms)
	}
}

func TestSaveProjectSettings_AllowFromStillUpdatesSingleBot(t *testing.T) {
	path := writeConfigFixture(t, singleBotProjectFixture)
	patchConfigPath(t, path)
	if err := SaveProjectSettings("alpha", ProjectSettingsUpdate{PlatformAllowFrom: map[string]string{"feishu": "ou_alpha_owner,ou_teammate"}}); err != nil {
		t.Fatal(err)
	}
	if got := readConfigFixture(t, path).Projects[0].Platforms[0].Options["allow_from"]; got != "ou_alpha_owner,ou_teammate" {
		t.Fatalf("allow_from = %v", got)
	}
}

func TestLoad_AcceptsLegacyReferenceScopesFromEarlierReleases(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	body := strings.Replace(singleBotProjectFixture, "[[projects.platforms]]", `[projects.references]
normalize_agents = ["codex", "claudecode"]
render_platforms = ["feishu", "weixin"]

[[projects.platforms]]`, 1)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() rejected a previously valid Codex config: %v", err)
	}
	refs := cfg.Projects[0].References
	if len(refs.NormalizeAgents) != 2 || len(refs.RenderPlatforms) != 2 {
		t.Fatalf("legacy reference scopes were rewritten: %#v", refs)
	}
}

func TestConfigureFeishuProject_ProtectExistingBlocksConcurrentWriteToSlot(t *testing.T) {
	path := writeConfigFixture(t, singleBotProjectFixture)
	patchConfigPath(t, path)
	before := fixtureBytes(t, path)

	_, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{
		ProjectName:  "alpha",
		PlatformType: "lark",
	}, FeishuCredentialUpdateOptions{
		ProjectName:     "alpha",
		PlatformIndex:   1,
		PlatformType:    "lark",
		AppID:           "cli_replacement",
		AppSecret:       "replacement_secret",
		OwnerOpenID:     "ou_new_owner",
		ProtectExisting: true,
		FailClosedOwner: true,
	})
	if err == nil || !strings.Contains(err.Error(), "already has a configured bot") {
		t.Fatalf("ProtectExisting error = %v, want already configured error", err)
	}
	assertConfigUnchanged(t, path, before)
}

func TestConfigureFeishuProject_RejectsCreateOnlyWithAddPlatform(t *testing.T) {
	path := writeConfigFixture(t, singleBotProjectFixture)
	patchConfigPath(t, path)
	before := fixtureBytes(t, path)

	if _, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{
		ProjectName: "alpha",
		CreateOnly:  true,
		AddPlatform: true,
	}, FeishuCredentialUpdateOptions{
		ProjectName:     "alpha",
		AppID:           "cli_beta",
		AppSecret:       "beta_secret",
		FailClosedOwner: true,
	}); err == nil {
		t.Fatal("expected CreateOnly + AddPlatform to fail")
	}
	assertConfigUnchanged(t, path, before)
}

func TestConfigureFeishuProject_AddPlatformPreservesNeighborProjectsAndIndexes(t *testing.T) {
	multiProject := `[log]
level = "info"

# Keep top comment
[[projects]]
name = "alpha"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "/tmp/alpha"
mode = "suggest"

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_alpha_1"
app_secret = "sec_alpha_1"
allow_from = "ou_alpha_1"

[[projects]]
name = "beta"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "/tmp/beta"
mode = "yolo"

[[projects.platforms]]
type = "lark"

[projects.platforms.options]
app_id = "cli_beta_1"
app_secret = "sec_beta_1"
allow_from = "ou_beta_1"
`
	path := writeConfigFixture(t, multiProject)
	patchConfigPath(t, path)

	res2, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{
		ProjectName:  "alpha",
		PlatformType: "lark",
		AddPlatform:  true,
	}, FeishuCredentialUpdateOptions{
		ProjectName:     "alpha",
		PlatformType:    "lark",
		AppID:           "cli_alpha_2",
		AppSecret:       "sec_alpha_2",
		OwnerOpenID:     "ou_alpha_2",
		FailClosedOwner: true,
	})
	if err != nil {
		t.Fatalf("append #2 failed: %v", err)
	}
	if res2.FeishuPlatformIndex != 2 || !res2.AddedPlatform || res2.Created {
		t.Fatalf("res2 = %+v", res2)
	}

	res3, err := ConfigureFeishuProject(EnsureProjectWithFeishuOptions{
		ProjectName:  "alpha",
		PlatformType: "feishu",
		AddPlatform:  true,
	}, FeishuCredentialUpdateOptions{
		ProjectName:     "alpha",
		PlatformType:    "feishu",
		AppID:           "cli_alpha_3",
		AppSecret:       "sec_alpha_3",
		FailClosedOwner: true,
	})
	if err != nil {
		t.Fatalf("append #3 failed: %v", err)
	}
	if res3.FeishuPlatformIndex != 3 || !res3.AddedPlatform || res3.Created {
		t.Fatalf("res3 = %+v", res3)
	}

	cfg := readConfigFixture(t, path)
	if len(cfg.Projects) != 2 {
		t.Fatalf("projects = %d, want 2", len(cfg.Projects))
	}
	alpha, beta := cfg.Projects[0], cfg.Projects[1]
	if len(alpha.Platforms) != 3 {
		t.Fatalf("alpha platforms = %d, want 3", len(alpha.Platforms))
	}
	if alpha.Platforms[0].Options["app_id"] != "cli_alpha_1" || alpha.Platforms[0].Options["allow_from"] != "ou_alpha_1" {
		t.Fatalf("alpha platform #1 modified: %+v", alpha.Platforms[0])
	}
	if alpha.Platforms[1].Type != "lark" || alpha.Platforms[1].Options["app_id"] != "cli_alpha_2" || alpha.Platforms[1].Options["allow_from"] != "ou_alpha_2" {
		t.Fatalf("alpha platform #2 mismatch: %+v", alpha.Platforms[1])
	}
	if alpha.Platforms[2].Type != "feishu" || alpha.Platforms[2].Options["app_id"] != "cli_alpha_3" || alpha.Platforms[2].Options["allow_from"] != PlaceholderFeishuAllowFrom {
		t.Fatalf("alpha platform #3 mismatch: %+v", alpha.Platforms[2])
	}
	if len(beta.Platforms) != 1 || beta.Platforms[0].Type != "lark" || beta.Platforms[0].Options["app_id"] != "cli_beta_1" || beta.Platforms[0].Options["allow_from"] != "ou_beta_1" || beta.Agent.Options["work_dir"] != "/tmp/beta" {
		t.Fatalf("beta was modified: %+v", beta)
	}
}
