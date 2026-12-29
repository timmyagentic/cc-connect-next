package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/identity"
)

func TestSetupDesktopSignInGuidance(t *testing.T) {
	t.Setenv("CODEX_CLI_PATH", "")
	for _, lang := range []core.Language{core.LangEnglish, core.LangChinese, core.LangTraditionalChinese, core.LangJapanese, core.LangSpanish} {
		msg := setupCodexNextStep(lang)
		if !strings.Contains(msg, "ChatGPT") || strings.Contains(msg, "codex login") || !strings.Contains(msg, "feishu setup") {
			t.Errorf("unexpected sign-in instructions: %s", msg)
		}
	}
	t.Setenv("CODEX_CLI_PATH", "/explicit/codex")
	if !strings.Contains(setupCodexNextStep(core.LangEnglish), "codex login") {
		t.Fatal("explicit CLI instructions missing")
	}
}

// Opt in with an existing desktop login. Stop at the QR boundary before any
// registration, config write or service access.
func TestFeishuSetup_DesktopOnlyBeforeRegistration(t *testing.T) {
	if os.Getenv("CC_CODEX_DESKTOP_LOGIN_TEST") != "1" {
		t.Skip("requires a signed-in Codex desktop app, node and lark-cli")
	}
	tools := t.TempDir()
	for _, name := range []string{"node", "lark-cli"} {
		src, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(src, filepath.Join(tools, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", tools+":/usr/bin:/bin")
	t.Setenv("CODEX_CLI_PATH", "")
	if _, err := exec.LookPath("codex"); err == nil {
		t.Fatal("test requires a PATH without codex")
	}
	prev := config.ConfigPath
	t.Cleanup(func() { config.ConfigPath = prev })
	t.Chdir(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	reachedQR := errors.New("registration boundary")
	deps := feishuSetupDeps{
		tools:      realLarkCLIProcess{},
		checkCodex: checkFirstCodex,
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			return nil, reachedQR
		},
	}
	run := func() error {
		var out bytes.Buffer
		return executeFeishuSetup([]string{"--config", path}, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
	}
	if err := run(); !errors.Is(err, reachedQR) {
		t.Fatalf("desktop login preflight failed: %v", err)
	}
	// A CLI on PATH must neither shadow the desktop app nor silently
	// provide a different login after the desktop account is signed out.
	const trap = "#!/bin/sh\ntouch trap-ran\nexit 1\n"
	if err := os.WriteFile(filepath.Join(tools, "codex"), []byte(trap), 0700); err != nil {
		t.Fatal(err)
	}
	if err := run(); !errors.Is(err, reachedQR) {
		t.Fatalf("standalone CLI shadowed the app: %v", err)
	}
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("LANG", "zh_CN.UTF-8")
	if err := run(); err == nil || errors.Is(err, reachedQR) || err.Error() != core.NewI18n(core.LangChinese).Tf(core.MsgSetupDesktopCodex, identity.Command()) {
		t.Fatalf("signed-out desktop must stop before QR and give app instructions: %v", err)
	}
	if _, err := os.Stat("trap-ran"); !os.IsNotExist(err) {
		t.Fatal("setup invoked the CLI on PATH")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("registration wrote a config")
	}
}
