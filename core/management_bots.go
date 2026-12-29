package core

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"time"
)

// ManagementBotPolicy holds only the access and group behavior visible to an operator.
type ManagementBotPolicy struct {
	AllowFrom              string `json:"allow_from"`
	AllowChat              string `json:"allow_chat"`
	GroupOnly              bool   `json:"group_only"`
	GroupContext           bool   `json:"group_context"`
	ThreadIsolation        string `json:"thread_isolation"`
	GroupReplyAll          bool   `json:"group_reply_all"`
	GroupReplyAllChatCount int    `json:"group_reply_all_chat_count,omitempty"`
	GroupReplyAllChatKey   string `json:"-"` // detect changed allowlist membership without disclosing it
	GroupSharedSession     bool   `json:"group_shared_session"`
}

// ManagementBot is the public projection of one application binding.
type ManagementBot struct {
	Project            string `json:"project"`
	Platform           string `json:"platform"`
	BindingFingerprint string `json:"binding_fingerprint"`
	Name               string `json:"name"`
	AppID              string `json:"app_id"`
	PlatformIndex      int    `json:"platform_index,omitempty"`
	DefaultConfig      bool   `json:"default_config"`
	AvatarURL          string `json:"avatar_url,omitempty"`
	OpenURL            string `json:"open_url,omitempty"`
	WorkDir            string `json:"work_dir"`
	Configured         bool   `json:"configured"`
	Loaded             bool   `json:"loaded"`
	SettingsPending    bool   `json:"settings_pending,omitempty"`
	State              string `json:"state"`
	Reason             string `json:"reason,omitempty"`
	ToolsState         string `json:"tools_state"`
	ToolsPending       bool   `json:"tools_pending,omitempty"`
	ToolsBindingKey    string `json:"-"` // opaque comparison only; empty means unavailable
	*ManagementBotPolicy
}

// ManagementBotCheck uses localization keys, never raw process or platform output.
type ManagementBotCheck struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	Detail      string `json:"detail,omitempty"`
	Remediation string `json:"remediation,omitempty"`
}

// ManagementBotDiagnostics is bound to the same configuration snapshot as the directory.
// Runtime capabilities are supplied only for an exactly matched loaded binding.
type ManagementBotDiagnostics func(context.Context, ManagementBot, Agent, PlatformToolRuntime) []ManagementBotCheck

type managementBotHooks struct {
	read    func() ([]ManagementBot, ManagementBotDiagnostics, error)
	present func(*ManagementBot)
}

func (m *ManagementServer) SetManagementBots(read func() ([]ManagementBot, ManagementBotDiagnostics, error), present func(*ManagementBot)) {
	m.bots = managementBotHooks{read: read, present: present}
}

func (m *ManagementServer) registerBotRoutes(mux *http.ServeMux, prefix string) {
	mux.HandleFunc(prefix+"/bots", m.wrap(m.handleBots))
	mux.HandleFunc(prefix+"/diagnostics", m.wrap(m.handleBotDiagnostics))
}

type managementBotKey struct{ project, platform, fingerprint string }

func (b ManagementBot) key() managementBotKey {
	return managementBotKey{b.Project, b.Platform, b.BindingFingerprint}
}

func (m *ManagementServer) handleBots(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		mgmtError(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	bots, _, _, err := m.botDirectory()
	if err != nil {
		mgmtError(w, http.StatusServiceUnavailable, "config_unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	mgmtJSON(w, http.StatusOK, map[string]any{"bots": bots})
}

// Never pair duplicate or unidentified bindings by position. Configuration order
// comes first, followed by any unmatched runtime instances in health order.
func (m *ManagementServer) botDirectory() ([]ManagementBot, map[string]*Engine, ManagementBotDiagnostics, error) {
	var saved []ManagementBot
	var check ManagementBotDiagnostics
	if m.bots.read != nil {
		var err error
		saved, check, err = m.bots.read()
		if err != nil {
			return nil, nil, nil, err
		}
	}
	m.mu.RLock()
	engines := maps.Clone(m.engines)
	m.mu.RUnlock()
	live := liveManagementBots(engines)
	savedCount := make(map[managementBotKey]int)
	liveCount := make(map[managementBotKey]int)
	liveIndex := make(map[managementBotKey]int)
	for i := range saved {
		saved[i].BindingFingerprint = BindingFingerprint(saved[i].AppID)
		savedCount[saved[i].key()]++
	}
	for i, bot := range live {
		liveCount[bot.key()]++
		liveIndex[bot.key()] = i
	}
	bots := make([]ManagementBot, 0, len(saved)+len(live))
	for _, bot := range saved {
		key := bot.key()
		bot.State, bot.Reason, bot.ToolsState = "not_loaded", "not_loaded", "unknown"
		if key.fingerprint != "" && savedCount[key] == 1 && liveCount[key] == 1 {
			current := &live[liveIndex[key]]
			current.Configured = true
			current.PlatformIndex, current.DefaultConfig = bot.PlatformIndex, bot.DefaultConfig
			current.ToolsPending = bot.ToolsBindingKey != "" && current.ToolsBindingKey != "" && bot.ToolsBindingKey != current.ToolsBindingKey
			if current.ToolsPending && current.ToolsState == "ready" {
				current.ToolsState = "unknown" // cached success applies only to the old binding
			}
			current.SettingsPending = current.ToolsPending || bot.WorkDir != current.WorkDir || !sameBotPolicy(bot.ManagementBotPolicy, current.ManagementBotPolicy)
			bot = *current
		}
		bot.Configured = true
		bots = append(bots, bot)
	}
	for _, bot := range live {
		if !bot.Configured {
			bots = append(bots, bot)
		}
	}
	for i := range bots {
		bot := &bots[i]
		key := bot.key()
		switch {
		case key.fingerprint == "":
			bot.State, bot.Reason, bot.ToolsState = "unknown", "unknown_binding", "unknown"
		case savedCount[key] > 1 || liveCount[key] > 1:
			bot.State, bot.Reason, bot.ToolsState = "unknown", "ambiguous_binding", "unknown"
		}
		if bot.State == "unknown" {
			bot.PlatformIndex, bot.DefaultConfig = 0, false
		}
		if m.bots.present != nil {
			m.bots.present(bot)
		}
	}
	return bots, engines, check, nil
}

func sameBotPolicy(saved, current *ManagementBotPolicy) bool {
	if saved == nil || current == nil {
		return saved == current
	}
	return *saved == *current
}

func liveManagementBots(engines map[string]*Engine) []ManagementBot {
	var bots []ManagementBot
	for _, project := range snapshotRuntimeHealth(engines, func(string) string { return "connection_failed" }).Projects {
		e := engines[project.Name]
		dir := e.baseWorkDir
		if e.multiWorkspace {
			dir = e.baseDir
		} else if wd, ok := e.agent.(interface{ GetWorkDir() string }); ok {
			dir = wd.GetWorkDir()
		}
		// PlatformStatuses preserves the engine's platform order. Only use a
		// matching binding's optional metadata; bridges aren't bot bindings.
		for i, status := range project.Platforms {
			p := e.platforms[i]
			binding, ok := p.(PlatformBinding)
			if !ok {
				continue
			}
			id := binding.RuntimeBindingID()
			if p.Name() != status.Name || BindingFingerprint(id) != status.BindingFingerprint {
				continue
			}
			bot := ManagementBot{
				Project: project.Name, Platform: status.Name, BindingFingerprint: status.BindingFingerprint,
				AppID: id, WorkDir: dir, Loaded: true, State: string(status.State), ToolsState: "unknown",
			}
			switch status.State {
			case RuntimePlatformStarting, RuntimePlatformStandby:
				bot.Reason = bot.State
			case RuntimePlatformUnavailable:
				bot.Reason = status.Reason
			}
			if info, ok := p.(interface {
				ManagementBotIdentity() (name, avatarURL string, unavailable bool)
			}); ok {
				name, avatarURL, unavailable := info.ManagementBotIdentity()
				if unavailable && status.State == RuntimePlatformUnavailable {
					bot.Reason = "identity_unavailable"
				} else if !unavailable {
					bot.Name, bot.AvatarURL = name, avatarURL
				}
			}
			if provider, ok := p.(interface{ ManagementBotPolicy() ManagementBotPolicy }); ok {
				policy := provider.ManagementBotPolicy()
				bot.ManagementBotPolicy = &policy
			}
			if tools, ok := e.platformTools.(interface {
				BotToolsBindingKey(string, string, string) string
			}); ok {
				bot.ToolsBindingKey = tools.BotToolsBindingKey(project.Name, bot.Platform, id)
			}
			if cache, ok := e.platformTools.(interface{ CachedBotToolsState(string, string) string }); ok {
				bot.ToolsState = cache.CachedBotToolsState(bot.Platform, id)
			}
			bots = append(bots, bot)
		}
	}
	return bots
}

// Require exactly one value for each target field. The normal struct decoder
// accepts duplicate and case-insensitive keys, unsafe for selecting an identity.
func decodeBotTarget(r io.Reader) (managementBotKey, bool) {
	dec := json.NewDecoder(r)
	key := managementBotKey{}
	fields := map[string]*string{"project": &key.project, "platform": &key.platform, "binding_fingerprint": &key.fingerprint}
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return key, false
	}
	for dec.More() {
		name, err := dec.Token()
		field, _ := name.(string)
		if err != nil || fields[field] == nil || dec.Decode(fields[field]) != nil || strings.TrimSpace(*fields[field]) == "" {
			return key, false
		}
		delete(fields, field)
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') || len(fields) != 0 {
		return key, false
	}
	_, err := hex.DecodeString(key.fingerprint)
	return key, err == nil && len(key.fingerprint) == 64 && strings.ToLower(key.fingerprint) == key.fingerprint && dec.Decode(new(any)) == io.EOF
}

func (m *ManagementServer) handleBotDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		mgmtError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	key, ok := decodeBotTarget(http.MaxBytesReader(w, r.Body, 8192))
	if !ok {
		mgmtError(w, http.StatusBadRequest, "invalid_bot_target")
		return
	}
	bots, engines, check, err := m.botDirectory()
	if err != nil {
		mgmtError(w, http.StatusServiceUnavailable, "config_unavailable")
		return
	}
	var target *ManagementBot
	for i := range bots {
		if bots[i].key() != key {
			continue
		}
		if target != nil {
			mgmtError(w, http.StatusConflict, "ambiguous_binding")
			return
		}
		target = &bots[i]
	}
	if target == nil {
		mgmtError(w, http.StatusNotFound, "bot_not_found")
		return
	}
	checks := []ManagementBotCheck{botConnectionCheck(*target)}
	if check != nil {
		var agent Agent
		var tools PlatformToolRuntime
		if target.Loaded {
			e := engines[target.Project]
			agent, tools = e.agent, e.platformTools
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		checks = append(checks, check(ctx, *target, agent, tools)...)
	}
	w.Header().Set("Cache-Control", "no-store")
	mgmtJSON(w, http.StatusOK, map[string]any{"checks": checks})
}

func botConnectionCheck(bot ManagementBot) ManagementBotCheck {
	check := ManagementBotCheck{ID: "bot_connection", State: "unknown", Detail: bot.Reason}
	switch bot.State {
	case string(RuntimePlatformReady):
		check.State = "ok"
	case string(RuntimePlatformUnavailable):
		check.State, check.Remediation = "error", "check_connection"
	case "not_loaded":
		check.State, check.Remediation = "warning", "restart_service"
	case string(RuntimePlatformStarting), string(RuntimePlatformStandby):
		check.State = "warning"
	default:
		check.Remediation = "check_binding"
	}
	return check
}
