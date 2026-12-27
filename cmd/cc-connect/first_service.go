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

// This path runs only for a fresh QR registration. An existing service
// could still be connected to another bot even if the config path matches.
func startFirstFeishuService(configPath, project, platform, appID string) error {
	mgr, err := daemon.NewManager()
	if err != nil {
		return fmt.Errorf("prepare background service: %w", err)
	}
	return firstFeishuService{
		manager:    mgr,
		official:   probeOfficialInstall(defaultOfficialProbe()),
		checkUnits: checkMigrationSuccessorRegistrations,
		waitReady:  waitForMigrationRuntimeReady,
	}.ensure(configPath, project, platform, appID)
}

type firstFeishuService struct {
	manager    daemon.Manager
	official   officialInstallState
	checkUnits func(string) error
	waitReady  func(daemon.Manager, string) (*daemon.Status, core.RuntimeHealth, error)
}

func (s firstFeishuService) ensure(configPath, project, platform, appID string) error {
	cfg := daemon.Config{ConfigPath: configPath, WorkDir: filepath.Dir(configPath), NoCaptureSecrets: true}
	if err := daemon.Resolve(&cfg); err != nil {
		return fmt.Errorf("resolve background service: %w", err)
	}
	// QR setup may spend time preparing tools. Another setup can rebind
	// this same project and platform while we wait or while the daemon starts.
	loadBinding := func() (*config.Config, error) {
		settings, err := config.Load(cfg.ConfigPath)
		if err != nil {
			return nil, fmt.Errorf("check service config: %w", err)
		}
		if len(settings.Projects) != 1 || settings.Projects[0].Name != project ||
			len(settings.Projects[0].Platforms) != 1 || settings.Projects[0].Platforms[0].Type != platform ||
			len(config.FindStarterPlaceholders(settings)) > 0 {
			return nil, fmt.Errorf("automatic setup requires a single configured project and platform")
		}
		if appID == "" || settings.Projects[0].Platforms[0].Options["app_id"] != appID {
			return nil, fmt.Errorf("bot binding changed during setup")
		}
		return settings, nil
	}
	settings, err := loadBinding()
	if err != nil {
		return err
	}
	opts := settings.Projects[0].Platforms[0].Options
	if opts["allow_from"] == config.PlaceholderFeishuAllowFrom {
		return fmt.Errorf("the bot owner could not be verified")
	}
	if err := core.ValidatePlatformOptions(platform, opts); err != nil {
		return fmt.Errorf("check %s setup: %w", platform, err)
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
	if _, err := loadBinding(); err != nil {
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
	if err := verifyFeishuRuntime(st, health, lockPath, project, platform, appID); err != nil {
		return err
	}
	_, err = loadBinding()
	return err
}

// A previous attempt may have started the bot but exited before readiness.
func (t feishuSetupTarget) serviceReady(path string) bool {
	meta, err := daemon.LoadMeta()
	if err != nil || meta.ConfigPath != path || t.allowFrom == config.PlaceholderFeishuAllowFrom {
		return false
	}
	mgr, err := daemon.NewManager()
	if err != nil {
		return false
	}
	dir := resolveDaemonDataDir(meta.DataDir, meta.WorkDir)
	st, health, err := waitForMigrationRuntimeReadyWithin(mgr, dir, 0, 0)
	lockPath := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".lock")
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
