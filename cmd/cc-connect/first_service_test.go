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

type setupTestManager struct {
	cutoverTestDaemonManager
	installed daemon.Config
}

func (m *setupTestManager) Install(cfg daemon.Config) error {
	m.installed = cfg
	return m.cutoverTestDaemonManager.Install(cfg)
}

func firstServiceFixture(t *testing.T) (firstFeishuService, *setupTestManager, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CC_DATA_DIR", filepath.Join(home, "not-this-instance"))
	configPath := filepath.Join(home, "app.toml")
	if err := os.WriteFile(configPath, []byte(`
data_dir = "state"
[[projects]]
name = "shop"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "test-app"
app_secret = "test-secret"
`), 0600); err != nil {
		t.Fatal(err)
	}
	m := &setupTestManager{cutoverTestDaemonManager: cutoverTestDaemonManager{events: new([]string)}}
	service := firstFeishuService{
		manager:    m,
		checkUnits: func(string) error { return nil },
		socketActive: func(_ context.Context, path string) (bool, error) {
			if path != filepath.Join(home, "state", "run", "api.sock") {
				t.Fatalf("wrong socket %q", path)
			}
			return false, nil
		},
		waitReady: func(manager daemon.Manager, dir string) (*daemon.Status, core.RuntimeHealth, error) {
			if dir != filepath.Join(home, "state") {
				t.Fatalf("wrong runtime directory %q", dir)
			}
			status, err := manager.Status()
			return status, core.RuntimeHealth{Ready: true, Projects: []core.RuntimeProjectHealth{{
				Name: "shop", Ready: true,
				Platforms: []core.RuntimePlatformHealth{{Name: "lark", State: core.RuntimePlatformReady}},
			}}}, err
		},
	}
	return service, m, configPath
}

func TestFirstServiceInstallAndRetry(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("CODEX_CLI_PATH", filepath.Join(t.TempDir(), "codex"))
	t.Setenv("HTTPS_PROXY", "http://user:example@proxy.invalid")
	t.Setenv("NO_PROXY", "localhost,::1")
	service, manager, path := firstServiceFixture(t)
	// The runtime writes its PID before opening the local API.
	wait := service.waitReady
	attempt := 0
	service.waitReady = func(m daemon.Manager, dir string) (*daemon.Status, core.RuntimeHealth, error) {
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".app.toml.lock"), []byte("4242"), 0600); err != nil {
			t.Fatal(err)
		}
		attempt++
		if attempt == 1 {
			return nil, core.RuntimeHealth{}, context.DeadlineExceeded
		}
		return wait(m, dir)
	}
	if err := service.start(path, "shop"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first install should report its readiness timeout, got %v", err)
	}
	// Once the service is already running, a subsequent setup run must not
	// disturb it or falsely claim it matches the current config without restart.
	if err := service.start(path, "shop"); err == nil {
		t.Fatal("must not report an already-running service ready without restarting it")
	}
	// When the service is stopped, retrying starts it cleanly and verifies readiness.
	manager.status.Running = false
	manager.status.PID = 0
	if err := service.start(path, "shop"); err != nil {
		t.Fatal(err)
	}
	if !manager.installed.NoCaptureSecrets || manager.installed.ConfigPath != path || manager.installed.WorkDir != filepath.Dir(path) {
		t.Fatal("install must use the intended config and opt out of secret capture")
	}
	for _, key := range []string{"CODEX_HOME", "CODEX_CLI_PATH"} {
		if manager.installed.EnvExtra[key] != os.Getenv(key) {
			t.Fatalf("lost explicit %s", key)
		}
	}
	if manager.installed.EnvExtra["HTTPS_PROXY"] != "" || manager.installed.EnvExtra["NO_PROXY"] != "localhost,::1" {
		t.Fatal("credential-bearing proxies must be omitted without dropping ordinary proxy settings")
	}
	meta, err := daemon.LoadMeta()
	if err != nil || meta.ConfigPath != path || meta.DataDir != filepath.Join(filepath.Dir(path), "state") {
		t.Fatalf("missing or incorrect metadata: %v", err)
	}
	events := strings.Join(*manager.events, " ")
	if strings.Count(events, "next-install") != 1 || strings.Count(events, "next-start") != 1 || strings.Contains(events, "next-stop") || strings.Contains(events, "next-restart") {
		t.Fatalf("unexpected mutations: %s", events)
	}
}

func TestFirstServicePreservesOtherInstances(t *testing.T) {
	for _, tc := range []string{"other config", "unknown owner", "official running", "official armed", "official uncertain", "foreground", "busy socket", "other unit", "wrong project", "installer busy", "system scope", "transitioning"} {
		t.Run(tc, func(t *testing.T) {
			service, manager, path := firstServiceFixture(t)
			project := "shop"
			switch tc {
			case "other config":
				manager.status.Installed = true
				if err := daemon.SaveMeta(&daemon.Meta{ConfigPath: path + ".other"}); err != nil {
					t.Fatal(err)
				}
			case "unknown owner":
				manager.status = daemon.Status{Installed: true, Running: true}
			case "official running", "official armed", "official uncertain":
				service.official = officialInstallState{AppIDs: []string{"test-app"}, Running: tc == "official running", AutostartArmed: tc == "official armed"}
				if tc == "official uncertain" {
					service.official.ProbeErr = errors.New("cannot verify")
				}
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
				service.socketActive = func(context.Context, string) (bool, error) { return true, nil }
			case "other unit":
				service.checkUnits = func(string) error { return errors.New("registered") }
			case "system scope":
				service.systemScope = true
			case "transitioning":
				manager.status = daemon.Status{Installed: true, PID: 4242}
			case "wrong project":
				project = "other"
			}
			if err := service.start(path, project); err == nil {
				t.Fatal("unexpectedly proceeded with setup")
			}
			for _, event := range *manager.events {
				if event != "next-status" {
					t.Fatalf("unexpected service action: %s", event)
				}
			}
		})
	}
}

func TestFirstServiceRequiresTargetRuntime(t *testing.T) {
	for _, tc := range []string{"wrong project", "wrong platform", "platform not ready", "different pid", "runtime timeout"} {
		t.Run(tc, func(t *testing.T) {
			service, manager, path := firstServiceFixture(t)
			manager.status = daemon.Status{Installed: true, Running: false}
			if err := daemon.SaveMeta(&daemon.Meta{WorkDir: filepath.Dir(path), ConfigPath: path}); err != nil {
				t.Fatal(err)
			}
			wait := service.waitReady
			service.waitReady = func(m daemon.Manager, dir string) (*daemon.Status, core.RuntimeHealth, error) {
				st, health, err := wait(m, dir)
				switch tc {
				case "wrong project":
					health.Projects[0].Name = "old"
				case "wrong platform":
					health.Projects[0].Platforms[0].Name = "feishu"
				case "platform not ready":
					health.Projects[0].Platforms[0].State = core.RuntimePlatformStandby
				case "different pid":
					st.PID = 4242
				case "runtime timeout":
					err = context.DeadlineExceeded
				}
				return st, health, err
			}
			if err := service.start(path, "shop"); err == nil {
				t.Fatal("reported ready without the requested runtime")
			}
			if got := strings.Join(*manager.events, " "); got != "next-status next-start next-status" {
				t.Fatalf("expected only safe start of stopped service, got %s", got)
			}
		})
	}
}

func TestFirstServiceResumesOnlyMatchingRegistration(t *testing.T) {
	service, manager, path := firstServiceFixture(t)
	manager.status.Installed = true
	service.official = officialInstallState{Running: true, AppIDs: []string{"separate-app"}}
	if err := daemon.SaveMeta(&daemon.Meta{ConfigPath: path, WorkDir: filepath.Dir(path)}); err != nil {
		t.Fatal(err)
	}
	if err := service.start(path, "shop"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*manager.events, " "); got != "next-status next-start next-status" {
		t.Fatalf("wanted one safe start, got %s", got)
	}
}

func TestFirstService_RunningProcessNeverReportedReadyAfterAppIDChange(t *testing.T) {
	service, manager, path := firstServiceFixture(t)
	manager.status = daemon.Status{Installed: true, Running: true, PID: 4242}
	if err := daemon.SaveMeta(&daemon.Meta{WorkDir: filepath.Dir(path), ConfigPath: path}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".app.toml.lock"), []byte("4242"), 0600); err != nil {
		t.Fatal(err)
	}
	// Simulate rebinding/editing config.toml from old bot A ("test-app") to new bot B ("cli_new_bot")
	// while the old daemon process is still running and reporting project/platform ready.
	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(updated), "test-app", "cli_new_bot")), 0600); err != nil {
		t.Fatal(err)
	}

	if err := service.start(path, "shop"); err == nil {
		t.Fatal("must not report an already-running daemon as ready for changed bot credentials")
	}
	for _, event := range *manager.events {
		if event != "next-status" {
			t.Fatalf("existing running service must not be touched, got action %q", event)
		}
	}
}
