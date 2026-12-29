package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// HookEventType enumerates the lifecycle events that can trigger hooks.
type HookEventType string

const (
	HookEventMessageObserved     HookEventType = "message.observed"
	HookEventMessageReceived     HookEventType = "message.received"
	HookEventMessageSent         HookEventType = "message.sent"
	HookEventReplyCompleted      HookEventType = "reply.completed"
	HookEventCardAction          HookEventType = "card.action"
	HookEventSessionStarted      HookEventType = "session.started"
	HookEventSessionEnded        HookEventType = "session.ended"
	HookEventCronTriggered       HookEventType = "cron.triggered"
	HookEventTimerTriggered      HookEventType = "timer.triggered"
	HookEventScheduledProgress   HookEventType = "scheduled.progress"
	HookEventPermissionRequested HookEventType = "permission.requested"
	HookEventError               HookEventType = "error"
)

// MessageObservationSource reports message metadata independently of Agent reply
// routing. A failed observer must prevent acknowledgement so the source can retry.
type MessageObservationSource interface {
	SetMessageObserver(func(HookEvent) error)
}

// FinalReplyHookRouter exposes the IDs of a delivered reply for a platform
// that tracks the final message (including any replacement message).
type FinalReplyHookRouter interface {
	FinalReplyHookRoute(replyCtx, deliveredHandle any) (sourceID, answerID, chatID string)
}

// HookHandlerType is the execution strategy for a hook.
type HookHandlerType string

const (
	HookHandlerCommand HookHandlerType = "command"
	HookHandlerHTTP    HookHandlerType = "http"
)

// HookConfig is the user-facing configuration for a single hook rule.
type HookConfig struct {
	Name    string `toml:"name" json:"name,omitempty"`
	Project string `toml:"project" json:"project,omitempty"`
	Input   string `toml:"input" json:"input,omitempty"` // "env" (default) or "json" for command hooks
	Event   string `toml:"event" json:"event"`
	Type    string `toml:"type" json:"type"` // "command" or "http"
	Command string `toml:"command" json:"command,omitempty"`
	URL     string `toml:"url" json:"url,omitempty"`
	Timeout int    `toml:"timeout" json:"timeout,omitempty"` // seconds; 0 = default (10s cmd, 5s http)
	Async   *bool  `toml:"async" json:"async,omitempty"`     // nil = true (async by default)
}

func (h *HookConfig) isAsync() bool {
	return h.Async == nil || *h.Async
}

func (h *HookConfig) timeoutDuration() time.Duration {
	if h.Timeout > 0 {
		return time.Duration(h.Timeout) * time.Second
	}
	if h.Type == "http" {
		return 5 * time.Second
	}
	return 10 * time.Second
}

// HookEvent is the payload delivered to hook handlers.
type HookEvent struct {
	Event      HookEventType  `json:"event"`
	Timestamp  time.Time      `json:"timestamp"`
	Project    string         `json:"project"`
	SessionKey string         `json:"session_key,omitempty"`
	Platform   string         `json:"platform,omitempty"`
	UserID     string         `json:"user_id,omitempty"`
	UserName   string         `json:"user_name,omitempty"`
	Content    string         `json:"content,omitempty"`
	Error      string         `json:"error,omitempty"`
	Extra      map[string]any `json:"extra,omitempty"`
}

// HookManager dispatches lifecycle events to configured hook handlers.
type HookManager struct {
	hooks        []HookConfig
	project      string
	shell        string // shell binary (e.g. "sh", "/bin/zsh")
	shellFlag    string // shell flag (e.g. "-c", "-Command")
	shellProfile string // prepended to every command
	mu           sync.RWMutex
	client       *http.Client
}

// NewHookManager creates a manager for the given project name.
func NewHookManager(project string, hooks []HookConfig, shell, shellFlag, shellProfile string) *HookManager {
	valid := make([]HookConfig, 0, len(hooks))
	nameCounts := make(map[string]int)
	for _, h := range hooks {
		if h.Name != "" && (h.Project == "" || h.Project == project) {
			nameCounts[h.Project+"\x00"+h.Name]++
		}
	}
	for _, h := range hooks {
		if h.Project != "" && h.Project != project {
			continue
		}
		if h.Name != "" && nameCounts[h.Project+"\x00"+h.Name] != 1 {
			slog.Warn("hooks: skipping duplicate named hook", "project", project, "name", h.Name)
			continue
		}
		if err := validateHookConfig(h); err != nil {
			slog.Warn("hooks: skipping invalid config", "project", project, "error", err)
			continue
		}
		valid = append(valid, h)
	}
	return &HookManager{
		hooks:        valid,
		project:      project,
		shell:        shell,
		shellFlag:    shellFlag,
		shellProfile: shellProfile,
		client:       &http.Client{},
	}
}

var hookNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)

// ValidHookName reports whether a name can identify a configured card handler.
func ValidHookName(name string) bool {
	return hookNamePattern.MatchString(name)
}

// ValidateHookBinding validates the named routing and command input contract.
// Both configuration loading and direct runtime construction use these checks.
func ValidateHookBinding(h HookConfig) error {
	if h.Name != "" && !ValidHookName(h.Name) {
		return fmt.Errorf("name must be a 1-64 character identifier starting with a letter")
	}
	if h.Input != "" && h.Input != "env" && h.Input != "json" {
		return fmt.Errorf("input must be env or json")
	}
	if h.Type != string(HookHandlerCommand) && h.Input != "" {
		return fmt.Errorf("input is only supported for command hooks")
	}
	if strings.EqualFold(h.Event, string(HookEventCardAction)) {
		if h.Name == "" || strings.TrimSpace(h.Project) == "" {
			return fmt.Errorf("card.action requires name and project")
		}
		if h.Type == string(HookHandlerCommand) && h.Input != "json" {
			return fmt.Errorf("card.action command hooks require input=json")
		}
	}
	return nil
}

func validateHookConfig(h HookConfig) error {
	if err := ValidateHookBinding(h); err != nil {
		return err
	}
	if h.Event == "" {
		return fmt.Errorf("event is required")
	}
	switch HookHandlerType(h.Type) {
	case HookHandlerCommand:
		if h.Command == "" {
			return fmt.Errorf("command is required for type=command")
		}
	case HookHandlerHTTP:
		if h.URL == "" {
			return fmt.Errorf("url is required for type=http")
		}
		if !strings.HasPrefix(h.URL, "http://") && !strings.HasPrefix(h.URL, "https://") {
			return fmt.Errorf("url must start with http:// or https://")
		}
	default:
		return fmt.Errorf("unknown handler type %q (must be command or http)", h.Type)
	}
	return nil
}

// Emit dispatches an event to all matching hooks.
func (hm *HookManager) Emit(event HookEvent) {
	if hm == nil || strings.EqualFold(string(event.Event), string(HookEventCardAction)) {
		return
	}
	event.Project = hm.project
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}

	hm.mu.RLock()
	hooks := hm.hooks
	hm.mu.RUnlock()

	for i := range hooks {
		h := &hooks[i]
		if !matchEvent(h.Event, string(event.Event)) {
			continue
		}
		if h.isAsync() {
			go func() {
				// Ordinary lifecycle hooks remain best-effort; execute logs failures.
				_ = hm.execute(h, event)
			}()
		} else {
			// Only EmitSync propagates failures to a source transport.
			_ = hm.execute(h, event)
		}
	}
}

// EmitSync waits for every matching hook, regardless of its Async setting. Sources
// that acknowledge events use the returned error to retain delivery for retry.
// Consumers must persist idempotently before returning success.
func (hm *HookManager) EmitSync(event HookEvent) error {
	if hm == nil || strings.EqualFold(string(event.Event), string(HookEventCardAction)) {
		return nil
	}
	event.Project = hm.project
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	var errs []error
	for _, hook := range hm.Hooks() {
		if matchEvent(hook.Event, string(event.Event)) {
			if err := hm.execute(&hook, event); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// DispatchNamed accepts a card action for one configured handler in this project.
// Execution is asynchronous even when Async is false, so platform callback
// acknowledgements are independent of a local process or remote HTTP endpoint.
func (hm *HookManager) DispatchNamed(name string, event HookEvent) error {
	if hm == nil || event.Event != HookEventCardAction {
		return fmt.Errorf("named card hook is unavailable")
	}
	for _, hook := range hm.Hooks() {
		if hook.Name != name || hook.Project != hm.project || !strings.EqualFold(hook.Event, string(HookEventCardAction)) {
			continue
		}
		event.Project = hm.project
		if event.Timestamp.IsZero() {
			event.Timestamp = time.Now()
		}
		// Capture callback-owned maps before returning to the platform. This also
		// rejects non-JSON data before reporting that the callback was accepted.
		body, err := json.Marshal(event)
		if err != nil {
			return fmt.Errorf("named card hook payload is invalid")
		}
		var snapshot HookEvent
		if err := json.Unmarshal(body, &snapshot); err != nil {
			return fmt.Errorf("named card hook payload is invalid")
		}
		if snapshot.Extra == nil {
			snapshot.Extra = make(map[string]any)
		}
		snapshot.Extra["hook"] = hook.Name
		go func() { _ = hm.execute(&hook, snapshot) }()
		return nil
	}
	return fmt.Errorf("named card hook is unavailable")
}

func (hm *HookManager) handlesEvent(event HookEventType) bool {
	for _, hook := range hm.Hooks() {
		if event == HookEventCardAction {
			if hook.Name != "" && hook.Project == hm.project && strings.EqualFold(hook.Event, string(event)) {
				return true
			}
			continue
		}
		if matchEvent(hook.Event, string(event)) {
			return true
		}
	}
	return false
}

// matchEvent checks if a hook's event pattern matches the fired event.
// Supports exact match and wildcard "*".
func matchEvent(pattern, event string) bool {
	if pattern == "*" {
		return true
	}
	return strings.EqualFold(pattern, event)
}

func (hm *HookManager) execute(h *HookConfig, event HookEvent) error {
	switch HookHandlerType(h.Type) {
	case HookHandlerCommand:
		return hm.executeCommand(h, event)
	case HookHandlerHTTP:
		return hm.executeHTTP(h, event)
	}
	return fmt.Errorf("hooks: unsupported handler type %q", h.Type)
}

func (hm *HookManager) executeCommand(h *HookConfig, event HookEvent) error {
	timeout := h.timeoutDuration()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := shellExecCommand(ctx, hm.shell, hm.shellFlag, hm.shellProfile, h.Command)
	cmd.WaitDelay = 2 * time.Second
	envEvent := event
	if h.Input == "json" {
		body, err := json.Marshal(event)
		if err != nil {
			return fmt.Errorf("hooks: encode command input: %w", err)
		}
		cmd.Stdin = bytes.NewReader(body)
		// Keep submitted data in stdin rather than duplicating it in the process
		// environment, which has substantially smaller platform size limits.
		envEvent.Content, envEvent.Error, envEvent.UserName = "", "", ""
		envEvent.Extra = nil
	}
	cmd.Env = append(os.Environ(), eventToEnv(envEvent)...)
	if h.Input == "json" {
		cmd.Env = append(cmd.Env, "CC_HOOK_CONTENT=", "CC_HOOK_ERROR=", "CC_HOOK_USER_NAME=", "CC_HOOK_EXTRA=")
	}

	output, err := cmd.CombinedOutput()
	if err != nil {
		slog.Warn("hooks: command failed",
			"project", hm.project, "event", event.Event,
			"command", truncateStr(h.Command, 80),
			"error", err,
			"output", truncateStr(strings.TrimSpace(string(output)), 500),
		)
		return fmt.Errorf("hooks: command for %s failed: %w", event.Event, err)
	}
	slog.Debug("hooks: command executed",
		"project", hm.project, "event", event.Event,
		"command", truncateStr(h.Command, 80),
	)
	return nil
}

func (hm *HookManager) executeHTTP(h *HookConfig, event HookEvent) error {
	body, err := json.Marshal(event)
	if err != nil {
		slog.Warn("hooks: marshal event failed", "error", err)
		return fmt.Errorf("hooks: marshal event: %w", err)
	}

	timeout := h.timeoutDuration()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL, bytes.NewReader(body))
	if err != nil {
		slog.Warn("hooks: create request failed", "url", h.URL, "error", err)
		return fmt.Errorf("hooks: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "codex-on-lark-hooks/1.0")
	req.Header.Set("X-Hook-Event", string(event.Event))

	resp, err := hm.client.Do(req)
	if err != nil {
		slog.Warn("hooks: http request failed",
			"project", hm.project, "event", event.Event,
			"url", h.URL, "error", err,
		)
		return fmt.Errorf("hooks: request for %s failed: %w", event.Event, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		slog.Warn("hooks: http response error",
			"project", hm.project, "event", event.Event,
			"url", h.URL, "status", resp.StatusCode,
		)
		return fmt.Errorf("hooks: response for %s returned HTTP %d", event.Event, resp.StatusCode)
	}
	slog.Debug("hooks: http delivered",
		"project", hm.project, "event", event.Event,
		"url", h.URL, "status", resp.StatusCode,
	)
	return nil
}

// eventToEnv converts a HookEvent to environment variables for shell hooks.
func eventToEnv(e HookEvent) []string {
	env := []string{
		"CC_HOOK_EVENT=" + string(e.Event),
		"CC_HOOK_PROJECT=" + e.Project,
		"CC_HOOK_TIMESTAMP=" + e.Timestamp.Format(time.RFC3339),
	}
	if e.SessionKey != "" {
		env = append(env, "CC_HOOK_SESSION_KEY="+e.SessionKey)
	}
	if e.Platform != "" {
		env = append(env, "CC_HOOK_PLATFORM="+e.Platform)
	}
	if e.UserID != "" {
		env = append(env, "CC_HOOK_USER_ID="+e.UserID)
	}
	if e.UserName != "" {
		env = append(env, "CC_HOOK_USER_NAME="+e.UserName)
	}
	if e.Content != "" {
		env = append(env, "CC_HOOK_CONTENT="+e.Content)
	}
	if e.Error != "" {
		env = append(env, "CC_HOOK_ERROR="+e.Error)
	}
	if len(e.Extra) > 0 {
		if extra, err := json.Marshal(e.Extra); err == nil {
			env = append(env, "CC_HOOK_EXTRA="+string(extra))
		}
	}
	return env
}

// Hooks returns the current hook configurations (for management API / testing).
func (hm *HookManager) Hooks() []HookConfig {
	if hm == nil {
		return nil
	}
	hm.mu.RLock()
	defer hm.mu.RUnlock()
	out := make([]HookConfig, len(hm.hooks))
	copy(out, hm.hooks)
	return out
}
