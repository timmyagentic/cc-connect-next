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
	"sort"
	"strings"
	"time"

	qrterminal "github.com/mdp/qrterminal/v3"
	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
	"rsc.io/qr"
)

const (
	feishuSetupModeAuto = "auto"
	feishuSetupModeNew  = "new"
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
	if err := executeFeishuSetup(args, requestedMode, os.Stdout, feishuSetupDeps{checkFirstCodex, runRegistrationFlow, fetchSetupBot, startFirstFeishuService}); err != nil {
		fmt.Fprintln(os.Stderr, "Feishu:", err)
		os.Exit(1)
	}
}

type feishuSetupDeps struct {
	check    func(string) error
	register func(registrationFlowOptions) (*registrationFlowResult, error)
	botInfo  setupBotLookup
	start    func(string, string) error
}

func executeFeishuSetup(args []string, requestedMode string, out io.Writer, deps feishuSetupDeps) error {
	fs := flag.NewFlagSet("feishu "+requestedMode, flag.ExitOnError)
	configFile := fs.String("config", "", "path to config file")
	project := fs.String("project", "", "project name (optional if only one project)")
	platformIndex := fs.Int("platform-index", 0, "1-based index among feishu/lark platforms in the project (0 = first)")
	platformType := fs.String("platform-type", "", "force platform type: feishu or lark")
	app := fs.String("app", "", "existing bot credentials in app_id:app_secret format")
	appID := fs.String("app-id", "", "existing bot app_id")
	appSecret := fs.String("app-secret", "", "existing bot app_secret")
	timeout := fs.Int("timeout", 600, "QR onboarding timeout in seconds")
	qrImage := fs.String("qr-image", "", "save QR code as PNG image to this path (e.g. qr.png)")
	setAllowFromEmpty := fs.Bool("set-allow-from-empty", false, "merge owner open_id into allow_from when onboarding returns it (preserves *)")
	recommended := fs.Bool("recommended", false, "fill only missing recommended presentation settings")
	noRecommended := fs.Bool("no-recommended", false, "skip presentation defaults for new projects")
	withLarkCLI := fs.Bool("lark-cli", false, "install/bind official lark-cli and make this bot its default bot profile")
	withoutLarkCLI := fs.Bool("no-lark-cli", false, "skip lark-cli installation/binding without asking")
	debug := fs.Bool("debug", false, "print debug logs for onboarding requests")
	_ = fs.Parse(args)

	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected setup argument %q", fs.Arg(0))
	}
	if _, _, err := resolveRecommendedProfileFlags(*recommended, *noRecommended); err != nil {
		return err
	}
	_, enableCompanion, err := resolveLarkCLICompanionFlags(*withLarkCLI, *withoutLarkCLI)
	if err != nil {
		return err
	}
	mode, id, secret, err := resolveFeishuSetupInputs(requestedMode, *app, *appID, *appSecret)
	if err != nil {
		return err
	}
	platform, err := normalizeFeishuPlatformType(*platformType)
	if err != nil {
		return err
	}
	configPath, err := feishuConfigPath(*configFile)
	if err != nil {
		return err
	}
	config.ConfigPath = configPath
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	t, err := planFeishuSetup(config.ConfigPath, *project, dir, *platformIndex)
	if err != nil {
		return err
	}
	var code string
	var bot setupBot
	reuse := t.configured && requestedMode == feishuSetupModeAuto && id == ""
	if reuse {
		if config.PendingFeishuOwner(t.access) {
			guard, lockErr := lockFeishuSetup()
			if lockErr != nil {
				return lockErr
			}
			code, err = config.RenewFeishuPairing(t.project, t.appID)
			guard.Release()
			if err != nil {
				return err
			}
		}
	} else {
		if t.configured && requestedMode == feishuSetupModeAuto && t.appID != id {
			return fmt.Errorf("project %q is already connected. Use feishu bind only if you intend to replace its bot", t.project)
		}
		if t.agent == config.StarterAgentType && (t.newProject || t.first && !t.configured) {
			if err := deps.check(t.workDir); err != nil {
				return err
			}
			fmt.Fprintln(out, core.NewI18n(t.language).Tf(core.MsgFeishuSetupProject, t.workDir))
		}
		credentials := registrationFlowResult{AppID: id, AppSecret: secret, Platform: platform}
		if mode == feishuSetupModeBind {
			detected, err := validateAppCredentials(id, secret, platform)
			if err != nil {
				return fmt.Errorf("verify bot credentials: %w", err)
			}
			if platform == "" {
				credentials.Platform = detected
			}
		} else {
			registration, err := deps.register(registrationFlowOptions{TimeoutSeconds: *timeout, QRImagePath: *qrImage, Debug: *debug})
			if err != nil {
				return fmt.Errorf("onboarding: %w", err)
			}
			credentials = *registration
			if platform != "" {
				credentials.Platform = platform
			}
		}
		bot = deps.botInfo(credentials.AppID, credentials.AppSecret, credentials.Platform)
		credentials.OwnerOpenID = verifiedRegistrationOwner(credentials, bot)
		t.appID, t.platform = credentials.AppID, credentials.Platform
		saved, err := saveFeishuSetup(t, credentials, feishuInstallOptions{index: *platformIndex, protectExisting: !t.configured, skipProfile: *noRecommended, mergeOwner: *setAllowFromEmpty})
		if err != nil {
			return err
		}
		code = saved.PairingCode
		if t.configured {
			t.first = false
		}
	}
	if *recommended && !t.newProject {
		if _, err := config.ApplyRecommendedFeishuProfile(config.RecommendedFeishuProfileOptions{ProjectName: t.project, PlatformIndex: *platformIndex}); err != nil {
			return err
		}
	}
	if enableCompanion {
		target, err := resolveLarkCLITarget(config.ConfigPath, t.project, max(1, *platformIndex))
		if err != nil {
			return err
		}
		result, err := setupLarkCLICompanion(context.Background(), target, larkCLISetupOptions{InstallIfMissing: true}, realLarkCLIProcess{})
		if err != nil {
			return err
		}
		reportLarkCLISetupResult(out, result)
	}
	if reuse && !t.first && code == "" {
		i := core.NewI18n(t.language)
		fmt.Fprintln(out, i.Tf(core.MsgFeishuSetupExists, t.project))
		printSetupBot(out, i, setupReceipt(t, bot, ""))
		return nil
	}
	return finishFeishuSetup(out, t, setupReceipt(t, bot, code), deps.start)
}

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

// stdinIsInteractive reports whether a prompt would reach a human. A piped or
// redirected stdin must not turn an unattended install into a hang.
func stdinIsInteractive() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func fetchSetupBot(appID, appSecret, platformType string) setupBot {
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

	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return setupBot{}
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var tokenResp tenantTokenResponse
	if err := json.Unmarshal(data, &tokenResp); err != nil || resp.StatusCode != http.StatusOK || tokenResp.Code != 0 || tokenResp.TenantAccessToken == "" {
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
			OpenID string `json:"open_id"`
			Name   string `json:"app_name"`
		} `json:"bot"`
	}
	if err := json.Unmarshal(botData, &result); err != nil || botResp.StatusCode != http.StatusOK || result.Code != 0 {
		return setupBot{}
	}
	return setupBot{result.Bot.OpenID, result.Bot.Name}
}

func printFeishuUsage() {
	fmt.Println(`Usage: cc-connect-next feishu <command> [options]

Commands:
  setup   Connect this project or resume its existing bot
  new     Force NEW flow (QR onboarding). Rejects --app/--app-id.
  bind    Force BIND flow (requires app_id/app_secret).

Options:
  --config <path>             Path to config file
  --project <name>            Target project (auto-created if missing)
  --platform-index <n>        1-based Feishu/Lark platform index in the project (default: first)
  --platform-type <type>      Force platform type: feishu or lark
  --app <id:secret>           Existing credentials (recommended for bind/setup)
  --app-id <id>               Existing app_id
  --app-secret <secret>       Existing app_secret
  --timeout <seconds>         QR onboarding timeout (default: 600)
  --qr-image <path>           Save QR code as PNG image file (e.g. --qr-image qr.png)
  --set-allow-from-empty      Merge owner open_id into allow_from when available (default: false)
  --recommended               Fill missing recommended settings and preserve explicit choices
  --no-recommended            Skip presentation defaults when creating a project
  --lark-cli                  Install/bind official lark-cli and make this bot its default bot profile
  --no-lark-cli               Skip lark-cli installation/binding without asking
  --debug                     Print onboarding debug logs

Run cc-connect-next feishu setup in your project to connect Codex. The first
setup starts a user service, with private pairing and group mentions.
A repeat setup keeps the existing bot. Only --lark-cli changes the CLI profile.

Examples:
  cc-connect-next feishu setup
  cc-connect-next feishu setup --project my-project
  cc-connect-next feishu setup --project my-project --app cli_xxx:sec_xxx

  # Equivalent to "setup --app ..."
  cc-connect-next feishu bind --project my-project --app cli_xxx:sec_xxx

  # Unattended install with the recommended configuration
  cc-connect-next feishu setup --project my-project --app cli_xxx:sec_xxx --recommended --lark-cli

  # Use only when you must force QR onboarding
  cc-connect-next feishu new --project my-project --platform-type lark`)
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
	if mode == feishuSetupModeAuto {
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
		return "", "", "", fmt.Errorf("new mode does not accept credentials; use `cc-connect-next feishu bind`")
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

func resolveTargetProject(project string) (string, error) {
	project = strings.TrimSpace(project)
	if project != "" {
		return project, nil
	}
	projects, err := config.ListProjects()
	if err != nil {
		return "", err
	}
	switch len(projects) {
	case 0:
		return "", fmt.Errorf("no project found in config")
	case 1:
		return projects[0], nil
	default:
		sort.Strings(projects)
		return "", fmt.Errorf("multiple projects found, please specify --project (%s)", strings.Join(projects, ", "))
	}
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

	fmt.Println("请使用飞书/Lark 手机 App 扫码完成机器人创建与授权：")
	fmt.Printf("URL: %s\n\n", beginRes.VerificationURIComplete)
	tryPrintTerminalQRCode(beginRes.VerificationURIComplete)
	if opts.QRImagePath != "" {
		if err := saveQRCodeImage(beginRes.VerificationURIComplete, opts.QRImagePath); err != nil {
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
		Level:      qrterminal.M,
		Writer:     os.Stdout,
		HalfBlocks: false,
		BlackChar:  "██",
		WhiteChar:  "  ",
		QuietZone:  4,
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
