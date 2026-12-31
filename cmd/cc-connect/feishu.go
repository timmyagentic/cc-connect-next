package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	qrterminal "github.com/mdp/qrterminal/v3"
	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/feishuqr"
	"github.com/timmyagentic/codex-on-lark/internal/identity"
	"github.com/timmyagentic/codex-on-lark/internal/macpermissions"
	"golang.org/x/term"
	"rsc.io/qr"
)

const (
	feishuSetupModeAuto = "auto"
	feishuSetupModeNew  = "new"
	feishuSetupModeAdd  = "add"
	feishuSetupModeBind = "bind"

	accountsFeishuBaseURL = "https://accounts.feishu.cn"
	accountsLarkBaseURL   = "https://accounts.larksuite.com"
	openFeishuBaseURL     = "https://open.feishu.cn"
	openLarkBaseURL       = "https://open.larksuite.com"
)

type registrationInitResponse struct {
	SupportedAuthMethods []string `json:"supported_auth_methods"`
	Error                string   `json:"error"`
	ErrorDescription     string   `json:"error_description"`
}

type registrationBeginResponse struct {
	DeviceCode              string `json:"device_code"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	Interval                int    `json:"interval"`
	ExpireIn                int    `json:"expire_in"`
	Error                   string `json:"error"`
	ErrorDescription        string `json:"error_description"`
}

type registrationPollUserInfo struct {
	OpenID      string `json:"open_id"`
	TenantBrand string `json:"tenant_brand"`
}

type registrationPollResponse struct {
	ClientID         string                   `json:"client_id"`
	ClientSecret     string                   `json:"client_secret"`
	UserInfo         registrationPollUserInfo `json:"user_info"`
	Error            string                   `json:"error"`
	ErrorDescription string                   `json:"error_description"`
}

type tenantTokenResponse struct {
	Code              int    `json:"code"`
	Msg               string `json:"msg"`
	TenantAccessToken string `json:"tenant_access_token"`
}

type registrationClient struct {
	baseURL string
	http    *http.Client
	debug   bool
}

type registrationFlowOptions struct {
	TimeoutSeconds int
	QRImagePath    string
	Debug          bool
}

type registrationFlowResult struct {
	AppID       string
	AppSecret   string
	OwnerOpenID string
	Platform    string // feishu or lark
}

func runFeishu(args []string) {
	if len(args) == 0 {
		printFeishuUsage()
		return
	}

	switch args[0] {
	case "setup":
		runFeishuSetup(args[1:], feishuSetupModeAuto)
	case "new", "create":
		runFeishuSetup(args[1:], feishuSetupModeNew)
	case "add":
		runFeishuSetup(args[1:], feishuSetupModeAdd)
	case "bind", "link":
		runFeishuSetup(args[1:], feishuSetupModeBind)
	case "help", "--help", "-h":
		printFeishuUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown feishu subcommand: %s\n\n", args[0])
		printFeishuUsage()
		os.Exit(1)
	}
}

func runFeishuSetup(args []string, requestedMode string) {
	if err := executeFeishuSetup(args, requestedMode, os.Stdout, os.Stdin, feishuSetupDeps{
		tools:       realLarkCLIProcess{},
		register:    runRegistrationFlow,
		validateApp: validateAppCredentials,
		botInfo:     fetchSetupBot,
		interactive: stdinIsInteractive,
		checkCodex:  checkFirstCodex,
		start:       startFirstFeishuService,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if stdinIsInteractive() {
		macpermissions.Offer()
	}
}

type feishuSetupDeps struct {
	tools       larkCLIProcess
	register    func(registrationFlowOptions) (*registrationFlowResult, error)
	validateApp func(appID, appSecret, platformType string) (string, error)
	botInfo     setupBotLookup
	interactive func() bool
	checkCodex  func(string, bool) error
	start       func(string, feishuSetupTarget) error
}

func executeFeishuSetup(args []string, requestedMode string, out io.Writer, in io.Reader, deps feishuSetupDeps) error {
	fs := flag.NewFlagSet("feishu "+requestedMode, flag.ContinueOnError)
	fs.SetOutput(out)
	configFile := fs.String("config", "", "path to config file")
	project := fs.String("project", "", "select a project explicitly, including from another directory")
	platformIndex := fs.Int("platform-index", 0, "1-based index among feishu/lark platforms in the project (0 = first)")
	platformType := fs.String("platform-type", "", "force platform type: feishu or lark")
	app := fs.String("app", "", "existing bot credentials in app_id:app_secret format")
	appID := fs.String("app-id", "", "existing bot app_id")
	appSecret := fs.String("app-secret", "", "existing bot app_secret")
	timeout := fs.Int("timeout", 600, "QR onboarding timeout in seconds")
	qrImage := fs.String("qr-image", "", "save QR code as PNG image to this path (e.g. qr.png)")
	setupReport := fs.String("setup-report", "", "write a private JSON setup result or required action")
	setAllowFromEmpty := fs.Bool("set-allow-from-empty", false, "merge owner open_id into allow_from when onboarding returns it (preserves *)")
	recommended := fs.Bool("recommended", false, "apply the recommended Feishu configuration without asking")
	noRecommended := fs.Bool("no-recommended", false, "skip the recommended Feishu configuration without asking")
	withLarkCLI := fs.Bool("lark-cli", false, "allow automatic install/upgrade of required official lark-cli without prompting")
	withoutLarkCLI := fs.Bool("no-lark-cli", false, "deprecated: official lark-cli is required and cannot be skipped")
	debug := fs.Bool("debug", false, "print debug logs for onboarding requests")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected setup argument %q", fs.Arg(0))
	}

	if *setupReport != "" {
		if requestedMode != feishuSetupModeAuto || !filepath.IsAbs(*setupReport) {
			return errors.New("--setup-report requires an absolute file path and feishu setup")
		}
		if _, err := os.Lstat(*setupReport); !os.IsNotExist(err) {
			return errors.New("--setup-report must not already exist")
		}
		out = setupReportWriter{Writer: out, path: *setupReport}
	}
	visitedFlags := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visitedFlags[f.Name] = true
	})

	profileDecided, profileApply, err := resolveRecommendedProfileFlags(*recommended, *noRecommended)
	if err != nil {
		return err
	}
	if _, _, err := resolveLarkCLICompanionFlags(*withLarkCLI, *withoutLarkCLI); err != nil {
		return err
	}

	effectiveMode, resolvedAppID, resolvedAppSecret, err := resolveFeishuSetupInputs(
		requestedMode,
		*app,
		*appID,
		*appSecret,
	)
	if err != nil {
		return err
	}

	if requestedMode == feishuSetupModeAdd {
		if visitedFlags["platform-index"] {
			return errors.New("--platform-index cannot be used with `feishu add`; `feishu add` always appends a new bot (use `" + identity.Command() + " feishu bind --platform-index <n>` to replace an existing slot)")
		}
		if visitedFlags["set-allow-from-empty"] {
			return errors.New("--set-allow-from-empty cannot be used with `feishu add`; newly added bots verify owner access independently or fail closed")
		}
		if resolvedAppID != "" && visitedFlags["qr-image"] {
			return errors.New("--qr-image cannot be used with --app/--app-id on `feishu add`")
		}
	}

	normalizedType, err := normalizeFeishuPlatformType(*platformType)
	if err != nil {
		return err
	}

	configPath, err := feishuConfigPath(*configFile)
	if err != nil {
		return err
	}
	config.ConfigPath = configPath

	workDir, err := os.Getwd()
	if err != nil {
		return err
	}

	var target feishuSetupTarget
	if requestedMode == feishuSetupModeAdd {
		var existingAppIDs map[string]int
		target, existingAppIDs, err = planFeishuAdd(config.ConfigPath, *project, workDir)
		if err != nil {
			return err
		}
		if resolvedAppID != "" {
			if slot, dup := existingAppIDs[resolvedAppID]; dup {
				return fmt.Errorf(
					"project %q already binds app %q (platform #%d); use `"+identity.Command()+" feishu bind --project %s --platform-index %d` to update its credentials",
					target.project, resolvedAppID, slot, target.project, slot,
				)
			}
		}
	} else {
		target, err = planFeishuSetup(config.ConfigPath, *project, workDir, *platformIndex)
		if err != nil {
			return err
		}
	}

	interactive := deps.interactive != nil && deps.interactive()
	i18n := core.NewI18n(target.lang)
	if requestedMode == feishuSetupModeNew {
		if target.configured {
			addCmd := fmt.Sprintf(identity.Command()+" feishu add --project %s", target.project)
			bindCmd := fmt.Sprintf(identity.Command()+" feishu bind --project %s --app app_id:app_secret", target.project)
			if *platformIndex > 0 {
				bindCmd += fmt.Sprintf(" --platform-index %d", *platformIndex)
			}
			extra := ""
			if strings.TrimSpace(*project) == "" {
				extra = ", or pass --project <new-name> to create a new project"
			}
			return fmt.Errorf(
				"project %q already has a configured bot (%s); `feishu new` will not overwrite an existing binding. Use `%s` to add another bot, `%s` to replace the existing bot%s",
				target.project, target.appID, addCmd, bindCmd, extra,
			)
		}
		if strings.TrimSpace(*project) == "" && !target.newProject && target.workDir != "" && !sameSetupDirectory(target.workDir, workDir) {
			return errors.New(i18n.Tf(core.MsgSetupOtherDirectory, target.project, target.workDir, workDir))
		}
	}
	autoSetup := requestedMode == feishuSetupModeAuto && resolvedAppID == ""
	sameDir := autoSetup && sameSetupDirectory(target.workDir, workDir)
	if autoSetup && strings.TrimSpace(*project) == "" && target.workDir != "" && !sameDir {
		return errors.New(i18n.Tf(core.MsgSetupOtherDirectory, target.project, target.workDir, workDir))
	}
	firstQR := target.first && effectiveMode == feishuSetupModeNew && requestedMode != feishuSetupModeAdd
	plainRetry := target.configured && autoSetup && !*recommended && !*withLarkCLI
	// A completed setup is read-only, including after a lost terminal receipt.
	if plainRetry && target.serviceReady(configPath) {
		// The status probe can race a rebind. Never report the old snapshot.
		if err := target.verifyConfiguredBinding(configPath); err != nil {
			return fmt.Errorf("%s (%w)", i18n.Tf(core.MsgSetupServiceFailed, configPath), err)
		}
		if err := verifyConfiguredTargetLarkCLI(context.Background(), configPath, target, *platformIndex, deps.tools); err != nil {
			return fmt.Errorf("bot service is running, but required official lark-cli is not ready (keep your saved bot; no need to scan again): %w", err)
		}
		return target.chatReady(out, configPath, "")
	}
	resume := plainRetry && sameDir && target.hasPendingStart(configPath)
	if firstQR || resume {
		if firstQR {
			_, _ = fmt.Fprintln(out, setupStepCodexCheck(target.lang, target.project, target.workDir))
		} else {
			_, _ = fmt.Fprintln(out, setupStepResuming(target.lang, target.project, target.platform))
		}
		if err := deps.checkCodex(target.workDir, target.privacy); err != nil {
			if errors.Is(err, core.ErrAuthenticationRequired) {
				if reportErr := reportSetupAction(out, "codex_login_required"); reportErr != nil {
					return reportErr
				}
				return errors.New(i18n.Tf(core.MsgSetupDesktopCodex, identity.Command()))
			}
			if reportErr := reportSetupAction(out, "codex_check_failed"); reportErr != nil {
				return reportErr
			}
			return fmt.Errorf("%s (%w)", setupCodexNextStep(target.lang), err)
		}
		if _, err := preflightRequiredLarkCLI(context.Background(), out, in, *withLarkCLI, interactive, deps.tools); err != nil {
			return err
		}
		if resume {
			if target.allowFrom == config.PlaceholderFeishuAllowFrom {
				return target.resumeQROwner(deps, out, configPath, *noRecommended)
			}
			if err := target.prepareSavedBotTools(out, i18n, configPath, *platformIndex, deps.tools); err != nil {
				return err
			}
			return target.startAndReport(deps, out, configPath, "")
		}
		_, _ = fmt.Fprintln(out, setupStepScanIntro(target.lang, target.project, target.workDir))
		_, _ = fmt.Fprintln(out, i18n.Tf(core.MsgSetupScanProject, target.workDir))
	}

	if target.configured && requestedMode == feishuSetupModeAuto && (resolvedAppID == "" || resolvedAppID == target.appID) {
		if target.allowFrom == config.PlaceholderFeishuAllowFrom {
			return errors.New(i18n.Tf(core.MsgSetupMissingOwner, configPath))
		}
		notice := i18n.Tf(core.MsgSetupServiceFailed, configPath)
		if err := printFeishuSetupReceiptForSlot(out, configPath, target.project, target.appID, target.platform, setupBot{}, target.allowFrom, notice, *platformIndex, false, false); err != nil {
			return fmt.Errorf("write Feishu setup receipt: %w", err)
		}
		if resolvedAppID != "" {
			if _, err := fmt.Fprintf(out, "ℹ️  To rotate or update credentials for this bot, run `%s feishu bind` explicitly.\n", identity.Command()); err != nil {
				return fmt.Errorf("write Feishu bind hint: %w", err)
			}
		}
		if *recommended {
			applyRecommendedFeishuProfile(out, in, target.project, *platformIndex, true, true, false)
		}
		if *withLarkCLI {
			larkPlatformIndex := *platformIndex
			if larkPlatformIndex == 0 {
				larkPlatformIndex = 1
			}
			larkTarget, err := resolveLarkCLITarget(config.ConfigPath, target.project, larkPlatformIndex)
			if err != nil {
				return err
			}
			result, err := prepareProjectToolsWithResultInConfig(context.Background(), configPath, larkTarget, larkCLISetupOptions{
				InstallIfMissing:  true,
				UpgradeIfOutdated: true,
				PreserveDefaults:  true,
			}, deps.tools)
			if err != nil {
				return err
			}
			reportLarkCLISetupResult(out, result, false)
		}
		return nil
	}
	if target.configured && requestedMode == feishuSetupModeAuto && target.appID != resolvedAppID {
		return fmt.Errorf(
			"project %q is already configured (%s); use `"+identity.Command()+" feishu add --project %s` to add another bot, or `"+identity.Command()+" feishu bind --project %s` to replace its bot",
			target.project, target.appID, target.project, target.project,
		)
	}
	if !target.newProject && target.agent != "" && !config.IsSupportedAgentType(target.agent) {
		return fmt.Errorf("project %q uses unsupported agent %q: only %q is supported; no changes were written", target.project, target.agent, config.StarterAgentType)
	}

	if !firstQR {
		if _, err := preflightRequiredLarkCLI(context.Background(), out, in, *withLarkCLI, interactive, deps.tools); err != nil {
			return err
		}
	}

	finalPlatformType := normalizedType
	var rawResult registrationFlowResult

	switch effectiveMode {
	case feishuSetupModeBind:
		detectedType, err := deps.validateApp(resolvedAppID, resolvedAppSecret, normalizedType)
		if err != nil {
			return fmt.Errorf("app_id/app_secret validation failed: %w", err)
		}
		if finalPlatformType == "" {
			finalPlatformType = detectedType
		}
		rawResult = registrationFlowResult{
			AppID:     resolvedAppID,
			AppSecret: resolvedAppSecret,
			Platform:  finalPlatformType,
		}
		if _, err := fmt.Fprintf(out, "Credentials verified for app_id %s.\n", resolvedAppID); err != nil {
			return fmt.Errorf("write Feishu verification result: %w", err)
		}

	case feishuSetupModeNew:
		result, err := deps.register(registrationFlowOptions{
			TimeoutSeconds: *timeout,
			QRImagePath:    *qrImage,
			Debug:          *debug,
		})
		if err != nil {
			tip := "bind an existing bot with `" + identity.Command() + " feishu bind --app app_id:app_secret`"
			if requestedMode == feishuSetupModeAdd {
				tip = fmt.Sprintf("append an existing bot with `"+identity.Command()+" feishu add --project %s --app app_id:app_secret`", target.project)
			}
			return fmt.Errorf("onboarding failed: %w (tip: %s)", err, tip)
		}
		rawResult = *result
		resolvedAppID = result.AppID
		resolvedAppSecret = result.AppSecret
		if finalPlatformType == "" {
			finalPlatformType = result.Platform
		}
		rawResult.Platform = finalPlatformType

	default:
		return fmt.Errorf("unsupported mode %q", effectiveMode)
	}

	provisionType := finalPlatformType
	if provisionType == "" {
		provisionType = "feishu"
	}
	var bot setupBot
	if deps.botInfo != nil {
		checkVisibility := requestedMode != feishuSetupModeAdd && target.newProject && effectiveMode == feishuSetupModeNew && !*noRecommended && config.IsFeishuOwner(rawResult.OwnerOpenID)
		bot = deps.botInfo(resolvedAppID, resolvedAppSecret, provisionType, checkVisibility)
		// A new bot may not be queryable yet. Only repeat the identity lookup.
		if firstQR && config.IsFeishuOwner(rawResult.OwnerOpenID) && !config.IsFeishuOwner(bot.openID) {
			bot = deps.botInfo(resolvedAppID, resolvedAppSecret, provisionType, checkVisibility)
		}
	}
	verifiedOwner := verifiedRegistrationOwner(rawResult.OwnerOpenID, bot)

	added := requestedMode == feishuSetupModeAdd
	rebound := !added && target.configured && target.appID != resolvedAppID
	var saveResult *config.FeishuCredentialUpdateResult
	if added {
		saveResult, err = saveWebFeishuSetup(core.FeishuSetupSaveRequest{
			ProjectName:  target.project,
			PlatformType: provisionType,
			AppID:        resolvedAppID,
			AppSecret:    resolvedAppSecret,
			OwnerOpenID:  verifiedOwner,
			Mode:         core.FeishuSetupModeAdd,
		}, "")
	} else {
		saveResult, err = config.ConfigureFeishuProject(
			config.EnsureProjectWithFeishuOptions{
				ProjectName:  target.project,
				PlatformType: provisionType,
				QRSoleUserID: bot.soleVisibleUser,
				CreateOnly:   target.newProject,
				SkipProfile:  *noRecommended,
				WorkDir:      target.workDir,
				AgentType:    target.agent,
			},
			config.FeishuCredentialUpdateOptions{
				ProjectName:       target.project,
				PlatformIndex:     *platformIndex,
				PlatformType:      finalPlatformType,
				AppID:             resolvedAppID,
				AppSecret:         resolvedAppSecret,
				OwnerOpenID:       verifiedOwner,
				SetAllowFromEmpty: *setAllowFromEmpty,
				WorkDir:           target.workDir,
				ProtectExisting:   requestedMode != feishuSetupModeBind,
				FailClosedOwner:   true,
			},
		)
	}
	if err != nil {
		return fmt.Errorf("update config failed: %w", err)
	}

	savedPlatformIndex := saveResult.FeishuPlatformIndex
	if savedPlatformIndex <= 0 {
		savedPlatformIndex = max(1, *platformIndex)
	}

	if firstQR {
		target.project, target.platform = saveResult.ProjectName, saveResult.PlatformType
		target.appID, target.allowFrom = resolvedAppID, saveResult.AllowFrom
		if verifiedOwner == "" {
			if !config.IsFeishuOwner(bot.openID) && config.IsFeishuOwner(rawResult.OwnerOpenID) {
				return target.savePendingOwner(configPath, rawResult.OwnerOpenID, *noRecommended)
			}
			return errors.New(i18n.Tf(core.MsgSetupMissingOwner, configPath))
		}
		target.markPendingStart(configPath)
		_, _ = fmt.Fprintln(out, setupStepSavedConfig(target.lang, target.project, target.platform, configPath))
	} else {
		if target.configured {
			target.clearPendingStart(configPath)
		}
		if err := printFeishuSetupReceiptForSlot(out, configPath, saveResult.ProjectName, resolvedAppID, saveResult.PlatformType, bot, saveResult.AllowFrom, "", savedPlatformIndex, rebound, added); err != nil {
			return fmt.Errorf("bot saved, but writing the Feishu setup receipt failed: %w", err)
		}
		if added {
			if profileDecided && profileApply {
				applyRecommendedFeishuProfile(out, in, saveResult.ProjectName, savedPlatformIndex, true, true, false)
			}
		} else if target.newProject && target.agent == config.StarterAgentType {
			summary := "Codex: Full Access (yolo) — runs without per-step confirmation or sandbox limits; may read/edit files beyond the project directory, run commands, and access the network within OS/privacy rules (change later via /mode or config.toml).\n"
			if !*noRecommended {
				summary += "Feishu: @mentions only in groups, with recent group or topic context.\n"
			}
			if _, err := io.WriteString(out, summary); err != nil {
				return fmt.Errorf("bot saved, but writing the project defaults failed: %w", err)
			}
		} else if profileDecided || interactive {
			applyRecommendedFeishuProfile(out, in, saveResult.ProjectName, savedPlatformIndex, profileDecided, profileApply, interactive)
		}
	}

	larkTarget := larkCLITarget{
		ProjectName:   saveResult.ProjectName,
		PlatformType:  saveResult.PlatformType,
		PlatformIndex: savedPlatformIndex,
		AppID:         resolvedAppID,
		AppSecret:     resolvedAppSecret,
	}
	if firstQR {
		if err := prepareQRTools(out, i18n, configPath, larkTarget, deps.tools); err != nil {
			return err
		}
		return target.startAndReport(deps, out, configPath, bot.name)
	}
	result, err := prepareProjectToolsWithResultInConfig(context.Background(), configPath, larkTarget, larkCLISetupOptions{
		InstallIfMissing:  false,
		UpgradeIfOutdated: false,
		PreserveDefaults:  true,
	}, deps.tools)
	if err != nil {
		return fmt.Errorf("bot credentials were saved (no need to scan again), but required lark-cli bot profile verification failed: %w (repair with: "+identity.Command()+" lark-cli setup --config %s --project %s --platform-index %d)", err, configPath, saveResult.ProjectName, savedPlatformIndex)
	}
	reportLarkCLISetupResult(out, result, false)
	return nil
}

// resolveRecommendedProfileFlags reports whether the command line already
// decided about the recommended profile, so the prompt is only shown when the
// user has not answered in advance.
func resolveRecommendedProfileFlags(yes, no bool) (decided, apply bool, err error) {
	if yes && no {
		return false, false, fmt.Errorf("--recommended and --no-recommended cannot be combined")
	}
	if yes {
		return true, true, nil
	}
	if no {
		return true, false, nil
	}
	return false, false, nil
}

// promptYesNo asks a yes/no question. Anything that is not a yes is a no,
// except an empty answer, which takes the default. A closed or unreadable
// stdin also takes the default rather than blocking a scripted install.
func promptYesNo(in io.Reader, out io.Writer, question string, defaultYes bool) bool {
	suffix := "[y/N]"
	if defaultYes {
		suffix = "[Y/n]"
	}
	_, _ = fmt.Fprintf(out, "%s %s ", question, suffix)

	reader := bufio.NewReader(in)
	line, err := reader.ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		_, _ = fmt.Fprintln(out)
		return defaultYes
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "":
		return defaultYes
	case "y", "yes", "是", "好":
		return true
	default:
		return false
	}
}

// promptYesNoExplicit asks for explicit user consent before mutating host
// state (such as running `npm install -g`). Unlike promptYesNo, EOF, read
// errors, and empty input ALWAYS decline (never default to yes).
func promptYesNoExplicit(in io.Reader, out io.Writer, question string) bool {
	if in == nil {
		return false
	}
	_, _ = fmt.Fprintf(out, "%s [y/N] ", question)

	reader := bufio.NewReader(in)
	line, err := reader.ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	if err != nil && answer == "" {
		_, _ = fmt.Fprintln(out)
		return false
	}
	switch answer {
	case "y", "yes", "是", "好":
		return true
	default:
		return false
	}
}

// stdinIsInteractive reports whether stdin is a real interactive terminal
// (TTY). Redirected files, pipes, and /dev/null all return false so unattended
// commands never hang or auto-confirm.
func stdinIsInteractive() bool {
	return fileIsInteractiveTerminal(os.Stdin)
}

func fileIsInteractiveTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func printRecommendedFeishuProfile(out io.Writer, projectName string, settings []config.RecommendedFeishuSetting) {
	_, _ = fmt.Fprintf(out, "📐 推荐飞书配置（project %q，本项目日常运行所用的形态）：\n", projectName)
	_, _ = fmt.Fprintln(out, "   只发最终答案的引用卡片、可点击的文件引用、群里被 @ 时应答。")
	_, _ = fmt.Fprintln(out)

	lastHeader := ""
	for _, setting := range settings {
		if header := setting.TableHeader(); header != lastHeader {
			if lastHeader != "" {
				_, _ = fmt.Fprintln(out)
			}
			_, _ = fmt.Fprintf(out, "   %s\n", header)
			lastHeader = header
		}
		_, _ = fmt.Fprintf(out, "   %-22s = %-16s # %s\n", setting.Key, setting.Value, setting.Why)
	}
	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintln(out, "   凭据、allow_from、allow_chat、work_dir 等与本机身份相关的设置不会被改动。")
	_, _ = fmt.Fprintln(out)
}

// applyRecommendedFeishuProfile runs the post-credential step that offers the
// recommended profile. Everything it writes is a deliberate answer: the flags
// when they were given, the prompt when a human is there, and otherwise
// nothing at all.
func applyRecommendedFeishuProfile(out io.Writer, in io.Reader, projectName string, platformIndex int, decided, apply, interactive bool) {
	if decided && !apply {
		return
	}
	settings := config.RecommendedFeishuProfileFor(projectName)
	if !decided {
		if !interactive {
			_, _ = fmt.Fprintln(out, "ℹ️  未套用推荐飞书配置（stdin 非交互）。加 --recommended 套用，或 --no-recommended 静默跳过。")
			_, _ = fmt.Fprintln(out)
			return
		}
		printRecommendedFeishuProfile(out, projectName, settings)
		if !promptYesNo(in, out, "是否套用以上推荐配置？", true) {
			_, _ = fmt.Fprintf(out, "已跳过。稍后可运行 `%s feishu setup --recommended` 套用。\n", identity.Command())
			_, _ = fmt.Fprintln(out)
			return
		}
	}

	result, err := config.ApplyRecommendedFeishuProfile(config.RecommendedFeishuProfileOptions{
		ProjectName:   projectName,
		PlatformIndex: platformIndex,
	})
	if err != nil {
		_, _ = fmt.Fprintf(out, "⚠️  推荐配置未写入：%v\n", err)
		_, _ = fmt.Fprintln(out, "   凭据已保存，可手工按上面的清单设置。")
		_, _ = fmt.Fprintln(out)
		return
	}
	_, _ = fmt.Fprintf(out, "✅ 已套用推荐飞书配置（%d 项）到 project %q。\n", result.Applied, result.ProjectName)
	_, _ = fmt.Fprintln(out)
}

func fetchSetupBot(appID, appSecret, platformType string, checkVisibility bool) setupBot {
	base := openFeishuBaseURL
	if platformType == "lark" {
		base = openLarkBaseURL
	}
	body, _ := json.Marshal(map[string]string{
		"app_id":     appID,
		"app_secret": appSecret,
	})
	req, err := http.NewRequest(http.MethodPost, base+"/open-apis/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
	if err != nil {
		return setupBot{}
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return setupBot{}
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var tokenResp tenantTokenResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal(data, &tokenResp) != nil || tokenResp.Code != 0 || tokenResp.TenantAccessToken == "" {
		return setupBot{}
	}

	botReq, err := http.NewRequest(http.MethodGet, base+"/open-apis/bot/v3/info", nil)
	if err != nil {
		return setupBot{}
	}
	botReq.Header.Set("Authorization", "Bearer "+tokenResp.TenantAccessToken)

	botResp, err := client.Do(botReq)
	if err != nil {
		return setupBot{}
	}
	defer func() { _ = botResp.Body.Close() }()
	botData, _ := io.ReadAll(io.LimitReader(botResp.Body, 1<<20))

	var result struct {
		Code int `json:"code"`
		Bot  struct {
			OpenID  string `json:"open_id"`
			AppName string `json:"app_name"`
		} `json:"bot"`
	}
	if botResp.StatusCode != http.StatusOK || json.Unmarshal(botData, &result) != nil || result.Code != 0 {
		return setupBot{}
	}
	bot := setupBot{openID: result.Bot.OpenID, name: result.Bot.AppName}
	if checkVisibility && config.IsFeishuOwner(bot.openID) {
		id := soleVisibleFeishuUser(client, base, appID, tokenResp.TenantAccessToken)
		if !strings.EqualFold(id, bot.openID) {
			bot.soleVisibleUser = id
		}
	}
	return bot
}

// Only an exhaustive, single-user visibility list can stand in for a local
// sender restriction. Unknown or partial results leave the QR owner in place.
func soleVisibleFeishuUser(client *http.Client, base, appID, token string) string {
	req, err := http.NewRequest(http.MethodGet, base+"/open-apis/application/v2/app/visibility?user_page_size=2&app_id="+url.QueryEscape(appID), nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		Code *int `json:"code"`
		Data struct {
			All         *int              `json:"is_visible_to_all"`
			More        *int              `json:"has_more_users"`
			Departments []json.RawMessage `json:"departments"`
			Groups      []json.RawMessage `json:"groups"`
			Users       []struct {
				OpenID string `json:"open_id"`
			} `json:"users"`
		} `json:"data"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil || result.Code == nil || *result.Code != 0 {
		return ""
	}
	d := result.Data
	if d.All == nil || *d.All != 0 || d.More == nil || *d.More != 0 || len(d.Departments) != 0 || len(d.Groups) != 0 || len(d.Users) != 1 {
		return ""
	}
	return d.Users[0].OpenID
}

func printFeishuUsage() {
	fmt.Println(strings.ReplaceAll(`Usage: codex-on-lark feishu <command> [options]

Commands:
  setup   First-time QR setup checks Codex and starts the user service.
          Supply --app to bind credentials instead of scanning.
          Rerun to finish an interrupted first start. Existing services are left unchanged.
  new     QR onboarding for a new or unconfigured target (rejects --app/--app-id; refuses to overwrite an existing binding).
  add     Append an additional Feishu/Lark bot to an existing project (QR or --app; rejects --platform-index).
  bind    Explicitly bind or replace a project's bot using app_id/app_secret.

Options:
  --config <path>             Path to config file
  --project <name>            Target project (auto-created by setup/new/bind; must exist for add)
  --platform-index <n>        1-based Feishu/Lark platform index in the project (default: first; cannot be used with add)
  --platform-type <type>      Force platform type: feishu or lark
  --app <id:secret>           Existing credentials (for initial setup, add, or bind)
  --app-id <id>               Existing app_id
  --app-secret <secret>       Existing app_secret
  --timeout <seconds>         QR onboarding timeout (default: 600)
  --qr-image <path>           Save QR code as PNG image file (e.g. --qr-image qr.png)
  --setup-report <path>       Write a new private JSON setup result or required action
  --set-allow-from-empty      Merge owner open_id into allow_from when available (default: false)
  --recommended               Apply the recommended Feishu configuration without asking
  --no-recommended            Skip the recommended Feishu configuration without asking
  --lark-cli                  Allow non-interactive install/upgrade of required official lark-cli
  --no-lark-cli               Deprecated (rejected): official lark-cli is now required
  --debug                     Print onboarding debug logs

New Codex projects use Full Access and the recommended Feishu profile.
Use --no-recommended to skip the profile. On existing projects, --recommended
fills missing profile settings and preserves explicit choices.
Official lark-cli (with built-in Skills) is required and preflighted before QR
scanning. Setup reuses an existing lark-cli installation or installs/upgrades
the official npm CLI package without switching your global default profile or
installing global Skills copies. Each appended bot gets its own verified bot
profile. Access stays closed without a verified scanner identity.

Examples:
  # First-time setup from your project directory (QR onboarding or existing credentials)
  codex-on-lark feishu setup
  codex-on-lark feishu setup --project my-project --app cli_xxx:sec_xxx

  # Append another Feishu or Lark bot to an existing project
  codex-on-lark feishu add --project my-project
  codex-on-lark feishu add --project my-project --platform-type lark --app cli_yyy:sec_yyy

  # Explicitly bind or replace an existing project's bot
  codex-on-lark feishu bind --project my-project --app cli_xxx:sec_xxx
  codex-on-lark feishu bind --project my-project --platform-index 2 --app cli_zzz:sec_zzz

  # Unattended install with the recommended configuration
  codex-on-lark feishu setup --project my-project --app cli_xxx:sec_xxx --recommended --lark-cli

  # Create a new project or fill an unconfigured target via QR onboarding
  codex-on-lark feishu new --project my-project --platform-type lark`, identity.Name, identity.Command()))
}

func resolveFeishuSetupInputs(mode, app, appID, appSecret string) (effectiveMode, resolvedAppID, resolvedAppSecret string, err error) {
	app = strings.TrimSpace(app)
	appID = strings.TrimSpace(appID)
	appSecret = strings.TrimSpace(appSecret)

	if app != "" && (appID != "" || appSecret != "") {
		return "", "", "", fmt.Errorf("use either --app or --app-id/--app-secret, not both")
	}

	if app != "" {
		appID, appSecret, err = parseAppPair(app)
		if err != nil {
			return "", "", "", err
		}
	}

	if appID != "" || appSecret != "" {
		if appID == "" || appSecret == "" {
			return "", "", "", fmt.Errorf("both --app-id and --app-secret are required")
		}
	}

	effectiveMode = mode
	if mode == feishuSetupModeAuto || mode == feishuSetupModeAdd {
		if appID != "" && appSecret != "" {
			effectiveMode = feishuSetupModeBind
		} else {
			effectiveMode = feishuSetupModeNew
		}
	}
	if mode == feishuSetupModeBind && (appID == "" || appSecret == "") {
		return "", "", "", fmt.Errorf("bind mode requires credentials: use --app id:secret or --app-id/--app-secret")
	}
	if mode == feishuSetupModeNew && (appID != "" || appSecret != "") {
		return "", "", "", errors.New("new mode does not accept credentials; use `" + identity.Command() + " feishu bind` to replace a slot or `" + identity.Command() + " feishu add --app id:secret` to append another bot")
	}

	return effectiveMode, appID, appSecret, nil
}

func parseAppPair(raw string) (appID, appSecret string, err error) {
	idx := strings.Index(raw, ":")
	if idx <= 0 || idx >= len(raw)-1 {
		return "", "", fmt.Errorf("--app format must be app_id:app_secret")
	}
	appID = strings.TrimSpace(raw[:idx])
	appSecret = strings.TrimSpace(raw[idx+1:])
	if appID == "" || appSecret == "" {
		return "", "", fmt.Errorf("--app format must be app_id:app_secret")
	}
	return appID, appSecret, nil
}

func normalizeFeishuPlatformType(raw string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return "", nil
	}
	if raw != "feishu" && raw != "lark" {
		return "", fmt.Errorf("invalid --platform-type %q, want feishu or lark", raw)
	}
	return raw, nil
}

func validateAppCredentials(appID, appSecret, platformType string) (string, error) {
	appID = strings.TrimSpace(appID)
	appSecret = strings.TrimSpace(appSecret)
	if appID == "" || appSecret == "" {
		return "", errors.New("app_id/app_secret are required")
	}

	candidates := []string{"feishu", "lark"}
	if platformType == "feishu" || platformType == "lark" {
		candidates = []string{platformType}
	}

	var lastErr error
	for _, candidate := range candidates {
		base := openFeishuBaseURL
		if candidate == "lark" {
			base = openLarkBaseURL
		}
		ok, err := validateAppCredentialsAgainstBase(base, appID, appSecret)
		if err != nil {
			lastErr = err
			continue
		}
		if ok {
			return candidate, nil
		}
		lastErr = fmt.Errorf("remote returned non-zero code")
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("unknown validation error")
	}
	return "", lastErr
}

func validateAppCredentialsAgainstBase(baseURL, appID, appSecret string) (bool, error) {
	body, _ := json.Marshal(map[string]string{
		"app_id":     appID,
		"app_secret": appSecret,
	})
	req, err := http.NewRequest(http.MethodPost, baseURL+"/open-apis/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, err
	}

	var parsed tenantTokenResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return false, fmt.Errorf("decode response: %w", err)
	}
	if parsed.Code == 0 && parsed.TenantAccessToken != "" {
		return true, nil
	}
	if parsed.Msg != "" {
		return false, fmt.Errorf("code=%d msg=%s", parsed.Code, parsed.Msg)
	}
	return false, nil
}

func runRegistrationFlow(opts registrationFlowOptions) (*registrationFlowResult, error) {
	if opts.TimeoutSeconds <= 0 {
		opts.TimeoutSeconds = 600
	}
	client := &registrationClient{
		baseURL: accountsFeishuBaseURL,
		http:    &http.Client{Timeout: 15 * time.Second},
		debug:   opts.Debug,
	}

	var initRes registrationInitResponse
	if err := client.registrationCall("init", nil, &initRes); err != nil {
		return nil, fmt.Errorf("init failed: %w", err)
	}
	if initRes.Error != "" {
		return nil, fmt.Errorf("%s: %s", initRes.Error, initRes.ErrorDescription)
	}
	if len(initRes.SupportedAuthMethods) > 0 && !containsString(initRes.SupportedAuthMethods, "client_secret") {
		return nil, fmt.Errorf("current environment does not support client_secret auth")
	}

	var beginRes registrationBeginResponse
	beginParams := map[string]string{
		"archetype":         "PersonalAgent",
		"auth_method":       "client_secret",
		"request_user_info": "open_id",
	}
	if err := client.registrationCall("begin", beginParams, &beginRes); err != nil {
		return nil, fmt.Errorf("begin failed: %w", err)
	}
	if beginRes.Error != "" {
		return nil, fmt.Errorf("%s: %s", beginRes.Error, beginRes.ErrorDescription)
	}
	if beginRes.DeviceCode == "" || beginRes.VerificationURIComplete == "" {
		return nil, fmt.Errorf("incomplete onboarding response")
	}

	qrURL, err := feishuqr.NewAppURL(beginRes.VerificationURIComplete)
	if err != nil {
		return nil, err
	}
	fmt.Println("请使用飞书/Lark 手机 App 扫码完成机器人创建与授权：")
	fmt.Printf("URL: %s\n\n", qrURL)
	tryPrintTerminalQRCode(qrURL)
	if opts.QRImagePath != "" {
		if err := saveQRCodeImage(qrURL, opts.QRImagePath); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to save QR image: %v\n", err)
		} else {
			fmt.Printf("QR code saved to: %s\n\n", opts.QRImagePath)
		}
	}

	interval := beginRes.Interval
	if interval <= 0 {
		interval = 5
	}
	expireIn := beginRes.ExpireIn
	if expireIn <= 0 {
		expireIn = opts.TimeoutSeconds
	}

	timeoutAt := time.Now().Add(time.Duration(expireIn) * time.Second)
	if limitByFlag := time.Now().Add(time.Duration(opts.TimeoutSeconds) * time.Second); limitByFlag.Before(timeoutAt) {
		timeoutAt = limitByFlag
	}

	platformType := "feishu"
	for time.Now().Before(timeoutAt) {
		var pollRes registrationPollResponse
		if err := client.registrationCall("poll", map[string]string{"device_code": beginRes.DeviceCode}, &pollRes); err != nil {
			return nil, fmt.Errorf("poll failed: %w", err)
		}

		tenantBrand := strings.ToLower(strings.TrimSpace(pollRes.UserInfo.TenantBrand))
		if tenantBrand == "lark" {
			platformType = "lark"
			if client.baseURL != accountsLarkBaseURL {
				client.baseURL = accountsLarkBaseURL
				if opts.Debug {
					fmt.Fprintln(os.Stderr, "[debug] tenant brand detected as lark, switched onboarding domain")
				}
				continue
			}
		}

		if pollRes.ClientID != "" && pollRes.ClientSecret != "" {
			return &registrationFlowResult{
				AppID:       pollRes.ClientID,
				AppSecret:   pollRes.ClientSecret,
				OwnerOpenID: pollRes.UserInfo.OpenID,
				Platform:    platformType,
			}, nil
		}

		switch pollRes.Error {
		case "", "authorization_pending":
		case "slow_down":
			interval += 5
		case "access_denied":
			return nil, fmt.Errorf("authorization denied by user")
		case "expired_token":
			return nil, fmt.Errorf("onboarding session expired")
		default:
			if pollRes.Error != "" {
				return nil, fmt.Errorf("%s: %s", pollRes.Error, pollRes.ErrorDescription)
			}
		}

		time.Sleep(time.Duration(interval) * time.Second)
	}

	return nil, fmt.Errorf("timed out waiting for QR onboarding result")
}

func (c *registrationClient) registrationCall(action string, params map[string]string, out any) error {
	form := url.Values{}
	form.Set("action", action)
	for k, v := range params {
		form.Set(k, v)
	}

	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/oauth/v1/app/registration", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if c.debug {
		fmt.Fprintf(os.Stderr, "[debug] registration action=%s status=%d\n", action, resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func containsString(values []string, expected string) bool {
	for _, item := range values {
		if strings.EqualFold(strings.TrimSpace(item), expected) {
			return true
		}
	}
	return false
}

func tryPrintTerminalQRCode(content string) {
	if content == "" {
		return
	}
	qrterminal.GenerateWithConfig(content, qrterminal.Config{
		Level:  qrterminal.M,
		Writer: os.Stdout,
		// Keep the longer avatar preset URL scannable in an 80-column terminal.
		HalfBlocks:     true,
		BlackChar:      "█",
		WhiteChar:      " ",
		BlackWhiteChar: "▀",
		WhiteBlackChar: "▄",
		QuietZone:      4,
	})
	if _, err := fmt.Fprintln(os.Stdout); err != nil {
		return
	}
}

func saveQRCodeImage(content, path string) error {
	code, err := qr.Encode(content, qr.M)
	if err != nil {
		return fmt.Errorf("encode QR: %w", err)
	}
	code.Scale = 8
	return os.WriteFile(path, code.PNG(), 0644)
}
