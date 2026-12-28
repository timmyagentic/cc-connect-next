package core

const (
	defaultPresetsURL  = "https://raw.githubusercontent.com/timmyagentic/codex-on-lark/main/provider-presets.json"
	fallbackPresetsURL = "https://raw.githubusercontent.com/chenhg5/cc-connect/main/provider-presets.json"
)

// ProviderPreset describes a recommended provider available from the remote presets list.
type ProviderPreset struct {
	Name          string                       `json:"name"`
	DisplayName   string                       `json:"display_name"`
	Agents        map[string]PresetAgentConfig `json:"agents"` // per-agent-type configuration (e.g. "codex")
	InviteURL     string                       `json:"invite_url,omitempty"`
	Description   string                       `json:"description,omitempty"`
	DescriptionZh string                       `json:"description_zh,omitempty"`
	Features      []string                     `json:"features,omitempty"`
	Thinking      string                       `json:"thinking,omitempty"`
	Tier          int                          `json:"tier"`
	Featured      bool                         `json:"featured,omitempty"`
	Website       string                       `json:"website,omitempty"`
}

// PresetAgentConfig holds per-agent-type settings within a provider preset.
type PresetAgentConfig struct {
	BaseURL     string             `json:"base_url"`
	Model       string             `json:"model"`
	Models      []string           `json:"models,omitempty"`
	CodexConfig *PresetCodexConfig `json:"codex_config,omitempty"`
}

// PresetCodexConfig holds Codex-specific provider settings that get written
// to Codex's config.toml as [model_providers.<name>].
type PresetCodexConfig struct {
	EnvKey      string            `json:"env_key,omitempty"`
	WireAPI     string            `json:"wire_api,omitempty"`
	HTTPHeaders map[string]string `json:"http_headers,omitempty"`
}

// SupportsAgent returns true if the preset supports the given agent type.
func (p *ProviderPreset) SupportsAgent(agentType string) bool {
	_, ok := p.Agents[agentType]
	return ok
}

// AgentConfig returns the agent-specific config, or nil if unsupported.
func (p *ProviderPreset) AgentConfig(agentType string) *PresetAgentConfig {
	ac, ok := p.Agents[agentType]
	if !ok {
		return nil
	}
	return &ac
}

// ProviderPresetsResponse is the top-level JSON schema for remote presets.
type ProviderPresetsResponse struct {
	Version   int              `json:"version"`
	UpdatedAt string           `json:"updated_at,omitempty"`
	Providers []ProviderPreset `json:"providers"`
}

var globalPresetsCache = newRemoteJSONCache[ProviderPresetsResponse](remoteJSONCacheConfig{
	name:            "provider presets",
	defaultURL:      defaultPresetsURL,
	fallbackURL:     fallbackPresetsURL,
	ttl:             remotePresetsCacheTTL,
	timeout:         remotePresetsHTTPTimeout,
	fallbackTimeout: remotePresetsFallbackTimeout,
})

// SetPresetsURL overrides the default presets URL. Call before first fetch.
func SetPresetsURL(url string) {
	globalPresetsCache.setURL(url)
}

// FetchProviderPresets returns cached or freshly-fetched provider presets,
// filtered to agents compiled into the current runtime when any are registered.
func FetchProviderPresets() (*ProviderPresetsResponse, error) {
	resp, err := globalPresetsCache.fetch()
	if err != nil {
		return nil, err
	}
	return filterProviderPresetsForAgents(resp, ListRegisteredAgents()), nil
}

// filterProviderPresetsForAgents strips agent entries not present in allowed
// and drops presets that have no matching agent entry. When allowed is empty,
// the response is returned unchanged.
func filterProviderPresetsForAgents(resp *ProviderPresetsResponse, allowed []string) *ProviderPresetsResponse {
	if resp == nil || len(allowed) == 0 {
		return resp
	}
	allowSet := make(map[string]struct{}, len(allowed))
	for _, a := range allowed {
		allowSet[a] = struct{}{}
	}
	filtered := make([]ProviderPreset, 0, len(resp.Providers))
	for _, preset := range resp.Providers {
		agents := make(map[string]PresetAgentConfig, len(preset.Agents))
		for k, v := range preset.Agents {
			if _, ok := allowSet[k]; ok {
				agents[k] = v
			}
		}
		if len(agents) == 0 {
			continue
		}
		p := preset
		p.Agents = agents
		filtered = append(filtered, p)
	}
	return &ProviderPresetsResponse{
		Version:   resp.Version,
		UpdatedAt: resp.UpdatedAt,
		Providers: filtered,
	}
}
