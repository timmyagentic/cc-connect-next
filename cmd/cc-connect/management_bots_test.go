package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/identity"
)

func TestManagementBotReadOnlyDirectoryAndDiagnosis(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := identity.Home(home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.toml")
	const raw = `[[projects]]
name="demo"
[projects.agent]
type="unavailable-adapter"
[projects.agent.options]
work_dir="~"
[[projects.platforms]]
type="feishu"
[projects.platforms.options]
app_id="cli_first"
app_secret="confidential"
allow_from="your-feishu-open-id"
[[projects.platforms]]
type="bridge"
[[projects.platforms]]
type="lark"
[projects.platforms.options]
app_id="cli_second"
app_secret="confidential"
lark_cli_profile="private-profile"
allow_from="ou_person"
allow_chat="oc_group"
thread_isolation=true
group_context=true
bot_name="confidential"
avatar_url="https://example.com/confidential.jpg"
`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	proc := newReadyFakeLarkCLI(larkCLIProfile{Name: "private-profile", AppID: "cli_second"})
	bots, check, err := readManagementBots(path, proc)
	if err != nil || len(bots) != 2 {
		t.Fatalf("bots: %v, %v", bots, err)
	}
	for i := range bots {
		bots[i].Configured = true
		presentManagementBot(&bots[i])
	}
	if b := bots[0]; b.OpenURL != "" || b.AllowFrom != "closed" || b.PlatformIndex != 1 || !b.DefaultConfig {
		t.Fatalf("unsafe closed binding: %+v", b)
	}
	b := bots[1]
	if len(proc.calls) > 0 || b.PlatformIndex != 2 || !b.DefaultConfig || b.OpenURL != "https://applink.larksuite.com/client/bot/open?appId=cli_second" || b.AllowFrom != "ou_person" || b.AllowChat != "oc_group" || b.ThreadIsolation != "topic_per_message" || !b.GroupContext || !b.GroupSharedSession {
		t.Fatalf("wrong target: %+v", b)
	}
	checks := check(t.Context(), b, nil, nil)
	if len(checks) != 8 || checks[0].State != "unknown" || checks[1].State != "unknown" || checks[5].State != "ok" || checks[6].State != "ok" || checks[7].State != "ok" {
		t.Fatalf("unexpected checks: %+v", checks)
	}
	data, _ := json.Marshal([]any{bots, checks})
	for _, private := range []string{"private-profile", "confidential", "app_secret", "example.com"} {
		if strings.Contains(string(data), private) {
			t.Fatalf("leaked %s in %s", private, data)
		}
	}
	if len(proc.calls) != 4 {
		t.Fatalf("expected version, list, read, whoami: %+v", proc.calls)
	}
	for i, want := range []string{"--version", "skills list --json", "skills read lark-doc --json", "--profile private-profile whoami --as bot"} {
		if call := proc.calls[i]; call.name != proc.binPath || strings.Join(call.args, " ") != want || call.stdin != "" {
			t.Fatalf("unsafe call: %+v", call)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != raw {
		t.Fatal("diagnostics changed config")
	}
	b.AppID = "cli_bad?a=credential"
	b.OpenURL = ""
	presentManagementBot(&b)
	if b.AppID != "" || b.OpenURL != "" || b.PlatformIndex != 0 || b.DefaultConfig {
		t.Fatal("unsafe repair or deep link")
	}
}

func TestManagementBotToolIdentityAndCache(t *testing.T) {
	bot := core.ManagementBot{Project: "p", Platform: "lark", AppID: "cli_one"}
	project := config.ProjectConfig{Name: "p", Platforms: []config.PlatformConfig{{Type: "lark", Options: map[string]any{"app_id": "cli_one"}}, {Type: "feishu", Options: map[string]any{"app_id": "cli_two"}}}}
	proc := newReadyFakeLarkCLI(larkCLIProfile{Name: "first", AppID: "cli_one"})
	rt := newProjectLarkCLIRuntime(project, proc)
	now := time.Now()
	rt.now = func() time.Time { return now }
	if rt.CachedBotToolsState("lark", "cli_one") != "unknown" || len(proc.calls) != 0 {
		t.Fatal("GET should never probe")
	}
	if got := managementToolChecks(t.Context(), bot, rt, proc); got[2].State != "ok" {
		t.Fatalf("ready tool: %+v", got)
	}
	calls := len(proc.calls)
	if rt.CachedBotToolsState("lark", "cli_one") != "ready" || rt.CachedBotToolsState("feishu", "cli_one") != "unknown" || rt.CachedBotToolsState("feishu", "cli_two") != "unknown" || len(proc.calls) != calls {
		t.Fatal("cached state crossed binding boundary")
	}
	proc.whoamiIdentity = "user"
	if got := managementToolChecks(t.Context(), bot, rt, proc); got[2].Detail != "mismatch" || got[2].State != "error" || got[0].State != "ok" || got[1].State != "ok" {
		t.Fatalf("personal identity marked ready: %+v", got)
	}
	if rt.CachedBotToolsState("lark", "cli_one") != "unavailable" {
		t.Fatal("verification didn't bypass stale result")
	}
	now = now.Add(time.Hour)
	if rt.CachedBotToolsState("lark", "cli_one") != "unknown" {
		t.Fatal("expired result used")
	}
	proc.skillsReadErr = errors.New("private stderr")
	got := managementToolChecks(t.Context(), bot, rt, proc)
	data, _ := json.Marshal(got)
	if got[1].State != "error" || got[2].State != "skipped" || strings.Contains(string(data), "private") {
		t.Fatalf("unusable Skills: %s", data)
	}
	proc.missing = true
	if got := managementToolChecks(t.Context(), bot, rt, proc); got[0].Detail != "missing" || got[1].State != "skipped" || got[2].State != "skipped" {
		t.Fatalf("missing CLI: %+v", got)
	}
}

func TestManagementBotPermissionsAndDirectory(t *testing.T) {
	checks := managementMacChecks("darwin", func() (bool, bool, bool) { return true, false, true })
	if checks[0].State != "ok" || checks[1].State != "warning" {
		t.Fatalf("wrong permission states: %+v", checks)
	}
	checks = managementMacChecks("darwin", func() (bool, bool, bool) { return true, true, false })
	if checks[0].State != "unknown" || checks[1].State != "unknown" {
		t.Fatalf("unmeasured permissions: %+v", checks)
	}
	if checks := managementMacChecks("linux", nil); checks[0].State != "skipped" || checks[1].State != "skipped" {
		t.Fatal("non-Mac should skip")
	}
	dir := t.TempDir()
	if managementDirectoryCheck(dir).State != "ok" || managementDirectoryCheck(filepath.Join(dir, "missing")).State != "error" || managementDirectoryCheck(config.PlaceholderWorkDir).State != "unknown" {
		t.Fatal("incorrect path status")
	}
}

func TestManagementBotProfileRepairRequiresRuntimeReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	const saved = `[[projects]]
name="project"
lark_cli_app_id="cli_target"
lark_cli_profile="project-pin"
[[projects.platforms]]
type="feishu"
[projects.platforms.options]
app_id="cli_target"
lark_cli_profile="saved-pin"
`
	if err := os.WriteFile(path, []byte(saved), 0600); err != nil {
		t.Fatal(err)
	}
	proc := newReadyFakeLarkCLI(larkCLIProfile{Name: "live-pin", AppID: "cli_target"}, larkCLIProfile{Name: "saved-pin", AppID: "cli_target"})
	project := config.ProjectConfig{Name: "project", Platforms: []config.PlatformConfig{{Type: "feishu", Options: map[string]any{"app_id": "cli_target", "lark_cli_profile": "live-pin"}}}}
	rt := newProjectLarkCLIRuntime(project, proc)
	bots, check, err := readManagementBots(path, proc)
	if err != nil || len(bots) != 1 {
		t.Fatalf("read directory: %v", err)
	}
	bot := bots[0]
	live := rt.BotToolsBindingKey(bot.Project, bot.Platform, bot.AppID)
	if live == "" || live == bot.ToolsBindingKey || bot.ToolsBindingKey != managementProfileKey("saved-pin") || rt.BotToolsBindingKey("other", bot.Platform, bot.AppID) != "" || rt.BotToolsBindingKey(bot.Project, "lark", bot.AppID) != "" || len(proc.calls) != 0 {
		t.Fatal("profile comparison did not use exact startup and disk pins")
	}
	bot.Configured, bot.Loaded, bot.ToolsPending = true, true, true
	checks := check(t.Context(), bot, nil, rt)
	if got := checks[len(checks)-1]; got.ID != "lark_identity" || got.State != "warning" || got.Detail != "profile_pending" || got.Remediation != "restart_service" {
		t.Fatalf("stale runtime reported as fixed: %+v", got)
	}
	if len(proc.calls) != 4 || strings.Join(proc.calls[3].args, " ") != "--profile live-pin whoami --as bot" {
		t.Fatalf("must recheck only the running binding: %+v", proc.calls)
	}
	data, _ := json.Marshal([]any{bots, checks})
	for _, private := range []string{"live-pin", "saved-pin", "project-pin", live, bot.ToolsBindingKey} {
		if strings.Contains(string(data), private) {
			t.Fatal("profile identifier leaked")
		}
	}
	proc.whoamiIdentity = "user"
	if got := managementToolChecks(t.Context(), bot, rt, proc)[2]; got.State != "error" || got.Remediation != "restart_service" {
		t.Fatalf("old profile failure masked: %+v", got)
	}
	bot.ToolsPending = false
	if got := check(t.Context(), bot, nil, nil)[7]; got.State != "unknown" || got.Detail != "not_configured" {
		t.Fatalf("missing runtime inherited saved profile: %+v", got)
	}
	delete(project.Platforms[0].Options, "lark_cli_profile")
	unpinned := newProjectLarkCLIRuntime(project, proc).BotToolsBindingKey(bot.Project, bot.Platform, bot.AppID)
	if unpinned == "" || unpinned == live || unpinned == bot.ToolsBindingKey {
		t.Fatal("unpinned and unknown bindings must be distinguishable")
	}
}
