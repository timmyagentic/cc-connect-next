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

	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/daemon"
)

// Regression test for the real serviceReady -> probeTargetRuntimeSnapshot ->
// readRuntimeHealth -> verifyTargetFeishuRuntime call chain when another
// unrelated project is unhealthy (global Ready=false, /healthz HTTP 503).
func TestFeishuSetup_ServiceReadyRecognizesTargetDespiteUnrelatedProjectFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pid       string
		wrongMeta bool
		legacy    bool
		targetUp  bool
		domain    string
		appID     string
		wantReady bool
	}{
		{name: "target ready while unrelated project down", pid: "5252", targetUp: true, domain: "lark", appID: "cli_alphalark01", wantReady: true},
		{name: "legacy daemon after identity upgrade", legacy: true, pid: "5252", targetUp: true, domain: "lark", appID: "cli_alphalark01", wantReady: true},
		{name: "legacy daemon with different bot", legacy: true, pid: "5252", targetUp: true, domain: "lark", appID: "cli_other01"},
		{name: "target starting while other bot ready", pid: "5252", targetUp: false, domain: "lark", appID: "cli_alphalark01", wantReady: false},
		{name: "wrong domain ready on same project", pid: "5252", targetUp: true, domain: "feishu", appID: "cli_alphalark01", wantReady: false},
		{name: "wrong bot ready on same domain", pid: "5252", targetUp: true, domain: "lark", appID: "cli_other01", wantReady: false},
		{name: "wrong pid in lockfile", pid: "9999", targetUp: true, domain: "lark", appID: "cli_alphalark01", wantReady: false},
		{name: "daemon meta points to another config", pid: "5252", wrongMeta: true, targetUp: true, domain: "lark", appID: "cli_alphalark01", wantReady: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, dir := firstSetupTestDir(t)
			if tc.legacy {
				path = filepath.Join(os.Getenv("HOME"), ".cc-connect-next", "config.toml")
			}
			otherDir := filepath.Join(filepath.Dir(dir), "broken-app")
			if err := os.MkdirAll(otherDir, 0o700); err != nil {
				t.Fatal(err)
			}
			dataDir, err := os.MkdirTemp("/tmp", "ccn-sr-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dataDir) })

			cfgBody := `data_dir = "` + dataDir + `"

[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_alphafeishu1"
app_secret = "sec_feishu"
allow_from = "ou_owner_a"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "cli_alphalark01"
app_secret = "sec_lark"
allow_from = "ou_owner_a"

[[projects]]
name = "broken"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + otherDir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_broken01"
app_secret = "sec_broken"
allow_from = "ou_owner_b"
`
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(cfgBody), 0o600); err != nil {
				t.Fatal(err)
			}

			metaPath := path
			if tc.wrongMeta {
				metaPath = filepath.Join(filepath.Dir(path), "other.toml")
			}
			if err := daemon.SaveMeta(&daemon.Meta{
				ConfigPath: metaPath,
				WorkDir:    filepath.Dir(path),
				DataDir:    dataDir,
			}); err != nil {
				t.Fatal(err)
			}

			if tc.legacy {
				if err := prepareUpgrade([]string{"feishu", "setup"}); err != nil {
					t.Fatal(err)
				}
			}
			fakeBin := t.TempDir()
			if err := os.WriteFile(filepath.Join(fakeBin, "launchctl"), []byte("#!/bin/sh\n[ \"$1\" = print ] || exit 2\necho 'state = running\npid = 5252'\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", fakeBin)

			if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".config.toml.lock"), []byte(tc.pid), 0o600); err != nil {
				t.Fatal(err)
			}

			socket := resolveSocketPath(dataDir)
			if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
				t.Fatal(err)
			}
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetState := core.RuntimePlatformStarting
				if tc.targetUp {
					targetState = core.RuntimePlatformReady
				}
				// Mirror APIServer.handleHealth: HTTP 503 whenever global Ready == false.
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(core.RuntimeHealth{
					Ready: false,
					Projects: []core.RuntimeProjectHealth{
						{
							Name:  "alpha",
							Ready: tc.targetUp,
							Platforms: []core.RuntimePlatformHealth{
								{Name: "feishu", State: core.RuntimePlatformReady, BindingFingerprint: core.BindingFingerprint("cli_alphafeishu1")},
								{Name: tc.domain, State: targetState, BindingFingerprint: core.BindingFingerprint(tc.appID)},
							},
						},
						{
							Name:  "broken",
							Ready: false,
							Platforms: []core.RuntimePlatformHealth{
								{Name: "feishu", State: core.RuntimePlatformUnavailable, BindingFingerprint: core.BindingFingerprint("cli_broken01"), Reason: "network down"},
							},
						},
					},
				})
			})}
			go func() { _ = server.Serve(listener) }()
			t.Cleanup(func() { _ = server.Close() })

			deps := feishuSetupDeps{
				tools: newReadyFakeLarkCLI(larkCLIProfile{Name: "codex-on-lark-alpha-2", AppID: "cli_alphalark01"}),
				register: func(registrationFlowOptions) (*registrationFlowResult, error) {
					t.Fatal("read-only status check must not trigger QR registration")
					return nil, nil
				},
				start: func(string, feishuSetupTarget) error {
					t.Fatal("read-only multi-project status check must not install or restart daemon")
					return nil
				},
			}

			var out bytes.Buffer
			if err := executeFeishuSetup([]string{"--project", "alpha", "--platform-index", "2"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil {
				t.Fatalf("executeFeishuSetup returned error: %v", err)
			}
			got := out.String()
			hasReady := strings.Contains(got, "后台已连接") || strings.Contains(got, "Connected in the background")
			hasLink := strings.Contains(got, "https://applink.larksuite.com/client/bot/open?appId=cli_alphalark01")
			if tc.wantReady {
				if !hasReady || !hasLink {
					t.Fatalf("expected verified ready receipt with Lark DM link, got:\n%s", got)
				}
			} else {
				if hasReady || strings.Contains(got, "/client/bot/open") {
					t.Fatalf("unverified target must not report ready or expose DM link, got:\n%s", got)
				}
			}
		})
	}
}

func TestFeishuSetup_GroupOnlyAuthorizedOwnerRetryReportsReadyWithoutDMLink(t *testing.T) {
	path, dir := firstSetupTestDir(t)
	dataDir, err := os.MkdirTemp("/tmp", "ccn-go-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dataDir) })

	cfgBody := `data_dir = "` + dataDir + `"

[[projects]]
name = "grp"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "` + dir + `"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_grouponly01"
app_secret = "sec_grp"
allow_from = "ou_authorized_owner"
group_only = true
`
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := daemon.SaveMeta(&daemon.Meta{
		ConfigPath: path,
		WorkDir:    filepath.Dir(path),
		DataDir:    dataDir,
	}); err != nil {
		t.Fatal(err)
	}
	fakeBin := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeBin, "launchctl"), []byte("#!/bin/sh\n[ \"$1\" = print ] || exit 2\necho 'state = running\npid = 6161'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin)
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".config.toml.lock"), []byte("6161"), 0o600); err != nil {
		t.Fatal(err)
	}

	socket := resolveSocketPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(core.RuntimeHealth{
			Ready: true,
			Projects: []core.RuntimeProjectHealth{{
				Name:  "grp",
				Ready: true,
				Platforms: []core.RuntimePlatformHealth{{
					Name:               "feishu",
					State:              core.RuntimePlatformReady,
					BindingFingerprint: core.BindingFingerprint("cli_grouponly01"),
				}},
			}},
		})
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	deps := feishuSetupDeps{
		tools: newReadyFakeLarkCLI(larkCLIProfile{Name: "codex-on-lark-grp", AppID: "cli_grouponly01"}),
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			t.Fatal("must not re-register an already-running group_only bot")
			return nil, nil
		},
		start: func(string, feishuSetupTarget) error {
			t.Fatal("must not reinstall or restart an already-running group_only service")
			return nil
		},
	}

	var out bytes.Buffer
	if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil {
		t.Fatalf("executeFeishuSetup failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "group_only = true") {
		t.Fatalf("expected group_only notice in ready receipt, got:\n%s", got)
	}
	if strings.Contains(got, "/client/bot/open") {
		t.Fatalf("group_only=true bot must never offer a DM open link:\n%s", got)
	}
	if strings.Contains(got, "暂时无法确认后台连接") || strings.Contains(got, "Could not confirm the background connection") {
		t.Fatalf("healthy group_only service must not be misreported as offline:\n%s", got)
	}
}
