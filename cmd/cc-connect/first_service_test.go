//go:build !no_feishu

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/core"
	"github.com/timmyagentic/cc-connect-next/daemon"
)

type firstServiceManager struct {
	cutoverTestDaemonManager
	installed daemon.Config
}

func (m *firstServiceManager) Install(cfg daemon.Config) error {
	m.installed = cfg
	return m.cutoverTestDaemonManager.Install(cfg)
}

func firstServiceFixture(t *testing.T) (firstFeishuService, *firstServiceManager, string) {
	t.Helper()
	// Stay below the Unix socket length limit even for long test names.
	home, err := os.MkdirTemp("", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CC_DATA_DIR", filepath.Join(home, "other"))
	path := filepath.Join(home, "app.toml")
	if err := os.WriteFile(path, []byte(`
data_dir = "state"
[[projects]]
name = "shop"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "/shop"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "cli_test"
app_secret = "fixture"
allow_from = "ou_owner"
`), 0600); err != nil {
		t.Fatal(err)
	}
	m := &firstServiceManager{cutoverTestDaemonManager: cutoverTestDaemonManager{events: new([]string)}}
	s := firstFeishuService{
		manager:    m,
		checkUnits: func(string) error { return nil },
		waitReady: func(manager daemon.Manager, dir string) (*daemon.Status, core.RuntimeHealth, error) {
			if dir != filepath.Join(home, "state") {
				t.Fatalf("wrong runtime directory %s", dir)
			}
			status, err := manager.Status()
			return status, core.RuntimeHealth{Ready: true, Projects: []core.RuntimeProjectHealth{{
				Name: "shop", Ready: true, Platforms: []core.RuntimePlatformHealth{{Name: "lark", State: core.RuntimePlatformReady, BindingFingerprint: core.BindingFingerprint("cli_test")}},
			}}}, err
		},
	}
	return s, m, path
}

func firstServiceTarget(app string) feishuSetupTarget {
	return feishuSetupTarget{first: true, project: "shop", agent: "codex", platform: "lark", workDir: "/shop", allowFrom: "ou_owner", appID: app}
}

func TestFirstServiceVerifiesNewRegistration(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("HTTPS_PROXY", "http://user:example@proxy.invalid")
	s, m, path := firstServiceFixture(t)
	wait := s.waitReady
	s.waitReady = func(mgr daemon.Manager, dir string) (*daemon.Status, core.RuntimeHealth, error) {
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".app.toml.lock"), []byte("4242"), 0600); err != nil {
			t.Fatal(err)
		}
		return wait(mgr, dir)
	}
	if err := s.ensure(path, firstServiceTarget("cli_test")); err != nil {
		t.Fatal(err)
	}
	if !m.installed.NoCaptureSecrets || m.installed.EnvExtra["HTTPS_PROXY"] != "" || m.installed.EnvExtra["CODEX_HOME"] != os.Getenv("CODEX_HOME") {
		t.Fatal("unsafe or incomplete daemon environment")
	}
	meta, err := daemon.LoadMeta()
	if err != nil || meta.ConfigPath != path || meta.DataDir != filepath.Join(filepath.Dir(path), "state") {
		t.Fatalf("wrong metadata: %v", err)
	}
	if err = s.ensure(path, firstServiceTarget("cli_test")); err == nil || strings.Count(strings.Join(*m.events, " "), "next-install") != 1 {
		t.Fatal("setup must not reuse or replace a running service")
	}
}

func TestFirstServiceLeavesExistingProcessesAlone(t *testing.T) {
	for _, tc := range []string{"foreground", "installer busy", "stopped", "other unit", "system scope", "running", "official overlap"} {
		t.Run(tc, func(t *testing.T) {
			s, m, path := firstServiceFixture(t)
			switch tc {
			case "foreground", "installer busy":
				target := path
				if tc == "installer busy" {
					target = filepath.Join(daemon.DefaultDataDir(), "daemon.json")
				}
				lock, err := AcquireInstanceLock(target)
				if err != nil {
					t.Fatal(err)
				}
				defer lock.Release()
			case "stopped":
				m.status.Installed = true
			case "other unit":
				s.checkUnits = func(string) error { return errors.New("already registered") }
			case "system scope":
				m.status.Platform = "systemd (system)"
			case "official overlap":
				s.official = officialInstallState{AppIDs: []string{"cli_test"}, Running: true}
			case "running":
				m.status = daemon.Status{Installed: true, Running: true}
			}
			if err := s.ensure(path, firstServiceTarget("cli_test")); err == nil {
				t.Fatal("unexpectedly reported ready")
			}
			for _, event := range *m.events {
				if event != "next-status" {
					t.Fatalf("unexpected service action %s", event)
				}
			}
		})
	}
}

func TestFirstServiceRejectsUnrelatedOrUnreadyRuntime(t *testing.T) {
	for _, tc := range []string{"timeout", "wrong pid", "wrong project", "wrong platform", "wrong bot", "unknown bot", "standby"} {
		t.Run(tc, func(t *testing.T) {
			s, _, path := firstServiceFixture(t)
			wait := s.waitReady
			s.waitReady = func(mgr daemon.Manager, dir string) (*daemon.Status, core.RuntimeHealth, error) {
				st, h, err := wait(mgr, dir)
				st.PID = 0
				switch tc {
				case "timeout":
					err = context.DeadlineExceeded
				case "wrong pid":
					st.PID = 4242
				case "wrong project":
					h.Projects[0].Name = "other"
				case "wrong platform":
					h.Projects[0].Platforms[0].Name = "feishu"
				case "wrong bot":
					h.Projects[0].Platforms[0].BindingFingerprint = core.BindingFingerprint("cli_other")
				case "unknown bot":
					h.Projects[0].Platforms[0].BindingFingerprint = ""
				case "standby":
					h.Projects[0].Platforms[0].State = core.RuntimePlatformStandby
				}
				return st, h, err
			}
			if err := s.ensure(path, firstServiceTarget("cli_test")); err == nil {
				t.Fatal("reported an unrelated or unready runtime as connected")
			}
		})
	}
}

func TestFirstServiceRejectsRebindingWhileStarting(t *testing.T) {
	s, m, path := firstServiceFixture(t)
	wait := s.waitReady
	s.waitReady = func(mgr daemon.Manager, dir string) (*daemon.Status, core.RuntimeHealth, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Replace(string(data), "cli_test", "cli_rebound", 1)), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".app.toml.lock"), []byte("4242"), 0600); err != nil {
			t.Fatal(err)
		}
		return wait(mgr, dir)
	}
	if err := s.ensure(path, firstServiceTarget("cli_test")); err == nil || m.installed.ConfigPath == "" {
		t.Fatal("a matching PID and platform cannot confirm a bot that was rebound during startup")
	}
}

func TestFirstServiceRejectsRebindingBeforeInstall(t *testing.T) {
	s, m, path := firstServiceFixture(t)
	if err := s.ensure(path, firstServiceTarget("cli_original")); err == nil || m.installed.ConfigPath != "" {
		t.Fatal("must not start a service for a different bot on the same project")
	}
}

func TestFirstServiceRechecksAccessBeforeInstall(t *testing.T) {
	s, m, path := firstServiceFixture(t)
	target := firstServiceTarget("cli_test")
	target.first = false
	target.markPendingStart(path)
	s.checkUnits = func(string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return os.WriteFile(path, []byte(strings.Replace(string(data), "ou_owner", "*", 1)), 0600)
	}
	if err := s.ensure(path, target); err == nil || m.installed.ConfigPath != "" || !target.hasPendingStart(path) {
		t.Fatal("installed or cleared the pending start after the sender scope changed")
	}
}
