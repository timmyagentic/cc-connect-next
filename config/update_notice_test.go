package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/timmyagentic/codex-on-lark/core"
)

const noticeFixture = `# keep comments and unrecognized fields
[[projects]]
name = "one"
admin_from = "owner_one"
future_extension = true
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "first"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "${TEST_NOTICE_APP}"
allow_from = "private-list" # keep
[[projects]]
name = "two"
admin_from = "owner_two"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "third"
`

func TestUpdateNoticeBindingSaveValidatesExactProjectAndPreservesRawConfig(t *testing.T) {
	t.Setenv("TEST_NOTICE_APP", "second")
	path := filepath.Join(t.TempDir(), "config.toml")
	patchConfigPath(t, path)
	if err := os.WriteFile(path, []byte(noticeFixture), 0600); err != nil {
		t.Fatal(err)
	}
	binding := core.BindingFingerprint("second")
	if err := SaveUpdateNoticeBinding("one", "", binding, "owner_one"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line := `update_notice_binding = "` + binding + `"` + "\n"
	if strings.Replace(string(data), line, "", 1) != noticeFixture || !strings.Contains(string(data), line) {
		t.Fatalf("changed unrelated data: %s", data)
	}
	cfg := readConfigFixture(t, path)
	if cfg.Projects[0].UpdateNoticeBinding != binding || cfg.Projects[1].UpdateNoticeBinding != "" {
		t.Fatal("wrong project")
	}
	for _, test := range []struct{ project, previous, next, admin string }{
		{"two", "", binding, "owner_two"},
		{"one", binding, core.BindingFingerprint("third"), "owner_one"},
		{"one", binding, "second", "owner_one"},
		{"one", "", binding, "owner_one"},
		{"one", binding, "", "owner_two"},
		{"missing", "", binding, "owner_one"},
	} {
		if err := SaveUpdateNoticeBinding(test.project, test.previous, test.next, test.admin); err == nil {
			t.Fatalf("unexpected save %+v", test)
		}
	}
	t.Setenv("TEST_NOTICE_APP", "first")
	if err := SaveUpdateNoticeBinding("one", binding, core.BindingFingerprint("first"), "owner_one"); err == nil {
		t.Fatal("duplicate application accepted")
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(data) {
		t.Fatal("failed save changed the file")
	}
	if err := SaveUpdateNoticeBinding("one", binding, "", "owner_one"); err != nil {
		t.Fatal(err)
	}
	if got := readConfigFixture(t, path).Projects[0].UpdateNoticeBinding; got != "" {
		t.Fatalf("clear retained %q", got)
	}
}

func TestUpdateNoticeBindingContractAndIntent(t *testing.T) {
	var cfg Config
	if err := toml.Unmarshal([]byte(noticeFixture), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"*", "first", strings.Repeat("A", 64), strings.Repeat("0", 63)} {
		cfg.Projects[0].UpdateNoticeBinding = value
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "update_notice_binding") {
			t.Fatalf("invalid binding accepted: %q (%v)", value, err)
		}
	}
	// A previously valid but now missing bot must not disable startup. The
	// notifier will stay silent and allow an administrator to repair it.
	cfg.Projects[0].UpdateNoticeBinding = core.BindingFingerprint("removed")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	catalog := CapabilityCatalog("v-test")
	for _, query := range []string{"指定更新通知机器人", "update notification bot"} {
		found := false
		for _, option := range core.SearchConfigCatalog(catalog, query).Options {
			if option.Path != "projects.update_notice_binding" {
				continue
			}
			found = true
			if option.Type != "string" || option.ApplyMode != core.ConfigApplyReload || option.DefaultSource != core.ConfigDefaultUnset || option.Sensitive || len(option.Requires) != 2 {
				t.Fatalf("bad metadata %+v", option)
			}
			var p ProjectConfig
			if err := toml.Unmarshal([]byte(option.Example), &p); err != nil || !validUpdateNoticeBinding(p.UpdateNoticeBinding) || p.UpdateNoticeBinding == "" {
				t.Fatalf("bad example: %q %v", option.Example, err)
			}
		}
		if !found {
			t.Errorf("missing update binding for %q", query)
		}
	}
}

func TestUpdateNoticeReloadReadsLatestPairAndRejectsMissingProject(t *testing.T) {
	t.Setenv("TEST_NOTICE_APP", "second")
	path := filepath.Join(t.TempDir(), "config.toml")
	patchConfigPath(t, path)
	if err := os.WriteFile(path, []byte(noticeFixture), 0600); err != nil {
		t.Fatal(err)
	}
	initial, err := ReadUpdateNoticeProject(path, "one")
	if err != nil || initial.AdminFrom != "owner_one" || initial.UpdateNoticeBinding != "" {
		t.Fatalf("incorrect initial notice settings: %v", err)
	}
	binding := core.BindingFingerprint("second")
	if err := SaveUpdateNoticeBinding("one", initial.UpdateNoticeBinding, binding, initial.AdminFrom); err != nil {
		t.Fatal(err)
	}
	current, err := ReadUpdateNoticeProject(path, "one")
	if err != nil || current.AdminFrom != "owner_one" || current.UpdateNoticeBinding != binding {
		t.Fatalf("stale notice settings: %v", err)
	}
	if _, err := ReadUpdateNoticeProject(path, "removed"); err == nil {
		t.Fatal("missing project accepted")
	}
}
