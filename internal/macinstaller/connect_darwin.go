//go:build darwin

package macinstaller

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/daemon"
	"github.com/timmyagentic/codex-on-lark/internal/larkcli"
	"github.com/timmyagentic/codex-on-lark/internal/processgroup"
)

type ConnectOptions struct {
	ProjectDir        string
	InstallLarkCLI    bool
	ConfirmNewScan    bool
	ConfirmFullAccess bool
	OpenQR            bool
}
type setupAttempt struct {
	ProjectDir  string `json:"project_dir"`
	QRUncertain bool   `json:"qr_uncertain"`
}
type readyReport struct {
	SchemaVersion int    `json:"schema_version"`
	Reason        string `json:"reason,omitempty"`
	Project       string `json:"project"`
	BotName       string `json:"bot_name"`
	ChatURL       string `json:"chat_url"`
	ServiceReady  bool   `json:"service_ready"`
	ReplyVerified bool   `json:"reply_verified"`
}

func writeAttempt(path string, v setupAttempt) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), "attempt-")
	if e != nil {
		return e
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, e = f.Write(b); e != nil {
		_ = f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}

var savedAppID = regexp.MustCompile(`^cli_[A-Za-z0-9]+$`)

// Inspect only the fields used by the original first-use setup. A plain file
// (including an untouched starter) is not evidence a previous scan succeeded.
// A pending owner sentinel is safe to resume: feishu setup explicitly verifies
// its saved registration before making any changes, and never rescans a bound app.
func savedSetupBinding(path, dir string) (saved bool, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if config.IsUnusedFeishuStarter(string(raw)) {
		return false, nil
	}
	var c config.Config
	if err := toml.Unmarshal(raw, &c); err != nil {
		return false, errors.New("invalid saved configuration")
	}
	if len(c.Projects) != 1 {
		return false, errors.New("saved configuration is not a single first-use project")
	}
	p := c.Projects[0]
	if p.Name == "" || p.Agent.Type != config.StarterAgentType || len(p.Platforms) != 1 {
		return false, errors.New("saved configuration is not a matching first-use project")
	}
	wd, _ := p.Agent.Options["work_dir"].(string)
	resolved, e := filepath.EvalSymlinks(wd)
	if e != nil || !filepath.IsAbs(resolved) || resolved != dir {
		return false, errors.New("saved project directory mismatch")
	}
	b := p.Platforms[0]
	app, _ := b.Options["app_id"].(string)
	secret, _ := b.Options["app_secret"].(string)
	owner, _ := b.Options["allow_from"].(string)
	if (b.Type != "feishu" && b.Type != "lark") || !savedAppID.MatchString(app) || strings.TrimSpace(secret) == "" || secret == config.PlaceholderFeishuAppSecret || (owner != "*" && owner != config.PlaceholderFeishuAllowFrom && !config.IsFeishuOwner(owner)) {
		return false, errors.New("saved binding is not a complete first-use bot")
	}
	return true, nil
}

// Connect performs only first-time setup of an installer-owned runtime. The
// exact project directory is persisted before onboarding; a previously saved
// binding is resumed using the unchanged runtime setup code, never rebound.
func (i Installer) Connect(ctx context.Context, o ConnectOptions, emit func(State)) (State, error) {
	real := larkcli.RealProcess{}
	return i.connect(ctx, o, emit, connectDeps{probe: func(ctx context.Context) larkcli.ProbeResult { return larkcli.Probe(ctx, real) }, install: func(ctx context.Context) (larkcli.ProbeResult, error) { return larkcli.InstallOrUpgrade(ctx, real) }, npm: func() (string, error) { return real.LookPath("npm") }, loadMeta: daemon.LoadMeta})
}

type connectDeps struct {
	probe    func(context.Context) larkcli.ProbeResult
	install  func(context.Context) (larkcli.ProbeResult, error)
	npm      func() (string, error)
	loadMeta func() (*daemon.Meta, error)
}

func (i Installer) connect(ctx context.Context, o ConnectOptions, emit func(State), deps connectDeps) (State, error) {
	blocked := func(reason string) (State, error) { return i.state("connect", "blocked", reason), errors.New(reason) }
	if e := i.validate(); e != nil {
		return blocked("invalid_configuration")
	}
	if e := ensurePrivateDir(i.root()); e != nil {
		return blocked("unsafe_directory")
	}
	unlock, e := lock(i.root())
	if e != nil {
		return blocked("another_installation")
	}
	defer unlock()
	own, e := i.owned(ctx)
	if e != nil || !own {
		return blocked("runtime_not_verified")
	}
	dir, e := filepath.EvalSymlinks(o.ProjectDir)
	if e != nil || !filepath.IsAbs(dir) || dir == i.Home || dir == "/" {
		return blocked("invalid_project_directory")
	}
	st, e := os.Stat(dir)
	if e != nil || !st.IsDir() {
		return blocked("invalid_project_directory")
	}
	attemptPath := filepath.Join(i.root(), "setup.json")
	attempt := setupAttempt{ProjectDir: dir}
	existing, e := regular(attemptPath)
	if e != nil {
		return blocked("setup_state_invalid")
	}
	if existing {
		b, e := os.ReadFile(attemptPath)
		if e != nil || json.Unmarshal(b, &attempt) != nil || attempt.ProjectDir != dir {
			return blocked("resume_original_project")
		}
	}
	configDir := filepath.Join(i.Home, ".codex-on-lark")
	configPath := filepath.Join(configDir, "config.toml")
	paths, e := i.Probe()
	if e != nil {
		return blocked("inspection_failed")
	}
	// A later separately installed runtime must never be silently adopted.
	// Allow only the new config directory and matching launchd registration from
	// this transaction; check daemon metadata before invoking the existing setup.
	for _, p := range paths {
		if p == configDir && existing {
			continue
		}
		if existing && (p == "launchd:registered" || p == filepath.Join(i.Home, "Library", "LaunchAgents", "com.timmyagentic.codex-on-lark.service.plist")) {
			m, e := deps.loadMeta()
			if e != nil || filepath.Clean(m.BinaryPath) != i.RuntimePath() || filepath.Clean(m.ConfigPath) != configPath {
				return blocked("existing_service_needs_review")
			}
			continue
		}
		return blocked("existing_installation")
	}
	if info, e := os.Lstat(configDir); e == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		return blocked("unsafe_configuration_directory")
	}
	hasConfig, e := regular(configPath)
	if e != nil {
		return blocked("existing_config_needs_review")
	}
	savedBinding := false
	if hasConfig {
		if !existing {
			return blocked("existing_config_needs_review")
		}
		savedBinding, e = savedSetupBinding(configPath, dir)
		if e != nil {
			return blocked("existing_config_needs_review")
		}
	}
	if attempt.QRUncertain && !savedBinding && !o.ConfirmNewScan {
		return blocked("previous_scan_unconfirmed")
	}
	if !savedBinding && !o.ConfirmFullAccess {
		return blocked("full_access_confirmation_required")
	}
	if emit != nil {
		emit(i.state("dependencies", "running", ""))
	}
	probe := deps.probe(ctx)
	if probe.Status != larkcli.StatusReady {
		if !o.InstallLarkCLI {
			return blocked("lark_cli_required")
		}
		if _, e = deps.npm(); e != nil {
			return blocked("npm_required")
		}
		if _, e = deps.install(ctx); e != nil {
			return blocked("lark_cli_install_failed")
		}
	}
	if e = writeAttempt(attemptPath, setupAttempt{ProjectDir: dir, QRUncertain: true}); e != nil {
		return blocked("setup_state_invalid")
	}
	tmp, e := os.MkdirTemp(i.root(), "setup-")
	if e != nil {
		return blocked("setup_staging_failed")
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	qr := filepath.Join(tmp, "qr.png")
	report := filepath.Join(tmp, "ready.json")
	cctx, cancel := context.WithTimeout(ctx, 12*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, i.RuntimePath(), "feishu", "setup", "--config", configPath, "--qr-image", qr, "--setup-report", report)
	cmd.Dir = dir
	processgroup.Prepare(cmd)
	cmd.Cancel = func() error { return processgroup.Kill(cmd) }
	cmd.WaitDelay = 2 * time.Second
	// Do not forward potentially sensitive CLI diagnostic or QR URL text into an
	// Agent transcript. The private PNG and typed successful receipt are enough.
	if e = cmd.Start(); e != nil {
		_ = writeAttempt(attemptPath, attempt)
		return blocked("setup_start_failed")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	shown := false
	if emit != nil {
		emit(i.state("connect", "running", "checking_codex_and_binding"))
	}
	for {
		select {
		case e := <-done:
			if !shown {
				if _, err := os.Stat(qr); err == nil {
					shown = true
				}
			}
			if e != nil {
				if b, err := os.ReadFile(report); err == nil {
					var r readyReport
					if json.Unmarshal(b, &r) == nil && r.SchemaVersion == 1 && !r.ServiceReady {
						switch r.Reason {
						case "codex_login_required", "codex_check_failed":
							// A typed preflight failure is emitted before the QR flow.
							// Preserve a previously uncertain attempt rather than clearing it.
							if !shown && ctx.Err() == nil {
								_ = writeAttempt(attemptPath, attempt)
							}
							return blocked(r.Reason)
						}
					}
				}
				return blocked("setup_incomplete")
			}
			b, e := os.ReadFile(report)
			var r readyReport
			if e != nil || json.Unmarshal(b, &r) != nil || r.SchemaVersion != 1 || !r.ServiceReady || r.ReplyVerified {
				return blocked("readiness_not_confirmed")
			}
			m, e := deps.loadMeta()
			if e != nil || filepath.Clean(m.BinaryPath) != i.RuntimePath() || filepath.Clean(m.ConfigPath) != configPath {
				return blocked("existing_service_needs_review")
			}
			_ = writeAttempt(attemptPath, setupAttempt{ProjectDir: dir})
			s := i.state("connected", "ready", "bot_verified_online")
			s.ServiceReady = true
			s.Project = r.Project
			s.BotName = r.BotName
			s.ChatURL = r.ChatURL
			return s, nil
		case <-tick.C:
			if !shown {
				if info, e := os.Stat(qr); e == nil && info.Size() > 8 {
					shown = true
					s := i.state("connect", "user_action_required", "scan_qr")
					s.QRImage = qr
					if emit != nil {
						emit(s)
					}
					if o.OpenQR {
						go func() { _ = exec.Command("/usr/bin/open", qr).Run() }()
					}
				}
			}
		}
	}
}

// Permissions opens the existing runtime helper from the actual installed path.
// Calling it is optional and must be explicitly selected by the user.
func (i Installer) Permissions(ctx context.Context) (State, error) {
	own, e := i.owned(ctx)
	if e != nil || !own {
		return i.state("permissions", "blocked", "runtime_not_verified"), errors.New("runtime not verified")
	}
	m, e := daemon.LoadMeta()
	if e != nil || filepath.Clean(m.BinaryPath) != i.RuntimePath() {
		return i.state("permissions", "blocked", "existing_service_needs_review"), errors.New("service not owned")
	}
	c := exec.CommandContext(ctx, i.RuntimePath(), "permissions", "setup")
	if e = c.Run(); e != nil {
		return i.state("permissions", "blocked", "permission_setup_deferred"), e
	}
	return i.state("permissions", "ready", "permission_review_completed"), nil
}
