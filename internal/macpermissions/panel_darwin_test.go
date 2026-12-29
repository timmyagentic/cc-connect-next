//go:build darwin && cgo

package macpermissions_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/timmyagentic/codex-on-lark/core"
)

// Compile the very same views the signed CLI uses. The fixture stays offscreen,
// stubs macOS access and opens a unique pasteboard instead of the user's clipboard.
func TestNativePermissionAssistant(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "Codex on Lark 测试")
	cmd := exec.Command("clang", "-Wall", "-Werror", "-o", exe, "testdata/assistant.m", "-framework", "AppKit", "-framework", "Security", "-framework", "ApplicationServices", "-framework", "CoreGraphics")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build AppKit test: %v\n%s", err, out)
	}
	for _, tc := range []struct{ locale, name string }{
		{"zh", "cc-connect-next"}, {"zh", "codex-on-lark"},
		{"zh", ""}, {"zh-TW", "codex-on-lark"}, {"en", "codex-on-lark"},
		{"ja", "codex-on-lark"}, {"es", "codex-on-lark"},
	} {
		t.Run(tc.locale+"/"+tc.name, func(t *testing.T) {
			path := exe
			if tc.name != "" {
				path = filepath.Join(t.TempDir(), tc.name)
				if err := os.Link(exe, path); err != nil {
					t.Fatal(err)
				}
			}
			labels, err := json.Marshal(core.MacPermissionCopy(tc.locale))
			if err != nil {
				t.Fatal(err)
			}
			app := exec.Command(exe, path)
			app.Stdin = bytes.NewReader(labels)
			if out, err := app.CombinedOutput(); err != nil {
				t.Fatalf("AppKit checks: %v\n%s", err, out)
			}
		})
	}
}
