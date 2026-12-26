package codex

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/internal/privacyguard"
)

func TestDesktopPrivacyCandidate(t *testing.T) {
	const version = "codex-cli 0.180.0-alpha.5.1"
	bin := filepath.Join("/Applications/ChatGPT.app", modernCodexLayout)
	if !desktopPrivacyCandidate(bin, version) {
		t.Fatal("the tested desktop build should reach signature verification")
	}
	for _, other := range []string{"codex-cli 0.162.0", "codex-cli 0.180.0-alpha.5.2", version + "-custom", "unknown"} {
		if desktopPrivacyCandidate(bin, other) {
			t.Fatalf("accepted untested version %q", other)
		}
	}
	if desktopPrivacyCandidate(filepath.Join(t.TempDir(), modernCodexLayout), version) {
		t.Fatal("trusted a lookalike application directory")
	}
}

func TestSetupCompatibilityBeforePrivacyInitialization(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS setup only")
	}
	if privacyguard.Active() {
		t.Fatal("setup must not need a configured privacy guard")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	t.Setenv("PATH", dir)
	t.Setenv("CODEX_CLI_PATH", "")
	for _, version := range []string{"0.162.0", "0.180.0-alpha.5.1", "0.177.4"} {
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n[ \"$1\" = --version ] || exit 1\necho codex-cli "+version+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
		a, err := New(map[string]any{"work_dir": dir})
		if err != nil {
			t.Fatal(err)
		}
		err = a.(*Agent).CheckSetupCompatibility(context.Background())
		if (err == nil) != (version == "0.177.4") {
			t.Fatalf("PATH version %s: %v", version, err)
		}
	}
	if err := checkDesktopPrivacy(context.Background(), bin); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatal("unsigned executable passed desktop signature verification")
	}
}

func TestDesktopLauncherUsesSameSignedExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(root, "ChatGPT.app")
	apps := []string{app}
	expected := desktopExecutableFixture(t, filepath.Join(app, modernCodexLayout))
	wrapper := desktopExecutableFixture(t, filepath.Join(app, "Contents/Resources/codex-cli/bin/codex"))
	link := filepath.Join(root, "codex")
	if err := os.Symlink(wrapper, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, wrapper, expected} {
		if desktopExecutablePath(p, apps) != expected {
			t.Fatal("did not select bundled executable")
		}
	}
	custom := desktopExecutableFixture(t, filepath.Join(root, "other", "codex"))
	if desktopExecutablePath(custom, apps) != custom {
		t.Fatal("replaced user command")
	}
}
