package config

import (
	"bytes"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/timmyagentic/codex-on-lark/core"
)

// Revision-aware console writes touch only the editable scalar keys. A full
// Config round trip would remove comments and unrelated extension tables.
func saveSettingsPatch(before []byte, expected *Config, projectIndex int, project ProjectSettingsUpdate, global GlobalSettingsUpdate) error {
	raw := string(before)
	newline := "\n"
	if strings.Contains(raw, "\r\n") {
		newline = "\r\n"
		raw = strings.ReplaceAll(raw, "\r\n", "\n")
	}
	lines := strings.Split(raw, "\n")
	put := func(table, key, value string) error {
		start := 0
		switch table {
		case "projects", "projects.agent.options":
			spans := buildRawProjectSpans(lines)
			if projectIndex < 0 || projectIndex >= len(spans) {
				return core.ErrSettingsChanged
			}
			span := spans[projectIndex]
			start = span.start + 1
			if table == "projects.agent.options" {
				if key == "work_dir" && value == `""` {
					if span.agentOptionsStart < 0 {
						return nil
					}
					for i := span.agentOptionsStart + 1; i <= span.agentOptionsEnd && i < len(lines); i++ {
						if matchTomlStringKey(lines[i], key) {
							lines[i] = extractLineComment(lines[i])
							break
						}
					}
					return nil
				}
				if span.agentOptionsStart < 0 {
					lines = insertLines(lines, span.end+1, []string{"[projects.agent.options]", key + " = " + value})
					return nil
				}
				start = span.agentOptionsStart + 1
			}
		case "":
		default:
			header := "[" + table + "]"
			start = -1
			for i, line := range lines {
				if matchTableHeader(line, header) {
					start = i + 1
					break
				}
			}
			if start < 0 {
				lines = append(lines, header, key+" = "+value, "")
				return nil
			}
		}
		end := start - 1
		for end+1 < len(lines) && !isAnyTableHeader(lines[end+1]) {
			end++
		}
		lines = upsertTomlRawKey(lines, start, end, key, value)
		return nil
	}
	fields := []struct {
		table, key string
		value      any
	}{
		{"", "language", global.Language}, {"", "attachment_send", global.AttachmentSend}, {"", "idle_timeout_mins", global.IdleTimeoutMins},
		{"history", "enabled", global.HistoryEnabled},
		{"log", "level", global.LogLevel}, {"display", "thinking_messages", global.ThinkingMessages}, {"display", "thinking_max_len", global.ThinkingMaxLen},
		{"display", "tool_messages", global.ToolMessages}, {"display", "tool_max_len", global.ToolMaxLen},
		{"stream_preview", "enabled", global.StreamPreviewOn}, {"stream_preview", "interval_ms", global.StreamPreviewIntMs},
		{"rate_limit", "max_messages", global.RateLimitMax}, {"rate_limit", "window_secs", global.RateLimitWindow}, {"queue", "max_depth", global.QueueMaxDepth},
		{"projects", "reply_footer", project.ReplyFooter}, {"projects", "inject_sender", project.InjectSender}, {"projects.agent.options", "work_dir", project.WorkDir},
	}
	for _, field := range fields {
		var rawValue string
		switch v := field.value.(type) {
		case *string:
			if v == nil {
				continue
			}
			rawValue = quoteTomlString(strings.TrimSpace(*v))
		case *int:
			if v == nil {
				continue
			}
			rawValue = strconv.Itoa(*v)
		case *bool:
			if v == nil {
				continue
			}
			rawValue = strconv.FormatBool(*v)
		default:
			return core.ErrSettingsChanged
		}
		if err := put(field.table, field.key, rawValue); err != nil {
			return err
		}
	}
	candidate := []byte(strings.Join(lines, newline))
	var actual Config
	if err := toml.Unmarshal(candidate, &actual); err != nil || !reflect.DeepEqual(&actual, expected) {
		return core.ErrSettingsChanged
	}
	current, err := os.ReadFile(ConfigPath)
	if err != nil {
		return err
	}
	if !bytes.Equal(before, current) {
		return core.ErrSettingsChanged
	}
	return core.AtomicWriteFile(ConfigPath, candidate, 0600)
}
