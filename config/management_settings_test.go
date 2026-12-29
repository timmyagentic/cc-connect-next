package config

import (
	"os"
	"strings"
	"testing"
)

func TestAdminSettingsRevisionOnRead(t *testing.T) {
	writeTestConfig(t, "language = \"en\"\n[[projects]]\nname = \"demo\"\n")
	before := GetGlobalSettings()["revision"]
	if before == nil || before == "" || GetProjectConfigDetails("demo")["revision"] != before {
		t.Fatal("global and project views need a shared configuration revision")
	}
	if err := os.WriteFile(ConfigPath, []byte("language = \"zh\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if GetGlobalSettings()["revision"] == before {
		t.Fatal("revision did not change")
	}
}

func TestAdminSettingsRejectStaleSnapshot(t *testing.T) {
	writeTestConfig(t, "language = \"en\"\n[[projects]]\nname = \"demo\"\n")
	original := GetGlobalSettings()["revision"].(string)
	newer := []byte("language = \"ja\"\n[[projects]]\nname = \"demo\"\n")
	if err := os.WriteFile(ConfigPath, newer, 0600); err != nil {
		t.Fatal(err)
	}
	level := "warn"
	footer := true
	if err := SaveGlobalSettings(GlobalSettingsUpdate{Revision: original, LogLevel: &level}); err == nil {
		t.Fatal("stale global update accepted")
	}
	if err := SaveProjectSettings("demo", ProjectSettingsUpdate{Revision: original, ReplyFooter: &footer}); err == nil {
		t.Fatal("stale project update accepted")
	}
	if b, err := os.ReadFile(ConfigPath); err != nil || string(b) != string(newer) {
		t.Fatal("concurrent edit was lost")
	}
}

func TestAdminSettingsKeepCommentsAndExtensions(t *testing.T) {
	writeTestConfig(t, "# operator comment\nlanguage = \"en\"\n[display]\nthinking_messages = false # preserve\n[extension]\nexternal_toggle = true\n[[projects]]\nname = \"demo\"\n[projects.agent]\ntype = \"codex\"\n[projects.agent.options]\nwork_dir = \"/tmp/demo\"\n")
	value := true
	dir := "/tmp/another"
	lang := "ja"
	n := 18
	if err := SaveGlobalSettings(GlobalSettingsUpdate{Revision: GetGlobalSettings()["revision"].(string), Language: &lang, ThinkingMessages: &value, RateLimitMax: &n}); err != nil {
		t.Fatal(err)
	}
	if err := SaveProjectSettings("demo", ProjectSettingsUpdate{Revision: GetProjectConfigDetails("demo")["revision"].(string), ReplyFooter: &value, WorkDir: &dir}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, str := range []string{"# operator comment", "thinking_messages = true # preserve", "[extension]", "external_toggle = true", "reply_footer = true", `work_dir = "/tmp/another"`, "max_messages = 18"} {
		if !strings.Contains(string(data), str) {
			t.Fatalf("lost unchanged metadata or patch: %q", str)
		}
	}
}

func TestAdminSettingsClearDirectoryRemovesOnlyOverride(t *testing.T) {
	writeTestConfig(t, "[[projects]]\nname = \"demo\"\n[projects.agent]\ntype = \"codex\"\n[projects.agent.options]\nwork_dir = \"/tmp/demo\"\nmode = \"suggest\"\n")
	empty := ""
	before := GetProjectConfigDetails("demo")["revision"].(string)
	if err := SaveProjectSettings("demo", ProjectSettingsUpdate{Revision: before, WorkDir: &empty}); err != nil {
		t.Fatal(err)
	}
	got := GetProjectConfigDetails("demo")
	if _, exists := got["work_dir"]; exists || got["mode"] != "suggest" {
		t.Fatal("failed to restore directory default")
	}
}

func TestAdminHistoryIsOptInAndRetainsOtherSettings(t *testing.T) {
	writeTestConfig(t, "language = \"ja\"\n# retain my comment\n")
	for _, enable := range []bool{true, false} {
		old := GetGlobalSettings()
		if old["history_enabled"] == enable {
			t.Fatal("wrong starting state")
		}
		if err := SaveGlobalSettings(GlobalSettingsUpdate{Revision: old["revision"].(string), HistoryEnabled: &enable}); err != nil {
			t.Fatal(err)
		}
		got := GetGlobalSettings()
		if got["history_enabled"] != enable || got["language"] != "ja" {
			t.Fatal("history or unrelated settings changed incorrectly")
		}
	}
}
