package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"

	"github.com/timmyagentic/codex-on-lark/agent/internal/providerstate"
	"github.com/timmyagentic/codex-on-lark/core"
)

func init() {
	core.RegisterAgent("codex", New)
}

// Agent drives OpenAI Codex CLI using its app-server backend by default.
//
// Set backend="exec" explicitly to use `codex exec --json`. That backend has
// no approval IPC and cannot append input to a running turn.
//
// Exec mode flags when native macOS privacy is disabled:
//   - "suggest":   --sandbox read-only       + approval_policy=never (no prompts)
//   - "auto-edit": --sandbox workspace-write + approval_policy=never (alias of full-auto)
//   - "full-auto": --sandbox workspace-write + approval_policy=never
//   - "yolo":      --dangerously-bypass-approvals-and-sandbox
//
// With native macOS privacy enabled, named profiles preserve these access
// tiers and apply configured privacy denies, including in yolo mode.
type Agent struct {
	workDir            string
	model              string
	contextWindow      int64 // optional positive Codex model_context_window override
	reasoningEffort    string
	serviceTier        string // Codex service tier (e.g. "fast"); catalog-driven, passed through verbatim
	mode               string // "suggest" | "auto-edit" | "full-auto" | "yolo"
	backend            string // "exec" | "app_server"
	appServerURL       string
	codexHome          string
	systemPrompt       string
	appendPrompt       string
	sessionTitlePrefix string
	sessionTitleModel  string
	cmd                string   // explicit CLI command; empty enables discovery
	cliExtraArgs       []string // extra args parsed from cmd after the binary
	providerstate.Store
	configEnv  []string // env vars from [projects.agent.options.env] — persists across SetSessionEnv calls
	sessionEnv []string
	mu         sync.RWMutex
}

func New(opts map[string]any) (core.Agent, error) {
	workDir, _ := opts["work_dir"].(string)
	if workDir == "" {
		workDir = "."
	}
	model, _ := opts["model"].(string)
	contextWindow, validContextWindow := parseModelContextWindow(opts["model_context_window"])
	if raw, configured := opts["model_context_window"]; configured && !validContextWindow {
		slog.Warn("codex: model_context_window must be a positive integer, using Codex default",
			"type", fmt.Sprintf("%T", raw))
	}
	reasoningEffort, _ := opts["reasoning_effort"].(string)
	serviceTier, _ := opts["service_tier"].(string)
	mode, _ := opts["mode"].(string)
	backend, _ := opts["backend"].(string)
	appServerURL, _ := opts["app_server_url"].(string)
	codexHome, _ := opts["codex_home"].(string)
	systemPrompt, _ := opts["system_prompt"].(string)
	appendPrompt, _ := opts["append_system_prompt"].(string)
	sessionTitlePrefix, _ := opts["session_title_prefix"].(string)
	sessionTitleModel, _ := opts["session_title_model"].(string)
	mode = normalizeMode(mode)
	backend = normalizeBackend(backend)
	appServerURL = normalizeAppServerURL(appServerURL)

	cmd, cliExtraArgs := core.ParseCmdOpts(opts, "")
	if cmd == "" {
		cmd = strings.TrimSpace(os.Getenv("CODEX_CLI_PATH"))
	}
	if _, err := resolveCodexExecutable(cmd); err != nil {
		return nil, fmt.Errorf("codex: cannot find a usable runtime (check the desktop app on macOS, cmd or CODEX_CLI_PATH): %w", err)
	}

	// Parse project-level env from opts["env"] (set via [projects.agent.options.env] in config.toml).
	// Stored separately from runtime sessionEnv so SetSessionEnv calls cannot overwrite it.
	// MergeEnv semantics ensure these override any same-named keys inherited from os.Environ()
	// when the codex subprocess is spawned (e.g. user-scoped HTTPS_PROXY leaking into the agent).
	var configEnv []string
	if envMap, ok := opts["env"].(map[string]string); ok {
		for k, v := range envMap {
			configEnv = append(configEnv, k+"="+v)
		}
	} else if envMap, ok := opts["env"].(map[string]any); ok {
		for k, v := range envMap {
			if s, ok := v.(string); ok {
				configEnv = append(configEnv, k+"="+s)
			}
		}
	}

	return &Agent{
		workDir:            workDir,
		model:              model,
		contextWindow:      contextWindow,
		reasoningEffort:    normalizeReasoningEffort(reasoningEffort),
		serviceTier:        strings.TrimSpace(serviceTier),
		mode:               mode,
		backend:            backend,
		appServerURL:       appServerURL,
		codexHome:          strings.TrimSpace(codexHome),
		systemPrompt:       strings.TrimSpace(systemPrompt),
		appendPrompt:       strings.TrimSpace(appendPrompt),
		sessionTitlePrefix: normalizeSessionTitlePrefix(sessionTitlePrefix),
		sessionTitleModel:  strings.TrimSpace(sessionTitleModel),
		cmd:                cmd,
		cliExtraArgs:       cliExtraArgs,
		configEnv:          configEnv,
		Store:              providerstate.New("codex"),
	}, nil
}

func parseModelContextWindow(raw any) (int64, bool) {
	switch value := raw.(type) {
	case int64:
		if value > 0 {
			return value, true
		}
	case int:
		if value > 0 {
			return int64(value), true
		}
	}
	return 0, false
}

func normalizeBackend(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "app-server", "app_server", "appserver", "ws":
		return "app_server"
	case "exec":
		return "exec"
	default:
		return "exec"
	}
}

func normalizeAppServerURL(raw string) string {
	url := strings.TrimSpace(raw)
	if url == "" {
		return "stdio://"
	}
	if strings.EqualFold(url, "stdio") {
		return "stdio://"
	}
	return url
}

func normalizeMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "auto-edit", "autoedit", "auto_edit", "edit":
		return "auto-edit"
	case "full-auto", "fullauto", "full_auto", "auto":
		return "full-auto"
	case "yolo", "bypass", "dangerously-bypass":
		return "yolo"
	default:
		return "suggest"
	}
}

func normalizeReasoningEffort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "low":
		return "low"
	case "medium", "med":
		return "medium"
	case "high":
		return "high"
	case "xhigh", "x-high", "very-high":
		return "xhigh"
	case "max":
		return "max"
	default:
		slog.Warn("codex: unsupported reasoning_effort, falling back to CLI default",
			"value", raw, "supported", "low, medium, high, xhigh, max")
		return ""
	}
}

func (a *Agent) Name() string { return "codex" }

// NativeSteerStatus reports the configured backend's native turn/steer
// capability without exposing the configured endpoint.
func (a *Agent) NativeSteerStatus() (bool, string) {
	a.mu.RLock()
	backend := a.backend
	a.mu.RUnlock()

	if backend == "app_server" {
		return true, "Codex app-server backend is configured; native turn/steer is available"
	}
	return false, `Codex exec backend cannot steer a running turn; busy messages fall back to FIFO. Set backend = "app_server" and app_server_url = "stdio", or set busy_message_mode = "queue"`
}

func (a *Agent) SetWorkDir(dir string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.workDir = dir
	slog.Info("codex: work_dir changed", "work_dir", dir)
}

func (a *Agent) GetWorkDir() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.workDir
}

func (a *Agent) SetModel(model string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.model = model
	slog.Info("codex: model changed", "model", model)
}

func (a *Agent) GetModel() string {
	a.mu.RLock()
	model := a.model
	a.mu.RUnlock()
	return a.Model(model)
}

func (a *Agent) SetReasoningEffort(effort string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reasoningEffort = normalizeReasoningEffort(effort)
	slog.Info("codex: reasoning effort changed", "reasoning_effort", a.reasoningEffort)
}

func (a *Agent) GetReasoningEffort() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reasoningEffort
}

func (a *Agent) GetServiceTier() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return strings.TrimSpace(a.serviceTier)
}

func (a *Agent) AvailableReasoningEfforts() []string {
	return []string{"low", "medium", "high", "xhigh", "max"}
}

func (a *Agent) configuredModels() []core.ModelOption {
	return a.Models()
}

func (a *Agent) AvailableModels(ctx context.Context) []core.ModelOption {
	// Explicit provider choices own the menu, including custom model IDs and order.
	if models := a.configuredModels(); len(models) > 0 {
		return models
	}
	codexHome := a.modelDiscoveryHome()
	if models := readCodexModelCatalog(codexHome); len(models) > 0 {
		return models
	}
	if models := a.fetchModelsFromAPI(ctx); len(models) > 0 {
		return models
	}
	if models := readCodexCachedModels(codexHome); len(models) > 0 {
		return models
	}
	return []core.ModelOption{
		{Name: "o4-mini", Desc: "O4 Mini (fast reasoning)"},
		{Name: "o3", Desc: "O3 (most capable reasoning)"},
		{Name: "gpt-4.1", Desc: "GPT-4.1 (balanced)"},
		{Name: "gpt-4.1-mini", Desc: "GPT-4.1 Mini (fast)"},
		{Name: "gpt-4.1-nano", Desc: "GPT-4.1 Nano (fastest)"},
		{Name: "codex-mini-latest", Desc: "Codex Mini (code-optimized)"},
	}
}

// modelDiscoveryHome follows the same environment precedence as StartSession.
func (a *Agent) modelDiscoveryHome() string {
	a.mu.RLock()
	home := a.codexHome
	env := append([]string(nil), a.configEnv...)
	env = append(env, a.providerEnvLocked()...)
	env = append(env, a.sessionEnv...)
	a.mu.RUnlock()
	if home != "" {
		env = append(env, "CODEX_HOME="+home)
	}
	home, err := resolveCodexHome(env)
	if err != nil {
		slog.Debug("codex: failed to resolve model discovery home", "error", err)
		return ""
	}
	return home
}

// nonChatSubstrings identifies non chat/completion modalities returned by
// GET /v1/models that must not appear in the codex /model chooser.
var nonChatSubstrings = []string{
	"embedding", "whisper", "tts", "moderation", "dall-e",
	"realtime", "transcribe", "search-preview", "image",
	"audio-preview",
}

// isCodexChatModel reports whether an OpenAI-compatible model ID names a
// chat/completion model that Codex CLI can drive. Used to filter the
// /v1/models response into the /model command suggestion list.
//
// Uses pattern matching rather than a static allowlist so new frontier models
// (gpt-5.x, gpt-6, o5-*, codex-*, etc.) are picked up automatically (#1546).
func isCodexChatModel(id string) bool {
	if id == "" {
		return false
	}
	lower := strings.ToLower(id)
	for _, s := range nonChatSubstrings {
		if strings.Contains(lower, s) {
			return false
		}
	}
	switch {
	case strings.HasPrefix(lower, "gpt-"),
		strings.HasPrefix(lower, "chatgpt-"),
		strings.HasPrefix(lower, "codex-"),
		strings.HasPrefix(lower, "o1-"),
		strings.HasPrefix(lower, "o3-"),
		strings.HasPrefix(lower, "o4-"),
		strings.HasPrefix(lower, "o5-"):
		return true
	}
	switch lower {
	case "o1", "o3", "o4", "o5":
		return true
	}
	return false
}

func (a *Agent) fetchModelsFromAPI(ctx context.Context) []core.ModelOption {
	apiKey := ""
	baseURL := ""
	if provider := a.GetActiveProvider(); provider != nil {
		apiKey = provider.APIKey
		baseURL = provider.BaseURL
	}

	if apiKey == "" {
		apiKey = os.Getenv("OPENAI_API_KEY")
	}
	if apiKey == "" {
		return nil
	}
	if baseURL == "" {
		baseURL = os.Getenv("OPENAI_BASE_URL")
	}
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	baseURL = strings.TrimRight(baseURL, "/")

	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/v1/models", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Debug("codex: failed to fetch models", "error", err)
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil
	}

	var result struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil
	}

	var models []core.ModelOption
	for _, m := range result.Data {
		if isCodexChatModel(m.ID) {
			models = append(models, core.ModelOption{Name: m.ID})
		}
	}
	sort.Slice(models, func(i, j int) bool { return models[i].Name < models[j].Name })
	return models
}

func readCodexCachedModels(codexHome string) []core.ModelOption {
	if codexHome == "" {
		return nil
	}
	path := filepath.Join(codexHome, "models_cache.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseCodexModelsJSON(b)
}

// parseCodexModelsJSON parses a Codex models JSON file (model_catalog.json
// or models_cache.json) into a deduplicated, filtered slice of ModelOption.
// It is shared by readCodexCachedModels and readCodexModelCatalog.
func parseCodexModelsJSON(data []byte) []core.ModelOption {
	var payload struct {
		Models []struct {
			Slug           string `json:"slug"`
			DisplayName    string `json:"display_name"`
			Description    string `json:"description"`
			Visibility     string `json:"visibility"`
			SupportedInAPI bool   `json:"supported_in_api"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil
	}

	var models []core.ModelOption
	seen := make(map[string]struct{}, len(payload.Models))
	for _, m := range payload.Models {
		name := strings.TrimSpace(m.Slug)
		if name == "" {
			name = strings.TrimSpace(m.DisplayName)
		}
		if name == "" {
			continue
		}
		if m.Visibility != "" && m.Visibility != "list" {
			continue
		}
		if !m.SupportedInAPI {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		models = append(models, core.ModelOption{
			Name: name,
			Desc: strings.TrimSpace(m.Description),
		})
	}
	return models
}

// readCodexModelCatalog reads the agent's resolved Codex home config.toml to find the
// model_catalog_json setting, then reads and parses that JSON file.
// This is the authoritative source of model metadata for Codex CLI,
// maintained by the Codex distribution itself.
func readCodexModelCatalog(codexHome string) []core.ModelOption {
	if codexHome == "" {
		return nil
	}

	// Parse CODEX_HOME/config.toml to find model_catalog_json path
	cfgPath := filepath.Join(codexHome, "config.toml")
	var cfg struct {
		ModelCatalogJSON string `toml:"model_catalog_json"`
	}
	if _, err := toml.DecodeFile(cfgPath, &cfg); err != nil {
		slog.Debug("codex: failed to read config.toml for model_catalog_json", "error", err)
		return nil
	}
	if cfg.ModelCatalogJSON == "" {
		return nil
	}

	// Expand ~ and resolve relative paths against CODEX_HOME
	catalogPath := cfg.ModelCatalogJSON
	switch {
	case strings.HasPrefix(catalogPath, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			slog.Debug("codex: cannot resolve home dir for model_catalog_json", "error", err)
			return nil
		}
		catalogPath = filepath.Join(home, catalogPath[2:])
	case catalogPath == "~":
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		catalogPath = home
	case !filepath.IsAbs(catalogPath):
		catalogPath = filepath.Join(codexHome, catalogPath)
	}

	b, err := os.ReadFile(catalogPath)
	if err != nil {
		slog.Debug("codex: failed to read model_catalog_json", "path", catalogPath, "error", err)
		return nil
	}

	models := parseCodexModelsJSON(b)
	if models == nil {
		slog.Debug("codex: failed to parse model_catalog_json", "path", catalogPath)
	}
	return models
}
func (a *Agent) SetSessionEnv(env []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessionEnv = env
}

func (a *Agent) SupportsPerTurnModel() bool { return true }

func (a *Agent) SupportsPerTurnReasoningEffort() bool { return true }

func (a *Agent) StartSession(ctx context.Context, sessionID string) (core.AgentSession, error) {
	return a.startSession(ctx, sessionID, "")
}

func (a *Agent) startSession(ctx context.Context, sessionID, backendOverride string) (core.AgentSession, error) {
	a.mu.Lock()
	mode := a.mode
	model := a.model
	contextWindow := a.contextWindow
	reasoningEffort := a.reasoningEffort
	serviceTier := a.serviceTier
	backend := a.backend
	if backendOverride != "" {
		backend = backendOverride
	}
	appServerURL := a.appServerURL
	codexHome := a.codexHome
	systemPrompt := a.systemPrompt
	appendPrompt := a.appendPrompt
	sessionTitlePrefix := a.sessionTitlePrefix
	sessionTitleModel := a.sessionTitleModel
	cliBin := a.cmd
	cliExtraArgs := a.cliExtraArgs
	workDir := a.workDir
	// Order matters for MergeEnv override semantics (later wins):
	//   1. configEnv — static env from [projects.agent.options.env]
	//   2. providerEnv — per-provider keys (OPENAI_API_KEY etc.)
	//   3. sessionEnv — runtime overrides from /env or admin actions
	extraEnv := append([]string(nil), a.configEnv...)
	extraEnv = append(extraEnv, a.providerEnvLocked()...)
	extraEnv = append(extraEnv, a.sessionEnv...)
	var baseURL, configuredProviderName string
	if provider := a.GetActiveProvider(); provider != nil {
		configuredProviderName = provider.Name
		model = a.Model(model)
		baseURL = provider.BaseURL
	}
	provName, provAPIKey, provWireAPI, provHeaders := a.activeProviderCodexConfig()
	a.mu.Unlock()

	if provName != "" {
		if err := ensureCodexProviderConfig(codexHome, provName, baseURL, provWireAPI, provHeaders); err != nil {
			slog.Warn("codex: failed to write provider config", "provider", provName, "error", err)
		}
		if err := ensureCodexAuth(codexHome, provAPIKey); err != nil {
			slog.Warn("codex: failed to write auth.json", "provider", provName, "error", err)
		}
	}

	if backend == "app_server" {
		return newAppServerSession(ctx, appServerSessionParams{
			url:                appServerURL,
			cliBin:             cliBin,
			cliExtraArgs:       cliExtraArgs,
			workDir:            workDir,
			model:              model,
			contextWindow:      contextWindow,
			effort:             reasoningEffort,
			serviceTier:        serviceTier,
			mode:               mode,
			resumeID:           sessionID,
			baseURL:            baseURL,
			modelProvider:      provName,
			providerName:       configuredProviderName,
			extraEnv:           extraEnv,
			codexHome:          codexHome,
			systemPrompt:       systemPrompt,
			appendPrompt:       appendPrompt,
			sessionTitlePrefix: sessionTitlePrefix,
			sessionTitleModel:  sessionTitleModel,
		})
	}
	if codexHome != "" {
		extraEnv = append(extraEnv, "CODEX_HOME="+codexHome)
	}

	return newCodexSession(ctx, codexSessionParams{
		cliBin:        cliBin,
		cliExtraArgs:  cliExtraArgs,
		workDir:       workDir,
		model:         model,
		contextWindow: contextWindow,
		effort:        reasoningEffort,
		serviceTier:   serviceTier,
		mode:          mode,
		resumeID:      sessionID,
		baseURL:       baseURL,
		modelProvider: provName,
		providerName:  configuredProviderName,
		extraEnv:      extraEnv,
		systemPrompt:  systemPrompt,
		appendPrompt:  appendPrompt,
	})
}

func (a *Agent) ListSessions(_ context.Context) ([]core.AgentSessionInfo, error) {
	a.mu.RLock()
	codexHome := a.codexHome
	workDir := a.workDir
	a.mu.RUnlock()
	return listCodexSessions(workDir, codexHome)
}

func (a *Agent) GetSessionHistory(_ context.Context, sessionID string, limit int) ([]core.HistoryEntry, error) {
	a.mu.RLock()
	codexHome := a.codexHome
	a.mu.RUnlock()
	return getSessionHistory(sessionID, codexHome, limit)
}

func (a *Agent) DeleteSession(_ context.Context, sessionID string) error {
	a.mu.RLock()
	codexHome := a.codexHome
	a.mu.RUnlock()
	path := findSessionFile(sessionID, codexHome)
	if path == "" {
		return fmt.Errorf("session file not found: %s", sessionID)
	}
	return os.Remove(path)
}

func (a *Agent) Stop() error { return nil }

// SetMode changes the approval mode for future sessions.
func (a *Agent) SetMode(mode string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.mode = normalizeMode(mode)
	slog.Info("codex: approval mode changed", "mode", a.mode)
}

func (a *Agent) GetMode() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mode
}

func (a *Agent) WorkspaceAgentOptions() map[string]any {
	a.mu.RLock()
	defer a.mu.RUnlock()

	opts := map[string]any{
		"mode":    a.mode,
		"backend": a.backend,
	}
	if a.cmd != "" {
		opts["cmd"] = append([]string{a.cmd}, a.cliExtraArgs...)
	}
	if a.model != "" {
		opts["model"] = a.model
	}
	if a.contextWindow > 0 {
		opts["model_context_window"] = a.contextWindow
	}
	if a.reasoningEffort != "" {
		opts["reasoning_effort"] = a.reasoningEffort
	}
	if a.serviceTier != "" {
		opts["service_tier"] = a.serviceTier
	}
	if a.appServerURL != "" {
		opts["app_server_url"] = a.appServerURL
	}
	if a.codexHome != "" {
		opts["codex_home"] = a.codexHome
	}
	opts["session_title_prefix"] = normalizeSessionTitlePrefix(a.sessionTitlePrefix)
	if a.sessionTitleModel != "" {
		opts["session_title_model"] = a.sessionTitleModel
	}
	return opts
}

// ── SkillProvider implementation ──────────────────────────────

func (a *Agent) SkillDirs() []string {
	a.mu.RLock()
	workDir := a.workDir
	codexHome := a.codexHome
	a.mu.RUnlock()
	absDir, err := filepath.Abs(workDir)
	if err != nil {
		absDir = workDir
	}
	return codexSkillDirs(absDir, codexHome)
}

func codexSkillDirs(workDir, explicitCodexHome string) []string {
	homeDir, _ := os.UserHomeDir()
	codexHome := strings.TrimSpace(explicitCodexHome)
	if codexHome == "" {
		codexHome = strings.TrimSpace(os.Getenv("CODEX_HOME"))
	}
	if codexHome == "" && homeDir != "" {
		codexHome = filepath.Join(homeDir, ".codex")
	}

	projectDirs := walkUpCodexProjectSkillDirs(workDir, homeDir)
	userDirs := make([]string, 0, 2)
	if codexHome != "" {
		userDirs = append(userDirs, filepath.Join(codexHome, "skills"))
	}
	if homeDir != "" {
		userDirs = append(userDirs, filepath.Join(homeDir, ".agents", "skills"))
	}
	return uniqueCodexSkillDirs(append(projectDirs, userDirs...))
}

func walkUpCodexProjectSkillDirs(workDir, homeDir string) []string {
	current := filepath.Clean(workDir)
	homeDir = filepath.Clean(homeDir)
	stopAt := findCodexProjectRoot(current)

	var dirs []string
	for homeDir == "" || !sameCodexPath(current, homeDir) {

		dirs = append(dirs,
			filepath.Join(current, ".agents", "skills"),
			filepath.Join(current, ".codex", "skills"),
		)
		if stopAt != "" && sameCodexPath(current, stopAt) {
			break
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return uniqueCodexSkillDirs(dirs)
}

func findCodexProjectRoot(start string) string {
	current := filepath.Clean(start)
	for {
		for _, marker := range []string{".git", ".jj"} {
			if _, err := os.Stat(filepath.Join(current, marker)); err == nil {
				return current
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			return ""
		}
		current = parent
	}
}

func sameCodexPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func uniqueCodexSkillDirs(paths []string) []string {
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == "" {
			continue
		}
		clean := filepath.Clean(path)
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

// ── MemoryFileProvider implementation ─────────────────────────

func (a *Agent) ProjectMemoryFile() string {
	absDir, err := filepath.Abs(a.workDir)
	if err != nil {
		absDir = a.workDir
	}
	return filepath.Join(absDir, "AGENTS.md")
}

func (a *Agent) GlobalMemoryFile() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		codexHome = filepath.Join(homeDir, ".codex")
	}
	return filepath.Join(codexHome, "AGENTS.md")
}

func (a *Agent) SetProviders(providers []core.ProviderConfig) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Store.SetProviders(providers)
}

func (a *Agent) SetActiveProvider(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Store.SetActiveProvider(name)
}

func (a *Agent) providerEnvLocked() []string {
	provider := a.GetActiveProvider()
	if provider == nil {
		return nil
	}
	p := *provider
	var env []string
	if p.APIKey != "" {
		env = append(env, "OPENAI_API_KEY="+p.APIKey)
	}
	if p.BaseURL != "" {
		env = append(env, "OPENAI_BASE_URL="+p.BaseURL)
	}
	for k, v := range p.Env {
		env = append(env, k+"="+v)
	}
	return env
}

// activeProviderCodexConfig returns Codex-specific config for the active provider.
// Returns non-empty name when the provider has codex config (wire_api, headers)
// OR when it has a BaseURL (third-party provider needing auth.json).
func (a *Agent) activeProviderCodexConfig() (name string, apiKey string, wireAPI string, headers map[string]string) {
	provider := a.GetActiveProvider()
	if provider == nil {
		return
	}
	p := *provider
	hasCodexConfig := p.CodexWireAPI != "" || len(p.CodexHTTPHeaders) > 0
	isThirdParty := p.BaseURL != "" && p.APIKey != ""
	if !hasCodexConfig && !isThirdParty {
		return
	}
	return p.Name, p.APIKey, p.CodexWireAPI, p.CodexHTTPHeaders
}

// PermissionModes returns the supported codex permission modes.
//
// Behavior depends on backend:
//   - exec backend (when explicitly selected): codex exec has no approval IPC, so all modes run
//     with approval_policy=never. Sandbox tier is what controls access. The
//     "suggest" label refers to the *intent* (read-only safety) — the CLI does
//     not pop interactive approval prompts on this backend.
//   - app_server backend: "suggest" enables real interactive approval requests
//     (execCommandApproval / applyPatchApproval / permissionsApproval).
//
// Note: auto-edit and full-auto produce the same flags on the exec backend
// (codex CLI has no separate "ask for shell only" mode); auto-edit is kept as
// an alias for backward compatibility with existing user configs.
func (a *Agent) PermissionModes() []core.PermissionModeInfo {
	return []core.PermissionModeInfo{
		{Key: "suggest", Name: "Suggest", NameZh: "建议",
			Desc:   "Read-only sandbox; on exec backend no prompts, on app_server backend asks for every tool call",
			DescZh: "只读沙箱；exec 后端不弹审批，app_server 后端每次工具调用都会询问"},
		{Key: "auto-edit", Name: "Auto Edit", NameZh: "自动编辑",
			Desc:   "Workspace-write sandbox, no approval prompts (alias of Full Auto)",
			DescZh: "工作区可写沙箱，不弹审批（等同于全自动）"},
		{Key: "full-auto", Name: "Full Auto", NameZh: "全自动",
			Desc:   "Workspace-write sandbox, no approval prompts",
			DescZh: "工作区可写沙箱，不弹审批"},
		{Key: "yolo", Name: "YOLO", NameZh: "YOLO 模式",
			Desc:   "Broad filesystem and network access without approvals; configured macOS privacy rules still apply (DANGEROUS)",
			DescZh: "无需审批，广泛访问文件系统和网络；已配置的 macOS 隐私规则仍然生效（危险）"},
	}
}
