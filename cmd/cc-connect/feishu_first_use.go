package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/daemon"
	"github.com/timmyagentic/codex-on-lark/internal/identity"
)

type feishuSetupTarget struct {
	project    string
	workDir    string
	agent      string
	appID      string
	allowFrom  string
	platform   string
	groupOnly  bool
	configured bool
	newProject bool
	first      bool
	lang       core.Language
	privacy    bool
}

type setupBot struct {
	openID          string
	name            string
	soleVisibleUser string
}

type setupBotLookup func(appID, appSecret, platformType string, checkVisibility bool) setupBot

var (
	feishuProjectNameChars = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)
	feishuAppLinkIDPattern = regexp.MustCompile(`^cli_[A-Za-z0-9]+$`)
)

// feishuConfigPath avoids writing bot credentials into an unrelated
// project-local config.toml while keeping recognized local Next configs.
func feishuConfigPath(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	path := resolveConfigPath("")
	if path == "config.toml" {
		var cfg config.Config
		if _, err := toml.DecodeFile(path, &cfg); err == nil {
			for _, p := range cfg.Projects {
				if p.Name != "" && p.Agent.Type != "" && len(p.Platforms) > 0 {
					return filepath.Abs(path)
				}
			}
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(identity.Home(home), "config.toml")
	}
	return path, nil
}

func checkProjectDirectory(dir string) error {
	home, _ := os.UserHomeDir()
	if dir == "" || !filepath.IsAbs(dir) || filepath.Dir(dir) == dir || (home != "" && filepath.Clean(dir) == filepath.Clean(home)) {
		return fmt.Errorf("open the project directory first, then run %s feishu setup", identity.Command())
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("project directory does not exist: %s", dir)
	}
	return nil
}

// A retry through a symlink still belongs to the original project. Relative
// paths depend on the daemon's working directory, so they need an explicit choice.
func sameSetupDirectory(saved, current string) bool {
	if saved == current {
		return true
	}
	if !filepath.IsAbs(saved) {
		return false
	}
	same, err := migrationExistingPathsSame(saved, current)
	return err == nil && same
}

// planFeishuSetup resolves the target project and Feishu/Lark platform slot
// before starting QR registration or modifying config.toml.
func planFeishuSetup(path, project, workDir string, index int) (feishuSetupTarget, error) {
	t := feishuSetupTarget{
		project:    strings.TrimSpace(project),
		workDir:    workDir,
		agent:      config.StarterAgentType,
		newProject: true,
	}
	if index < 0 {
		return t, errors.New("invalid platform index")
	}

	var cfg config.Config
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return t, err
	}
	if err == nil && !config.IsUnusedFeishuStarter(string(data)) {
		if err := toml.Unmarshal(data, &cfg); err != nil {
			return t, fmt.Errorf("read existing configuration: %w", err)
		}
	}

	t.first = len(cfg.Projects) == 0
	lang := cfg.Language
	if lang == "" {
		lang, _, _ = strings.Cut(os.Getenv("LANG"), ".")
	}
	t.lang = configLanguage(lang)
	t.privacy = cfg.MacOSPrivacy.Enabled == nil || *cfg.MacOSPrivacy.Enabled
	if t.project == "" {
		switch len(cfg.Projects) {
		case 0:
			t.project = strings.Trim(feishuProjectNameChars.ReplaceAllString(filepath.Base(workDir), "-"), "-")
			if t.project == "" {
				t.project = config.StarterProjectName
			}
		case 1:
			t.project = cfg.Projects[0].Name
		default:
			for _, proj := range cfg.Projects {
				wd, _ := proj.Agent.Options["work_dir"].(string)
				if sameSetupDirectory(config.ExpandUserPath(wd), workDir) {
					if t.project != "" {
						return t, errors.New("multiple projects use this directory; select one with --project")
					}
					t.project = proj.Name
				}
			}
			if t.project == "" {
				return t, errors.New("multiple projects found; select one with --project")
			}
		}
	}

	for _, proj := range cfg.Projects {
		if proj.Name != t.project {
			continue
		}
		t.newProject = false
		t.agent = proj.Agent.Type
		wd, _ := proj.Agent.Options["work_dir"].(string)
		if wd != "" && wd != config.PlaceholderWorkDir {
			t.workDir = config.ExpandUserPath(wd)
		}
		n := 0
		for _, p := range proj.Platforms {
			if p.Type != "feishu" && p.Type != "lark" {
				continue
			}
			n++
			if n != max(1, index) {
				continue
			}
			t.platform = p.Type
			t.appID, _ = p.Options["app_id"].(string)
			t.allowFrom, _ = p.Options["allow_from"].(string)
			t.groupOnly, _ = p.Options["group_only"].(bool)
			t.configured = t.appID != "" && t.appID != config.PlaceholderFeishuAppID
		}
		// Only a saved directory can match an interrupted installation.
		// Codex defaults an omitted work_dir to the daemon's own directory.
		if t.configured && wd == "" {
			t.workDir = ""
		}
		if index > max(n, 1) {
			return t, errors.New("platform index out of range")
		}
		break
	}

	if t.newProject {
		if len(config.FindStarterPlaceholders(&cfg)) > 0 {
			return t, fmt.Errorf("finish the existing unconfigured project before adding %q", t.project)
		}
		if index > 1 {
			return t, errors.New("platform index out of range")
		}
		if err := checkProjectDirectory(t.workDir); err != nil {
			return t, err
		}
	}
	return t, nil
}

// planFeishuAdd resolves an unambiguous existing project for `feishu add`
// before any QR registration, credential validation, or config mutation.
// It never creates a new project or targets an existing slot for overwrite.
func planFeishuAdd(path, project, workDir string) (feishuSetupTarget, map[string]int, error) {
	t := feishuSetupTarget{
		project:    strings.TrimSpace(project),
		agent:      config.StarterAgentType,
		newProject: false,
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return t, nil, fmt.Errorf("no existing config found at %s; run `"+identity.Command()+" feishu setup` or `"+identity.Command()+" feishu new` to create a project first", path)
		}
		return t, nil, err
	}
	if config.IsUnusedFeishuStarter(string(data)) {
		return t, nil, errors.New("no configured project found yet (starter template only); run `" + identity.Command() + " feishu setup` or `" + identity.Command() + " feishu new` first")
	}

	var cfg config.Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return t, nil, fmt.Errorf("read existing configuration: %w", err)
	}
	if len(cfg.Projects) == 0 {
		return t, nil, errors.New("no existing project found; run `" + identity.Command() + " feishu setup` or `" + identity.Command() + " feishu new` to create a project first")
	}

	lang := cfg.Language
	if lang == "" {
		lang, _, _ = strings.Cut(os.Getenv("LANG"), ".")
	}
	t.lang = configLanguage(lang)
	t.privacy = cfg.MacOSPrivacy.Enabled == nil || *cfg.MacOSPrivacy.Enabled

	var selected *config.ProjectConfig
	if t.project != "" {
		for i := range cfg.Projects {
			if cfg.Projects[i].Name == t.project {
				selected = &cfg.Projects[i]
				break
			}
		}
		if selected == nil {
			return t, nil, fmt.Errorf(
				"project %q not found; `feishu add` only appends to an existing project (use `"+identity.Command()+" feishu setup --project %s` or `"+identity.Command()+" feishu new --project %s` to create it)",
				t.project, t.project, t.project,
			)
		}
	} else {
		var matches []*config.ProjectConfig
		for i := range cfg.Projects {
			wd, _ := cfg.Projects[i].Agent.Options["work_dir"].(string)
			wd = strings.TrimSpace(wd)
			if wd == "" || wd == config.PlaceholderWorkDir {
				continue
			}
			if sameSetupDirectory(config.ExpandUserPath(wd), workDir) {
				matches = append(matches, &cfg.Projects[i])
			}
		}
		switch len(matches) {
		case 1:
			selected = matches[0]
			t.project = selected.Name
		case 0:
			if len(cfg.Projects) == 1 {
				only := cfg.Projects[0].Name
				return t, nil, fmt.Errorf(
					"target project is not confirmed for this directory; specify `--project %s` explicitly to add another bot to project %q",
					only, only,
				)
			}
			return t, nil, errors.New("multiple projects found; specify the target project explicitly with --project <name>")
		default:
			return t, nil, errors.New("multiple projects use this directory; specify the target project explicitly with --project <name>")
		}
	}

	if at := strings.TrimSpace(selected.Agent.Type); at != "" && !config.IsSupportedAgentType(at) {
		return t, nil, fmt.Errorf("project %q uses unsupported agent %q: only %q is supported; no changes were written", selected.Name, at, config.StarterAgentType)
	}
	if len(config.FindStarterPlaceholders(&config.Config{Projects: []config.ProjectConfig{*selected}})) > 0 {
		return t, nil, fmt.Errorf(
			"project %q still has unconfigured starter placeholders; finish setup with `"+identity.Command()+" feishu setup --project %s` or `"+identity.Command()+" feishu new --project %s` before adding another bot",
			selected.Name, selected.Name, selected.Name,
		)
	}

	t.agent = selected.Agent.Type
	if wd, _ := selected.Agent.Options["work_dir"].(string); wd != "" && wd != config.PlaceholderWorkDir {
		t.workDir = config.ExpandUserPath(wd)
	}

	existingAppIDs := make(map[string]int)
	feishuPos := 0
	for _, p := range selected.Platforms {
		pt := strings.ToLower(strings.TrimSpace(p.Type))
		if pt != "feishu" && pt != "lark" {
			continue
		}
		feishuPos++
		appID, _ := p.Options["app_id"].(string)
		appID = strings.TrimSpace(appID)
		if appID != "" && appID != config.PlaceholderFeishuAppID {
			existingAppIDs[appID] = feishuPos
		}
	}

	return t, existingAppIDs, nil
}

// verifiedRegistrationOwner trusts an onboarding owner open_id only when it is
// a valid user open_id and proven distinct from the bot's own open_id.
func verifiedRegistrationOwner(owner string, info setupBot) string {
	owner = strings.TrimSpace(owner)
	bot := strings.TrimSpace(info.openID)
	if !config.IsFeishuOwner(owner) || !config.IsFeishuOwner(bot) || strings.EqualFold(bot, owner) {
		return ""
	}
	return owner
}

// saveWebFeishuSetup persists a Web QR registration. "create" only creates a
// new Codex project (an existing name is refused, never rebound) and "add"
// appends another bot to an existing project. Neither path rewrites an
// existing binding; explicit rebinding remains `feishu bind --platform-index`.
func saveWebFeishuSetup(req core.FeishuSetupSaveRequest, qrSoleUser string) (*config.FeishuCredentialUpdateResult, error) {
	mode, err := core.NormalizeFeishuSetupMode(req.Mode)
	if err != nil {
		return nil, err
	}
	platType := req.PlatformType
	if platType == "" {
		platType = "feishu"
	}
	project := config.EnsureProjectWithFeishuOptions{
		ProjectName:  req.ProjectName,
		PlatformType: platType,
		QRSoleUserID: qrSoleUser,
		WorkDir:      req.WorkDir,
		AgentType:    req.AgentType,
	}
	switch mode {
	case core.FeishuSetupModeAdd:
		project.AddPlatform = true
		project.WorkDir = ""
		project.QRSoleUserID = ""
	default:
		project.CreateOnly = true
		if project.AgentType == "" {
			project.AgentType = config.StarterAgentType
		}
	}
	return config.ConfigureFeishuProject(project, config.FeishuCredentialUpdateOptions{
		ProjectName:     req.ProjectName,
		PlatformType:    platType,
		AppID:           req.AppID,
		AppSecret:       req.AppSecret,
		OwnerOpenID:     req.OwnerOpenID,
		FailClosedOwner: true,
		ProtectExisting: true,
	})
}

func classifyFeishuAllowFromScope(allowFrom string) (scope string, closed bool) {
	trimmed := strings.TrimSpace(allowFrom)
	switch {
	case trimmed == config.PlaceholderFeishuAllowFrom:
		return "closed", true
	case trimmed == "*":
		return "group_and_app_availability", false
	case config.IsFeishuOwner(trimmed):
		return "owner_only", false
	default:
		return "configured", false
	}
}

// saveWebFeishuSetupDetailed persists a Web QR registration and returns truthful
// target metadata (without echoing secrets) so the Web UI can verify that the
// exact project, domain, and bot binding come online after restart.
func saveWebFeishuSetupDetailed(req core.FeishuSetupSaveRequest, lookup setupBotLookup) (*core.FeishuSetupSaveResult, *config.FeishuCredentialUpdateResult, error) {
	mode, err := core.NormalizeFeishuSetupMode(req.Mode)
	if err != nil {
		return nil, nil, err
	}
	req.Mode = mode
	platType := strings.ToLower(strings.TrimSpace(req.PlatformType))
	if platType == "" {
		platType = "feishu"
	}
	req.PlatformType = platType

	agentType := strings.TrimSpace(req.AgentType)
	if mode == core.FeishuSetupModeCreate && agentType == "" {
		agentType = config.StarterAgentType
		req.AgentType = agentType
	}

	var bot setupBot
	if lookup != nil {
		checkVisibility := mode == core.FeishuSetupModeCreate &&
			agentType == config.StarterAgentType &&
			config.IsFeishuOwner(req.OwnerOpenID)
		bot = lookup(req.AppID, req.AppSecret, platType, checkVisibility)
	}

	qrSoleUser := ""
	if mode == core.FeishuSetupModeCreate {
		qrSoleUser = bot.soleVisibleUser
	}
	// Reject bot-as-owner spoofing so ConfigureFeishuProject fails closed.
	if config.IsFeishuOwner(req.OwnerOpenID) && config.IsFeishuOwner(bot.openID) && strings.EqualFold(bot.openID, req.OwnerOpenID) {
		req.OwnerOpenID = ""
		qrSoleUser = ""
	}

	saved, err := saveWebFeishuSetup(req, qrSoleUser)
	if err != nil {
		return nil, nil, err
	}

	scope, closed := classifyFeishuAllowFromScope(saved.AllowFrom)
	// Only mark ownerVerified true when the bot's own open_id was fetched and
	// confirmed distinct from the scanner open_id, never on format check alone.
	ownerVerified := !closed && verifiedRegistrationOwner(req.OwnerOpenID, bot) != ""

	workDir := strings.TrimSpace(req.WorkDir)
	effectiveAgentType := agentType
	effectiveAgentMode := ""
	if saved.Created && effectiveAgentType == config.StarterAgentType {
		effectiveAgentMode = "yolo"
	}
	if cfg, loadErr := config.Load(config.ConfigPath); loadErr == nil {
		for _, proj := range cfg.Projects {
			if proj.Name != saved.ProjectName {
				continue
			}
			if effectiveAgentType == "" {
				effectiveAgentType = proj.Agent.Type
			}
			if wd, ok := proj.Agent.Options["work_dir"].(string); ok && strings.TrimSpace(wd) != "" {
				workDir = config.ExpandUserPath(wd)
			}
			if m, ok := proj.Agent.Options["mode"].(string); ok && strings.TrimSpace(m) != "" {
				effectiveAgentMode = m
			}
			break
		}
	}

	dmURL := ""
	if !closed {
		dmURL = botAppLink(req.AppID, saved.PlatformType)
	}

	result := &core.FeishuSetupSaveResult{
		ProjectName:        saved.ProjectName,
		PlatformType:       saved.PlatformType,
		BindingFingerprint: core.BindingFingerprint(req.AppID),
		BotName:            sanitizeBotName(bot.name),
		BotOpenURL:         dmURL,
		WorkDir:            workDir,
		AgentType:          effectiveAgentType,
		AgentMode:          effectiveAgentMode,
		AllowFromScope:     scope,
		AllowFromClosed:    closed,
		OwnerVerified:      ownerVerified,
		Created:            saved.Created,
		ConfigSaved:        true,
		RestartRequired:    true,
		Message:            fmt.Sprintf("feishu platform configuration saved for project %q; restart required to connect", saved.ProjectName),
	}
	return result, saved, nil
}

// Use the same registered adapter and executable discovery as doctor and startup.
func checkFirstCodex(dir string, privacy bool) error {
	agent, err := core.CreateAgent(config.StarterAgentType, map[string]any{"work_dir": dir})
	if err != nil {
		return err
	}
	defer func() { _ = agent.Stop() }()
	check, ok := agent.(interface {
		CheckFirstUse(context.Context, bool) error
	})
	if !ok {
		return errors.New("codex setup check unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return check.CheckFirstUse(ctx, privacy)
}

func sanitizeBotName(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, raw)
	return strings.Join(strings.Fields(cleaned), " ")
}

func botAppLink(appID, platform string) string {
	if !feishuAppLinkIDPattern.MatchString(appID) {
		return ""
	}
	host := "applink.feishu.cn"
	if platform == "lark" {
		host = "applink.larksuite.com"
	}
	return "https://" + host + "/client/bot/open?appId=" + appID
}

// Existing daemon metadata and interrupted QR registrations use the original
// config path. Preserve that key only when both home directories refer to the
// same store. Do not collapse unrelated configs or change the path we open.
func setupConfigKey(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || filepath.Dir(path) != filepath.Join(home, "."+identity.Name) {
		return path
	}
	legacy := filepath.Join(home, "."+identity.Legacy)
	if sameSetupDirectory(legacy, filepath.Dir(path)) {
		return filepath.Join(legacy, filepath.Base(path))
	}
	return path
}

// Keep the retry marker in the user's state directory, never in an
// arbitrary checkout. Its name binds the retry to the original app and scope.
func (t feishuSetupTarget) pendingStartPath(path string) string {
	key := strings.Join([]string{setupConfigKey(path), t.project, t.workDir, t.platform, t.appID, t.allowFrom}, "\x00")
	return filepath.Join(daemon.DefaultDataDir(), ".feishu-start-"+core.BindingFingerprint(key))
}

func (t feishuSetupTarget) writePendingStart(path string, data []byte) error {
	file := t.pendingStartPath(path)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	return core.AtomicWriteFile(file, data, 0600)
}

func (t feishuSetupTarget) markPendingStart(path string) {
	if err := t.writePendingStart(path, nil); err != nil {
		slog.Warn("cannot record unfinished Feishu setup", "error", err)
	}
}

func (t feishuSetupTarget) hasPendingStart(path string) bool {
	info, err := os.Lstat(t.pendingStartPath(path))
	return err == nil && info.Mode().IsRegular() && t.agent == config.StarterAgentType
}

func (t feishuSetupTarget) clearPendingStart(path string) {
	if err := os.Remove(t.pendingStartPath(path)); err != nil && !os.IsNotExist(err) {
		slog.Warn("cannot clear unfinished Feishu setup", "error", err)
	}
}

func (t feishuSetupTarget) startAndReport(deps feishuSetupDeps, out io.Writer, path, name string) error {
	// A retry may have been revoked while waiting for Codex sign-in.
	if !t.first {
		if err := t.checkStart(path); err != nil {
			return fmt.Errorf("%s %s (%w)", core.NewI18n(t.lang).Tf(core.MsgSetupServiceFailed, path), setupServiceFailureNextStep(t.lang, path), err)
		}
	}
	_, _ = fmt.Fprintln(out, setupStepStartingService(t.lang, t.project, t.platform))
	if err := deps.start(path, t); err != nil {
		return fmt.Errorf("%s %s (%w)", core.NewI18n(t.lang).Tf(core.MsgSetupServiceFailed, path), setupServiceFailureNextStep(t.lang, path), err)
	}
	return t.chatReady(out, path, name)
}

// setupReportWriter is used only by the local first-install command. The
// machine report has no app secret, owner ID, configuration or raw logs.
type setupReportWriter struct {
	io.Writer
	path string
}

func (w setupReportWriter) ready(t feishuSetupTarget, name string) error {
	link := ""
	if !t.groupOnly {
		link = botAppLink(t.appID, t.platform)
	}
	report := struct {
		SchemaVersion int    `json:"schema_version"`
		Project       string `json:"project"`
		Platform      string `json:"platform"`
		BotName       string `json:"bot_name"`
		ChatURL       string `json:"chat_url,omitempty"`
		ServiceReady  bool   `json:"service_ready"`
		ReplyVerified bool   `json:"reply_verified"`
	}{1, t.project, t.platform, name, link, true, false}
	return w.write(report)
}
func (w setupReportWriter) write(report any) error {
	f, err := os.OpenFile(w.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("write setup report: %w", err)
	}
	err = json.NewEncoder(f).Encode(report)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(w.path)
		return errors.Join(err, closeErr)
	}
	return nil
}
func reportSetupAction(out io.Writer, reason string) error {
	if w, ok := out.(setupReportWriter); ok {
		return w.write(struct {
			SchemaVersion int    `json:"schema_version"`
			Reason        string `json:"reason"`
			ServiceReady  bool   `json:"service_ready"`
			ReplyVerified bool   `json:"reply_verified"`
		}{1, reason, false, false})
	}
	return nil
}
func reportReady(out io.Writer, t feishuSetupTarget, name string) error {
	if w, ok := out.(setupReportWriter); ok {
		return w.ready(t, name)
	}
	return nil
}

func (t feishuSetupTarget) chatReady(out io.Writer, path, name string) error {
	name = sanitizeBotName(name)
	if name == "" {
		name = t.appID
	}
	wasPending := t.first || t.hasPendingStart(path)
	if wasPending {
		t.clearPendingStart(path)
	}
	if t.groupOnly {
		receipt := setupReadyGroupOnlyCue(t.lang, t.project, t.platform, name, t.allowFrom)
		if _, err := fmt.Fprintln(out, receipt); err != nil {
			return fmt.Errorf("write Feishu setup receipt: %w", err)
		}
		return reportReady(out, t, name)
	}
	i18n := core.NewI18n(t.lang)
	receipt := i18n.Tf(core.MsgSetupChatReady, name, botAppLink(t.appID, t.platform))
	if wasPending && t.allowFrom == "*" {
		receipt += "\n" + i18n.T(core.MsgSetupGroupAccess)
	}
	receipt += "\n" + setupReadyFirstTaskCue(t.lang, t.project, t.platform, t.allowFrom)
	if _, err := fmt.Fprintln(out, receipt); err != nil {
		return fmt.Errorf("write Feishu setup receipt: %w", err)
	}
	return reportReady(out, t, name)
}

func printFeishuSetupReceipt(dest io.Writer, configPath, project, appID, platform string, bot setupBot, allowFrom, savedNotice string, rebound bool) error {
	return printFeishuSetupReceiptForSlot(dest, configPath, project, appID, platform, bot, allowFrom, savedNotice, 0, rebound, false)
}

func printFeishuSetupReceiptForSlot(dest io.Writer, configPath, project, appID, platform string, bot setupBot, allowFrom, savedNotice string, platformIndex int, rebound, added bool) error {
	out := new(strings.Builder)
	cli := identity.Command()
	verifyCmd := fmt.Sprintf("%s feishu setup --project %s", cli, project)
	if platformIndex > 1 {
		verifyCmd += fmt.Sprintf(" --platform-index %d", platformIndex)
	}

	if savedNotice != "" {
		fmt.Fprintln(out, savedNotice)
	} else if added {
		fmt.Fprintf(out, "✅ Appended Feishu/Lark bot #%d to project %q (%s) — saved only, not confirmed online yet.\n", max(1, platformIndex), project, appID)
		fmt.Fprintf(out, "   Config:   %s\n", configPath)
	} else {
		fmt.Fprintf(out, "✅ Feishu/Lark bot configuration saved for project %q (%s) — not confirmed online yet.\n", project, appID)
		fmt.Fprintf(out, "   Config:   %s\n", configPath)
	}
	fmt.Fprintf(out, "   Project:  %s\n", project)
	if added || platformIndex > 1 {
		fmt.Fprintf(out, "   Slot:     #%d\n", max(1, platformIndex))
	}
	fmt.Fprintf(out, "   App ID:   %s\n", appID)
	fmt.Fprintf(out, "   Platform: %s\n", platform)
	if name := sanitizeBotName(bot.name); name != "" {
		fmt.Fprintf(out, "   Bot:      %s\n", name)
	}
	if allowFrom != "" {
		fmt.Fprintf(out, "   allow_from: %s\n", allowFrom)
	}
	fmt.Fprintln(out)

	switch {
	case allowFrom == config.PlaceholderFeishuAllowFrom:
		fmt.Fprintln(out, "⚠️  Owner identity could not be verified automatically; this bot is saved with a closed allow_from placeholder and will reject all messages until bound.")
		if added {
			fmt.Fprintln(out, "   Feishu/Lark open_id values are scoped per app. Edit this bot's allow_from in config.toml with your open_id for this app before restarting.")
		}
	case added && config.IsFeishuOwner(allowFrom):
		fmt.Fprintf(out, "🔒 Private chat access for this newly added bot is limited to %s (existing bots and their allow_from lists were left unchanged).\n", allowFrom)
	case rebound && allowFrom != "":
		fmt.Fprintln(out, "ℹ️  Feishu open_id values are scoped per app. Verify allow_from matches your open_id for this bot before restarting.")
	case allowFrom == "*" && bot.soleVisibleUser != "" && !rebound && !added:
		fmt.Fprintln(out, "Group members can @ the bot. Private access follows the app’s Feishu/Lark availability.")
	case config.IsFeishuOwner(allowFrom):
		fmt.Fprintf(out, "🔒 Private chat access is limited to %s.\n", allowFrom)
	}
	fmt.Fprintln(out)
	if added {
		fmt.Fprintln(out, "Next steps (existing bots keep running unchanged; private chat link will be provided once this bot is verified online):")
		if allowFrom == config.PlaceholderFeishuAllowFrom {
			fmt.Fprintf(out, "   1. Set allow_from for this bot in %s, then restart after active tasks finish: %s daemon restart\n", configPath, cli)
			fmt.Fprintf(out, "      Or run in the foreground: %s --config %q\n", cli, configPath)
		} else {
			fmt.Fprintln(out, "   1. Restart your service after active tasks finish: "+cli+" daemon restart")
			fmt.Fprintf(out, "      Or run in the foreground: %s --config %q\n", cli, configPath)
			fmt.Fprintf(out, "   2. Verify this newly added bot is online and get its DM link: %s\n", verifyCmd)
		}
	} else if rebound {
		fmt.Fprintln(out, "Next steps (private chat link will be provided once the target bot is verified online):")
		fmt.Fprintf(out, "   1. Restart your service after active tasks finish: %s daemon restart\n", cli)
		fmt.Fprintf(out, "      Or run in the foreground: %s --config %q\n", cli, configPath)
		fmt.Fprintf(out, "   2. Verify online and get the DM link: %s\n", verifyCmd)
	} else if savedNotice == "" {
		fmt.Fprintln(out, "Next steps (private chat link will be provided once the target bot is verified online):")
		fmt.Fprintf(out, "   1. Start foreground test: %s --config %q\n", cli, configPath)
		fmt.Fprintf(out, "      Or install background service: %s daemon install --config %q\n", cli, configPath)
		if allowFrom != config.PlaceholderFeishuAllowFrom {
			fmt.Fprintf(out, "   2. Verify online and get the DM link: %s\n", verifyCmd)
		}
	} else {
		fmt.Fprintln(out, "Next steps (keep this saved bot; no need to scan again):")
		fmt.Fprintf(out, "   1. Check background service status: %s daemon status\n", cli)
		fmt.Fprintf(out, "   2. Start or restart the service: %s daemon restart (or foreground: %s --config %q)\n", cli, cli, configPath)
		if allowFrom != config.PlaceholderFeishuAllowFrom {
			fmt.Fprintf(out, "   3. Re-run to verify online and unlock the DM link: %s\n", verifyCmd)
		}
	}
	_, err := io.WriteString(dest, out.String())
	return err
}
