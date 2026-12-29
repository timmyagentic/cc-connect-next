package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
)

type accessTestPlatform struct {
	chatConfigCommandPlatform
	id     string
	policy core.ManagementBotPolicy
}

func (p *accessTestPlatform) RuntimeBindingID() string                      { return p.id }
func (p *accessTestPlatform) ManagementBotPolicy() core.ManagementBotPolicy { return p.policy }

func TestManagementAccessReloadProtectsStagedAdminHandoff(t *testing.T) {
	fixture := strings.Replace(chatModelConfigFixture, `name = "demo"`, "name = \"demo\"\nadmin_from = \"ou_first\"", 1) + "\nallow_from = \"ou_first\"\n"
	path, _ := writeChatModelConfigFixture(t, fixture)
	platform := &accessTestPlatform{id: "fixture", policy: core.ManagementBotPolicy{AllowFrom: "ou_first"}}
	engine := core.NewEngine("demo", &chatConfigCommandAgent{}, []core.Platform{platform}, filepath.Join(t.TempDir(), "sessions.json"), core.LangEnglish)
	t.Cleanup(func() { _ = engine.Stop() })
	engine.SetAdminFrom("ou_first")
	before, err := config.ReadManagementAccess()
	if err != nil {
		t.Fatal(err)
	}
	both := "ou_first,ou_next"
	staged, err := config.SaveManagementAccess(core.AccessUpdate{Project: "demo", Revision: before.Revision, AdminFrom: &both,
		Bot: &core.AccessBotUpdate{Type: platform.Name(), BindingFingerprint: core.BindingFingerprint(platform.id), AllowFrom: &both}})
	if err != nil {
		t.Fatal(err)
	}
	next := "ou_next"
	if _, err := config.SaveManagementAccess(core.AccessUpdate{Project: "demo", Revision: staged.Revision, AdminFrom: &next}); err != nil {
		t.Fatal(err)
	}
	if _, err := reloadConfig(path, "demo", engine); !errors.Is(err, core.ErrAccessRestartRequired) {
		t.Fatalf("reload must not strand the original owner: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	project := cfg.Projects[0]
	project.AdminFrom = "ou_first"
	if err := checkAccessReload(project, engine); err != nil {
		t.Fatalf("reload changed admins despite rejection: %v", err)
	}
	project.AdminFrom = "ou_next"
	platform.policy.AllowFrom = both
	if err := checkAccessReload(project, engine); err != nil {
		t.Fatalf("matching access policy: %v", err)
	}
}

func TestManagementAccessReloadComparesEveryBindingAndRolePolicy(t *testing.T) {
	first := &accessTestPlatform{id: "a", policy: core.ManagementBotPolicy{AllowFrom: "ou_first,ou_second", AllowChat: "oc_a"}}
	second := &accessTestPlatform{id: "b", policy: core.ManagementBotPolicy{AllowFrom: "ou_second"}}
	engine := core.NewEngine("demo", &chatConfigCommandAgent{}, []core.Platform{second, first}, filepath.Join(t.TempDir(), "sessions.json"), core.LangEnglish)
	t.Cleanup(func() { _ = engine.Stop() })
	binding := func(id, users, chats string) config.PlatformConfig {
		return config.PlatformConfig{Type: first.Name(), Options: map[string]any{"app_id": id, "allow_from": users, "allow_chat": chats}}
	}
	one := binding("a", "ou_SECOND, ou_first", "oc_a")
	two := binding("b", "ou_second", "*")
	project := config.ProjectConfig{Name: "demo", Users: &config.UsersConfig{Roles: map[string]config.RoleConfig{
		"reviewer": {UserIDs: []string{"ou_first"}, DisabledCommands: []string{"shell", "custom_tool"}, RateLimit: &config.RateLimitConfig{}},
	}}, Platforms: []config.PlatformConfig{one, two}}
	if err := checkAccessReload(project, engine); err != nil {
		t.Fatalf("order and open list spelling are immaterial: %v", err)
	}
	for _, bots := range [][]config.PlatformConfig{
		{one}, {one, one}, {one, binding("b", "ou_other", "*")}, {one, binding("c", "ou_second", "*")},
		{binding("a", "ou_first,ou_second", "oc_b"), two}, {one, binding("", "ou_second", "*")},
	} {
		project.Platforms = bots
		if !errors.Is(checkAccessReload(project, engine), core.ErrAccessRestartRequired) {
			t.Fatal("new role policy applied against stale or ambiguous bindings")
		}
	}
	manager := buildUserRoleManager(project.Users)
	if manager.ResolveRole("ou_unlisted") != nil {
		t.Fatal("promoted reviewer to default")
	}
	engine.SetUserRoles(manager)
	if err := checkAccessReload(project, engine); err != nil {
		t.Fatalf("unrelated reload with unchanged role policy blocked: %v", err)
	}
	project.Users = nil
	if !errors.Is(checkAccessReload(project, engine), core.ErrAccessRestartRequired) {
		t.Fatal("role removal applied against unknown binding")
	}
}
