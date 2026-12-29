package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestLoad_RejectsRetiredRunAsUserAndEnvFailClosed(t *testing.T) {
	t.Setenv("EMPTY_OS_USER", "")
	t.Setenv("SET_OS_USER", "secret-user-name")

	cases := []struct {
		name      string
		toml      string
		forbidden []string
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
			forbidden: []string{"alice"},
		},
		{
			name: "project run_as_user missing env placeholder",
			toml: `[[projects]]
name = "demo"
run_as_user = "${MISSING_OS_USER_FOR_TEST}"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
`,
			forbidden: []string{"MISSING_OS_USER_FOR_TEST"},
		},
		{
			name: "project run_as_user empty env placeholder",
			toml: `[[projects]]
name = "demo"
run_as_user = "${EMPTY_OS_USER}"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
`,
			forbidden: []string{"EMPTY_OS_USER"},
		},
		{
			name: "project run_as_user set env placeholder never echoes value",
			toml: `[[projects]]
name = "demo"
run_as_user = "${SET_OS_USER}"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
`,
			forbidden: []string{"secret-user-name", "SET_OS_USER"},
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
			forbidden: []string{"CUSTOM_VAR"},
		},
		{
			name: "project run_as_env missing env placeholder",
			toml: `[[projects]]
name = "demo"
run_as_env = ["${MISSING_RUNAS_ENV_FOR_TEST}"]
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
`,
			forbidden: []string{"MISSING_RUNAS_ENV_FOR_TEST"},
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
			forbidden: []string{"alice"},
		},
		{
			name: "nested agent options run_as_user missing env placeholder",
			toml: `[[projects]]
name = "demo"
[projects.agent]
type = "codex"
[projects.agent.options]
run_as_user = "${MISSING_OS_USER_FOR_TEST}"
[[projects.platforms]]
type = "feishu"
`,
			forbidden: []string{"MISSING_OS_USER_FOR_TEST"},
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
			forbidden: []string{"CUSTOM_VAR"},
		},
		{
			name: "nested agent options run_as_env missing env placeholder",
			toml: `[[projects]]
name = "demo"
[projects.agent]
type = "codex"
[projects.agent.options]
run_as_env = ["${MISSING_RUNAS_ENV_FOR_TEST}"]
[[projects.platforms]]
type = "feishu"
`,
			forbidden: []string{"MISSING_RUNAS_ENV_FOR_TEST"},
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
				for _, secret := range tc.forbidden {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("%s(%s) error echoed raw value %q: %q", loader.name, tc.name, secret, err.Error())
					}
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

func TestLoad_AllowsEmptyAndOmittedRunAsFields(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{
			name: "omitted",
			raw: `[[projects]]
name = "demo"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
`,
		},
		{
			name: "explicit empty literals",
			raw: `[[projects]]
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
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err != nil {
				t.Fatalf("Load(%s) failed: %v", tc.name, err)
			}
			if _, err := LoadPermissive(path); err != nil {
				t.Fatalf("LoadPermissive(%s) failed: %v", tc.name, err)
			}
		})
	}
}

func TestLoad_PreservesInertLegacyProviderThinkingWithoutRelaxingUnknownKeys(t *testing.T) {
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

[[projects.agent.providers]]
name = "inline-relay"
api_key = "sk-inline"
base_url = "https://inline.example.com/v1"
model = "gpt-5.3-codex"
thinking = "enabled"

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
	if len(cfg.UnknownConfigKeys) != 0 {
		t.Fatalf("UnknownConfigKeys = %v, want empty for inert legacy provider thinking", cfg.UnknownConfigKeys)
	}
	if len(cfg.Providers) != 1 {
		t.Fatalf("providers = %d, want 1", len(cfg.Providers))
	}
	p := cfg.Providers[0]
	if p.Name != "relay" || p.APIKey != "sk-fixture" || p.BaseURL != "https://relay.example.com/v1" || p.Model != "gpt-5.4" || p.Env["CUSTOM_FLAG"] != "1" || p.Codex == nil || p.Codex.WireAPI != "responses" {
		t.Fatalf("provider fields not preserved: %+v", p)
	}

	// Genuine unknown keys must still be flagged as unknown.
	unknownRaw := raw + "\n[providers.extra_bogus]\nfoo = \"bar\"\n"
	unknownPath := filepath.Join(t.TempDir(), "unknown.toml")
	if err := os.WriteFile(unknownPath, []byte(unknownRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	unknownCfg, err := Load(unknownPath)
	if err != nil {
		t.Fatalf("Load(unknown) error = %v", err)
	}
	if len(unknownCfg.UnknownConfigKeys) == 0 {
		t.Fatal("genuine unknown provider key was not reported in UnknownConfigKeys")
	}
}

func TestProviderConfigWriteRoundtrip_PreservesInertLegacyThinking(t *testing.T) {
	initial := `[[providers]]
name = "relay"
api_key = "sk-fixture"
base_url = "https://relay.example.com/v1"
model = "gpt-5.4"
thinking = "disabled"

[providers.codex]
wire_api = "responses"

[[projects]]
name = "demo"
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
`
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	prevPath := ConfigPath
	ConfigPath = path
	t.Cleanup(func() { ConfigPath = prevPath })

	assertPersistedThinking := func(step, wantGlobal, wantInline string) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: read config: %v", step, err)
		}
		var doc struct {
			Providers []struct {
				Name     string `toml:"name"`
				Thinking string `toml:"thinking"`
				Model    string `toml:"model"`
			} `toml:"providers"`
			Projects []struct {
				Name  string `toml:"name"`
				Agent struct {
					Providers []struct {
						Name     string `toml:"name"`
						Thinking string `toml:"thinking"`
					} `toml:"providers"`
				} `toml:"agent"`
			} `toml:"projects"`
		}
		if err := toml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: unmarshal persisted config: %v", step, err)
		}
		gotGlobal := ""
		for _, p := range doc.Providers {
			if p.Name == "relay" {
				gotGlobal = p.Thinking
			}
		}
		gotInline := ""
		for _, proj := range doc.Projects {
			if proj.Name == "demo" {
				for _, p := range proj.Agent.Providers {
					if p.Name == "inline-relay" {
						gotInline = p.Thinking
					}
				}
			}
		}
		if gotGlobal != wantGlobal || gotInline != wantInline {
			t.Fatalf("%s: persisted thinking = (global=%q, inline=%q), want (%q, %q)\n%s",
				step, gotGlobal, gotInline, wantGlobal, wantInline, string(raw))
		}
	}

	// 1. Adding an unrelated global provider must preserve both existing thinking fields.
	if err := AddGlobalProvider(ProviderConfig{
		Name:    "other-global",
		APIKey:  "sk-other",
		BaseURL: "https://other.example.com/v1",
		Model:   "gpt-5.4",
	}); err != nil {
		t.Fatalf("AddGlobalProvider() error = %v", err)
	}
	assertPersistedThinking("after AddGlobalProvider", "disabled", "enabled")

	// 2. Updating the same global provider by name (API/Web save path omits thinking)
	// must update editable fields without dropping its inert legacy thinking value.
	if err := UpdateGlobalProvider("relay", ProviderConfig{
		Name:    "relay",
		APIKey:  "sk-updated",
		BaseURL: "https://relay-v2.example.com/v1",
		Model:   "gpt-5.4-mini",
		Codex:   &CodexProviderConfig{WireAPI: "responses"},
	}); err != nil {
		t.Fatalf("UpdateGlobalProvider() error = %v", err)
	}
	assertPersistedThinking("after UpdateGlobalProvider", "disabled", "enabled")

	// 3. Adding an unrelated project inline provider must preserve both thinking fields.
	if err := AddProviderToConfig("demo", ProviderConfig{
		Name:    "other-inline",
		APIKey:  "sk-other-inline",
		BaseURL: "https://other-inline.example.com/v1",
	}); err != nil {
		t.Fatalf("AddProviderToConfig() error = %v", err)
	}
	assertPersistedThinking("after AddProviderToConfig", "disabled", "enabled")

	// Verify updated fields on "relay" survived all round-trips.
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() after round-trips error = %v", err)
	}
	foundUpdated := false
	for _, p := range cfg.Providers {
		if p.Name == "relay" {
			foundUpdated = p.APIKey == "sk-updated" && p.BaseURL == "https://relay-v2.example.com/v1" && p.Model == "gpt-5.4-mini" && p.Codex != nil && p.Codex.WireAPI == "responses"
		}
	}
	if !foundUpdated {
		t.Fatalf("updated provider fields lost after round-trip: %+v", cfg.Providers)
	}
}

func TestCapabilityCatalog_ExcludesRetiredRunAsAndProviderThinking(t *testing.T) {
	catalog := CapabilityCatalog("v-test")
	forbidden := map[string]bool{
		"projects.run_as_user":               true,
		"projects.run_as_env":                true,
		"providers.thinking":                 true,
		"projects.agent.providers.thinking":  true,
		"projects.agent.options.run_as_user": true,
		"projects.agent.options.run_as_env":  true,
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
