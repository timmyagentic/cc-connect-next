package config

import (
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/timmyagentic/codex-on-lark/core"
)

// Edit only the affected options, preserving comments, environment references,
// extension fields and other project/platform sections. Resolve spans again
// after insertions because sections are not required to occur in any order.
func patchAccess(data []byte, project, bot int, p ProjectConfig, u core.AccessUpdate) ([]byte, error) {
	raw := string(data)
	newline := "\n"
	if strings.Contains(raw, "\r\n") {
		newline = "\r\n"
		raw = strings.ReplaceAll(raw, "\r\n", "\n")
	}
	lines := strings.Split(raw, "\n")
	spans := buildRawProjectSpans(lines)
	if project >= len(spans) {
		return nil, core.ErrAccessLayout
	}
	span := spans[project]
	if u.Bot != nil {
		if bot < 0 || bot >= len(span.platforms) {
			return nil, core.ErrAccessLayout
		}
		platform := span.platforms[bot]
		if platform.optionsStart < 0 {
			return nil, core.ErrAccessLayout
		}
		for _, field := range []struct {
			key     string
			changed bool
		}{
			{"allow_from", u.Bot.AllowFrom != nil}, {"allow_chat", u.Bot.AllowChat != nil},
		} {
			if !field.changed {
				continue
			}
			value := stringOption(p.Platforms[bot].Options[field.key])
			lines = upsertTomlStringKey(lines, platform.optionsStart+1, platform.optionsEnd, field.key, value)
		}
	}
	if u.Mode != nil {
		span = buildRawProjectSpans(lines)[project]
		if span.agentOptionsStart < 0 {
			lines = insertLines(lines, span.end+1, []string{"[projects.agent.options]", "mode = " + quoteTomlString(*u.Mode)})
		} else {
			lines = upsertTomlStringKey(lines, span.agentOptionsStart+1, span.agentOptionsEnd, "mode", *u.Mode)
		}
	}
	if u.DisabledCommands != nil || u.AdminFrom != nil {
		span = buildRawProjectSpans(lines)[project]
		end := span.start
		for end < span.end && !isAnyTableHeader(lines[end+1]) {
			end++
		}
		if u.AdminFrom != nil {
			lines = upsertTomlStringKey(lines, span.start+1, end, "admin_from", p.AdminFrom)
		}
		if u.DisabledCommands != nil {
			quoted := make([]string, len(p.DisabledCommands))
			for i, command := range p.DisabledCommands {
				quoted[i] = quoteTomlString(command)
			}
			lines = upsertTomlRawKey(lines, span.start+1, end, "disabled_commands", "["+strings.Join(quoted, ", ")+"]")
		}
	}
	if u.Users != nil {
		var err error
		lines, err = patchAccessUsers(lines, buildRawProjectSpans(lines)[project], p.Users)
		if err != nil {
			return nil, err
		}
	}
	result := strings.Join(lines, newline)
	if strings.HasSuffix(raw, "\n") && !strings.HasSuffix(result, newline) {
		result += newline
	}
	return []byte(result), nil
}

// A role policy is a single validated unit. Only its own tables may be
// replaced. Fail closed if the source contains extensions we cannot encode.
func patchAccessUsers(lines []string, span rawProjectSpan, users *UsersConfig) ([]string, error) {
	var kept, old []string
	inside := false
	for _, line := range lines[span.start : span.end+1] {
		t := strings.TrimSpace(line)
		if isAnyTableHeader(line) {
			inside = matchTableHeader(line, "[projects.users]") || strings.HasPrefix(t, "[projects.users.")
		}
		if !inside {
			kept = append(kept, line)
			continue
		}
		old = append(old, line)
		if strings.HasPrefix(t, "#") {
			kept = append(kept, line)
		}
	}
	type policy struct {
		Users *UsersConfig `toml:"users"`
	}
	var section struct {
		Projects policy `toml:"projects"`
	}
	md, err := toml.Decode(strings.Join(old, "\n"), &section)
	if err != nil || len(md.Undecoded()) != 0 {
		return nil, core.ErrAccessLayout
	}
	if users != nil {
		section.Projects.Users = users
		var encoded strings.Builder
		enc := toml.NewEncoder(&encoded)
		enc.Indent = ""
		if err := enc.Encode(section); err != nil {
			return nil, core.ErrAccessLayout
		}
		for _, line := range strings.Split(strings.TrimSuffix(encoded.String(), "\n"), "\n") {
			if line != "[projects]" {
				kept = append(kept, line)
			}
		}
	}
	return append(append(lines[:span.start:span.start], kept...), lines[span.end+1:]...), nil
}
