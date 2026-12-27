//go:build darwin && !no_feishu

package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/core"
	"github.com/timmyagentic/cc-connect-next/daemon"
)

// Exercise the real setup status path with a private socket and a read-only
// launchctl fixture. No OS service is installed or restarted.
func TestFeishuSetup_ResumeHealthyService(t *testing.T) {
	for _, scenario := range []string{"no metadata", "rebound during probe", "wrong pid", "wrong app", "stopped"} {
		t.Run(scenario, func(t *testing.T) {
			path, dir, deps := interruptedQR(t)
			target, err := planFeishuSetup(path, "", dir, 0)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			// Keep the socket path short on macOS and check relative data_dir resolution.
			dataDir, err := os.MkdirTemp("/tmp", "ccn-qr-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dataDir) })
			relative, err := filepath.Rel(filepath.Dir(path), dataDir)
			if err != nil {
				t.Fatal(err)
			}
			data = append([]byte("data_dir = \""+relative+"\"\n"), data...)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if scenario != "no metadata" && scenario != "wrong pid" && scenario != "wrong app" {
				if err := daemon.SaveMeta(&daemon.Meta{ConfigPath: path, WorkDir: filepath.Dir(path), DataDir: dataDir}); err != nil {
					t.Fatal(err)
				}
			}
			fakeBin := t.TempDir()
			status := "state = running\npid = 4242"
			if scenario == "stopped" {
				status = "state = not running"
			}
			if err := os.WriteFile(filepath.Join(fakeBin, "launchctl"), []byte("#!/bin/sh\n[ \"$1\" = print ] || exit 2\necho '"+status+"'\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", fakeBin)
			pid := "4242"
			if scenario == "wrong pid" {
				pid = "3131"
			}
			if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".config.toml.lock"), []byte(pid), 0600); err != nil {
				t.Fatal(err)
			}
			socket := resolveSocketPath(dataDir)
			if err := os.MkdirAll(filepath.Dir(socket), 0700); err != nil {
				t.Fatal(err)
			}
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if scenario == "rebound during probe" {
					if err := os.WriteFile(path, bytes.Replace(data, []byte("cli_demo"), []byte("cli_other"), 1), 0600); err != nil {
						t.Error(err)
					}
				}
				app := target.appID
				if scenario == "wrong app" {
					app = "cli_other"
				}
				_ = json.NewEncoder(w).Encode(core.RuntimeHealth{Ready: true, Projects: []core.RuntimeProjectHealth{{
					Name: target.project, Ready: true, Platforms: []core.RuntimePlatformHealth{{Name: target.platform, State: core.RuntimePlatformReady, BindingFingerprint: core.BindingFingerprint(app)}},
				}}})
			})}
			go func() { _ = server.Serve(listener) }()
			t.Cleanup(func() { _ = server.Close() })
			starts := 0
			deps.start = func(string, feishuSetupTarget) error { starts++; return os.ErrExist }
			var out bytes.Buffer
			err = executeFeishuSetup([]string{"--no-lark-cli"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
			ready := strings.Contains(out.String(), "后台已连接")
			link := strings.Contains(out.String(), "/client/bot/open")
			if scenario == "no metadata" {
				if err != nil || starts != 0 || !ready || !link || target.hasPendingStart(path) {
					t.Fatal("healthy service was not recognized without daemon.json")
				}
			} else if ready || link || !target.hasPendingStart(path) {
				t.Fatal("unverified service received a chat link or consumed the marker")
			}
		})
	}
}
