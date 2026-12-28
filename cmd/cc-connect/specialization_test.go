package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
)

var (
	compiledRegisteredAgents    []string
	compiledRegisteredPlatforms []string
)

func init() {
	compiledRegisteredAgents = core.ListRegisteredAgents()
	slices.Sort(compiledRegisteredAgents)
	compiledRegisteredPlatforms = core.ListRegisteredPlatforms()
	slices.Sort(compiledRegisteredPlatforms)
}

func TestCompiledRuntimeRegistersOnlyCodexAndFeishuLark(t *testing.T) {
	if !slices.Equal(compiledRegisteredAgents, []string{"codex"}) {
		t.Fatalf("registered agents = %v, want [codex]", compiledRegisteredAgents)
	}
	if !slices.Equal(compiledRegisteredPlatforms, []string{"feishu", "lark"}) {
		t.Fatalf("registered platforms = %v, want [feishu lark]", compiledRegisteredPlatforms)
	}
}

func TestCompiledRuntimeRejectsUnsupportedAdaptersWithoutRewriting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	raw := `
[[projects]]
name = "legacy"

[projects.agent]
type = "claudecode"

[projects.agent.options]
work_dir = "` + filepath.ToSlash(dir) + `"

[[projects.platforms]]
type = "telegram"

[projects.platforms.options]
token = "fixture-token"
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("config.Load() error = %v", err)
	}
	if got := cfg.Projects[0].Agent.Type; got != "claudecode" {
		t.Fatalf("explicit unsupported agent type was rewritten to %q, want claudecode", got)
	}
	if got := cfg.Projects[0].Platforms[0].Type; got != "telegram" {
		t.Fatalf("explicit unsupported platform type was rewritten to %q, want telegram", got)
	}

	if _, err := core.CreateAgent("claudecode", map[string]any{"work_dir": dir}); err == nil || !strings.Contains(err.Error(), "unknown agent") {
		t.Fatalf("CreateAgent(claudecode) error = %v, want unknown agent", err)
	}
	for _, plat := range []string{"telegram", "weixin", "wps-xiezuo", "slack", "discord"} {
		if _, err := core.CreatePlatform(plat, map[string]any{}); err == nil || !strings.Contains(err.Error(), "unknown platform") {
			t.Fatalf("CreatePlatform(%q) error = %v, want unknown platform", plat, err)
		}
	}
}

func TestConfigCapabilitiesListsOnlyCodexAndFeishuLark(t *testing.T) {
	catalog := config.CapabilityCatalog("v-test")
	if !slices.Equal(catalog.Agents, []string{"codex"}) {
		t.Fatalf("catalog.Agents = %v, want [codex]", catalog.Agents)
	}
	if !slices.Equal(catalog.Platforms, []string{"feishu", "lark"}) {
		t.Fatalf("catalog.Platforms = %v, want [feishu lark]", catalog.Platforms)
	}
	for _, forbidden := range []string{"CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "MATRIX_CROSS_SIGNING_PASSWORD"} {
		for _, opt := range catalog.Options {
			if opt.Path == forbidden {
				t.Fatalf("catalog still declares removed environment option %q", forbidden)
			}
		}
	}
}

func TestConfigWriteAPIsRejectUnsupportedAdapters(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[log]\nlevel = \"info\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prevPath := config.ConfigPath
	config.ConfigPath = path
	t.Cleanup(func() { config.ConfigPath = prevPath })

	if err := config.AddPlatformToProject("demo", config.PlatformConfig{
		Type:    "telegram",
		Options: map[string]any{"token": "fixture"},
	}, dir, "codex"); err == nil {
		t.Fatal("AddPlatformToProject(telegram) succeeded, want error")
	}
	if err := config.AddPlatformToProject("demo", config.PlatformConfig{
		Type:    "feishu",
		Options: map[string]any{"app_id": "cli_1", "app_secret": "sec"},
	}, dir, "claudecode"); err == nil {
		t.Fatal("AddPlatformToProject(claudecode) succeeded, want error")
	}
	if _, err := config.EnsureProjectWithFeishuPlatform(config.EnsureProjectWithFeishuOptions{
		ProjectName: "demo",
		WorkDir:     dir,
		AgentType:   "claudecode",
	}); err == nil {
		t.Fatal("EnsureProjectWithFeishuPlatform(claudecode) succeeded, want error")
	}

	var out bytes.Buffer
	if err := writeConfigCapabilities(&out, []string{"--agent", "claudecode"}); err == nil {
		t.Fatal("writeConfigCapabilities(--agent claudecode) succeeded, want error")
	}
	if err := writeConfigCapabilities(&out, []string{"--platform", "telegram"}); err == nil {
		t.Fatal("writeConfigCapabilities(--platform telegram) succeeded, want error")
	}
}

func TestSaveWebFeishuSetup_CreateAddAndRebindBoundaries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	initial := `[[projects]]
name = "alpha"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "` + filepath.ToSlash(dir) + `"
mode = "suggest"

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_first"
app_secret = "first_secret"
allow_from = "ou_first_owner"
`
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	prevPath := config.ConfigPath
	config.ConfigPath = path
	t.Cleanup(func() { config.ConfigPath = prevPath })

	// 1. Default / explicit "create" on an existing project name must refuse overwrite.
	for _, mode := range []string{"", core.FeishuSetupModeCreate} {
		if _, err := saveWebFeishuSetup(core.FeishuSetupSaveRequest{
			ProjectName:  "alpha",
			AppID:        "cli_second",
			AppSecret:    "second_secret",
			PlatformType: "feishu",
			OwnerOpenID:  "ou_second_owner",
			WorkDir:      "/tmp/other",
			AgentType:    "codex",
			Mode:         mode,
		}, ""); err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("saveWebFeishuSetup(mode=%q existing) error = %v, want already exists", mode, err)
		}
	}
	gotRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotRaw) != initial {
		t.Fatalf("rejected create altered config:\n%s", gotRaw)
	}

	// 2. Explicit "add" appends a second Lark bot without touching existing bot, allow_from, or work_dir.
	added, err := saveWebFeishuSetup(core.FeishuSetupSaveRequest{
		ProjectName:  "alpha",
		AppID:        "cli_lark_second",
		AppSecret:    "lark_secret",
		PlatformType: "lark",
		OwnerOpenID:  "ou_second_owner",
		WorkDir:      "/tmp/should-not-overwrite",
		Mode:         core.FeishuSetupModeAdd,
	}, "ou_second_owner")
	if err != nil {
		t.Fatalf("saveWebFeishuSetup(add) error = %v", err)
	}
	if added.Created || added.PlatformAbsIndex != 1 {
		t.Fatalf("added = %+v, want existing project platform index 1", added)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	proj := cfg.Projects[0]
	if len(proj.Platforms) != 2 {
		t.Fatalf("platforms count = %d, want 2", len(proj.Platforms))
	}
	if proj.Agent.Options["work_dir"] != filepath.ToSlash(dir) {
		t.Fatalf("work_dir changed to %v", proj.Agent.Options["work_dir"])
	}
	if proj.Platforms[0].Type != "feishu" || proj.Platforms[0].Options["app_id"] != "cli_first" || proj.Platforms[0].Options["allow_from"] != "ou_first_owner" {
		t.Fatalf("existing first bot was modified: %+v", proj.Platforms[0])
	}
	// Note: mode="add" must NOT use qrSoleUser to widen allow_from to "*".
	if proj.Platforms[1].Type != "lark" || proj.Platforms[1].Options["app_id"] != "cli_lark_second" || proj.Platforms[1].Options["allow_from"] != "ou_second_owner" {
		t.Fatalf("appended lark bot = %+v, want lark with fail-closed owner", proj.Platforms[1])
	}

	// 3. Explicit "create" with a fresh name creates a new Codex + Feishu project.
	freshDir := t.TempDir()
	created, err := saveWebFeishuSetup(core.FeishuSetupSaveRequest{
		ProjectName:  "beta",
		AppID:        "cli_beta",
		AppSecret:    "beta_secret",
		PlatformType: "feishu",
		OwnerOpenID:  "ou_beta_owner",
		WorkDir:      freshDir,
		AgentType:    "codex",
		Mode:         core.FeishuSetupModeCreate,
	}, "")
	if err != nil {
		t.Fatalf("saveWebFeishuSetup(create beta) error = %v", err)
	}
	if !created.Created {
		t.Fatalf("expected beta to be created: %+v", created)
	}

	// 4. Explicit CLI rebinding (SaveFeishuPlatformCredentials with PlatformIndex) still works.
	rebound, err := config.SaveFeishuPlatformCredentials(config.FeishuCredentialUpdateOptions{
		ProjectName:   "alpha",
		PlatformIndex: 1,
		PlatformType:  "feishu",
		AppID:         "cli_rebound",
		AppSecret:     "rebound_secret",
	})
	if err != nil {
		t.Fatalf("explicit CLI rebind error = %v", err)
	}
	if rebound.PlatformAbsIndex != 0 {
		t.Fatalf("rebind abs index = %d, want 0", rebound.PlatformAbsIndex)
	}
	cfg, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Projects[0].Platforms[0].Options["app_id"] != "cli_rebound" || cfg.Projects[0].Platforms[1].Options["app_id"] != "cli_lark_second" {
		t.Fatalf("explicit CLI rebind did not target only platform 1: %+v", cfg.Projects[0].Platforms)
	}
}
