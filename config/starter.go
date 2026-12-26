package config

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
)

// Starter configuration identity. The first-run template writes exactly these
// values, and the startup preflight recognises them again by the same
// constants, so cc-connect-next never has to guess whether a value merely
// looks unfinished.
const (
	StarterProjectName = "my-project"
	StarterAgentType   = "codex"

	PlaceholderWorkDir         = "/path/to/your/project"
	PlaceholderFeishuAppID     = "your-feishu-app-id"
	PlaceholderFeishuAppSecret = "your-feishu-app-secret"
)

// starterPlaceholderFixes maps every value the template asks the user to
// replace to the next step that replaces it.
var starterPlaceholderFixes = map[string]string{
	PlaceholderWorkDir:         "run `cc-connect-next feishu setup` from the project directory",
	PlaceholderFeishuAppID:     "run `cc-connect-next feishu setup` to create the app and write both credentials, or paste the App ID from https://open.feishu.cn",
	PlaceholderFeishuAppSecret: "run `cc-connect-next feishu setup` to create the app and write both credentials, or paste the App Secret from https://open.feishu.cn",
}

// IsUnusedFeishuStarter recognizes our own untouched, unbound templates.
// An older generated file opted into unrestricted execution and reply-all.
// Neither value is safe to activate when resuming an abandoned first run.
// Never treat explicitly edited options as replaceable defaults.
func IsUnusedFeishuStarter(raw string) bool {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.Contains(raw, PlaceholderFeishuAppID) || !strings.Contains(raw, PlaceholderFeishuAppSecret) {
		return false
	}
	if raw == StarterConfigTOML() {
		return true
	}
	const v037 = "5c0da0d8d2ca9e402d88cd9f8e41683487ad94828da0210947689f7077e76f35"
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) == v037
}

// StarterConfigTOML and new projects created by the CLI and Web share one
// template. The pending identity never matches a real Feishu sender.
func StarterConfigTOML() string {
	return `# Run cc-connect-next feishu setup from your project directory.
# In groups, any member can mention the bot to start a task with recent context.

[queue]
busy_message_mode = "steer"

` + starterProjectTOML(StarterProjectName, PlaceholderWorkDir, "feishu", true)
}

func starterProjectTOML(name, dir, platform string, recommended bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, `[[projects]]
name = %s

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = %s
mode = "suggest"
backend = "app_server"
app_server_url = "stdio"
`, quoteTomlString(name), quoteTomlString(dir))

	var settings []RecommendedFeishuSetting
	if recommended {
		settings = RecommendedFeishuProfile(StarterAgentType)
		writeStarterProfileTable(&b, settings, feishuProfileTableDisplay)
		writeStarterProfileTable(&b, settings, feishuProfileTableReferences)
	}
	fmt.Fprintf(&b, `
[[projects.platforms]]
type = %s

[projects.platforms.options]
app_id = %s
app_secret = %s
`, quoteTomlString(platform), quoteTomlString(PlaceholderFeishuAppID), quoteTomlString(PlaceholderFeishuAppSecret))
	b.WriteString(strings.Join(starterPlatformSettings(!recommended), "\n") + "\n")
	return b.String()
}

func starterPlatformSettings(skipProfile bool) []string {
	lines := []string{`allow_from = "pair"`, `allow_chat = "mentions"`, "group_context = true"}
	if !skipProfile {
		for _, s := range RecommendedFeishuProfile(StarterAgentType) {
			if s.Table == feishuProfileTablePlatform {
				lines = append(lines, s.Key+" = "+s.Value)
			}
		}
	}
	return lines
}

// writeStarterProfileTable writes one profile table, header included.
func writeStarterProfileTable(b *strings.Builder, settings []RecommendedFeishuSetting, table string) {
	header := ""
	for _, s := range settings {
		if s.Table == table {
			header = s.TableHeader()
			break
		}
	}
	if header == "" {
		return
	}
	b.WriteString("\n")
	b.WriteString(header + "\n")
	writeStarterProfileSettings(b, settings, table)
}

// writeStarterProfileSettings writes the key/value lines of one profile table
// into an already-open table.
func writeStarterProfileSettings(b *strings.Builder, settings []RecommendedFeishuSetting, table string) {
	for _, s := range settings {
		if s.Table != table {
			continue
		}
		b.WriteString(s.Key + " = " + s.Value + "\n")
	}
}

// StarterPlaceholder is one configuration value that cc-connect-next generated
// for the user to replace and that is still unreplaced.
type StarterPlaceholder struct {
	Project string
	Table   string
	Key     string
	Value   string
	Fix     string
}

// Location returns the TOML path of the placeholder, e.g.
// "projects.platforms.options.app_id".
func (p StarterPlaceholder) Location() string {
	return p.Table + "." + p.Key
}

// String renders one finding as a single operator-facing line.
func (p StarterPlaceholder) String() string {
	return fmt.Sprintf("[%s] %s = %q", p.Project, p.Location(), p.Value)
}

// FindStarterPlaceholders reports every value still set to something the
// first-run template wrote for the user to replace.
//
// Only exact matches of self-generated placeholders are reported. A value that
// merely looks like an example belongs to the user, and startup never second
// guesses it. Findings come back in configuration order so the same config
// always produces the same message.
func FindStarterPlaceholders(cfg *Config) []StarterPlaceholder {
	if cfg == nil {
		return nil
	}
	var found []StarterPlaceholder
	for _, proj := range cfg.Projects {
		found = append(found, findStarterPlaceholdersIn(proj.Name, "projects.agent.options", proj.Agent.Options)...)
		for _, platform := range proj.Platforms {
			found = append(found, findStarterPlaceholdersIn(proj.Name, "projects.platforms.options", platform.Options)...)
		}
	}
	return found
}

func findStarterPlaceholdersIn(project, table string, options map[string]any) []StarterPlaceholder {
	if len(options) == 0 {
		return nil
	}
	keys := make([]string, 0, len(options))
	for k := range options {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var found []StarterPlaceholder
	for _, key := range keys {
		value, ok := options[key].(string)
		if !ok {
			continue
		}
		fix, isPlaceholder := starterPlaceholderFixes[value]
		if !isPlaceholder {
			continue
		}
		found = append(found, StarterPlaceholder{
			Project: project,
			Table:   table,
			Key:     key,
			Value:   value,
			Fix:     fix,
		})
	}
	return found
}

// ExpandUserPath resolves the "~/" shorthand the same way configuration
// loading does, for callers that need to check a configured path before the
// component that consumes it exists.
func ExpandUserPath(path string) string {
	return expandUserPath(path)
}
