package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/config"
)

func writeCCSwitchFixtureDB(t *testing.T, rows [][4]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cc-switch.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`CREATE TABLE providers (id TEXT, app_type TEXT, name TEXT, settings_config TEXT, is_current INTEGER)`); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if _, err := db.Exec(`INSERT INTO providers VALUES (?, ?, ?, ?, 0)`, row[0], row[1], row[2], row[3]); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func writeProviderImportConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	body := `[[projects]]
name = "demo"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "` + filepath.ToSlash(dir) + `"

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-secret"
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProviderImport_ImportsOnlyCodexProviders(t *testing.T) {
	prev := config.ConfigPath
	t.Cleanup(func() { config.ConfigPath = prev })
	cfgPath := writeProviderImportConfig(t)
	db := writeCCSwitchFixtureDB(t, [][4]string{
		{"1", "claude", "Claude Relay", `{"env":{"ANTHROPIC_AUTH_TOKEN":"fixture-claude","ANTHROPIC_BASE_URL":"https://claude.example.com"}}`},
		{"2", "codex", "Codex Relay", `{"auth":{"OPENAI_API_KEY":"fixture-codex"},"config":"model = \"gpt-5.4\"\nbase_url = \"https://codex.example.com/v1\""}`},
	})

	var stdout, stderr bytes.Buffer
	if code := providerImportCommand([]string{"--config", cfgPath, "--db-path", db}, &stdout, &stderr); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	providers, _, err := config.GetProjectProviders("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(providers) != 1 || providers[0].Name != "codex-relay" || providers[0].BaseURL != "https://codex.example.com/v1" || providers[0].Model != "gpt-5.4" {
		t.Fatalf("imported providers = %#v, want only codex-relay", providers)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "claude") || strings.Contains(string(raw), "ANTHROPIC") {
		t.Fatalf("non-Codex provider leaked into config:\n%s", raw)
	}
}

func TestProviderImport_RejectsNonCodexTypeBeforeWriting(t *testing.T) {
	prev := config.ConfigPath
	t.Cleanup(func() { config.ConfigPath = prev })
	cfgPath := writeProviderImportConfig(t)
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	db := writeCCSwitchFixtureDB(t, [][4]string{
		{"1", "claude", "Claude Relay", `{"env":{"ANTHROPIC_AUTH_TOKEN":"fixture-claude"}}`},
	})

	for _, bad := range []string{"claude", "gemini", "all"} {
		var stdout, stderr bytes.Buffer
		code := providerImportCommand([]string{"--config", cfgPath, "--db-path", db, "--type", bad}, &stdout, &stderr)
		if code == 0 || !strings.Contains(stderr.String(), "only codex") {
			t.Fatalf("--type %s: code = %d stderr = %q, want rejection", bad, code, stderr.String())
		}
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("rejected import modified config:\n%s", after)
	}
}

func TestConvertCCSwitchProvider_RejectsNonCodexRows(t *testing.T) {
	if _, err := convertCCSwitchProvider(ccSwitchRow{AppType: "claude", Name: "x", SettingsConfig: `{"env":{"ANTHROPIC_AUTH_TOKEN":"k"}}`}); err == nil {
		t.Fatal("convertCCSwitchProvider accepted a claude row")
	}
	p, err := convertCCSwitchProvider(ccSwitchRow{AppType: "codex", Name: "My Relay", SettingsConfig: `{"auth":{"OPENAI_API_KEY":"k"}}`})
	if err != nil || p.Name != "my-relay" || p.APIKey != "k" {
		t.Fatalf("codex row = %#v, %v", p, err)
	}
}
