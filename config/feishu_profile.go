package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// Profile table names. They match the TOML table a setting is written into,
// relative to the project being configured.
const (
	feishuProfileTableDisplay    = "display"
	feishuProfileTableReferences = "references"
	feishuProfileTablePlatform   = "platform"
)

// RecommendedFeishuSetting is one key of the recommended Feishu profile.
//
// Value is already TOML-encoded so the profile has exactly one spelling: the
// one written to the file, the one printed in the setup prompt, and the one
// asserted in tests.
type RecommendedFeishuSetting struct {
	Table string
	Key   string
	Value string
	Why   string
}

// TableHeader returns the TOML header a setting belongs under.
func (s RecommendedFeishuSetting) TableHeader() string {
	switch s.Table {
	case feishuProfileTableDisplay:
		return "[projects.display]"
	case feishuProfileTableReferences:
		return "[projects.references]"
	default:
		return "[projects.platforms.options]"
	}
}

// RecommendedFeishuProfile returns the Feishu deployment this project
// recommends, as the settings that produce it.
//
// It is the shape this project is actually operated with day to day rather than
// a theoretical ideal: a quoted answer card that carries the final answer plus
// a compact status footer, file references rendered so they can be clicked,
// topic-scoped sessions/workspaces, and group replies that require a mention.
//
// Most of these already match the built-in defaults. The profile still spells
// them out: a recommendation the user accepted should keep producing the same
// chat surface when a future release changes what an unset key means.
//
// agentType selects the reference normalizer. Reference syntax is agent
// specific, so an agent whose syntax the renderer does not know falls back to
// "all" rather than emitting a value that fails validation.
func RecommendedFeishuProfile(agentType string) []RecommendedFeishuSetting {
	normalizeAgent := strings.ToLower(strings.TrimSpace(agentType))
	if _, ok := supportedReferenceAgents[normalizeAgent]; !ok || normalizeAgent == "" || normalizeAgent == "all" {
		normalizeAgent = "all"
	}

	settings := []RecommendedFeishuSetting{
		{feishuProfileTableDisplay, "card_mode", `"rich"`,
			"Feishu Card 2.0 answer card: one quoted card per turn, counts only, never reasoning text"},
		{feishuProfileTableDisplay, "thinking_messages", "false",
			"keep reasoning out of the chat"},
		{feishuProfileTableDisplay, "tool_messages", "false",
			"keep tool calls and their arguments out of the chat"},
		{feishuProfileTableDisplay, "show_context_indicator", "false",
			"deprecated no-op, kept for config compatibility"},
		{feishuProfileTableDisplay, "reply_footer", "true",
			"show the compact model, effort, and elapsed-time footer"},
		{feishuProfileTableDisplay, "hide_agent_footer", "true",
			"strip the equivalent model/token/context lines the agent emits itself"},

		{feishuProfileTableReferences, "normalize_agents", `["` + normalizeAgent + `"]`,
			"rewrite this agent's file references into a consistent form"},
		{feishuProfileTableReferences, "render_platforms", `["feishu"]`,
			"render those references only where Feishu can display them"},
		{feishuProfileTableReferences, "display_path", `"smart"`,
			"shorten long paths while keeping them unambiguous"},
		{feishuProfileTableReferences, "marker_style", `"emoji"`,
			"mark references so they stand out from prose"},
		{feishuProfileTableReferences, "enclosure_style", `"code"`,
			"wrap references in code style so they can be copied cleanly"},

		{feishuProfileTablePlatform, "enable_feishu_card", "true",
			"use the interactive card client instead of plain messages"},
		{feishuProfileTablePlatform, "reply_to_trigger", "true",
			"reply in a quote of the message that triggered the turn"},
		{feishuProfileTablePlatform, "share_session_in_channel", "true",
			"share ordinary group conversations across users while keeping real topics separate"},
		{feishuProfileTablePlatform, "thread_isolation", `"topics_only"`,
			"isolate real Feishu topics while keeping ordinary group messages in the main chat"},
		{feishuProfileTablePlatform, "done_emoji", `"Done"`,
			"react when a turn finishes so the chat pushes a notification"},
		{feishuProfileTablePlatform, "group_reply_all", "false",
			"wait for a mention before answering a group"},
	}
	if normalizeAgent == StarterAgentType {
		settings = append(settings, RecommendedFeishuSetting{feishuProfileTablePlatform, "group_context", "true", "include recent messages from the same group or topic"})
	}
	return settings
}

// RecommendedFeishuProfileFor returns the profile that would be written for a
// project, resolving the reference normalizer from that project's agent.
//
// It is what the setup command previews before asking, so the preview and the
// write cannot disagree. A config that cannot be read yields the agent-agnostic
// profile rather than an error: the preview is guidance, not a gate.
func RecommendedFeishuProfileFor(projectName string) []RecommendedFeishuSetting {
	agentType := ""
	if ConfigPath != "" {
		if data, err := os.ReadFile(ConfigPath); err == nil {
			cfg := &Config{}
			if err := toml.Unmarshal(data, cfg); err == nil {
				for i := range cfg.Projects {
					if cfg.Projects[i].Name == projectName {
						agentType = cfg.Projects[i].Agent.Type
						break
					}
				}
			}
		}
	}
	return RecommendedFeishuProfile(agentType)
}

// RecommendedFeishuProfileOptions selects what ApplyRecommendedFeishuProfile
// writes into.
type RecommendedFeishuProfileOptions struct {
	ProjectName string
	// PlatformIndex is 1-based among the project's feishu/lark platforms;
	// 0 means the first one, matching the credential writer.
	PlatformIndex int
}

// RecommendedFeishuProfileResult reports what was written.
type RecommendedFeishuProfileResult struct {
	ProjectName  string
	PlatformType string
	Applied      int
}

// ApplyRecommendedFeishuProfile writes the recommended profile into a project's
// display, references, and Feishu platform tables.
//
// It edits the file surgically, so comments, key order, and unrelated settings
// survive, and it is idempotent: applying it twice produces the same bytes.
// Credentials are never touched.
func ApplyRecommendedFeishuProfile(opts RecommendedFeishuProfileOptions) (*RecommendedFeishuProfileResult, error) {
	configMu.Lock()
	defer configMu.Unlock()

	if ConfigPath == "" {
		return nil, fmt.Errorf("config path not set")
	}
	projectName := strings.TrimSpace(opts.ProjectName)
	if projectName == "" {
		return nil, fmt.Errorf("project name is required")
	}
	if opts.PlatformIndex < 0 {
		return nil, fmt.Errorf("platform index must be >= 0")
	}

	data, err := os.ReadFile(ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	// Decode the editable tables as maps to distinguish absent keys from
	// explicit false, empty strings and empty lists.
	cfg := &struct {
		Display  map[string]any
		Projects []struct {
			Name                string
			Agent               AgentConfig
			Platforms           []PlatformConfig
			Display, References map[string]any
		}
	}{}
	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	projectIdx := -1
	for i := range cfg.Projects {
		if cfg.Projects[i].Name == projectName {
			projectIdx = i
			break
		}
	}
	if projectIdx < 0 {
		return nil, fmt.Errorf("project %q not found", projectName)
	}
	proj := &cfg.Projects[projectIdx]

	candidates := make([]int, 0, len(proj.Platforms))
	for i := range proj.Platforms {
		switch strings.ToLower(strings.TrimSpace(proj.Platforms[i].Type)) {
		case "feishu", "lark":
			candidates = append(candidates, i)
		}
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("project %q has no feishu/lark platform", projectName)
	}
	targetPos := 0
	if opts.PlatformIndex > 0 {
		targetPos = opts.PlatformIndex - 1
	}
	if targetPos >= len(candidates) {
		return nil, fmt.Errorf("platform index %d out of range: project %q has %d feishu/lark platform(s)",
			opts.PlatformIndex, projectName, len(candidates))
	}
	platformIdx := candidates[targetPos]

	existing := map[string]map[string]any{
		feishuProfileTableDisplay:    proj.Display,
		feishuProfileTableReferences: proj.References,
		feishuProfileTablePlatform:   proj.Platforms[platformIdx].Options,
	}
	applied := 0
	lines, hadTrailing := splitConfigLines(string(data))
	for _, setting := range RecommendedFeishuProfile(proj.Agent.Type) {
		if _, ok := existing[setting.Table][setting.Key]; ok {
			continue
		}
		if setting.Table == feishuProfileTableDisplay && cfg.Display[setting.Key] != nil {
			continue
		}
		applied++
		lines, err = applyRecommendedFeishuSetting(lines, projectIdx, platformIdx, setting)
		if err != nil {
			return nil, err
		}
	}
	if applied > 0 {
		if err := writeRawConfig(joinConfigLines(lines, hadTrailing)); err != nil {
			return nil, err
		}
	}

	return &RecommendedFeishuProfileResult{
		ProjectName:  projectName,
		PlatformType: strings.ToLower(strings.TrimSpace(proj.Platforms[platformIdx].Type)),
		Applied:      applied,
	}, nil
}

func applyRecommendedFeishuSetting(lines []string, projectIdx, platformIdx int, setting RecommendedFeishuSetting) ([]string, error) {
	spans := buildRawProjectSpans(lines)
	if projectIdx >= len(spans) {
		return nil, fmt.Errorf("project located in parsed config but not raw file")
	}

	switch setting.Table {
	case feishuProfileTableDisplay:
		if spans[projectIdx].displayStart < 0 {
			lines = insertProjectSubTable(lines, spans[projectIdx], "[projects.display]")
			spans = buildRawProjectSpans(lines)
		}
		span := spans[projectIdx]
		return upsertTomlRawKey(lines, span.displayStart+1, span.displayEnd, setting.Key, setting.Value), nil

	case feishuProfileTableReferences:
		if spans[projectIdx].referencesStart < 0 {
			lines = insertProjectSubTable(lines, spans[projectIdx], "[projects.references]")
			spans = buildRawProjectSpans(lines)
		}
		span := spans[projectIdx]
		return upsertTomlRawKey(lines, span.referencesStart+1, span.referencesEnd, setting.Key, setting.Value), nil

	default:
		if platformIdx >= len(spans[projectIdx].platforms) {
			return nil, fmt.Errorf("feishu/lark platform located in parsed config but not raw file")
		}
		if spans[projectIdx].platforms[platformIdx].optionsStart < 0 {
			platform := spans[projectIdx].platforms[platformIdx]
			insertAt := platform.end + 1
			block := make([]string, 0, 3)
			if insertAt > 0 && strings.TrimSpace(lines[insertAt-1]) != "" {
				block = append(block, "")
			}
			block = append(block, "[projects.platforms.options]")
			lines = insertLines(lines, insertAt, block)
			spans = buildRawProjectSpans(lines)
		}
		platform := spans[projectIdx].platforms[platformIdx]
		return upsertTomlRawKey(lines, platform.optionsStart+1, platform.optionsEnd, setting.Key, setting.Value), nil
	}
}

// insertProjectSubTable adds a table header inside a [[projects]] block so it
// belongs to that project and not to a later one.
//
// It lands before the project's first sub-table, but after the profile tables
// themselves, so creating display and then references leaves them in that order
// instead of stacking each new table on top of the previous one.
func insertProjectSubTable(lines []string, span rawProjectSpan, header string) []string {
	insertAt := span.end + 1
	for ln := span.start + 1; ln <= span.end && ln < len(lines); ln++ {
		if isAnyTableHeader(lines[ln]) {
			if matchTableHeader(lines[ln], "[projects.display]") || matchTableHeader(lines[ln], "[projects.references]") {
				continue
			}
			insertAt = ln
			break
		}
		insertAt = ln + 1
	}
	block := []string{header}
	if insertAt > 0 && insertAt <= len(lines) && strings.TrimSpace(lines[insertAt-1]) != "" {
		block = append([]string{""}, block...)
	}
	return insertLines(lines, insertAt, block)
}

func validLarkCLIProfile(profile string) bool {
	return strings.TrimSpace(profile) != "" && !strings.ContainsAny(profile, "\r\n\x00") && !strings.Contains(profile, "${")
}

// FeishuToolProfileForApp resolves the configured lark-cli profile for one
// exact Feishu/Lark bot app_id in this project, supporting multi-bot projects
// and projects with custom Agent env or system prompts.
func (p ProjectConfig) FeishuToolProfileForApp(appID string) string {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return ""
	}
	for _, plat := range p.Platforms {
		if plat.Type != "feishu" && plat.Type != "lark" {
			continue
		}
		if strings.TrimSpace(stringOption(plat.Options["app_id"])) != appID {
			continue
		}
		if profile := strings.TrimSpace(stringOption(plat.Options["lark_cli_profile"])); validLarkCLIProfile(profile) {
			return profile
		}
	}
	if strings.TrimSpace(p.LarkCLIAppID) == appID && validLarkCLIProfile(p.LarkCLIProfile) {
		return strings.TrimSpace(p.LarkCLIProfile)
	}
	return ""
}

// FeishuToolProfile also checks the active binding at startup, covering
// manual config edits and a delayed profile write from an older setup.
func (p ProjectConfig) FeishuToolProfile() string {
	if p.Agent.Type != StarterAgentType || len(p.Platforms) != 1 || firstFeishuPlatformIndex(p.Platforms) != 0 ||
		p.Agent.Options["env"] != nil || p.Agent.Options["append_system_prompt"] != nil {
		return ""
	}
	appID := strings.TrimSpace(stringOption(p.Platforms[0].Options["app_id"]))
	if appID == "" {
		return ""
	}
	if profile := strings.TrimSpace(stringOption(p.Platforms[0].Options["lark_cli_profile"])); validLarkCLIProfile(profile) {
		return profile
	}
	if p.LarkCLIAppID == appID && validLarkCLIProfile(p.LarkCLIProfile) {
		return p.LarkCLIProfile
	}
	return ""
}

// SaveFeishuPlatformToolProfile scopes a verified CLI profile to the exact
// Feishu/Lark platform slot matching (project, platformIndex, appID) in the
// active package ConfigPath.
func SaveFeishuPlatformToolProfile(project string, platformIndex int, appID, profile string) error {
	return SaveFeishuPlatformToolProfileIn(ConfigPath, project, platformIndex, appID, profile)
}

// SaveFeishuPlatformToolProfileIn scopes a verified CLI profile to the exact
// Feishu/Lark platform slot matching (project, platformIndex, appID) in the
// explicitly specified configPath. Works for both single-bot and multi-bot
// projects, and never alters custom Agent env or system prompt settings.
func SaveFeishuPlatformToolProfileIn(configPath, project string, platformIndex int, appID, profile string) error {
	configMu.Lock()
	defer configMu.Unlock()
	configPath = strings.TrimSpace(configPath)
	appID = strings.TrimSpace(appID)
	profile = strings.TrimSpace(profile)
	if configPath == "" {
		return fmt.Errorf("config path not set")
	}
	if appID == "" || !validLarkCLIProfile(profile) {
		return fmt.Errorf("invalid lark-cli binding")
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return err
	}
	lines, trailing := splitConfigLines(string(data))
	spans := buildRawProjectSpans(lines)

	for i, p := range cfg.Projects {
		if p.Name != project || i >= len(spans) {
			continue
		}
		targetFamilyIdx := platformIndex
		if targetFamilyIdx <= 0 {
			targetFamilyIdx = 1
		}
		familyCount := 0
		matchedAbs := -1
		for absIdx, plat := range p.Platforms {
			if plat.Type != "feishu" && plat.Type != "lark" {
				continue
			}
			familyCount++
			if familyCount == targetFamilyIdx && strings.TrimSpace(stringOption(plat.Options["app_id"])) == appID {
				matchedAbs = absIdx
				break
			}
		}
		if matchedAbs < 0 || matchedAbs >= len(spans[i].platforms) {
			break
		}
		platSpan := spans[i].platforms[matchedAbs]
		if platSpan.optionsStart < 0 {
			insertAt := platSpan.end + 1
			block := make([]string, 0, 3)
			if insertAt > 0 && strings.TrimSpace(lines[insertAt-1]) != "" {
				block = append(block, "")
			}
			block = append(block, "[projects.platforms.options]")
			lines = insertLines(lines, insertAt, block)
			spans = buildRawProjectSpans(lines)
			platSpan = spans[i].platforms[matchedAbs]
		}
		lines = upsertTomlStringKey(lines, platSpan.optionsStart+1, platSpan.optionsEnd, "lark_cli_profile", profile)
		return writeRawConfigTo(configPath, joinConfigLines(lines, trailing))
	}
	return fmt.Errorf("project %q binding changed during lark-cli setup", project)
}

// SaveFeishuToolProfile scopes a verified CLI profile to one newly created
// project. Recheck the binding after the external installer has returned.
func SaveFeishuToolProfile(project, appID, profile string) error {
	configMu.Lock()
	defer configMu.Unlock()
	if strings.TrimSpace(appID) == "" || !validLarkCLIProfile(profile) {
		return fmt.Errorf("invalid lark-cli binding")
	}
	data, err := os.ReadFile(ConfigPath)
	if err != nil {
		return err
	}
	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return err
	}
	for i, p := range cfg.Projects {
		if p.Name != project {
			continue
		}
		if p.LarkCLIAppID != "" || p.LarkCLIProfile != "" {
			break
		}
		p.LarkCLIAppID, p.LarkCLIProfile = appID, profile
		if p.FeishuToolProfile() == "" {
			break
		}
		lines, trailing := splitConfigLines(string(data))
		spans := buildRawProjectSpans(lines)
		if i >= len(spans) {
			break
		}
		lines = insertLines(lines, spans[i].start+1, []string{
			"lark_cli_app_id = " + quoteTomlString(appID),
			"lark_cli_profile = " + quoteTomlString(profile),
		})
		return writeRawConfig(joinConfigLines(lines, trailing))
	}
	return fmt.Errorf("project %q changed during lark-cli setup", project)
}
