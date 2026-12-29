package config

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// Starter configuration identity. The first-run template writes exactly these
// values, and the startup preflight recognises them again by the same
// constants, so codex-on-lark never has to guess whether a value merely
// looks unfinished.
const (
	StarterProjectName = "my-project"
	StarterAgentType   = "codex"

	PlaceholderWorkDir         = "/path/to/your/project"
	PlaceholderFeishuAppID     = "your-feishu-app-id"
	PlaceholderFeishuAppSecret = "your-feishu-app-secret"
	// PlaceholderFeishuAllowFrom is a fail-closed sentinel written when setup
	// cannot verify a human owner open_id. It never matches a real Feishu user
	// in core.AllowList, and is intentionally omitted from starterPlaceholderFixes
	// so adding an unbound bot does not prevent already-configured projects from
	// starting.
	PlaceholderFeishuAllowFrom = "your-feishu-open-id"
)

// starterPlaceholderFixes maps every value the template asks the user to
// replace to the next step that replaces it.
var starterPlaceholderFixes = map[string]string{
	PlaceholderWorkDir:         "set it to the absolute path of the project the agent should work in",
	PlaceholderFeishuAppID:     "run `codex-on-lark feishu setup` to create the app and write both credentials, or paste the App ID from https://open.feishu.cn",
	PlaceholderFeishuAppSecret: "run `codex-on-lark feishu setup` to create the app and write both credentials, or paste the App Secret from https://open.feishu.cn",
}

var feishuOwnerIDPattern = regexp.MustCompile(`^ou_[A-Za-z0-9_-]+$`)

// IsFeishuOwner reports whether id is a valid single Feishu/Lark user open_id.
func IsFeishuOwner(id string) bool {
	return feishuOwnerIDPattern.MatchString(strings.TrimSpace(id))
}

// IsUnusedFeishuStarter reports whether raw is an untouched StarterConfigTOML
// file so first-use setup can replace it cleanly without leaving a stray
// placeholder project behind.
func IsUnusedFeishuStarter(raw string) bool {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.Contains(raw, PlaceholderFeishuAppSecret) {
		return false
	}
	// Recognize only the exact unedited template shipped in v0.3.7.
	const v037 = "5c0da0d8d2ca9e402d88cd9f8e41683487ad94828da0210947689f7077e76f35"
	return raw == StarterConfigTOML() || raw == strings.Replace(StarterConfigTOML(), "codex-on-lark", "cc-connect-next", 1) || fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) == v037
}

// StarterConfigTOML renders the configuration written on first run.
//
// The CLI and Web setup use the same project block with real credentials.
func StarterConfigTOML() string {
	return `# Run codex-on-lark feishu setup from your project directory.
[log]
level = "info"

[queue]
busy_message_mode = "steer"

` + codexFeishuProjectTOML(StarterProjectName, PlaceholderWorkDir, "feishu", false, toml.MetaData{}) + `app_id = "` + PlaceholderFeishuAppID + `"
app_secret = "` + PlaceholderFeishuAppSecret + `"
# allow_from = "ou_your_feishu_open_id"
# allow_chat = "oc_your_group_chat_id"
`
}

// Only new projects get Full Access. Omitted options in existing configs keep
// their runtime fallbacks. Leave inherited display preferences in effect.
func codexFeishuProjectTOML(name, dir, platform string, skipProfile bool, global toml.MetaData) string {
	var b strings.Builder
	fmt.Fprintf(&b, `[[projects]]
name = %s

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = %s
mode = "yolo"
backend = "app_server"
app_server_url = "stdio"
`, quoteTomlString(name), quoteTomlString(dir))

	var settings []RecommendedFeishuSetting
	if !skipProfile {
		settings = slices.DeleteFunc(RecommendedFeishuProfile(StarterAgentType), func(s RecommendedFeishuSetting) bool {
			return s.Table == feishuProfileTableDisplay && global.IsDefined("display", s.Key)
		})
		writeStarterProfileTable(&b, settings, feishuProfileTableDisplay)
		writeStarterProfileTable(&b, settings, feishuProfileTableReferences)
	}
	fmt.Fprintf(&b, `
[[projects.platforms]]
type = %s

[projects.platforms.options]
`, quoteTomlString(platform))
	writeStarterProfileSettings(&b, settings, feishuProfileTablePlatform)
	return b.String()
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

// StarterPlaceholder is one configuration value that codex-on-lark generated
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
