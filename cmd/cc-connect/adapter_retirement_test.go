package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareLegacyMigration_RejectsRetiredRunAsBeforeWrites(t *testing.T) {
	t.Setenv("EMPTY_MIGRATE_OS_USER", "")

	cases := []struct {
		name      string
		toml      string
		forbidden []string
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
			forbidden: []string{"agent-user"},
		},
		{
			name: "project run_as_user missing env placeholder",
			toml: `[[projects]]
name = "isolated"
run_as_user = "${MISSING_MIGRATE_OS_USER}"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`,
			forbidden: []string{"MISSING_MIGRATE_OS_USER"},
		},
		{
			name: "project run_as_user empty env placeholder",
			toml: `[[projects]]
name = "isolated"
run_as_user = "${EMPTY_MIGRATE_OS_USER}"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`,
			forbidden: []string{"EMPTY_MIGRATE_OS_USER"},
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
			forbidden: []string{"CUSTOM_VAR"},
		},
		{
			name: "project run_as_env missing env placeholder",
			toml: `[[projects]]
name = "isolated"
run_as_env = ["${MISSING_MIGRATE_RUNAS_ENV}"]
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`,
			forbidden: []string{"MISSING_MIGRATE_RUNAS_ENV"},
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
			forbidden: []string{"agent-user"},
		},
		{
			name: "nested agent options run_as_user missing env placeholder",
			toml: `[[projects]]
name = "isolated"
[projects.agent]
type = "codex"
[projects.agent.options]
run_as_user = "${MISSING_MIGRATE_OS_USER}"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`,
			forbidden: []string{"MISSING_MIGRATE_OS_USER"},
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
			forbidden: []string{"CUSTOM_VAR"},
		},
		{
			name: "nested agent options run_as_env missing env placeholder",
			toml: `[[projects]]
name = "isolated"
[projects.agent]
type = "codex"
[projects.agent.options]
run_as_env = ["${MISSING_MIGRATE_RUNAS_ENV}"]
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`,
			forbidden: []string{"MISSING_MIGRATE_RUNAS_ENV"},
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
			for _, secret := range tc.forbidden {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("prepareLegacyMigration(%s) error echoed raw value %q: %q", tc.name, secret, err.Error())
				}
			}
			if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
				t.Fatalf("target %s was created after fail-closed rejection: %v", target, statErr)
			}
		})
	}
}

func TestPrepareLegacyMigration_AllowsExplicitEmptyRunAsLiterals(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, ".cc-connect")
	target := filepath.Join(root, ".codex-on-lark")
	writeMigrationFixture(t, filepath.Join(source, "config.toml"), `[[projects]]
name = "empty-runas"
run_as_user = ""
run_as_env = []
[projects.agent]
type = "codex"
[projects.agent.options]
run_as_user = ""
run_as_env = []
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`)

	plan, err := prepareLegacyMigration(migrationOptions{
		Source:        source,
		Target:        target,
		Home:          root,
		SourceVersion: "auto",
		DryRun:        true,
	})
	if err != nil {
		t.Fatalf("prepareLegacyMigration with explicit empty run_as literals failed: %v", err)
	}
	if plan == nil || len(plan.Main.Files) == 0 {
		t.Fatal("expected migration plan covering config.toml")
	}
}

func TestMigrateLegacyData_PreservesInertLegacyProviderThinkingAndRejectsUnknownKeys(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, ".cc-connect")
	target := filepath.Join(root, ".codex-on-lark")
	raw := `[[providers]]
name = "relay"
api_key = "sk-fixture"
base_url = "https://relay.example.com/v1"
model = "gpt-5.4"
thinking = "disabled"

[[projects]]
name = "codex-demo"
[projects.agent]
type = "codex"
provider_refs = ["relay"]

[[projects.agent.providers]]
name = "inline-relay"
api_key = "sk-inline"
base_url = "https://inline.example.com/v1"
model = "gpt-5.3-codex"
thinking = "enabled"

[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`
	writeMigrationFixture(t, filepath.Join(source, "config.toml"), raw)

	if _, err := migrateLegacyDataWithOptions(migrationOptions{
		Source:        source,
		Target:        target,
		Home:          root,
		SourceVersion: "auto",
	}); err != nil {
		t.Fatalf("migrateLegacyDataWithOptions() with legacy provider thinking failed: %v", err)
	}
	migrated, err := os.ReadFile(filepath.Join(target, "config.toml"))
	if err != nil {
		t.Fatalf("read migrated config.toml: %v", err)
	}
	text := string(migrated)
	if !strings.Contains(text, `thinking = "disabled"`) || !strings.Contains(text, `thinking = "enabled"`) {
		t.Fatalf("migrated config.toml lost inert legacy thinking fields:\n%s", text)
	}

	// Genuine unknown top-level and provider keys must still fail migration preflight before writes.
	for _, tc := range []struct {
		name    string
		content string
	}{
		{
			name:    "unknown top-level key",
			content: "unknown_top_key = \"nope\"\n\n" + raw,
		},
		{
			name:    "unknown provider key",
			content: strings.Replace(raw, `thinking = "disabled"`, "thinking = \"disabled\"\nbogus_provider_key = \"nope\"", 1),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			badRoot := t.TempDir()
			badSource := filepath.Join(badRoot, ".cc-connect")
			badTarget := filepath.Join(badRoot, ".codex-on-lark")
			writeMigrationFixture(t, filepath.Join(badSource, "config.toml"), tc.content)
			if _, err := prepareLegacyMigration(migrationOptions{
				Source:        badSource,
				Target:        badTarget,
				Home:          badRoot,
				SourceVersion: "auto",
				DryRun:        true,
			}); err == nil || !strings.Contains(err.Error(), "unsupported settings") {
				t.Fatalf("%s: error = %v, want unsupported settings failure", tc.name, err)
			}
			if _, statErr := os.Stat(badTarget); !os.IsNotExist(statErr) {
				t.Fatalf("%s: bad target was written after unknown key failure: %v", tc.name, statErr)
			}
		})
	}
}

func TestDoctorCLI_RejectsRetiredUserIsolationInAllArgOrders(t *testing.T) {
	missingCfg := filepath.Join(t.TempDir(), "does-not-exist.toml")
	cases := []struct {
		name string
		argv []string
	}{
		{name: "direct subcommand", argv: []string{"doctor", "user-isolation"}},
		{name: "doctor then --config space then subcommand", argv: []string{"doctor", "--config", missingCfg, "user-isolation"}},
		{name: "doctor then --config= then subcommand", argv: []string{"doctor", "--config=" + missingCfg, "user-isolation"}},
		{name: "leading --config space then doctor then subcommand", argv: []string{"--config", missingCfg, "doctor", "user-isolation"}},
		{name: "leading --config= then doctor then subcommand", argv: []string{"--config=" + missingCfg, "doctor", "user-isolation"}},
		{name: "doctor then --project then subcommand", argv: []string{"doctor", "--project", "demo", "user-isolation"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			normalized := normalizeLeadingConfigDoctorArgs(tc.argv)
			if len(normalized) == 0 || normalized[0] != "doctor" {
				t.Fatalf("normalized argv = %v, want leading doctor", normalized)
			}
			var stdout, stderr bytes.Buffer
			healthCalled := false
			code := dispatchDoctor(normalized[1:], &stdout, &stderr, func(_, _ string) int {
				healthCalled = true
				return 0
			})
			if code != 2 {
				t.Fatalf("exit code = %d, want 2 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
			}
			if healthCalled {
				t.Fatal("health check was invoked for retired user-isolation subcommand")
			}
			if !strings.Contains(stderr.String(), `unknown doctor subcommand "user-isolation"`) {
				t.Fatalf("stderr = %q, want unknown doctor subcommand message", stderr.String())
			}
			if strings.Contains(stderr.String(), "cannot read config") {
				t.Fatalf("stderr tried to read config before rejecting subcommand: %q", stderr.String())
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
