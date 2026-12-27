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
func startFirstFeishuService(configPath, project, platform string) error {
	mgr, err := daemon.NewManager()
	if err != nil {
		return fmt.Errorf("prepare background service: %w", err)
	}
	return firstFeishuService{
		manager:    mgr,
		official:   probeOfficialInstall(defaultOfficialProbe()),
		checkUnits: checkMigrationSuccessorRegistrations,
		waitReady:  waitForMigrationRuntimeReady,
	}.ensure(configPath, project, platform)
}

type firstFeishuService struct {
	manager    daemon.Manager
	official   officialInstallState
	checkUnits func(string) error
	waitReady  func(daemon.Manager, string) (*daemon.Status, core.RuntimeHealth, error)
}

func (s firstFeishuService) ensure(configPath, project, platform string) error {
	cfg := daemon.Config{ConfigPath: configPath, WorkDir: filepath.Dir(configPath), NoCaptureSecrets: true}
	if err := daemon.Resolve(&cfg); err != nil {
		return fmt.Errorf("resolve background service: %w", err)
	}
	settings, err := config.Load(cfg.ConfigPath)
	if err != nil {
		return fmt.Errorf("check service config: %w", err)
	}
	if len(settings.Projects) != 1 || settings.Projects[0].Name != project ||
		len(settings.Projects[0].Platforms) != 1 || settings.Projects[0].Platforms[0].Type != platform ||
		len(config.FindStarterPlaceholders(settings)) > 0 {
		return fmt.Errorf("automatic setup requires a single configured project and platform")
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
	return nil
}
