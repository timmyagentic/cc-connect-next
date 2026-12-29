package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
	"github.com/timmyagentic/cc-connect-next/internal/appfeatures"
	"github.com/timmyagentic/cc-connect-next/internal/transition"
)

type bridgeProbe struct {
	calls  []string
	broken bool
}

func (b *bridgeProbe) LookPath(name string) (string, error) { return name, nil }
func (b *bridgeProbe) Run(_ context.Context, name string, args []string, stdin string, _ ...string) (string, string, error) {
	if name != "lark-cli" || stdin != "" {
		return "", "", fmt.Errorf("unexpected command")
	}
	a := strings.Join(args, " ")
	b.calls = append(b.calls, a)
	switch a {
	case "skills list --json":
		return `{"ok":true,"data":{"skills":[{"name":"lark-doc"}]}}`, "", nil
	case "skills read lark-doc --json":
		if b.broken {
			return `{"ok":false}`, "", nil
		}
		return `{"skill":"lark-doc","content":"test"}`, "", nil
	}
	return "", "", fmt.Errorf("unexpected command")
}

func bridgeConfig(t *testing.T, extra string) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(home)
	path := filepath.Join(home, ".cc-connect-next", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_CLI_PATH", bin)
	text := `language = "en"
[[projects]]
name="demo"
[projects.agent]
type="codex"
[[projects.platforms]]
type="feishu"
[projects.platforms.options]
app_id="cli_abc"
app_secret="private-test-canary"
` + extra
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return home, path
}

func TestTransitionCheckIsReadOnlyAndChecksAllProjects(t *testing.T) {
	for _, tc := range []struct {
		extra  string
		broken bool
		want   core.MsgKey
	}{
		{"", false, ""}, {"", true, core.MsgBridgeLark},
		{"\n[[projects]]\nname='other'\n[projects.agent]\ntype='claudecode'\n[[projects.platforms]]\ntype='feishu'\n", false, core.MsgBridgeAdapter},
		{"\n[[projects.platforms]]\ntype='telegram'\n", false, core.MsgBridgeAdapter},
	} {
		t.Run(string(tc.want), func(t *testing.T) {
			home, path := bridgeConfig(t, tc.extra)
			before, _ := os.ReadFile(path)
			b := &bridgeProbe{broken: tc.broken}
			report := inspectTransition(context.Background(), "", b)
			if tc.want == "" && len(report.issues) != 0 || tc.want != "" && !slices.Contains(report.issues, tc.want) {
				t.Fatal(report.issues)
			}
			if tc.want == core.MsgBridgeAdapter && len(b.calls) > 0 {
				t.Fatal("probed on incompatible config")
			}
			if tc.want == "" && len(b.calls) != 2 {
				t.Fatal(b.calls)
			}
			var out strings.Builder
			report.show(&out)
			if strings.Contains(out.String(), "private-test-canary") {
				t.Fatal("exposed secrets")
			}
			after, _ := os.ReadFile(path)
			if string(after) != string(before) {
				t.Fatal("config changed")
			}
			for _, dir := range []string{transition.RecoveryDir, ".codex-on-lark"} {
				if _, err := os.Lstat(filepath.Join(home, dir)); !os.IsNotExist(err) {
					t.Fatal(dir)
				}
			}
		})
	}
}

func TestTransitionRefusesConflictingHomesAndMissingExecutable(t *testing.T) {
	home, path := bridgeConfig(t, "")
	if err := os.Mkdir(filepath.Join(home, ".codex-on-lark"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_CLI_PATH", filepath.Join(home, "missing"))
	got := inspectTransition(context.Background(), path, &bridgeProbe{})
	for _, want := range []core.MsgKey{core.MsgBridgeConflict, core.MsgBridgeCodex} {
		if !slices.Contains(got.issues, want) {
			t.Fatal(got.issues)
		}
	}
}

func TestTransitionAliasNeverReplacesAnInstallation(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("Unix symlink")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	old := filepath.Join(dir, "cc-connect-next")
	next := filepath.Join(dir, "codex-on-lark")
	inst := appfeatures.Installation{Kind: appfeatures.InstallStandalone, ExecutablePath: old}
	for _, p := range []string{old, next} {
		if err := os.WriteFile(p, []byte(p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := transitionAlias(inst); err == nil {
		t.Fatal("overwrote another installation")
	}
	b, _ := os.ReadFile(next)
	if string(b) != next {
		t.Fatal("clobbered")
	}
	if err := os.Remove(next); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := transitionAlias(inst); err != nil || !samePath(next, old) {
			t.Fatal(err)
		}
	}
}

func TestTransitionRequiresAllOriginalBotIdentitiesOnline(t *testing.T) {
	_, path := bridgeConfig(t, `
[[projects.platforms]]
type="lark"
[projects.platforms.options]
app_id="cli_second"
`)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	health := core.RuntimeHealth{Ready: true, Projects: []core.RuntimeProjectHealth{{Name: "demo", Ready: true, Platforms: []core.RuntimePlatformHealth{
		{Name: "lark", State: core.RuntimePlatformReady, BindingFingerprint: core.BindingFingerprint("cli_second")},
		{Name: "feishu", State: core.RuntimePlatformReady, BindingFingerprint: core.BindingFingerprint("cli_abc")},
	}}}}
	if !transitionBindingsReady(cfg, health) {
		t.Fatal("order should not matter")
	}
	health.Projects[0].Platforms[0].BindingFingerprint = core.BindingFingerprint("other")
	if transitionBindingsReady(cfg, health) {
		t.Fatal("wrong app accepted")
	}
	health.Projects[0].Platforms = health.Projects[0].Platforms[1:]
	if transitionBindingsReady(cfg, health) {
		t.Fatal("missing app accepted")
	}
}
