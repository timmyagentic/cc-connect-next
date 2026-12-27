package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
	"github.com/timmyagentic/cc-connect-next/daemon"
)

// Only a fresh QR registration or its matching retry can install. A service
// could still be connected to another bot even if the config path matches.
func startFirstFeishuService(configPath string, target feishuSetupTarget) error {
	mgr, err := daemon.NewManager()
	if err != nil {
		return fmt.Errorf("prepare background service: %w", err)
	}
	return firstFeishuService{
		manager:    mgr,
		official:   probeOfficialInstall(defaultOfficialProbe()),
		checkUnits: checkMigrationSuccessorRegistrations,
		waitReady:  waitForMigrationRuntimeReady,
	}.ensure(configPath, target)
}

type firstFeishuService struct {
	manager    daemon.Manager
	official   officialInstallState
	checkUnits func(string) error
	waitReady  func(daemon.Manager, string) (*daemon.Status, core.RuntimeHealth, error)
}

// loadBinding checks the project, directory, application and sender scope captured at setup.
// Both the original installation and a retry can race configuration edits.
func (t feishuSetupTarget) loadBinding(path string) (*config.Config, error) {
	settings, err := config.Load(path)
	if err != nil {
		return nil, fmt.Errorf("check service config: %w", err)
	}
	if len(settings.Projects) != 1 || len(settings.Projects[0].Platforms) != 1 ||
		len(config.FindStarterPlaceholders(settings)) > 0 {
		return nil, fmt.Errorf("automatic setup requires a single configured project and platform")
	}
	project := settings.Projects[0]
	platform := project.Platforms[0]
	dir, _ := project.Agent.Options["work_dir"].(string)
	access, _ := platform.Options["allow_from"].(string)
	if project.Name != t.project || project.Agent.Type != t.agent || dir == "" ||
		config.ExpandUserPath(dir) != t.workDir || platform.Type != t.platform ||
		t.appID == "" || platform.Options["app_id"] != t.appID || access != t.allowFrom {
		return nil, fmt.Errorf("bot binding changed during setup")
	}
	return settings, nil
}

func (t feishuSetupTarget) checkStart(path string) error {
	if _, err := t.loadBinding(path); err != nil {
		return err
	}
	if !t.first && !t.hasPendingStart(path) {
		return fmt.Errorf("interrupted setup is no longer pending")
	}
	return nil
}

func (s firstFeishuService) ensure(configPath string, target feishuSetupTarget) error {
	cfg := daemon.Config{ConfigPath: configPath, WorkDir: filepath.Dir(configPath), NoCaptureSecrets: true}
	if err := daemon.Resolve(&cfg); err != nil {
		return fmt.Errorf("resolve background service: %w", err)
	}
	settings, err := target.loadBinding(cfg.ConfigPath)
	if err != nil {
		return err
	}
	opts := settings.Projects[0].Platforms[0].Options
	if opts["allow_from"] == config.PlaceholderFeishuAllowFrom {
		return fmt.Errorf("the bot owner could not be verified")
	}
	if err := core.ValidatePlatformOptions(target.platform, opts); err != nil {
		return fmt.Errorf("check %s setup: %w", target.platform, err)
	}
	if (s.official.Running || s.official.AutostartArmed || s.official.ProbeErr != nil) &&
		len(officialCredentialOverlap(s.official, collectConfigAppIDs(settings))) > 0 {
		return fmt.Errorf("official CC Connect may already be using this bot")
	}

	// All config paths share one service registration. Keep its setup lock
	// separate from the config lock the new child must acquire.
	guard, err := AcquireInstanceLock(filepath.Join(daemon.DefaultDataDir(), "daemon.json"))
	if err != nil {
		return fmt.Errorf("lock service setup: %w", err)
	}
	defer guard.Release()
	if s.manager.Platform() == "systemd (system)" {
		return fmt.Errorf("run automatic setup as a regular user to install a user service")
	}
	if err := s.checkUnits(""); err != nil {
		return fmt.Errorf("cannot verify that systemd is free for installation")
	}
	dataDir := resolveDaemonDataDir(settings.DataDir, cfg.WorkDir)
	lockPath, err := checkRuntimeStopped(s.manager, cfg.ConfigPath, dataDir)
	if err != nil {
		return fmt.Errorf("existing service or runtime left unchanged: %w", err)
	}
	// NoCaptureSecrets still captures proxies, which can include credentials.
	for key, value := range cfg.EnvExtra {
		if strings.ContainsAny(value, "@?#") {
			delete(cfg.EnvExtra, key)
		}
	}
	for _, key := range []string{"CODEX_HOME", "CODEX_CLI_PATH"} {
		if path := os.Getenv(key); filepath.IsAbs(path) && !strings.ContainsAny(path, "\r\n") {
			cfg.EnvExtra[key] = path
		}
	}
	// Service checks may block. Repeat the authorization at the install boundary.
	if err := target.checkStart(cfg.ConfigPath); err != nil {
		return err
	}
	if err := s.manager.Install(cfg); err != nil {
		return fmt.Errorf("install background service: %w", err)
	}
	if err := saveDaemonInstallMeta(cfg, dataDir); err != nil {
		return fmt.Errorf("service installed but could not record its config: %w", err)
	}

	st, health, err := s.waitReady(s.manager, dataDir)
	if err != nil {
		return fmt.Errorf("wait for background service readiness: %w", err)
	}
	if err := verifyFeishuRuntime(st, health, lockPath, target.project, target.platform, target.appID); err != nil {
		return err
	}
	_, err = target.loadBinding(cfg.ConfigPath)
	return err
}

// A previous attempt may have started the bot but exited before readiness.
func (t feishuSetupTarget) serviceReady(path string) bool {
	if t.allowFrom == config.PlaceholderFeishuAllowFrom || t.workDir == "" {
		return false
	}
	lockPath := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".lock")
	meta, err := daemon.LoadMeta()
	var dir string
	switch {
	case os.IsNotExist(err):
		// Install starts the daemon before daemon.json is saved. Recover
		// read-only using the same config-relative data directory as ensure.
		if readPIDFromLockFile(lockPath) <= 0 {
			return false
		}
		settings, err := t.loadBinding(path)
		if err != nil {
			return false
		}
		dir = resolveDaemonDataDir(settings.DataDir, filepath.Dir(path))
	case err != nil || meta.ConfigPath != path:
		return false
	default:
		dir = resolveDaemonDataDir(meta.DataDir, meta.WorkDir)
	}
	mgr, err := daemon.NewManager()
	if err != nil {
		return false
	}
	st, health, err := waitForMigrationRuntimeReadyWithin(mgr, dir, 0, 0)
	return err == nil && verifyFeishuRuntime(st, health, lockPath, t.project, t.platform, t.appID) == nil
}

func verifyFeishuRuntime(st *daemon.Status, health core.RuntimeHealth, lockPath, project, platform, appID string) error {
	if st == nil || !st.Installed || !st.Running || !health.Ready ||
		(st.PID > 0 && st.PID != readPIDFromLockFile(lockPath)) {
		return fmt.Errorf("cannot verify the running service owns this config")
	}
	if len(health.Projects) != 1 || health.Projects[0].Name != project || !health.Projects[0].Ready {
		return fmt.Errorf("the running service has not loaded project %q", project)
	}
	platforms := health.Projects[0].Platforms
	if len(platforms) != 1 || platforms[0].Name != platform || platforms[0].State != core.RuntimePlatformReady {
		return fmt.Errorf("the running service has not connected %s for project %q", platform, project)
	}
	if platforms[0].BindingFingerprint != core.BindingFingerprint(appID) {
		return fmt.Errorf("cannot verify that the running service loaded the scanned bot")
	}
	return nil
}
