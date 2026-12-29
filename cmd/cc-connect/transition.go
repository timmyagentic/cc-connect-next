package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
	"github.com/timmyagentic/cc-connect-next/daemon"
	"github.com/timmyagentic/cc-connect-next/internal/appfeatures"
	"github.com/timmyagentic/cc-connect-next/internal/transition"
)

// Check the whole installation, not just the bot that initiated an update.
// Keep local diagnostics separate from the redacted report sent to chat.
type transitionPlan struct {
	source       transition.Inputs
	lang         *core.I18n
	issues       []core.MsgKey
	incompatible []string
	installation appfeatures.Installation
}

func (p *transitionPlan) block(key core.MsgKey) {
	for _, k := range p.issues {
		if k == key {
			return
		}
	}
	p.issues = append(p.issues, key)
}

func samePath(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func inspectTransition(ctx context.Context, path string, tools larkCLIProcess) transitionPlan {
	p := transitionPlan{lang: core.NewI18n(core.LangChinese)}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		p.block(core.MsgBridgeConfig)
		return p
	}
	inst, err := appfeatures.DetectUpdateInstallation("")
	if err != nil {
		p.block(core.MsgBridgeConfig)
		return p
	}
	p.installation = inst
	// A terminal may be in a different project. The registered service wins
	// over a config.toml discovered in the terminal's working directory.
	meta, err := daemon.LoadMeta()
	if err != nil && !os.IsNotExist(err) {
		p.block(core.MsgBridgeConfig)
		return p
	}
	if meta != nil {
		if meta.BinaryPath != "" && !samePath(inst.ExecutablePath, meta.BinaryPath) {
			p.block(core.MsgBridgeConfig)
		}
		if meta.ConfigPath != "" {
			if path != "" && !samePath(path, meta.ConfigPath) {
				p.block(core.MsgBridgeConfig)
			}
			path = meta.ConfigPath
		}
	}
	old := filepath.Join(home, ".cc-connect-next")
	current := filepath.Join(home, ".codex-on-lark")
	if _, err := os.Lstat(current); err == nil {
		if !samePath(old, current) {
			p.block(core.MsgBridgeConflict)
		}
	} else if !os.IsNotExist(err) {
		p.block(core.MsgBridgeConflict)
	}
	if path == "" {
		path = resolveConfigPath("")
		defaultPath := filepath.Join(old, "config.toml")
		if _, err := os.Stat(defaultPath); err == nil && !samePath(defaultPath, path) {
			p.block(core.MsgBridgeConfig)
		}
	}
	path, err = filepath.Abs(path)
	if err != nil {
		p.block(core.MsgBridgeConfig)
		return p
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		p.block(core.MsgBridgeConfig)
		return p
	}
	cfg, err := config.Load(path)
	if err != nil || len(cfg.Projects) == 0 {
		p.block(core.MsgBridgeConfig)
		return p
	}
	p.lang = core.NewI18n(configLanguage(cfg.Language))
	data := cfg.DataDir
	if !filepath.IsAbs(data) && meta != nil && meta.WorkDir != "" {
		data = filepath.Join(meta.WorkDir, data)
	}
	data, err = filepath.Abs(data)
	if err != nil {
		p.block(core.MsgBridgeConfig)
		return p
	}
	if meta != nil && meta.DataDir != "" && filepath.Clean(meta.DataDir) != data && !samePath(meta.DataDir, data) {
		p.block(core.MsgBridgeConfig)
	}
	if st, err := os.Stat(data); err != nil || !st.IsDir() {
		p.block(core.MsgBridgeConfig)
		return p
	}
	if len(config.FindStarterPlaceholders(cfg)) > 0 {
		p.block(core.MsgBridgeConfig)
	}
	p.source = transition.Inputs{ConfigDigest: sha256.Sum256(raw), Home: home, Data: data, Config: path, Executable: inst.ExecutablePath, PackageDir: inst.PackageDir}
	for _, proj := range cfg.Projects {
		work, _ := proj.Agent.Options["work_dir"].(string)
		if file := sessionStorePath(data, proj.Name, work); filepath.Dir(file) == data {
			p.source.LegacySessions = append(p.source.LegacySessions, filepath.Base(file))
		}
		unsupported := proj.Agent.Type != "codex" || len(proj.Platforms) == 0
		for _, platform := range proj.Platforms {
			if platform.Type != "feishu" && platform.Type != "lark" {
				unsupported = true
				continue
			}
			id, _ := platform.Options["app_id"].(string)
			secret, _ := platform.Options["app_secret"].(string)
			if strings.TrimSpace(id) == "" || strings.TrimSpace(secret) == "" || strings.Contains(id, "${") || strings.Contains(secret, "${") {
				p.block(core.MsgBridgeConfig)
			}
		}
		if unsupported {
			p.incompatible = append(p.incompatible, proj.Name)
			p.block(core.MsgBridgeAdapter)
			continue
		}
		if !codexAvailable(proj.Agent.Options, home) {
			p.block(core.MsgBridgeCodex)
		}
	}
	if len(p.incompatible) == 0 && !hasLarkSkills(ctx, tools) {
		p.block(core.MsgBridgeLark)
	}
	return p
}

func codexAvailable(opts map[string]any, home string) bool {
	cmd, _ := core.ParseCmdOpts(opts, "")
	if cmd == "" {
		cmd = strings.TrimSpace(os.Getenv("CODEX_CLI_PATH"))
	}
	if cmd != "" {
		_, err := exec.LookPath(cmd)
		return err == nil
	}
	if _, err := exec.LookPath("codex"); err == nil {
		return true
	}
	if runtime.GOOS != "darwin" {
		return false
	}
	for _, root := range []string{"/Applications", filepath.Join(home, "Applications")} {
		for _, app := range []string{"Codex.app", "ChatGPT.app"} {
			for _, layout := range []string{"Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex", "Contents/Resources/codex"} {
				if _, err := exec.LookPath(filepath.Join(root, app, layout)); err == nil {
					return true
				}
			}
		}
	}
	return false
}

// Probe built-in metadata only. Do not log in, install tools, sync profiles,
// send a message, or expose a subprocess's output to an IM recipient.
func hasLarkSkills(parent context.Context, tools larkCLIProcess) bool {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	bin, err := tools.LookPath("lark-cli")
	if err != nil {
		return false
	}
	type skill struct {
		Name string `json:"name"`
	}
	var list []skill
	for i := 0; i < 2; i++ {
		raw, _, err := tools.Run(ctx, bin, []string{"skills", "list", "--json"}, "")
		if err != nil {
			return false
		}
		var env struct {
			OK     bool
			Skills []skill
			Data   struct{ Skills []skill }
		}
		if json.Unmarshal([]byte(raw), &env) == nil && env.OK {
			list = env.Skills
			if len(list) == 0 {
				list = env.Data.Skills
			}
		} else if json.Unmarshal([]byte(raw), &list) != nil {
			continue
		}
		break
	}
	if len(list) == 0 {
		return false
	}
	name := list[0].Name
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, " \t\n\r/\\") {
		return false
	}
	raw, _, err := tools.Run(ctx, bin, []string{"skills", "read", name, "--json"}, "")
	var read struct {
		OK             *bool
		Skill, Content string
		Data           struct{ Skill, Content string }
	}
	if err != nil || json.Unmarshal([]byte(raw), &read) != nil || read.OK != nil && !*read.OK {
		return false
	}
	if read.Content == "" {
		read.Skill, read.Content = read.Data.Skill, read.Data.Content
	}
	return strings.TrimSpace(read.Content) != "" && (read.Skill == "" || read.Skill == name)
}

func transitionGuard(configPath string) core.TransitionCheck {
	return func(ctx context.Context, snapshot bool) ([]core.MsgKey, string) {
		var dir string
		p := inspectTransition(ctx, configPath, realLarkCLIProcess{})
		if snapshot && len(p.issues) == 0 {
			var err error
			dir, err = transition.Save(ctx, p.source)
			if err != nil {
				p.block(core.MsgBridgeBackupError)
			}
		}
		return p.issues, dir
	}
}

func (p transitionPlan) show(out io.Writer) {
	_, _ = fmt.Fprintln(out, p.lang.T(core.MsgBridgeTitle))
	if p.installation.Kind != "" {
		_, _ = fmt.Fprintf(out, "%s: %s\n", p.lang.T(core.MsgBridgeInstall), p.installation.Kind)
	}
	for _, issue := range p.issues {
		_, _ = fmt.Fprintln(out, p.lang.T(issue))
	}
	for _, name := range p.incompatible {
		_, _ = fmt.Fprintf(out, "  - %q\n", name)
	}
	if len(p.issues) == 0 {
		_, _ = fmt.Fprintln(out, p.lang.T(core.MsgBridgeReady))
	}
}

// The CLI has no in-process task coordinator. Hold the service's instance
// lock across the snapshot AND apply, or leave the live service untouched.
func prepareTransitionUpdate(ctx context.Context, out io.Writer) (*InstanceLock, string, error) {
	p := inspectTransition(ctx, "", realLarkCLIProcess{})
	p.show(out)
	if len(p.issues) != 0 {
		return nil, "", errors.New(p.lang.T(core.MsgBridgeStopped))
	}
	lock, err := AcquireInstanceLock(p.source.Config)
	if err != nil {
		return nil, "", errors.New(p.lang.T(core.MsgBridgeBusy))
	}
	dir, err := transition.Save(ctx, p.source)
	if err != nil {
		lock.Release()
		return nil, "", errors.New(p.lang.T(core.MsgBridgeBackupError))
	}
	_, _ = fmt.Fprintln(out, p.lang.T(core.MsgBridgeSaved), dir)
	return lock, dir, nil
}

func runTransition(args []string, out io.Writer) int {
	if len(args) == 0 {
		args = []string{"check"}
	}
	flags := flag.NewFlagSet("transition", flag.ContinueOnError)
	flags.SetOutput(out)
	path := flags.String("config", "", "config.toml")
	flags.Usage = func() {
		_, _ = fmt.Fprintln(out, "cc-connect-next transition [check|backup|alias|verify|rollback] [--config PATH]")
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		flags.Usage()
		return 0
	}
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return 2
	}
	if args[0] == "verify" && *path == "" {
		return verifyTransition(out)
	}
	if args[0] == "rollback" && *path == "" {
		return rollbackTransition(out)
	}
	if args[0] != "check" && args[0] != "backup" && args[0] != "alias" {
		flags.Usage()
		return 2
	}
	ctx := context.Background()
	p := inspectTransition(ctx, *path, realLarkCLIProcess{})
	p.show(out)
	if args[0] == "check" {
		_, _ = fmt.Fprintln(out, p.lang.T(core.MsgBridgeHelp))
		if len(p.issues) > 0 {
			return 1
		}
		return 0
	}
	if p.source.Config == "" || slices.Contains(p.issues, core.MsgBridgeConfig) || slices.Contains(p.issues, core.MsgBridgeConflict) {
		return 1
	}
	if args[0] == "alias" {
		if len(p.issues) > 0 {
			return 1
		}
		alias, err := transitionAlias(p.installation)
		if err != nil {
			_, _ = fmt.Fprintln(out, err)
			return 1
		}
		_, _ = fmt.Fprintln(out, p.lang.T(core.MsgBridgeAlias), alias)
		return 0
	}
	dir, err := transition.Save(ctx, p.source)
	if err != nil {
		_, _ = fmt.Fprintln(out, p.lang.T(core.MsgBridgeBackupError), err)
		return 1
	}
	_, _ = fmt.Fprintln(out, p.lang.T(core.MsgBridgeSaved), dir)
	return 0
}

// Aliases are opt-in. Never replace the other package's executable or ask
// the npm package manager to take ownership of the new command.
func transitionAlias(inst appfeatures.Installation) (string, error) {
	if runtime.GOOS == "windows" {
		return "", errors.New("use cc-connect-next on Windows")
	}
	target := inst.ExecutablePath
	if inst.Kind == appfeatures.InstallNPM {
		target = filepath.Join(inst.NPMPrefix, "bin", "cc-connect-next")
		if !samePath(target, filepath.Join(inst.PackageDir, "run.js")) {
			return "", errors.New("npm launcher mismatch")
		}
	}
	if filepath.Base(target) != "cc-connect-next" {
		return "", errors.New("unrecognized executable name")
	}
	dst := filepath.Join(filepath.Dir(target), "codex-on-lark")
	if existing, err := exec.LookPath("codex-on-lark"); errors.Is(err, exec.ErrDot) || (err == nil && !samePath(existing, target)) {
		return "", errors.New("codex-on-lark already installed")
	}
	if samePath(dst, target) {
		return dst, nil
	}
	if err := os.Symlink(filepath.Base(target), dst); err != nil {
		return "", err
	}
	return dst, nil
}

func rollbackTransition(out io.Writer) int {
	home, e := os.UserHomeDir()
	if e != nil {
		return 1
	}
	exe, e := os.Executable()
	if e != nil {
		return 1
	}
	receipt, err := transition.ReadRecovery(home, exe)
	if err != nil {
		_, _ = fmt.Fprintln(out, err)
		return 1
	}
	lang := core.NewI18n(core.LangChinese)
	if cfg, err := config.Load(receipt.Config); err == nil {
		lang = core.NewI18n(configLanguage(cfg.Language))
	}
	lock, err := AcquireInstanceLock(receipt.Config)
	if err != nil {
		_, _ = fmt.Fprintln(out, lang.T(core.MsgBridgeBusy))
		return 1
	}
	defer lock.Release()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err = receipt.Restore(ctx, filepath.Dir(exe)); err != nil {
		_, _ = fmt.Fprintln(out, err)
		return 1
	}
	_, _ = fmt.Fprintln(out, lang.T(core.MsgBridgeRestored))
	return 0
}

// If exec itself failed, no replacement daemon was started. Never displace
// another process that has already taken the instance lock.
func retryPreviousProgram(configPath, dir, path string) error {
	lock, err := AcquireInstanceLock(configPath)
	if err != nil {
		return err
	}
	err = transition.RestoreFailedInstall(dir, path)
	lock.Release()
	if err != nil {
		return err
	}
	return restartProcess(path)
}

// The saved CLI can verify the replacement even if the replacement has no
// transition subcommand. A process merely running is not proof of readiness.
func verifyTransition(out io.Writer) int {
	home, err := os.UserHomeDir()
	if err != nil {
		return 1
	}
	exe, err := os.Executable()
	if err != nil {
		return 1
	}
	r, err := transition.ReadRecovery(home, exe)
	if err != nil {
		_, _ = fmt.Fprintln(out, err)
		return 1
	}
	cfg, err := config.Load(filepath.Join(filepath.Dir(exe), "config.toml"))
	if err != nil {
		_, _ = fmt.Fprintln(out, core.NewI18n(core.LangChinese).T(core.MsgBridgeConfig))
		return 1
	}
	lang := core.NewI18n(configLanguage(cfg.Language))
	if !transitionServiceReady(r, cfg) {
		_, _ = fmt.Fprintln(out, lang.T(core.MsgBridgeOffline))
		return 1
	}
	_, _ = fmt.Fprintln(out, lang.T(core.MsgBridgeOnline))
	return 0
}

func transitionServiceReady(r transition.Recovery, cfg *config.Config) bool {
	meta, err := daemon.LoadMeta()
	if err != nil || !samePath(meta.ConfigPath, r.Config) || !samePath(meta.BinaryPath, r.Executable) || !filepath.IsAbs(r.Data) {
		return false
	}
	mgr, err := daemon.NewManager()
	if err != nil {
		return false
	}
	st, health, err := waitForMigrationRuntimeReadyWithin(mgr, r.Data, 0, 0)
	if err != nil || st == nil || !st.Installed || !st.Running || st.PID <= 0 {
		return false
	}
	lock := filepath.Join(filepath.Dir(r.Config), "."+filepath.Base(r.Config)+".lock")
	return st.PID == readPIDFromLockFile(lock) && transitionBindingsReady(cfg, health)
}

func transitionBindingsReady(cfg *config.Config, health core.RuntimeHealth) bool {
	if !health.Ready || len(cfg.Projects) == 0 || len(health.Projects) != len(cfg.Projects) {
		return false
	}
	type binding struct{ project, platform, fingerprint string }
	expected := make(map[binding]int)
	for _, p := range cfg.Projects {
		if len(p.Platforms) == 0 {
			return false
		}
		for _, platform := range p.Platforms {
			id, _ := platform.Options["app_id"].(string)
			if strings.TrimSpace(id) == "" {
				return false
			}
			expected[binding{p.Name, platform.Type, core.BindingFingerprint(id)}]++
		}
	}
	for _, p := range health.Projects {
		if !p.Ready || len(p.Platforms) == 0 {
			return false
		}
		for _, v := range p.Platforms {
			b := binding{p.Name, v.Name, v.BindingFingerprint}
			if v.State != core.RuntimePlatformReady || expected[b] < 1 {
				return false
			}
			expected[b]--
		}
	}
	for _, count := range expected {
		if count != 0 {
			return false
		}
	}
	return true
}
