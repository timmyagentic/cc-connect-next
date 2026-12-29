package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestManagementBotChecksLoginIsNotVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script fixture")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
printf '%s\n' "$*" >> invocations
case "$*" in
  --version) echo "codex-cli 0.177.0";;
  'login status') echo 'private account details' >&2; [ "$CODEX_HOME" = "$PWD" ] && [ -e signed-in ];;
  *) exit 3;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &Agent{cmd: bin, workDir: dir, codexHome: dir}
	checks := a.ManagementBotChecks(t.Context())
	data, _ := json.Marshal(checks)
	if checks[0].State != "ok" || checks[1].State != "error" || strings.Contains(string(data), "private") {
		t.Fatalf("incorrect diagnosis: %s", data)
	}
	if err := os.WriteFile(filepath.Join(dir, "signed-in"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := a.ManagementBotChecks(t.Context()); got[1].State != "ok" {
		t.Fatalf("signed-in check failed: %+v", got)
	}
	a.backend, a.appServerURL = "app_server", "ws://invalid.example"
	if got := a.ManagementBotChecks(t.Context()); got[0].State != "unknown" || got[1].State != "unknown" {
		t.Fatalf("remote server inherited local status: %+v", got)
	}
	calls, err := os.ReadFile(filepath.Join(dir, "invocations"))
	if err != nil || string(calls) != "--version\nlogin status\n--version\nlogin status\n" {
		t.Fatalf("unexpected calls %q: %v", calls, err)
	}
	a.backend, a.appServerURL = "exec", ""
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := a.ManagementBotChecks(ctx); got[0].State != "unknown" || got[1].State != "skipped" {
		t.Fatalf("canceled probe: %+v", got)
	}
}

func TestManagementBotUnrecognizedRuntimeCannotProveLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script fixture")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho unrelated-tool\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	a := &Agent{cmd: bin, workDir: dir}
	if got := a.ManagementBotChecks(t.Context()); got[0].State == "ok" || got[1].State == "ok" {
		t.Fatalf("an unrelated executable was reported as logged in: %+v", got)
	}
}
