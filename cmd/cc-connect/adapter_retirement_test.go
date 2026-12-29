package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareLegacyMigration_RejectsRetiredRunAsBeforeWrites(t *testing.T) {
	cases := []struct {
		name string
		toml string
	}{
		{
			name: "project run_as_user",
			toml: `[[projects]]
name = "isolated"
run_as_user = "agent-user"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`,
		},
		{
			name: "project run_as_env",
			toml: `[[projects]]
name = "isolated"
run_as_env = ["CUSTOM_VAR"]
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`,
		},
		{
			name: "nested agent options run_as_user",
			toml: `[[projects]]
name = "isolated"
[projects.agent]
type = "codex"
[projects.agent.options]
run_as_user = "agent-user"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`,
		},
		{
			name: "nested agent options run_as_env",
			toml: `[[projects]]
name = "isolated"
[projects.agent]
type = "codex"
[projects.agent.options]
run_as_env = ["CUSTOM_VAR"]
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, ".cc-connect")
			target := filepath.Join(root, ".codex-on-lark")
			writeMigrationFixture(t, filepath.Join(source, "config.toml"), tc.toml)

			_, err := prepareLegacyMigration(migrationOptions{
				Source:        source,
				Target:        target,
				Home:          root,
				SourceVersion: "auto",
				DryRun:        true,
			})
			if err == nil {
				t.Fatalf("prepareLegacyMigration(%s) succeeded, want fail-closed error", tc.name)
			}
			lower := strings.ToLower(err.Error())
			if !strings.Contains(lower, "not supported") || !strings.Contains(lower, "os user") {
				t.Fatalf("prepareLegacyMigration(%s) error = %q, want unsupported + dedicated OS user guidance", tc.name, err.Error())
			}
			if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
				t.Fatalf("target %s was created after fail-closed rejection: %v", target, statErr)
			}
		})
	}
}

func TestDoctorUsage_ExcludesRetiredUserIsolation(t *testing.T) {
	if strings.Contains(doctorUsage, "user-isolation") || strings.Contains(doctorUsage, "run_as_user") {
		t.Fatalf("doctorUsage still advertises retired user-isolation:\n%s", doctorUsage)
	}
}

func TestWebLocales_ValidJSONAndNoRemovedIMOrClaudeSkillHints(t *testing.T) {
	localesDir := filepath.Join("..", "..", "web", "src", "i18n", "locales")
	entries, err := os.ReadDir(localesDir)
	if err != nil {
		t.Fatalf("read web locales dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("no web locale files found")
	}

	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(localesDir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("invalid JSON in %s: %v", entry.Name(), err)
		}
		text := string(raw)
		for _, forbidden := range []string{".claude/skills", `"weixinLabel"`, `"scanWeixin"`, `"allowFromHintTelegram"`, `"thinkingDefault"`} {
			if strings.Contains(text, forbidden) {
				t.Errorf("%s still contains retired trace %s", entry.Name(), forbidden)
			}
		}
		skills, _ := doc["skills"].(map[string]any)
		hint, _ := skills["noSkillsHint"].(string)
		if !strings.Contains(hint, ".codex/skills") || !strings.Contains(hint, ".agents/skills") {
			t.Errorf("%s skills.noSkillsHint = %q, want .codex/skills and .agents/skills", entry.Name(), hint)
		}
	}
}
