package core

import (
	"context"
	"strings"
	"testing"
)

func TestI18n_HelpAndSkillsUseCodexDirectories(t *testing.T) {
	for _, lang := range []Language{LangEnglish, LangChinese, LangTraditionalChinese, LangJapanese, LangSpanish} {
		i18n := NewI18n(lang)
		for _, key := range []MsgKey{MsgHelp, MsgSkillsEmpty} {
			text := i18n.T(key)
			if strings.Contains(text, ".claude/") {
				t.Errorf("lang=%s key=%s still mentions .claude/: %s", lang, key, text)
			}
			if !strings.Contains(text, ".codex/skills") || !strings.Contains(text, ".agents/skills") {
				t.Errorf("lang=%s key=%s should reference .codex/skills and .agents/skills: %s", lang, key, text)
			}
		}
		helpText := i18n.T(MsgHelp)
		if strings.Contains(helpText, "default / edit / plan / yolo") {
			t.Errorf("lang=%s MsgHelp still advertises removed Claude permission modes", lang)
		}
		if !strings.Contains(helpText, "suggest / auto-edit / full-auto / yolo") {
			t.Errorf("lang=%s MsgHelp missing Codex permission modes", lang)
		}
	}
}

func TestAgentSystemPrompt_NoRemovedIMOrAgentExamples(t *testing.T) {
	prompt := AgentSystemPrompt()
	for _, forbidden := range []string{"Telegram", `"gemini"`, `"gemini-bot"`} {
		if strings.Contains(prompt, forbidden) {
			t.Errorf("AgentSystemPrompt() still contains legacy example %q", forbidden)
		}
	}
}

func TestDoctorNetworkProbes_ExcludesAnthropicAndKeepsOpenAI(t *testing.T) {
	var dialed []string
	var headed []string

	results := checkNetworkWith(
		context.Background(),
		func(_ context.Context, addr string) error {
			dialed = append(dialed, addr)
			return nil
		},
		func(_ context.Context, url string) (int, error) {
			headed = append(headed, url)
			return 200, nil
		},
	)

	if len(dialed) != 1 || dialed[0] != "api.openai.com:443" {
		t.Fatalf("TCP dialed endpoints = %v, want [api.openai.com:443]", dialed)
	}
	if len(headed) != 1 || headed[0] != "https://api.openai.com" {
		t.Fatalf("HTTPS HEAD endpoints = %v, want [https://api.openai.com]", headed)
	}

	formatted := FormatDoctorResults(results, NewI18n(LangEnglish))
	if strings.Contains(strings.ToLower(formatted), "anthropic") {
		t.Fatalf("doctor output still mentions Anthropic:\n%s", formatted)
	}
	if !strings.Contains(formatted, "API (OpenAI)") || !strings.Contains(formatted, "HTTPS (OpenAI)") {
		t.Fatalf("doctor output missing OpenAI diagnostics:\n%s", formatted)
	}
}

func TestValidateAgentOptions_RejectsRetiredRunAsOptions(t *testing.T) {
	const agentName = "runas-retired-validation-test-agent"
	RegisterAgent(agentName, func(opts map[string]any) (Agent, error) {
		return &stubAgent{}, nil
	})

	rejected := []struct {
		name string
		opts map[string]any
	}{
		{name: "run_as_user string", opts: map[string]any{"run_as_user": "alice"}},
		{name: "run_as_env string slice", opts: map[string]any{"run_as_env": []string{"CUSTOM_VAR"}}},
		{name: "run_as_env any slice", opts: map[string]any{"run_as_env": []any{"CUSTOM_VAR"}}},
		{name: "run_as_user non-string", opts: map[string]any{"run_as_user": true}},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateAgentOptions(agentName, tc.opts)
			if err == nil {
				t.Fatalf("ValidateAgentOptions(%v) succeeded, want fail-closed error", tc.opts)
			}
			lower := strings.ToLower(err.Error())
			if !strings.Contains(lower, "not supported") || !strings.Contains(lower, "os user") {
				t.Fatalf("error = %q, want unsupported + dedicated OS user guidance", err.Error())
			}
		})
	}

	allowed := []map[string]any{
		{},
		{"run_as_user": ""},
		{"run_as_user": "   "},
		{"run_as_env": []string{}},
		{"run_as_env": []any{}},
	}
	for _, opts := range allowed {
		if err := ValidateAgentOptions(agentName, opts); err != nil {
			t.Fatalf("ValidateAgentOptions(%v) unexpectedly failed: %v", opts, err)
		}
	}
}
