package config

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/timmyagentic/codex-on-lark/core"
)

func validUpdateNoticeBinding(binding string) bool {
	if binding == "" {
		return true
	}
	_, err := hex.DecodeString(binding)
	return len(binding) == 64 && err == nil && binding == strings.ToLower(binding)
}

// ReadUpdateNoticeProject returns the exact project snapshot to re-check the
// access policy before applying any administrator, role or notification edit.
func ReadUpdateNoticeProject(path, project string) (*ProjectConfig, error) {
	configMu.Lock()
	defer configMu.Unlock()
	cfg, err := Load(path)
	if err != nil {
		return nil, err
	}
	var selected *ProjectConfig
	for i := range cfg.Projects {
		if cfg.Projects[i].Name != project {
			continue
		}
		if selected != nil {
			return nil, fmt.Errorf("ambiguous update notice project")
		}
		selected = &cfg.Projects[i]
	}
	if selected == nil {
		return nil, errProjectNotInConfig
	}
	return selected, nil
}

// SaveUpdateNoticeBinding rechecks the project, recipients and application on
// disk under the config write lock. Never redirect an old view to another bot.
func SaveUpdateNoticeBinding(project, previous, binding, adminFrom string) error {
	configMu.Lock()
	defer configMu.Unlock()
	if project == "" || !validUpdateNoticeBinding(binding) {
		return fmt.Errorf("invalid update notice binding")
	}
	data, err := os.ReadFile(ConfigPath)
	if err != nil {
		return fmt.Errorf("read update notice config: %w", err)
	}
	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parse update notice config: %w", err)
	}
	index := -1
	for i, p := range cfg.Projects {
		if resolveEnvPlaceholders(p.Name) != project {
			continue
		}
		if index >= 0 || p.UpdateNoticeBinding != previous || strings.TrimSpace(resolveEnvPlaceholders(p.AdminFrom)) != adminFrom {
			return fmt.Errorf("update notice project settings changed")
		}
		index = i
		if binding != "" {
			matches := 0
			for _, platform := range p.Platforms {
				app := strings.TrimSpace(resolveEnvPlaceholders(stringOption(platform.Options["app_id"])))
				if IsSupportedPlatformType(platform.Type) && core.BindingFingerprint(app) == binding {
					matches++
				}
			}
			if matches != 1 {
				return fmt.Errorf("update notice application missing or ambiguous")
			}
		}
	}
	lines, trailing := splitConfigLines(string(data))
	spans := buildRawProjectSpans(lines)
	if index < 0 || len(spans) != len(cfg.Projects) {
		return errProjectNotInConfig
	}
	span := spans[index]
	end := span.start
	for end < span.end && !isAnyTableHeader(lines[end+1]) {
		end++
	}
	lines = upsertTomlStringKey(lines, span.start+1, end, "update_notice_binding", binding)
	updated := joinConfigLines(lines, trailing)
	cfg.Projects[index].UpdateNoticeBinding = binding
	var check Config
	if err := toml.Unmarshal([]byte(updated), &check); err != nil || !reflect.DeepEqual(cfg, check) {
		return fmt.Errorf("could not safely patch update notice binding")
	}
	current, err := os.ReadFile(ConfigPath)
	if err != nil || !bytes.Equal(current, data) {
		return fmt.Errorf("update notice settings changed during save")
	}
	return core.AtomicWriteFile(ConfigPath, []byte(updated), 0600)
}
