//go:build unix

package appfeatures

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpdateCommandTimeoutStopsInstallerChildren(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "orphan-write")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := runUpdateCommand(ctx, os.Stdout, "sh", "-c", `(sleep 0.3; touch "$1") & wait`, "fixture", marker)
	if err == nil {
		t.Fatal("installer did not time out")
	}
	time.Sleep(350 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("installer child survived timeout and changed files")
	}
}

func TestNPMUpdatePreservesExecutableWhenPostinstallIsBlocked(t *testing.T) {
	for _, tc := range []struct {
		name, ignoreScripts, wantError string
	}{
		{"missing approval", "false", "allow-scripts"},
		{"scripts disabled", "true", "ignore-scripts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := t.TempDir()
			dir := filepath.Join(prefix, "lib", "node_modules", ProductName)
			executable := filepath.Join(dir, "bin", ProductName)
			if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
				t.Fatal(err)
			}
			writePackageMetadata(t, filepath.Join(dir, "package.json"), "1.0.0")
			if err := os.WriteFile(executable, versionScript("v1.0.0"), 0o755); err != nil {
				t.Fatal(err)
			}

			// Model npm 12's two outcomes when it would skip postinstall:
			// strict mode rejects an unapproved package before replacing it,
			// but ignore-scripts bypasses even that preflight.
			const npm = `#!/bin/sh
case "$1" in
  config) echo "$TEST_IGNORE_SCRIPTS" ;;
  --version) echo '12.2.2' ;;
  install)
    case " $* " in
      *' --strict-allow-scripts '*) if [ "$TEST_IGNORE_SCRIPTS" = false ]; then
        echo '{"error":{"code":"ESTRICTALLOWSCRIPTS"}}'
        exit 1
      fi ;;
    esac
    rm "$TEST_EXECUTABLE" ;;
  *) exit 2 ;;
esac
`
			if err := os.WriteFile(filepath.Join(prefix, "npm"), []byte(npm), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", prefix+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("TEST_EXECUTABLE", executable)
			t.Setenv("TEST_IGNORE_SCRIPTS", tc.ignoreScripts)
			service, err := NewUpdateService(UpdateConfig{CurrentVersion: "v1.0.0", ExecutablePath: executable})
			if err != nil {
				t.Fatal(err)
			}
			err = service.applyNPM(context.Background(), "v1.2.3")
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Errorf("expected %q in error, got %v", tc.wantError, err)
			}
			assertTargetVersion(t, executable, "v1.0.0")
		})
	}
}
