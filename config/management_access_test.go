package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/timmyagentic/codex-on-lark/core"
)

const accessFixture = `# keep this header
language = "zh"
[[projects]]
name = "office"
admin_from = "ou_owner"
disabled_commands = ["shell"] # keep this comment
unrecognized_extension = true
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "/test/work"
mode = "suggest"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "app_first"
app_secret = "${ACCESS_FIXTURE_SECRET}"
allow_from = "ou_owner" # first bot
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "${ACCESS_FIXTURE_ID}"
app_secret = "fixture-only"
allow_from = "ou_second" # second bot
allow_chat = "oc_second"
[projects.users]
default_role = "member"
[projects.users.roles.member]
user_ids = ["ou_owner"]
[projects.users.roles.member.rate_limit]
window_secs = 30
[[projects]]
name = "other"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "app_second"
allow_from = "ou_other"
`

func accessConfig(t *testing.T, raw string) *core.AccessSnapshot {
	t.Helper()
	t.Setenv("ACCESS_FIXTURE_SECRET", "never-expand-this")
	t.Setenv("ACCESS_FIXTURE_ID", "app_second")
	patchConfigPath(t, filepath.Join(t.TempDir(), "config.toml"))
	if err := os.WriteFile(ConfigPath, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadManagementAccess()
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func accessText(s string) *string { return &s }
func accessTarget(id string) *core.AccessBotUpdate {
	return &core.AccessBotUpdate{Type: "feishu", BindingFingerprint: core.BindingFingerprint(id)}
}

func TestManagementAccessExactBindingAndAtomicPolicy(t *testing.T) {
	s := accessConfig(t, accessFixture)
	projection, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"never-expand-this", "app_first", "app_second", "fixture-only", "ACCESS_FIXTURE_SECRET", "/test/work", "app_secret"} {
		if strings.Contains(string(projection), value) {
			t.Fatalf("unexpected field or credential in projection")
		}
	}
	if s.Projects[1].Mode != "suggest" || s.Projects[0].Users.Roles["member"].RateLimit.MaxMessages != 20 {
		t.Fatal("incorrect defaults")
	}
	bot := accessTarget("app_second")
	bot.AllowFrom, bot.AllowChat = accessText("ou_second, ou_new"), accessText("oc_alpha,oc_beta")
	u := core.AccessUpdate{Project: "office", Revision: s.Revision, Bot: bot, AdminFrom: accessText("ou_owner,ou_new"),
		DisabledCommands: []string{"upgrade"}, Mode: accessText("full-auto"), Users: &core.AccessUsers{DefaultRole: "member", Roles: map[string]core.AccessRole{
			"member":   {UserIDs: []string{"ou_owner"}, DisabledCommands: []string{"shell"}, RateLimit: &core.AccessRateLimit{MaxMessages: 8, WindowSecs: 15}},
			"reviewer": {UserIDs: []string{"ou_new"}},
		}}}
	after, err := SaveManagementAccess(u)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision == s.Revision || !after.RestartRequired || after.ReloadRequired {
		t.Fatal("missing restart or revision")
	}
	p := after.Projects[0]
	if p.Bots[0].AllowFrom != "ou_owner" || p.Bots[1].AllowFrom != "ou_second,ou_new" || p.Bots[1].AllowChat != "oc_alpha,oc_beta" || after.Projects[1].Bots[0].AllowFrom != "ou_other" {
		t.Fatal("wrong binding")
	}
	if p.Mode != "full-auto" || p.AdminFrom != "ou_owner,ou_new" || p.DisabledCommands[0] != "upgrade" || p.Users.Roles["member"].RateLimit.MaxMessages != 8 {
		t.Fatal("policy not persisted")
	}
	raw, err := os.ReadFile(ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"# keep this header", "# keep this comment", "# first bot", "# second bot", "${ACCESS_FIXTURE_SECRET}", "${ACCESS_FIXTURE_ID}", "unrecognized_extension = true", `work_dir = "/test/work"`} {
		if !strings.Contains(string(raw), text) {
			t.Errorf("lost %s", text)
		}
	}
	if _, err := SaveManagementAccess(u); err != core.ErrAccessConflict {
		t.Fatalf("stale revision: %v", err)
	}
	if _, err := SaveManagementAccess(core.AccessUpdate{Project: "office", Revision: after.Revision, Users: &core.AccessUsers{Roles: map[string]core.AccessRole{}}, ConfirmRisks: []string{"clear_roles"}, DisabledCommands: []string{}}); err != nil {
		t.Fatal(err)
	}
	read, err := ReadManagementAccess()
	if err != nil || read.Projects[0].Users != nil || len(read.Projects[0].DisabledCommands) != 0 {
		t.Fatal("did not clear roles and disabled commands")
	}
}

func TestManagementAccessRejectsUnsafeOrAmbiguousChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		modify func(*core.AccessUpdate)
		want   error
	}{
		{"unknown project", func(u *core.AccessUpdate) { u.Project = "unknown" }, core.ErrAccessBinding},
		{"missing fingerprint", func(u *core.AccessUpdate) { u.Bot.BindingFingerprint = "" }, core.ErrAccessBinding},
		{"wrong type", func(u *core.AccessUpdate) { u.Bot.Type = "lark" }, core.ErrAccessBinding},
		{"stale app", func(u *core.AccessUpdate) { u.Bot.BindingFingerprint = core.BindingFingerprint("other") }, core.ErrAccessBinding},
		{"last admin", func(u *core.AccessUpdate) { u.AdminFrom = accessText(" ") }, core.ErrAccessAdmin},
		{"blocked last admin", func(u *core.AccessUpdate) { u.Bot.AllowFrom = accessText("ou_member") }, core.ErrAccessAdmin},
		{"admin wildcard", func(u *core.AccessUpdate) { u.AdminFrom = accessText("*") }, core.ErrAccessConfirm},
		{"all users", func(u *core.AccessUpdate) { u.Bot.AllowFrom = accessText(" ") }, core.ErrAccessConfirm},
		{"all groups", func(u *core.AccessUpdate) { u.Bot.AllowChat = accessText("*") }, core.ErrAccessConfirm},
		{"wrong risk", func(u *core.AccessUpdate) { u.Mode = accessText("yolo"); u.ConfirmRisks = []string{"admin_from"} }, core.ErrAccessConfirm},
		{"bad mode", func(u *core.AccessUpdate) { u.Mode = accessText("bypass") }, core.ErrAccessInvalid},
		{"mixed wildcard", func(u *core.AccessUpdate) { u.Bot.AllowFrom = accessText("*,ou_owner") }, core.ErrAccessInvalid},
		{"wrong ID kind", func(u *core.AccessUpdate) { u.Bot.AllowChat = accessText("ou_user") }, core.ErrAccessInvalid},
		{"injected variable", func(u *core.AccessUpdate) { u.AdminFrom = accessText("${ACCESS_FIXTURE_SECRET}") }, core.ErrAccessInvalid},
		{"missing roles", func(u *core.AccessUpdate) { u.Users = &core.AccessUsers{} }, core.ErrAccessRoles},
		{"duplicate role user", func(u *core.AccessUpdate) {
			u.Users = &core.AccessUsers{DefaultRole: "a", Roles: map[string]core.AccessRole{"a": {UserIDs: []string{"ou_a"}}, "b": {UserIDs: []string{"ou_A"}}}}
		}, core.ErrAccessRoles},
		{"invalid rate", func(u *core.AccessUpdate) {
			u.Users = &core.AccessUsers{DefaultRole: "a", Roles: map[string]core.AccessRole{"a": {UserIDs: []string{"ou_a"}, RateLimit: &core.AccessRateLimit{WindowSecs: 0}}}}
		}, core.ErrAccessRoles},
		{"role wildcard", func(u *core.AccessUpdate) {
			u.Users = &core.AccessUsers{DefaultRole: "a", Roles: map[string]core.AccessRole{"a": {UserIDs: []string{"*"}}}}
		}, core.ErrAccessConfirm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := accessConfig(t, accessFixture)
			u := core.AccessUpdate{Project: "office", Revision: s.Revision, Bot: accessTarget("app_first"), DisabledCommands: []string{"restart"}}
			u.Bot.AllowChat = accessText("oc_new")
			tc.modify(&u)
			if _, err := SaveManagementAccess(u); err != tc.want {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			raw, err := os.ReadFile(ConfigPath)
			if err != nil || string(raw) != accessFixture {
				t.Fatal("rejection changed file")
			}
		})
	}
}

func TestManagementAccessConflictAndConfirmation(t *testing.T) {
	s := accessConfig(t, accessFixture)
	b := accessTarget("app_first")
	b.AllowFrom, b.AllowChat = accessText("*"), accessText("")
	u := core.AccessUpdate{Project: "office", Revision: s.Revision, Bot: b, AdminFrom: accessText("*"), Mode: accessText("yolo"), ConfirmRisks: []string{"admin_from", "full_access", "allow_from", "allow_chat"}}
	if err := os.WriteFile(ConfigPath, []byte(accessFixture+"# unrelated change\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveManagementAccess(u); err != core.ErrAccessConflict {
		t.Fatal("overwrote a separate edit")
	}
	s, err := ReadManagementAccess()
	if err != nil {
		t.Fatal(err)
	}
	u.Revision = s.Revision
	after, err := SaveManagementAccess(u)
	if err != nil || after.Projects[0].Mode != "yolo" {
		t.Fatalf("confirmed update: %v", err)
	}
	if got, err := SaveManagementAccess(core.AccessUpdate{Project: "office", Revision: after.Revision, AdminFrom: accessText("ou_owner,ou_second")}); err != nil || !got.ReloadRequired || got.RestartRequired {
		t.Fatalf("reload update: %v", err)
	}
}

func TestManagementAccessDuplicateAndIndirectBindingsAreReadOnly(t *testing.T) {
	for _, raw := range []string{
		strings.Replace(accessFixture, "${ACCESS_FIXTURE_ID}", "app_first", 1),
		strings.Replace(accessFixture, `name = "other"`, `name = "office"`, 1),
		strings.Replace(accessFixture, `allow_from = "ou_owner"`, `allow_from = "${ACCESS_FIXTURE_SECRET}"`, 1),
	} {
		s := accessConfig(t, raw)
		if s.Projects[0].Bots[0].Editable {
			t.Fatal("unsafe target is editable")
		}
		b := accessTarget("app_first")
		b.AllowFrom = accessText("ou_owner")
		if _, err := SaveManagementAccess(core.AccessUpdate{Project: "office", Revision: s.Revision, Bot: b}); err != core.ErrAccessBinding {
			t.Fatalf("ambiguous update: %v", err)
		}
	}
}

func TestManagementAccessLastAdminPerBindingAndStagedHandoff(t *testing.T) {
	for _, secondList := range []string{"ou_second", "*", ""} {
		raw := strings.Replace(accessFixture, `admin_from = "ou_owner"`, `admin_from = "ou_owner,ou_second"`, 1)
		raw = strings.Replace(raw, `allow_from = "ou_second"`, `allow_from = "`+secondList+`"`, 1)
		s := accessConfig(t, raw)
		b := accessTarget("app_first")
		b.AllowFrom = accessText("ou_typo")
		for _, u := range []core.AccessUpdate{
			{Project: "office", Revision: s.Revision, Bot: b},
			{Project: "office", Revision: s.Revision, AdminFrom: accessText("ou_second")},
			{Project: "office", Revision: s.Revision, AdminFrom: accessText("ou_typo,ou_second"), Bot: b},
		} {
			if _, err := SaveManagementAccess(u); err != core.ErrAccessAdmin {
				t.Fatalf("other bot %q masked lost admin: %v", secondList, err)
			}
		}
		b.AllowFrom = accessText("ou_owner,ou_next")
		staged, err := SaveManagementAccess(core.AccessUpdate{Project: "office", Revision: s.Revision, AdminFrom: accessText("ou_owner,ou_next,ou_second"), Bot: b})
		if err != nil {
			t.Fatal(err)
		}
		b.AllowFrom = accessText("ou_next")
		if _, err := SaveManagementAccess(core.AccessUpdate{Project: "office", Revision: staged.Revision, AdminFrom: accessText("ou_next,ou_second"), Bot: b}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestManagementAccessConcurrentSavesDoNotOverwrite(t *testing.T) {
	s := accessConfig(t, accessFixture)
	results := make(chan error, 2)
	for _, chat := range []string{"oc_first", "oc_second"} {
		go func() {
			b := accessTarget("app_first")
			b.AllowChat = accessText(chat)
			_, err := SaveManagementAccess(core.AccessUpdate{Project: "office", Revision: s.Revision, Bot: b})
			results <- err
		}()
	}
	a, b := <-results, <-results
	if (a != nil || b != core.ErrAccessConflict) && (b != nil || a != core.ErrAccessConflict) {
		t.Fatalf("concurrent results: %v, %v", a, b)
	}
}

func TestManagementAccessPreservesImplicitRoleWithoutPromotingMembers(t *testing.T) {
	for _, roleName := range []string{"reviewer", "member"} {
		t.Run(roleName, func(t *testing.T) {
			raw := strings.Replace(accessFixture, `default_role = "member"`, "", 1)
			raw = strings.ReplaceAll(raw, "roles.member", "roles."+roleName)
			before := accessConfig(t, raw)
			users := before.Projects[0].Users
			if users.DefaultRole != "" {
				t.Fatalf("invented default role: %q", users.DefaultRole)
			}
			role := users.Roles[roleName]
			role.DisabledCommands = []string{"shell", "deploy_preview"}
			users.Roles[roleName] = role
			after, err := SaveManagementAccess(core.AccessUpdate{Project: "office", Revision: before.Revision, Users: users})
			if err != nil {
				t.Fatal(err)
			}
			if after.Projects[0].Users.DefaultRole != "" {
				t.Fatal("promoted a named role")
			}
			data, err := os.ReadFile(ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "default_role") {
				t.Fatal("materialized an implicit default")
			}
			users.DefaultRole = "missing"
			if _, err := SaveManagementAccess(core.AccessUpdate{Project: "office", Revision: after.Revision, Users: users}); err != core.ErrAccessRoles {
				t.Fatalf("unknown explicit default: %v", err)
			}
		})
	}
}
