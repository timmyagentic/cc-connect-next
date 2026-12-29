package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad_RejectsRetiredRunAsUserAndEnvFailClosed(t *testing.T) {
	cases := []struct {
		name string
		toml string
	}{
		{
			name: "project run_as_user",
			toml: `[[projects]]
name = "demo"
run_as_user = "alice"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
`,
		},
		{
			name: "project run_as_env",
			toml: `[[projects]]
name = "demo"
run_as_env = ["CUSTOM_VAR"]
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
`,
		},
		{
			name: "nested agent options run_as_user",
			toml: `[[projects]]
name = "demo"
[projects.agent]
type = "codex"
[projects.agent.options]
run_as_user = "alice"
[[projects.platforms]]
type = "feishu"
`,
		},
		{
			name: "nested agent options run_as_env",
			toml: `[[projects]]
name = "demo"
[projects.agent]
type = "codex"
[projects.agent.options]
run_as_env = ["CUSTOM_VAR"]
[[projects.platforms]]
type = "feishu"
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tc.toml), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, loader := range []struct {
				name string
				fn   func(string) (*Config, error)
			}{
				{name: "Load", fn: Load},
				{name: "LoadPermissive", fn: LoadPermissive},
			} {
				_, err := loader.fn(path)
				if err == nil {
					t.Fatalf("%s(%s) succeeded, want fail-closed error", loader.name, tc.name)
				}
				lower := strings.ToLower(err.Error())
				if !strings.Contains(lower, "not supported") || !strings.Contains(lower, "os user") {
					t.Fatalf("%s(%s) error = %q, want clear unsupported + dedicated OS user guidance", loader.name, tc.name, err.Error())
				}
			}
			gotRaw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotRaw) != tc.toml {
				t.Fatalf("config file was modified on rejected load")
			}
		})
	}
}

func TestLoad_AllowsEmptyRunAsFields(t *testing.T) {
	raw := `[[projects]]
name = "demo"
run_as_user = ""
run_as_env = []
[projects.agent]
type = "codex"
[projects.agent.options]
run_as_user = ""
run_as_env = []
[[projects.platforms]]
type = "feishu"
`
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("Load() with explicit empty run_as fields failed: %v", err)
	}
}

func TestLoad_PreservesLegacyProviderConfigWithRemovedThinkingField(t *testing.T) {
	raw := `[[providers]]
name = "relay"
api_key = "sk-fixture"
base_url = "https://relay.example.com/v1"
model = "gpt-5.4"
thinking = "disabled"

[providers.env]
CUSTOM_FLAG = "1"

[providers.codex]
wire_api = "responses"

[[projects]]
name = "demo"
[projects.agent]
type = "codex"
provider_refs = ["relay"]
[[projects.platforms]]
type = "feishu"
`
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(cfg.Providers) != 1 {
		t.Fatalf("providers = %d, want 1", len(cfg.Providers))
	}
	p := cfg.Providers[0]
	if p.Name != "relay" || p.APIKey != "sk-fixture" || p.BaseURL != "https://relay.example.com/v1" || p.Model != "gpt-5.4" || p.Env["CUSTOM_FLAG"] != "1" || p.Codex == nil || p.Codex.WireAPI != "responses" {
		t.Fatalf("provider fields not preserved: %+v", p)
	}
	foundUnknown := false
	for _, key := range cfg.UnknownConfigKeys {
		if key == "providers.thinking" {
			foundUnknown = true
			break
		}
	}
	if !foundUnknown {
		t.Fatalf("UnknownConfigKeys = %v, want providers.thinking reported as retired/unknown", cfg.UnknownConfigKeys)
	}
	gotRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotRaw) != raw {
		t.Fatalf("config.toml was unexpectedly rewritten on load")
	}
}

func TestCapabilityCatalog_ExcludesRetiredRunAsAndProviderThinking(t *testing.T) {
	catalog := CapabilityCatalog("v-test")
	forbidden := map[string]bool{
		"projects.run_as_user":                 true,
		"projects.run_as_env":                  true,
		"providers.thinking":                   true,
		"projects.agent.providers.thinking":    true,
		"projects.agent.options.run_as_user":   true,
		"projects.agent.options.run_as_env":    true,
	}
	for _, opt := range catalog.Options {
		if forbidden[opt.Path] {
			t.Errorf("CapabilityCatalog still advertises retired option %q", opt.Path)
		}
	}
	for _, capGroup := range catalog.Capabilities {
		for _, p := range capGroup.Paths {
			if forbidden[p] {
				t.Errorf("Capability group %q still references retired path %q", capGroup.ID, p)
			}
		}
	}
}
