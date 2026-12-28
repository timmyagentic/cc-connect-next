package core

import "testing"

func TestFilterProviderPresetsForAgents_KeepsOnlyRegisteredCodexEntries(t *testing.T) {
	in := &ProviderPresetsResponse{
		Version: 2,
		Providers: []ProviderPreset{
			{
				Name: "multi",
				Agents: map[string]PresetAgentConfig{
					"claudecode": {BaseURL: "https://claude.example", Model: "claude-sonnet"},
					"codex":      {BaseURL: "https://codex.example", Model: "gpt-5.4"},
					"gemini":     {BaseURL: "https://gemini.example", Model: "gemini-pro"},
				},
			},
			{
				Name: "claude-only",
				Agents: map[string]PresetAgentConfig{
					"claudecode": {BaseURL: "https://claude-only.example", Model: "claude-opus"},
				},
			},
		},
	}

	got := filterProviderPresetsForAgents(in, []string{"codex"})
	if len(got.Providers) != 1 || got.Providers[0].Name != "multi" {
		t.Fatalf("filtered providers = %#v, want only multi", got.Providers)
	}
	if len(got.Providers[0].Agents) != 1 {
		t.Fatalf("agents = %#v, want only codex", got.Providers[0].Agents)
	}
	if ac := got.Providers[0].AgentConfig("codex"); ac == nil || ac.Model != "gpt-5.4" {
		t.Fatalf("codex config = %#v", ac)
	}
	if got.Providers[0].SupportsAgent("claudecode") || got.Providers[0].SupportsAgent("gemini") {
		t.Fatalf("non-codex agents leaked: %#v", got.Providers[0].Agents)
	}
}
