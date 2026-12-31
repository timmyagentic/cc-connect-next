//go:build darwin

package macinstaller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/daemon"
	"github.com/timmyagentic/codex-on-lark/internal/larkcli"
)

func connectedFixture(t *testing.T, script string) (Installer, ConnectOptions, connectDeps) {
	t.Helper()
	home, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	i := Installer{Home: home, Version: "v0.5.0-beta.12", Arch: "arm64", Verify: func(context.Context, string, string, string) error { return nil }, Probe: func() ([]string, error) { return nil, nil }}
	if e = os.MkdirAll(filepath.Dir(i.RuntimePath()), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(i.RuntimePath(), []byte("#!/bin/sh\n"+script), 0700); e != nil {
		t.Fatal(e)
	}
	h, e := fileHash(i.RuntimePath())
	if e != nil {
		t.Fatal(e)
	}
	r, _ := json.Marshal(receipt{i.Version, i.Arch, "fixture", h})
	if e = os.WriteFile(i.receiptPath(), r, 0600); e != nil {
		t.Fatal(e)
	}
	project := filepath.Join(home, "project")
	if e = os.Mkdir(project, 0700); e != nil {
		t.Fatal(e)
	}
	deps := connectDeps{probe: func(context.Context) larkcli.ProbeResult { return larkcli.ProbeResult{Status: larkcli.StatusReady} }, install: func(context.Context) (larkcli.ProbeResult, error) {
		t.Fatal("unexpected install")
		return larkcli.ProbeResult{}, nil
	}, npm: func() (string, error) { return "", errors.New("no npm") }, loadMeta: func() (*daemon.Meta, error) {
		return &daemon.Meta{BinaryPath: i.RuntimePath(), ConfigPath: filepath.Join(home, ".codex-on-lark", "config.toml")}, nil
	}}
	return i, ConnectOptions{ProjectDir: project, ConfirmFullAccess: true}, deps
}
func TestConnect_SafeReadyReceiptAndResume(t *testing.T) {
	script := `while [ "$#" -gt 0 ]; do
case "$1" in --config) shift; config="$1";; --setup-report) shift; report="$1";; --qr-image) shift; qr="$1";; esac; shift; done
if [ ! -e "$config" ]; then mkdir -p "$(dirname "$config")"; cat > "$config" <<CONFIG
[[projects]]
name = "test"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "$PWD"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_fixture"
app_secret = "fixture-only"
allow_from = "ou_fixture"
CONFIG
printf fakeqr102030 > "$qr"; sleep 0.5; fi
printf '{"schema_version":1,"project":"test","bot_name":"fixture","service_ready":true,"reply_verified":false}' > "$report"
`
	i, o, d := connectedFixture(t, script)
	events := 0
	s, e := i.connect(context.Background(), o, func(s State) {
		if s.Reason == "scan_qr" {
			events++
		}
	}, d)
	if e != nil || !s.ServiceReady || s.ReplyVerified || events != 1 {
		t.Fatalf("%+v %v %d", s, e, events)
	}
	s, e = i.connect(context.Background(), o, func(s State) {
		if s.Reason == "scan_qr" {
			events++
		}
	}, d)
	if e != nil || !s.ServiceReady || events != 1 {
		t.Fatalf("resume %+v %v %d", s, e, events)
	}
	o.ProjectDir = filepath.Join(i.Home, "another")
	_ = os.Mkdir(o.ProjectDir, 0700)
	s, e = i.connect(context.Background(), o, nil, d)
	if e == nil || s.Reason != "resume_original_project" {
		t.Fatalf("%+v %v", s, e)
	}
}
func TestConnect_NoSuccessFromExitZeroWithoutReceipt(t *testing.T) {
	i, o, d := connectedFixture(t, "exit 0\n")
	s, e := i.connect(context.Background(), o, nil, d)
	if e == nil || s.Reason != "readiness_not_confirmed" || s.ServiceReady {
		t.Fatalf("%+v %v", s, e)
	}
}
func TestConnect_NeedsLarkCLIAndNPMBeforeQR(t *testing.T) {
	i, o, d := connectedFixture(t, "exit 99\n")
	d.probe = func(context.Context) larkcli.ProbeResult { return larkcli.ProbeResult{Status: larkcli.StatusMissing} }
	s, e := i.connect(context.Background(), o, nil, d)
	if e == nil || s.Reason != "lark_cli_required" {
		t.Fatalf("%+v %v", s, e)
	}
	o.InstallLarkCLI = true
	s, e = i.connect(context.Background(), o, nil, d)
	if e == nil || s.Reason != "npm_required" {
		t.Fatalf("%+v %v", s, e)
	}
	if _, e = os.Stat(filepath.Join(i.root(), "setup.json")); !os.IsNotExist(e) {
		t.Fatal("setup already begun")
	}
}
func TestConnect_ExistingForeignInstallationBlocked(t *testing.T) {
	i, o, d := connectedFixture(t, "exit 99\n")
	i.Probe = func() ([]string, error) { return []string{"foreign"}, nil }
	s, e := i.connect(context.Background(), o, nil, d)
	if e == nil || s.Reason != "existing_installation" {
		t.Fatal(fmt.Sprint(s, e))
	}
}

func TestConnect_StarterDoesNotProvePreviousScanSaved(t *testing.T) {
	i, o, d := connectedFixture(t, "exit 99\n")
	if e := writeAttempt(filepath.Join(i.root(), "setup.json"), setupAttempt{ProjectDir: o.ProjectDir, QRUncertain: true}); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(i.Home, ".codex-on-lark", "config.toml")
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(config.StarterConfigTOML()), 0600); e != nil {
		t.Fatal(e)
	}
	s, e := i.connect(context.Background(), o, nil, d)
	if e == nil || s.Reason != "previous_scan_unconfirmed" {
		t.Fatalf("%+v %v", s, e)
	}
}
func TestConnect_NoReceiptAfterFailureKeepsUncertainScan(t *testing.T) {
	i, o, d := connectedFixture(t, "exit 42\n")
	s, e := i.connect(context.Background(), o, nil, d)
	if e == nil || s.Reason != "setup_incomplete" {
		t.Fatalf("%+v %v", s, e)
	}
	s, e = i.connect(context.Background(), o, nil, d)
	if e == nil || s.Reason != "previous_scan_unconfirmed" {
		t.Fatalf("%+v %v", s, e)
	}
}
func TestConnect_ChangedConfigIsNotAdoptedEvenWithScanConfirmation(t *testing.T) {
	i, o, d := connectedFixture(t, "exit 99\n")
	if e := writeAttempt(filepath.Join(i.root(), "setup.json"), setupAttempt{ProjectDir: o.ProjectDir, QRUncertain: true}); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(i.Home, ".codex-on-lark", "config.toml")
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte("[[projects]]\nname = 'other'\n"), 0600); e != nil {
		t.Fatal(e)
	}
	o.ConfirmNewScan = true
	s, e := i.connect(context.Background(), o, nil, d)
	if e == nil || s.Reason != "existing_config_needs_review" {
		t.Fatalf("%+v %v", s, e)
	}
}

func TestConnect_AgentRequiresExplicitFullAccessForNewProject(t *testing.T) {
	i, o, d := connectedFixture(t, "exit 99\n")
	o.ConfirmFullAccess = false
	s, e := i.connect(context.Background(), o, nil, d)
	if e == nil || s.Reason != "full_access_confirmation_required" {
		t.Fatalf("%+v %v", s, e)
	}
}
