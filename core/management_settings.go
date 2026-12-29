package core

import (
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net/http"
	"sort"
)

// These are management API keys, not arbitrary TOML paths. Never treat omitted
// values (or a failed GET) as a request to restore defaults.
func settingsApply(updates map[string]any) (map[string][]string, bool) {
	out := map[string][]string{"live": {}, "reload": {}, "restart": {}}
	// History retains private job definitions. Do not accept this change as
	// part of an unrelated settings form or without deliberate consent.
	if _, present := updates["history_enabled"]; present {
		_, valid := updates["history_enabled"].(bool)
		if !valid || updates["confirm_history"] != true || len(updates) != 3 || updates["revision"] == nil {
			return nil, false
		}
	}
	changed := 0
	for k, v := range updates {
		mode := "restart"
		switch k {
		case "confirm_history":
			if _, ok := updates["history_enabled"]; !ok {
				return nil, false
			}
			continue
		case "history_enabled":
			// validated above; applied on service restart
		case "revision":
			if rev, ok := v.(string); !ok || rev == "" {
				return nil, false
			}
			continue
		case "language":
			switch v {
			case "zh", "en", "zh-TW", "ja", "es", "auto":
			default:
				return nil, false
			}
		case "attachment_send":
			if v != "on" && v != "off" && v != "" {
				return nil, false
			}
			mode = "reload"
		case "log_level":
			switch v {
			case "debug", "info", "warn", "error":
			default:
				return nil, false
			}
		case "thinking_messages", "tool_messages", "stream_preview_enabled":
			if _, ok := v.(bool); !ok {
				return nil, false
			}
			if k != "stream_preview_enabled" {
				mode = "reload"
			}
		case "thinking_max_len", "tool_max_len", "idle_timeout_mins", "rate_limit_max_messages", "rate_limit_window_secs", "stream_preview_interval_ms":
			n, ok := v.(float64)
			if !ok || n < 0 || n > math.MaxInt32 || n != math.Trunc(n) || (k == "rate_limit_window_secs" && n == 0) || (k == "idle_timeout_mins" && n > float64(math.MaxInt64/60000000000)) {
				return nil, false
			}
			if k == "thinking_max_len" || k == "tool_max_len" {
				mode = "reload"
			}
		default:
			return nil, false
		}
		changed++
		out[mode] = append(out[mode], k)
	}
	for _, keys := range out {
		sort.Strings(keys)
	}
	return out, changed > 0
}

func (m *ManagementServer) settingsResponse(w http.ResponseWriter, apply map[string][]string) {
	if m.getGlobalSettings == nil {
		mgmtError(w, http.StatusServiceUnavailable, "settings unavailable")
		return
	}
	settings := maps.Clone(m.getGlobalSettings())
	if settings == nil {
		mgmtError(w, http.StatusServiceUnavailable, "settings unavailable")
		return
	}
	if _, ok := settings["history_enabled"]; ok {
		settings["history_recording"] = false
		if cs := m.cronScheduler; cs != nil && cs.store != nil {
			cs.store.mu.Lock()
			settings["history_recording"] = cs.store.history != nil
			cs.store.mu.Unlock()
		}
	}
	if apply != nil {
		settings["apply"] = apply
	}
	mgmtJSON(w, http.StatusOK, settings)
}

// A fail-closed, typed allow-list, rather than a best-effort regexp over TOML.
// No project names, prompts, paths, custom keys, raw logs or provider objects.
func (m *ManagementServer) configSummary(w http.ResponseWriter) {
	if m.getGlobalSettings == nil {
		mgmtError(w, http.StatusServiceUnavailable, "settings unavailable")
		return
	}
	settings := m.getGlobalSettings()
	if settings == nil {
		mgmtError(w, http.StatusServiceUnavailable, "settings unavailable")
		return
	}
	clean := make(map[string]any)
	for k, v := range settings {
		if n, ok := v.(int); ok {
			v = float64(n)
		}
		if _, valid := settingsApply(map[string]any{k: v}); valid {
			clean[k] = v
		}
	}
	encoded, err := json.MarshalIndent(clean, "", "  ")
	if err != nil || len(clean) == 0 {
		mgmtError(w, http.StatusInternalServerError, "no safe settings available")
		return
	}
	mgmtJSON(w, http.StatusOK, map[string]any{"redacted": true, "content": string(encoded)})
}

func settingsSaveError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrSettingsChanged) {
		mgmtError(w, http.StatusConflict, "settings_changed")
		return
	}
	mgmtError(w, http.StatusInternalServerError, "settings write failed")
}
