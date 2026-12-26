package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
	"github.com/timmyagentic/cc-connect-next/daemon"
)

// Automatic setup never takes over an existing service, even when it would
// be possible to force a reinstall or switch the official installation.
func startFirstFeishuService(configPath, projectName string) error {
	mgr, err := daemon.NewManager()
	if err != nil {
		return fmt.Errorf("prepare background service: %w", err)
	}
	service := firstFeishuService{
		manager:      mgr,
		systemScope:  runtime.GOOS == "linux" && os.Geteuid() == 0,
		official:     probeOfficialInstall(defaultOfficialProbe()),
		checkUnits:   checkMigrationSuccessorRegistrations,
		socketActive: runtimeAPIReachable,
		waitReady:    waitForMigrationRuntimeReady,
	}
	return service.start(configPath, projectName)
}

type firstFeishuService struct {
	manager      daemon.Manager
	systemScope  bool
	official     officialInstallState
	checkUnits   func(string) error
	socketActive func(context.Context, string) (bool, error)
	waitReady    func(daemon.Manager, string) (*daemon.Status, core.RuntimeHealth, error)
}

func (s firstFeishuService) start(configPath, projectName string) error {
	cfg := daemon.Config{ConfigPath: configPath, WorkDir: filepath.Dir(configPath), NoCaptureSecrets: true}
	if err := daemon.Resolve(&cfg); err != nil {
		return fmt.Errorf("resolve background service: %w", err)
	}
	// --no-capture-secrets retains proxies. Do not automatically persist
	// proxy credentials in the service registration either.
	for key, value := range cfg.EnvExtra {
		if strings.ContainsAny(value, "@?#") {
			delete(cfg.EnvExtra, key)
		}
	}
	// Use the same explicitly selected local installation as the login check.
	for _, key := range []string{"CODEX_HOME", "CODEX_CLI_PATH"} {
		if path := os.Getenv(key); filepath.IsAbs(path) && !strings.ContainsAny(path, "\r\n") {
			if cfg.EnvExtra == nil {
				cfg.EnvExtra = make(map[string]string)
			}
			cfg.EnvExtra[key] = path
		}
	}
	settings, err := config.Load(cfg.ConfigPath)
	if err != nil {
		return fmt.Errorf("load background service config: %w", err)
	}
	platform, err := firstServicePlatform(settings, projectName)
	if err != nil {
		return err
	}
	if (s.official.Running || s.official.AutostartArmed || s.official.ProbeErr != nil) &&
		len(officialCredentialOverlap(s.official, collectConfigAppIDs(settings))) > 0 {
		return fmt.Errorf("official CC Connect may already be using this bot")
	}

	// The system service is shared across paths. Serialize setup attempts
	// using a separate lock so the child can acquire its own config lock.
	guard, err := AcquireInstanceLock(filepath.Join(daemon.DefaultDataDir(), "daemon.json"))
	if err != nil {
		return fmt.Errorf("lock background service setup: %w", err)
	}
	defer guard.Release()
	status, err := s.manager.Status()
	if err != nil {
		return fmt.Errorf("inspect background service: %w", err)
	}
	if status == nil || (status.Running && !status.Installed) || (!status.Running && status.PID > 0) {
		return fmt.Errorf("cannot verify background service registration")
	}
	if status.Installed {
		meta, err := daemon.LoadMeta()
		if err != nil || filepath.Clean(meta.ConfigPath) != cfg.ConfigPath {
			return fmt.Errorf("an existing service is not registered to this config")
		}
		if meta.WorkDir != "" {
			cfg.WorkDir = meta.WorkDir
		}
	}
	if status.Running {
		// Never disturb an active service or claim it loaded the current bot
		// credentials without restarting it.
		return fmt.Errorf("a background service is already running; cannot verify it loaded the current bot without restarting it. Check `cc-connect-next daemon status` or run `cc-connect-next daemon restart` after active tasks finish")
	}
	dataDir := resolveDaemonDataDir(settings.DataDir, cfg.WorkDir)
	if err := s.activate(cfg, dataDir, status.Installed); err != nil {
		return err
	}

	st, health, err := s.waitReady(s.manager, dataDir)
	if err != nil {
		return fmt.Errorf("wait for background service readiness: %w", err)
	}
	lockPath := filepath.Join(filepath.Dir(cfg.ConfigPath), "."+filepath.Base(cfg.ConfigPath)+".lock")
	if st == nil || !st.Installed || !st.Running || !health.Ready || (st.PID > 0 && st.PID != readPIDFromLockFile(lockPath)) {
		return fmt.Errorf("cannot verify the running service owns this config")
	}
	for _, p := range health.Projects {
		if p.Name == projectName && p.Ready {
			for _, target := range p.Platforms {
				if target.Name == platform && target.State == core.RuntimePlatformReady {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("the running service has not loaded %s for %q. Restart the service after active tasks finish", platform, projectName)
}

func firstServicePlatform(cfg *config.Config, projectName string) (string, error) {
	if len(config.FindStarterPlaceholders(cfg)) != 0 {
		return "", fmt.Errorf("setup is incomplete")
	}
	for _, project := range cfg.Projects {
		if project.Name != projectName {
			continue
		}
		for _, p := range project.Platforms {
			if p.Type == "feishu" || p.Type == "lark" {
				if err := core.ValidatePlatformOptions(p.Type, p.Options); err != nil {
					return "", fmt.Errorf("check %s setup: %w", p.Type, err)
				}
				return p.Type, nil
			}
		}
	}
	return "", fmt.Errorf("no Feishu or Lark connection for project %q", projectName)
}

func (s firstFeishuService) activate(cfg daemon.Config, dataDir string, installed bool) error {
	if s.systemScope {
		return fmt.Errorf("run automatic setup as a regular user to install a user service")
	}
	lock, err := AcquireInstanceLock(cfg.ConfigPath)
	if err != nil {
		return fmt.Errorf("check for existing instance: %w", err)
	}
	lock.Release()
	ctx, cancel := context.WithTimeout(context.Background(), migrationHealthProbeTimeout)
	defer cancel()
	active, err := s.socketActive(ctx, resolveSocketPath(dataDir))
	if err != nil {
		return fmt.Errorf("check local runtime: %w", err)
	}
	if active {
		return fmt.Errorf("another instance is using the same data directory")
	}
	if installed {
		if err := s.manager.Start(); err != nil {
			return fmt.Errorf("start existing background service: %w", err)
		}
		return nil
	}
	if err := s.checkUnits(""); err != nil {
		return fmt.Errorf("cannot safely install a second systemd service")
	}
	if err := s.manager.Install(cfg); err != nil {
		return fmt.Errorf("install background service: %w", err)
	}
	if err := saveDaemonInstallMeta(cfg, dataDir); err != nil {
		return fmt.Errorf("service installed but could not record its config: %w", err)
	}
	return nil
}
