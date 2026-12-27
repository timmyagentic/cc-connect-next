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
	home := t.TempDir()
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
		socketActive: func(_ context.Context, socket string) (bool, error) {
			if socket != filepath.Join(home, "state", "run", "api.sock") {
				t.Fatalf("wrong socket %s", socket)
			}
			return false, nil
		},
		waitReady: func(manager daemon.Manager, dir string) (*daemon.Status, core.RuntimeHealth, error) {
			if dir != filepath.Join(home, "state") {
				t.Fatalf("wrong runtime directory %s", dir)
			}
			status, err := manager.Status()
			return status, core.RuntimeHealth{Ready: true, Projects: []core.RuntimeProjectHealth{{
				Name: "shop", Ready: true, Platforms: []core.RuntimePlatformHealth{{Name: "lark", State: core.RuntimePlatformReady}},
			}}}, err
		},
	}
	return s, m, path
}

func TestFirstServiceChecksRegistrationAndRuntimeOnRetry(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("HTTPS_PROXY", "http://user:example@proxy.invalid")
	s, m, path := firstServiceFixture(t)
	wait := s.waitReady
	s.waitReady = func(daemon.Manager, string) (*daemon.Status, core.RuntimeHealth, error) {
		return nil, core.RuntimeHealth{}, context.DeadlineExceeded
	}
	if err := s.ensure(path, "shop", "lark"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected runtime timeout, got %v", err)
	}
	if !m.installed.NoCaptureSecrets || m.installed.EnvExtra["HTTPS_PROXY"] != "" || m.installed.EnvExtra["CODEX_HOME"] != os.Getenv("CODEX_HOME") {
		t.Fatal("unsafe or incomplete daemon environment")
	}
	meta, err := daemon.LoadMeta()
	if err != nil || meta.ConfigPath != path || meta.DataDir != filepath.Join(filepath.Dir(path), "state") {
		t.Fatalf("wrong metadata: %v", err)
	}
	s.waitReady = wait
	if err := s.ensure(path, "shop", "lark"); err == nil {
		t.Fatal("accepted healthy service with different config lock owner")
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".app.toml.lock"), []byte("4242"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ensure(path, "shop", "lark"); err != nil {
		t.Fatal(err)
	}
	if strings.Count(strings.Join(*m.events, " "), "next-install") != 1 {
		t.Fatal("setup reinstalled the service")
	}
}

func TestFirstServiceLeavesExistingProcessesAlone(t *testing.T) {
	for _, tc := range []string{"foreground", "busy socket", "installer busy", "stopped", "other unit", "system scope", "unknown owner", "other config", "official overlap", "wrong project", "wrong platform", "standby"} {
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
			case "busy socket":
				s.socketActive = func(context.Context, string) (bool, error) { return true, nil }
			case "stopped":
				m.status.Installed = true
			case "other unit":
				s.checkUnits = func(string) error { return errors.New("already registered") }
			case "system scope":
				m.status.Platform = "systemd (system)"
			case "official overlap":
				s.official = officialInstallState{AppIDs: []string{"cli_test"}, Running: true}
			default:
				m.status = daemon.Status{Installed: true, Running: true}
				target := path
				if tc == "other config" {
					target += ".other"
				}
				if tc != "unknown owner" {
					if err := daemon.SaveMeta(&daemon.Meta{ConfigPath: target}); err != nil {
						t.Fatal(err)
					}
				}
				wait := s.waitReady
				s.waitReady = func(m daemon.Manager, dir string) (*daemon.Status, core.RuntimeHealth, error) {
					st, h, err := wait(m, dir)
					switch tc {
					case "wrong project":
						h.Projects[0].Name = "other"
					case "wrong platform":
						h.Projects[0].Platforms[0].Name = "feishu"
					case "standby":
						h.Projects[0].Platforms[0].State = core.RuntimePlatformStandby
					}
					return st, h, err
				}
			}
			if err := s.ensure(path, "shop", "lark"); err == nil {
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
