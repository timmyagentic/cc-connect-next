package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/identity"
	"github.com/timmyagentic/codex-on-lark/internal/larkcli"
	"github.com/timmyagentic/codex-on-lark/internal/macpermissions"
	"github.com/timmyagentic/codex-on-lark/platform/feishu"
)

func configureManagementBots(mgmtSrv *core.ManagementServer) {
	path := config.ConfigPath
	mgmtSrv.SetManagementBots(func() ([]core.ManagementBot, core.ManagementBotDiagnostics, error) {
		return readManagementBots(path, larkcli.RealProcess{})
	}, presentManagementBot)
}

func readManagementBots(path string, proc larkcli.Process) ([]core.ManagementBot, core.ManagementBotDiagnostics, error) {
	projects, err := config.ReadManagementBotProjects(path)
	if err != nil {
		return nil, nil, err
	}
	home, err := os.UserHomeDir()
	defaultConfig := err == nil && filepath.Clean(path) == filepath.Join(identity.Home(home), "config.toml")
	names := make(map[string]int)
	for _, project := range projects {
		names[project.Name]++
	}
	var bots []core.ManagementBot
	for _, project := range projects {
		dir, _ := project.Agent.Options["work_dir"].(string)
		if project.Mode == "multi-workspace" {
			dir = project.BaseDir
		}
		if dir == "" {
			dir = "."
		}
		slot := 0
		for _, platform := range project.Platforms {
			if !config.IsSupportedPlatformType(platform.Type) {
				continue
			}
			slot++
			appID, _ := platform.Options["app_id"].(string)
			if appID == config.PlaceholderFeishuAppID || strings.TrimSpace(appID) == "" {
				appID = ""
			}
			bot := core.ManagementBot{
				Project: project.Name, Platform: platform.Type, AppID: appID,
				WorkDir: config.ExpandUserPath(dir), ManagementBotPolicy: feishu.ConfiguredBotPolicy(platform.Options),
			}
			if names[project.Name] == 1 && project.Name != "" && appID != "" {
				bot.PlatformIndex, bot.DefaultConfig = slot, defaultConfig
				bot.ToolsBindingKey = managementProfileKey(project.FeishuToolProfileForApp(appID))
			}
			bots = append(bots, bot)
		}
	}
	check := func(ctx context.Context, bot core.ManagementBot, agent core.Agent, tools core.PlatformToolRuntime) []core.ManagementBotCheck {
		var project *config.ProjectConfig
		if bot.Configured && names[bot.Project] == 1 {
			for i := range projects {
				if projects[i].Name == bot.Project {
					project = &projects[i]
					break
				}
			}
		}
		checks := managementAgentChecks(ctx, agent, project)
		checks = append(checks, managementDirectoryCheck(bot.WorkDir))
		checks = append(checks, managementMacChecks(runtime.GOOS, macpermissions.Status)...)
		rt, _ := tools.(*projectLarkCLIRuntime)
		if rt == nil && !bot.Loaded && project != nil {
			rt = newProjectLarkCLIRuntime(*project, proc)
		}
		return append(checks, managementToolChecks(ctx, bot, rt, proc)...)
	}
	return bots, check, nil
}

var publicBotID = regexp.MustCompile(`^cli_[A-Za-z0-9_-]{1,128}$`)
var publicBotChatID = regexp.MustCompile(`^oc_[A-Za-z0-9_-]+$`)

func presentManagementBot(bot *core.ManagementBot) {
	if !publicBotID.MatchString(bot.AppID) {
		bot.AppID, bot.PlatformIndex, bot.DefaultConfig = "", 0, false
	}
	bot.Name = sanitizeBotName(bot.Name)
	if bot.Name == "" {
		bot.Name = bot.Project
		if bot.AppID != "" {
			bot.Name += " · " + bot.AppID
		}
	}
	if policy := bot.ManagementBotPolicy; policy != nil {
		policy.AllowFrom = managementScope(policy.AllowFrom, config.IsFeishuOwner)
		policy.AllowChat = managementScope(policy.AllowChat, publicBotChatID.MatchString)
		if bot.State != "unknown" && policy.AllowFrom != "closed" && !policy.GroupOnly && config.IsSupportedPlatformType(bot.Platform) {
			bot.OpenURL = botAppLink(bot.AppID, bot.Platform)
		}
	}
}

func managementScope(value string, valid func(string) bool) string {
	switch value {
	case "", "*":
		return "*"
	case config.PlaceholderFeishuAllowFrom:
		return "closed"
	}
	for _, item := range strings.Split(value, ",") {
		if !valid(strings.TrimSpace(item)) {
			return "restricted"
		}
	}
	return value
}

func managementAgentChecks(ctx context.Context, agent core.Agent, project *config.ProjectConfig) []core.ManagementBotCheck {
	if agent == nil && project != nil && config.IsSupportedAgentType(project.Agent.Type) {
		// An inactive project may specify a provider that would write an auth
		// profile during session startup. A personal login cannot certify it.
		if provider, _ := project.Agent.Options["provider"].(string); provider != "" {
			return unknownManagementAgentChecks()
		}
		// Match doctor's factory without wiring providers, starting sessions,
		// refreshing models or touching any profile or authentication files.
		var err error
		agent, err = core.CreateAgent(project.Agent.Type, project.Agent.Options)
		if err != nil {
			return []core.ManagementBotCheck{
				{ID: "codex_runtime", State: "error", Detail: "runtime_unavailable", Remediation: "check_runtime"},
				{ID: "codex_login", State: "skipped"},
			}
		}
		defer func() { _ = agent.Stop() }()
	}
	if checker, ok := agent.(interface {
		ManagementBotChecks(context.Context) []core.ManagementBotCheck
	}); ok {
		return checker.ManagementBotChecks(ctx)
	}
	return unknownManagementAgentChecks()
}

func unknownManagementAgentChecks() []core.ManagementBotCheck {
	return []core.ManagementBotCheck{
		{ID: "codex_runtime", State: "unknown", Detail: "unsupported", Remediation: "check_runtime"},
		{ID: "codex_login", State: "unknown", Detail: "unsupported", Remediation: "check_login"},
	}
}

func managementDirectoryCheck(dir string) core.ManagementBotCheck {
	check := core.ManagementBotCheck{ID: "work_dir", State: "error", Detail: "directory_unavailable", Remediation: "check_directory"}
	if dir == "" || dir == config.PlaceholderWorkDir {
		check.State, check.Detail = "unknown", "not_configured"
		return check
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return check
	}
	f, err := os.Open(dir)
	if err != nil {
		return check
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Readdirnames(1); err != nil && err != io.EOF {
		return check
	}
	return core.ManagementBotCheck{ID: "work_dir", State: "ok"}
}

func managementMacChecks(goos string, status func() (bool, bool, bool)) []core.ManagementBotCheck {
	access, screen, measured := false, false, false
	if goos == "darwin" {
		access, screen, measured = status()
	}
	check := func(id string, granted bool) core.ManagementBotCheck {
		switch {
		case goos != "darwin":
			return core.ManagementBotCheck{ID: id, State: "skipped", Detail: "not_macos"}
		case !measured:
			return core.ManagementBotCheck{ID: id, State: "unknown", Detail: "not_probed", Remediation: "check_permissions"}
		case !granted:
			return core.ManagementBotCheck{ID: id, State: "warning", Detail: "not_granted", Remediation: "check_permissions"}
		default:
			return core.ManagementBotCheck{ID: id, State: "ok"}
		}
	}
	return []core.ManagementBotCheck{check("mac_accessibility", access), check("mac_screen_recording", screen)}
}
