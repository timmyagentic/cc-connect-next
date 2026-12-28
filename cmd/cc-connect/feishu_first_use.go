package main

import (
	"context"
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
		return errors.New("open the project directory first, then run codex-on-lark feishu setup")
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

func webQRSoleUser(req core.FeishuSetupSaveRequest, platform string) string {
	if mode, _ := core.NormalizeFeishuSetupMode(req.Mode); mode != core.FeishuSetupModeCreate {
		return ""
	}
	if req.AgentType != config.StarterAgentType || !config.IsFeishuOwner(req.OwnerOpenID) {
		return ""
	}
	return fetchSetupBot(req.AppID, req.AppSecret, platform, true).soleVisibleUser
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

// Keep the retry marker in the user's state directory, never in an
// arbitrary checkout. Its name binds the retry to the original app and scope.
func (t feishuSetupTarget) pendingStartPath(path string) string {
	key := strings.Join([]string{path, t.project, t.workDir, t.platform, t.appID, t.allowFrom}, "\x00")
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
			return fmt.Errorf("%s (%w)", core.NewI18n(t.lang).Tf(core.MsgSetupServiceFailed, path), err)
		}
	}
	if err := deps.start(path, t); err != nil {
		return fmt.Errorf("%s (%w)", core.NewI18n(t.lang).Tf(core.MsgSetupServiceFailed, path), err)
	}
	return t.chatReady(out, path, name)
}

func (t feishuSetupTarget) chatReady(out io.Writer, path, name string) error {
	name = sanitizeBotName(name)
	if name == "" {
		name = t.appID
	}
	i18n := core.NewI18n(t.lang)
	receipt := i18n.Tf(core.MsgSetupChatReady, name, botAppLink(t.appID, t.platform))
	if t.first || t.hasPendingStart(path) {
		t.clearPendingStart(path)
		if t.allowFrom == "*" {
			receipt += "\n" + i18n.T(core.MsgSetupGroupAccess)
		}
	}
	if _, err := fmt.Fprintln(out, receipt); err != nil {
		return fmt.Errorf("write Feishu setup receipt: %w", err)
	}
	return nil
}

func printFeishuSetupReceipt(dest io.Writer, configPath, project, appID, platform string, bot setupBot, allowFrom, savedNotice string, rebound bool) error {
	out := new(strings.Builder)
	if savedNotice != "" {
		fmt.Fprintln(out, savedNotice)
	} else {
		fmt.Fprintf(out, "✅ Feishu/Lark bot saved for project %q (%s)\n", project, appID)
		fmt.Fprintf(out, "   Config:   %s\n", configPath)
	}
	fmt.Fprintf(out, "   Platform: %s\n", platform)
	if name := sanitizeBotName(bot.name); name != "" {
		fmt.Fprintf(out, "   Bot:      %s\n", name)
	}
	if link := botAppLink(appID, platform); link != "" {
		fmt.Fprintf(out, "   Open DM:  %s\n", link)
	}
	if allowFrom != "" {
		fmt.Fprintf(out, "   allow_from: %s\n", allowFrom)
	}
	fmt.Fprintln(out)

	switch {
	case allowFrom == config.PlaceholderFeishuAllowFrom:
		fmt.Fprintln(out, "⚠️  Owner identity could not be verified automatically; this bot is saved with a closed allow_from placeholder and will reject all messages until bound.")
	case rebound && allowFrom != "":
		fmt.Fprintln(out, "ℹ️  Feishu open_id values are scoped per app. Verify allow_from matches your open_id for this bot before restarting.")
	case allowFrom == "*" && bot.soleVisibleUser != "" && !rebound:
		fmt.Fprintln(out, "Group members can @ the bot. Private access follows the app’s Feishu/Lark availability.")
	case config.IsFeishuOwner(allowFrom):
		fmt.Fprintf(out, "🔒 Private chat access is limited to %s.\n", allowFrom)
	}
	fmt.Fprintln(out)
	if rebound {
		fmt.Fprintln(out, "Next steps:")
		fmt.Fprintf(out, "   1. Restart your service after active tasks finish: codex-on-lark daemon restart\n")
		fmt.Fprintf(out, "      Or run in the foreground: codex-on-lark --config %q\n", configPath)
		fmt.Fprintln(out, "   2. Open the bot private chat above and send your first message.")
	} else if savedNotice == "" {
		fmt.Fprintln(out, "Next steps:")
		fmt.Fprintf(out, "   1. Start foreground test: codex-on-lark --config %q\n", configPath)
		fmt.Fprintf(out, "      Or install background service: codex-on-lark daemon install --config %q\n", configPath)
		fmt.Fprintln(out, "   2. Open the bot private chat above and send your first private message.")
	}
	_, err := io.WriteString(dest, out.String())
	return err
}
