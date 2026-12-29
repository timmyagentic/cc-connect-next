package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	ccconfig "github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/identity"
	"github.com/timmyagentic/codex-on-lark/internal/larkcli"
)

type larkCLITarget = larkcli.Target
type larkCLISetupOptions = larkcli.SetupOptions
type larkCLISetupResult = larkcli.SetupResult
type larkCLIProfile = larkcli.Profile
type larkCLIWhoAmI = larkcli.WhoAmI
type larkCLIProcess = larkcli.Process
type realLarkCLIProcess = larkcli.RealProcess

func resolveLarkCLITarget(configPath, projectName string, platformIndex int) (larkCLITarget, error) {
	if platformIndex < 0 {
		return larkCLITarget{}, fmt.Errorf("--platform-index must be >= 0")
	}
	cfg, err := ccconfig.Load(configPath)
	if err != nil {
		return larkCLITarget{}, fmt.Errorf("load config %s: %w", configPath, err)
	}
	projectName = strings.TrimSpace(projectName)
	candidates, projectFound := collectLarkCLITargetCandidates(cfg, projectName)
	if projectName != "" && !projectFound {
		return larkCLITarget{}, fmt.Errorf("project %q not found", projectName)
	}
	if len(candidates) == 0 {
		if projectName != "" {
			return larkCLITarget{}, fmt.Errorf("project %q has no Feishu/Lark platform", projectName)
		}
		return larkCLITarget{}, errors.New("no Feishu/Lark platform is configured")
	}

	var target larkCLITarget
	if projectName == "" && platformIndex > 0 {
		return larkCLITarget{}, errors.New("--platform-index is scoped to one project; use --project as well")
	}
	if projectName == "" {
		uniqueAppIDs := make(map[string]struct{})
		for _, candidate := range candidates {
			uniqueAppIDs[candidate.AppID] = struct{}{}
		}
		if len(uniqueAppIDs) != 1 {
			projects := make([]string, 0, len(candidates))
			for _, candidate := range candidates {
				if !slices.Contains(projects, candidate.ProjectName) {
					projects = append(projects, candidate.ProjectName)
				}
			}
			return larkCLITarget{}, fmt.Errorf("multiple Feishu/Lark bots are configured for projects %s; use --project", strings.Join(projects, ", "))
		}
		target = candidates[0]
	} else if platformIndex > 0 {
		for _, candidate := range candidates {
			if candidate.PlatformIndex == platformIndex {
				target = candidate
				break
			}
		}
		if target.ProjectName == "" {
			return larkCLITarget{}, fmt.Errorf("--platform-index %d is out of range for project %q", platformIndex, projectName)
		}
	} else {
		if len(candidates) != 1 {
			return larkCLITarget{}, fmt.Errorf("project %q has %d Feishu/Lark platforms; use --platform-index", projectName, len(candidates))
		}
		target = candidates[0]
	}

	if target.AppID == "" || target.AppSecret == "" {
		return larkCLITarget{}, fmt.Errorf("project %q Feishu/Lark platform %d is missing app_id/app_secret; run "+identity.Command()+" feishu setup first", target.ProjectName, target.PlatformIndex)
	}
	return target, nil
}

func collectLarkCLITargetCandidates(cfg *ccconfig.Config, projectName string) ([]larkCLITarget, bool) {
	var candidates []larkCLITarget
	projectFound := projectName == ""
	for _, project := range cfg.Projects {
		if projectName != "" && project.Name != projectName {
			continue
		}
		projectFound = true
		familyIndex := 0
		for _, platform := range project.Platforms {
			if platform.Type != "feishu" && platform.Type != "lark" {
				continue
			}
			familyIndex++
			appID, _ := platform.Options["app_id"].(string)
			appSecret, _ := platform.Options["app_secret"].(string)
			candidates = append(candidates, larkCLITarget{
				ProjectName:   project.Name,
				PlatformType:  platform.Type,
				PlatformIndex: familyIndex,
				AppID:         strings.TrimSpace(appID),
				AppSecret:     strings.TrimSpace(appSecret),
			})
		}
	}
	return candidates, projectFound
}

// preflightRequiredLarkCLI verifies official lark-cli and its built-in Skills
// capability BEFORE onboarding mutates config or issues a QR code. When missing
// or outdated, it installs/upgrades via the official npm package ONLY with
// explicit flag (--lark-cli) or interactive user confirmation — never silently
// skipping, never ignoring refusal, and never running global skills installers.
func preflightRequiredLarkCLI(ctx context.Context, out io.Writer, in io.Reader, allowAutoInstall, interactive bool, proc larkCLIProcess) (larkcli.ProbeResult, error) {
	if proc == nil {
		return larkcli.ProbeResult{}, errors.New("lark-cli process runner is unavailable")
	}
	probe := larkcli.Probe(ctx, proc)
	if probe.Status == larkcli.StatusReady {
		return probe, nil
	}
	if probe.Status != larkcli.StatusMissing && probe.Status != larkcli.StatusOutdated {
		return probe, fmt.Errorf("official lark-cli preflight failed: %s. %s", probe.Reason, probe.Remediation)
	}

	actionVerb := "安装"
	if probe.Status == larkcli.StatusOutdated {
		actionVerb = "升级"
	}
	if !allowAutoInstall {
		if !interactive {
			return probe, fmt.Errorf(
				"official lark-cli with built-in Skills is required (%s). Non-interactive setup will not install/upgrade automatically without `--lark-cli`; run `npm install -g @larksuite/cli@latest` or rerun with `--lark-cli`",
				probe.Reason,
			)
		}
		_, _ = fmt.Fprintf(out, "ℹ️  Codex on Lark 依赖官方 lark-cli（含内置 Skills）：%s。\n", probe.ReasonZH)
		_, _ = fmt.Fprintln(out, "   将仅通过 `npm install -g @larksuite/cli@latest` 安装/升级官方 CLI，不会改动个人默认 profile，也不会安装全局 Skills 副本。")
		if !promptYesNoExplicit(in, out, fmt.Sprintf("是否现在%s官方 lark-cli？", actionVerb)) {
			return probe, errors.New(
				"lark-cli installation declined by user; install official lark-cli with `npm install -g @larksuite/cli@latest` and rerun `" + identity.Command() + " feishu setup`",
			)
		}
	}

	_, _ = fmt.Fprintf(out, "正在通过官方 npm 包%s lark-cli (`@larksuite/cli@latest`)...\n", actionVerb)
	installedProbe, err := larkcli.InstallOrUpgrade(ctx, proc)
	if err != nil {
		return installedProbe, err
	}
	_, _ = fmt.Fprintf(out, "✅ 官方 lark-cli v%s 已就绪（内置 %d 个官方 Skills）。\n", installedProbe.Version, installedProbe.SkillCount)
	return installedProbe, nil
}

// prepareProjectToolsInConfig binds and verifies a project bot's isolated lark-cli
// profile without changing the user's global default profile, then persists
// the per-platform binding into config.toml.
func prepareProjectToolsInConfig(configPath string, target larkCLITarget, proc larkCLIProcess) error {
	_, err := prepareProjectToolsWithResultInConfig(context.Background(), configPath, target, larkCLISetupOptions{
		InstallIfMissing:  false,
		UpgradeIfOutdated: false,
		PreserveDefaults:  true,
	}, proc)
	return err
}

func prepareProjectToolsWithResultInConfig(ctx context.Context, configPath string, target larkCLITarget, opts larkCLISetupOptions, proc larkCLIProcess) (larkCLISetupResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	result, err := setupLarkCLICompanion(ctx, target, opts, proc)
	if err != nil {
		return result, err
	}
	if strings.TrimSpace(configPath) == "" {
		configPath = ccconfig.ConfigPath
	}
	if err := ccconfig.SaveFeishuPlatformToolProfileIn(configPath, target.ProjectName, target.PlatformIndex, target.AppID, result.ProfileName); err != nil {
		return result, err
	}
	return result, nil
}

func setupLarkCLICompanion(ctx context.Context, target larkCLITarget, opts larkCLISetupOptions, process larkCLIProcess) (larkCLISetupResult, error) {
	if opts.InstallIfMissing && !opts.UpgradeIfOutdated {
		opts.UpgradeIfOutdated = true
	}
	return larkcli.EnsureProfile(ctx, target, opts, process)
}

func resolveLarkCLICompanionFlags(yes, no bool) (decided, apply bool, err error) {
	if yes && no {
		return false, false, errors.New("--lark-cli and --no-lark-cli cannot be combined")
	}
	if no {
		return false, false, errors.New("--no-lark-cli is no longer supported: official lark-cli is a required dependency of Codex on Lark; verify or repair with `" + identity.Command() + " lark-cli doctor` or `" + identity.Command() + " lark-cli setup`")
	}
	if yes {
		return true, true, nil
	}
	return false, false, nil
}

func runLarkCLI(args []string) int {
	return runLarkCLICommand(args, os.Stdout, os.Stderr, realLarkCLIProcess{})
}

func runLarkCLICommand(args []string, stdout, stderr io.Writer, process larkCLIProcess) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printLarkCLIUsage(stdout)
		return 0
	}
	switch args[0] {
	case "setup":
		return runLarkCLISetupCommand(args[1:], stdout, stderr, process)
	case "doctor", "status", "check":
		return runLarkCLIDoctorCommand(args[1:], stdout, stderr, process)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown lark-cli subcommand %q\n\n", args[0])
		printLarkCLIUsage(stderr)
		return 2
	}
}

func runLarkCLISetupCommand(args []string, stdout, stderr io.Writer, process larkCLIProcess) int {
	fs := flag.NewFlagSet("lark-cli setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", "", "path to codex-on-lark config file")
	project := fs.String("project", "", "project whose Feishu/Lark bot should be bound")
	platformIndex := fs.Int("platform-index", 0, "1-based index among Feishu/Lark platforms in the project")
	profileName := fs.String("profile", "", "lark-cli profile name (default: codex-on-lark-<project>)")
	setDefault := fs.Bool("set-default", false, "also switch the global default lark-cli profile to this bot (default: preserve existing global default)")
	fs.Usage = func() { printLarkCLIUsage(stderr) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	configPath := resolveConfigPath(*configFile)
	ccconfig.ConfigPath = configPath
	target, err := resolveLarkCLITarget(configPath, *project, *platformIndex)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "lark-cli setup: %v\n", err)
		return 1
	}
	result, err := prepareProjectToolsWithResultInConfig(context.Background(), configPath, target, larkCLISetupOptions{
		InstallIfMissing:  true,
		UpgradeIfOutdated: true,
		PreserveDefaults:  !*setDefault,
		ProfileName:       *profileName,
	}, process)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "lark-cli setup: %v\n", err)
		return 1
	}
	reportLarkCLISetupResult(stdout, result, *setDefault)
	return 0
}

func runLarkCLIDoctorCommand(args []string, stdout, stderr io.Writer, process larkCLIProcess) int {
	fs := flag.NewFlagSet("lark-cli doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", "", "path to codex-on-lark config file")
	projectFilter := fs.String("project", "", "limit checks to one project")
	fs.Usage = func() { printLarkCLIUsage(stderr) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if process == nil {
		process = realLarkCLIProcess{}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	probe := larkcli.Probe(ctx, process)
	failed := false
	if probe.Status != larkcli.StatusReady {
		_, _ = fmt.Fprintf(stdout, "❌ Lark CLI: %s\n   %s\n", probe.Reason, probe.Remediation)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "✅ Lark CLI: %s (v%s, %d built-in skills)\n", probe.BinaryPath, probe.Version, probe.SkillCount)

	configPath := resolveConfigPath(*configFile)
	cfg, err := ccconfig.Load(configPath)
	if err != nil {
		if *configFile != "" {
			_, _ = fmt.Fprintf(stderr, "lark-cli doctor: cannot read config %s: %v\n", configPath, err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "ℹ️  Config not loaded (%s); skipped per-bot profile checks.\n", configPath)
		return 0
	}

	checked := 0
	for _, proj := range cfg.Projects {
		if *projectFilter != "" && proj.Name != *projectFilter {
			continue
		}
		rt := newProjectLarkCLIRuntime(proj, process)
		if !rt.hasFeishuBindings() {
			continue
		}
		checked++
		_, _ = fmt.Fprintf(stdout, "\n=== %s ===\n", proj.Name)
		for _, r := range rt.LocalDoctorChecks(ctx) {
			if r.Name == "Lark CLI" {
				continue
			}
			_, _ = fmt.Fprintf(stdout, "%s %s\n   %s\n", r.Status.Icon(), r.Name, r.Detail)
			if r.Status == core.DoctorFail {
				failed = true
			}
		}
	}
	if *projectFilter != "" && checked == 0 {
		_, _ = fmt.Fprintf(stderr, "lark-cli doctor: no Feishu/Lark project named %q in %s\n", *projectFilter, configPath)
		return 1
	}
	if failed {
		return 1
	}
	return 0
}

func reportLarkCLISetupResult(stdout io.Writer, result larkCLISetupResult, switchedDefault bool) {
	if result.Installed {
		_, _ = fmt.Fprintf(stdout, "✅ 官方 lark-cli v%s 已安装（内置 %d 个官方 Skills）。\n", result.Probe.Version, result.Probe.SkillCount)
	} else if result.Upgraded {
		_, _ = fmt.Fprintf(stdout, "✅ 官方 lark-cli 已升级至 v%s（内置 %d 个官方 Skills）。\n", result.Probe.Version, result.Probe.SkillCount)
	}
	if result.Reused {
		if switchedDefault {
			_, _ = fmt.Fprintf(stdout, "✅ 已复用同一飞书 App 的 lark-cli profile %q，并设为全局默认。\n", result.ProfileName)
		} else {
			_, _ = fmt.Fprintf(stdout, "✅ 已复用同一飞书 App 的 lark-cli profile %q，并绑定到当前机器人配置（未改动个人默认 profile）。\n", result.ProfileName)
		}
	} else {
		if switchedDefault {
			_, _ = fmt.Fprintf(stdout, "✅ 已创建 lark-cli profile %q，并设为全局默认。\n", result.ProfileName)
		} else {
			_, _ = fmt.Fprintf(stdout, "✅ 已创建独立 lark-cli profile %q，并绑定到当前机器人配置（未改动个人默认 profile）。\n", result.ProfileName)
		}
	}
	_, _ = fmt.Fprintln(stdout, "   生效身份：bot（`--as bot`）；旧 profile 与个人登录态均完整保留。")
	if switchedDefault && result.PreviousProfile != "" {
		_, _ = fmt.Fprintf(stdout, "   上一个默认 profile：%q（可用 `lark-cli profile use -` 切回）。\n", result.PreviousProfile)
	}
	_, _ = fmt.Fprintln(stdout, "⚠️  codex-on-lark 运行时，不要用这个 profile 执行 `lark-cli event consume`；第二条事件长连接会与机器人争抢事件。")
}

func printLarkCLIUsage(out io.Writer) {
	_, _ = fmt.Fprintln(out, strings.ReplaceAll(`Usage: codex-on-lark lark-cli <setup|doctor> [options]

Manage and diagnose the required official lark-cli dependency and per-bot
profile bindings for Codex on Lark.

Subcommands:
  setup    Install or upgrade official lark-cli via npm (CLI only, no global
           skills installer), create or reuse an isolated bot profile, verify
           it with `+"`whoami --as bot`"+`, and save the binding to config.toml.
           Preserves your existing global default profile and personal logins.
  doctor   Read-only check of lark-cli binary discovery, built-in Skills
           support (`+"`skills list` / `skills read`"+`), and every configured bot's
           verified profile binding. (Aliases: status, check)

Options:
  --config <path>          Path to codex-on-lark config
  --project <name>         Target project (required when multiple bots exist)
  --platform-index <n>     1-based index among Feishu/Lark platforms in project
  --profile <name>         Override the generated profile name (setup only)
  --set-default            Also set this bot as the global default profile (setup only)

This command never runs auth login, sends a real message, installs global
skills copies, or starts event consumption. Do not run `+"`lark-cli event consume`"+`
with the same App while codex-on-lark is running.`, identity.Name, identity.Command()))
}
