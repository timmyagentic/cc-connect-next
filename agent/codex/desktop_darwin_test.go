package codex

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/privacyguard"
)

func TestDesktopPreviewVersions(t *testing.T) {
	for _, version := range []string{"0.180.0-alpha.5.1", "0.180.0-alpha.5.2", "0.181.0-beta.3", "1.0.0-rc.1"} {
		if !supportedDesktopPreview("codex-cli " + version) {
			t.Errorf("expected a native permission probe for %s", version)
		}
	}
	for _, version := range []string{"codex-cli 0.163.0-alpha.9", "codex-cli 0.180.0", "other 0.180.0-alpha.1", "codex-cli 0.181.0-alpha.foo", "codex-cli 0.181.0-unknown.1"} {
		if supportedDesktopPreview(version) {
			t.Errorf("unexpected preview %q", version)
		}
	}
}

func TestDesktopPreviewRejectsIgnoredPrivacyProfile(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "codex")
	// Emulate a runtime that accepts the flags but ignores filesystem rules.
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
if [ "$1" = --version ]; then echo "codex-cli 0.181.0-alpha.1"; exit 0; fi
while [ "$#" -gt 0 ] && [ "$1" != "--" ]; do shift; done
shift
exec "$@"
`), 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkDesktopPrivacy(t.Context(), bin); err == nil || !strings.Contains(err.Error(), "native filesystem") {
		t.Fatalf("ignored native permissions: %v", err)
	}
}

// Opt in on a Mac with a signed desktop installation. No standalone CLI,
// real project, provider account, model request or Feishu registration.
func TestDesktopOnly_LocalTurns(t *testing.T) {
	if os.Getenv("CC_CODEX_DESKTOP_TEST") != "1" {
		t.Skip("set CC_CODEX_DESKTOP_TEST=1 on macOS with the desktop app")
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("CODEX_CLI_PATH", "")
	if _, err := exec.LookPath("codex"); err == nil {
		t.Fatal("test requires a PATH without codex")
	}
	if err := privacyguard.Configure(privacyguard.Settings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = privacyguard.Configure(privacyguard.Settings{}) })
	bin, err := resolveCodexExecutable("")
	if err != nil || desktopCodexBinary(bin, desktopApplications()) != bin {
		t.Fatalf("desktop discovery: %q, %v", bin, err)
	}
	t.Logf("selected %s", bin)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/responses") || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"type":"response.created","response":{"id":"resp_test","status":"in_progress"}}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_test","role":"assistant","status":"completed","content":[{"type":"output_text","text":"desktop-only-ok"}]}}`,
			`{"type":"response.completed","response":{"id":"resp_test","status":"completed","usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
		} {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
		}
	}))
	defer mock.Close()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("OPENAI_API_KEY", "")
	config := fmt.Sprintf(`model_provider = "local_test"
model = "gpt-5"
[model_providers.local_test]
name = "local_test"
base_url = "%s/v1"
wire_api = "responses"
`, mock.URL)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"app_server", "exec"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			a, err := New(map[string]any{"backend": backend, "work_dir": t.TempDir(), "mode": "yolo", "codex_home": home})
			if err != nil {
				t.Fatal(err)
			}
			if got := a.(core.AgentDoctorInfo).CLIBinaryName(); got != bin {
				t.Fatalf("doctor uses %s", got)
			}
			session, err := a.StartSession(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := session.Close(); err != nil {
					t.Error(err)
				}
			}()
			if err := session.Send("synthetic test", nil, nil); err != nil {
				t.Fatal(err)
			}
			var text string
			for {
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case event, ok := <-session.Events():
					if !ok || event.Type == core.EventError {
						t.Fatalf("turn error: %v", event.Error)
					}
					text += event.Content
					if event.Type == core.EventResult {
						if cs, ok := session.(*codexSession); ok {
							cs.wg.Wait()
						}
						if !strings.Contains(text, "desktop-only-ok") {
							t.Fatal("missing local reply")
						}
						return
					}
				}
			}
		})
	}
}
