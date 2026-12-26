package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
)

type feishuSetupTarget struct {
	project, workDir, agent       string
	appID, access, platform       string
	first, configured, newProject bool
	language                      core.Language
}

var projectChars = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// Never put credentials in a project-local config.toml merely because it
// exists. A recognized local Next installation still takes precedence.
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
		path = filepath.Join(home, ".cc-connect-next", "config.toml")
	}
	return path, nil
}

// Resolve the intended project before creating a bot.
func planFeishuSetup(path, project, workDir string, index int) (feishuSetupTarget, error) {
	t := feishuSetupTarget{project: strings.TrimSpace(project), workDir: workDir, agent: config.StarterAgentType, newProject: true}
	if index < 0 {
		return t, errors.New("invalid platform index")
	}
	var cfg config.Config
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return t, err
	}
	if err == nil && !config.IsUnusedFeishuStarter(string(data)) {
		if err = toml.Unmarshal(data, &cfg); err != nil {
			return t, fmt.Errorf("read existing configuration: %w", err)
		}
	}
	t.language = configLanguage(cfg.Language)
	t.first = len(cfg.Projects) == 0
	if t.project == "" {
		switch len(cfg.Projects) {
		case 0:
			t.project = strings.Trim(projectChars.ReplaceAllString(filepath.Base(workDir), "-"), "-")
			if t.project == "" {
				t.project = config.StarterProjectName
			}
		case 1:
			t.project = cfg.Projects[0].Name
		default:
			for _, proj := range cfg.Projects {
				if proj.Agent.Options["work_dir"] == workDir {
					if t.project != "" {
						return t, fmt.Errorf("multiple projects use this directory, select one with --project")
					}
					t.project = proj.Name
				}
			}
			if t.project == "" {
				return t, fmt.Errorf("multiple projects, select one with --project")
			}
		}
	}
	for _, proj := range cfg.Projects {
		if proj.Name != t.project {
			continue
		}
		t.newProject = false
		t.agent = proj.Agent.Type
		if w, _ := proj.Agent.Options["work_dir"].(string); w != "" && w != config.PlaceholderWorkDir {
			t.workDir = config.ExpandUserPath(w)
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
			t.access, _ = p.Options["allow_from"].(string)
			groupAccess, _ := p.Options["allow_chat"].(string)
			t.configured = t.appID != "" && t.appID != config.PlaceholderFeishuAppID
			t.first = len(cfg.Projects) == 1 && len(proj.Platforms) == 1 && t.agent == config.StarterAgentType && groupAccess == "mentions"
		}
		if index > max(n, 1) {
			return t, errors.New("platform index out of range")
		}
	}
	if t.newProject && len(config.FindStarterPlaceholders(&cfg)) > 0 {
		return t, fmt.Errorf("finish the existing unconfigured project before adding %q", t.project)
	}
	if t.newProject && index > 1 {
		return t, errors.New("platform index out of range")
	}
	return t, nil
}

func checkFirstCodex(dir string) error {
	if err := checkProjectDirectory(dir); err != nil {
		return err
	}
	agent, err := core.CreateAgent(config.StarterAgentType, map[string]any{"work_dir": dir})
	if err != nil {
		return fmt.Errorf("check local Codex: %w", err)
	}
	defer agent.Stop()
	info, ok := agent.(core.AgentDoctorInfo)
	if !ok {
		return fmt.Errorf("cannot identify the local Codex CLI")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Match startup's default without changing process-wide privacy settings.
	var cfg struct {
		MacOSPrivacy config.MacOSPrivacyConfig `toml:"macos_privacy"`
	}
	if _, err := toml.DecodeFile(config.ConfigPath, &cfg); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("check setup configuration: %w", err)
	}
	if cfg.MacOSPrivacy.Enabled == nil || *cfg.MacOSPrivacy.Enabled {
		if checker, ok := agent.(interface{ CheckSetupCompatibility(context.Context) error }); ok {
			if err := checker.CheckSetupCompatibility(ctx); err != nil {
				return fmt.Errorf("Codex setup: %w", err)
			}
		}
	}
	cmd := exec.CommandContext(ctx, info.CLIBinaryName(), "login", "status")
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Codex is not signed in or unavailable. Sign in locally, then retry: %w", err)
	}
	return nil
}

func checkProjectDirectory(dir string) error {
	home, _ := os.UserHomeDir()
	if dir == "" || !filepath.IsAbs(dir) || filepath.Dir(dir) == dir || filepath.Clean(dir) == filepath.Clean(home) {
		return errors.New("open the project directory first, then run cc-connect-next feishu setup")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("project directory does not exist: %s", dir)
	}
	return nil
}

// Only trust a registration user distinct from the verified bot identity.
// Credential-only bindings, missing IDs and failed lookups use a DM challenge.
func verifiedRegistrationOwner(result registrationFlowResult, info setupBot) string {
	if !config.IsFeishuOwner(result.OwnerOpenID) {
		return ""
	}
	bot := info.openID
	if !config.IsFeishuOwner(bot) || strings.EqualFold(bot, result.OwnerOpenID) {
		return ""
	}
	return result.OwnerOpenID
}

// The running daemon may accept a claim while a separate setup process
// rotates it. Serialize both operations without holding the runtime lock.
func lockFeishuSetup() (*InstanceLock, error) {
	return AcquireInstanceLock(config.ConfigPath + ".feishu")
}

type feishuInstallOptions struct {
	index                                                int
	createOnly, protectExisting, skipProfile, mergeOwner bool
}

func saveFeishuSetup(t feishuSetupTarget, credentials registrationFlowResult, opt feishuInstallOptions) (*config.FeishuCredentialUpdateResult, error) {
	if t.project == "" || strings.TrimSpace(credentials.AppID) == "" || strings.TrimSpace(credentials.AppSecret) == "" {
		return nil, errors.New("missing project or bot credentials")
	}
	if credentials.Platform == "" {
		credentials.Platform = "feishu"
	}
	if credentials.Platform != "feishu" && credentials.Platform != "lark" {
		return nil, errors.New("invalid platform type")
	}
	if t.newProject && t.agent == config.StarterAgentType {
		if err := checkProjectDirectory(t.workDir); err != nil {
			return nil, err
		}
	}
	if t.first {
		if err := os.MkdirAll(filepath.Dir(config.ConfigPath), 0700); err != nil {
			return nil, err
		}
	}
	guard, err := lockFeishuSetup()
	if err != nil {
		return nil, err
	}
	defer guard.Release()
	return config.ConfigureFeishuProject(config.EnsureProjectWithFeishuOptions{
		ProjectName: t.project, PlatformType: credentials.Platform, AgentType: t.agent, WorkDir: t.workDir,
		CreateOnly: opt.createOnly || t.newProject, SkipProfile: opt.skipProfile,
	}, config.FeishuCredentialUpdateOptions{
		ProjectName: t.project, PlatformIndex: opt.index, PlatformType: credentials.Platform,
		AppID: credentials.AppID, AppSecret: credentials.AppSecret, OwnerOpenID: credentials.OwnerOpenID,
		WorkDir: t.workDir, ProtectExisting: opt.protectExisting, PairOwner: true, SetAllowFromEmpty: opt.mergeOwner,
	})
}

func saveWebFeishuSetup(req core.FeishuSetupSaveRequest, lookup setupBotLookup) (core.FeishuSetupResult, error) {
	t, err := planFeishuSetup(config.ConfigPath, req.ProjectName, strings.TrimSpace(req.WorkDir), 0)
	if err != nil {
		return core.FeishuSetupResult{}, err
	}
	if req.CreateOnly && !t.newProject {
		return core.FeishuSetupResult{}, fmt.Errorf("project %q already exists", t.project)
	}
	if t.configured {
		return core.FeishuSetupResult{}, errors.New("project already has a configured bot")
	}
	if t.newProject && req.AgentType != "" {
		t.agent = req.AgentType
	}
	r := registrationFlowResult{AppID: req.AppID, AppSecret: req.AppSecret, OwnerOpenID: req.OwnerOpenID, Platform: req.PlatformType}
	bot := lookup(r.AppID, r.AppSecret, r.Platform)
	r.OwnerOpenID = verifiedRegistrationOwner(r, bot)
	t.appID, t.platform = r.AppID, r.Platform
	saved, err := saveFeishuSetup(t, r, feishuInstallOptions{createOnly: req.CreateOnly, protectExisting: true})
	if err != nil {
		return core.FeishuSetupResult{}, err
	}
	return setupReceipt(t, bot, saved.PairingCode), nil
}

type setupBot struct{ openID, name string }
type setupBotLookup func(string, string, string) setupBot

var setupAppID = regexp.MustCompile(`^cli_[A-Za-z0-9]+$`)

// Keep all credentials, especially the one-time challenge, out of AppLinks.
func setupReceipt(t feishuSetupTarget, bot setupBot, code string) core.FeishuSetupResult {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, bot.name)
	result := core.FeishuSetupResult{BotName: strings.Join(strings.Fields(name), " "), PairingCode: code}
	if setupAppID.MatchString(t.appID) {
		host := "applink.feishu.cn"
		if t.platform == "lark" {
			host = "applink.larksuite.com"
		}
		result.BotURL = "https://" + host + "/client/bot/open?appId=" + t.appID
	}
	return result
}

func webFeishuPairing(project string) (core.FeishuSetupResult, error) {
	var empty core.FeishuSetupResult
	if strings.TrimSpace(project) == "" {
		return empty, errors.New("missing project")
	}
	t, err := planFeishuSetup(config.ConfigPath, project, "", 0)
	if err != nil {
		return empty, err
	}
	if !t.configured || !config.PendingFeishuOwner(t.access) {
		return empty, errors.New("no pending pairing")
	}
	guard, err := lockFeishuSetup()
	if err != nil {
		return empty, err
	}
	defer guard.Release()
	code, err := config.RenewFeishuPairing(t.project, t.appID)
	if err != nil {
		return empty, err
	}
	return setupReceipt(t, setupBot{}, code), nil
}

func printSetupBot(out io.Writer, i *core.I18n, r core.FeishuSetupResult) {
	if r.BotName != "" {
		fmt.Fprintln(out, i.Tf(core.MsgFeishuSetupName, r.BotName))
	}
	if r.BotURL != "" {
		fmt.Fprintln(out, i.Tf(core.MsgFeishuSetupOpen, r.BotURL))
	}
}

func finishFeishuSetup(out io.Writer, t feishuSetupTarget, r core.FeishuSetupResult, start func(string, string) error) error {
	i := core.NewI18n(t.language)
	if t.first {
		if err := start(config.ConfigPath, t.project); err != nil {
			return fmt.Errorf("%s: %w", i.T(core.MsgFeishuSetupSaved), err)
		}
		fmt.Fprintln(out, i.Tf(core.MsgFeishuSetupReady, t.project))
	} else {
		fmt.Fprintln(out, i.T(core.MsgFeishuSetupSaved))
	}
	printSetupBot(out, i, r)
	if r.PairingCode != "" {
		fmt.Fprintln(out, i.Tf(core.MsgFeishuSetupPair, r.PairingCode))
	}
	return nil
}
