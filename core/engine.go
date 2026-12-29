package core

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/timmyagentic/codex-on-lark/internal/updatechannel"

	"github.com/timmyagentic/codex-on-lark/internal/identity"
	"github.com/timmyagentic/codex-on-lark/internal/macpermissions"
)

const maxPlatformMessageLen = 4000
const defaultMaxQueuedMessages = 5 // default cap for queued messages per session

// Busy-message modes: what happens to an ordinary message that arrives while
// a turn is active. Mirrors config.BusyMessageMode* (core does not import
// config).
const (
	BusyMessageModeQueue = "queue"
	BusyMessageModeSteer = "steer"
)

// defaultPendingRestartTimeout is how long the post-restart notify
// dispatcher waits for the target platform to reach ready before
// dropping the notify with a warning. 10s covers the typical 2-3s
// Telegram connect window with margin and is short enough that a stuck
// platform does not block startup logging indefinitely.
const defaultPendingRestartTimeout = 10 * time.Second

// previewText truncates s to maxRunes runes for safe inclusion in debug logs.
// Truncation uses runes (not bytes) so multi-byte characters render cleanly.
// Newlines are replaced with literal "\n" to keep each log entry on one line.
func previewText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	truncated := false
	if len(r) > maxRunes {
		r = r[:maxRunes]
		truncated = true
	}
	out := strings.ReplaceAll(string(r), "\n", "\\n")
	if truncated {
		out += "...(truncated)"
	}
	return out
}

const (
	defaultThinkingMaxLen = 300
	defaultToolMaxLen     = 500
	defaultHistoryMaxLen  = 1000
)

// Slow-operation thresholds. Operations exceeding these durations produce a
// slog.Warn so operators can quickly pinpoint bottlenecks.
const (
	slowPlatformSend    = 2 * time.Second  // platform Reply / Send
	slowAgentStart      = 5 * time.Second  // agent.StartSession
	slowAgentClose      = 3 * time.Second  // agentSession.Close
	slowAgentSend       = 2 * time.Second  // agentSession.Send
	slowAgentFirstEvent = 15 * time.Second // time from send to first agent event
)

const ()

const (
	messageRecallCheckTimeout  = 2 * time.Second
	messageRecallPollInterval  = 2 * time.Second
	messageRecallProbeCooldown = time.Minute
	recalledStopLockWait       = 2 * time.Second
	interactiveShutdownWait    = 3 * time.Second
)

// VersionInfo is set by main at startup so that /version works.
var VersionInfo string

// CurrentVersion is the semver tag (e.g. "v1.2.0-beta.1"), set by main.
var CurrentVersion string

// ErrAttachmentSendDisabled indicates that side-channel image/file delivery is disabled by config.
var ErrAttachmentSendDisabled = errors.New("attachment send is disabled by config")

var (
	// ErrDeferredRestartNoActiveTurn means a local caller tried to schedule a
	// restart without an in-flight Agent turn for the exact session key.
	ErrDeferredRestartNoActiveTurn = errors.New("no active Agent turn for deferred restart")
	// ErrDeferredRestartUnauthorized means the trusted user attached to the
	// active turn is not authorized by projects.admin_from.
	ErrDeferredRestartUnauthorized = errors.New("active Agent turn is not authorized to restart")
	// ErrDeferredRestartAlreadyPending means this turn already scheduled a
	// restart. Repeated tool calls must not enqueue multiple lifecycle actions.
	ErrDeferredRestartAlreadyPending = errors.New("restart is already pending for this Agent turn")
	// ErrDeferredRestartCredentialInvalid means the caller did not prove that it
	// belongs to one exact Agent turn in this process.
	ErrDeferredRestartCredentialInvalid = errors.New("invalid Agent turn credential")
)

// RestartRequest carries info needed to send a post-restart notification.
type RestartRequest struct {
	SessionKey     string `json:"session_key"`
	Platform       string `json:"platform"`
	UpdateID       string `json:"update_id,omitempty"`
	ExecutablePath string `json:"executable_path,omitempty"`
}

func SaveRestartNotify(dataDir string, req RestartRequest) error {
	dir := filepath.Join(dataDir, "run")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		slog.Warn("SaveRestartNotify: mkdir failed", "dir", dir, "error", err)
	}
	data, _ := json.Marshal(req)
	return os.WriteFile(filepath.Join(dir, "restart_notify"), data, 0o644)
}

// ConsumeRestartNotify reads and deletes the restart notification file.
// Returns nil if no notification is pending.
func ConsumeRestartNotify(dataDir string) *RestartRequest {
	p := filepath.Join(dataDir, "run", "restart_notify")
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		slog.Debug("ConsumeRestartNotify: remove notification failed", "path", p, "error", err)
	}
	var req RestartRequest
	if json.Unmarshal(data, &req) != nil {
		return nil
	}
	return &req
}

// SendRestartNotification sends a "restart successful" message to the
// platform/session that initiated the restart. For async-recoverable
// platforms that may not be ready yet at startup, the call is queued
// and dispatched on the first OnPlatformReady for the matching platform
// (see issue #1383).
func (e *Engine) SendRestartNotification(platformName, sessionKey string) {
	req := &RestartRequest{Platform: platformName, SessionKey: sessionKey}
	e.SetPendingRestartNotify(req)
}

// SetPendingRestartNotify queues a restart notification for dispatch
// when the target platform becomes ready. Replaces any previously queued
// notify. If the target platform is already ready, the notify is
// dispatched on a background goroutine with retry on send failure.
func (e *Engine) SetPendingRestartNotify(req *RestartRequest) {
	if req == nil {
		return
	}
	e.pendingRestartMu.Lock()
	e.pendingRestartNotify = req
	e.pendingRestartFiredCh = make(chan struct{})
	firedCh := e.pendingRestartFiredCh
	e.pendingRestartMu.Unlock()

	// If the target platform is already ready, fire the dispatch on a
	// goroutine so the caller (main startup) is not blocked. If not yet
	// ready, OnPlatformReady will pick it up. A safety goroutine drops
	// the notify after a timeout if the platform never reaches ready.
	go e.runPendingRestartNotify(req, firedCh)
}

// ConsumePendingRestartNotify returns the currently queued notify (if any)
// and clears it. Used by tests.
func (e *Engine) ConsumePendingRestartNotify() *RestartRequest {
	e.pendingRestartMu.Lock()
	defer e.pendingRestartMu.Unlock()
	req := e.pendingRestartNotify
	e.pendingRestartNotify = nil
	return req
}

// SetPendingRestartTimeout overrides the safety timeout used by
// runPendingRestartNotify. Production code uses defaultPendingRestartTimeout
// (10s); tests use this to exercise the timeout path quickly.
func (e *Engine) SetPendingRestartTimeout(d time.Duration) {
	e.pendingRestartTimeout = d
}

// runPendingRestartNotify dispatches the notify for a platform that is
// already ready, with bounded retry on transient send failure. The fired
// channel is closed when the notify is fully resolved (success, exhausted
// retries, or platform dropped from engine). This is called from
// SetPendingRestartNotify on a background goroutine and from
// onPlatformReady (also on a goroutine).
func (e *Engine) runPendingRestartNotify(req *RestartRequest, firedCh chan struct{}) {
	defer close(firedCh)

	// Recover from any panic inside dispatch (ReconstructReplyCtx / Send) so a
	// platform-side panic cannot take down the whole codex-on-lark process.
	// Ported from upstream #1693 P1-A. Without this defer, a panic in the
	// restart-notify goroutine kills the daemon because no higher-level
	// recover exists on this path.
	defer func() {
		if r := recover(); r != nil {
			const maxStackBytes = 8192
			stack := make([]byte, maxStackBytes)
			n := runtime.Stack(stack, false)
			slog.Error("restart notify panic",
				"platform", req.Platform,
				"session", req.SessionKey,
				"panic", r,
				"stack", string(stack[:n]))
		}
	}()

	// Wait briefly for the platform to reach ready if it's not already.
	// Upper bound: matches the typical Telegram 2-3 s connect window
	// with margin (see defaultPendingRestartTimeout), and short enough
	// that a stuck platform does not block startup logging forever.
	timeout := e.pendingRestartTimeout
	if timeout <= 0 {
		timeout = defaultPendingRestartTimeout
	}
	deadline := time.Now().Add(timeout)
	for {
		e.pendingRestartMu.Lock()
		stillQueued := e.pendingRestartNotify == req
		e.pendingRestartMu.Unlock()
		if !stillQueued {
			return
		}
		if e.lookupReadyPlatform(req.Platform) != nil {
			break
		}
		if time.Now().After(deadline) {
			slog.Warn("restart notify: target platform did not reach ready in time, dropping",
				"platform", req.Platform, "session", req.SessionKey, "timeout", timeout)
			e.clearPendingRestart(req)
			return
		}
		time.Sleep(200 * time.Millisecond)
	}

	if err := e.dispatchRestartNotify(req); err != nil {
		slog.Warn("restart notify: dispatch failed",
			"platform", req.Platform, "session", req.SessionKey, "error", err)
	}
	e.clearPendingRestart(req)
}

// lookupReadyPlatform returns the platform with the given name if it has
// reached ready state, otherwise nil.
func (e *Engine) lookupReadyPlatform(platformName string) Platform {
	e.platformLifecycleMu.Lock()
	defer e.platformLifecycleMu.Unlock()
	for p, ready := range e.platformReady {
		if ready && p.Name() == platformName {
			return p
		}
	}
	return nil
}

// BindingFingerprint lets local setup compare an application binding without
// exposing its identifier in status responses. Missing identity stays unknown.
func BindingFingerprint(id string) string {
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// PlatformStatus is one platform's post-start state.
type PlatformStatus struct {
	Name               string
	BindingFingerprint string
	// Ready is true once the platform reported readiness. Platforms that
	// connect asynchronously stay false until their recovery loop succeeds.
	Ready bool
	// Err is the error that ended the platform's last connection attempt, for
	// platforms that report it. A platform can be Ready and still carry an
	// error: Start only launches the connection.
	Err error
}

// Usable reports whether this platform can currently deliver a message.
func (s PlatformStatus) Usable() bool { return s.Ready && s.Err == nil }

// Standby is an idle, on-demand transport, not a failed connection.
func (s PlatformStatus) Standby() bool { return errors.Is(s.Err, ErrPlatformStandby) }

// PlatformsReady requires a usable delivery path and no failed or starting
// platforms. Standby transports do not block other usable paths, but cannot
// make a project ready on their own.
func PlatformsReady(statuses []PlatformStatus) bool {
	usable := false
	for _, status := range statuses {
		if status.Usable() {
			usable = true
		} else if !status.Standby() {
			return false
		}
	}
	return usable
}

// PlatformStatuses returns the state of every platform of this engine, in
// configuration order.
//
// Startup prints "running" as soon as every Start returned, which happens
// before the first connection attempt finishes. Asking afterwards is the only
// way to tell a working instance from one that is up but unreachable.
func (e *Engine) PlatformStatuses() []PlatformStatus {
	e.platformLifecycleMu.Lock()
	platforms := make([]Platform, len(e.platforms))
	copy(platforms, e.platforms)
	ready := make([]bool, len(platforms))
	for i, p := range platforms {
		ready[i] = e.platformReady[p]
	}
	e.platformLifecycleMu.Unlock()

	statuses := make([]PlatformStatus, 0, len(platforms))
	for i, p := range platforms {
		status := PlatformStatus{Name: p.Name(), Ready: ready[i]}
		if binding, ok := p.(PlatformBinding); ok {
			status.BindingFingerprint = BindingFingerprint(binding.RuntimeBindingID())
		}
		if health, ok := p.(PlatformHealth); ok {
			status.Err = health.ConnectionError()
		}
		statuses = append(statuses, status)
	}
	return statuses
}

// clearPendingRestart removes the queued notify if it is still the same
// request (avoids clearing a newer notify that replaced this one).
func (e *Engine) clearPendingRestart(req *RestartRequest) {
	e.pendingRestartMu.Lock()
	if e.pendingRestartNotify == req {
		e.pendingRestartNotify = nil
	}
	e.pendingRestartMu.Unlock()
}

// dispatchRestartNotify sends the notify to the target platform with up
// to 3 attempts (initial + 2 retries). Explicit permanent delivery failures
// and cancellation stop immediately; unclassified errors retain bounded
// retries for platform compatibility. The platform must already be ready.
func (e *Engine) dispatchRestartNotify(req *RestartRequest) error {
	p := e.lookupReadyPlatform(req.Platform)
	if p == nil {
		return fmt.Errorf("platform %q not ready", req.Platform)
	}
	rctx, err := e.reconstructReplyContext(p, req.SessionKey)
	if err != nil {
		return fmt.Errorf("reconstruct reply ctx: %w", err)
	}
	text := e.i18n.T(MsgRestartSuccess)
	if CurrentVersion != "" {
		text += fmt.Sprintf(" (%s)", CurrentVersion)
	}

	backoffs := []time.Duration{0, 500 * time.Millisecond, 1500 * time.Millisecond}
	var lastErr error
	for attempt, wait := range backoffs {
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-e.ctx.Done():
				timer.Stop()
				return e.ctx.Err()
			case <-timer.C:
			}
		}
		if err := e.ctx.Err(); err != nil {
			return err
		}
		if err := e.waitOutgoing(p); err != nil {
			lastErr = fmt.Errorf("wait outgoing: %w", err)
			slog.Warn("restart notify: wait outgoing failed",
				"platform", req.Platform, "attempt", attempt+1, "error", err)
			continue
		}
		if err := p.Send(e.ctx, rctx, text); err != nil {
			lastErr = err
			if errors.Is(err, ErrDeliveryPermanent) || e.ctx.Err() != nil {
				slog.Warn("restart notify: send failed, not retrying",
					"platform", req.Platform, "session", req.SessionKey, "attempt", attempt+1, "error", err)
				return err
			}
			slog.Warn("restart notify: send failed",
				"platform", req.Platform, "session", req.SessionKey,
				"attempt", attempt+1, "max_attempts", len(backoffs), "error", err)
			continue
		}
		if attempt > 0 {
			slog.Info("restart notify: send succeeded after retry",
				"platform", req.Platform, "session", req.SessionKey, "attempt", attempt+1)
		}
		return nil
	}
	return lastErr
}

// RestartCh is signaled when /restart is invoked. main listens on it
// to perform a graceful shutdown followed by syscall.Exec.
var RestartCh = make(chan RestartRequest, 1)

// DisplayCfg controls how intermediate messages are surfaced.
// A value of -1 means "use default", 0 means "no truncation".
type DisplayCfg struct {
	Mode             string // resolved "full", "compact", or "quiet" — thinking/tool visibility
	CardMode         string // "rich" (default, Card 2.0 Feishu) or "legacy"
	ThinkingMessages bool
	ThinkingMaxLen   int // max runes for thinking preview; 0 = no truncation
	ToolMaxLen       int // max runes for tool use preview; 0 = no truncation
	ToolMessages     bool
	HistoryMaxLen    *int // max runes for /history entries; nil = default, 0 = no truncation
	HideAgentFooter  bool // strip model/token footer lines emitted as agent text
}

// InstantReplyCfg controls the immediate confirmation reply sent when a message
// is received, before the agent starts processing.
type InstantReplyCfg struct {
	Enabled bool
	Content string // custom reply text; empty = use i18n MsgStarting default
}

// RateLimitCfg controls per-session message rate limiting.
type RateLimitCfg struct {
	MaxMessages int           // max messages per window; 0 = disabled
	Window      time.Duration // sliding window size
}

// Engine routes messages between platforms and the agent for a single project.
type Engine struct {
	chatRecoveryStarts    map[string][]func() // guarded by platformLifecycleMu
	name                  string
	agent                 Agent
	platforms             []Platform
	sessions              *SessionManager
	ctx                   context.Context
	cancel                context.CancelFunc
	i18n                  *I18n
	speech                SpeechCfg
	tts                   *TTSCfg
	displayMu             sync.RWMutex
	display               DisplayCfg
	injectSender          bool
	attachmentSendEnabled bool
	startedAt             time.Time

	providerSaveFunc        func(providerName string) error
	providerAddSaveFunc     func(p ProviderConfig) error
	providerRemoveSaveFunc  func(name string) error
	providerModelSaveFunc   func(providerName, model string) error
	providerRefsSaveFunc    func(refs []string) error
	listGlobalProvidersFunc func(agentType string) ([]ProviderConfig, error)
	modelSaveFunc           func(model string) error

	ttsSaveFunc func(mode string) error

	commandSaveAddFunc func(name, description, prompt, exec, workDir string) error
	commandSaveDelFunc func(name string) error

	displaySaveFunc  func(mode *string, thinkingMessages *bool, thinkingMaxLen, toolMaxLen *int, toolMessages *bool) error
	configReloadFunc func() (*ConfigReloadResult, error)

	// updateIntents tracks per-session update-notice / upgrade-prompt
	// recency so natural-language consent ("更新", "confirm") can be
	// honored without hijacking unrelated messages.
	updateIntents updateIntentState
	// updateServices prepare one immutable, channel-bound Plan and apply that
	// same Plan only after the host receives explicit approval.
	updateServiceMu     sync.Mutex
	updateNoticeBinding string
	updateChannel       updatechannel.Channel
	updateServices      map[updatechannel.Channel]UpdateService
	updatePlans         map[string]pendingUpdatePlan
	updateCoordinator   *UpdateCoordinator
	updateReceiptMu     sync.Mutex
	updateChecks        map[string]*updateCheck

	hooks              *HookManager
	cronScheduler      *CronScheduler
	timerScheduler     *TimerScheduler
	heartbeatScheduler *HeartbeatScheduler

	commands *CommandRegistry
	skills   *SkillRegistry
	aliases  map[string]string // trigger → command (e.g. "帮助" → "/help")
	aliasMu  sync.RWMutex

	aliasSaveAddFunc func(name, command string) error
	aliasSaveDelFunc func(name string) error

	bannedWords []string
	bannedMu    sync.RWMutex

	disabledCmds map[string]bool
	adminFrom    string           // comma-separated user IDs for privileged commands; "*" = all allowed users; "" = deny
	userRoles    *UserRoleManager // nil = legacy mode (no per-user policies)
	userRolesMu  sync.RWMutex     // protects userRoles, disabledCmds, and adminFrom

	rateLimiter       *RateLimiter
	outgoingRL        *OutgoingRateLimiter
	streamPreview     StreamPreviewCfg
	instantReply      InstantReplyCfg
	answerProfilesMu  sync.RWMutex
	answerProfiles    AnswerProfiles
	references        ReferenceRenderCfg
	relayManager      *RelayManager
	eventIdleTimeout  time.Duration
	maxTurnTime       time.Duration // absolute wall-clock cap per turn (0 = disabled)
	maxQueuedMessages int
	// busyMessageMode: "steer" (default) appends busy-session messages to
	// the in-flight turn on SteerableSession agents, falling back to the
	// FIFO on definitive steer failures or absent capability; "queue"
	// always uses the FIFO.
	busyMessageMode string
	dirHistory      *DirHistory
	baseWorkDir     string
	projectState    *ProjectStateStore

	// Auto-compress settings
	autoCompressEnabled   bool
	autoCompressMaxTokens int
	autoCompressMinGap    time.Duration
	resetOnIdle           time.Duration

	// The reply footer contains model and reasoning effort only.
	replyFooterEnabled bool

	// Feedback channel state (see core/feedback.go). The pending map stores
	// only fully redacted Foundation drafts awaiting a separate user action.
	feedbackMu       sync.Mutex
	feedbackEnabled  bool
	feedbackEndpoint string
	feedbackGapKeys  []string
	// configCatalog is the version/build-matched, value-free configuration
	// contract included in the unified Agent Capability Manifest. It is set at
	// bootstrap and never reads the operator's current config values.
	configCatalog ConfigCatalog
	// capabilityBrief is prepended once per interactive session so the LLM
	// knows how to query this deployment's real Agent Capability Manifest.
	// Set at bootstrap, read-only afterwards.
	capabilityBrief     string
	platformTools       PlatformToolRuntime
	updatePreflight     func(context.Context) error
	sessionStartMu      sync.Mutex
	feedbackErrors      map[string]*feedbackError
	feedbackErrorHintAt map[string]time.Time
	feedbackPending     map[string]pendingFeedback
	feedbackSubmitFn    feedbackSubmitFunc
	feedbackTurns       map[string]*feedbackTurn
	feedbackSubmissions map[string]*feedbackSubmission
	feedbackStoreLoaded bool
	feedbackSaveCh      chan struct{}
	feedbackSaveDone    chan struct{}
	feedbackPersistMu   sync.Mutex

	// When true, /list etc. only show sessions tracked by codex-on-lark,
	// hiding sessions created by direct CLI usage in the same work_dir.
	// Default false = show all sessions.
	filterExternalSessions bool

	// Shell configuration for /shell, cron exec, hooks, webhook exec
	shell        string // shell binary path (e.g. "sh", "/bin/zsh")
	shellFlag    string // shell flag (e.g. "-c", "-Command", "/C")
	shellProfile string // prepended to every command (e.g. "source ~/.zshrc;")

	// Multi-workspace mode
	multiWorkspace               bool
	baseDir                      string
	skipGit                      bool
	workspaceInitAllowLocalPaths bool
	workspaceBindings            *WorkspaceBindingManager
	workspacePool                *workspacePool
	initFlows                    map[string]*workspaceInitFlow // workspace channel key → init state
	initFlowsMu                  sync.Mutex
	sendWorkDirMu                sync.RWMutex
	sendWorkDirs                 map[string]string // sessionKey → work_dir assigned by send --cwd

	// Interactive agent session management
	interactiveMu     sync.Mutex
	interactiveStates map[string]*interactiveState // key = sessionKey
	closingMu         sync.Mutex
	closingSessions   map[string]*sessionCloseGroup
	unsafeResume      map[string]bool

	platformLifecycleMu sync.Mutex
	platformReady       map[Platform]bool
	stopping            bool
	activeTurns         sync.WaitGroup
	activeTurnStates    map[*interactiveState]int
	activity            turnActivityTracker

	// pendingRestartNotify is queued at startup if a /restart was consumed
	// from the run/restart_notify file. It is dispatched on the first
	// OnPlatformReady for the matching platform name, so async platforms
	// (Telegram, Weixin, Matrix, Discord) have a chance to actually connect
	// before the post-restart message is sent. See issue #1383.
	pendingRestartMu      sync.Mutex
	pendingRestartNotify  *RestartRequest
	pendingRestartFiredCh chan struct{} // closed when the notify is dispatched (success or exhausted)

	// pendingRestartTimeout is how long the dispatcher waits for the
	// target platform to reach ready before dropping the notify with a
	// warning. Default 10s; tests may override.
	pendingRestartTimeout time.Duration

	// /web command callbacks
	webSetupFunc  func() (port int, token string, needRestart bool, err error)
	webStatusFunc func() (url string)

	// Data directory for socket path injection
	dataDir string
}

// workspaceInitFlow tracks a channel that is being onboarded to a workspace.
type workspaceInitFlow struct {
	state       string // "awaiting_url", "awaiting_confirm"
	repoURL     string
	cloneTo     string
	channelName string
}

// queuedMessage holds a message that arrived while the session was busy.
// Startup supplements are retried when the active turn is ready; independent
// requests and definitive steer failures run after the current turn completes.
type queuedMessage struct {
	chatRecovery            *chatRecovery
	pendingSteer            *Message // accepted startup supplement; also identifies it across concurrent recalls
	feedbackText            string
	messageID               string
	platform                Platform
	replyCtx                any
	content                 string
	images                  []ImageAttachment
	files                   []FileAttachment
	fromVoice               bool
	userID                  string
	userName                string // sender's display name for sender injection
	msgPlatform             string // platform name for sender injection
	msgSessionKey           string // session key for extracting chat ID
	channelKey              string // platform-provided channel identifier (preferred over sessionKey extraction)
	answerProfile           AnswerProfileName
	modelOverride           string
	serviceTierOverride     string
	reasoningEffortOverride string
	userMessageTimeMs       int64 // Feishu create_time ms (optional); see Message.UserMessageTimeMs
}

// interactiveState tracks a running interactive agent session and its permission state.
type interactiveState struct {
	chatRecovery             *chatRecovery // guarded by mu
	restartSuspended         bool          // daemon shutdown, distinct from a user stop
	preserveQueuedOnShutdown bool
	feedbackTurn             *feedbackTurn // guarded by mu; diagnostic state has its own mutex
	activity                 *turnActivity // guarded by mu; one handle per ordinary turn
	activityQueue            activityQueue // guarded by mu; follows pendingMessages
	// capabilityBriefSent flips after the capability brief has been
	// prepended to a prompt for this state (guarded by mu).
	capabilityBriefSent      bool
	toolBindingKey           string
	toolBrief                string
	toolEnvFingerprint       string
	resetCapabilityBrief     bool
	agentSession             AgentSession
	startError               error              // immutable outcome when backend startup failed
	contextPreparationCancel context.CancelFunc // cancels history/media preparation before Send
	steerContextCancel       context.CancelFunc // cancels background read for an in-flight steer
	platform                 Platform
	replyCtx                 any
	currentMessageID         string
	currentUserID            string
	currentReplyUserID       string // owner of the visible trigger; legacy /ps can change authorization without moving the reply
	currentSessionKey        string
	lastRecallProbeMessageID string
	lastRecallProbeAt        time.Time
	recallProbeInFlight      bool
	workspaceDir             string
	agent                    Agent
	sessionModel             string // model captured when a process-bound backend starts
	sessionModelProvider     string
	modelResumeID            string // failed model refresh may only retry this saved session
	mu                       sync.Mutex
	stopCh                   chan struct{}
	stopped                  bool
	stoppedByUser            bool
	turnCancelCh             chan struct{}
	turnCancelMessageID      string
	turnCancelClosed         bool
	discardTurnMessageID     string
	richCardCopy             RichCardCopy
	richCardCopyMessageID    string
	richCardCopySet          bool
	pending                  *pendingPermission
	pendingMessages          []queuedMessage // messages queued while session was busy
	approveAll               bool            // when true, auto-approve all permission requests for this session
	fromVoice                bool            // true if current turn originated from voice transcription
	sideText                 string
	deleteMode               *deleteModeState
	pendingProviderAdd       *pendingProviderAddState
	lastAutoCompressAt       time.Time
	lastAutoCompressTokens   int

	// steerMu makes a same-turn steer decision atomic with answer-profile
	// handoff. Code that needs both locks must acquire steerMu before mu; unlike
	// mu, steerMu may be held across the bounded backend steer RPC.
	steerMu            sync.Mutex
	contextSending     bool // ordinary input is being prepared or handed to the Agent
	steerWorkerRunning bool // one startup-supplement worker; never block the event reader on RPC

	// Unsolicited event reader: a background goroutine that consumes agent
	// events between user-initiated turns (e.g. background task completions).
	// Cancel unsolicitedCancel to stop the reader; wait on unsolicitedDone
	// to confirm it has exited before starting a new foreground turn.
	unsolicitedCancel context.CancelFunc // nil when no reader is running
	unsolicitedDone   chan struct{}      // closed when the reader goroutine exits

	// eventsNeedResync is true when buffered events should be drained before
	// the next turn (e.g. after an abnormal exit). Defaults to true (safe);
	// cleared to false only after a clean EventResult.
	eventsNeedResync bool

	// lastCompletedUserMessageTimeMs is the max platform user-message create time
	// (ms) for which an agent turn has finished with EventResult.
	lastCompletedUserMessageTimeMs int64
	// currentTurnUserMessageTimeMs is the UserMessageTimeMs for the in-flight
	// foreground turn (including a queued turn after EventResult).
	currentTurnUserMessageTimeMs int64
	// Ordinary supplements inherit the active turn's options. Defaults apply
	// when a new turn starts. Scheduled turns retain their independent receipt.
	activeAnswerProfile AnswerProfileName
	activeServiceTier   string
	activeScheduled     bool

	// Steer presentation handoff (issue #27). When a busy-session message is
	// appended to the in-flight turn via SteerableSession, the visible
	// presentation (reply context + lifecycle card) must transfer to the
	// newest trigger message. The steer initiator appends a record here after
	// the backend confirms acceptance; the event loop adopts it at the next
	// safe boundary. presentationOpen is owned by the event loop: it is true
	// only while the loop can still adopt handoffs for the current turn, so
	// an initiator that finds it false knows the turn already finalized.
	pendingHandoffs  []steerHandoff
	handoffSignal    chan struct{} // buffered(1); poked when a handoff is appended
	presentationOpen bool
	// deferredRestart is set by the local runtime API while an authorized Agent
	// turn is active. The event loop consumes it only after the Agent writer,
	// terminal presentation, and every already-queued turn have finished.
	deferredRestart        *RestartRequest
	restartAdmissionFenced bool
	restartTurnToken       string
	restartSessionSecret   string
	restartNoncePath       string
	// presentationGeneration increments on every adopted handoff. Async
	// operations snapshot it and re-check before mutating a card so late work
	// from an old generation cannot overwrite a redirected card.
	presentationGeneration uint64
}

// steerHandoff transfers ownership of the in-flight turn's presentation from
// the original trigger message/card to a newer steered message (issue #27).
type steerHandoff struct {
	feedbackText      string
	messageID         string
	platform          Platform
	replyCtx          any
	cardHandle        any          // successor card pre-created in "steering" phase; nil when not rich-card mode
	richCardCopy      RichCardCopy // locale copy resolved from the steered message text
	hasRichCardCopy   bool
	content           string
	fromVoice         bool
	userID            string
	userMessageTimeMs int64
}

// handoffSignalCh lazily creates the steer handoff signal channel.
// state.mu must be held by the caller.
func (s *interactiveState) handoffSignalChLocked() chan struct{} {
	if s.handoffSignal == nil {
		s.handoffSignal = make(chan struct{}, 1)
	}
	return s.handoffSignal
}

// latestUserMessageWatermarkLocked returns the highest UserMessageTimeMs among
// completed turns, the in-flight turn, and queued messages for this session.
// state.mu must be held by the caller.
func latestUserMessageWatermarkLocked(state *interactiveState) int64 {
	if state == nil {
		return 0
	}
	wm := state.lastCompletedUserMessageTimeMs
	if state.currentTurnUserMessageTimeMs > wm {
		wm = state.currentTurnUserMessageTimeMs
	}
	for _, q := range state.pendingMessages {
		if q.userMessageTimeMs > wm {
			wm = q.userMessageTimeMs
		}
	}
	return wm
}

type userMessageWatermarkSnapshot struct {
	maxMs       int64
	completedMs int64
	inFlightMs  int64
	queuedMaxMs int64
}

// userMessageWatermarkSnapshotLocked captures the per-source watermark values.
// state.mu must be held by the caller.
func userMessageWatermarkSnapshotLocked(state *interactiveState) userMessageWatermarkSnapshot {
	if state == nil {
		return userMessageWatermarkSnapshot{}
	}
	snap := userMessageWatermarkSnapshot{
		completedMs: state.lastCompletedUserMessageTimeMs,
		inFlightMs:  state.currentTurnUserMessageTimeMs,
	}
	for _, q := range state.pendingMessages {
		if q.userMessageTimeMs > snap.queuedMaxMs {
			snap.queuedMaxMs = q.userMessageTimeMs
		}
	}
	snap.maxMs = latestUserMessageWatermarkLocked(state)
	return snap
}

// acceptReason describes which accepted message makes an older create_time stale.
func (s userMessageWatermarkSnapshot) acceptReason() string {
	if s.maxMs <= 0 {
		return "none"
	}
	// Prefer the most specific active state when multiple sources tie.
	if s.inFlightMs == s.maxMs && s.inFlightMs > 0 {
		return "processing"
	}
	if s.queuedMaxMs == s.maxMs && s.queuedMaxMs > 0 {
		return "queued"
	}
	if s.completedMs == s.maxMs && s.completedMs > 0 {
		return "completed"
	}
	return "unknown"
}

func (e *Engine) logStaleUserMessageDropped(action string, msg *Message, interactiveKey string, snap userMessageWatermarkSnapshot) {
	if msg == nil {
		return
	}
	slog.Info("stale user message dropped: received from platform but create_time older than accepted watermark",
		"action", action,
		"platform", msg.Platform,
		"session", msg.SessionKey,
		"interactive_key", interactiveKey,
		"msg_id", msg.MessageID,
		"msg_create_time_ms", msg.UserMessageTimeMs,
		"watermark_ms", snap.maxMs,
		"watermark_reason", snap.acceptReason(),
		"watermark_processing_ms", snap.inFlightMs,
		"watermark_queued_max_ms", snap.queuedMaxMs,
		"watermark_completed_ms", snap.completedMs,
	)
	slog.Debug("stale user message dropped detail",
		"action", action,
		"msg_id", msg.MessageID,
		"msg_create_time_ms", msg.UserMessageTimeMs,
		"watermark_ms", snap.maxMs,
		"watermark_reason", snap.acceptReason(),
		"content_len", len(msg.Content),
	)
}

type pendingProviderAddState struct {
	phase            string // "preset" = waiting for API key; "other" = waiting for name api_key base_url [model]
	name             string
	baseURL          string
	model            string
	inviteURL        string
	codexWireAPI     string
	codexHTTPHeaders map[string]string
}

type deleteModeState struct {
	page        int
	selectedIDs map[string]struct{}
	phase       string
	hint        string
	result      string
}

// pendingPermission represents a permission request waiting for user response.
type pendingPermission struct {
	RequestID       string
	ToolName        string
	ToolInput       map[string]any
	InputPreview    string
	Questions       []UserQuestion // non-nil for AskUserQuestion
	Answers         map[int]string // collected answers keyed by question index
	CurrentQuestion int            // index of the question currently being asked
	Resolved        chan struct{}  // closed when user responds
	resolveOnce     sync.Once
}

func (s *interactiveState) stopSignal() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopCh == nil {
		s.stopCh = make(chan struct{})
		if s.stopped {
			close(s.stopCh)
		}
	}
	return s.stopCh
}

func (s *interactiveState) isStopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

func (s *interactiveState) markStopped() {
	s.markStoppedBy(false)
}

func (s *interactiveState) markStoppedBy(userStop bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	s.stopped = true
	s.stoppedByUser = userStop
	s.activity.phase("stopping")
	s.syncQueueActivityLocked()
	if !s.restartSuspended {
		s.chatRecovery.finish()
	}
	if !s.preserveQueuedOnShutdown {
		for _, q := range s.pendingMessages {
			q.chatRecovery.finish()
		}
	}
	if s.stopCh == nil {
		s.stopCh = make(chan struct{})
	}
	close(s.stopCh)
}

// silentTurnCancellationSignal is separate from stopCh because sessions that
// support CancelTurn remain reusable after a recalled trigger. The message ID
// scopes the signal to one turn so a later turn on the same session starts with
// a fresh channel.
func (s *interactiveState) silentTurnCancellationSignal(messageID string) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turnCancelCh == nil || s.turnCancelMessageID != messageID {
		s.turnCancelCh = make(chan struct{})
		s.turnCancelMessageID = messageID
		s.turnCancelClosed = false
	}
	if messageID != "" && s.discardTurnMessageID == messageID && !s.turnCancelClosed {
		close(s.turnCancelCh)
		s.turnCancelClosed = true
	}
	return s.turnCancelCh
}

func (s *interactiveState) cancelTurnSilently(messageID string) {
	if messageID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discardTurnMessageID = messageID
	if s.currentMessageID == messageID {
		s.chatRecovery.finish()
	}
	if s.turnCancelCh != nil && s.turnCancelMessageID == messageID && !s.turnCancelClosed {
		close(s.turnCancelCh)
		s.turnCancelClosed = true
	}
}

func (s *interactiveState) shouldDiscardTurn(messageID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return messageID != "" && s.discardTurnMessageID == messageID
}

func (s *interactiveState) setTurnRichCardCopy(messageID string, copy RichCardCopy) {
	s.mu.Lock()
	s.richCardCopy = copy
	s.richCardCopyMessageID = messageID
	s.richCardCopySet = true
	s.mu.Unlock()
}

func (s *interactiveState) turnRichCardCopy(messageID string) (RichCardCopy, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.richCardCopySet || s.richCardCopyMessageID != messageID {
		return RichCardCopy{}, false
	}
	return s.richCardCopy, true
}

// resolve safely closes the Resolved channel exactly once.
func (pp *pendingPermission) resolve() {
	pp.resolveOnce.Do(func() { close(pp.Resolved) })
}

func NewEngine(name string, ag Agent, platforms []Platform, sessionStorePath string, lang Language) *Engine {
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{
		name:                  name,
		agent:                 ag,
		platforms:             platforms,
		sessions:              NewSessionManager(sessionStorePath),
		ctx:                   ctx,
		cancel:                cancel,
		i18n:                  NewI18n(lang),
		attachmentSendEnabled: true,
		display:               DisplayCfg{Mode: "full", ThinkingMessages: true, ThinkingMaxLen: defaultThinkingMaxLen, ToolMaxLen: defaultToolMaxLen, ToolMessages: true, CardMode: "legacy"},
		commands:              NewCommandRegistry(),
		skills:                NewSkillRegistry(),
		aliases:               make(map[string]string),
		interactiveStates:     make(map[string]*interactiveState),
		sendWorkDirs:          make(map[string]string),
		platformReady:         make(map[Platform]bool),
		startedAt:             time.Now(),
		streamPreview:         DefaultStreamPreviewCfg(),
		references:            DefaultReferenceRenderCfg(),
		eventIdleTimeout:      defaultEventIdleTimeout,
		maxQueuedMessages:     defaultMaxQueuedMessages,
		busyMessageMode:       BusyMessageModeSteer,
		shell:                 defaultShell(),
		shellFlag:             defaultShellFlag(),
		pendingRestartTimeout: defaultPendingRestartTimeout,
	}
	for _, platform := range platforms {
		if binder, ok := platform.(ProjectBinder); ok {
			binder.BindProject(name)
		}
		if welcomeSource, ok := platform.(DirectWelcomeSource); ok {
			welcomeSource.SetDirectWelcomeCallbacks(DirectWelcomeCallbacks{
				WelcomeAllowed: func(userID string) bool {
					return !e.isCommandDisabledForUser(userID, "start")
				},
				HasPriorConversation: e.hasPriorDirectConversation,
				SendWelcome:          e.handleDirectWelcome,
			})
		}
	}

	if ag != nil {
		e.sessions.InvalidateForAgent(ag.Name())
	}

	if cp, ok := ag.(CommandProvider); ok {
		e.commands.SetAgentDirs(cp.CommandDirs())
	}
	if sp, ok := ag.(SkillProvider); ok {
		e.skills.SetDirs(sp.SkillDirs())
	}

	return e
}

// DefaultWorkspaceIdleTimeout is the default time a workspace can be idle
// before the reaper reclaims it.
const DefaultWorkspaceIdleTimeout = 15 * time.Minute

// SetMultiWorkspace enables multi-workspace mode for the engine.
func (e *Engine) SetMultiWorkspace(baseDir, bindingStorePath string) {
	e.multiWorkspace = true
	e.baseDir = baseDir
	e.workspaceBindings = NewWorkspaceBindingManager(bindingStorePath)
	e.workspacePool = newWorkspacePool(DefaultWorkspaceIdleTimeout)
	e.initFlows = make(map[string]*workspaceInitFlow)
	go e.runIdleReaper()
}

// SetWorkspaceIdleTimeout overrides the workspace idle reaper timeout.
// Must be called after SetMultiWorkspace. A zero value disables reaping.
func (e *Engine) SetWorkspaceIdleTimeout(d time.Duration) {
	if e.workspacePool != nil {
		e.workspacePool.mu.Lock()
		e.workspacePool.idleTimeout = d
		e.workspacePool.mu.Unlock()
	}
}

// SetWorkspaceInitAllowLocalPaths controls whether workspace init accepts
// existing local directories as targets. When false, init remains git-URL only.
func (e *Engine) SetWorkspaceInitAllowLocalPaths(allow bool) {
	e.workspaceInitAllowLocalPaths = allow
}

func (e *Engine) runIdleReaper() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-ticker.C:
			e.reapIdleWorkspaces()
		}
	}
}

func (e *Engine) reapIdleWorkspaces() {
	if e.workspacePool == nil {
		return
	}

	reaped := e.workspacePool.ReapIdle()
	if len(reaped) == 0 {
		return
	}

	reapedSet := make(map[string]struct{}, len(reaped))
	for _, ws := range reaped {
		reapedSet[ws] = struct{}{}
	}

	type cleanupTarget struct {
		key   string
		state *interactiveState
	}

	var targets []cleanupTarget
	e.interactiveMu.Lock()
	for key, state := range e.interactiveStates {
		if _, ok := reapedSet[state.workspaceDir]; ok {
			targets = append(targets, cleanupTarget{key: key, state: state})
		}
	}
	e.interactiveMu.Unlock()

	for _, target := range targets {
		e.cleanupInteractiveState(target.key, target.state)
	}
	for _, ws := range reaped {
		slog.Info("workspace idle-reaped", "workspace", ws)
	}
}

// SetHooks configures the lifecycle event hook manager.
func (e *Engine) SetHooks(hm *HookManager) {
	e.hooks = hm
	for _, platform := range e.platforms {
		if source, ok := platform.(CardActionHookSource); ok {
			var handler func(string, HookEvent) error
			if hm != nil {
				handler = hm.DispatchNamed
			}
			source.SetCardActionHandler(handler)
		}
		if source, ok := platform.(MessageObservationSource); ok {
			var observer func(HookEvent) error
			if hm.handlesEvent(HookEventMessageObserved) {
				observer = hm.EmitSync
			}
			source.SetMessageObserver(observer)
		}
	}
}

// SetShell configures the shell binary, flag, and shell profile used for exec.
func (e *Engine) SetShell(shell, flag, shellProfile string) {
	e.shell = shell
	e.shellFlag = flag
	e.shellProfile = shellProfile
}

func (e *Engine) SetSpeechConfig(cfg SpeechCfg) {
	e.speech = cfg
}

// SetTTSConfig configures the text-to-speech subsystem.
func (e *Engine) SetTTSConfig(cfg *TTSCfg) {
	e.tts = cfg
}

// SetTTSSaveFunc registers a callback that persists TTS mode changes.
func (e *Engine) SetTTSSaveFunc(fn func(mode string) error) {
	e.ttsSaveFunc = fn
}

// SetDisplayConfig overrides the default truncation settings.
func (e *Engine) SetDisplayConfig(cfg DisplayCfg) {
	e.displayMu.Lock()
	e.display = cloneDisplayCfg(cfg)
	e.displayMu.Unlock()
}

func cloneDisplayCfg(cfg DisplayCfg) DisplayCfg {
	if cfg.HistoryMaxLen != nil {
		limit := *cfg.HistoryMaxLen
		cfg.HistoryMaxLen = &limit
	}
	return cfg
}

func cloneStreamPreviewCfg(cfg StreamPreviewCfg) StreamPreviewCfg {
	cfg.DisabledPlatforms = append([]string(nil), cfg.DisabledPlatforms...)
	return cfg
}

// displayRuntimeSnapshot returns one immutable rendering configuration for a
// turn. Hot reloads affect the next turn rather than switching an in-flight
// reply between Rich Card and legacy paths.
func (e *Engine) displayRuntimeSnapshot() (DisplayCfg, StreamPreviewCfg) {
	e.displayMu.RLock()
	display := cloneDisplayCfg(e.display)
	preview := cloneStreamPreviewCfg(e.streamPreview)
	e.displayMu.RUnlock()
	return display, preview
}

func (e *Engine) updateDisplayConfig(update func(*DisplayCfg)) DisplayCfg {
	e.displayMu.Lock()
	update(&e.display)
	display := cloneDisplayCfg(e.display)
	e.displayMu.Unlock()
	return display
}

// SetInstantReply configures the immediate confirmation reply.
func (e *Engine) SetInstantReply(cfg InstantReplyCfg) {
	e.instantReply = cfg
}

// SetReferenceConfig configures local reference normalization/rendering.
func (e *Engine) SetReferenceConfig(cfg ReferenceRenderCfg) {
	e.references = normalizeReferenceRenderCfg(cfg)
}

// estimateTokensWithPendingAssistant is like estimateTokens but includes an assistant
// message not yet written to history (used at EventResult before AddHistory).
func estimateTokensWithPendingAssistant(entries []HistoryEntry, pendingAssistant string) int {
	// Heuristic: ~1 token per 4 characters in mixed English/Chinese.
	count := 0
	for _, h := range entries {
		count += len([]rune(h.Content))
	}
	if pendingAssistant != "" {
		count += len([]rune(pendingAssistant))
	}
	if count == 0 {
		return 0
	}
	return (count + 3) / 4
}

// SetAutoCompressConfig configures automatic context compression.
func (e *Engine) SetAutoCompressConfig(enabled bool, maxTokens int, minGap time.Duration) {
	e.autoCompressEnabled = enabled
	e.autoCompressMaxTokens = maxTokens
	if minGap <= 0 {
		minGap = 30 * time.Minute
	}
	e.autoCompressMinGap = minGap
}

// SetResetOnIdle configures automatic session rotation after prolonged inactivity.
// A zero or negative duration disables the behavior.
func (e *Engine) SetResetOnIdle(d time.Duration) {
	if d <= 0 {
		e.resetOnIdle = 0
		return
	}
	e.resetOnIdle = d
}

// SetShowContextIndicator is retained for source compatibility.
// Deprecated: context details are no longer rendered in reply footers.
func (*Engine) SetShowContextIndicator(bool) {}

// SetShowWorkdirIndicator is retained for source compatibility.
// Deprecated: work directories are no longer rendered in reply footers.
func (*Engine) SetShowWorkdirIndicator(bool) {}

// SetReplyFooterEnabled is the master toggle for the per-turn reply footer.
// When false, no footer is emitted.
func (e *Engine) SetReplyFooterEnabled(show bool) {
	e.replyFooterEnabled = show
}

// SetFilterExternalSessions controls whether /list, /switch, /delete, etc.
// hide sessions created by direct CLI usage in the same work_dir.
// Default false = show all sessions from the agent.
func (e *Engine) SetFilterExternalSessions(v bool) {
	e.filterExternalSessions = v
}

func (e *Engine) SetWebSetupFunc(fn func() (int, string, bool, error)) { e.webSetupFunc = fn }
func (e *Engine) SetWebStatusFunc(fn func() string)                    { e.webStatusFunc = fn }

func (e *Engine) platformNames() []string {
	seen := make(map[string]bool, len(e.platforms))
	names := make([]string, 0, len(e.platforms))
	for _, platform := range e.platforms {
		name := platform.Name()
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (e *Engine) SetSkipGit(skipGit bool) {
	e.skipGit = skipGit
}

// SetInjectSender controls whether sender identity (platform and user ID) is
// prepended to each message before forwarding it to the agent. When enabled,
// the agent receives a preamble line like:
//
//	[codex-on-lark sender_id=ou_abc123 platform=feishu]
//
// This allows the agent to identify who sent the message and adjust behavior
// accordingly (e.g. personal task views, role-based access control).
func (e *Engine) SetInjectSender(v bool) {
	e.injectSender = v
}

// SetCapabilityBrief wires the unified capability primer built at bootstrap
// (BuildAgentCapabilityBrief). Must be called before Start.
func (e *Engine) SetCapabilityBrief(brief string) {
	e.capabilityBrief = strings.TrimSpace(brief)
}

// buildCapabilityPrompt prepends the capability brief exactly once per
// engine session state, so every conversation learns what this deployment
// can be configured to do without paying the tokens on every turn.
func (e *Engine) buildCapabilityPrompt(state *interactiveState, content string) string {
	if state == nil {
		return content
	}
	brief := strings.TrimRight(e.capabilityBrief, "\n")
	state.mu.Lock()
	toolBrief := strings.TrimSpace(state.toolBrief)
	if brief == "" && toolBrief == "" {
		state.mu.Unlock()
		return content
	}
	sent := state.capabilityBriefSent
	state.capabilityBriefSent = true
	state.mu.Unlock()
	if sent {
		return content
	}
	var parts []string
	if brief != "" {
		parts = append(parts, brief)
		if local := strings.TrimSpace(e.localStateBrief()); local != "" {
			parts = append(parts, local)
		}
	}
	if toolBrief != "" {
		parts = append(parts, toolBrief)
	}
	return strings.Join(parts, "\n") + "\n\n" + content
}

// SetAttachmentSendEnabled controls whether side-channel image/file delivery is allowed.
func (e *Engine) SetAttachmentSendEnabled(v bool) {
	e.attachmentSendEnabled = v
}

func (e *Engine) SetLanguageSaveFunc(fn func(Language) error) {
	e.i18n.SetSaveFunc(fn)
}

func (e *Engine) SetProviderSaveFunc(fn func(providerName string) error) {
	e.providerSaveFunc = fn
}

func (e *Engine) SetProviderAddSaveFunc(fn func(ProviderConfig) error) {
	e.providerAddSaveFunc = fn
}

func (e *Engine) SetProviderRemoveSaveFunc(fn func(string) error) {
	e.providerRemoveSaveFunc = fn
}

func (e *Engine) SetProviderModelSaveFunc(fn func(providerName, model string) error) {
	e.providerModelSaveFunc = fn
}

func (e *Engine) SetProviderRefsSaveFunc(fn func(refs []string) error) {
	e.providerRefsSaveFunc = fn
}

func (e *Engine) SetListGlobalProvidersFunc(fn func(agentType string) ([]ProviderConfig, error)) {
	e.listGlobalProvidersFunc = fn
}

func (e *Engine) SetModelSaveFunc(fn func(model string) error) {
	e.modelSaveFunc = fn
}

// AddPlatform appends a platform to the engine after construction.
// The platform is started and wired during the next Engine.Start call,
// or if the engine is already running, it is started immediately.
func (e *Engine) AddPlatform(p Platform) {
	e.platforms = append(e.platforms, p)
}

func (e *Engine) SetCronScheduler(cs *CronScheduler) {
	e.cronScheduler = cs
}

func (e *Engine) SetTimerScheduler(ts *TimerScheduler) {
	e.timerScheduler = ts
}

func (e *Engine) SetHeartbeatScheduler(hs *HeartbeatScheduler) {
	e.heartbeatScheduler = hs
}

func (e *Engine) SetCommandSaveAddFunc(fn func(name, description, prompt, exec, workDir string) error) {
	e.commandSaveAddFunc = fn
}

func (e *Engine) SetCommandSaveDelFunc(fn func(name string) error) {
	e.commandSaveDelFunc = fn
}

func (e *Engine) SetDisplaySaveFunc(fn func(mode *string, thinkingMessages *bool, thinkingMaxLen, toolMaxLen *int, toolMessages *bool) error) {
	e.displaySaveFunc = fn
}

// ConfigReloadResult describes what was updated by a config reload.
type ConfigReloadResult struct {
	DisplayUpdated    bool
	ProvidersUpdated  int
	CommandsUpdated   int
	ChatModelsUpdated int
}

func (e *Engine) ReloadChatModels() (int, error) {
	if e.projectState == nil {
		return 0, nil
	}
	return e.projectState.ReloadChatModels()
}

func (e *Engine) SetConfigReloadFunc(fn func() (*ConfigReloadResult, error)) {
	e.configReloadFunc = fn
}

// GetAgent returns the engine's agent (for type assertions like ProviderSwitcher).
func (e *Engine) GetAgent() Agent {
	return e.agent
}

// GetSessions returns the Engine's session manager (for testing).
func (e *Engine) GetSessions() *SessionManager {
	return e.sessions
}

// AddCommand registers a custom slash command.
func (e *Engine) AddCommand(name, description, prompt, exec, workDir, source string) {
	e.commands.Add(name, description, prompt, exec, workDir, source)
}

// ClearCommands removes all commands from the given source.
func (e *Engine) ClearCommands(source string) {
	e.commands.ClearSource(source)
}

// AddAlias registers a command alias.
func (e *Engine) AddAlias(name, command string) {
	e.aliasMu.Lock()
	defer e.aliasMu.Unlock()
	e.aliases[name] = command
}

func (e *Engine) SetAliasSaveAddFunc(fn func(name, command string) error) {
	e.aliasSaveAddFunc = fn
}

func (e *Engine) SetAliasSaveDelFunc(fn func(name string) error) {
	e.aliasSaveDelFunc = fn
}

// ClearAliases removes all aliases (for config reload).
func (e *Engine) ClearAliases() {
	e.aliasMu.Lock()
	defer e.aliasMu.Unlock()
	e.aliases = make(map[string]string)
}

// resolveDisabledCmds resolves a list of command names (including "*" wildcard)
// to a set of canonical command IDs.
func resolveDisabledCmds(cmds []string) map[string]bool {
	m := make(map[string]bool, len(cmds))
	for _, c := range cmds {
		c = strings.ToLower(strings.TrimPrefix(c, "/"))
		if c == "*" {
			for _, bc := range builtinCommands {
				m[bc.id] = true
			}
			return m
		}
		if id := matchPrefix(c, builtinCommands); id != "" {
			m[id] = true
		} else {
			m[c] = true
		}
	}
	return m
}

// GetDisabledCommands returns the list of disabled command IDs for this project.
func (e *Engine) GetDisabledCommands() []string {
	e.userRolesMu.RLock()
	defer e.userRolesMu.RUnlock()
	out := make([]string, 0, len(e.disabledCmds))
	for k := range e.disabledCmds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// SetDisabledCommands sets the list of command IDs that are disabled for this project.
func (e *Engine) SetDisabledCommands(cmds []string) {
	e.userRolesMu.Lock()
	defer e.userRolesMu.Unlock()
	e.disabledCmds = resolveDisabledCmds(cmds)
}

// SetUserRoles configures per-user role-based policies. Pass nil to disable.
func (e *Engine) SetUserRoles(urm *UserRoleManager) {
	e.userRolesMu.Lock()
	defer e.userRolesMu.Unlock()
	if e.userRoles != nil {
		e.userRoles.Stop()
	}
	e.userRoles = urm
}

// SetAdminFrom sets the admin allowlist for privileged commands.
// "*" means all users who pass allow_from are admins.
// Empty string means privileged commands are denied for everyone.
func (e *Engine) SetAdminFrom(adminFrom string) {
	e.userRolesMu.Lock()
	e.adminFrom = strings.TrimSpace(adminFrom)
	af := e.adminFrom
	shellDisabled := e.disabledCmds["shell"]
	e.userRolesMu.Unlock()
	if af == "" && !shellDisabled {
		slog.Warn("admin_from is not set — privileged commands (/shell, /show, /dir, /restart, /upgrade) are blocked. "+
			"Set admin_from in config to enable them, or use disabled_commands to hide them.",
			"project", e.name)
	}
}

// isPrivilegedCommandInvocation extends the static privileged command list to
// subcommands that mutate shared configuration or install shell execution.
// Read-only model queries remain available to ordinary members.
func isPrivilegedCommandInvocation(cmdID string, args []string) bool {
	if cmdID == "model" {
		return len(args) > 1 && strings.EqualFold(args[0], "default")
	}
	definition, ok := builtinCommandByID(cmdID)
	if !ok {
		return false
	}
	if definition.admin {
		return true
	}
	if len(args) == 0 || len(definition.privilegedWhen) == 0 {
		return false
	}
	resolved := matchSubCommand(strings.ToLower(args[0]), definition.subcommands)
	for _, privileged := range definition.privilegedWhen {
		if resolved == privileged {
			return true
		}
	}
	return false
}

// isAdmin checks whether the given user ID is authorized for privileged commands.
// Unlike AllowList, empty adminFrom means deny-all (fail-closed).
func (e *Engine) isAdmin(userID string) bool {
	e.userRolesMu.RLock()
	af := e.adminFrom
	e.userRolesMu.RUnlock()
	if af == "" {
		return false
	}
	if af == "*" {
		return true
	}
	for _, id := range strings.Split(af, ",") {
		if strings.EqualFold(strings.TrimSpace(id), userID) {
			return true
		}
	}
	return false
}

// agentTurnStateForCredential resolves a cryptographic turn capability without
// accepting a client-selected project, session, user, or platform route.
func (e *Engine) agentTurnStateForCredential(credential string) (*interactiveState, string) {
	if !validAgentTurnToken(credential) {
		return nil, ""
	}
	e.interactiveMu.Lock()
	states := make([]*interactiveState, 0, len(e.interactiveStates))
	for _, state := range e.interactiveStates {
		states = append(states, state)
	}
	e.interactiveMu.Unlock()
	for _, state := range states {
		if state == nil {
			continue
		}
		state.steerMu.Lock()
		state.mu.Lock()
		matched := sameAgentTurnToken(credential, state.restartTurnToken)
		sessionKey := state.currentSessionKey
		state.mu.Unlock()
		state.steerMu.Unlock()
		if matched && sessionKey != "" {
			return state, sessionKey
		}
	}
	return nil, ""
}

// RequestDeferredRestart records a restart lifecycle action against the exact
// active Agent turn proven by credential. User, platform, project, and session
// all come from trusted Engine state; the local client supplies no routing or
// identity and the user must pass the chat /restart admin_from gate.
func (e *Engine) RequestDeferredRestart(credential string) (RestartRequest, error) {
	credential = strings.TrimSpace(credential)
	state, sessionKey := e.agentTurnStateForCredential(credential)
	if state == nil {
		return RestartRequest{}, ErrDeferredRestartCredentialInvalid
	}

	_, sessions := e.sessionContextForKey(sessionKey)
	if sessions == nil {
		return RestartRequest{}, ErrDeferredRestartNoActiveTurn
	}
	session := sessions.GetOrCreateActive(sessionKey)

	state.steerMu.Lock()
	defer state.steerMu.Unlock()
	state.mu.Lock()
	defer state.mu.Unlock()
	if !sameAgentTurnToken(credential, state.restartTurnToken) || state.currentSessionKey != sessionKey {
		return RestartRequest{}, ErrDeferredRestartCredentialInvalid
	}
	if !state.presentationOpen || state.stopped || state.agentSession == nil || !state.agentSession.Alive() || !session.Busy() {
		return RestartRequest{}, ErrDeferredRestartNoActiveTurn
	}
	if !e.isAdmin(state.currentUserID) {
		return RestartRequest{}, ErrDeferredRestartUnauthorized
	}
	if state.deferredRestart != nil {
		return RestartRequest{}, ErrDeferredRestartAlreadyPending
	}
	if state.restartAdmissionFenced {
		return RestartRequest{}, ErrDeferredRestartNoActiveTurn
	}
	if state.platform == nil || strings.TrimSpace(state.platform.Name()) == "" {
		return RestartRequest{}, ErrDeferredRestartNoActiveTurn
	}

	if !e.updates().reserveRestart() {
		return RestartRequest{}, ErrDeferredRestartAlreadyPending
	}
	req := RestartRequest{SessionKey: sessionKey, Platform: state.platform.Name()}
	state.deferredRestart = &req
	// Freeze the accepted-message set at the scheduling boundary. Messages
	// already in pendingMessages still drain, while later messages cannot starve
	// the restart or begin a turn in the unlock-to-RestartCh handoff window.
	state.restartAdmissionFenced = true
	return req, nil
}

func takeDeferredRestart(state *interactiveState) *RestartRequest {
	if state == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	req := state.deferredRestart
	if req != nil {
		state.restartAdmissionFenced = true
	}
	state.deferredRestart = nil
	return req
}

func (e *Engine) restartAdmissionFenced(interactiveKey string) bool {
	e.interactiveMu.Lock()
	state := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if state == nil {
		return false
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.restartAdmissionFenced
}

func (e *Engine) dispatchDeferredRestartAfterDrain(state *interactiveState, session *Session, unlocked *bool) bool {
	restart := takeDeferredRestart(state)
	if restart == nil {
		return false
	}
	if !*unlocked {
		session.Unlock()
		*unlocked = true
	}
	e.queueDeferredRestart(restart)
	return true
}

func (e *Engine) queueDeferredRestart(req *RestartRequest) {
	if req == nil {
		return
	}
	if e.queueReservedRestart(*req) {
		slog.Info("deferred Agent restart queued", "platform", req.Platform, "session", req.SessionKey)
	} else {
		// A process-wide restart is already queued. Coalescing is sufficient: the
		// first request will restart this same process, and blocking here could
		// strand a completed Agent goroutine during shutdown.
		slog.Info("deferred Agent restart coalesced with existing restart", "platform", req.Platform, "session", req.SessionKey)
	}
}

// SetBannedWords replaces the banned words list.
func (e *Engine) SetBannedWords(words []string) {
	e.bannedMu.Lock()
	defer e.bannedMu.Unlock()
	lower := make([]string, len(words))
	for i, w := range words {
		lower[i] = strings.ToLower(w)
	}
	e.bannedWords = lower
}

// SetRateLimitCfg configures per-session message rate limiting.
// It stops the previous rate limiter's background goroutine before replacing it.
func (e *Engine) SetRateLimitCfg(cfg RateLimitCfg) {
	if e.rateLimiter != nil {
		e.rateLimiter.Stop()
	}
	e.rateLimiter = NewRateLimiter(cfg.MaxMessages, cfg.Window)
}

// SetOutgoingRateLimitCfg configures per-platform outgoing message throttling.
func (e *Engine) SetOutgoingRateLimitCfg(defaults OutgoingRateLimitCfg, overrides map[string]OutgoingRateLimitCfg) {
	e.outgoingRL = NewOutgoingRateLimiter(defaults, overrides)
}

// checkRateLimit returns true if the message is allowed, false if rate-limited.
// It checks per-user role-based limits first, then falls back to the global limiter.
func (e *Engine) checkRateLimit(msg *Message) bool {
	e.userRolesMu.RLock()
	urm := e.userRoles
	e.userRolesMu.RUnlock()

	// Try role-specific rate limit first
	if urm != nil {
		// Use userID if available, else fall back to sessionKey for unidentified users.
		// NOTE: sessionKey fallback means anonymous users get separate buckets per
		// session, which is less strict than per-user limiting. Platforms should
		// provide UserID for effective rate limiting.
		rateKey := msg.UserID
		if rateKey == "" {
			rateKey = msg.SessionKey
			slog.Debug("rate limit: no UserID, falling back to sessionKey", "session_key", msg.SessionKey)
		}
		allowed, handled := urm.AllowRate(rateKey)
		if handled {
			return allowed
		}
		// Role has no rate_limit config — fall through to global, keyed by user
	}
	// Global rate limiter
	if e.rateLimiter == nil {
		return true
	}
	// When users config active: key by userID (per-user); otherwise sessionKey (legacy)
	key := msg.SessionKey
	if urm != nil && msg.UserID != "" {
		key = msg.UserID
	}
	return e.rateLimiter.Allow(key)
}

// SetStreamPreviewCfg configures the streaming preview behavior.
func (e *Engine) SetStreamPreviewCfg(cfg StreamPreviewCfg) {
	e.displayMu.Lock()
	e.streamPreview = cloneStreamPreviewCfg(cfg)
	e.displayMu.Unlock()
}

// SetMaxTurnTime sets an absolute wall-clock limit on how long a single agent turn
// may run. Unlike SetEventIdleTimeout (which resets on every event), this timer is
// not reset by tool-call activity. When it fires, the session is terminated and the
// user is notified. A value of 0 disables the limit (default).
//
// This is the primary mitigation for #1091: long-running bash commands that generate
// periodic tool events keep the idle timer alive indefinitely; the turn timer caps them.
func (e *Engine) SetMaxTurnTime(d time.Duration) {
	e.maxTurnTime = d
}

// SetEventIdleTimeout sets the maximum time to wait between consecutive agent events.
// 0 disables the timeout entirely.
func (e *Engine) SetEventIdleTimeout(d time.Duration) {
	e.eventIdleTimeout = d
}

// SetMaxQueuedMessages sets the per-session message queue depth.
// Values <= 0 are ignored.
func (e *Engine) SetMaxQueuedMessages(n int) {
	if n > 0 {
		e.maxQueuedMessages = n
	}
}

// SetBusyMessageMode sets the busy-session message policy: "queue" or
// "steer". Unrecognized values are ignored (the safe default stays "queue").
func (e *Engine) SetBusyMessageMode(mode string) {
	switch mode {
	case BusyMessageModeQueue, BusyMessageModeSteer:
		e.busyMessageMode = mode
	}
}

func (e *Engine) SetRelayManager(rm *RelayManager) {
	e.relayManager = rm
}

func (e *Engine) RelayManager() *RelayManager {
	return e.relayManager
}

func (e *Engine) SetDirHistory(dh *DirHistory) {
	e.dirHistory = dh
}

func (e *Engine) SetBaseWorkDir(dir string) {
	e.baseWorkDir = dir
}

func (e *Engine) SetProjectStateStore(store *ProjectStateStore) {
	e.projectState = store
}

func (e *Engine) SetDataDir(dir string) {
	e.dataDir = dir
	e.feedbackMu.Lock()
	if e.feedbackEnabled {
		e.loadFeedbackStateLocked()
	}
	e.feedbackMu.Unlock()
}

// RemoveCommand removes a custom command by name. Returns false if not found.
func (e *Engine) RemoveCommand(name string) bool {
	return e.commands.Remove(name)
}

func (e *Engine) ProjectName() string {
	return e.name
}

// ListSkills returns all discovered skills for this engine's project.
func (e *Engine) ListSkills() []*Skill {
	return e.skills.ListAll()
}

// SkillDirs returns the configured skill directories for this engine.
func (e *Engine) SkillDirs() []string {
	return e.skills.Dirs()
}

// AgentTypeName returns the agent type name (e.g. "claudecode", "codex").
func (e *Engine) AgentTypeName() string {
	if e.agent != nil {
		return e.agent.Name()
	}
	return ""
}

// ActiveSessionKeys returns the session keys of all active interactive sessions.
func (e *Engine) ActiveSessionKeys() []string {
	e.interactiveMu.Lock()
	defer e.interactiveMu.Unlock()
	var keys []string
	for key, state := range e.interactiveStates {
		if state.platform != nil {
			keys = append(keys, key)
		}
	}
	return keys
}

// ValidatePersistentProactiveTarget lets platforms reject session keys that
// work only while an ephemeral transport is connected. Missing or legacy
// platform prefixes preserve the prior behavior; the execution path will keep
// producing its existing, more specific platform-resolution error.
func (e *Engine) ValidatePersistentProactiveTarget(sessionKey string) error {
	platform, _, resolvedSessionKey, err := e.resolvePlatformSessionTarget(sessionKey)
	if err != nil {
		return nil
	}
	if validator, ok := platform.(PersistentProactiveTargetValidator); ok {
		if err := validator.ValidatePersistentProactiveTarget(resolvedSessionKey); err != nil {
			return err
		}
	}
	if requirer, ok := platform.(PersistentReplyTargetRequirer); ok && requirer.RequiresPersistentReplyTarget(resolvedSessionKey) {
		if e.sessions.GetReplyTarget(resolvedSessionKey) == nil {
			return fmt.Errorf("%w: session %q has no persisted reply target", ErrPersistentProactiveDeliveryUnsupported, resolvedSessionKey)
		}
		_, err = e.reconstructReplyContext(platform, resolvedSessionKey)
		return err
	}
	return nil
}

// PersistentProactiveTargetSupport returns the API-facing support flag and a
// human-readable reason without mutating platform or scheduler state.
func (e *Engine) PersistentProactiveTargetSupport(sessionKey string) (bool, string) {
	if err := e.ValidatePersistentProactiveTarget(sessionKey); err != nil {
		return false, err.Error()
	}
	return true, ""
}

// resolvePlatformSessionTarget maps a persisted or explicit session key to the
// platform that owns it. Ordinary adapters use their literal name, workspace
// sessions may carry that name after a path prefix, and multiplexing adapters
// can claim external key shapes through SessionKeyTargetMatcher.
func (e *Engine) resolvePlatformSessionTarget(sessionKey string) (Platform, string, string, error) {
	resolvedSessionKey := sessionKey
	platformName := extractPlatformName(sessionKey)
	var targetPlatform Platform
	for _, platform := range e.platforms {
		if platform.Name() == platformName {
			targetPlatform = platform
			break
		}
	}
	if targetPlatform == nil {
		for _, platform := range e.platforms {
			needle := ":" + platform.Name() + ":"
			if idx := strings.Index(sessionKey, needle); idx >= 0 {
				targetPlatform = platform
				platformName = platform.Name()
				resolvedSessionKey = sessionKey[idx+1:]
				break
			}
		}
	}
	if targetPlatform == nil {
		for _, platform := range e.platforms {
			matcher, ok := platform.(SessionKeyTargetMatcher)
			if ok && matcher.MatchesSessionKey(sessionKey) {
				targetPlatform = platform
				break
			}
		}
	}
	if targetPlatform == nil {
		return nil, platformName, resolvedSessionKey, fmt.Errorf("platform %q not found for session %q", platformName, sessionKey)
	}
	return targetPlatform, platformName, resolvedSessionKey, nil
}

func (e *Engine) rememberReplyTarget(platform Platform, msg *Message) {
	if platform == nil || msg == nil || strings.TrimSpace(msg.SessionKey) == "" || msg.ReplyCtx == nil {
		return
	}
	snapshotter, ok := platform.(ReplyContextSnapshotter)
	if !ok {
		return
	}
	data, err := snapshotter.SnapshotReplyCtx(msg.ReplyCtx)
	if err != nil {
		if !errors.Is(err, ErrNotSupported) {
			slog.Warn("reply target snapshot failed", "platform", platform.Name(), "session", msg.SessionKey, "error", err)
		}
		return
	}
	e.sessions.UpdateReplyTarget(msg.SessionKey, PersistentReplyTarget{Platform: platform.Name(), Data: data})
}

func (e *Engine) reconstructReplyContext(platform Platform, sessionKey string) (any, error) {
	if platform == nil {
		return nil, fmt.Errorf("reply target platform is nil")
	}
	if target := e.sessions.GetReplyTarget(sessionKey); target != nil {
		if target.Platform != platform.Name() {
			return nil, fmt.Errorf("persisted reply target platform %q does not match %q", target.Platform, platform.Name())
		}
		snapshotter, ok := platform.(ReplyContextSnapshotter)
		if !ok {
			return nil, fmt.Errorf("platform %q cannot restore its persisted reply target", platform.Name())
		}
		replyCtx, err := snapshotter.RestoreReplyCtx(target.Data)
		if err != nil {
			return nil, fmt.Errorf("restore persisted reply target: %w", err)
		}
		return replyCtx, nil
	}
	reconstructor, ok := platform.(ReplyContextReconstructor)
	if !ok {
		return nil, fmt.Errorf("platform %q does not support proactive messaging", platform.Name())
	}
	return reconstructor.ReconstructReplyCtx(sessionKey)
}

type scheduledJobSpec struct {
	historyRun      *scheduledRun
	kind            string
	hookEvent       HookEventType
	id              string
	sessionKey      string
	prompt          string
	model           string
	serviceTier     string
	backend         string
	reasoningEffort string
	workDir         string
	description     string
	mode            string
	mute            bool
	silent          bool
	newSession      bool
	requireResponse bool
	runTitle        string
	shell           scheduledShellSpec
}

// scheduledTurnResult belongs to one scheduled turn, not its reused session or
// the ordinary messages drained after it. Only the synchronous turn processor
// writes it; the scheduler reads it after that processor returns.
type scheduledTurnResult struct {
	historyRun *scheduledRun
	completed  bool
	err        error
	progress   *scheduledProgress
}

func (r *scheduledTurnResult) complete(err error) {
	if r == nil || r.completed {
		return
	}
	r.completed = true
	r.err = err
	r.progress.finish(err)
}

func (r *scheduledTurnResult) result() error {
	if !r.completed {
		return errors.New("scheduled agent turn ended without a terminal result")
	}
	return r.err
}

// ExecuteCronJob runs a recurring job through the shared scheduled-message
// lifecycle while preserving cron-specific shell, notification, and response
// requirements.
func (e *Engine) ExecuteCronJob(job *CronJob) error {
	return e.executeCronJob(job, nil)
}

func (e *Engine) executeCronJob(job *CronJob, run *scheduledRun) error {
	if err := validateCronBackend(job); err != nil {
		return err
	}
	silent := false
	newSession := job.UsesNewSessionPerRun()
	if e.cronScheduler != nil {
		silent = e.cronScheduler.IsSilent(job)
		newSession = e.cronScheduler.UsesNewSession(job)
	}
	if job.Backend != "" && !newSession {
		return fmt.Errorf("backend requires session_mode=new_per_run to isolate the task from ordinary chat")
	}
	return e.executeScheduledJob(scheduledJobSpec{
		backend:         strings.TrimSpace(job.Backend),
		historyRun:      run,
		kind:            "cron",
		hookEvent:       HookEventCronTriggered,
		id:              job.ID,
		sessionKey:      job.SessionKey,
		prompt:          job.Prompt,
		model:           strings.TrimSpace(job.Model),
		reasoningEffort: strings.ToLower(strings.TrimSpace(job.ReasoningEffort)),
		serviceTier:     strings.TrimSpace(job.ServiceTier),
		workDir:         job.WorkDir,
		description:     job.Description,
		mode:            job.Mode,
		mute:            job.Mute,
		silent:          silent,
		newSession:      newSession,
		requireResponse: true,
		runTitle:        cronRunTitle(job),
		shell: scheduledShellSpec{
			historyRun:   run,
			command:      job.Exec,
			workDir:      job.WorkDir,
			timeout:      job.ExecutionTimeout(),
			shell:        e.shell,
			shellFlag:    e.shellFlag,
			shellProfile: e.shellProfile,
		},
	})
}

// ExecuteTimerJob runs a one-shot job through the same scheduled-message
// lifecycle, with timer-specific shell defaults and no cron response contract.
func (e *Engine) ExecuteTimerJob(job *TimerJob) error {
	return e.executeTimerJob(job, nil)
}

func (e *Engine) executeTimerJob(job *TimerJob, run *scheduledRun) error {
	silent := false
	newSession := job.UsesNewSessionPerRun()
	if e.timerScheduler != nil {
		silent = e.timerScheduler.IsSilent(job)
		newSession = e.timerScheduler.UsesNewSession(job)
	}
	return e.executeScheduledJob(scheduledJobSpec{
		historyRun:  run,
		kind:        "timer",
		hookEvent:   HookEventTimerTriggered,
		id:          job.ID,
		sessionKey:  job.SessionKey,
		prompt:      job.Prompt,
		workDir:     job.WorkDir,
		description: job.Description,
		mode:        job.Mode,
		mute:        job.Mute,
		silent:      silent,
		newSession:  newSession,
		runTitle:    timerRunTitle(job),
		shell: scheduledShellSpec{
			historyRun: run,
			command:    job.Exec,
			workDir:    job.WorkDir,
			timeout:    job.ExecutionTimeout(),
			shell:      defaultShell(),
			shellFlag:  defaultShellFlag(),
		},
	})
}

// executeScheduledJob owns the shared Cron/Timer platform resolution,
// proactive target, notification, workspace, session, and prompt lifecycle.
func (e *Engine) executeScheduledJob(spec scheduledJobSpec) (result error) {
	finishWork, workErr := e.beginUpdateWork()
	if workErr != nil {
		return workErr
	}
	defer finishWork()
	progress := newScheduledProgress(e.hooks, spec)
	defer func() { progress.finish(result) }()

	e.hooks.Emit(HookEvent{
		Event:      spec.hookEvent,
		SessionKey: spec.sessionKey,
		Content:    spec.prompt,
		Extra:      map[string]any{"job_id": spec.id, "job_description": spec.description},
	})

	targetPlatform, platformName, sessionKey, err := e.resolvePlatformSessionTarget(spec.sessionKey)
	if err != nil {
		return err
	}

	runSessionKey := sessionKey
	var replyCtx any
	var replyErr error
	if !spec.mute {
		if resolver, ok := targetPlatform.(CronReplyTargetResolver); ok {
			resolvedSessionKey, resolvedReplyCtx, resolveErr := resolver.ResolveCronReplyTarget(sessionKey, spec.runTitle)
			if resolveErr != nil {
				if !errors.Is(resolveErr, ErrNotSupported) {
					return fmt.Errorf("resolve %s reply target: %w", spec.kind, resolveErr)
				}
			} else {
				if resolvedSessionKey != "" {
					runSessionKey = resolvedSessionKey
				}
				if resolvedReplyCtx != nil {
					replyCtx = resolvedReplyCtx
				}
			}
		}
	}
	if replyCtx == nil {
		replyCtx, replyErr = e.reconstructReplyContext(targetPlatform, runSessionKey)
		if replyErr != nil {
			return fmt.Errorf("reconstruct reply context: %w", replyErr)
		}
	}

	effectivePlatform := targetPlatform
	if spec.mute {
		effectivePlatform = &mutePlatform{targetPlatform}
	}
	if !spec.mute && !spec.silent {
		description := spec.description
		if description == "" {
			if spec.shell.command != "" {
				description = truncateStr(spec.shell.command, 40)
			} else {
				description = truncateStr(spec.prompt, 40)
			}
		}
		e.send(targetPlatform, replyCtx, fmt.Sprintf("⏰ %s", description))
	}

	if spec.shell.command != "" {
		return e.executeScheduledShell(effectivePlatform, replyCtx, spec.shell)
	}

	content := spec.prompt
	if strings.HasPrefix(content, "/") {
		parts := strings.Fields(content)
		if len(parts) > 0 {
			command := strings.ToLower(strings.TrimPrefix(parts[0], "/"))
			if skill := e.skills.Resolve(command); skill != nil {
				content = BuildSkillInvocationPrompt(skill, parts[1:])
			}
		}
	}

	msg := &Message{
		SessionKey:              sessionKey,
		Platform:                platformName,
		UserID:                  spec.kind,
		UserName:                spec.kind,
		Content:                 content,
		ReplyCtx:                replyCtx,
		ModeOverride:            spec.mode,
		ModelOverride:           spec.model,
		ReasoningEffortOverride: spec.reasoningEffort,
		ServiceTierOverride:     spec.serviceTier,
		scheduledResult:         &scheduledTurnResult{progress: progress, historyRun: spec.historyRun},
	}

	agent := e.agent
	sessions := e.sessions
	workspaceDir := ""
	if e.multiWorkspace {
		channelID := extractChannelID(sessionKey)
		if channelID != "" {
			workspace, _, resolveErr := e.resolveWorkspace(targetPlatform, channelID)
			if resolveErr == nil && workspace != "" {
				wsAgent, wsSessions, _, effectiveDir, contextErr := e.workspaceContext(workspace, sessionKey)
				if contextErr == nil {
					agent = wsAgent
					sessions = wsSessions
					workspaceDir = effectiveDir
				}
			}
		}
	}
	if spec.workDir != "" {
		wsAgent, wsSessions, workspaceErr := e.getOrCreateWorkspaceAgent(spec.workDir)
		if workspaceErr == nil {
			agent = wsAgent
			sessions = wsSessions
			workspaceDir = spec.workDir
		} else {
			slog.Warn(spec.kind+": workspace agent creation failed, using global",
				"work_dir", spec.workDir, "session_key", sessionKey, "error", workspaceErr)
		}
	}

	if spec.backend != "" {
		agent, err = agentWithSessionBackend(agent, spec.backend)
		if err != nil {
			return err
		}
	}

	lockKey := sessionKey
	interactiveKey := sessionKey
	ccSessionKey := sessionKey
	var session *Session
	if spec.newSession {
		if scope := e.chatKey(sessionKey); scope != "" && runSessionKey != sessionKey {
			if err := e.sessions.UpdateChatKey(runSessionKey, scope); err != nil {
				return fmt.Errorf("save scheduled chat scope: %w", err)
			}
		}
		msg.SessionKey = runSessionKey
		lockKey = runSessionKey
		ccSessionKey = runSessionKey
		session = sessions.NewSideSession(runSessionKey, spec.kind+"-"+spec.id)
		interactiveKey = fmt.Sprintf("%s#%s:%s", runSessionKey, spec.kind, session.ID)
	} else {
		session = sessions.GetOrCreateActive(sessionKey)
	}
	spec.historyRun.linkSession(session)
	if !session.TryLock() {
		return fmt.Errorf("session %q is busy", lockKey)
	}
	defer spec.historyRun.linkSession(session)
	if workspaceDir != "" {
		interactiveKey = workspaceDir + ":" + interactiveKey
	}

	previousHistoryLen := session.HistoryLen()
	e.processInteractiveMessageWith(effectivePlatform, msg, session, agent, sessions, interactiveKey, workspaceDir, ccSessionKey)
	if spec.newSession {
		e.cleanupInteractiveState(interactiveKey)
	}
	if msg.scheduledResult != nil {
		if err := msg.scheduledResult.result(); err != nil {
			return fmt.Errorf("%s job %q using model %q and reasoning effort %q: %w", spec.kind, spec.id, spec.model, spec.reasoningEffort, err)
		}
	}
	if spec.requireResponse && !spec.mute && session.HistoryLen() < previousHistoryLen+2 {
		return fmt.Errorf("%s job %q produced an empty response", spec.kind, spec.id)
	}
	return nil
}

func timerRunTitle(job *TimerJob) string {
	if job == nil {
		return "timer"
	}
	if job.Description != "" {
		return job.Description
	}
	if job.IsShellJob() {
		return truncateStr(job.Exec, 40)
	}
	return truncateStr(job.Prompt, 40)
}

type scheduledShellSpec struct {
	historyRun   *scheduledRun
	command      string
	workDir      string
	timeout      time.Duration
	shell        string
	shellFlag    string
	shellProfile string
}

func cronRunTitle(job *CronJob) string {
	if job == nil {
		return "cron"
	}
	if desc := strings.TrimSpace(job.Description); desc != "" {
		return truncateStr(desc, 60)
	}
	if job.IsShellJob() {
		if cmd := strings.TrimSpace(job.Exec); cmd != "" {
			return truncateStr(cmd, 60)
		}
		return "cron"
	}
	if prompt := strings.TrimSpace(job.Prompt); prompt != "" {
		return truncateStr(prompt, 60)
	}
	return "cron"
}

// executeScheduledShell owns the shared Cron/Timer process, progress, timeout,
// and terminal-delivery lifecycle. The scheduled job spec selects the shell
// and resolves the command settings.
func (e *Engine) executeScheduledShell(p Platform, replyCtx any, spec scheduledShellSpec) error {
	workDir := spec.workDir
	if workDir == "" {
		if wd, ok := e.agent.(interface{ GetWorkDir() string }); ok {
			workDir = wd.GetWorkDir()
		}
	}
	if workDir == "" {
		workDir, _ = os.Getwd()
	}

	cmdLabel := truncateStr(spec.command, 60)

	ctx, cancel := scheduledShellContext(e.ctx, spec.timeout)
	defer cancel()

	shellCmd := shellExecCommand(ctx, spec.shell, spec.shellFlag, spec.shellProfile, spec.command)
	shellCmd.Dir = workDir
	if spec.historyRun != nil {
		shellCmd.Env = append(shellCmd.Environ(), "CC_SCHEDULED_RUN_ID="+spec.historyRun.runID())
	}

	stdout, err := shellCmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("shell: stdout pipe: %w", err)
	}
	stderr, err := shellCmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("shell: stderr pipe: %w", err)
	}

	if err := shellCmd.Start(); err != nil {
		e.send(p, replyCtx, fmt.Sprintf("⏰ ❌ `%s`\nerror: failed to start: %v", cmdLabel, err))
		return fmt.Errorf("shell: start: %w", err)
	}

	var mu sync.Mutex
	var buf bytes.Buffer
	doneCh := make(chan struct{})

	readPipe := func(r io.Reader) {
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 0, 64*1024), 64*1024)
		for scanner.Scan() {
			mu.Lock()
			if buf.Len() > 0 {
				buf.WriteByte('\n')
			}
			buf.WriteString(scanner.Text())
			mu.Unlock()
		}
	}
	// Use a WaitGroup so both pipe-reader goroutines drain completely before
	// doneCh is closed. Without this, shellCmd.Wait() can return (closing the
	// pipe write-ends) while the scanners still have unread data in the OS
	// buffer, causing finishScheduledShell to read a truncated output.
	var pipeWg sync.WaitGroup
	pipeWg.Add(2)
	go func() { defer pipeWg.Done(); readPipe(stdout) }()
	go func() { defer pipeWg.Done(); readPipe(stderr) }()

	go func() {
		pipeWg.Wait()
		_ = shellCmd.Wait()
		close(doneCh)
	}()

	// Wait briefly to see if the command finishes quickly
	select {
	case <-doneCh:
		if ctx.Err() != nil {
			return e.finishInterruptedScheduledShell(p, replyCtx, ctx.Err(), cmdLabel, &mu, &buf, false, nil)
		}
		return e.finishScheduledShell(p, replyCtx, shellCmd, &mu, &buf, cmdLabel, false, nil, spec.historyRun)
	case <-ctx.Done():
		killAndWait(shellCmd, doneCh)
		return e.finishInterruptedScheduledShell(p, replyCtx, ctx.Err(), cmdLabel, &mu, &buf, false, nil)
	case <-time.After(quickFinishTimeout):
		// Still running — fall through to progress mode
	}

	// Long-running command. Try in-place updates.
	var previewHandle any
	var useUpdate bool
	if _, ok := p.(MessageUpdater); ok {
		if starter, ok := p.(PreviewStarter); ok {
			mu.Lock()
			output := buf.String()
			mu.Unlock()
			progressMsg := fmt.Sprintf("⏰ ⏳ `%s`", cmdLabel)
			if output != "" {
				progressMsg = fmt.Sprintf("⏰ ⏳ `%s`\n\n%s", cmdLabel, truncateStr(output, 3000))
			}
			handle, err := starter.SendPreviewStart(e.ctx, replyCtx, progressMsg)
			if err == nil && handle != nil {
				previewHandle = handle
				useUpdate = true
			}
		}
	}
	if !useUpdate {
		e.send(p, replyCtx, fmt.Sprintf("⏰ ⏳ `%s`", cmdLabel))
	}

	updateDone := make(chan struct{})
	if useUpdate {
		go func() {
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					mu.Lock()
					output := buf.String()
					mu.Unlock()
					msg := fmt.Sprintf("⏰ ⏳ `%s`", cmdLabel)
					if output != "" {
						msg = fmt.Sprintf("⏰ ⏳ `%s`\n\n%s", cmdLabel, truncateStr(output, 3000))
					}
					_ = updaterFor(p).UpdateMessage(e.ctx, previewHandle, msg)
				case <-updateDone:
					return
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	select {
	case <-doneCh:
		close(updateDone)
		if ctx.Err() != nil {
			return e.finishInterruptedScheduledShell(p, replyCtx, ctx.Err(), cmdLabel, &mu, &buf, useUpdate, previewHandle)
		}
		return e.finishScheduledShell(p, replyCtx, shellCmd, &mu, &buf, cmdLabel, useUpdate, previewHandle, spec.historyRun)
	case <-ctx.Done():
		close(updateDone)
		killAndWait(shellCmd, doneCh)
		return e.finishInterruptedScheduledShell(p, replyCtx, ctx.Err(), cmdLabel, &mu, &buf, useUpdate, previewHandle)
	}
}

func scheduledShellContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, timeout)
}

func (e *Engine) finishScheduledShell(p Platform, replyCtx any, cmd *exec.Cmd, mu *sync.Mutex, buf *bytes.Buffer, cmdLabel string, useUpdate bool, previewHandle any, run *scheduledRun) error {
	mu.Lock()
	output := buf.String()
	mu.Unlock()

	exitOK := cmd.ProcessState.ExitCode() == 0

	var finalMsg string
	if exitOK {
		result := strings.TrimSpace(output)
		if result == "" {
			result = "(no output)"
		}
		finalMsg = fmt.Sprintf("⏰ ✅ `%s`\n\n%s", cmdLabel, truncateStr(result, 3000))
	} else {
		errMsg := output
		if errMsg != "" {
			finalMsg = fmt.Sprintf("⏰ ❌ `%s`\n\n%s\n\nerror: exit code %d", cmdLabel, truncateStr(errMsg, 3000), cmd.ProcessState.ExitCode())
		} else {
			finalMsg = fmt.Sprintf("⏰ ❌ `%s`\n\nerror: exit code %d", cmdLabel, cmd.ProcessState.ExitCode())
		}
	}

	if useUpdate && previewHandle != nil {
		run.recordShellDelivery(p, updaterFor(p).UpdateMessage(e.ctx, previewHandle, finalMsg))
		if !exitOK {
			return scheduledShellFailure(cmd.ProcessState.ExitCode(), output)
		}
		return nil
	}

	run.recordShellDelivery(p, e.sendWithError(p, replyCtx, finalMsg))
	if !exitOK {
		return scheduledShellFailure(cmd.ProcessState.ExitCode(), output)
	}
	return nil
}

// ExecuteHeartbeat runs a heartbeat check by injecting a synthetic message
// into the main session, similar to cron but designed for periodic awareness.
func (e *Engine) ExecuteHeartbeat(sessionKey, prompt string, silent bool) error {
	finishWork, workErr := e.beginUpdateWork()
	if workErr != nil {
		return workErr
	}
	defer finishWork()

	targetPlatform, platformName, resolvedSessionKey, err := e.resolvePlatformSessionTarget(sessionKey)
	if err != nil {
		return err
	}
	sessionKey = resolvedSessionKey

	replyCtx, err := e.reconstructReplyContext(targetPlatform, sessionKey)
	if err != nil {
		return fmt.Errorf("reconstruct reply context: %w", err)
	}

	if !silent {
		e.send(targetPlatform, replyCtx, "💓 heartbeat")
	}

	msg := &Message{
		SessionKey: sessionKey,
		Platform:   platformName,
		UserID:     "heartbeat",
		UserName:   "heartbeat",
		Content:    prompt,
		ReplyCtx:   replyCtx,
	}

	session := e.sessions.GetOrCreateActive(sessionKey)
	if !session.TryLock() {
		return fmt.Errorf("session %q is busy", sessionKey)
	}

	e.processInteractiveMessage(targetPlatform, msg, session)
	return nil
}

func (e *Engine) Start() error {
	e.restoreChatRecoveries()
	var startErrs []error
	readyCount := 0
	pendingCount := 0
	for _, p := range e.platforms {
		_, isAsync := p.(AsyncRecoverablePlatform)
		if async, ok := p.(AsyncRecoverablePlatform); ok {
			async.SetLifecycleHandler(e)
		}
		if err := p.Start(e.handleMessage); err != nil {
			slog.Warn("platform start failed", "project", e.name, "platform", p.Name(), "error", err)
			startErrs = append(startErrs, fmt.Errorf("[%s] start platform %s: %w", e.name, p.Name(), err))
			continue
		}
		if isAsync {
			pendingCount++
			slog.Info("platform recovery loop started", "project", e.name, "platform", p.Name())
			continue
		}
		e.onPlatformReady(p)
		readyCount++
	}

	// Log summary
	if len(startErrs) > 0 || pendingCount > 0 {
		slog.Warn("engine started with partial readiness",
			"project", e.name,
			"agent", e.agent.Name(),
			"ready", readyCount,
			"pending", pendingCount,
			"failed", len(startErrs))
	} else {
		slog.Info("engine started", "project", e.name, "agent", e.agent.Name(), "platforms", len(e.platforms))
	}

	// Only return error if ALL platforms failed
	if len(startErrs) == len(e.platforms) && len(e.platforms) > 0 {
		return startErrs[0] // Return first error
	}

	return nil
}

func (e *Engine) Stop() error {
	e.platformLifecycleMu.Lock()
	e.stopping = true
	activeStates := make([]*interactiveState, 0, len(e.activeTurnStates))
	for state := range e.activeTurnStates {
		activeStates = append(activeStates, state)
	}
	e.platformLifecycleMu.Unlock()
	e.interactiveMu.Lock()
	for _, state := range e.interactiveStates {
		state.mu.Lock()
		state.preserveQueuedOnShutdown = !state.stopped
		state.restartSuspended = !state.stopped && !state.activeScheduled && state.chatRecovery != nil && !state.chatRecovery.closed()
		state.mu.Unlock()
	}
	e.interactiveMu.Unlock()

	// Wake foreground turns while the engine context and platform clients are
	// still usable. Rich-card turns need this window to replace their in-flight
	// card with a terminal error state before platform shutdown.
	for _, state := range activeStates {
		state.mu.Lock()
		state.restartSuspended = !state.stopped && !state.activeScheduled && state.chatRecovery != nil && !state.chatRecovery.closed()
		state.mu.Unlock()
		state.markStopped()
	}
	activeTurnsDone := make(chan struct{})
	go func() {
		e.activeTurns.Wait()
		close(activeTurnsDone)
	}()
	select {
	case <-activeTurnsDone:
	case <-time.After(interactiveShutdownWait):
		slog.Warn("timed out waiting for active turns to finalize during shutdown",
			"timeout", interactiveShutdownWait,
			"active_turns", len(activeStates),
		)
	}

	// Cancel after the bounded card-finalization window so late lifecycle
	// callbacks observe shutdown and any stuck Agent/platform work can unwind.
	e.cancel()
	e.activity.close()
	defer e.stopFeedbackStore()

	// Stop platforms after cancellation so they can unwind against the closed context.
	var errs []error
	for _, p := range e.platforms {
		if err := p.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("stop platform %s: %w", p.Name(), err))
		}
	}

	e.interactiveMu.Lock()
	states := make(map[string]*interactiveState, len(e.interactiveStates))
	for k, v := range e.interactiveStates {
		states[k] = v
		delete(e.interactiveStates, k)
	}
	e.interactiveMu.Unlock()

	for key, state := range states {
		clearAgentTurnCredential(state, true)
		if state.agentSession != nil {
			slog.Debug("engine.Stop: closing agent session", "session", key)
			if err := state.agentSession.Close(); err != nil {
				errs = append(errs, fmt.Errorf("close agent session %s: %w", key, err))
			}
		}
	}

	if e.rateLimiter != nil {
		e.rateLimiter.Stop()
	}
	e.userRolesMu.Lock()
	if e.userRoles != nil {
		e.userRoles.Stop()
	}
	e.userRolesMu.Unlock()

	if err := e.agent.Stop(); err != nil {
		errs = append(errs, fmt.Errorf("stop agent %s: %w", e.agent.Name(), err))
	}
	if len(errs) > 0 {
		return fmt.Errorf("engine stop errors: %v", errs)
	}
	return nil
}

// beginInteractiveTurn registers a foreground event loop under the same lock
// that closes admission during Stop. This makes WaitGroup.Wait safe: once
// stopping is true no later Add can race with the shutdown wait.
func (e *Engine) beginInteractiveTurn(state *interactiveState) bool {
	e.platformLifecycleMu.Lock()
	defer e.platformLifecycleMu.Unlock()
	if e.stopping || e.ctx.Err() != nil {
		return false
	}
	if e.activeTurnStates == nil {
		e.activeTurnStates = make(map[*interactiveState]int)
	}
	e.activeTurnStates[state]++
	e.activeTurns.Add(1)
	return true
}

func (e *Engine) finishInteractiveTurn(state *interactiveState) {
	e.platformLifecycleMu.Lock()
	if count := e.activeTurnStates[state]; count <= 1 {
		delete(e.activeTurnStates, state)
	} else {
		e.activeTurnStates[state] = count - 1
	}
	e.platformLifecycleMu.Unlock()
	e.activeTurns.Done()
}

// OnPlatformReady marks an async platform as ready and initializes platform-level
// capabilities once per ready cycle.
func (e *Engine) OnPlatformReady(p Platform) {
	e.onPlatformReady(p)
}

// OnPlatformUnavailable marks an async platform as unavailable.
func (e *Engine) OnPlatformUnavailable(p Platform, err error) {
	if !e.markPlatformUnavailable(p) {
		return
	}
	slog.Warn("platform unavailable", "project", e.name, "platform", p.Name(), "error", err)
}

// ReceiveMessage delivers a message from a platform to the engine.
// This is a public wrapper for use in integration tests and external callers.
func (e *Engine) ReceiveMessage(p Platform, msg *Message) {
	e.handleMessage(p, msg)
}

func (e *Engine) onPlatformReady(p Platform) {
	if !e.markPlatformReady(p) {
		return
	}
	slog.Info("platform ready", "project", e.name, "platform", p.Name())
	e.initPlatformCapabilities(p)
	e.startChatRecoveries(p)
	go e.updates().recoverReceipts()
}

func (e *Engine) markPlatformReady(p Platform) bool {
	e.platformLifecycleMu.Lock()
	defer e.platformLifecycleMu.Unlock()

	if e.stopping || e.ctx.Err() != nil {
		return false
	}
	if e.platformReady[p] {
		return false
	}
	e.platformReady[p] = true
	e.activity.notify()
	return true
}

func (e *Engine) markPlatformUnavailable(p Platform) bool {
	e.platformLifecycleMu.Lock()
	defer e.platformLifecycleMu.Unlock()

	if e.stopping || e.ctx.Err() != nil {
		return false
	}
	if !e.platformReady[p] {
		return false
	}
	e.platformReady[p] = false
	e.activity.notify()
	return true
}

func (e *Engine) initPlatformCapabilities(p Platform) {
	if registrar, ok := p.(CommandRegistrar); ok {
		commands := e.GetAllCommands()
		if err := registrar.RegisterCommands(commands); err != nil {
			slog.Error("platform command registration failed", "project", e.name, "platform", p.Name(), "error", err)
		} else {
			slog.Debug("platform commands registered", "project", e.name, "platform", p.Name(), "count", len(commands))
		}
	}

	if nav, ok := p.(CardNavigable); ok {
		nav.SetCardNavigationHandler(e.handleCardNav)
	}
}

// matchBannedWord returns the first banned word found in content, or "".
func (e *Engine) matchBannedWord(content string) string {
	e.bannedMu.RLock()
	defer e.bannedMu.RUnlock()
	if len(e.bannedWords) == 0 {
		return ""
	}
	lower := strings.ToLower(content)
	for _, w := range e.bannedWords {
		if strings.Contains(lower, w) {
			return w
		}
	}
	return ""
}

// resolveAlias checks if the content (or its first word) matches an alias and replaces it.
func (e *Engine) resolveAlias(content string) string {
	e.aliasMu.RLock()
	defer e.aliasMu.RUnlock()

	if len(e.aliases) == 0 {
		return content
	}

	// Exact match on full content
	if cmd, ok := e.aliases[content]; ok {
		return cmd
	}

	// Match first word, append remaining args
	parts := strings.SplitN(content, " ", 2)
	if cmd, ok := e.aliases[parts[0]]; ok {
		if len(parts) > 1 {
			return cmd + " " + parts[1]
		}
		return cmd
	}
	return content
}

func (e *Engine) handleMessageRecall(p Platform, msg *Message) {
	messageID := strings.TrimSpace(msg.MessageID)
	if messageID == "" {
		slog.Debug("message recall ignored without message id", "platform", msg.Platform)
		return
	}

	e.activity.recall(p, messageID)
	if sessionKey, ok := e.findCurrentMessageSession(messageID); ok {
		if e.stopInteractiveSessionSilently(sessionKey) {
			slog.Info("active message recalled; session stopped",
				"platform", p.Name(),
				"msg_id", messageID,
				"session", sessionKey,
			)
			return
		}
	}

	if sessionKey, ok := e.removeQueuedMessageByID(messageID); ok {
		slog.Info("queued message recalled; removed from pending queue",
			"platform", p.Name(),
			"msg_id", messageID,
			"session", sessionKey,
		)
		return
	}

	slog.Debug("message recall ignored; no active or queued message matched",
		"platform", p.Name(),
		"msg_id", messageID,
	)
}

func (e *Engine) findCurrentMessageSession(messageID string) (string, bool) {
	e.interactiveMu.Lock()
	defer e.interactiveMu.Unlock()

	for sessionKey, state := range e.interactiveStates {
		if state == nil {
			continue
		}
		state.mu.Lock()
		currentMessageID := state.currentMessageID
		state.mu.Unlock()
		if currentMessageID == messageID {
			return sessionKey, true
		}
	}
	return "", false
}

func (e *Engine) removeQueuedMessageByID(messageID string) (string, bool) {
	e.interactiveMu.Lock()
	states := make(map[string]*interactiveState, len(e.interactiveStates))
	for sessionKey, state := range e.interactiveStates {
		states[sessionKey] = state
	}
	e.interactiveMu.Unlock()

	for sessionKey, state := range states {
		if state == nil {
			continue
		}
		state.mu.Lock()
		pending := state.pendingMessages
		if len(pending) == 0 {
			state.mu.Unlock()
			continue
		}
		filtered := pending[:0]
		removed := false
		cancelDispatchedSteer := false
		for _, queued := range pending {
			if queued.messageID == messageID {
				queued.chatRecovery.finish()
				if queued.pendingSteer != nil {
					queued.pendingSteer.Recalled = true
					cancelDispatchedSteer = queued.pendingSteer.steerDispatching
				}
				removed = true
				continue
			}
			filtered = append(filtered, queued)
		}
		if removed {
			state.pendingMessages = filtered
			state.syncQueueActivityLocked()
			state.mu.Unlock()
			if cancelDispatchedSteer {
				e.stopInteractiveSessionSilently(sessionKey)
			}
			return sessionKey, true
		}
		state.mu.Unlock()
	}
	return "", false
}

// isStaleUserMessageLocked reports whether timeMs is strictly older than the
// latest user message already accepted for this session (completed, in-flight,
// or queued). state.mu must be held by the caller. timeMs <= 0 is never stale.
func (e *Engine) isStaleUserMessageLocked(state *interactiveState, timeMs int64) bool {
	if timeMs <= 0 {
		return false
	}
	wm := latestUserMessageWatermarkLocked(state)
	return wm > 0 && timeMs < wm
}

// noteUserTurnCompleted advances lastCompletedUserMessageTimeMs after an
// agent turn ends with EventResult.
func (e *Engine) noteUserTurnCompleted(state *interactiveState) {
	state.mu.Lock()
	t := state.currentTurnUserMessageTimeMs
	if t > 0 && t > state.lastCompletedUserMessageTimeMs {
		state.lastCompletedUserMessageTimeMs = t
	}
	state.mu.Unlock()
}

// noteUserMessageAccepted records that a user message was accepted for this
// session (direct processing). Queued messages update the watermark via
// pendingMessages instead. This closes the window before processInteractiveMessageWith
// starts where a redelivery could slip through while the session lock is held.
func (e *Engine) noteUserMessageAccepted(interactiveKey string, timeMs int64) {
	if timeMs <= 0 {
		return
	}
	e.interactiveMu.Lock()
	state, ok := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if !ok || state == nil {
		return
	}
	state.mu.Lock()
	if timeMs > state.currentTurnUserMessageTimeMs {
		state.currentTurnUserMessageTimeMs = timeMs
	}
	state.mu.Unlock()
}

// discardStaleUserMessageIfNeeded returns true when the message is dropped
// because a newer user message is already in progress, queued, or completed
// for this interactive session (e.g. Feishu redelivery with a new message_id
// but an older create_time).
func (e *Engine) discardStaleUserMessageIfNeeded(interactiveKey string, msg *Message) bool {
	if msg == nil || msg.UserMessageTimeMs <= 0 {
		return false
	}
	e.interactiveMu.Lock()
	state, ok := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if !ok || state == nil {
		return false
	}
	state.mu.Lock()
	stale := e.isStaleUserMessageLocked(state, msg.UserMessageTimeMs)
	snap := userMessageWatermarkSnapshotLocked(state)
	state.mu.Unlock()
	if !stale {
		return false
	}
	e.logStaleUserMessageDropped("reject_before_handle", msg, interactiveKey, snap)
	return true
}

func (e *Engine) stopCurrentMessageIfRecalled(sessionKey string) bool {
	e.interactiveMu.Lock()
	state, ok := e.interactiveStates[sessionKey]
	e.interactiveMu.Unlock()
	if !ok || state == nil {
		return false
	}

	state.mu.Lock()
	platform := state.platform
	replyCtx := state.replyCtx
	messageID := state.currentMessageID
	if platform == nil || replyCtx == nil || messageID == "" {
		state.mu.Unlock()
		return false
	}
	detector, ok := platform.(MessageRecallDetector)
	if !ok {
		state.mu.Unlock()
		return false
	}
	if state.recallProbeInFlight {
		state.mu.Unlock()
		slog.Debug("message recall fallback probe skipped; probe already in flight",
			"platform", platform.Name(),
			"msg_id", messageID,
			"session", sessionKey,
		)
		return false
	}
	now := time.Now()
	if state.lastRecallProbeMessageID == messageID && now.Sub(state.lastRecallProbeAt) < messageRecallProbeCooldown {
		nextProbeIn := messageRecallProbeCooldown - now.Sub(state.lastRecallProbeAt)
		state.mu.Unlock()
		slog.Debug("message recall fallback probe throttled",
			"platform", platform.Name(),
			"msg_id", messageID,
			"session", sessionKey,
			"next_probe_in", nextProbeIn,
		)
		return false
	}
	state.recallProbeInFlight = true
	state.lastRecallProbeMessageID = messageID
	state.lastRecallProbeAt = now
	state.mu.Unlock()

	defer func() {
		state.mu.Lock()
		if state.currentMessageID == messageID {
			state.recallProbeInFlight = false
		}
		state.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(e.ctx, messageRecallCheckTimeout)
	defer cancel()
	recalled, err := detector.IsMessageRecalled(ctx, replyCtx)
	if err != nil {
		slog.Debug("message recall fallback check failed",
			"platform", platform.Name(),
			"msg_id", messageID,
			"session", sessionKey,
			"error", err,
		)
		return false
	}
	if !recalled {
		return false
	}
	e.activity.recall(platform, messageID)
	if e.stopInteractiveSessionSilently(sessionKey) {
		slog.Info("active message recalled by fallback probe; session stopped",
			"platform", platform.Name(),
			"msg_id", messageID,
			"session", sessionKey,
		)
		return true
	}
	return false
}

func (e *Engine) waitForSessionLock(session *Session, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if session.TryLock() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-e.ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (e *Engine) startMessageRecallMonitor(sessionKey string) context.CancelFunc {
	ctx, cancel := context.WithCancel(e.ctx)
	go func() {
		ticker := time.NewTicker(messageRecallPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if e.stopCurrentMessageIfRecalled(sessionKey) {
					return
				}
			}
		}
	}()
	return cancel
}

// normalizeIncomingContent prepares the user-authored portion of a message for
// routing while preserving platform-enriched context on msg.Content. It is
// intentionally reusable: `/new <prompt>` first resets the session, then runs
// the command remainder through the same profile, alias, and quote handling as
// an ordinary message without re-counting the inbound message or re-emitting
// receive hooks.
func (e *Engine) normalizeIncomingContent(p Platform, msg *Message) (string, bool) {
	if !msg.feedbackTextSet {
		msg.feedbackText = msg.Content
		msg.feedbackTextSet = true
	}
	content := strings.TrimSpace(msg.Content)
	if content == "" && msg.ExtraContent == "" && len(msg.Images) == 0 && len(msg.Files) == 0 && msg.Location == nil {
		return "", false
	}
	if profile, prompt, matched := parseAnswerProfilePrefix(content); matched {
		if prompt == "" {
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgProfileUsage, msg.Content))
			return "", false
		}
		if _, configured := e.answerProfile(profile); !configured {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.TForText(MsgProfileNotConfigured, msg.Content), profile))
			return "", false
		}
		msg.AnswerProfile = profile
		content = prompt
	}

	// Resolve aliases on user text BEFORE merging ExtraContent, so reply
	// quotes and platform context survive alias resolution (PR #420 fix).
	content = e.resolveAlias(content)
	if msg.ExtraContent != "" {
		if content == "" {
			msg.Content = msg.ExtraContent
		} else {
			msg.Content = msg.ExtraContent + "\n" + content
		}
	} else {
		msg.Content = content
	}
	return content, true
}

func (e *Engine) rejectBannedContent(p Platform, msg *Message, content string) bool {
	// Commands and the shell shortcut keep their existing command-specific
	// authorization paths. A `/new` continuation is checked again after the
	// command prefix has been removed.
	if strings.HasPrefix(content, "/") || strings.HasPrefix(content, "!") {
		return false
	}
	word := e.matchBannedWord(content)
	if word == "" {
		return false
	}
	slog.Info("message blocked by banned word", "word", word, "user", msg.UserName)
	e.reply(p, msg.ReplyCtx, e.i18n.T(MsgBannedWordBlocked))
	return true
}

func (e *Engine) handleMessage(p Platform, msg *Message) {
	if msg.Recalled {
		e.handleMessageRecall(p, msg)
		return
	}
	if !msg.IsCardAction && !msg.IsPermissionResponse && msg.scheduledResult == nil {
		e.activity.received(p, msg.MessageID)
	}

	slog.Info("message received",
		"platform", msg.Platform, "msg_id", msg.MessageID,
		"session", msg.SessionKey, "user", msg.UserName,
		"content_len", len(msg.Content),
		"has_images", len(msg.Images) > 0, "has_audio", msg.Audio != nil, "has_files", len(msg.Files) > 0,
	)
	// DEBUG: full message content for in-depth debugging (release-gate testing).
	// Gated behind DEBUG level so production INFO logs don't leak user text.
	if slog.Default().Enabled(e.ctx, slog.LevelDebug) {
		slog.Debug("message content",
			"platform", msg.Platform, "msg_id", msg.MessageID,
			"session", msg.SessionKey, "user", msg.UserName,
			"content", previewText(msg.Content, 500),
		)
	}

	e.hooks.Emit(HookEvent{
		Event:      HookEventMessageReceived,
		SessionKey: msg.SessionKey,
		Platform:   msg.Platform,
		UserID:     msg.UserID,
		UserName:   msg.UserName,
		Content:    msg.Content,
	})

	// Voice message: transcribe to text first
	if msg.Audio != nil {
		// If STT is configured, use it for transcription (more accurate)
		if e.speech.Enabled && e.speech.STT != nil {
			e.handleVoiceMessage(p, msg)
			return
		}
		// Fallback: use platform-provided recognition text if available
		if msg.Content == "" {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgVoiceNotEnabled))
			return
		}
		// Use platform recognition with a hint, then continue processing
		slog.Info("using platform-provided voice recognition",
			"platform", msg.Platform, "content_len", len(msg.Content))
		if msg.FromVoice {
			// Use platform name as parameter for the message
			// Capitalize first letter for better presentation
			if platformName := msg.Platform; len(platformName) > 0 {
				// Safe capitalization that handles multi-word names
				r := []rune(platformName)
				if len(r) > 0 {
					r[0] = []rune(strings.ToUpper(string(r[0])))[0]
				}
				platformName = string(r)
				e.send(p, msg.ReplyCtx, e.i18n.Tf(MsgVoiceUsingPlatformRecognition, platformName))
			}
		}
		// Continue processing with the platform-provided text content
	}

	content, ok := e.normalizeIncomingContent(p, msg)
	if !ok {
		return
	}

	// Rate limit check (per-user role-based, then global fallback)
	if !e.checkRateLimit(msg) {
		slog.Info("message rate limited",
			"session", msg.SessionKey, "user_id", msg.UserID, "user", msg.UserName)
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgRateLimited))
		return
	}

	if e.rejectBannedContent(p, msg, content) {
		return
	}
	guard := msg.sessionGuard
	msg.sessionGuard = nil
	// Reject a stale root target before its content can enter workspace setup.
	if guard != nil && !e.managementSessionRoutable(msg.SessionKey) {
		guard.reject()
		return
	}
	e.rememberReplyTarget(p, msg)
	if err := e.rememberChatScope(p, msg); err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgModelChangeFailed, err))
		return
	}

	// Multi-workspace resolution
	var wsAgent Agent
	var wsSessions *SessionManager
	var resolvedWorkspace string
	if e.multiWorkspace {
		e.migrateLegacyWorkspaceBindings(msg)
	}
	if forcedWorkDir := e.sendWorkDirForSession(msg.SessionKey); forcedWorkDir != "" {
		e.bindSendWorkDir(msg.SessionKey, forcedWorkDir)
		var err error
		wsAgent, wsSessions, err = e.getOrCreateWorkspaceAgent(forcedWorkDir)
		if err != nil {
			slog.Error("failed to create send work_dir agent", "work_dir", forcedWorkDir, "err", err)
			e.reply(p, msg.ReplyCtx, fmt.Sprintf("Failed to initialize workspace: %v", err))
			return
		}
		resolvedWorkspace = forcedWorkDir
	} else if e.multiWorkspace {
		channelID := effectiveChannelID(msg)
		channelKey := effectiveWorkspaceChannelKey(msg)
		workspace, channelName, err := e.resolveWorkspace(p, channelID)
		if err != nil {
			slog.Error("workspace resolution failed", "err", err)
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
			return
		}
		if workspace == "" {
			// No workspace — handle init flow (unless it's a /workspace command)
			if !strings.HasPrefix(content, "/workspace") && !strings.HasPrefix(content, "/ws ") {
				if e.handleWorkspaceInitFlow(p, msg, channelName) {
					return
				}
			} else {
				// Workspace command bypassed the init flow; clean up any stale flow
				// so it doesn't interfere if the channel becomes unbound again later.
				e.initFlowsMu.Lock()
				delete(e.initFlows, channelKey)
				e.initFlowsMu.Unlock()
			}
			// If init flow didn't consume, only workspace commands work
			if !strings.HasPrefix(content, "/") {
				return
			}
		} else {
			// Touch for idle tracking
			if ws := e.workspacePool.Get(workspace); ws != nil {
				ws.Touch()
			}

			var effectiveWorkspace string
			wsAgent, wsSessions, _, effectiveWorkspace, err = e.workspaceContext(workspace, msg.SessionKey)
			if err != nil {
				slog.Error("failed to create workspace agent", "workspace", workspace, "err", err)
				e.reply(p, msg.ReplyCtx, fmt.Sprintf("Failed to initialize workspace: %v", err))
				return
			}
			resolvedWorkspace = effectiveWorkspace
		}
	}

	// Select session manager and agent based on workspace mode
	sessions := e.sessions
	agent := e.agent
	interactiveKey := msg.SessionKey
	if resolvedWorkspace != "" && wsSessions != nil {
		sessions = wsSessions
		agent = wsAgent
		interactiveKey = resolvedWorkspace + ":" + msg.SessionKey
	}

	// The first tracked request can claim an empty key, not a concurrently
	// selected session. Do this only after normal content/permission checks.
	if guard != nil && guard.target == nil && sessions == e.sessions {
		finish, err := e.beginUpdateWork()
		if err != nil {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgUpdateAdmissionClosed))
			return
		}
		first := sessions.createFirstSession(msg.SessionKey)
		finish()
		guard.selected(first, "created")
	}
	if guard != nil && (guard.target == nil || !guard.current(sessions, msg.SessionKey)) {
		guard.reject()
		return
	}

	// A `/new <prompt>` continuation may resolve an alias into another slash
	// command (for example, 帮助 -> /help). Give that normalized result the
	// same command semantics as an ordinary message, but cap dispatch at two
	// passes so nested `/new` input can never recurse indefinitely.
	for commandPass := 0; commandPass < 2 && strings.HasPrefix(content, "/") && (len(msg.Images) == 0 || isNewCommand(content)); commandPass++ {
		beforeCommandContent := msg.Content
		msg.sessionGuard = guard
		handled := e.handleCommand(p, msg, content)
		msg.sessionGuard = nil
		if handled {
			return
		}
		// Unknown slash commands leave msg.Content unchanged and retain their
		// existing fall-through-to-agent behavior.
		if msg.Content == beforeCommandContent {
			break
		}
		content, ok = e.normalizeIncomingContent(p, msg)
		if !ok || e.rejectBannedContent(p, msg, content) {
			return
		}
	}

	// Permission responses bypass the session lock.
	// Must be after workspace resolution so interactiveKey is correct.
	if e.handlePendingPermission(p, msg, content, interactiveKey) {
		return
	}

	// "!" prefix: treat as shell command (same as /shell)
	// Placed after permission handling so "!yes" doesn't hijack permission responses.
	if len(msg.Images) == 0 && strings.HasPrefix(content, "!") {
		shellCmd := strings.TrimSpace(content[1:])
		if shellCmd != "" {
			// Check disabled / admin just like handleCommand does for "shell"
			e.userRolesMu.RLock()
			disabledCmds := e.disabledCmds
			urm := e.userRoles
			e.userRolesMu.RUnlock()
			if urm != nil {
				if role := urm.ResolveRole(msg.UserID); role != nil {
					disabledCmds = role.DisabledCmds
				}
			}
			if disabledCmds["shell"] {
				e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandDisabled), "!"))
				return
			}
			if !e.isAdmin(msg.UserID) {
				e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgAdminRequired), "!"))
				return
			}
			slog.Info("audit: command_executed",
				"user_id", msg.UserID, "platform", msg.Platform,
				"project", e.name, "command", "shell")
			e.cmdShell(p, msg, "/shell "+shellCmd)
			return
		}
	}

	// Pending provider add (card-driven multi-step flow)
	if e.handlePendingProviderAdd(p, msg, content, interactiveKey) {
		return
	}

	// Natural-language update intent ("更新", "升级到最新版", a post-prompt
	// "确认") — placed after every pending-flow handler so generic assent
	// words are consumed by whatever flow actually asked for them, and
	// routed through handleCommand so the /upgrade gates apply.
	if e.maybeHandleUpdateIntent(p, msg, content) {
		return
	}

	finishWork, workErr := e.beginUpdateWork()
	if workErr != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgUpdateAdmissionClosed))
		return
	}
	defer finishWork()

	if e.discardStaleUserMessageIfNeeded(interactiveKey, msg) {
		return
	}

	var session *Session
	if guard == nil {
		session = sessions.GetOrCreateActive(msg.SessionKey)
	} else {
		// Never create a replacement for a deleted or switched target.
		if !guard.current(sessions, msg.SessionKey) {
			guard.reject()
			return
		}
		session = guard.target
	}
	sessions.UpdateUserMeta(msg.SessionKey, msg.UserName, msg.ChatName)
	// Ensure an interactiveState entry exists before taking the session lock.
	// Without this, concurrent messages can observe the session as busy during
	// startup but still find no state to queue into.
	e.ensureInteractiveStateForQueueing(interactiveKey, p, msg.ReplyCtx)
	if !session.TryLock() {
		if guard != nil && !guard.current(sessions, msg.SessionKey) {
			guard.reject()
			return
		}
		if e.stopCurrentMessageIfRecalled(interactiveKey) {
			if e.waitForSessionLock(session, recalledStopLockWait) {
				goto sessionLocked
			}
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPreviousProcessing))
			return
		}
		// Session is busy. In steer mode, first try to append the message to
		// the turn already in flight (native steering); definitive failures
		// fall back to the FIFO below, unknown outcomes are final (no queue,
		// to avoid duplicate delivery).
		if e.busyMessageMode == BusyMessageModeSteer &&
			e.trySteerBusyMessage(p, msg, interactiveKey, session, sessions) {
			return
		}
		// Try to queue the message for the running turn so the agent
		// processes it immediately after the current turn ends.
		if e.queueMessageForBusySession(p, msg, interactiveKey, session) {
			// Race guard: the drain loop in processInteractiveMessageWith may
			// have just finished (session unlocked) between our TryLock failure
			// and the queue append. Re-try TryLock — if it succeeds, no one is
			// draining the queue so we must start a processor ourselves.
			if session.TryLock() {
				done := e.updates().retainWork()
				go func() {
					defer done()
					e.drainOrphanedQueue(session, sessions, interactiveKey, agent, resolvedWorkspace)
				}()
			}
			return
		}
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPreviousProcessing))
		return
	}

sessionLocked:
	// An activation may have raced the lookup above. Once busy, the selected
	// session cannot be displaced by a management switch.
	if guard != nil && !guard.current(sessions, msg.SessionKey) {
		session.UnlockWithoutUpdate()
		guard.reject()
		return
	}
	if e.restartAdmissionFenced(interactiveKey) {
		session.UnlockWithoutUpdate()
		e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgRestarting, msg.Content))
		return
	}
	// A request pinned to an existing session must not silently start another.
	if guard == nil {
		if rotated := e.maybeAutoResetSessionOnIdle(p, msg, sessions, interactiveKey, session); rotated != nil {
			session = rotated
		}
	}
	// Record that a real user message is being processed. This keeps
	// LastUserActivity separate from UpdatedAt (bumped by every Unlock), so
	// reset_on_idle_mins is not defeated by heartbeats or unsolicited agent
	// output running between user messages (#1115).
	session.TouchUserActivity()
	e.noteUserMessageAccepted(interactiveKey, msg.UserMessageTimeMs)
	slog.Debug("user message accepted for processing",
		"platform", msg.Platform,
		"session", msg.SessionKey,
		"interactive_key", interactiveKey,
		"msg_id", msg.MessageID,
		"msg_create_time_ms", msg.UserMessageTimeMs,
	)

	slog.Info("processing message",
		"platform", msg.Platform,
		"user", msg.UserName,
		"session", session.ID,
	)

	done := e.updates().retainWork()
	go func() {
		defer done()
		e.processInteractiveMessageWith(p, msg, session, agent, sessions, interactiveKey, resolvedWorkspace, msg.SessionKey)
	}()
}

func (e *Engine) maybeAutoResetSessionOnIdle(p Platform, msg *Message, sessions *SessionManager, interactiveKey string, session *Session) *Session {
	if e.resetOnIdle <= 0 || session == nil {
		return nil
	}

	hasBackend := session.GetAgentSessionID() != ""
	hasHistory := len(session.GetHistory(1)) > 0
	if !hasBackend && !hasHistory {
		return nil
	}

	// Prefer LastUserActivity for idle tracking: it is only updated on actual
	// user messages, so heartbeats and unsolicited agent output don't prevent
	// idle reset from firing (#1115). Fall back to UpdatedAt for sessions
	// created before this field was introduced.
	lastActive := session.GetLastUserActivity()
	if lastActive.IsZero() {
		lastActive = session.GetUpdatedAt()
	}
	if explicitlyActivated := session.GetExplicitActivatedAt(); explicitlyActivated.After(lastActive) {
		lastActive = explicitlyActivated
	}
	if lastActive.IsZero() || time.Since(lastActive) < e.resetOnIdle {
		return nil
	}

	slog.Info("auto-resetting idle session",
		"session_key", msg.SessionKey,
		"session_id", session.ID,
		"idle_for", time.Since(lastActive),
		"threshold", e.resetOnIdle,
	)

	// Check if the old session has an agent process that needs graceful
	// shutdown. If so, tell the user we're wrapping up before blocking.
	e.interactiveMu.Lock()
	state, hasState := e.interactiveStates[interactiveKey]
	hasAgent := hasState && state != nil && state.agentSession != nil && state.agentSession.Alive()
	e.interactiveMu.Unlock()

	if hasAgent {
		// Notify the user before the potentially long close. The close
		// returns as soon as the process exits (usually seconds), but
		// Stop hooks can take up to 120s.
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSessionClosingGraceful))
	}

	// Publish the replacement already locked, and retain the old lock until
	// its process is closed. Incoming messages cannot race either boundary.
	newSession := sessions.newSession(msg.SessionKey, "", true)
	e.cleanupInteractiveState(interactiveKey)
	session.UnlockWithoutUpdate()

	e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgSessionAutoResetIdle, int(e.resetOnIdle/time.Minute)))
	return newSession
}

// trySteerBusyMessage attempts to append a busy-session message to the turn
// already in flight (busy_message_mode = "steer"). Returns true when the
// message was fully handled — either delivered into the current turn, dropped
// as stale, or the steer outcome is unknown (in which case the user was told
// and the message must NOT also be queued, to avoid duplicate delivery).
// Returns false when the caller should fall back to the FIFO queue: the
// session lacks the steer capability, or the steer was definitively rejected
// without delivering anything.
func (e *Engine) trySteerBusyMessage(p Platform, msg *Message, interactiveKey string, session *Session, sessions *SessionManager) bool {
	// Explicit per-request options describe a separate turn. Plain supplements
	// inherit the active turn, including one-shot options and changed defaults.
	if msg.AnswerProfile != "" || msg.ModelOverride != "" || msg.ReasoningEffortOverride != "" || msg.ServiceTierOverride != "" {
		return false
	}
	e.interactiveMu.Lock()
	state, hasState := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if !hasState || state == nil {
		return false
	}

	state.steerMu.Lock()
	defer state.steerMu.Unlock()
	state.mu.Lock()
	as := state.agentSession
	if state.restartAdmissionFenced {
		state.mu.Unlock()
		e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgRestarting, msg.Content))
		return true
	}
	if state.stopped || state.activeScheduled {
		state.mu.Unlock()
		return false
	}
	if !e.interactiveStateMatchesPlatformBindingLocked(state, p) {
		state.mu.Unlock()
		return false
	}
	if as != nil {
		if _, supported := as.(SteerableSession); !supported {
			state.mu.Unlock()
			return false
		}
	}
	if as == nil || state.contextSending || !state.presentationOpen {
		msg.steerWhenReady = true
		state.mu.Unlock()
		return false
	}
	if !as.Alive() {
		state.mu.Unlock()
		return false
	}
	if e.isStaleUserMessageLocked(state, msg.UserMessageTimeMs) {
		snap := userMessageWatermarkSnapshotLocked(state)
		state.mu.Unlock()
		e.logStaleUserMessageDropped("reject_before_steer", msg, interactiveKey, snap)
		return true
	}
	state.mu.Unlock()

	steerable, ok := as.(SteerableSession)
	if !ok {
		return false
	}

	e.steerQueuedMessagesLocked(state, steerable, interactiveKey, session, sessions)
	return e.deliverSteerMessage(p, msg, state, steerable, interactiveKey, session, sessions)
}

// deliverSteerMessage runs with steerMu held. Both fresh input and previously
// accepted startup supplements share acknowledgement and presentation handling.
func (e *Engine) deliverSteerMessage(p Platform, msg *Message, state *interactiveState, steerable SteerableSession, interactiveKey string, session *Session, sessions *SessionManager) bool {
	// Create the successor lifecycle card ("C2") in a pending steering phase
	// BEFORE the RPC so the sender gets immediate acknowledgement replying to
	// their own message (issue #27 card handoff).
	cardHandle, cardCopy := e.beginSteerPresentation(p, msg.ReplyCtx, msg.Content)

	historyContext := preparedMessageContext{Text: msg.Content}
	if hasMessageContext(p, msg.ReplyCtx) {
		// Read only discussion since the previous delivered input, regardless
		// of who is speaking. Background and request travel together.
		historyContext = e.prepareSteerMessageContext(p, msg.ReplyCtx, session, state, msg.Content, msg.MessageID)
		if historyContext.Err != nil {
			// The turn or this message was cancelled while reading; nothing was
			// delivered, so the caller may safely queue it instead.
			e.removeSteerPendingCard(p, cardHandle)
			return false
		}
	}

	prompt := e.buildCapabilityPrompt(state, e.buildSenderPrompt(historyContext.Text, msg.UserID, msg.UserName, msg.Platform, msg.SessionKey, msg.ChannelKey))
	steerImages := append(append([]ImageAttachment(nil), msg.Images...), historyContext.Images...)
	steerFiles := append(scopeFileAttachments(msg.Files, msg.MessageID), historyContext.Files...)
	state.mu.Lock()
	recalled := msg.steerWhenReady && msg.Recalled
	stopped := state.stopped
	if msg.steerWhenReady && !recalled && !stopped {
		msg.steerDispatching = true
	}
	state.mu.Unlock()
	if recalled || stopped {
		e.removeSteerPendingCard(p, cardHandle)
		return true
	}
	err := steerable.Steer(prompt, steerImages, steerFiles)
	switch {
	case err == nil:
		acceptMessageContext(session, sessions, historyContext)
		e.noteUserMessageAccepted(interactiveKey, msg.UserMessageTimeMs)
		session.TouchUserActivity()
		session.AddHistory("user", msg.Content)
		sessions.Save()
		slog.Info("busy message steered into active turn",
			"session", msg.SessionKey,
			"interactive_key", interactiveKey,
			"msg_id", msg.MessageID,
			"user", msg.UserName,
		)
		e.updateRecoveryReply(state, p, msg, cardHandle)
		committed := e.commitSteerPresentation(interactiveKey, steerHandoff{
			feedbackText:      feedbackUserContent(msg),
			messageID:         msg.MessageID,
			platform:          p,
			replyCtx:          msg.ReplyCtx,
			cardHandle:        cardHandle,
			richCardCopy:      cardCopy,
			hasRichCardCopy:   true,
			content:           msg.Content,
			fromVoice:         msg.FromVoice,
			userID:            msg.UserID,
			userMessageTimeMs: msg.UserMessageTimeMs,
		})
		switch {
		case committed && cardHandle != nil:
			// The successor card itself is the acknowledgement.
		case committed:
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgSteered, msg.Content))
		default:
			// The turn finalized while the steer RPC was in flight; the final
			// answer (already incorporating this input) went to the original
			// card. Resolve the pending successor card neutrally.
			body := e.i18n.TForText(MsgSteerMergedCompleted, msg.Content)
			if !e.patchSteerCard(p, cardHandle, CardStatusRedirected, "redirected", body, cardCopy) {
				e.reply(p, msg.ReplyCtx, body)
			}
		}
		return true
	case errors.Is(err, ErrSteerOutcomeUnknown):
		// The input may already be inside the active turn; re-queueing could
		// deliver it twice. Tell the user explicitly and stop here.
		slog.Warn("busy message steer outcome unknown; not queueing",
			"session", msg.SessionKey, "msg_id", msg.MessageID, "error", err)
		body := e.i18n.TForText(MsgSteerOutcomeUnknown, msg.Content)
		if !e.patchSteerCard(p, cardHandle, CardStatusError, "error", body, cardCopy) {
			e.reply(p, msg.ReplyCtx, body)
		}
		return true
	default:
		// Definitive non-acceptance (unsupported backend, no active turn,
		// turn mismatch, rejection): nothing was delivered, so the FIFO
		// fallback is safe and preserves the message. The transient pending
		// card is removed — the queued turn will create its own card and the
		// queue path sends its own textual acknowledgement.
		slog.Debug("busy message steer unavailable; falling back to queue",
			"session", msg.SessionKey, "msg_id", msg.MessageID, "error", err)
		e.removeSteerPendingCard(p, cardHandle)
		return false
	}
}

// Retry startup supplements as soon as Send succeeds. The same mutex used by
// live steering and turn transitions keeps one consumer and one target turn.
func (e *Engine) steerQueuedMessages(state *interactiveState, interactiveKey string, session *Session, sessions *SessionManager) {
	state.mu.Lock()
	ready := !state.steerWorkerRunning && !state.contextSending && state.presentationOpen && !state.activeScheduled && !state.stopped && !state.restartAdmissionFenced
	pending := false
	for _, queued := range state.pendingMessages {
		pending = pending || queued.pendingSteer != nil
	}
	if !ready || !pending || state.agentSession == nil || !state.agentSession.Alive() || e.ctx.Err() != nil {
		state.mu.Unlock()
		return
	}
	state.steerWorkerRunning = true
	state.mu.Unlock()
	done := e.updates().retainWork()
	go func() {
		defer done()
		state.steerMu.Lock()
		state.mu.Lock()
		as := state.agentSession
		ready := !state.contextSending && state.presentationOpen && !state.activeScheduled && !state.stopped && !state.restartAdmissionFenced
		state.mu.Unlock()
		if ready && as != nil && as.Alive() {
			steerable, _ := as.(SteerableSession)
			e.steerQueuedMessagesLocked(state, steerable, interactiveKey, session, sessions)
		}
		state.steerMu.Unlock()
		state.mu.Lock()
		state.steerWorkerRunning = false
		state.mu.Unlock()
		// A queue append may have raced the worker's final empty check.
		e.steerQueuedMessages(state, interactiveKey, session, sessions)
	}()
}

func (e *Engine) steerQueuedMessagesLocked(state *interactiveState, steerable SteerableSession, interactiveKey string, session *Session, sessions *SessionManager) {
	for {
		state.mu.Lock()
		var msg *Message
		var platform Platform
		for i, queued := range state.pendingMessages {
			if queued.pendingSteer != nil {
				if !e.interactiveStateMatchesPlatformBindingLocked(state, queued.platform) {
					state.pendingMessages[i].pendingSteer = nil
					continue
				}
				msg, platform = queued.pendingSteer, queued.platform
				break
			}
		}
		stopped := state.stopped || state.restartAdmissionFenced
		state.mu.Unlock()
		if msg == nil || stopped {
			return
		}
		// This input already passed admission. A newer queued/steered message
		// must not cause it to be rejected by the redelivery watermark.
		handled := false
		if steerable != nil {
			handled = e.deliverSteerMessage(platform, msg, state, steerable, interactiveKey, session, sessions)
		}
		state.mu.Lock()
		for i := range state.pendingMessages {
			if state.pendingMessages[i].pendingSteer != msg {
				continue
			}
			if handled {
				state.pendingMessages[i].chatRecovery.finish()
				state.pendingMessages = append(state.pendingMessages[:i], state.pendingMessages[i+1:]...)
				state.syncQueueActivityLocked()
			} else {
				// Definitive rejection keeps its original FIFO position. Unknown
				// outcomes count as handled and are never delivered a second time.
				state.pendingMessages[i].pendingSteer = nil
			}
			break
		}
		state.mu.Unlock()
		if !handled {
			e.reply(platform, msg.ReplyCtx, e.i18n.TForText(MsgMessageQueued, msg.Content))
		}
	}
}

// beginSteerPresentation creates the successor lifecycle card replying to the
// steered message, shown in a pending "steering" phase until the backend
// confirms acceptance. Returns a nil handle when the platform or display mode
// does not use rich cards (callers then keep plain-text acknowledgements).
// The returned copy is resolved from the steered message's own language.
func (e *Engine) beginSteerPresentation(p Platform, replyCtx any, content string) (any, RichCardCopy) {
	cardCopy := e.i18n.RichCardCopyForText(content)
	display, _ := e.displayRuntimeSnapshot()
	if display.CardMode != "rich" {
		return nil, cardCopy
	}
	supporter, okSupport := p.(RichCardSupporter)
	starter, okStart := p.(PreviewStarter)
	if !okSupport || !okStart {
		return nil, cardCopy
	}
	var card string
	if localized, ok := p.(LocalizedRichCardSupporter); ok {
		card = localized.BuildLocalizedRichCard(CardStatusWorking, "steering", nil, "", false, "", cardCopy)
	} else {
		card = supporter.BuildRichCard(CardStatusWorking, "steering", nil, "", false, "")
	}
	handle, err := starter.SendPreviewStart(e.ctx, replyCtx, card)
	if err != nil {
		slog.Debug("steer: failed to create pending successor card", "platform", p.Name(), "error", err)
		return nil, cardCopy
	}
	return handle, cardCopy
}

// patchSteerCard patches a steer-related lifecycle card into a given state.
// Returns false when the card cannot be updated (nil handle or unsupported
// platform); callers then fall back to a plain text message.
func (e *Engine) patchSteerCard(p Platform, handle any, status CardStatus, phase string, body string, cardCopy RichCardCopy) bool {
	if handle == nil {
		return false
	}
	supporter, okSupport := p.(RichCardSupporter)
	updater, okUpdate := p.(MessageUpdater)
	if !okSupport || !okUpdate {
		return false
	}
	var card string
	if localized, ok := p.(LocalizedRichCardSupporter); ok {
		card = localized.BuildLocalizedRichCard(status, phase, nil, body, false, "", cardCopy)
	} else {
		card = supporter.BuildRichCard(status, phase, nil, body, false, "")
	}
	if err := updater.UpdateMessage(e.ctx, handle, card); err != nil {
		slog.Debug("steer: failed to patch lifecycle card", "platform", p.Name(), "status", string(status), "error", err)
		return false
	}
	return true
}

// removeSteerPendingCard deletes a transient pending successor card after a
// definitive steer rejection whose fallback re-routes the message elsewhere
// (e.g. into the FIFO queue, where its own turn will create a fresh card).
func (e *Engine) removeSteerPendingCard(p Platform, handle any) {
	if handle == nil {
		return
	}
	cleaner, ok := p.(PreviewCleaner)
	if !ok {
		return
	}
	if err := cleaner.DeletePreviewMessage(e.ctx, handle); err != nil {
		slog.Debug("steer: failed to remove pending successor card", "platform", p.Name(), "error", err)
	}
}

// commitSteerPresentation hands the successor presentation to the event loop.
// Returns false when the turn's presentation is no longer open (the turn
// finalized while the steer RPC was in flight); the caller then resolves the
// successor card itself.
func (e *Engine) commitSteerPresentation(interactiveKey string, h steerHandoff) bool {
	e.interactiveMu.Lock()
	state := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if state == nil {
		return false
	}
	state.mu.Lock()
	if !state.presentationOpen {
		state.mu.Unlock()
		return false
	}
	state.pendingHandoffs = append(state.pendingHandoffs, h)
	// Authorization-sensitive Agent actions must observe the newest steer as
	// soon as the backend acceptance is committed, not only after the event loop
	// gets around to adopting its presentation card.
	e.adoptSteerFeedbackLocked(state, h)
	state.activity.steer(h.platform, h.messageID)
	state.currentUserID = h.userID
	if h.userMessageTimeMs > state.currentTurnUserMessageTimeMs {
		state.currentTurnUserMessageTimeMs = h.userMessageTimeMs
	}
	ch := state.handoffSignalChLocked()
	state.mu.Unlock()
	select {
	case ch <- struct{}{}:
	default:
	}
	return true
}

// queueMessageForBusySession queues a message for later delivery when the
// session is busy. The message is NOT sent to agent stdin at queue time;
// the event loop sends it after the current turn's EventResult is received.
// Returns true if the message was successfully queued, false otherwise.
func (e *Engine) queueMessageForBusySession(p Platform, msg *Message, interactiveKey string, session *Session) bool {
	e.interactiveMu.Lock()
	state, hasState := e.interactiveStates[interactiveKey]
	if !hasState || state == nil {
		e.interactiveMu.Unlock()
		return false
	}
	// Keep interactiveMu until state.mu is held. Otherwise a starting session can
	// replace a placeholder state between lookup and queue append, losing the
	// queued message before adoptPendingFromPlaceholder sees it.
	state.mu.Lock()
	e.interactiveMu.Unlock()
	defer state.mu.Unlock()
	if state.restartAdmissionFenced {
		e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgRestarting, msg.Content))
		return true
	}

	// Allow queueing when agentSession is nil (session is starting up,
	// issue #565). Only reject if the session was established and died.
	if state.agentSession != nil && !state.agentSession.Alive() {
		return false
	}
	if msg.AnswerProfile != "" && state.agentSession != nil {
		if _, ok := state.agentSession.(TurnOptionsSession); !ok {
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgProfileNotSupported, msg.Content))
			return true
		}
	}
	if msg.ModelOverride != "" && state.agentSession != nil {
		if _, ok := state.agentSession.(TurnOptionsSession); !ok {
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgTaskModelNotSupported, msg.Content))
			return true
		}
	}
	if msg.ServiceTierOverride != "" && state.agentSession != nil {
		_, optionsOK := state.agentSession.(TurnOptionsSession)
		turnAgent := state.agent
		if turnAgent == nil {
			turnAgent = e.agent
		}
		_, catalogOK := serviceTierCatalog(turnAgent, state.agentSession)
		if !optionsOK || !catalogOK {
			msg.scheduledResult.complete(fmt.Errorf("task service_tier is unsupported by this backend"))
			return true
		}
	}
	if msg.ReasoningEffortOverride != "" && state.agentSession != nil {
		if _, ok := state.agentSession.(TurnOptionsSession); !ok {
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgTaskReasoningNotSupported, msg.Content))
			return true
		}
	}

	// Admission stores input without sending it. Startup supplements use
	// native Steer once ready; separate requests use Send after EventResult.
	if (msg.chatRecovery == nil || !msg.chatRecovery.resuming) && e.isStaleUserMessageLocked(state, msg.UserMessageTimeMs) {
		snap := userMessageWatermarkSnapshotLocked(state)
		e.logStaleUserMessageDropped("reject_before_queue", msg, interactiveKey, snap)
		return true
	}
	if len(state.pendingMessages) >= e.maxQueuedMessages {
		depth := len(state.pendingMessages)
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.TForText(MsgQueueFull, msg.Content), depth))
		return true // handled: queue-full reply sent
	}
	recoveryAgent := state.agent
	if recoveryAgent == nil {
		recoveryAgent = e.agent
	}
	recovery, err := e.beginChatRecovery(p, msg, session, recoveryAgent, interactiveKey, state.workspaceDir)
	if err != nil {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgError), recoveryError(err)))
		return true
	}
	var pendingSteer *Message
	// A durable startup supplement remains FIFO. Native steering has no
	// pre-submission receipt here; replaying its separate checkpoint after a
	// lost steer acknowledgement could execute the same input twice.
	if msg.steerWhenReady && recovery == nil && e.interactiveStateMatchesPlatformBindingLocked(state, p) {
		copy := *msg
		pendingSteer = &copy
	}
	state.pendingMessages = append(state.pendingMessages, queuedMessage{
		chatRecovery:            recovery,
		pendingSteer:            pendingSteer,
		feedbackText:            feedbackUserContent(msg),
		messageID:               msg.MessageID,
		platform:                p,
		replyCtx:                msg.ReplyCtx,
		content:                 msg.Content,
		images:                  msg.Images,
		files:                   msg.Files,
		fromVoice:               msg.FromVoice,
		userID:                  msg.UserID,
		userName:                msg.UserName,
		msgPlatform:             msg.Platform,
		msgSessionKey:           msg.SessionKey,
		channelKey:              msg.ChannelKey,
		answerProfile:           msg.AnswerProfile,
		modelOverride:           msg.ModelOverride,
		reasoningEffortOverride: msg.ReasoningEffortOverride,
		serviceTierOverride:     msg.ServiceTierOverride,
		userMessageTimeMs:       msg.UserMessageTimeMs,
	})
	if session != nil {
		session.TouchUserActivity()
	}
	queueDepth := len(state.pendingMessages)
	state.activityQueue.tracker = &e.activity
	state.syncQueueActivityLocked()

	slog.Debug("user message accepted into queue",
		"session", msg.SessionKey,
		"interactive_key", interactiveKey,
		"msg_id", msg.MessageID,
		"msg_create_time_ms", msg.UserMessageTimeMs,
		"queue_depth", queueDepth,
	)

	slog.Info("message queued for busy session",
		"session", msg.SessionKey,
		"user", msg.UserName,
		"queue_depth", queueDepth,
	)
	if pendingSteer != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgSteerPending, msg.Content))
		// Send may have become ready between the initial steer attempt and
		// this append. Wake its event loop so that window cannot strand input.
		select {
		case state.handoffSignalChLocked() <- struct{}{}:
		default:
		}
	} else if msg.chatRecovery == nil || !msg.chatRecovery.resuming {
		e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgMessageQueued, msg.Content))
	}
	return true
}

// ensureInteractiveStateForQueueing creates a placeholder interactiveState
// entry if none exists. This allows messages arriving while the agent session
// is still starting up to be queued instead of dropped (issue #565).
// The placeholder has agentSession==nil; getOrCreateInteractiveStateWith will
// replace it with a fully initialized state once the agent process is spawned.
func (e *Engine) ensureInteractiveStateForQueueing(key string, p Platform, replyCtx any) {
	e.interactiveMu.Lock()
	defer e.interactiveMu.Unlock()
	if _, ok := e.interactiveStates[key]; !ok {
		e.interactiveStates[key] = &interactiveState{
			platform:         p,
			replyCtx:         replyCtx,
			eventsNeedResync: true,
			toolBindingKey:   platformToolBindingKey(p),
		}
	}
}

// drainOrphanedQueue is called when a message was queued but the drain loop
// has already exited. It processes all pending messages in the state, similar
// to the drain loop in processInteractiveMessageWith but as a standalone
// goroutine.
func (e *Engine) drainOrphanedQueue(session *Session, sessions *SessionManager, interactiveKey string, agent Agent, workspaceDir string) {
	unlocked := false
	defer func() {
		if !unlocked {
			session.Unlock()
		}
	}()

	e.interactiveMu.Lock()
	state, hasState := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()

	if !hasState || state == nil || state.agentSession == nil || !state.agentSession.Alive() {
		if hasState && state != nil {
			e.notifyDroppedQueuedMessages(state, fmt.Errorf("agent session ended"))
		}
		return
	}

	// Stop unsolicited reader before draining — drainPendingMessages reads
	// from Events() and we must not have concurrent readers.
	e.stopUnsolicitedReader(state)

	unlocked = e.drainPendingMessages(state, session, sessions, interactiveKey)
	if e.dispatchDeferredRestartAfterDrain(state, session, &unlocked) {
		return
	}

	// Restart unsolicited reader if the session is still alive and clean.
	state.mu.Lock()
	alive := state.agentSession != nil && state.agentSession.Alive() && !state.stopped && !state.eventsNeedResync
	state.mu.Unlock()
	if alive {
		e.startUnsolicitedReader(state, session, sessions, interactiveKey, workspaceDir)
	}
}

// ──────────────────────────────────────────────────────────────
// Voice message handling
// ──────────────────────────────────────────────────────────────

func (e *Engine) handleVoiceMessage(p Platform, msg *Message) {
	if !e.speech.Enabled || e.speech.STT == nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgVoiceNotEnabled))
		return
	}

	audio := msg.Audio
	if NeedsConversion(audio.Format) && !HasFFmpeg() {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgVoiceNoFFmpeg))
		return
	}

	slog.Info("transcribing voice message",
		"platform", msg.Platform, "user", msg.UserName,
		"format", audio.Format, "size", len(audio.Data),
	)
	e.send(p, msg.ReplyCtx, e.i18n.T(MsgVoiceTranscribing))

	text, err := TranscribeAudio(e.ctx, e.speech.STT, audio, e.speech.Language)
	if err != nil {
		slog.Error("speech transcription failed", "error", err)
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgVoiceTranscribeFailed), err))
		return
	}

	text = strings.TrimSpace(text)
	if text == "" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgVoiceEmpty))
		return
	}

	slog.Info("voice transcribed", "text_len", len(text))
	e.send(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgVoiceTranscribed), text))

	// Replace audio with transcribed text and re-dispatch
	msg.Audio = nil
	msg.Content = text
	msg.FromVoice = true
	e.handleMessage(p, msg)
}

// ──────────────────────────────────────────────────────────────
// Permission handling
// ──────────────────────────────────────────────────────────────

func (e *Engine) handlePendingPermission(p Platform, msg *Message, content string, interactiveKey string) bool {
	iKey := interactiveKey
	if iKey == "" {
		iKey = e.interactiveKeyForSessionKey(msg.SessionKey)
	}

	state, pending := e.lookupPending(iKey)

	if state == nil || pending == nil {
		// Fallback: cron new-per-run sessions use composite keys like
		// "key#cron:sid" which won't match the plain sessionKey from
		// platform permission button callbacks.
		e.interactiveMu.Lock()
		prefix := iKey + "#cron:"
		var cronKeys []string
		for k := range e.interactiveStates {
			if strings.HasPrefix(k, prefix) {
				cronKeys = append(cronKeys, k)
			}
		}
		e.interactiveMu.Unlock()
		// If multiple cron runs coexist for the same session, pick
		// the first with a pending permission. In practice only one
		// cron run per session should be in the pending state at a
		// time, so this loop is bounded and deterministic for the
		// expected case.
		for _, k := range cronKeys {
			state, pending = e.lookupPending(k)
			if state != nil && pending != nil {
				goto found
			}
		}

		// Stale platform-callback permission click (e.g. user tapped an old
		// "Allow"/"Deny" button after the session was reset, the bot was
		// restarted, or the card message ID was redelivered). Drop silently so
		// the synthesized "allow"/"deny" payload is not forwarded to the
		// agent as user input (issue #826). Only applies to permission
		// callbacks — plain text "allow"/"deny" from a real user falls
		// through to the normal message handler below.
		if msg.IsPermissionResponse {
			slog.Debug("dropping stale permission callback (no interactive state)",
				"session", msg.SessionKey, "content", content)
			return true
		}
		return false
	}
found:

	// AskUserQuestion: interpret user response as an answer, not a permission decision
	if len(pending.Questions) > 0 {
		// Reject empty or whitespace-only content: some platforms echo delivery
		// receipts or read-notifications as zero-length messages, and they must
		// not be accepted as answers — otherwise the tool gets empty answers
		// within ~500ms before the user has a chance to respond (#1086).
		if strings.TrimSpace(content) == "" {
			return false
		}

		curIdx := pending.CurrentQuestion
		q := pending.Questions[curIdx]
		answer := e.resolveAskQuestionAnswer(q, content)

		if pending.Answers == nil {
			pending.Answers = make(map[int]string)
		}
		pending.Answers[curIdx] = answer

		// More questions remaining — advance to next and send new card
		if curIdx+1 < len(pending.Questions) {
			pending.CurrentQuestion = curIdx + 1
			e.reply(p, msg.ReplyCtx, fmt.Sprintf("✅ %s: **%s**", q.Question, answer))
			e.sendAskQuestionPrompt(p, msg.ReplyCtx, pending.Questions, curIdx+1)
			return true
		}

		// All questions answered — build response and resolve
		updatedInput := buildAskQuestionResponse(pending.ToolInput, pending.Questions, pending.Answers)

		if err := state.agentSession.RespondPermission(pending.RequestID, PermissionResult{
			Behavior:     "allow",
			UpdatedInput: updatedInput,
		}); err != nil {
			slog.Error("failed to send AskUserQuestion response", "error", err)
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgError), err))
		} else {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf("✅ %s: **%s**", q.Question, answer))
		}

		state.mu.Lock()
		state.pending = nil
		state.mu.Unlock()
		pending.resolve()
		return true
	}

	lower := strings.ToLower(strings.TrimSpace(content))

	if isApproveAllResponse(lower) {
		state.mu.Lock()
		state.approveAll = true
		state.mu.Unlock()

		if err := state.agentSession.RespondPermission(pending.RequestID, PermissionResult{
			Behavior:     "allow",
			UpdatedInput: pending.ToolInput,
		}); err != nil {
			slog.Error("failed to send permission response", "error", err)
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgError), err))
		} else {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPermissionApproveAll))
		}
	} else if isAllowResponse(lower) {
		if err := state.agentSession.RespondPermission(pending.RequestID, PermissionResult{
			Behavior:     "allow",
			UpdatedInput: pending.ToolInput,
		}); err != nil {
			slog.Error("failed to send permission response", "error", err)
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgError), err))
		} else {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPermissionAllowed))
		}
	} else if isDenyResponse(lower) {
		if err := state.agentSession.RespondPermission(pending.RequestID, PermissionResult{
			Behavior: "deny",
			Message:  "User denied this tool use.",
		}); err != nil {
			slog.Error("failed to send deny response", "error", err)
		}
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPermissionDenied))
	} else {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPermissionHint))
		return true
	}

	state.mu.Lock()
	state.pending = nil
	state.mu.Unlock()
	pending.resolve()

	return true
}

// lookupPending returns the interactive state and its pending permission for
// the given key, or nil/nil if the state is absent or has no pending. Caller
// must NOT hold interactiveMu.
func (e *Engine) lookupPending(iKey string) (*interactiveState, *pendingPermission) {
	e.interactiveMu.Lock()
	state := e.interactiveStates[iKey]
	e.interactiveMu.Unlock()
	if state == nil {
		return nil, nil
	}
	state.mu.Lock()
	pending := state.pending
	state.mu.Unlock()
	return state, pending
}

// resolveAskQuestionAnswer converts user input into answer text.
// It handles button callbacks ("askq:qIdx:optIdx"), numeric selections ("1", "1,3"), and free text.
func (e *Engine) resolveAskQuestionAnswer(q UserQuestion, input string) string {
	input = strings.TrimSpace(input)

	// Handle card button callback: "askq:qIdx:optIdx"
	if strings.HasPrefix(input, "askq:") {
		parts := strings.SplitN(input, ":", 3)
		if len(parts) == 3 {
			if idx, err := strconv.Atoi(parts[2]); err == nil && idx >= 1 && idx <= len(q.Options) {
				return q.Options[idx-1].Label
			}
		}
		// Legacy format "askq:N"
		if len(parts) == 2 {
			if idx, err := strconv.Atoi(parts[1]); err == nil && idx >= 1 && idx <= len(q.Options) {
				return q.Options[idx-1].Label
			}
		}
	}

	// Try numeric index(es)
	if q.MultiSelect {
		parts := strings.FieldsFunc(input, func(r rune) bool { return r == ',' || r == '，' || r == ' ' })
		var labels []string
		allNumeric := true
		for _, p := range parts {
			p = strings.TrimSpace(p)
			idx, err := strconv.Atoi(p)
			if err != nil || idx < 1 || idx > len(q.Options) {
				allNumeric = false
				break
			}
			labels = append(labels, q.Options[idx-1].Label)
		}
		if allNumeric && len(labels) > 0 {
			return strings.Join(labels, ", ")
		}
	} else {
		if idx, err := strconv.Atoi(input); err == nil && idx >= 1 && idx <= len(q.Options) {
			return q.Options[idx-1].Label
		}
	}

	return input
}

// buildAskQuestionResponse constructs the updatedInput for AskUserQuestion control_response.
func buildAskQuestionResponse(originalInput map[string]any, questions []UserQuestion, collected map[int]string) map[string]any {
	result := make(map[string]any)
	for k, v := range originalInput {
		result[k] = v
	}
	answers := make(map[string]any)
	for idx, ans := range collected {
		if idx >= 0 && idx < len(questions) {
			answers[questions[idx].Question] = ans
		}
	}
	result["answers"] = answers
	return result
}

// permissionTokenSeparator reports whether r is a token boundary for
// permission keyword matching. It splits on Unicode whitespace plus the
// punctuation users typically write around an @mention or as filler in
// a chat reply, including full-width / Chinese variants.
//
// `@` is intentionally a separator so `@bot 允许` tokenises to
// ["bot", "允许"] without the keyword swallowing the mention prefix.
//
// We deliberately do not split on every Unicode punctuation rune (e.g. `'`
// inside contractions) — only the ones that show up in real IM messages
// — so unrelated words stay intact.
func permissionTokenSeparator(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '@', '＠',
		',', '，',
		'.', '。',
		'!', '！',
		'?', '？',
		':', '：',
		';', '；',
		'(', ')', '（', '）',
		'[', ']', '【', '】',
		'"', '\'', '“', '”', '‘', '’',
		'、', '·':
		return true
	}
	return false
}

// splitPermissionTokens lower-cases s and tokenises it on
// permissionTokenSeparator boundaries. Returns nil for the empty input
// so callers can range over it without a length check.
func splitPermissionTokens(s string) []string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return nil
	}
	return strings.FieldsFunc(s, permissionTokenSeparator)
}

// matchPermissionKeyword reports whether s contains any of the
// single-token keywords in `keywords`, OR equals any of the
// multi-token phrases in `phrases` (matched by joining the tokens
// with a single ASCII space, which canonicalises full-width spacing
// and adjacent @mentions).
//
// Single-token keywords are matched per-token (strict equality on a
// token boundary) so that "@bot 允许", "允许 @bot", "好的 allow" all
// match while "禁止允许这种" does NOT (it tokenises to a single
// 4-character CJK word, no token equals "允许"). Multi-token phrases
// are matched as a sequence so "@bot 允许 所有" still hits
// "允许 所有" without falling back to per-token "允许" — this is what
// keeps `/approve all` distinct from `/allow`.
func matchPermissionKeyword(s string, phrases []string, keywords []string) bool {
	tokens := splitPermissionTokens(s)
	if len(tokens) == 0 {
		return false
	}
	if len(phrases) > 0 {
		joined := strings.Join(tokens, " ")
		for _, ph := range phrases {
			if joined == ph {
				return true
			}
			// Sliding window over tokens to allow extra surrounding
			// tokens like "@bot allow all please".
			pTokens := strings.Fields(ph)
			if len(pTokens) > 1 && len(pTokens) <= len(tokens) {
				for i := 0; i+len(pTokens) <= len(tokens); i++ {
					match := true
					for j, pt := range pTokens {
						if tokens[i+j] != pt {
							match = false
							break
						}
					}
					if match {
						return true
					}
				}
			}
		}
	}
	for _, tok := range tokens {
		for _, w := range keywords {
			if tok == w {
				return true
			}
		}
	}
	return false
}

// approveAllPhrases / approveAllSingleTokens / allowKeywords / denyKeywords
// are the recognised vocabularies for permission responses. Kept as
// package-level vars so the test suite can assert the exact lists.
var (
	approveAllPhrases = []string{
		"allow all", "approve all", "yes all",
	}
	approveAllSingleTokens = []string{
		"allowall",
		"允许所有", "允许全部", "全部允许", "所有允许", "都允许", "全部同意",
	}
	allowKeywords = []string{
		"allow", "yes", "y", "ok", "approve",
		"允许", "同意", "可以", "好", "好的", "是", "确认",
	}
	denyKeywords = []string{
		"deny", "no", "n", "reject", "cancel",
		"拒绝", "不允许", "不行", "不", "否", "取消",
	}
)

// isApproveAllResponse reports whether s expresses "allow all" intent.
// Multi-token phrases (e.g. "allow all") are matched first; single-token
// CJK forms (e.g. "允许所有") are matched per-token so a leading or
// trailing @mention does not break recognition.
func isApproveAllResponse(s string) bool {
	return matchPermissionKeyword(s, approveAllPhrases, approveAllSingleTokens)
}

// isAllowResponse reports whether s expresses an "allow" intent.
// Tokenised so that group-chat replies like "@产品经理 允许" still match
// — see internal task t-20260614-ayc85z.
func isAllowResponse(s string) bool {
	return matchPermissionKeyword(s, nil, allowKeywords)
}

// isDenyResponse reports whether s expresses a "deny" intent.
// Tokenised so that group-chat replies like "@产品经理 拒绝" still match.
func isDenyResponse(s string) bool {
	return matchPermissionKeyword(s, nil, denyKeywords)
}

// ──────────────────────────────────────────────────────────────
// Interactive agent processing
// ──────────────────────────────────────────────────────────────

func (e *Engine) processInteractiveMessage(p Platform, msg *Message, session *Session) {
	// Only heartbeat and webhook injection use this entry point. Mark the
	// message, not the session: a queued user turn still gets its own activity.
	msg.synthetic = true
	e.processInteractiveMessageWith(p, msg, session, e.agent, e.sessions, msg.SessionKey, "", "")
}

// processInteractiveMessageWith is the core interactive processing loop.
// It accepts an explicit agent, interactiveKey (for the interactiveStates map),
// and workspaceDir so that multi-workspace mode can route to per-workspace agents.
// ccSessionKey, when non-empty, is used for CC_SESSION_KEY in the agent env; otherwise interactiveKey is used.
func (e *Engine) processInteractiveMessageWith(p Platform, msg *Message, session *Session, agent Agent, sessions *SessionManager, interactiveKey string, workspaceDir string, ccSessionKey string) {
	// session.Unlock() is NOT deferred here — it is called explicitly in
	// the drain loop below while holding state.mu to close the race window
	// between "queue is empty" and "session unlocked". A deferred fallback
	// ensures the lock is released on early-return paths.
	unlocked := false
	defer func() {
		if !unlocked {
			session.Unlock()
		}
	}()

	if e.ctx.Err() != nil {
		msg.scheduledResult.complete(e.ctx.Err())
		return
	}

	var activity *turnActivity
	if msg.scheduledResult == nil && !msg.synthetic {
		activity = e.startActivity(p, msg.MessageID, session, sessions, workspaceDir, msg.chatRecovery, time.Now())
		defer activity.fail("agent_start") // only fires if startup exits before the event loop
	}
	recovery, recoveryErr := e.beginChatRecovery(p, msg, session, agent, interactiveKey, workspaceDir)
	if recoveryErr != nil {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgError), recoveryError(recoveryErr)))
		return
	}
	if recovery != nil && recovery.closed() {
		activity.discard()
		return
	}
	turnStart := time.Now()

	turnRichCardCopy := e.i18n.RichCardCopyForText(msg.Content)
	feedbackTurn := e.beginFeedbackTurn(p, msg, session, agent)
	e.i18n.DetectAndSet(msg.Content)
	if !recovery.hadHistory() {
		session.AddHistory("user", msg.Content)
	}
	// Persist user message immediately so crashes between user input and
	// assistant reply don't lose it (the assistant-side Save below depends
	// on the turn completing without a process crash).

	// Use the agent override when available (multi-workspace mode)
	var agentOverride Agent
	if agent != e.agent {
		agentOverride = agent
	}
	e.interactiveMu.Lock()
	if placeholder := e.interactiveStates[interactiveKey]; placeholder != nil {
		placeholder.mu.Lock()
		placeholder.chatRecovery = recovery
		if placeholder.agentSession == nil {
			placeholder.activity = activity
			activity.queued(len(placeholder.pendingMessages))
		}
		placeholder.mu.Unlock()
	}
	e.interactiveMu.Unlock()
	if err := recovery.saveHistory(sessions); err != nil {
		recovery.finish()
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgError), recoveryError(err)))
		return
	}
	state := e.getOrCreateInteractiveStateWith(interactiveKey, p, msg.ReplyCtx, session, sessions, agentOverride, ccSessionKey, msg.Content)
	state.mu.Lock()
	state.chatRecovery = recovery
	state.activity = activity
	activity.queued(len(state.pendingMessages))
	state.mu.Unlock()
	defer func() {
		if !state.suspendedForRestart() && !e.isChatRecoveryShutdown() {
			state.recoveryTurn().finish()
		}
	}()

	// Set workspaceDir on the state for idle reaper identification
	if workspaceDir != "" {
		state.mu.Lock()
		state.workspaceDir = workspaceDir
		state.mu.Unlock()
	}

	// Update reply context for this turn
	state.mu.Lock()
	state.feedbackTurn = feedbackTurn
	if state.currentMessageID != msg.MessageID {
		state.lastRecallProbeMessageID = ""
		state.lastRecallProbeAt = time.Time{}
		state.recallProbeInFlight = false
	}
	state.platform = p
	state.replyCtx = msg.ReplyCtx
	state.currentMessageID = msg.MessageID
	state.currentReplyUserID = msg.UserID
	state.currentTurnUserMessageTimeMs = msg.UserMessageTimeMs
	state.activeScheduled = msg.scheduledResult != nil
	state.contextSending = true
	state.mu.Unlock()
	e.activateAgentTurnCredential(state, msg.UserID, msg.SessionKey)
	state.setTurnRichCardCopy(msg.MessageID, turnRichCardCopy)
	stopRecallMonitor := e.startMessageRecallMonitor(interactiveKey)
	defer stopRecallMonitor()

	if state.agentSession == nil {
		cause := state.startError
		if cause == nil {
			cause = errors.New("agent session did not start")
		}
		msg.scheduledResult.complete(cause)
		e.recordFeedbackFailure(state, "agent_start", cause)
		if errors.Is(state.startError, ErrAuthenticationRequired) {
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgRichCardAuthRequiredBody, msg.Content))
		} else {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgFailedToStartAgentSession))
		}
		return
	}
	if msg.AnswerProfile != "" {
		if _, ok := state.agentSession.(TurnOptionsSession); !ok {
			e.recordFeedbackFailure(state, "profile_unsupported", errors.New("agent session does not support answer profiles"))
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgProfileNotSupported, msg.Content))
			return
		}
	}
	if msg.ModelOverride != "" {
		if _, ok := state.agentSession.(TurnOptionsSession); !ok {
			msg.scheduledResult.complete(ErrModelOverrideUnsupported)
			e.recordFeedbackFailure(state, "model_override_unsupported", ErrModelOverrideUnsupported)
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgTaskModelNotSupported, msg.Content))
			return
		}
	}
	if msg.ServiceTierOverride != "" {
		_, optionsOK := state.agentSession.(TurnOptionsSession)
		_, catalogOK := serviceTierCatalog(agent, state.agentSession)
		if !optionsOK || !catalogOK {
			msg.scheduledResult.complete(fmt.Errorf("task service_tier is unsupported by this backend"))
			return
		}
	}
	if msg.ReasoningEffortOverride != "" {
		if _, ok := state.agentSession.(TurnOptionsSession); !ok {
			msg.scheduledResult.complete(ErrReasoningEffortOverrideUnsupported)
			e.recordFeedbackFailure(state, "reasoning_effort_override_unsupported", ErrReasoningEffortOverrideUnsupported)
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgTaskReasoningNotSupported, msg.Content))
			return
		}
	}

	if workspaceDir != "" && e.workspacePool != nil {
		ws := e.workspacePool.GetOrCreate(workspaceDir)
		ws.BeginTurn()
		defer ws.EndTurn()
	}

	// Apply per-message permission mode override (e.g. cron jobs with mode = "bypassPermissions").
	// Defer restores only when SetLiveMode succeeds for the override.
	if msg.ModeOverride != "" {
		if switcher, ok := state.agentSession.(LiveModeSwitcher); ok {
			if switcher.SetLiveMode(msg.ModeOverride) {
				defer func() {
					defaultMode := "default"
					if ma, ok := e.agent.(interface{ GetMode() string }); ok {
						if m := ma.GetMode(); m != "" {
							defaultMode = m
						}
					}
					switcher.SetLiveMode(defaultMode)
				}()
			}
		}
	}

	// Start typing indicator if platform supports it.
	// Ownership is transferred to processInteractiveEvents which manages
	// stopping/restarting it across queued message turns.
	var stopTyping func()
	if ti, ok := p.(TypingIndicator); ok {
		stopTyping = ti.StartTyping(e.ctx, msg.ReplyCtx)
	}
	defer func() {
		// Stop typing if ownership was NOT transferred to processInteractiveEvents
		// (i.e. an early return before that call).
		if stopTyping != nil {
			stopTyping()
		}
	}()

	// Stop the unsolicited reader (if running) and hand off event channel
	// ownership to this foreground turn. Only drain events when the previous
	// turn ended abnormally (eventsNeedResync=true, the default).
	e.stopUnsolicitedReader(state)

	historyContext := preparedMessageContext{}
	if !recovery.resumesNativeTurn() {
		historyContext = e.prepareMessageContext(p, msg.ReplyCtx, session, state, msg.Content, msg.MessageID)
	}
	if historyContext.Err != nil {
		finishMessageContextInput(state)
		msg.scheduledResult.complete(historyContext.Err)
		activity.fail("prompt_send")
		return
	}
	promptContent := e.buildCapabilityPrompt(state, e.buildSenderPrompt(historyContext.Text, msg.UserID, msg.UserName, msg.Platform, msg.SessionKey, msg.ChannelKey))

	sendStart := time.Now()
	state.steerMu.Lock()
	state.mu.Lock()
	state.currentMessageID = msg.MessageID
	state.fromVoice = msg.FromVoice
	state.sideText = ""
	state.activeAnswerProfile = msg.AnswerProfile
	speedTier := sessions.ServiceTier(session)
	if msg.ServiceTierOverride != "" {
		speedTier = msg.ServiceTierOverride
	}
	state.activeServiceTier = speedTier
	as := state.agentSession // capture under lock to avoid race with cleanup
	needResync := state.eventsNeedResync
	state.mu.Unlock()
	state.steerMu.Unlock()
	// The context read can wait on network IO. Include late previous-turn
	// events in the resync drain immediately before sending this turn.
	if needResync && as != nil {
		drainEvents(as.Events())
	}

	// Run Send concurrently with processInteractiveEvents. Some agents block inside
	// Send until the prompt turn finishes (e.g. ACP session/prompt); they may emit
	// EventPermissionRequest while blocked — the event loop must run in parallel.
	sendDone := make(chan error, 1)
	go func() {
		if as == nil {
			finishMessageContextInput(state)
			sendDone <- fmt.Errorf("agent session became nil")
			return
		}
		overrides, err := e.prepareSessionTurnOverrides(agent, sessions, session, as, msg.SessionKey, msg.AnswerProfile, msg.ModelOverride, msg.ReasoningEffortOverride, speedTier, msg.ServiceTierOverride != "")
		if err != nil {
			finishMessageContextInput(state)
			sendDone <- err
			return
		}
		err = e.sendAgentTurnWithOverrides(agent, as, promptContent, append(append([]ImageAttachment(nil), msg.Images...), historyContext.Images...), append(scopeFileAttachments(msg.Files, msg.MessageID), historyContext.Files...), overrides, recovery)
		activity.sent(err)
		if err == nil {
			acceptMessageContext(session, sessions, historyContext)
		}
		finishMessageContextInput(state)
		sendDone <- err
	}()

	e.processInteractiveEvents(state, session, sessions, interactiveKey, msg.MessageID, turnStart, stopTyping, sendDone, msg.ReplyCtx, msg.scheduledResult)
	if elapsed := time.Since(sendStart); elapsed >= slowAgentSend {
		slog.Warn("slow agent send", "elapsed", elapsed, "session", msg.SessionKey, "content_len", len(msg.Content))
	}
	stopTyping = nil // ownership transferred; prevent defer from double-stopping

	// Guard against a narrow race: a message may have been queued between
	// processInteractiveEvents observing an empty queue and returning here
	// (session is still locked, so handleMessage's TryLock fails and routes
	// the message to queueMessageForBusySession). Drain any such orphans.
	if e.drainPendingMessages(state, session, sessions, interactiveKey) {
		unlocked = true
	}

	// An Agent-invoked daemon restart is a lifecycle action, not an ordinary
	// subprocess command. Dispatch it only after the foreground event loop has
	// finalized the visible answer, Send() has returned (releasing the backend
	// writer), and every message accepted into the FIFO has completed. If a
	// queued turn failed before drainPendingMessages could unlock, release the
	// session here before asking main to shut the Engine down.
	if e.dispatchDeferredRestartAfterDrain(state, session, &unlocked) {
		return
	}

	// Start unsolicited reader if the session is still alive and the last
	// turn ended cleanly. This goroutine will consume agent-initiated events
	// (e.g. background task completions) and relay them to the platform.
	state.mu.Lock()
	alive := state.agentSession != nil && state.agentSession.Alive() && !state.stopped && !state.eventsNeedResync
	state.mu.Unlock()
	if alive {
		e.startUnsolicitedReader(state, session, sessions, interactiveKey, workspaceDir)
	}
}

// getOrCreateWorkspaceAgent returns (or creates) a per-workspace agent and session manager.
// workspace must be a normalized path (from resolveWorkspace or normalizeWorkspacePath).
func (e *Engine) getOrCreateWorkspaceAgent(workspace string) (Agent, *SessionManager, error) {
	e.interactiveMu.Lock()
	if e.workspacePool == nil {
		e.workspacePool = newWorkspacePool(DefaultWorkspaceIdleTimeout)
	}
	pool := e.workspacePool
	e.interactiveMu.Unlock()

	ws := pool.GetOrCreate(workspace)
	ws.mu.Lock()
	defer ws.mu.Unlock()

	if ws.agent != nil {
		e.syncModelDefault(ws.agent)
		return ws.agent, ws.sessions, nil
	}

	// Create a new agent instance with this workspace's work_dir
	opts := make(map[string]any)
	// Let the agent seed its own base options (e.g. tmux session name)
	if snapshotter, ok := e.agent.(WorkspaceAgentOptionSnapshotter); ok {
		for k, v := range snapshotter.WorkspaceAgentOptions() {
			opts[k] = v
		}
	}

	// workspace-specific overrides always win
	opts["work_dir"] = workspace

	// Copy model from original agent if possible
	if _, ok := opts["model"]; !ok {
		if ma, ok := e.agent.(interface{ GetModel() string }); ok {
			if m := ma.GetModel(); m != "" {
				opts["model"] = m
			}
		}
	}
	// Copy permission mode
	if _, ok := opts["mode"]; !ok {
		if ma, ok := e.agent.(interface{ GetMode() string }); ok {
			if m := ma.GetMode(); m != "" {
				opts["mode"] = m
			}
		}
	}
	// Copy run_as_user (and run_as_env) for OS-level isolation. Without
	// this, per-workspace agents silently bypass the project-level
	// run_as_user config because their opts map is freshly constructed
	// above, not inherited from the project-level opts that main.go
	// already decorated. See upstream cc-connect#496 and core/runas.go
	// preamble for why run_as_user has to survive this copy.
	if _, ok := opts["run_as_user"]; !ok {
		if u := e.runAsUser(); u != "" {
			opts["run_as_user"] = u
		}
	}
	if _, ok := opts["run_as_env"]; !ok {
		if ma, ok := e.agent.(interface{ GetRunAsEnv() []string }); ok {
			if env := ma.GetRunAsEnv(); len(env) > 0 {
				opts["run_as_env"] = env
			}
		}
	}

	agent, err := CreateAgent(e.agent.Name(), opts)
	if err != nil {
		return nil, nil, fmt.Errorf("create workspace agent for %s: %w", workspace, err)
	}

	// Wire providers if original agent has them
	if ps, ok := e.agent.(ProviderSwitcher); ok {
		if ps2, ok2 := agent.(ProviderSwitcher); ok2 {
			ps2.SetProviders(ps.ListProviders())
			if active := ps.GetActiveProvider(); active != nil && active.Name != "" {
				ps2.SetActiveProvider(active.Name)
			}
		}
	}

	// Create per-workspace session manager
	sessions := NewSessionManager(e.workspaceSessionFile(workspace))
	sessions.InvalidateForAgent(agent.Name())

	ws.agent = agent
	ws.sessions = sessions
	return agent, sessions, nil
}

func (e *Engine) workspaceSessionFile(workspace string) string {
	if storePath := e.sessions.StorePath(); storePath != "" {
		h := sha256.Sum256([]byte(workspace))
		return filepath.Join(filepath.Dir(storePath), fmt.Sprintf("%s_ws_%s.json", e.name, hex.EncodeToString(h[:4])))
	}
	return ""
}

func (e *Engine) resolveChannelWorkDir(workspace, interactiveKey string) string {
	if e.projectState == nil {
		return workspace
	}
	override := e.projectState.WorkspaceDirOverride(interactiveKey)
	if override == "" {
		return workspace
	}
	if info, err := os.Stat(override); err == nil && info.IsDir() {
		return override
	}
	e.projectState.ClearWorkspaceDirOverride(interactiveKey)
	e.projectState.Save()
	return workspace
}

func (e *Engine) workspaceContext(workspace, sessionKey string) (Agent, *SessionManager, string, string, error) {
	interactiveKey := workspace + ":" + sessionKey
	effectiveDir := e.resolveChannelWorkDir(workspace, interactiveKey)
	wsAgent, wsSessions, err := e.getOrCreateWorkspaceAgent(effectiveDir)
	if err != nil {
		return nil, nil, "", "", err
	}
	return wsAgent, wsSessions, interactiveKey, effectiveDir, nil
}

// getOrCreateInteractiveStateWith accepts an optional agent override for multi-workspace mode.
// adoptPendingFromPlaceholder copies pendingMessages from an existing placeholder
// state to newState so queued messages are not lost when the map entry is replaced.
// Must be called under interactiveMu.
func adoptPendingFromPlaceholder(existing, newState *interactiveState) {
	if existing == nil || existing == newState {
		return
	}
	existing.mu.Lock()
	if len(existing.pendingMessages) > 0 {
		newState.pendingMessages = existing.pendingMessages
		newState.activityQueue = existing.activityQueue
		existing.activityQueue = activityQueue{}
		existing.pendingMessages = nil
	}
	existing.mu.Unlock()
}

// When agentOverride is non-nil it is used instead of e.agent to start the session.
// ccSessionKey, when non-empty, is used for CC_SESSION_KEY env injection; otherwise sessionKey is used.
// initialTitlePrompt is the request that triggered a fresh backend session.
func (e *Engine) getOrCreateInteractiveStateWith(sessionKey string, p Platform, replyCtx any, session *Session, sessions *SessionManager, agentOverride Agent, ccSessionKey, initialTitlePrompt string) *interactiveState {
	state, freshSession := e.getOrCreateInteractiveState(sessionKey, p, replyCtx, session, sessions, agentOverride, ccSessionKey)
	if freshSession != nil {
		e.initializeFreshSessionTitle(freshSession, initialTitlePrompt)
	}
	return state
}

// getOrCreateInteractiveState returns a newly-created backend session
// separately so optional title generation runs after interactiveMu is released.
// The caller still initializes the title synchronously before the first turn.
func (e *Engine) getOrCreateInteractiveState(sessionKey string, p Platform, replyCtx any, session *Session, sessions *SessionManager, agentOverride Agent, ccSessionKey string, expected ...*interactiveState) (*interactiveState, AgentSession) {
	agent := e.agent
	if agentOverride != nil {
		agent = agentOverride
	}
	e.syncModelDefault(agent)
	// Resolve external platform tool state BEFORE acquiring interactiveMu so
	// bounded CLI probes never block other sessions (such as /stop or queueing).
	toolSpec := e.resolvePlatformTools(p)
	toolBindingKey := platformToolBindingKey(p)
	toolFingerprint := platformToolEnvFingerprint(toolSpec)
	for {
		if !e.awaitSessionClose(sessionKey) {
			e.markUnsafeResume(sessionKey)
			return nil, nil
		}
		e.interactiveMu.Lock()
		// A close may have registered between the wait and acquiring this lock.
		if !e.sessionClosePending(sessionKey) {
			break
		}
		e.interactiveMu.Unlock()
	}
	defer e.interactiveMu.Unlock()

	if len(expected) > 0 {
		current := e.interactiveStates[sessionKey]
		if current != expected[0] {
			return nil, nil
		}
		current.mu.Lock()
		stopped := current.stopped
		ended := current.agentSession == nil || !current.agentSession.Alive()
		if !stopped && ended {
			current.startError = fmt.Errorf("agent session ended before the queued turn")
		}
		current.mu.Unlock()
		if stopped {
			return nil, nil
		}
		if ended {
			return current, nil
		}
	}

	// A default-model refresh replaces only the backend. Keep queue, stop signal,
	// conversation history and the live state used by the event loop intact.
	var reuseState *interactiveState
	publish := func(next *interactiveState) *interactiveState {
		if reuseState != nil {
			reuseState.mu.Lock()
			if reuseState.stopped {
				reuseState.mu.Unlock()
				if next.agentSession != nil {
					e.closeAgentSessionWithTimeout(sessionKey, next.agentSession)
				}
				if next.restartNoncePath != "" {
					_ = os.Remove(next.restartNoncePath)
				}
				return reuseState
			}
			reuseState.agentSession = next.agentSession
			reuseState.agent = next.agent
			reuseState.startError = next.startError
			if next.agentSession != nil {
				reuseState.modelResumeID = ""
			}
			reuseState.sessionModel = next.sessionModel
			reuseState.sessionModelProvider = next.sessionModelProvider
			reuseState.platform = next.platform
			reuseState.toolBindingKey = next.toolBindingKey
			reuseState.toolBrief = next.toolBrief
			reuseState.toolEnvFingerprint = next.toolEnvFingerprint
			if next.resetCapabilityBrief {
				reuseState.capabilityBriefSent = false
			}
			reuseState.eventsNeedResync = true
			reuseState.restartSessionSecret = next.restartSessionSecret
			reuseState.restartNoncePath = next.restartNoncePath
			reuseState.mu.Unlock()
			next = reuseState
		} else {
			adoptPendingFromPlaceholder(e.interactiveStates[sessionKey], next)
		}
		e.interactiveStates[sessionKey] = next
		return next
	}

	state, ok := e.interactiveStates[sessionKey]
	if ok {
		state.mu.Lock()
		if state.agentSession == nil && state.modelResumeID != "" && state.modelResumeID == session.GetAgentSessionID() {
			reuseState = state
		}
		state.mu.Unlock()
	}
	var bindingChanged, toolChanged bool
	if ok && state.agentSession != nil && state.agentSession.Alive() {
		// Verify the running agent session matches the current active session.
		// After /new or /switch the active session changes, but the old agent
		// process may still be alive. Reusing it would send messages to the
		// wrong conversation context.
		wantID := session.GetAgentSessionID()
		currentID := state.agentSession.CurrentSessionID()
		// Reuse only when the live process matches what the Session expects:
		// - IDs match (same Claude session), or
		// - the process has not reported an ID yet (startup; empty want is OK).
		// If wantID is empty (/new, cleared session) but the process already has
		// a concrete ID, reusing would keep --resume context — recycle (#238).
		needRecycle := currentID != "" && (wantID == "" || wantID != currentID)
		if len(expected) > 0 && needRecycle {
			state.mu.Lock()
			state.startError = fmt.Errorf("conversation changed before the queued turn")
			state.mu.Unlock()
			return state, nil
		}
		state.mu.Lock()
		modelChanged := !supportsChatModel(agent) && state.sessionModelProvider == modelProvider(agent) && state.sessionModel != defaultTurnOptions(agent).Model
		bindingChanged = e.platformTools != nil && !e.interactiveStateMatchesPlatformBindingLocked(state, p)
		toolChanged = e.platformTools != nil && state.toolEnvFingerprint != toolFingerprint
		state.mu.Unlock()
		if !needRecycle && !modelChanged && !bindingChanged && !toolChanged {
			return state, nil
		}
		// Tear down the stale agent so we start one that matches the Session below.
		slog.Info("interactive session mismatch, recycling",
			"session_key", sessionKey,
			"want_agent_session", wantID,
			"have_agent_session", currentID,
			"binding_changed", bindingChanged,
			"tool_changed", toolChanged,
		)
		e.stopUnsolicitedReader(state)
		if !needRecycle && (modelChanged || (len(expected) > 0 && (bindingChanged || toolChanged))) {
			reuseState = state
			state.mu.Lock()
			state.modelResumeID = wantID
			state.mu.Unlock()
		} else {
			state.markStopped()
		}
		clearAgentTurnCredential(state, true)
		// Close synchronously to prevent race condition where old agent
		// continues outputting while new agent starts (issue #327).
		e.closeAgentSessionWithTimeout(sessionKey, state.agentSession, sessionCloseTarget{platform: state.platform, replyCtx: state.replyCtx})
		if reuseState != nil {
			if !e.awaitSessionClose(sessionKey) {
				return publish(&interactiveState{agent: agent, startError: fmt.Errorf("previous model session is still closing")}), nil
			}
		} else {
			delete(e.interactiveStates, sessionKey)
		}
	}

	if len(expected) > 0 && reuseState != expected[0] {
		// The backend can exit between the two liveness checks above. A
		// queued turn must never publish a replacement state with no reader.
		state.mu.Lock()
		state.startError = fmt.Errorf("agent session ended before the queued turn could resume")
		state.mu.Unlock()
		return state, nil
	}

	ccKey := sessionKey
	if ccSessionKey != "" {
		ccKey = ccSessionKey
	}

	// Inject per-session env vars so the agent subprocess can call `codex-on-lark cron add` etc.
	var restartSessionSecret string
	var restartNoncePath string
	var sessionEnvVars []string
	if _, ok := agent.(SessionEnvInjector); ok {
		envVars := []string{
			"CC_PROJECT=" + e.name,
			"CC_SESSION_KEY=" + ccKey,
			"CC_AGENT_TYPE=" + agent.Name(),
			"CC_PLATFORM_TYPES=" + p.Name(),
		}
		if e.dataDir != "" {
			envVars = append(envVars, "CC_DATA_DIR="+e.dataDir)
			envVars = append(envVars, AgentTurnMarkerEnv+"=1")
			secret, secretErr := newAgentTurnToken()
			path, pathErr := newAgentTurnNoncePath(e.dataDir)
			if secretErr != nil || pathErr != nil {
				if path != "" {
					_ = os.Remove(path)
				}
				err := secretErr
				if err == nil {
					err = pathErr
				}
				slog.Warn("Agent turn credential setup failed", "project", e.name, "error", err)
			} else {
				restartSessionSecret = secret
				restartNoncePath = path
				envVars = append(envVars,
					AgentSessionSecretEnv+"="+secret,
					AgentTurnNonceFileEnv+"="+path,
				)
			}
		}
		exeDir := ""
		if exePath, err := os.Executable(); err == nil {
			exeDir = filepath.Dir(exePath)
		}
		if mergedPath := mergeSessionPath(exeDir, toolSpec.PathDirs, os.Getenv("PATH")); mergedPath != "" {
			envVars = append(envVars, "PATH="+mergedPath)
		}
		if len(toolSpec.Env) > 0 {
			envVars = append(envVars, toolSpec.Env...)
		}
		sessionEnvVars = envVars
	}

	// Check if context is already canceled (e.g. during shutdown/restart)
	if e.ctx.Err() != nil {
		slog.Debug("skipping session start: context canceled", "session_key", sessionKey)
		if restartNoncePath != "" {
			_ = os.Remove(restartNoncePath)
		}
		newState := &interactiveState{platform: p, replyCtx: replyCtx, agent: agent, eventsNeedResync: true, toolBindingKey: toolBindingKey, toolBrief: toolSpec.PromptBrief, toolEnvFingerprint: toolFingerprint, resetCapabilityBrief: bindingChanged || toolChanged}
		state = publish(newState)
		return state, nil
	}

	// Restore the agent's active provider from the session before starting a
	// new sub-process. The provider choice is persisted to disk by
	// `/provider switch`; without restoring it here, a codex-on-lark process
	// restart silently drops the user's choice while keeping the resumed
	// agent_session_id, producing "model X does not exist" errors when
	// the model name is sent to the wrong base_url
	// (upstream cc-connect internal task t-20260614-qp7xnl).
	restoreActiveProviderFromSession(agent, session)

	// Resume only when we have a concrete saved agent session ID. If the session
	// is unbound, force a fresh start instead of attaching to whichever CLI
	// conversation happens to be "latest" in this workspace.
	startSessionID := session.GetAgentSessionID()
	// Cross-project session leakage guard (issue #599): if a session ID was
	// inherited from a different project's workspace (e.g. another
	// codex-on-lark project that happens to share a Session row), the agent
	// can detect the mismatch and we should clear the ID rather than
	// resume a conversation that has nothing to do with this project.
	if startSessionID != "" {
		if validator, ok := agent.(SessionIDValidator); ok && !validator.ValidateSessionID(e.ctx, startSessionID) {
			slog.Warn("session ID does not belong to this project, clearing it",
				"session_key", sessionKey, "invalid_session_id", startSessionID)
			session.SetAgentSessionID("", agent.Name())
			sessions.Save()
			startSessionID = ""
		}
	}
	unsafeResume := e.consumeUnsafeResume(sessionKey)
	if startSessionID != "" && unsafeResume {
		if reuseState != nil {
			e.markUnsafeResume(sessionKey)
			if restartNoncePath != "" {
				_ = os.Remove(restartNoncePath)
			}
			return publish(&interactiveState{agent: agent, startError: fmt.Errorf("model refresh cannot safely resume the previous session")}), nil
		}
		session.SetAgentSessionID("", agent.Name())
		sessions.Save()
		startSessionID = ""
		e.send(p, replyCtx, e.i18n.T(MsgSessionResumeUnsafe))
	}
	isResume := startSessionID != ""
	createdFresh := !isResume
	startModel, startProvider := defaultTurnOptions(agent).Model, modelProvider(agent)
	startSession := func(id string) (AgentSession, time.Duration, error) {
		e.sessionStartMu.Lock()
		defer e.sessionStartMu.Unlock()
		if inj, ok := agent.(SessionEnvInjector); ok {
			inj.SetSessionEnv(sessionEnvVars)
		}
		if ppi, ok := agent.(PlatformPromptInjector); ok {
			prompt := ""
			if fip, ok := p.(FormattingInstructionProvider); ok {
				prompt = fip.FormattingInstructions()
			}
			ppi.SetPlatformPrompt(prompt)
		}
		t0 := time.Now()
		s, err := agent.StartSession(e.ctx, id)
		return s, time.Since(t0), err
	}
	agentSession, startElapsed, err := startSession(startSessionID)
	if err != nil {
		// A lost login does not make the saved conversation stale. Preserve its
		// binding so the user's retry after signing in resumes the same thread.
		if reuseState == nil && startSessionID != "" && !errors.Is(err, ErrAuthenticationRequired) {
			slog.Error("session resume failed, falling back to fresh session",
				"session_key", sessionKey, "failed_session_id", startSessionID,
				"error", err, "elapsed", startElapsed)
			// Clear the stale session ID so CompareAndSetAgentSessionID can
			// write the new ID, matching the relay fallback at line 12640.
			session.SetAgentSessionID("", agent.Name())
			sessions.Save()
			agentSession, startElapsed, err = startSession("")
			if err == nil {
				createdFresh = true
				slog.Info("fresh session started after resume failure",
					"session_key", sessionKey, "elapsed", startElapsed)
			}
		}
		if err != nil {
			slog.Error("failed to start interactive session", "error", err, "elapsed", startElapsed)
			if restartNoncePath != "" {
				_ = os.Remove(restartNoncePath)
			}
			e.hooks.Emit(HookEvent{
				Event:      HookEventError,
				SessionKey: sessionKey,
				Platform:   p.Name(),
				Error:      fmt.Sprintf("failed to start session: %v", err),
			})
			newState := &interactiveState{platform: p, replyCtx: replyCtx, agent: agent, startError: err, eventsNeedResync: true}
			state = publish(newState)
			return state, nil
		}
	}
	if startElapsed >= slowAgentStart {
		slog.Warn("slow agent session start", "elapsed", startElapsed, "agent", agent.Name(), "session_id", startSessionID)
	}

	// Surface any startup warning (e.g. permission mode downgrade under root) to the IM user.
	if warner, ok := agentSession.(StartupWarner); ok {
		if msg := warner.StartupWarning(); msg != "" {
			e.send(p, replyCtx, msg)
		}
	}

	if newID := agentSession.CurrentSessionID(); newID != "" {
		// Track the latest session ID Claude reports. Each --resume forks a new
		// session_id, so the stored ID must follow the live process or a later
		// resume (after /stop or /model) would target a stale node and lose
		// context. Session naming binds only on first assignment to avoid
		// polluting sessionNames with every forked ID.
		wasEmpty := session.GetAgentSessionID() == ""
		if session.GetAgentSessionID() != newID {
			session.SetAgentSessionID(newID, agent.Name())
			if wasEmpty {
				pendingName := session.GetName()
				if pendingName != "" && pendingName != "session" && pendingName != "default" {
					sessions.SetSessionName(newID, pendingName)
				}
			}
			sessions.Save()
		}
	}

	newState := &interactiveState{
		agentSession:         agentSession,
		sessionModel:         startModel,
		sessionModelProvider: startProvider,
		platform:             p,
		replyCtx:             replyCtx,
		agent:                agent,
		eventsNeedResync:     true,
		restartSessionSecret: restartSessionSecret,
		restartNoncePath:     restartNoncePath,
		toolBindingKey:       toolBindingKey,
		toolBrief:            toolSpec.PromptBrief,
		toolEnvFingerprint:   toolFingerprint,
		resetCapabilityBrief: bindingChanged || toolChanged,
	}
	state = publish(newState)

	slog.Info("session spawned", "session_key", sessionKey, "agent_session", session.GetAgentSessionID(), "is_resume", isResume, "elapsed", startElapsed)

	e.hooks.Emit(HookEvent{
		Event:      HookEventSessionStarted,
		SessionKey: sessionKey,
		Platform:   p.Name(),
		Extra: map[string]any{
			"agent_session_id": session.GetAgentSessionID(),
			"is_resume":        isResume,
		},
	})

	if createdFresh {
		return state, agentSession
	}
	return state, nil
}

func (e *Engine) initializeFreshSessionTitle(agentSession AgentSession, prompt string) {
	setter, ok := agentSession.(InitialSessionTitleSetter)
	if !ok {
		return
	}
	if strings.TrimSpace(prompt) == "" {
		prompt = e.i18n.T(MsgNewConversationTitle)
	}
	if err := setter.SetInitialSessionTitle(prompt); err != nil {
		slog.Warn("failed to initialize agent session title",
			"session_id", agentSession.CurrentSessionID(), "error", err)
	}
}

// cleanupInteractiveState removes the interactive state for the given session key
// and closes its agent session. When an expected state is provided, cleanup is
// skipped if the map entry has been replaced by a different state — this prevents
// a stale goroutine (still running after /new created a fresh Session object and
// a new turn started on it) from accidentally destroying the replacement state.
//
// IMPORTANT: The state is deleted from the map AFTER the agent session is closed
// to avoid race conditions where concurrent requests see an empty map while the
// agent session is still being shut down (which can take up to 130s for Stop hooks).
func (e *Engine) cleanupInteractiveState(sessionKey string, expected ...*interactiveState) {
	e.interactiveMu.Lock()
	state, ok := e.interactiveStates[sessionKey]
	if len(expected) > 0 && expected[0] != nil && state != expected[0] {
		// Another turn has already replaced the state — skip cleanup.
		e.interactiveMu.Unlock()
		return
	}
	// Capture the agent session and nil it out atomically to prevent a
	// concurrent cleanup (without expected) from closing the same session.
	var agentSession AgentSession
	var target sessionCloseTarget
	var finishClose func()
	if ok && state != nil {
		state.mu.Lock()
		agentSession = state.agentSession
		state.agentSession = nil
		target = sessionCloseTarget{platform: state.platform, replyCtx: state.replyCtx}
		if agentSession != nil {
			finishClose = e.beginSessionClose(sessionKey)
		}
		state.mu.Unlock()
	}
	e.interactiveMu.Unlock()
	if finishClose != nil {
		defer finishClose()
	}

	// Notify senders of any queued messages that will never be processed.
	if ok && state != nil {
		clearAgentTurnCredential(state, true)
		// Stop unsolicited reader before marking stopped to avoid goroutine leak.
		e.stopUnsolicitedReader(state)

		state.markStopped()

		// Resolve any pending permission so the reader goroutine (or event
		// loop) does not block on <-pending.Resolved forever.
		state.mu.Lock()
		pending := state.pending
		state.pending = nil
		state.mu.Unlock()
		if pending != nil {
			pending.resolve()
		}

		e.notifyDroppedQueuedMessages(state, fmt.Errorf("session reset"))
	}

	// Close the agent session BEFORE deleting from the map.
	// This prevents race conditions where /stop during cleanup sees
	// an empty map and reports "No execution in progress" while
	// the agent session Close() is still blocking (up to 130s).
	if agentSession != nil {
		e.closeAgentSessionRegistered(sessionKey, agentSession, target)
	}

	// Now delete the state from the map after the session is closed.
	e.interactiveMu.Lock()
	// Re-check that the state hasn't been replaced during the close
	currentState, currentOk := e.interactiveStates[sessionKey]
	if currentOk && currentState != state {
		// Another turn has replaced the state during our close — don't delete it.
		e.interactiveMu.Unlock()
		return
	}
	delete(e.interactiveStates, sessionKey)
	e.interactiveMu.Unlock()
}

const defaultEventIdleTimeout = 2 * time.Hour

// cardToolEntry stores a tool call record for card content rendering.
type cardToolEntry struct {
	Index int
	Name  string
	Input string
}

// buildCardContent constructs the full markdown for the streaming card.
func buildCardContent(thinking string, tools []cardToolEntry, answer string) string {
	var sb strings.Builder
	if thinking != "" {
		sb.WriteString("💭 **Thinking**\n\n")
		sb.WriteString(thinking)
		sb.WriteString("\n\n---\n\n")
	}
	for _, t := range tools {
		fmt.Fprintf(&sb, "🔧 **Tool #%d**: `%s`\n", t.Index, t.Name)
		if t.Input != "" {
			sb.WriteString(t.Input)
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}
	if answer != "" {
		if len(tools) > 0 || thinking != "" {
			sb.WriteString("---\n\n")
		}
		sb.WriteString(answer)
	}
	return sb.String()
}

// unsolicitedReaderStopTimeout bounds how long stopUnsolicitedReader waits
// for the reader goroutine to exit. The reader is structured so its iterations
// are short (blocking adapter calls like RespondPermission are offloaded), so
// this timeout should almost always be non-binding. If it does fire, callers
// force a resync of the Events channel to preserve single-reader correctness.
const unsolicitedReaderStopTimeout = 5 * time.Second

// stopUnsolicitedReader cancels any running unsolicited reader goroutine and
// waits (bounded) for it to exit. If the reader does not exit in time, the
// caller is responsible for draining/resyncing the Events channel before a
// new foreground turn reads from it — we set eventsNeedResync here so that
// any downstream consumer drains before resuming. We do NOT wait unbounded:
// some callers hold interactiveMu, and a reader stuck in a blocking adapter
// call would stall unrelated sessions.
func (e *Engine) stopUnsolicitedReader(state *interactiveState) {
	state.mu.Lock()
	cancel := state.unsolicitedCancel
	done := state.unsolicitedDone
	state.unsolicitedCancel = nil
	state.unsolicitedDone = nil
	state.mu.Unlock()

	if cancel == nil {
		return
	}
	cancel()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(unsolicitedReaderStopTimeout):
		slog.Warn("unsolicited reader stop timed out; forcing resync",
			"timeout", unsolicitedReaderStopTimeout)
		// Force the next foreground turn to drain Events() defensively.
		// The old reader may still be alive; its ctx-double-check will drop
		// any event read after cancellation, so concurrent consumers cannot
		// silently steal foreground events.
		state.mu.Lock()
		state.eventsNeedResync = true
		state.mu.Unlock()
	}
}

// startUnsolicitedReader launches a background goroutine that consumes agent
// events produced between user-initiated turns (e.g. background task
// completions in Claude Code). Events are relayed to the platform immediately.
// The goroutine exits when its context is cancelled (by a new foreground turn
// or session cleanup) or when the Events channel is closed.
func (e *Engine) startUnsolicitedReader(state *interactiveState, session *Session, sessions *SessionManager, sessionKey string, workspaceDir string) {
	// Ensure no previous reader is still running.
	e.stopUnsolicitedReader(state)

	// Capture the agent session under lock. cleanupInteractiveState may nil
	// state.agentSession concurrently, so reading it inside the goroutine
	// without synchronisation is a data race.
	state.mu.Lock()
	agentSession := state.agentSession
	state.mu.Unlock()
	if agentSession == nil {
		return
	}

	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})

	state.mu.Lock()
	state.unsolicitedCancel = cancel
	state.unsolicitedDone = done
	state.mu.Unlock()

	go e.runUnsolicitedReader(ctx, cancel, done, state, agentSession, session, sessions, sessionKey, workspaceDir)
}

// runUnsolicitedReader is the goroutine body for the unsolicited event reader.
// agentSession is captured by the caller so we don't race with
// cleanupInteractiveState nilling state.agentSession.
func (e *Engine) runUnsolicitedReader(ctx context.Context, cancel context.CancelFunc, done chan struct{}, state *interactiveState, agentSession AgentSession, session *Session, sessions *SessionManager, sessionKey string, workspaceDir string) {
	defer close(done)
	defer cancel()

	events := agentSession.Events()

	var turnActive bool // true after first event, cleared on EventResult
	defer func() {
		if turnActive {
			if workspaceDir != "" && e.workspacePool != nil {
				if ws := e.workspacePool.Get(workspaceDir); ws != nil {
					ws.EndTurn()
				}
			}
		}
	}()

	var textParts []string
	var toolsUsed []string

	for {
		select {
		case <-ctx.Done():
			// Context cancelled (new foreground turn or cleanup). Don't set
			// eventsNeedResync — the caller (stopUnsolicitedReader) knows the
			// channel state is clean because it just took ownership.
			return

		case event, ok := <-events:
			if !ok {
				// Channel closed — agent process exited. Log any buffered
				// tool/text context so it isn't lost silently.
				if len(toolsUsed) > 0 || len(textParts) > 0 {
					slog.Warn("unsolicited reader: agent channel closed mid-turn",
						"session", sessionKey,
						"tools_used", toolsUsed,
						"text_fragments", len(textParts))
				}
				state.mu.Lock()
				state.eventsNeedResync = true
				state.mu.Unlock()
				return
			}

			// Go's select is non-deterministic when multiple cases are
			// ready, so even after ctx is cancelled we may still read one
			// last event from the channel. If ownership has been handed
			// off, drop the event rather than processing it — otherwise we
			// could relay (or worse, respond to) an event that belongs to
			// the incoming foreground turn. The caller has already set
			// eventsNeedResync on timeout, so any buffered events will be
			// drained before the foreground turn reads them.
			select {
			case <-ctx.Done():
				slog.Warn("unsolicited reader: event received after cancellation, dropping",
					"session", sessionKey, "event_type", event.Type)
				state.mu.Lock()
				state.eventsNeedResync = true
				state.mu.Unlock()
				return
			default:
			}

			// Mark workspace active on first event.
			if !turnActive {
				turnActive = true
				if workspaceDir != "" && e.workspacePool != nil {
					if ws := e.workspacePool.Get(workspaceDir); ws != nil {
						ws.BeginTurn()
					}
				}
				slog.Info("unsolicited events detected, relaying to platform",
					"session", sessionKey)
			}

			state.mu.Lock()
			p := state.platform
			replyCtx := state.replyCtx
			state.mu.Unlock()

			switch event.Type {
			case EventText:
				if event.Content != "" {
					textParts = append(textParts, event.Content)
				}

			case EventToolUse:
				// Record tool name so we can log or surface context if the
				// channel closes before a clean EventResult. Output is
				// delivered via EventResult; we intentionally do not relay
				// per-tool progress here (no active user turn to observe it).
				if event.ToolName != "" {
					toolsUsed = append(toolsUsed, event.ToolName)
				}
				slog.Debug("unsolicited tool use",
					"session", sessionKey,
					"tool", event.ToolName)

			case EventToolResult:
				slog.Debug("unsolicited tool result",
					"session", sessionKey,
					"status", event.ToolStatus)

			case EventResult:
				fullResponse := event.Content
				if fullResponse == "" && len(textParts) > 0 {
					fullResponse = strings.Join(textParts, "")
				}

				if fullResponse != "" {
					for _, chunk := range SplitMessageCodeFenceAware(fullResponse, maxPlatformMessageLen) {
						e.send(p, replyCtx, chunk)
					}
				}

				// Safety note: concurrent writes to session.History by the
				// unsolicited reader and a foreground turn cannot overlap.
				// Session.AddHistory takes session.mu internally, and
				// stopUnsolicitedReader (called before any foreground turn
				// takes event-channel ownership) blocks until this goroutine
				// exits — so a foreground AddHistory is always ordered after
				// any unsolicited AddHistory.
				session.AddHistory("assistant", fullResponse)
				sessions.Save()

				// Reset for potential subsequent unsolicited turn.
				textParts = nil
				toolsUsed = nil
				turnActive = false
				if workspaceDir != "" && e.workspacePool != nil {
					if ws := e.workspacePool.Get(workspaceDir); ws != nil {
						ws.EndTurn()
					}
				}

				// Mark clean exit so next foreground turn preserves events.
				state.mu.Lock()
				state.eventsNeedResync = false
				state.mu.Unlock()

				slog.Info("unsolicited turn complete",
					"session", sessionKey,
					"response_len", len(fullResponse))

			case EventPermissionRequest:
				// If approveAll (/yolo) is set, grant the request. Otherwise
				// deny — there is no active user turn to consult — and notify
				// the user on the platform so a silently blocked background
				// task is not invisible. RespondPermission may make a slow
				// adapter call, so we run it in a detached goroutine to keep
				// reader iterations fast (stopUnsolicitedReader relies on a
				// bounded wait for the reader to exit).
				state.mu.Lock()
				autoApprove := state.approveAll
				state.mu.Unlock()

				result := PermissionResult{Behavior: "deny", Message: "denied: no active user turn"}
				if autoApprove {
					result = PermissionResult{Behavior: "allow", UpdatedInput: event.ToolInputRaw}
				}
				reqID := event.RequestID
				respondCtx := ctx // capture current unsolicited reader context
				go func() {
					// Run in a goroutine to keep reader iterations fast, but honour
					// the reader's context so we don't call into a dead session after
					// stopUnsolicitedReader cancels the context.
					select {
					case <-respondCtx.Done():
						return
					default:
					}
					if err := agentSession.RespondPermission(reqID, result); err != nil {
						if respondCtx.Err() == nil {
							slog.Error("unsolicited: failed to respond permission", "error", err)
						}
					}
				}()
				if !autoApprove {
					toolName := event.ToolName
					if toolName == "" {
						toolName = "(unknown)"
					}
					e.send(p, replyCtx, fmt.Sprintf(e.i18n.T(MsgBackgroundAutoDenied), toolName))
				}

			case EventError:
				if event.Error != nil {
					e.recordFeedbackFailure(state, "background_error", event.Error)
					slog.Error("unsolicited agent error", "error", event.Error, "session", sessionKey)
					e.send(p, replyCtx, e.agentErrorText(state, event.Error))
					feedbackKey, feedbackUser := state.feedbackIdentity()
					e.maybeSendFeedbackErrorHint(p, replyCtx, feedbackKey, feedbackUser, event.Error)
				}
				state.mu.Lock()
				state.eventsNeedResync = true
				state.mu.Unlock()
				return
			}
		}
	}
}

type agentErrorHandler struct {
	contains string
	msgKey   MsgKey
}

var agentErrorHandlers = []agentErrorHandler{
	{"Session not found", MsgSessionNotFound},
}

const (
	richCardGenericErrorPhase  = "error"
	richCardUpstreamErrorPhase = "upstream_error"
	richCardUsageLimitPhase    = "usage_limit"
	richCardModelCapacityPhase = "model_capacity"
	richCardAuthRequiredPhase  = "authentication_required"
)

func (e *Engine) agentErrorText(state *interactiveState, err error) string {
	if errors.Is(err, ErrAuthenticationRequired) {
		// Background/compress failures belong to this conversation's latest
		// turn, even if another session has since changed the auto locale.
		if state != nil {
			state.mu.Lock()
			body := state.richCardCopy.AuthRequiredBody
			state.mu.Unlock()
			if body != "" {
				return body
			}
		}
		return e.i18n.T(MsgRichCardAuthRequiredBody)
	}
	return e.i18n.Tf(MsgError, err)
}

func richCardFailurePhase(err error) string {
	if errors.Is(err, ErrAuthenticationRequired) {
		return richCardAuthRequiredPhase
	}
	if errors.Is(err, ErrUsageLimit) {
		return richCardUsageLimitPhase
	}
	if errors.Is(err, ErrModelCapacity) {
		return richCardModelCapacityPhase
	}
	return richCardGenericErrorPhase
}

func richCardFailureCopy(copy RichCardCopy, phase string) (summary, body string) {
	switch phase {
	case richCardUpstreamErrorPhase:
		return copy.UpstreamError, copy.UpstreamError
	case richCardAuthRequiredPhase:
		return copy.AuthRequiredSummary, copy.AuthRequiredBody
	case richCardUsageLimitPhase:
		return copy.UsageLimitSummary, copy.UsageLimitBody
	case richCardModelCapacityPhase:
		return copy.ModelCapacitySummary, copy.ModelCapacityBody
	default:
		return copy.ErrorSummary, copy.ErrorBody
	}
}

func richCardFailureBody(copy RichCardCopy, phase, partial string) string {
	partial = strings.TrimSpace(partial)
	if phase == richCardGenericErrorPhase || phase == richCardUpstreamErrorPhase {
		return partial
	}
	_, message := richCardFailureCopy(copy, phase)
	message = strings.TrimSpace(message)
	if partial == "" {
		return message
	}
	if message == "" {
		return partial
	}
	return partial + "\n\n" + message
}

// upstreamFailureBody displays diagnostics received from the agent, not bridge
// lifecycle failures. Keep the original wording while redacting sensitive data.
func upstreamFailureBody(copy RichCardCopy, err error, partial string) string {
	detail := redactFeedbackText(err.Error())
	fence := "```"
	for strings.Contains(detail, fence) {
		fence += "`"
	}
	body := copy.UpstreamError + "\n\n" + fence + "text\n" + detail + "\n" + fence
	if strings.TrimSpace(partial) != "" {
		body = strings.TrimSpace(partial) + "\n\n" + body
	}
	return body
}

type turnProcessor struct {
	activity        *turnActivity
	engine          *Engine
	state           *interactiveState
	session         *Session
	sessions        *SessionManager
	sessionKey      string
	msgID           string
	turnStart       time.Time
	stopTypingFn    func()
	sendDone        <-chan error
	replyCtx        any
	scheduledResult *scheduledTurnResult
}

type turnTerminalReason uint8

const (
	turnTerminalNone turnTerminalReason = iota
	turnTerminalChannelClosed
	turnTerminalIdleTimeout
	turnTerminalDeadline
)

type turnReadControl uint8

const (
	turnReadDispatch turnReadControl = iota
	turnReadContinue
	turnReadStop
)

type turnEventRead struct {
	event               Event
	textAlreadyFiltered bool
	control             turnReadControl
}

// turnEventReader owns the channel arbitration at the boundary between one
// agent turn and its presentation lifecycle. Callbacks keep delivery policy in
// turnProcessor while this type owns exactly one concern: selecting the next
// event or terminal transition.
type turnEventReader struct {
	silentCancel func() <-chan struct{}
	stop         <-chan struct{}
	handoff      <-chan struct{}
	events       <-chan Event
	pendingSend  *<-chan error
	idle         <-chan time.Time
	deadline     <-chan time.Time
	engineDone   <-chan struct{}
	terminal     *turnTerminalReason
	flushFooter  func() string
	onSilent     func()
	onStop       func()
	onHandoff    func()
	onSendReady  func()
	onSendError  func(error)
	onEngineDone func()
}

func (r *turnEventReader) read() turnEventRead {
	select {
	case <-r.silentCancel():
		r.onSilent()
		return turnEventRead{control: turnReadStop}
	case <-r.stop:
		r.onStop()
		return turnEventRead{control: turnReadStop}
	case <-r.handoff:
		r.onHandoff()
		return turnEventRead{control: turnReadContinue}
	case event, ok := <-r.events:
		if ok {
			return turnEventRead{event: event}
		}
		return r.deferTerminal(turnTerminalChannelClosed)
	case err := <-*r.pendingSend:
		*r.pendingSend = nil
		if err != nil {
			r.onSendError(err)
			return turnEventRead{control: turnReadStop}
		}
		if r.onSendReady != nil {
			r.onSendReady()
		}
		return turnEventRead{control: turnReadContinue}
	case <-r.idle:
		return r.deferTerminal(turnTerminalIdleTimeout)
	case <-r.deadline:
		return r.deferTerminal(turnTerminalDeadline)
	case <-r.engineDone:
		r.onEngineDone()
		return turnEventRead{control: turnReadStop}
	}
}

func (r *turnEventReader) deferTerminal(reason turnTerminalReason) turnEventRead {
	*r.terminal = reason
	if tail := r.flushFooter(); tail != "" {
		return turnEventRead{
			event:               Event{Type: EventText, Content: tail},
			textAlreadyFiltered: true,
		}
	}
	return turnEventRead{control: turnReadContinue}
}

type preparedTurnResponse struct {
	full     string
	base     string
	history  string
	isSilent bool
	isEmpty  bool
}

func (e *Engine) prepareTurnResponse(event Event, display DisplayCfg, textParts []string, segmentStart int, hasRichCard bool) preparedTurnResponse {
	full := event.Content
	if display.HideAgentFooter {
		full = stripAgentFooterLines(full)
	}
	if isSilentReply(full) {
		// Keep the terminal marker authoritative even after speculative text.
	} else if len(textParts) > 0 && (hasRichCard || (segmentStart == 0 && !display.ToolMessages) || full == "") {
		full = strings.Join(textParts, "")
	}
	if display.HideAgentFooter {
		full = stripAgentFooterLines(full)
	}
	empty := full == ""
	if empty {
		full = e.i18n.T(MsgEmptyResponse)
	}

	clean := strings.TrimRight(ctxSelfReportRe.ReplaceAllString(full, ""), "\n ")
	return preparedTurnResponse{full: clean, base: clean, history: clean, isEmpty: empty || strings.TrimSpace(clean) == ""}
}

func classifyTurnResponse(prepared preparedTurnResponse) preparedTurnResponse {
	prepared.isSilent = isSilentReply(prepared.base)
	if !prepared.isSilent {
		if stripped, ok := stripTrailingSilent(prepared.base); ok {
			if strings.TrimSpace(stripped) == "" {
				prepared.isSilent = true
			} else {
				prepared.base = stripped
				prepared.full = stripped
			}
		}
	}
	return prepared
}

func (e *Engine) shouldAutoCompress(state *interactiveState, session *Session, pendingAssistant string) (bool, int) {
	if !e.autoCompressEnabled || e.autoCompressMaxTokens <= 0 {
		return false, 0
	}
	estimate := estimateTokensWithPendingAssistant(session.GetHistory(0), pendingAssistant)
	now := time.Now()
	state.mu.Lock()
	last := state.lastAutoCompressAt
	state.mu.Unlock()
	if estimate < e.autoCompressMaxTokens || (!last.IsZero() && now.Sub(last) < e.autoCompressMinGap) {
		return false, 0
	}
	return true, estimate
}

func formatToolInput(toolName, input string) string {
	switch {
	case input == "", strings.Contains(input, "```"):
		return input
	case strings.Contains(input, "\n") || utf8.RuneCountInString(input) > 200:
		return fmt.Sprintf("```%s\n%s\n```", toolCodeLang(toolName, input), input)
	case toolName == "shell", toolName == "run_shell_command", toolName == "Bash":
		return fmt.Sprintf("```bash\n%s\n```", input)
	default:
		return fmt.Sprintf("`%s`", input)
	}
}

func (t *turnProcessor) handleToolResult(event Event, p Platform, hasRichCard bool, display DisplayCfg, progress *compactProgressWriter) {
	if hasRichCard || !display.ToolMessages {
		return
	}
	result := strings.TrimSpace(event.ToolResult)
	if result == "" {
		result = strings.TrimSpace(event.Content)
	}
	if result != "" {
		result = truncateIf(result, display.ToolMaxLen)
	}
	if result == "" && event.ToolStatus == "" && event.ToolExitCode == nil && event.ToolSuccess == nil {
		return
	}
	message := t.engine.formatToolResultEventFallback(event.ToolName, result, event.ToolStatus, event.ToolExitCode, event.ToolSuccess)
	entry := ProgressCardEntry{
		Kind:     ProgressEntryToolResult,
		Tool:     event.ToolName,
		Text:     result,
		Status:   event.ToolStatus,
		ExitCode: event.ToolExitCode,
		Success:  event.ToolSuccess,
	}
	if !progress.AppendStructured(entry, message) && !SuppressStandaloneToolResultEvent(p) {
		t.engine.sendRaw(p, t.replyCtx, message)
	}
}

func (t *turnProcessor) persistAgentSessionID(id string) error {
	if id == "" {
		return nil
	}
	// An in-memory binding can survive a failed save. Never acknowledge it
	// as durable merely because the requested ID already matches.
	if t.session.GetAgentSessionID() == id {
		return t.sessions.SaveWithError()
	}
	wasEmpty := t.session.GetAgentSessionID() == ""
	agent := t.engine.agent
	if t.state != nil {
		t.state.mu.Lock()
		if t.state.agent != nil {
			agent = t.state.agent
		}
		t.state.mu.Unlock()
	}
	t.session.SetAgentSessionID(id, agent.Name())
	if wasEmpty {
		name := t.session.GetName()
		if name != "" && name != "session" && name != "default" {
			t.sessions.SetSessionName(id, name)
		}
	}
	return t.sessions.SaveWithError()
}

func (e *Engine) processInteractiveEvents(state *interactiveState, session *Session, sessions *SessionManager, sessionKey string, msgID string, turnStart time.Time, stopTypingFn func(), sendDone <-chan error, replyCtx any, scheduledResult ...*scheduledTurnResult) {
	state.mu.Lock()
	activity := state.activity
	state.mu.Unlock()
	processor := &turnProcessor{
		activity:     activity,
		engine:       e,
		state:        state,
		session:      session,
		sessions:     sessions,
		sessionKey:   sessionKey,
		msgID:        msgID,
		turnStart:    turnStart,
		stopTypingFn: stopTypingFn,
		sendDone:     sendDone,
		replyCtx:     replyCtx,
	}
	if len(scheduledResult) > 0 {
		processor.scheduledResult = scheduledResult[0]
	}
	processor.run()
}

func (t *turnProcessor) run() {
	e := t.engine
	state := t.state
	session := t.session
	sessions := t.sessions
	sessionKey := t.sessionKey
	msgID := t.msgID
	turnStart := t.turnStart
	stopTypingFn := t.stopTypingFn
	sendDone := t.sendDone
	replyCtx := t.replyCtx
	defer func() {
		if e.ctx.Err() != nil {
			t.activity.phase("stopping")
			t.scheduledResult.complete(e.ctx.Err())
		} else if state.isStopped() || state.shouldDiscardTurn(msgID) {
			t.scheduledResult.complete(context.Canceled)
		}
		state.mu.Lock()
		state.activeAnswerProfile = ""
		state.activeScheduled = false
		if state.activity == t.activity {
			state.activity = nil
		}
		state.mu.Unlock()
		t.activity.interrupt() // all other exits have already recorded a result
	}()

	if !e.beginInteractiveTurn(state) {
		state.markStopped()
		return
	}
	defer e.finishInteractiveTurn(state)

	// Steer presentation handoff (issue #27): open the adoption window for
	// this foreground turn. Whatever path the loop exits through, close the
	// window and resolve any handoff that was accepted but never adopted so
	// its successor card cannot spin forever.
	state.mu.Lock()
	state.pendingHandoffs = nil
	state.presentationOpen = true
	handoffCh := state.handoffSignalChLocked()
	state.mu.Unlock()
	select {
	case <-handoffCh: // drain a stale signal left over from a previous turn
	default:
	}
	defer func() {
		state.mu.Lock()
		state.presentationOpen = false
		orphanHandoffs := state.pendingHandoffs
		state.pendingHandoffs = nil
		state.mu.Unlock()
		for _, h := range orphanHandoffs {
			// The steer was accepted by the backend, but the turn terminated
			// before the event loop could adopt the handoff. The original
			// card already carries the terminal outcome; resolve the pending
			// successor card neutrally.
			e.patchSteerCard(h.platform, h.cardHandle, CardStatusRedirected, "redirected",
				e.i18n.T(MsgSteerMergedCompleted), h.richCardCopy)
		}
	}()

	if msgID != "" {
		state.mu.Lock()
		state.currentMessageID = msgID
		state.mu.Unlock()
	}
	silentCancelCh := state.silentTurnCancellationSignal(msgID)
	stopCh := state.stopSignal()
	newTerminalDeliveryContexts := func(turnCancel, sessionStop <-chan struct{}) (context.Context, context.CancelFunc, context.Context, context.CancelFunc) {
		deliveryCtx, cancelDelivery := context.WithCancel(e.ctx)
		go func() {
			select {
			case <-turnCancel:
				cancelDelivery()
			case <-deliveryCtx.Done():
			}
		}()
		renderCtx, cancelRender := context.WithCancel(deliveryCtx)
		go func() {
			select {
			case <-sessionStop:
				cancelRender()
			case <-renderCtx.Done():
			}
		}()
		return deliveryCtx, cancelDelivery, renderCtx, cancelRender
	}
	terminalDeliveryCtx, cancelTerminalDelivery, terminalRenderCtx, cancelTerminalRender := newTerminalDeliveryContexts(silentCancelCh, stopCh)
	defer func() {
		cancelTerminalRender()
		cancelTerminalDelivery()
	}()
	turnRichCardCopy, hasTurnRichCardCopy := state.turnRichCardCopy(msgID)
	if !hasTurnRichCardCopy {
		turnRichCardCopy = e.i18n.RichCardCopy()
	}
	turnDisplay, turnStreamPreview := e.displayRuntimeSnapshot()
	agentFooterFilter := newAgentFooterStreamFilter(turnDisplay.HideAgentFooter)

	var textParts []string
	var segmentStart int // index into textParts: text before this has been sent/displayed
	silentHold := false  // true while accumulated segment text could still resolve to a bare NO_REPLY marker
	var legacyPermissionDeliveredPrefix string
	toolCount := 0
	waitStart := time.Now()
	firstEventLogged := false
	var toolSteps []ToolStep
	var lastRichCardUpdate time.Time
	var lastRichCardInput string
	var lastRichCardPreview string
	var cardMessageID any
	var partialText string
	var richAnswerStarted bool
	var richAnswerStartedAt time.Time
	pendingSend := sendDone

	// stopTyping tracks the current turn's typing indicator so it can be
	// stopped when a queued message starts a new turn.
	stopTyping := stopTypingFn
	// doneReaction stores a function to add a "done" emoji after stopTyping.
	// Set during EventResult handling for multi-round quiet turns.
	var doneReaction func()
	defer func() {
		if stopTyping != nil {
			stopTyping()
		}
		if doneReaction != nil {
			doneReaction()
		}
	}()

	state.mu.Lock()
	workspaceDir := state.workspaceDir
	replyAgent := state.agent
	if replyAgent == nil {
		replyAgent = e.agent
	}
	workspaceRenderer := func(content string) string {
		return e.renderOutgoingContentForWorkspace(state.platform, content, workspaceDir)
	}
	sendWorkspace := func(p Platform, replyCtx any, content string) {
		e.sendForWorkspace(p, replyCtx, content, workspaceDir)
	}
	sendWorkspaceWithError := func(p Platform, replyCtx any, content string) error {
		err := e.sendWithErrorForWorkspace(p, replyCtx, content, workspaceDir)
		if err != nil {
			e.recordFeedbackFailure(state, "platform_delivery", err)
		} else {
			e.observeFeedbackDelivery(state)
		}
		return err
	}

	// Streaming card: aggregate entire turn into a single updatable card.
	var streamCard StreamingCard
	var cardToolCalls []cardToolEntry  // track tool calls for card content
	var cardThinkingText string        // latest thinking text
	var cardAnswerText strings.Builder // accumulated answer text
	usesRichCard := func(p Platform) bool {
		if turnDisplay.CardMode != "rich" {
			return false
		}
		_, ok := p.(RichCardSupporter)
		return ok
	}

	if !usesRichCard(state.platform) {
		if scp, ok := state.platform.(StreamingCardPlatform); ok {
			if sc, err := scp.CreateStreamingCard(e.ctx, state.replyCtx); err != nil {
				slog.Warn("streaming card creation failed, falling back to normal messages", "error", err)
			} else {
				streamCard = sc
				slog.Info("streaming card created for turn", "session", sessionKey)
			}
		}
	}
	sp := newStreamPreview(turnStreamPreview, state.platform, state.replyCtx, e.ctx, workspaceRenderer)
	cp := newCompactProgressWriter(e.ctx, state.platform, state.replyCtx, e.agent.Name(), e.i18n.CurrentLang(), workspaceRenderer)
	state.mu.Unlock()

	buildRichCard := func(p Platform, supporter RichCardSupporter, status CardStatus, phase string, steps []ToolStep, markdown string, streaming bool, statusFooter string) string {
		if localized, ok := p.(LocalizedRichCardSupporter); ok {
			return localized.BuildLocalizedRichCard(status, phase, steps, markdown, streaming, statusFooter, turnRichCardCopy)
		}
		return supporter.BuildRichCard(status, phase, steps, markdown, streaming, statusFooter)
	}
	prepareRichCardMarkdown := func(p Platform, rctx any, markdown string, final bool) string {
		// Preserve the same workspace references and platform-native outbound
		// semantics as ordinary Send/Reply before resolving card-only assets.
		renderCtx := e.ctx
		if final {
			// Final rendering observes both recall and Stop. Terminal card I/O uses
			// the sibling delivery context below: recall cancels it too, while Stop
			// keeps e.ctx alive long enough to publish a terminal card state.
			renderCtx = terminalRenderCtx
		}
		markdown = workspaceRenderer(markdown)
		if transformer, ok := p.(RichCardMarkdownTransformer); ok && markdown != "" {
			markdown = transformer.TransformRichCardMarkdown(renderCtx, rctx, markdown)
		}
		if resolver, ok := p.(RichCardMarkdownResolver); ok && markdown != "" {
			markdown = resolver.ResolveRichCardMarkdown(renderCtx, markdown, final)
		}
		return markdown
	}
	startRichCard := func(p Platform, rctx any) any {
		if !usesRichCard(p) {
			return nil
		}
		supporter, ok := p.(RichCardSupporter)
		if !ok {
			return nil
		}
		starter, ok := p.(PreviewStarter)
		if !ok {
			return nil
		}
		// Start with a real, non-empty Card 2.0 document before waiting for the
		// first agent event. The card contains no model-generated content.
		card := buildRichCard(p, supporter, CardStatusThinking, "thinking", nil, "", true, "")
		handle, err := starter.SendPreviewStart(e.ctx, rctx, card)
		if err != nil {
			slog.Debug("rich card: failed to create immediate initial card", "platform", p.Name(), "error", err)
			return nil
		}
		return handle
	}
	markRichCardFailedWithPhase := func(p Platform, handle any, phase string, safeBody ...string) bool {
		if handle == nil || turnDisplay.CardMode != "rich" {
			return false
		}
		supporter, ok := p.(RichCardSupporter)
		if !ok {
			return false
		}
		updater, ok := p.(MessageUpdater)
		if !ok {
			return false
		}
		// Callers supply only already-visible answers or redacted upstream
		// diagnostics; arbitrary bridge runtime errors stay private.
		body := ""
		if len(safeBody) > 0 {
			body = safeBody[0]
		}
		// An explicit stop can wake the event loop, a permission wait or
		// terminal delivery. Preserve only the already visible answer.
		state.mu.Lock()
		userStopped := state.stoppedByUser
		state.mu.Unlock()
		status := CardStatusError
		if userStopped && phase == richCardGenericErrorPhase {
			status, phase = CardStatusStopped, "stopped"
		} else {
			body = richCardFailureBody(turnRichCardCopy, phase, body)
		}
		body = prepareRichCardMarkdown(p, replyCtx, body, true)
		card := buildRichCard(p, supporter, status, phase, nil, body, false, "")
		if err := updater.UpdateMessage(e.ctx, handle, card); err != nil {
			slog.Debug("rich card: failed to update terminal state", "status", status, "platform", p.Name(), "error", err)
			return false
		}
		return true
	}
	markRichCardFailed := func(p Platform, handle any, safeBody ...string) bool {
		return markRichCardFailedWithPhase(p, handle, "error", safeBody...)
	}
	removeRichCardForFallback := func(p Platform, handle any) {
		if handle == nil {
			return
		}
		cleaner, ok := p.(PreviewCleaner)
		if !ok {
			slog.Warn("rich card: platform cannot remove stale fallback preview", "platform", p.Name())
			return
		}
		if err := cleaner.DeletePreviewMessage(e.ctx, handle); err != nil {
			slog.Debug("rich card: failed to remove stale fallback preview", "platform", p.Name(), "error", err)
		}
	}
	sendRichFailure := func(p Platform, rctx any, handle any, phase string, safeBody ...string) {
		// Keep the same safe body when a card update falls back to text,
		// including redacted upstream diagnostics supplied by the caller.
		removeRichCardForFallback(p, handle)
		partial := ""
		if len(safeBody) > 0 {
			partial = safeBody[0]
		}
		content := richCardFailureBody(turnRichCardCopy, phase, partial)
		if phase == richCardGenericErrorPhase {
			content = strings.TrimSpace(turnRichCardCopy.ErrorBody)
			if content == "" {
				content = e.i18n.T(MsgRichCardErrorBody)
			}
			if strings.TrimSpace(partial) != "" {
				content = strings.TrimSpace(partial) + "\n\n" + content
			}
		}
		if content == "" {
			_, content = richCardFailureCopy(e.i18n.RichCardCopy(), phase)
			if content == "" {
				content = e.i18n.T(MsgRichCardErrorBody)
			}
		}
		sendWorkspace(p, rctx, content)
	}
	sendGenericRichFailure := func(p Platform, rctx any, handle any, safeBody ...string) {
		sendRichFailure(p, rctx, handle, "error", safeBody...)
	}
	visibleRichPartial := func() string {
		// Only retain text confirmed by a successful Feishu create/update call.
		// partialText may contain disabled, throttled, or failed frames that were
		// never visible and must not leak into a failure card or assistant history.
		body := strings.TrimSpace(lastRichCardPreview)
		if body == "" || couldBeSilentPrefix(body) || isSilentReply(body) {
			return ""
		}
		if stripped, ok := stripTrailingSilent(body); ok {
			body = strings.TrimSpace(stripped)
		}
		return body
	}
	discardStreamingCard := func() {
		if streamCard == nil {
			return
		}
		var err error
		if discarder, ok := streamCard.(StreamingCardDiscarder); ok {
			err = discarder.Discard(e.ctx)
		} else if !streamCard.Failed() {
			// Compatibility fallback for third-party implementations written
			// before StreamingCardDiscarder existed. An empty final frame is
			// preferable to leaving an eager card permanently processing.
			err = streamCard.Finalize(e.ctx, "")
		}
		if err != nil {
			slog.Debug("streaming card: failed to discard active card", "error", err)
		}
		streamCard = nil
	}
	partialPersisted := false
	persistVisibleRichPartial := func(p Platform) string {
		if cardMessageID == nil || !usesRichCard(p) {
			return ""
		}
		body := visibleRichPartial()
		if body == "" || partialPersisted {
			return body
		}
		session.AddHistory("assistant", body)
		sessions.Save()
		e.hooks.Emit(HookEvent{
			Event:      HookEventMessageSent,
			SessionKey: sessionKey,
			Platform:   p.Name(),
			Content:    body,
		})
		partialPersisted = true
		return body
	}
	discardSilentTurn := func() {
		sp.discard()
		discardStreamingCard()
		state.mu.Lock()
		state.eventsNeedResync = true
		p := state.platform
		state.mu.Unlock()
		removeRichCardForFallback(p, cardMessageID)
	}
	abortRichCardCompletion := func(discardTurn bool) {
		if discardTurn {
			discardSilentTurn()
			return
		}
		sp.discard()
		discardStreamingCard()
		state.mu.Lock()
		if e.ctx.Err() != nil {
			state.eventsNeedResync = true
		}
		p := state.platform
		state.mu.Unlock()
		if !markRichCardFailed(p, cardMessageID, persistVisibleRichPartial(p)) && usesRichCard(p) {
			removeRichCardForFallback(p, cardMessageID)
		}
	}
	abortIfTerminalDeliveryCanceled := func() bool {
		discardTurn := state.shouldDiscardTurn(msgID)
		if !discardTurn && terminalDeliveryCtx.Err() == nil {
			return false
		}
		abortRichCardCompletion(discardTurn)
		return true
	}

	// Product contract: accepted Feishu turns show a non-empty card before the
	// first Agent event, including during a long provider/tool startup. A future
	// terminal NO_REPLY cannot be known at this point. We therefore recall the
	// optimistic card on that exceptional outcome instead of deferring every
	// normal turn and reintroducing the user-visible blank wait. Feishu clients
	// may display their own recall notice; docs make this tradeoff explicit.
	if state.shouldDiscardTurn(msgID) {
		discardSilentTurn()
		return
	}
	cardMessageID = e.recoverPreview(state, state.platform, func() any { return startRichCard(state.platform, state.replyCtx) })

	// Send instant confirmation reply if enabled and no streaming card is active.
	// Streaming cards provide their own "processing" indicator, so instant reply
	// is only needed when the platform doesn't support cards or card creation failed.
	if e.instantReply.Enabled && streamCard == nil && cardMessageID == nil {
		replyContent := e.instantReply.Content
		if replyContent == "" {
			replyContent = e.i18n.T(MsgStarting)
		}
		e.send(state.platform, state.replyCtx, replyContent)
	}

	// Idle timeout: resets on every received event (0 = disabled)
	var idleTimer *time.Timer
	var idleCh <-chan time.Time
	if e.eventIdleTimeout > 0 {
		idleTimer = time.NewTimer(e.eventIdleTimeout)
		defer idleTimer.Stop()
		idleCh = idleTimer.C
	}

	// Max turn time: absolute wall-clock cap that does NOT reset on events.
	// Prevents long-running tool calls from blocking the session forever (#1091).
	var turnDeadlineCh <-chan time.Time
	if e.maxTurnTime > 0 {
		turnDeadlineTimer := time.NewTimer(e.maxTurnTime)
		defer turnDeadlineTimer.Stop()
		turnDeadlineCh = turnDeadlineTimer.C
	}

	// applySteerHandoffList adopts steer presentation handoffs (issue #27):
	// the same agent turn keeps running, but every future progress/answer
	// update renders into the successor card replying to the newest steered
	// message, while the previous card freezes in a neutral Redirected state
	// that retains its already-visible partial output. This mirrors the
	// queued-turn reset in the EventResult branch, except that no new Send is
	// issued and the turn clock keeps running — steer stays inside one turn.
	applySteerHandoffList := func(handoffs []steerHandoff) {
		for _, h := range handoffs {
			state.mu.Lock()
			oldPlatform := state.platform
			state.platform = h.platform
			state.replyCtx = h.replyCtx
			state.currentMessageID = h.messageID
			state.currentReplyUserID = h.userID
			state.fromVoice = h.fromVoice
			// Fence: async work that captured an older generation must not
			// mutate a card that has been frozen by this handoff.
			state.presentationGeneration++
			state.mu.Unlock()

			// Freeze the previous presentation with the text confirmed
			// visible; persist it so the successor's final answer does not
			// erase already-read output from history.
			frozenPartial := persistVisibleRichPartial(oldPlatform)
			if cardMessageID != nil && usesRichCard(oldPlatform) {
				supporter, okSupport := oldPlatform.(RichCardSupporter)
				updater, okUpdate := oldPlatform.(MessageUpdater)
				if okSupport && okUpdate {
					card := buildRichCard(oldPlatform, supporter, CardStatusRedirected, "redirected", toolSteps, frozenPartial, false, "")
					if err := updater.UpdateMessage(e.ctx, cardMessageID, card); err != nil {
						slog.Debug("steer: failed to freeze previous card", "platform", oldPlatform.Name(), "error", err)
					}
				}
			}
			if streamCard != nil {
				// Legacy streaming card: freeze with its streamed content plus
				// the localized handoff notice (previous turn's locale).
				frozenBody := strings.TrimSpace(cardAnswerText.String())
				if notice := strings.TrimSpace(turnRichCardCopy.RedirectedBody); notice != "" {
					if frozenBody == "" {
						frozenBody = notice
					} else {
						frozenBody = frozenBody + "\n\n" + notice
					}
				}
				if !streamCard.Failed() {
					if err := streamCard.Finalize(e.ctx, frozenBody); err != nil {
						slog.Debug("steer: failed to freeze legacy streaming card", "error", err)
					}
				}
				streamCard = nil
			}
			sp.discard()

			// Adopt the successor trigger context.
			msgID = h.messageID
			silentCancelCh = state.silentTurnCancellationSignal(msgID)
			cancelTerminalRender()
			cancelTerminalDelivery()
			terminalDeliveryCtx, cancelTerminalDelivery, terminalRenderCtx, cancelTerminalRender = newTerminalDeliveryContexts(silentCancelCh, stopCh)
			replyCtx = h.replyCtx

			// Locale and card copy follow the newest trigger message, exactly
			// like a queued turn would.
			e.i18n.DetectAndSet(h.content)
			if h.hasRichCardCopy {
				turnRichCardCopy = h.richCardCopy
			} else {
				turnRichCardCopy = e.i18n.RichCardCopyForText(h.content)
			}
			state.setTurnRichCardCopy(h.messageID, turnRichCardCopy)
			turnDisplay, turnStreamPreview = e.displayRuntimeSnapshot()
			agentFooterFilter.Reset(turnDisplay.HideAgentFooter)

			// Post-boundary events only: the successor card must not
			// mechanically duplicate output already retained in the frozen
			// card, so all presentation cursors restart at the boundary.
			textParts = nil
			segmentStart = 0
			silentHold = false
			legacyPermissionDeliveredPrefix = ""
			partialText = ""
			toolSteps = nil
			cardToolCalls = nil
			cardThinkingText = ""
			cardAnswerText.Reset()
			richAnswerStarted = false
			richAnswerStartedAt = time.Time{}
			lastRichCardUpdate = time.Time{}
			lastRichCardInput = ""
			lastRichCardPreview = ""
			partialPersisted = false

			steerRenderer := func(content string) string {
				return e.renderOutgoingContentForWorkspace(h.platform, content, workspaceDir)
			}
			sp = newStreamPreview(turnStreamPreview, h.platform, h.replyCtx, e.ctx, steerRenderer)
			cp = newCompactProgressWriter(e.ctx, h.platform, h.replyCtx, e.agent.Name(), e.i18n.CurrentLang(), steerRenderer)

			// Typing indicator follows the newest trigger context.
			if stopTyping != nil {
				stopTyping()
				stopTyping = nil
			}
			if ti, ok := h.platform.(TypingIndicator); ok {
				stopTyping = ti.StartTyping(e.ctx, h.replyCtx)
			}

			// Adopt the pre-created successor card. When none exists (non-rich
			// platform or creation failure), the lazy per-event creation paths
			// build one on the next update; legacy card platforms get a fresh
			// streaming card for the new reply context.
			cardMessageID = h.cardHandle
			if cardMessageID == nil && !usesRichCard(h.platform) {
				if scp, ok := h.platform.(StreamingCardPlatform); ok {
					if sc, err := scp.CreateStreamingCard(e.ctx, h.replyCtx); err != nil {
						slog.Debug("steer: streaming card creation failed for successor context", "error", err)
					} else {
						streamCard = sc
					}
				}
			}

			slog.Info("steer presentation handoff adopted",
				"session", sessionKey,
				"msg_id", h.messageID,
			)
		}
	}
	applySteerHandoffs := func() {
		state.mu.Lock()
		handoffs := state.pendingHandoffs
		state.pendingHandoffs = nil
		state.mu.Unlock()
		applySteerHandoffList(handoffs)
	}

	events := state.agentSession.Events()
	var deferredEvent *Event
	pendingTerminal := turnTerminalNone
	reader := turnEventReader{
		silentCancel: func() <-chan struct{} { return silentCancelCh },
		stop:         stopCh,
		handoff:      handoffCh,
		events:       events,
		pendingSend:  &pendingSend,
		idle:         idleCh,
		deadline:     turnDeadlineCh,
		engineDone:   e.ctx.Done(),
		terminal:     &pendingTerminal,
		flushFooter: func() string {
			if turnDisplay.HideAgentFooter {
				return agentFooterFilter.Flush()
			}
			return ""
		},
		onSilent: func() {
			t.scheduledResult.complete(context.Canceled)
			discardSilentTurn()
		},
		onStop: func() {
			if state.suspendedForRestart() {
				sp.discard()
				return
			}
			t.scheduledResult.complete(context.Canceled)
			if state.shouldDiscardTurn(msgID) {
				discardSilentTurn()
				return
			}
			sp.discard()
			discardStreamingCard()
			state.mu.Lock()
			p := state.platform
			state.mu.Unlock()
			if !markRichCardFailed(p, cardMessageID, persistVisibleRichPartial(p)) && usesRichCard(p) {
				removeRichCardForFallback(p, cardMessageID)
			}
		},
		onHandoff: func() {
			e.steerQueuedMessages(state, sessionKey, session, sessions)
			applySteerHandoffs()
		},
		onSendReady: func() {
			e.steerQueuedMessages(state, sessionKey, session, sessions)
		},
		onSendError: func(err error) {
			if state.suspendedForRestart() {
				sp.discard()
				return
			}
			t.scheduledResult.complete(err)
			t.activity.fail("prompt_send")
			e.recordFeedbackFailure(state, "prompt_send", err)
			slog.Error("failed to send prompt", "error", err, "session_key", sessionKey)
			sp.discard()
			discardStreamingCard()
			if stopTyping != nil {
				stopTyping()
				stopTyping = nil
			}
			e.notifyDroppedQueuedMessages(state, err)
			state.mu.Lock()
			agentSession := state.agentSession
			state.mu.Unlock()
			if agentSession == nil || !agentSession.Alive() {
				e.cleanupInteractiveState(sessionKey, state)
			}
			state.mu.Lock()
			p := state.platform
			state.mu.Unlock()
			safePartial := persistVisibleRichPartial(p)
			var chatErr *chatModelError
			if usesRichCard(p) && errors.As(err, &chatErr) {
				// These errors contain only our localized recovery instructions.
				// Preserve generic redaction for arbitrary backend failures.
				e.send(p, replyCtx, chatErr.Error())
			}
			phase := richCardFailurePhase(err)
			if !markRichCardFailedWithPhase(p, cardMessageID, phase, safePartial) {
				if usesRichCard(p) {
					sendRichFailure(p, replyCtx, cardMessageID, phase, safePartial)
				} else if phase != richCardGenericErrorPhase {
					message := richCardFailureBody(turnRichCardCopy, phase, "")
					if message == "" {
						_, message = richCardFailureCopy(e.i18n.RichCardCopy(), phase)
					}
					e.send(p, replyCtx, message)
				} else {
					e.send(p, replyCtx, fmt.Sprintf(e.i18n.T(MsgError), err))
				}
			}
		},
		onEngineDone: func() {
			if state.suspendedForRestart() {
				sp.discard()
				return
			}
			t.scheduledResult.complete(e.ctx.Err())
			if state.shouldDiscardTurn(msgID) {
				discardSilentTurn()
				return
			}
			sp.discard()
			discardStreamingCard()
			state.mu.Lock()
			state.eventsNeedResync = true
			p := state.platform
			state.mu.Unlock()
			if !markRichCardFailed(p, cardMessageID, persistVisibleRichPartial(p)) && usesRichCard(p) {
				removeRichCardForFallback(p, cardMessageID)
			}
		},
	}
	terminal := turnTerminalHandler{
		processor:                 t,
		turnStart:                 &turnStart,
		replyCtx:                  &replyCtx,
		progress:                  &cp,
		streamPreview:             &sp,
		discardStreamingCard:      discardStreamingCard,
		persistVisibleRichPartial: persistVisibleRichPartial,
		cardMessageID:             &cardMessageID,
		markRichCardFailed:        markRichCardFailed,
		usesRichCard:              usesRichCard,
		sendGenericRichFailure:    sendGenericRichFailure,
		textParts:                 &textParts,
		segmentStart:              &segmentStart,
		toolCount:                 &toolCount,
		removeRichCardForFallback: removeRichCardForFallback,
		sendWorkspaceWithError:    sendWorkspaceWithError,
	}

	for {
		switch pendingTerminal {
		case turnTerminalChannelClosed:
			goto channelClosed
		case turnTerminalIdleTimeout:
			goto idleTimedOut
		case turnTerminalDeadline:
			goto turnDeadlineExceeded
		}
		var event Event
		textAlreadyFiltered := false

		if deferredEvent != nil {
			event = *deferredEvent
			deferredEvent = nil
		} else {
			read := reader.read()
			switch read.control {
			case turnReadContinue:
				continue
			case turnReadStop:
				return
			}
			event = read.event
			textAlreadyFiltered = read.textAlreadyFiltered
		}

		if event.Type != EventText && turnDisplay.HideAgentFooter {
			// Agent events delimit semantic assistant segments even though
			// EventText transport chunks do not. Resolve any possible footer line
			// before the tool/thinking/permission/result event is processed, then
			// resume the original event on the next loop iteration.
			if tail := agentFooterFilter.Flush(); tail != "" {
				deferred := event
				deferredEvent = &deferred
				event = Event{Type: EventText, Content: tail}
				textAlreadyFiltered = true
			}
		}

		if state.shouldDiscardTurn(msgID) {
			discardSilentTurn()
			return
		}
		if state.suspendedForRestart() {
			sp.discard()
			return
		}
		if state.isStopped() {
			sp.discard()
			discardStreamingCard()
			state.mu.Lock()
			state.eventsNeedResync = true
			p := state.platform
			state.mu.Unlock()
			if !markRichCardFailed(p, cardMessageID, persistVisibleRichPartial(p)) && usesRichCard(p) {
				removeRichCardForFallback(p, cardMessageID)
			}
			return
		}

		// Reset idle timer after receiving an event
		if idleTimer != nil {
			if !idleTimer.Stop() {
				select {
				case <-idleTimer.C:
				default:
				}
			}
			idleTimer.Reset(e.eventIdleTimeout)
		}

		if !firstEventLogged {
			firstEventLogged = true
			if elapsed := time.Since(waitStart); elapsed >= slowAgentFirstEvent {
				slog.Warn("slow agent first event", "elapsed", elapsed, "session", sessionKey, "event_type", event.Type)
			}
		}

		// Adopt any pending steer handoff before rendering this event so the
		// post-boundary stream lands in the successor card, not the frozen one.
		applySteerHandoffs()
		e.observeFeedbackEvent(state, event)
		if event.Type == EventSessionRecovery {
			t.activity.phase("recovering")
		} else {
			t.activity.phase("running")
		}
		t.scheduledResult.observe(event)

		state.mu.Lock()
		p := state.platform
		state.mu.Unlock()

		// main codebase has no per-session quiet flag; pr309 referenced
		// sessionQuiet which we drop. e.display.ThinkingMessages /
		// ToolMessages handle user-level quiet in the fallback branches.
		richCardSupporter, hasRichCard := p.(RichCardSupporter)
		// Card 2.0 rich-card path is enabled by the default card_mode = "rich".
		// Explicit "legacy" keeps upstream behavior for all platforms.
		if turnDisplay.CardMode != "rich" {
			hasRichCard = false
		}
		richCardPreviewEnabled := hasRichCard && streamPreviewEnabledForPlatform(turnStreamPreview, p.Name())
		resolveRichCardMarkdown := func(markdown string, final bool) string {
			// Every update receives the full raw body, so transformations remain
			// deterministic for both streaming and final frames.
			return prepareRichCardMarkdown(p, replyCtx, markdown, final)
		}
		buildResolvedRichCard := func(status CardStatus, title string, steps []ToolStep, markdown string, streaming bool, statusFooter string) string {
			return buildRichCard(p, richCardSupporter, status, title, steps, resolveRichCardMarkdown(markdown, !streaming), streaming, statusFooter)
		}
		buildResolvedRichCardFrame := func(status CardStatus, title string, steps []ToolStep, markdown string, streaming bool, statusFooter string) (string, string) {
			resolved := resolveRichCardMarkdown(markdown, !streaming)
			return buildRichCard(p, richCardSupporter, status, title, steps, resolved, streaming, statusFooter), resolved
		}

		presentation := turnPresentation{
			processor:                  t,
			event:                      event,
			platform:                   p,
			replyCtx:                   replyCtx,
			display:                    turnDisplay,
			streamConfig:               turnStreamPreview,
			hasRichCard:                hasRichCard,
			richCardPreviewEnabled:     richCardPreviewEnabled,
			buildResolvedRichCard:      buildResolvedRichCard,
			buildResolvedRichCardFrame: buildResolvedRichCardFrame,
			resolveRichCardMarkdown:    resolveRichCardMarkdown,
			sendWorkspace:              sendWorkspace,
			streamPreview:              sp,
			progress:                   cp,
			footerFilter:               agentFooterFilter,
			textAlreadyFiltered:        textAlreadyFiltered,
			streamCard:                 streamCard,
			cardAnswerText:             &cardAnswerText,
			textParts:                  &textParts,
			segmentStart:               &segmentStart,
			silentHold:                 &silentHold,
			toolCount:                  &toolCount,
			toolSteps:                  &toolSteps,
			cardMessageID:              &cardMessageID,
			lastRichCardInput:          &lastRichCardInput,
			lastRichCardPreview:        &lastRichCardPreview,
			lastRichCardUpdate:         &lastRichCardUpdate,
			partialText:                &partialText,
			richAnswerStarted:          &richAnswerStarted,
			richAnswerStartedAt:        &richAnswerStartedAt,
			cardThinkingText:           &cardThinkingText,
			cardToolCalls:              &cardToolCalls,
		}

		switch event.Type {
		case EventHookRejected:
			// Keep tool progress, but discard every cache of the rejected draft.
			textParts = nil
			segmentStart = 0
			silentHold = false
			partialText = ""
			legacyPermissionDeliveredPrefix = ""
			cardAnswerText.Reset()
			lastRichCardUpdate = time.Time{}
			lastRichCardInput = ""
			lastRichCardPreview = ""
			partialPersisted = false
			sp.discard()
			sp = newStreamPreview(turnStreamPreview, p, replyCtx, e.ctx, workspaceRenderer)
			if streamCard != nil && !streamCard.Failed() {
				if err := streamCard.Update(e.ctx, buildCardContent(cardThinkingText, cardToolCalls, "")); err != nil {
					slog.Debug("streaming card: clear rejected draft failed", "error", err)
				}
			}
		case EventThinking:
			if presentation.handleThinking() {
				continue
			}
		case EventSessionRecovery:
			err := t.adoptRecoveredSession(event)
			if event.RecoveryReady != nil {
				event.RecoveryReady <- err
			}
			if err == nil && !event.RecoverySilent {
				presentation.handleSessionRecovery()
			}
		case EventToolUse:
			if presentation.handleToolUse() {
				continue
			}
		case EventToolResult:
			t.handleToolResult(event, p, hasRichCard, turnDisplay, cp)

		case EventText:
			presentation.handleText()
		case EventPermissionRequest:
			permission := turnPermission{
				processor:                 t,
				event:                     event,
				platform:                  p,
				replyCtx:                  replyCtx,
				msgID:                     msgID,
				hasRichCard:               hasRichCard,
				streamPreview:             sp,
				textParts:                 &textParts,
				segmentStart:              &segmentStart,
				silentHold:                &silentHold,
				legacyDeliveredPrefix:     &legacyPermissionDeliveredPrefix,
				sendWorkspace:             sendWorkspace,
				display:                   turnDisplay,
				idleTimer:                 idleTimer,
				silentCancel:              silentCancelCh,
				stop:                      stopCh,
				discardSilentTurn:         discardSilentTurn,
				discardStreamingCard:      discardStreamingCard,
				cardMessageID:             &cardMessageID,
				persistVisibleRichPartial: persistVisibleRichPartial,
				markRichCardFailed:        markRichCardFailed,
				usesRichCard:              usesRichCard,
				removeRichCardForFallback: removeRichCardForFallback,
			}
			switch permission.handle() {
			case turnReadContinue:
				continue
			case turnReadStop:
				return
			}
		case EventResult:
			// Non-terminal result events (e.g. mid-turn compaction: Claude
			// Code's auto-context-compact emits type:"result" with
			// subtype:"compact"/"compaction" and Done=false) must not trigger
			// turn-completion side effects. Skip them so the outer loop
			// continues to read subsequent tool calls and assistant messages
			// for the same turn. See PR #1272 / issue #481.
			if !event.Done {
				slog.Debug("EventResult: non-terminal result event, continuing event loop",
					"session", session.ID,
					"metadata", event.Metadata,
				)
				continue
			}
			if err := t.waitForScheduledSend(&pendingSend, stopCh, silentCancelCh); err != nil {
				reader.onSendError(err)
				return
			}
			// Adopt any steer handoff that raced turn completion, then close
			// the adoption window: a steer accepted after this point resolves
			// against the completed turn (the initiator patches its own
			// successor card). This guarantees the final answer renders in the
			// newest adopted card and that only one card reaches Done.
			applySteerHandoffs()
			state.mu.Lock()
			state.presentationOpen = false
			steerLeftover := state.pendingHandoffs
			state.pendingHandoffs = nil
			state.mu.Unlock()
			applySteerHandoffList(steerLeftover)
			cp.Finalize(ProgressCardStateCompleted)
			// Use state.agentSession.CurrentSessionID() instead of event.SessionID.
			// event.SessionID may be empty in some cases, causing the agent_session_id
			// to not be persisted to disk, breaking session resume on next startup.
			if state != nil && state.agentSession != nil {
				_ = t.persistAgentSessionID(state.agentSession.CurrentSessionID()) // SaveWithError logs persistence failures; ordinary turns remain best effort.
			}

			// Mark clean exit so unsolicited reader preserves buffered events.
			state.mu.Lock()
			state.eventsNeedResync = false
			state.mu.Unlock()

			completion := turnCompletion{
				processor:                       t,
				event:                           event,
				platform:                        p,
				replyCtx:                        replyCtx,
				display:                         turnDisplay,
				streamConfig:                    turnStreamPreview,
				replyAgent:                      replyAgent,
				textParts:                       textParts,
				segmentStart:                    segmentStart,
				hasRichCard:                     hasRichCard,
				richCardSupporter:               richCardSupporter,
				cardMessageID:                   &cardMessageID,
				richAnswerStartedAt:             richAnswerStartedAt,
				silentCancel:                    silentCancelCh,
				stop:                            stopCh,
				abortRichCardCompletion:         abortRichCardCompletion,
				streamCard:                      &streamCard,
				streamPreview:                   sp,
				discardStreamingCard:            discardStreamingCard,
				cardThinkingText:                cardThinkingText,
				cardToolCalls:                   cardToolCalls,
				sendWorkspaceWithError:          sendWorkspaceWithError,
				terminalRenderCtx:               terminalRenderCtx,
				terminalDeliveryCtx:             terminalDeliveryCtx,
				workspaceRenderer:               workspaceRenderer,
				abortIfTerminalDeliveryCanceled: abortIfTerminalDeliveryCanceled,
				removeRichCardForFallback:       removeRichCardForFallback,
				resolveRichCardMarkdown:         resolveRichCardMarkdown,
				buildRichCard:                   buildRichCard,
				toolSteps:                       toolSteps,
				toolCount:                       toolCount,
				legacyPermissionDeliveredPrefix: legacyPermissionDeliveredPrefix,
				pendingSend:                     &pendingSend,
				turnStart:                       turnStart,
				footerDurationCopy:              turnRichCardCopy.ReplyFooterDuration,
				msgID:                           msgID,
			}
			if !completion.handle() {
				return
			}
			isSilent := completion.isSilent

			queue := turnQueue{
				reader:                      &reader,
				processor:                   t,
				platform:                    p,
				isSilent:                    isSilent,
				pendingSend:                 &pendingSend,
				stopTyping:                  &stopTyping,
				doneReaction:                &doneReaction,
				turnRichCardCopy:            &turnRichCardCopy,
				display:                     &turnDisplay,
				streamConfig:                &turnStreamPreview,
				footerFilter:                agentFooterFilter,
				msgID:                       &msgID,
				silentCancel:                &silentCancelCh,
				cancelTerminalRender:        &cancelTerminalRender,
				cancelTerminalDelivery:      &cancelTerminalDelivery,
				terminalDeliveryCtx:         &terminalDeliveryCtx,
				terminalRenderCtx:           &terminalRenderCtx,
				newTerminalDeliveryContexts: newTerminalDeliveryContexts,
				stop:                        stopCh,
				textParts:                   &textParts,
				segmentStart:                &segmentStart,
				legacyDeliveredPrefix:       &legacyPermissionDeliveredPrefix,
				toolCount:                   &toolCount,
				turnStart:                   &turnStart,
				firstEventLogged:            &firstEventLogged,
				waitStart:                   &waitStart,
				replyCtx:                    &replyCtx,
				cardMessageID:               &cardMessageID,
				toolSteps:                   &toolSteps,
				partialText:                 &partialText,
				richAnswerStarted:           &richAnswerStarted,
				richAnswerStartedAt:         &richAnswerStartedAt,
				lastRichCardUpdate:          &lastRichCardUpdate,
				lastRichCardInput:           &lastRichCardInput,
				lastRichCardPreview:         &lastRichCardPreview,
				streamPreview:               &sp,
				progress:                    &cp,
				streamCard:                  &streamCard,
				cardToolCalls:               &cardToolCalls,
				cardThinkingText:            &cardThinkingText,
				cardAnswerText:              &cardAnswerText,
				workspaceDir:                workspaceDir,
				idleTimer:                   idleTimer,
				usesRichCard:                usesRichCard,
				startRichCard:               startRichCard,
			}
			queue.handle()
			if queue.control == turnReadContinue {
				continue
			}
			return
		case EventError:
			failureErr := event.Error
			if failureErr == nil {
				failureErr = errors.New("agent reported an error")
			}
			t.scheduledResult.complete(failureErr)
			failure := turnFailure{
				processor:                   t,
				event:                       event,
				platform:                    p,
				replyCtx:                    replyCtx,
				progress:                    cp,
				streamPreview:               sp,
				discardStreamingCard:        discardStreamingCard,
				persistVisibleRichPartial:   persistVisibleRichPartial,
				hasRichCard:                 hasRichCard,
				markRichCardFailedWithPhase: markRichCardFailedWithPhase,
				cardMessageID:               cardMessageID,
				usesRichCard:                usesRichCard,
				sendRichFailure:             sendRichFailure,
				turnRichCardCopy:            turnRichCardCopy,
				sendGenericRichFailure:      sendGenericRichFailure,
			}
			failure.handle()
			return
		}
	}

idleTimedOut:
	terminal.handleIdleTimeout()
	return

turnDeadlineExceeded:
	terminal.handleDeadline()
	return

channelClosed:
	terminal.handleChannelClosed()

}

// turnCompletion is the commit boundary for a terminal agent result. It owns
// final response classification, delivery, conversational persistence, TTS,
// and auto-compression. The event loop only decides whether to start another
// queued turn after this boundary succeeds.
type turnCompletion struct {
	processor                       *turnProcessor
	event                           Event
	platform                        Platform
	replyCtx                        any
	display                         DisplayCfg
	streamConfig                    StreamPreviewCfg
	replyAgent                      Agent
	textParts                       []string
	segmentStart                    int
	hasRichCard                     bool
	richCardSupporter               RichCardSupporter
	cardMessageID                   *any
	richAnswerStartedAt             time.Time
	silentCancel                    <-chan struct{}
	stop                            <-chan struct{}
	abortRichCardCompletion         func(bool)
	streamCard                      *StreamingCard
	streamPreview                   *streamPreview
	discardStreamingCard            func()
	cardThinkingText                string
	cardToolCalls                   []cardToolEntry
	sendWorkspaceWithError          func(Platform, any, string) error
	terminalRenderCtx               context.Context
	terminalDeliveryCtx             context.Context
	workspaceRenderer               func(string) string
	abortIfTerminalDeliveryCanceled func() bool
	removeRichCardForFallback       func(Platform, any)
	resolveRichCardMarkdown         func(string, bool) string
	buildRichCard                   func(Platform, RichCardSupporter, CardStatus, string, []ToolStep, string, bool, string) string
	toolSteps                       []ToolStep
	toolCount                       int
	legacyPermissionDeliveredPrefix string
	pendingSend                     *<-chan error
	turnStart                       time.Time
	footerDurationCopy              ReplyFooterDurationCopy
	msgID                           string
	isSilent                        bool
}

// Some adapters emit their terminal event before Send returns. A scheduled
// receipt cannot report success until both boundaries have succeeded.
func (t *turnProcessor) waitForScheduledSend(pending *<-chan error, stop, silentCancel <-chan struct{}) error {
	if t.scheduledResult == nil || *pending == nil {
		return nil
	}
	select {
	case err := <-*pending:
		*pending = nil
		return err
	case <-stop:
		return context.Canceled
	case <-silentCancel:
		return context.Canceled
	case <-t.engine.ctx.Done():
		return t.engine.ctx.Err()
	}
}

func (completion *turnCompletion) handle() bool {
	t := completion.processor
	e := t.engine
	state := t.state
	session := t.session

	response := e.prepareTurnResponse(
		completion.event,
		completion.display,
		completion.textParts,
		completion.segmentStart,
		completion.hasRichCard,
	)
	turnElapsed := time.Since(completion.turnStart)
	if !completion.waitForAnsweringDwell(response.base) {
		return false
	}

	triggerAutoCompress, tokenEstimate := e.shouldAutoCompress(state, session, response.history)
	response = classifyTurnResponse(response)
	completion.isSilent = response.isSilent

	statusFooter := ""
	if !response.isSilent {
		statusFooter = e.composeStatusFooter(completion.replyAgent, state.agentSession, turnElapsed, completion.footerDurationCopy)
	}
	normalizedBaseResponse := strings.TrimSpace(response.base)
	state.mu.Lock()
	suppressDuplicate := normalizedBaseResponse != "" && normalizedBaseResponse == state.sideText
	state.sideText = ""
	state.mu.Unlock()

	replyStart := time.Now()
	delivery := turnDelivery{
		processor:                       t,
		platform:                        completion.platform,
		replyCtx:                        completion.replyCtx,
		fullResponse:                    response.full,
		baseResponse:                    response.base,
		isSilent:                        response.isSilent,
		statusFooter:                    statusFooter,
		streamCard:                      completion.streamCard,
		streamPreview:                   completion.streamPreview,
		discardStreamingCard:            completion.discardStreamingCard,
		cardThinkingText:                completion.cardThinkingText,
		cardToolCalls:                   completion.cardToolCalls,
		sendWorkspaceWithError:          completion.sendWorkspaceWithError,
		hasRichCard:                     completion.hasRichCard,
		cardMessageID:                   completion.cardMessageID,
		terminalRenderCtx:               completion.terminalRenderCtx,
		terminalDeliveryCtx:             completion.terminalDeliveryCtx,
		workspaceRenderer:               completion.workspaceRenderer,
		abortIfTerminalDeliveryCanceled: completion.abortIfTerminalDeliveryCanceled,
		removeRichCardForFallback:       completion.removeRichCardForFallback,
		resolveRichCardMarkdown:         completion.resolveRichCardMarkdown,
		buildRichCard:                   completion.buildRichCard,
		richCardSupporter:               completion.richCardSupporter,
		toolSteps:                       completion.toolSteps,
		turnStreamPreview:               completion.streamConfig,
		abortRichCardCompletion:         completion.abortRichCardCompletion,
		toolCount:                       completion.toolCount,
		segmentStart:                    completion.segmentStart,
		textParts:                       completion.textParts,
		suppressDuplicate:               suppressDuplicate,
		legacyPermissionDeliveredPrefix: completion.legacyPermissionDeliveredPrefix,
	}
	delivery.deliver()
	// The localized empty-result placeholder is not an answer from the agent.
	delivery.replied = delivery.replied && !response.isEmpty
	if t.scheduledResult != nil {
		t.scheduledResult.historyRun.recordTurnDelivery(&delivery, completion.event.Error)
	}
	if !delivery.completed {
		if !state.isStopped() && !state.shouldDiscardTurn(completion.msgID) && e.ctx.Err() == nil {
			t.activity.fail("platform_delivery")
			e.recordFeedbackFailure(state, "platform_delivery", errors.New("terminal answer could not be delivered"))
		}
		return false
	}
	if elapsed := time.Since(replyStart); elapsed >= slowPlatformSend {
		slog.Warn("slow final reply send", "platform", completion.platform.Name(), "elapsed", elapsed, "response_len", len(response.full))
	}

	// Commit conversational state only after terminal delivery succeeds. In
	// rich mode, a recall during final rendering must not persist an answer the
	// user never received.
	if completion.hasRichCard && !response.isSilent && completion.abortIfTerminalDeliveryCanceled() {
		return false
	}
	if router, ok := completion.platform.(FinalReplyHookRouter); ok && completion.hasRichCard && !response.isSilent {
		sourceID, answerID, chatID := router.FinalReplyHookRoute(completion.replyCtx, *completion.cardMessageID)
		if sourceID != "" && answerID != "" && chatID != "" {
			e.hooks.Emit(HookEvent{
				Event: HookEventReplyCompleted, Platform: completion.platform.Name(), SessionKey: t.sessionKey,
				Extra: map[string]any{
					"source_id": sourceID, "answer_id": answerID, "chat_id": chatID,
					"completed_at_ms": time.Now().UnixMilli(),
				},
			})
		}
	}
	if completion.event.Error != nil {
		t.activity.fail("agent_error")
		e.recordFeedbackFailure(state, "agent_error", completion.event.Error)
	} else {
		t.activity.complete(delivery.replied)
		e.completeFeedbackTurn(state, response.base)
	}
	state.recoveryTurn().finish()
	completion.commit(response, triggerAutoCompress, tokenEstimate)
	t.scheduledResult.complete(completion.event.Error)
	// A reused session can immediately drain ordinary queued messages. Their
	// outcome must never replace the scheduled turn's receipt.
	t.scheduledResult = nil
	completion.notifyCompletion(response)
	return !completion.runAutoCompress(triggerAutoCompress)
}

func (completion *turnCompletion) waitForAnsweringDwell(baseResponse string) bool {
	if !completion.hasRichCard || *completion.cardMessageID == nil || isSilentReply(baseResponse) {
		return true
	}

	t := completion.processor
	e := t.engine
	state := t.state
	dwellCompleted := true
	dwellApplied := false
	if provider, ok := completion.platform.(RichCardAnsweringDwellProvider); ok && !completion.richAnswerStartedAt.IsZero() {
		dwellApplied = true
		dwellCompleted = waitForRichCardAnsweringDwell(
			e.ctx,
			completion.richAnswerStartedAt,
			provider.RichCardAnsweringDwell(),
			completion.silentCancel,
			completion.stop,
		)
	}
	discardTurn := state.shouldDiscardTurn(completion.msgID)
	if dwellCompleted && !discardTurn && (!dwellApplied || (!state.isStopped() && e.ctx.Err() == nil)) {
		return true
	}
	completion.abortRichCardCompletion(discardTurn)
	return false
}

func (completion *turnCompletion) commit(response preparedTurnResponse, triggerAutoCompress bool, tokenEstimate int) {
	t := completion.processor
	e := t.engine
	state := t.state
	session := t.session

	// History records the original response so the agent retains its own
	// NO_REPLY decision; only outbound text is rewritten or suppressed.
	session.AddHistory("assistant", response.history)
	t.sessions.Save()
	if triggerAutoCompress {
		state.mu.Lock()
		state.lastAutoCompressTokens = tokenEstimate
		state.mu.Unlock()
	}
	if !response.isSilent {
		e.hooks.Emit(HookEvent{
			Event:      HookEventMessageSent,
			SessionKey: t.sessionKey,
			Platform:   completion.platform.Name(),
			Content:    response.base,
		})
	}
	e.noteUserTurnCompleted(state)

	slog.Info("turn complete",
		"session", session.ID,
		"agent_session", session.GetAgentSessionID(),
		"msg_id", completion.msgID,
		"tools", completion.toolCount,
		"response_len", len(response.full),
		"turn_duration", time.Since(completion.turnStart),
		"silent", response.isSilent,
	)
	if slog.Default().Enabled(e.ctx, slog.LevelDebug) {
		slog.Debug("turn response",
			"session", session.ID,
			"agent_session", session.GetAgentSessionID(),
			"history_len", session.HistoryLen(),
			"response", previewText(response.full, 500),
		)
	}
	completion.sendTTS(response)
}

func (completion *turnCompletion) sendTTS(response preparedTurnResponse) {
	e := completion.processor.engine
	if response.isSilent || e.tts == nil || !e.tts.Enabled || e.tts.TTS == nil {
		slog.Debug("tts: not enabled", "tts_nil", e.tts == nil, "enabled", e.tts != nil && e.tts.Enabled, "tts_obj_nil", e.tts == nil || e.tts.TTS == nil)
		return
	}

	state := completion.processor.state
	state.mu.Lock()
	fromVoice := state.fromVoice
	state.mu.Unlock()
	mode := e.tts.GetTTSMode()
	shouldSend := mode == "always" || (mode == "voice_only" && fromVoice)
	slog.Debug("tts: checking conditions", "mode", mode, "fromVoice", fromVoice, "will_send", shouldSend)
	if shouldSend {
		go e.sendTTSReply(completion.platform, completion.replyCtx, response.full)
	}
}

// runAutoCompress runs after a committed turn and before any queued message.
// It returns true when compression consumed the event loop.
func (completion *turnCompletion) runAutoCompress(trigger bool) bool {
	if !trigger {
		return false
	}
	t := completion.processor
	e := t.engine
	compressor, ok := e.agent.(ContextCompressor)
	if !ok || compressor.CompressCommand() == "" {
		return false
	}
	if pendingSend := *completion.pendingSend; pendingSend != nil {
		if err := <-pendingSend; err != nil {
			slog.Debug("async send error before compress", "error", err)
		}
	}

	state := t.state
	state.mu.Lock()
	state.lastAutoCompressAt = time.Now()
	tokenEstimate := state.lastAutoCompressTokens
	state.mu.Unlock()
	slog.Info("auto-compress: triggering", "session", t.sessionKey)

	compressNotice := e.i18n.T(MsgCompressing)
	if tokenEstimate > 0 {
		compressNotice = fmt.Sprintf("%s (~%dk tokens)", compressNotice, tokenEstimate/1000)
	}
	e.send(state.platform, state.replyCtx, compressNotice)
	e.runCompress(state, t.session, t.sessions, t.sessionKey, state.platform, state.replyCtx, true)
	return true
}

type turnQueue struct {
	reader                      *turnEventReader
	processor                   *turnProcessor
	platform                    Platform
	isSilent                    bool
	pendingSend                 *<-chan error
	stopTyping                  *func()
	doneReaction                *func()
	turnRichCardCopy            *RichCardCopy
	display                     *DisplayCfg
	streamConfig                *StreamPreviewCfg
	footerFilter                *agentFooterStreamFilter
	msgID                       *string
	silentCancel                *<-chan struct{}
	cancelTerminalRender        *context.CancelFunc
	cancelTerminalDelivery      *context.CancelFunc
	terminalDeliveryCtx         *context.Context
	terminalRenderCtx           *context.Context
	newTerminalDeliveryContexts func(<-chan struct{}, <-chan struct{}) (context.Context, context.CancelFunc, context.Context, context.CancelFunc)
	stop                        <-chan struct{}
	textParts                   *[]string
	segmentStart                *int
	legacyDeliveredPrefix       *string
	toolCount                   *int
	turnStart                   *time.Time
	firstEventLogged            *bool
	waitStart                   *time.Time
	replyCtx                    *any
	cardMessageID               *any
	toolSteps                   *[]ToolStep
	partialText                 *string
	richAnswerStarted           *bool
	richAnswerStartedAt         *time.Time
	lastRichCardUpdate          *time.Time
	lastRichCardInput           *string
	lastRichCardPreview         *string
	streamPreview               **streamPreview
	progress                    **compactProgressWriter
	streamCard                  *StreamingCard
	cardToolCalls               *[]cardToolEntry
	cardThinkingText            *string
	cardAnswerText              *strings.Builder
	workspaceDir                string
	idleTimer                   *time.Timer
	usesRichCard                func(Platform) bool
	startRichCard               func(Platform, any) any
	control                     turnReadControl
}

func (queue *turnQueue) handle() {
	t := queue.processor
	e := t.engine
	state := t.state
	session := t.session
	sessions := t.sessions
	sessionKey := t.sessionKey
	p := queue.platform
	isSilent := queue.isSilent
	pendingSend := *queue.pendingSend
	stopTyping := *queue.stopTyping
	doneReaction := *queue.doneReaction
	turnRichCardCopy := *queue.turnRichCardCopy
	turnDisplay := *queue.display
	turnStreamPreview := *queue.streamConfig
	agentFooterFilter := queue.footerFilter
	msgID := *queue.msgID
	silentCancelCh := *queue.silentCancel
	cancelTerminalRender := *queue.cancelTerminalRender
	cancelTerminalDelivery := *queue.cancelTerminalDelivery
	terminalDeliveryCtx := *queue.terminalDeliveryCtx
	terminalRenderCtx := *queue.terminalRenderCtx
	newTerminalDeliveryContexts := queue.newTerminalDeliveryContexts
	stopCh := queue.stop
	textParts := *queue.textParts
	segmentStart := *queue.segmentStart
	legacyPermissionDeliveredPrefix := *queue.legacyDeliveredPrefix
	toolCount := *queue.toolCount
	turnStart := *queue.turnStart
	firstEventLogged := *queue.firstEventLogged
	waitStart := *queue.waitStart
	replyCtx := *queue.replyCtx
	cardMessageID := *queue.cardMessageID
	toolSteps := *queue.toolSteps
	partialText := *queue.partialText
	richAnswerStarted := *queue.richAnswerStarted
	richAnswerStartedAt := *queue.richAnswerStartedAt
	lastRichCardUpdate := *queue.lastRichCardUpdate
	lastRichCardInput := *queue.lastRichCardInput
	lastRichCardPreview := *queue.lastRichCardPreview
	sp := *queue.streamPreview
	cp := *queue.progress
	streamCard := *queue.streamCard
	cardToolCalls := *queue.cardToolCalls
	cardThinkingText := *queue.cardThinkingText
	cardAnswerText := queue.cardAnswerText
	workspaceDir := queue.workspaceDir
	idleTimer := queue.idleTimer
	usesRichCard := queue.usesRichCard
	startRichCard := queue.startRichCard
	defer func() {
		*queue.pendingSend = pendingSend
		*queue.stopTyping = stopTyping
		*queue.doneReaction = doneReaction
		*queue.turnRichCardCopy = turnRichCardCopy
		*queue.display = turnDisplay
		*queue.streamConfig = turnStreamPreview
		*queue.msgID = msgID
		*queue.silentCancel = silentCancelCh
		*queue.cancelTerminalRender = cancelTerminalRender
		*queue.cancelTerminalDelivery = cancelTerminalDelivery
		*queue.terminalDeliveryCtx = terminalDeliveryCtx
		*queue.terminalRenderCtx = terminalRenderCtx
		*queue.textParts = textParts
		*queue.segmentStart = segmentStart
		*queue.legacyDeliveredPrefix = legacyPermissionDeliveredPrefix
		*queue.toolCount = toolCount
		*queue.turnStart = turnStart
		*queue.firstEventLogged = firstEventLogged
		*queue.waitStart = waitStart
		*queue.replyCtx = replyCtx
		*queue.cardMessageID = cardMessageID
		*queue.toolSteps = toolSteps
		*queue.partialText = partialText
		*queue.richAnswerStarted = richAnswerStarted
		*queue.richAnswerStartedAt = richAnswerStartedAt
		*queue.lastRichCardUpdate = lastRichCardUpdate
		*queue.lastRichCardInput = lastRichCardInput
		*queue.lastRichCardPreview = lastRichCardPreview
		*queue.streamPreview = sp
		*queue.progress = cp
		*queue.streamCard = streamCard
		*queue.cardToolCalls = cardToolCalls
		*queue.cardThinkingText = cardThinkingText
	}()
	// Check for queued messages — if present, continue the event loop
	// for the next turn instead of returning.
	state.steerMu.Lock()
	state.mu.Lock()
	if state.stopped {
		state.pendingMessages = nil
		state.mu.Unlock()
		state.steerMu.Unlock()
		queue.control = turnReadStop
		return
	}
	if len(state.pendingMessages) > 0 {
		// Remaining supplements belong to the completed turn and now run
		// independently, never inside another queued task.
		for i := range state.pendingMessages {
			state.pendingMessages[i].pendingSteer = nil
		}
		queued := state.pendingMessages[0]
		state.pendingMessages = state.pendingMessages[1:]
		// A queued message gets its own processing timer from the moment it is
		// adopted for execution; time spent waiting behind the previous turn is
		// deliberately excluded from its footer.
		turnStart = time.Now()
		remainingQueue := len(state.pendingMessages)
		activity := e.startQueuedActivityLocked(state, queued, session, sessions, turnStart)
		t.activity = activity
		state.platform = queued.platform
		state.replyCtx = queued.replyCtx
		state.currentMessageID = queued.messageID
		state.chatRecovery = queued.chatRecovery
		state.currentReplyUserID = queued.userID
		state.fromVoice = queued.fromVoice
		state.currentUserID = queued.userID
		state.currentTurnUserMessageTimeMs = queued.userMessageTimeMs
		state.activeAnswerProfile = queued.answerProfile
		state.activeScheduled = false
		state.contextSending = true
		speedTier := sessions.ServiceTier(session)
		if queued.serviceTierOverride != "" {
			speedTier = queued.serviceTierOverride
		}
		state.activeServiceTier = speedTier
		// Re-open the steer adoption window for the queued turn.
		state.presentationOpen = true
		state.mu.Unlock()
		state.steerMu.Unlock()
		e.adoptQueuedFeedbackTurn(state, queued, session)

		// Stop the previous turn's typing indicator
		if stopTyping != nil {
			stopTyping()
			stopTyping = nil
		}
		// Start a new typing indicator for the queued message's context
		if ti, ok := queued.platform.(TypingIndicator); ok {
			stopTyping = ti.StartTyping(e.ctx, queued.replyCtx)
		}
		// Agent continues working — don't add done reaction for this turn.
		doneReaction = nil

		if pendingSend != nil {
			if err := <-pendingSend; err != nil {
				slog.Debug("async send error before queued turn", "error", err)
			}
		}

		if err := e.ensureBackendForTurn(state, sessionKey, session, sessions, queued); err != nil {
			activity.fail("agent_start")
			e.reportModelResumeFailure(state, queued, err)
			queue.control = turnReadStop
			return
		}
		e.activateAgentTurnCredential(state, queued.userID, queued.msgSessionKey)
		state.mu.Lock()
		if state.agentSession != nil {
			queue.reader.events = state.agentSession.Events()
		} else {
			queue.reader.events = nil
		}
		state.mu.Unlock()

		historyContext := e.prepareMessageContext(queued.platform, queued.replyCtx, session, state, queued.content, queued.messageID)
		if historyContext.Err != nil {
			activity.fail("prompt_send")
			finishMessageContextInput(state)
			queue.control = turnReadStop
			return
		}
		queuedPrompt := e.buildCapabilityPrompt(state, e.buildSenderPrompt(historyContext.Text, queued.userID, queued.userName, queued.msgPlatform, queued.msgSessionKey, queued.channelKey))

		state.mu.Lock()
		as := state.agentSession // capture under lock to avoid race with cleanup
		turnAgent := state.agent
		state.mu.Unlock()
		if turnAgent == nil {
			turnAgent = e.agent
		}
		// Drain only after the prior Send and context read finish, so late
		// events from the previous turn cannot become this turn's response.
		if as != nil {
			drainEvents(as.Events())
		}

		if !queued.chatRecovery.hadHistory() {
			session.AddHistory("user", queued.content)
		}
		if err := queued.chatRecovery.saveHistory(sessions); err != nil {
			activity.fail("prompt_send")
			queued.chatRecovery.finish()
			finishMessageContextInput(state)
			e.reply(queued.platform, queued.replyCtx, fmt.Sprintf(e.i18n.T(MsgError), recoveryError(err)))
			queue.control = turnReadStop
			return
		}

		nextSend := make(chan error, 1)
		go func() {
			if as == nil {
				finishMessageContextInput(state)
				nextSend <- fmt.Errorf("agent session became nil")
				return
			}
			overrides, err := e.prepareSessionTurnOverrides(turnAgent, sessions, session, as, queued.msgSessionKey, queued.answerProfile, queued.modelOverride, queued.reasoningEffortOverride, speedTier, queued.serviceTierOverride != "")
			if err != nil {
				finishMessageContextInput(state)
				nextSend <- err
				return
			}
			err = e.sendAgentTurnWithOverrides(turnAgent, as, queuedPrompt, append(append([]ImageAttachment(nil), queued.images...), historyContext.Images...), append(append([]FileAttachment(nil), queued.files...), historyContext.Files...), overrides, queued.chatRecovery)
			activity.sent(err)
			if err == nil {
				acceptMessageContext(session, sessions, historyContext)
			}
			finishMessageContextInput(state)
			nextSend <- err
		}()
		pendingSend = nextSend

		// Detect language now (deferred from queue time to avoid
		// flipping locale while the previous turn is still running).
		e.i18n.DetectAndSet(queued.content)
		turnRichCardCopy = e.i18n.RichCardCopyForText(queued.content)
		state.setTurnRichCardCopy(queued.messageID, turnRichCardCopy)
		turnDisplay, turnStreamPreview = e.displayRuntimeSnapshot()
		// Presentation callbacks close over the outer turn variables. Publish the
		// queued turn's locale/config before invoking them, rather than waiting for
		// this method's deferred write-back.
		*queue.turnRichCardCopy = turnRichCardCopy
		*queue.display = turnDisplay
		*queue.streamConfig = turnStreamPreview
		agentFooterFilter.Reset(turnDisplay.HideAgentFooter)

		// Reset per-turn state for the next turn
		msgID = queued.messageID
		silentCancelCh = state.silentTurnCancellationSignal(msgID)
		cancelTerminalRender()
		cancelTerminalDelivery()
		terminalDeliveryCtx, cancelTerminalDelivery, terminalRenderCtx, cancelTerminalRender = newTerminalDeliveryContexts(silentCancelCh, stopCh)
		textParts = nil
		segmentStart = 0
		legacyPermissionDeliveredPrefix = ""
		toolCount = 0
		firstEventLogged = false
		waitStart = time.Now()
		// Reassign the local replyCtx parameter to the queued message's
		// trigger context. state.replyCtx was updated above, but the
		// function-scope replyCtx is what gets passed to p.Send / p.Reply
		// further down — and platforms derive the parent message_id from
		// it for the reply quote. Without this reassignment, msg2's
		// reply would quote msg1's bubble.
		replyCtx = queued.replyCtx
		// Rich-mode per-turn state must reset too — otherwise EventText for
		// the queued message would StreamRichCardText against the previous
		// turn's cardID, overwriting that card's body with the new turn's
		// content. Same risk for partialText/toolSteps leaking across turns.
		cardMessageID = nil
		toolSteps = nil
		partialText = ""
		richAnswerStarted = false
		richAnswerStartedAt = time.Time{}
		lastRichCardUpdate = time.Time{}
		lastRichCardInput = ""
		lastRichCardPreview = ""
		queuedRenderer := func(content string) string {
			return e.renderOutgoingContentForWorkspace(queued.platform, content, workspaceDir)
		}
		sp = newStreamPreview(turnStreamPreview, queued.platform, queued.replyCtx, e.ctx, queuedRenderer)
		cp = newCompactProgressWriter(e.ctx, queued.platform, queued.replyCtx, e.agent.Name(), e.i18n.CurrentLang(), queuedRenderer)

		// Reset streaming card state for the next turn
		streamCard = nil
		cardToolCalls = nil
		cardThinkingText = ""
		cardAnswerText.Reset()

		// Try to create a new streaming card for the queued turn
		if !usesRichCard(queued.platform) {
			if scp, ok := queued.platform.(StreamingCardPlatform); ok {
				if sc, err := scp.CreateStreamingCard(e.ctx, queued.replyCtx); err != nil {
					slog.Warn("streaming card creation failed for queued turn", "error", err)
				} else {
					streamCard = sc
				}
			}
		}
		cardMessageID = e.recoverPreview(state, queued.platform, func() any { return startRichCard(queued.platform, queued.replyCtx) })

		// Send instant reply for queued turn if no streaming card is active.
		if e.instantReply.Enabled && streamCard == nil && cardMessageID == nil {
			replyContent := e.instantReply.Content
			if replyContent == "" {
				replyContent = e.i18n.T(MsgStarting)
			}
			e.send(queued.platform, queued.replyCtx, replyContent)
		}

		if idleTimer != nil {
			if !idleTimer.Stop() {
				select {
				case <-idleTimer.C:
				default:
				}
			}
			idleTimer.Reset(e.eventIdleTimeout)
		}

		slog.Info("processing queued message",
			"session", sessionKey,
			"remaining_queue", remainingQueue,
		)
		queue.control = turnReadContinue
		return
	}
	state.mu.Unlock()
	state.steerMu.Unlock()

	if pendingSend != nil {
		if err := <-pendingSend; err != nil {
			slog.Debug("async send error after EventResult", "error", err)
		}
	}

	// Add a "done" reaction after the final answer when configured. Rich
	// cards also use it as an optional push notification.
	if !isSilent {
		if doneTI, ok := p.(TypingIndicatorDone); ok {
			doneReaction = func() { doneTI.AddDoneReaction(replyCtx) }
		}
	}

	queue.control = turnReadStop
}

type turnTerminalHandler struct {
	processor                 *turnProcessor
	turnStart                 *time.Time
	replyCtx                  *any
	progress                  **compactProgressWriter
	streamPreview             **streamPreview
	discardStreamingCard      func()
	persistVisibleRichPartial func(Platform) string
	cardMessageID             *any
	markRichCardFailed        func(p Platform, handle any, safeBody ...string) bool
	usesRichCard              func(Platform) bool
	sendGenericRichFailure    func(p Platform, replyCtx any, handle any, safeBody ...string)
	textParts                 *[]string
	segmentStart              *int
	toolCount                 *int
	removeRichCardForFallback func(Platform, any)
	sendWorkspaceWithError    func(Platform, any, string) error
}

func (terminal *turnTerminalHandler) handleIdleTimeout() {
	t := terminal.processor
	t.scheduledResult.complete(fmt.Errorf("agent event idle timeout: %w", context.DeadlineExceeded))
	e := t.engine
	state := t.state
	t.activity.fail("idle_timeout")
	e.recordFeedbackFailure(state, "idle_timeout", fmt.Errorf("agent session idle timeout: no events for %v, session killed", e.eventIdleTimeout))
	sessionKey := t.sessionKey
	turnStart := *terminal.turnStart
	replyCtx := *terminal.replyCtx
	cp := *terminal.progress
	sp := *terminal.streamPreview
	discardStreamingCard := terminal.discardStreamingCard
	persistVisibleRichPartial := terminal.persistVisibleRichPartial
	cardMessageID := *terminal.cardMessageID
	markRichCardFailed := terminal.markRichCardFailed
	usesRichCard := terminal.usesRichCard
	sendGenericRichFailure := terminal.sendGenericRichFailure
	slog.Error("agent session idle timeout: no events for too long, killing session",
		"session_key", sessionKey, "timeout", e.eventIdleTimeout, "elapsed", time.Since(turnStart))
	cp.Finalize(ProgressCardStateFailed)
	sp.discard()
	discardStreamingCard()
	state.mu.Lock()
	state.eventsNeedResync = true
	timedOutPlatform := state.platform
	state.mu.Unlock()
	safePartial := persistVisibleRichPartial(timedOutPlatform)
	if !markRichCardFailed(timedOutPlatform, cardMessageID, safePartial) {
		if usesRichCard(timedOutPlatform) {
			sendGenericRichFailure(timedOutPlatform, replyCtx, cardMessageID, safePartial)
		} else {
			e.send(timedOutPlatform, replyCtx, fmt.Sprintf(e.i18n.T(MsgError), "agent session timed out (no response)"))
		}
	}
	feedbackKey, feedbackUser := state.feedbackIdentity()
	e.maybeSendFeedbackErrorHint(timedOutPlatform, replyCtx, feedbackKey, feedbackUser, nil)
	e.cleanupInteractiveState(sessionKey, state)
}

func (terminal *turnTerminalHandler) handleDeadline() {
	t := terminal.processor
	t.scheduledResult.complete(fmt.Errorf("agent turn deadline exceeded: %w", context.DeadlineExceeded))
	e := t.engine
	state := t.state
	t.activity.fail("turn_deadline")
	e.recordFeedbackFailure(state, "turn_deadline", fmt.Errorf("agent turn exceeded max_turn_time (%v), stopped", e.maxTurnTime))
	sessionKey := t.sessionKey
	turnStart := *terminal.turnStart
	replyCtx := *terminal.replyCtx
	cp := *terminal.progress
	sp := *terminal.streamPreview
	discardStreamingCard := terminal.discardStreamingCard
	persistVisibleRichPartial := terminal.persistVisibleRichPartial
	cardMessageID := *terminal.cardMessageID
	markRichCardFailed := terminal.markRichCardFailed
	usesRichCard := terminal.usesRichCard
	sendGenericRichFailure := terminal.sendGenericRichFailure
	elapsed := time.Since(turnStart)
	slog.Warn("agent turn exceeded max_turn_time: sending stop signal, will force-kill if needed",
		"session_key", sessionKey, "max_turn_time", e.maxTurnTime, "elapsed", elapsed)
	cp.Finalize(ProgressCardStateFailed)
	sp.discard()
	discardStreamingCard()
	state.mu.Lock()
	deadlinePlatform := state.platform
	state.mu.Unlock()
	safePartial := persistVisibleRichPartial(deadlinePlatform)
	if !markRichCardFailed(deadlinePlatform, cardMessageID, safePartial) {
		if usesRichCard(deadlinePlatform) {
			sendGenericRichFailure(deadlinePlatform, replyCtx, cardMessageID, safePartial)
		} else {
			e.send(deadlinePlatform, replyCtx, fmt.Sprintf(e.i18n.T(MsgError),
				fmt.Sprintf("agent turn exceeded maximum time (%v), stopping", e.maxTurnTime)))
		}
	}
	feedbackKey, feedbackUser := state.feedbackIdentity()
	e.maybeSendFeedbackErrorHint(deadlinePlatform, replyCtx, feedbackKey, feedbackUser, nil)

	// Two-phase shutdown: first try a graceful stop so the agent can
	// write its final state before dying (preserves --resume ability).
	// If it doesn't exit within a short grace window, force-kill.
	state.markStopped()
	gracePeriod := 10 * time.Second
	graceTimer := time.NewTimer(gracePeriod)
graceLoop:
	for {
		select {
		case evt, ok := <-state.agentSession.Events():
			if !ok || (ok && evt.Done) {
				// Agent exited cleanly; state is intact, resume will work.
				slog.Info("agent exited gracefully after max_turn_time stop signal",
					"session_key", sessionKey, "elapsed", time.Since(turnStart))
				graceTimer.Stop()
				state.mu.Lock()
				state.eventsNeedResync = false
				state.mu.Unlock()
				break graceLoop
			}
		case <-graceTimer.C:
			// Agent did not stop within grace period — force-kill.
			slog.Error("agent did not stop within grace period after max_turn_time; force-killing",
				"session_key", sessionKey, "grace_period", gracePeriod)
			graceTimer.Stop()
			state.mu.Lock()
			state.eventsNeedResync = true
			state.mu.Unlock()
			e.cleanupInteractiveState(sessionKey, state)
			return
		}
	}
	// Graceful exit path: cleanupInteractiveState closes the session,
	// but eventsNeedResync=false so the next --resume works correctly.
	e.cleanupInteractiveState(sessionKey, state)
}

func (terminal *turnTerminalHandler) handleChannelClosed() {
	t := terminal.processor
	t.scheduledResult.complete(errors.New("agent event channel closed before a terminal result"))
	e := t.engine
	state := t.state
	t.activity.fail("event_channel_closed")
	e.recordFeedbackFailure(state, "event_channel_closed", errors.New("agent event channel closed before a terminal result"))
	session := t.session
	sessions := t.sessions
	sessionKey := t.sessionKey
	replyCtx := *terminal.replyCtx
	sp := *terminal.streamPreview
	discardStreamingCard := terminal.discardStreamingCard
	cardMessageID := *terminal.cardMessageID
	markRichCardFailed := terminal.markRichCardFailed
	usesRichCard := terminal.usesRichCard
	sendGenericRichFailure := terminal.sendGenericRichFailure
	textParts := *terminal.textParts
	segmentStart := *terminal.segmentStart
	toolCount := *terminal.toolCount
	persistVisibleRichPartial := terminal.persistVisibleRichPartial
	removeRichCardForFallback := terminal.removeRichCardForFallback
	sendWorkspaceWithError := terminal.sendWorkspaceWithError
	// Channel closed - process exited unexpectedly
	slog.Warn("agent process exited", "session_key", sessionKey)
	state.mu.Lock()
	state.eventsNeedResync = true
	state.mu.Unlock()
	e.notifyDroppedQueuedMessages(state, fmt.Errorf("agent process exited"))
	e.cleanupInteractiveState(sessionKey, state)
	state.mu.Lock()
	closedPlatform := state.platform
	state.mu.Unlock()
	discardStreamingCard()
	if len(textParts) == 0 {
		if !markRichCardFailed(closedPlatform, cardMessageID) && usesRichCard(closedPlatform) {
			sendGenericRichFailure(closedPlatform, replyCtx, cardMessageID)
		}
		return
	}

	p := closedPlatform
	fullResponse := strings.Join(textParts, "")
	// Respect NO_REPLY even on abnormal exit so silent turns stay silent.
	if isSilentReply(fullResponse) {
		sp.discard()
		discardStreamingCard()
		if cleaner, ok := p.(PreviewCleaner); ok && cardMessageID != nil {
			if err := cleaner.DeletePreviewMessage(e.ctx, cardMessageID); err != nil {
				slog.Debug("rich card: failed to remove silent preview", "platform", p.Name(), "error", err)
			}
		}
		slog.Info("silent reply suppressed (channel closed)", "session", session.ID)
		return
	}
	if stripped, ok := stripTrailingSilent(fullResponse); ok {
		if strings.TrimSpace(stripped) == "" {
			sp.discard()
			discardStreamingCard()
			return
		}
		fullResponse = stripped
	}
	if usesRichCard(p) {
		// A channel close is an abnormal exit, not a completed answer. Keep only
		// the body confirmed by a successful rich-card create/update; disabled,
		// throttled, or failed frames must not become visible retroactively or be
		// persisted as assistant history.
		safePartial := persistVisibleRichPartial(p)
		sp.discard()
		if !markRichCardFailed(p, cardMessageID, safePartial) {
			sendGenericRichFailure(p, replyCtx, cardMessageID, safePartial)
		}
		return
	}

	session.AddHistory("assistant", fullResponse)
	// Persist before any rich-card or platform update. This path is an
	// abnormal process exit and no later turn may arrive to trigger a save.
	sessions.Save()
	e.hooks.Emit(HookEvent{
		Event:      HookEventMessageSent,
		SessionKey: sessionKey,
		Platform:   p.Name(),
		Content:    fullResponse,
	})

	if markRichCardFailed(p, cardMessageID, fullResponse) {
		sp.discard()
		return
	}
	if usesRichCard(p) {
		removeRichCardForFallback(p, cardMessageID)
	}
	if toolCount > 0 && segmentStart > 0 {
		sp.discard()
		if segmentStart < len(textParts) {
			unsent := strings.Join(textParts[segmentStart:], "")
			if unsent != "" {
				for _, chunk := range SplitMessageCodeFenceAware(unsent, maxPlatformMessageLen) {
					if err := sendWorkspaceWithError(p, replyCtx, chunk); err != nil {
						return
					}
				}
			}
		}
	} else if sp.finish(fullResponse, "") {
		slog.Debug("stream preview: finalized in-place (process exited)")
	} else {
		for _, chunk := range SplitMessageCodeFenceAware(fullResponse, maxPlatformMessageLen) {
			if err := sendWorkspaceWithError(p, replyCtx, chunk); err != nil {
				return
			}
		}
	}

}

type turnFailure struct {
	processor                   *turnProcessor
	event                       Event
	platform                    Platform
	replyCtx                    any
	progress                    *compactProgressWriter
	streamPreview               *streamPreview
	discardStreamingCard        func()
	persistVisibleRichPartial   func(Platform) string
	hasRichCard                 bool
	markRichCardFailedWithPhase func(p Platform, handle any, phase string, safeBody ...string) bool
	cardMessageID               any
	usesRichCard                func(Platform) bool
	sendRichFailure             func(p Platform, replyCtx any, handle any, phase string, safeBody ...string)
	turnRichCardCopy            RichCardCopy
	sendGenericRichFailure      func(p Platform, replyCtx any, handle any, safeBody ...string)
}

func (failure *turnFailure) handle() {
	t := failure.processor
	e := t.engine
	state := t.state
	sessionKey := t.sessionKey
	event := failure.event
	t.activity.fail("agent_error")
	e.recordFeedbackFailure(state, "agent_error", event.Error)
	p := failure.platform
	replyCtx := failure.replyCtx
	cp := failure.progress
	sp := failure.streamPreview
	discardStreamingCard := failure.discardStreamingCard
	persistVisibleRichPartial := failure.persistVisibleRichPartial
	hasRichCard := failure.hasRichCard
	markRichCardFailedWithPhase := failure.markRichCardFailedWithPhase
	cardMessageID := failure.cardMessageID
	usesRichCard := failure.usesRichCard
	sendRichFailure := failure.sendRichFailure
	turnRichCardCopy := failure.turnRichCardCopy
	sendGenericRichFailure := failure.sendGenericRichFailure
	cp.Finalize(ProgressCardStateFailed)
	sp.discard()
	discardStreamingCard()
	state.mu.Lock()
	agentSession := state.agentSession
	state.mu.Unlock()
	if agentSession != nil {
		_ = t.persistAgentSessionID(agentSession.CurrentSessionID()) // SaveWithError logs persistence failures; ordinary turns remain best effort.
	}
	state.mu.Lock()
	state.eventsNeedResync = true
	state.mu.Unlock()
	safePartial := persistVisibleRichPartial(p)
	phase := richCardFailurePhase(event.Error)
	if event.Error != nil && phase == richCardGenericErrorPhase {
		phase = richCardUpstreamErrorPhase
		safePartial = upstreamFailureBody(turnRichCardCopy, event.Error, safePartial)
	}
	updatedRichError := hasRichCard && markRichCardFailedWithPhase(p, cardMessageID, phase, safePartial)
	feedbackKey, feedbackUser := state.feedbackIdentity()
	if event.Error != nil {
		errMsg := event.Error.Error()
		slog.Error("agent error", "error", event.Error)
		e.hooks.Emit(HookEvent{
			Event:      HookEventError,
			SessionKey: sessionKey,
			Platform:   p.Name(),
			Error:      event.Error.Error(),
		})
		if !updatedRichError {
			if usesRichCard(p) {
				sendRichFailure(p, replyCtx, cardMessageID, phase, safePartial)
			} else {
				userMsg := fmt.Sprintf(e.i18n.T(MsgError), errMsg)
				if phase == richCardUpstreamErrorPhase {
					userMsg = upstreamFailureBody(turnRichCardCopy, event.Error, "")
				} else if phase != richCardGenericErrorPhase {
					userMsg = richCardFailureBody(turnRichCardCopy, phase, "")
					if userMsg == "" {
						_, userMsg = richCardFailureCopy(e.i18n.RichCardCopy(), phase)
					}
				}
				for _, h := range agentErrorHandlers {
					if strings.Contains(errMsg, h.contains) {
						userMsg = e.i18n.T(h.msgKey)
						break
					}
				}
				e.send(p, replyCtx, userMsg)
			}
		}
	} else if !updatedRichError && usesRichCard(p) {
		sendGenericRichFailure(p, replyCtx, cardMessageID, safePartial)
	}
	if event.Error != nil {
		e.maybeSendFeedbackErrorHint(p, replyCtx, feedbackKey, feedbackUser, event.Error)
	}
	// Only drop queued messages if the agent session is dead.
	// Some agents (e.g. Codex) emit EventError for per-turn failures
	// while keeping the session alive for subsequent turns.
	// Error delivery may overlap cleanup; refresh the snapshot under the lock.
	state.mu.Lock()
	agentSession = state.agentSession
	state.mu.Unlock()
	if agentSession == nil || !agentSession.Alive() {
		e.notifyDroppedQueuedMessages(state, event.Error)
	}
}

type turnPermission struct {
	processor                 *turnProcessor
	event                     Event
	platform                  Platform
	replyCtx                  any
	msgID                     string
	hasRichCard               bool
	streamPreview             *streamPreview
	textParts                 *[]string
	segmentStart              *int
	silentHold                *bool
	legacyDeliveredPrefix     *string
	sendWorkspace             func(Platform, any, string)
	display                   DisplayCfg
	idleTimer                 *time.Timer
	silentCancel              <-chan struct{}
	stop                      <-chan struct{}
	discardSilentTurn         func()
	discardStreamingCard      func()
	cardMessageID             *any
	persistVisibleRichPartial func(Platform) string
	markRichCardFailed        func(Platform, any, ...string) bool
	usesRichCard              func(Platform) bool
	removeRichCardForFallback func(Platform, any)
}

func (permission *turnPermission) handle() turnReadControl {
	t := permission.processor
	e := t.engine
	state := t.state
	msgID := permission.msgID
	event := permission.event
	p := permission.platform
	replyCtx := permission.replyCtx
	hasRichCard := permission.hasRichCard
	sp := permission.streamPreview
	textParts := *permission.textParts
	segmentStart := *permission.segmentStart
	silentHold := *permission.silentHold
	legacyPermissionDeliveredPrefix := *permission.legacyDeliveredPrefix
	sendWorkspace := permission.sendWorkspace
	turnDisplay := permission.display
	idleTimer := permission.idleTimer
	silentCancelCh := permission.silentCancel
	stopCh := permission.stop
	discardSilentTurn := permission.discardSilentTurn
	discardStreamingCard := permission.discardStreamingCard
	cardMessageID := *permission.cardMessageID
	persistVisibleRichPartial := permission.persistVisibleRichPartial
	markRichCardFailed := permission.markRichCardFailed
	usesRichCard := permission.usesRichCard
	removeRichCardForFallback := permission.removeRichCardForFallback
	defer func() {
		*permission.textParts = textParts
		*permission.segmentStart = segmentStart
		*permission.silentHold = silentHold
		*permission.legacyDeliveredPrefix = legacyPermissionDeliveredPrefix
		*permission.cardMessageID = cardMessageID
	}()
	isAskQuestion := event.ToolName == "AskUserQuestion" && len(event.Questions) > 0

	state.mu.Lock()
	autoApprove := state.approveAll
	state.mu.Unlock()

	if autoApprove && !isAskQuestion {
		slog.Debug("auto-approving (approve-all)", "request_id", event.RequestID, "tool", event.ToolName)
		_ = state.agentSession.RespondPermission(event.RequestID, PermissionResult{
			Behavior:     "allow",
			UpdatedInput: event.ToolInputRaw,
		})
		return turnReadContinue
	}

	// Legacy previews become permanent before a permission prompt. Rich
	// cards keep accumulated answer text on the lifecycle card instead;
	// flushing here would duplicate it as an unquoted side message.
	if !hasRichCard {
		previewActive := sp.canPreview()
		if len(textParts) > segmentStart {
			if !previewActive {
				segment := strings.Join(textParts[segmentStart:], "")
				if segment != "" {
					for _, chunk := range SplitMessageCodeFenceAware(segment, maxPlatformMessageLen) {
						sendWorkspace(p, replyCtx, chunk)
					}
				}
			}
			segmentStart = len(textParts)
			silentHold = false
		}
		if segmentStart > 0 {
			legacyPermissionDeliveredPrefix = strings.Join(textParts[:segmentStart], "")
		}
		sp.freeze()
		if previewActive {
			sp.detachPreview() // keep frozen preview visible as permanent message
		}
	}

	slog.Info("permission request",
		"request_id", event.RequestID,
		"tool", event.ToolName,
	)

	pending := &pendingPermission{
		RequestID:    event.RequestID,
		ToolName:     event.ToolName,
		ToolInput:    event.ToolInputRaw,
		InputPreview: event.ToolInput,
		Questions:    event.Questions,
		Resolved:     make(chan struct{}),
	}
	state.mu.Lock()
	state.pending = pending
	if isAskQuestion {
		t.activity.phase("input")
	} else {
		t.activity.phase("approval")
	}
	state.mu.Unlock()

	if isAskQuestion {
		e.sendAskQuestionPrompt(p, replyCtx, event.Questions, 0)
	} else {
		permLimit := turnDisplay.ToolMaxLen
		if permLimit > 0 {
			permLimit = permLimit * 8 / 5
		}
		toolInput := truncateIf(event.ToolInput, permLimit)
		prompt := fmt.Sprintf(e.i18n.T(MsgPermissionPrompt), event.ToolName, toolInput)
		e.sendPermissionPrompt(p, replyCtx, prompt, event.ToolName, toolInput)
	}

	// Stop idle timer while waiting for user permission response;
	// the user may take a long time to decide, and we don't want
	// the idle timeout to kill the session during that wait.
	if idleTimer != nil {
		idleTimer.Stop()
	}

	permissionInterrupted := false
	select {
	case <-pending.Resolved:
		t.activity.phase("running")
		slog.Info("permission resolved", "request_id", event.RequestID)
	case <-silentCancelCh:
		permissionInterrupted = true
	case <-stopCh:
		permissionInterrupted = true
	case <-e.ctx.Done():
		permissionInterrupted = true
	}
	if permissionInterrupted {
		// Remove only this request: a concurrent callback may already have
		// cleared it. Resolve the channel as well so any other waiter cannot
		// outlive the stopped turn.
		state.mu.Lock()
		if state.pending == pending {
			state.pending = nil
		}
		state.eventsNeedResync = true
		p := state.platform
		state.mu.Unlock()
		pending.resolve()
		if state.shouldDiscardTurn(msgID) {
			discardSilentTurn()
			return turnReadStop
		}
		sp.discard()
		discardStreamingCard()
		if !markRichCardFailed(p, cardMessageID, persistVisibleRichPartial(p)) && usesRichCard(p) {
			removeRichCardForFallback(p, cardMessageID)
		}
		return turnReadStop
	}
	if !hasRichCard {
		sp.unfreeze()
	}

	// Restart idle timer after permission is resolved
	if idleTimer != nil {
		idleTimer.Reset(e.eventIdleTimeout)
	}
	return turnReadDispatch
}

type turnPresentation struct {
	processor                  *turnProcessor
	event                      Event
	platform                   Platform
	replyCtx                   any
	display                    DisplayCfg
	streamConfig               StreamPreviewCfg
	hasRichCard                bool
	richCardPreviewEnabled     bool
	buildResolvedRichCard      func(CardStatus, string, []ToolStep, string, bool, string) string
	buildResolvedRichCardFrame func(CardStatus, string, []ToolStep, string, bool, string) (string, string)
	resolveRichCardMarkdown    func(string, bool) string
	sendWorkspace              func(Platform, any, string)
	streamPreview              *streamPreview
	progress                   *compactProgressWriter
	footerFilter               *agentFooterStreamFilter
	textAlreadyFiltered        bool
	streamCard                 StreamingCard
	cardAnswerText             *strings.Builder
	textParts                  *[]string
	segmentStart               *int
	silentHold                 *bool
	toolCount                  *int
	toolSteps                  *[]ToolStep
	cardMessageID              *any
	lastRichCardInput          *string
	lastRichCardPreview        *string
	lastRichCardUpdate         *time.Time
	partialText                *string
	richAnswerStarted          *bool
	richAnswerStartedAt        *time.Time
	cardThinkingText           *string
	cardToolCalls              *[]cardToolEntry
}

func (presentation *turnPresentation) handleSessionRecovery() {
	e := presentation.processor.engine
	key := MsgSessionRecovering
	if presentation.event.SessionID != "" {
		key = MsgSessionRecovered
	}
	notice := e.i18n.T(key)
	if presentation.hasRichCard && presentation.richCardPreviewEnabled {
		card := presentation.buildResolvedRichCard(CardStatusThinking, "thinking", *presentation.toolSteps, notice, true, "")
		if *presentation.cardMessageID == nil {
			if starter, ok := presentation.platform.(PreviewStarter); ok {
				if handle, err := starter.SendPreviewStart(e.ctx, presentation.replyCtx, card); err == nil {
					*presentation.cardMessageID = handle
				}
			}
		} else if updater, ok := presentation.platform.(MessageUpdater); ok {
			_ = updater.UpdateMessage(e.ctx, *presentation.cardMessageID, card)
		}
		*presentation.lastRichCardUpdate = time.Time{}
		*presentation.lastRichCardInput = ""
		*presentation.lastRichCardPreview = ""
		return
	}
	if presentation.display.ThinkingMessages && !presentation.progress.AppendEvent(ProgressEntryThinking, notice, "", notice) {
		presentation.sendWorkspace(presentation.platform, presentation.replyCtx, notice)
	}
}

func (presentation *turnPresentation) handleThinking() bool {
	e := presentation.processor.engine
	event := presentation.event
	hasRichCard := presentation.hasRichCard
	toolSteps := *presentation.toolSteps
	cardMessageID := *presentation.cardMessageID
	richCardPreviewEnabled := presentation.richCardPreviewEnabled
	buildResolvedRichCard := presentation.buildResolvedRichCard
	p := presentation.platform
	replyCtx := presentation.replyCtx
	lastRichCardInput := *presentation.lastRichCardInput
	lastRichCardPreview := *presentation.lastRichCardPreview
	turnDisplay := presentation.display
	textParts := *presentation.textParts
	segmentStart := *presentation.segmentStart
	sp := presentation.streamPreview
	sendWorkspace := presentation.sendWorkspace
	silentHold := *presentation.silentHold
	streamCard := presentation.streamCard
	cardThinkingText := *presentation.cardThinkingText
	cardToolCalls := *presentation.cardToolCalls
	cardAnswerText := presentation.cardAnswerText
	cp := presentation.progress
	defer func() {
		*presentation.toolSteps = toolSteps
		*presentation.cardMessageID = cardMessageID
		*presentation.lastRichCardInput = lastRichCardInput
		*presentation.lastRichCardPreview = lastRichCardPreview
		*presentation.textParts = textParts
		*presentation.segmentStart = segmentStart
		*presentation.silentHold = silentHold
		*presentation.cardThinkingText = cardThinkingText
	}()
	if hasRichCard {
		if !event.countsAsThinking() {
			return false
		}
		// Rich mode records an anonymous event count only. Raw reasoning is
		// never copied into card state, even when legacy thinking_messages is
		// enabled for other platforms.
		toolSteps = append(toolSteps, ToolStep{Kind: ToolStepKindThinking})
		if cardMessageID == nil && richCardPreviewEnabled {
			card := buildResolvedRichCard(CardStatusThinking, "thinking", toolSteps, "", true, "")
			if starter, ok := p.(PreviewStarter); ok {
				handle, err := starter.SendPreviewStart(e.ctx, replyCtx, card)
				if err != nil {
					slog.Debug("rich card: failed to create initial thinking card", "platform", p.Name(), "error", err)
				} else {
					cardMessageID = handle
					_ = e.checkpointChatPreview(presentation.processor.state, p, handle)
					lastRichCardInput = ""
					lastRichCardPreview = ""
				}
			}
		} else if cardMessageID != nil && richCardPreviewEnabled {
			updater, ok := p.(MessageUpdater)
			if !ok {
				return false
			}
			card := buildResolvedRichCard(CardStatusThinking, "thinking", toolSteps, "", true, "")
			if err := updater.UpdateMessage(e.ctx, cardMessageID, card); err != nil {
				slog.Debug("rich card: failed to update thinking card", "platform", p.Name(), "error", err)
			} else {
				lastRichCardInput = ""
				lastRichCardPreview = ""
			}
		}
		return false
	}
	if strings.TrimSpace(event.Content) == "" || isEllipsisOnly(event.Content) {
		return false
	}
	// When thinking messages are hidden, behavior depends on display mode:
	//
	//	quiet:   append separator to keep all text in one card
	//	compact: freeze+detach to split text into separate cards
	if !turnDisplay.ThinkingMessages && len(textParts) > segmentStart {
		if turnDisplay.Mode == "quiet" {
			if sp.canPreview() && sp.appendSeparator("\n\n") {
				textParts = append(textParts, "\n\n")
			}
		} else {
			if sp.canPreview() {
				sp.freeze()
				sp.detachPreview()
			} else {
				segment := strings.Join(textParts[segmentStart:], "")
				if segment != "" {
					for _, chunk := range SplitMessageCodeFenceAware(segment, maxPlatformMessageLen) {
						sendWorkspace(p, replyCtx, chunk)
					}
				}
			}
			segmentStart = len(textParts)
		}
		silentHold = false
	}
	if turnDisplay.ThinkingMessages && event.Content != "" {
		// --- StreamingCard path ---
		if streamCard != nil && !streamCard.Failed() {
			cardThinkingText = truncateIf(event.Content, turnDisplay.ThinkingMaxLen)
			_ = streamCard.Update(e.ctx, buildCardContent(cardThinkingText, cardToolCalls, cardAnswerText.String()))
			return true // skip original independent message sending
		}
		// --- Original path (fallback) ---
		// Flush accumulated text segment before thinking display
		previewActive := sp.canPreview()
		if len(textParts) > segmentStart {
			if !previewActive {
				segment := strings.Join(textParts[segmentStart:], "")
				if segment != "" {
					for _, chunk := range SplitMessageCodeFenceAware(segment, maxPlatformMessageLen) {
						sendWorkspace(p, replyCtx, chunk)
					}
				}
			}
			segmentStart = len(textParts)
			silentHold = false
		}
		sp.freeze()
		if previewActive {
			sp.detachPreview() // keep frozen preview visible as permanent message
		}
		preview := truncateIf(event.Content, turnDisplay.ThinkingMaxLen)
		thinkingMsg := fmt.Sprintf(e.i18n.T(MsgThinking), preview)
		if !cp.AppendEvent(ProgressEntryThinking, preview, "", thinkingMsg) {
			sendWorkspace(p, replyCtx, thinkingMsg)
		}
	}
	return false
}

func (presentation *turnPresentation) handleToolUse() bool {
	e := presentation.processor.engine
	event := presentation.event
	hasRichCard := presentation.hasRichCard
	toolCount := *presentation.toolCount
	toolSteps := *presentation.toolSteps
	cardMessageID := *presentation.cardMessageID
	richCardPreviewEnabled := presentation.richCardPreviewEnabled
	buildResolvedRichCard := presentation.buildResolvedRichCard
	p := presentation.platform
	replyCtx := presentation.replyCtx
	lastRichCardInput := *presentation.lastRichCardInput
	lastRichCardPreview := *presentation.lastRichCardPreview
	turnDisplay := presentation.display
	textParts := *presentation.textParts
	segmentStart := *presentation.segmentStart
	sp := presentation.streamPreview
	sendWorkspace := presentation.sendWorkspace
	silentHold := *presentation.silentHold
	streamCard := presentation.streamCard
	cardThinkingText := *presentation.cardThinkingText
	cardToolCalls := *presentation.cardToolCalls
	cardAnswerText := presentation.cardAnswerText
	cp := presentation.progress
	defer func() {
		*presentation.toolCount = toolCount
		*presentation.toolSteps = toolSteps
		*presentation.cardMessageID = cardMessageID
		*presentation.lastRichCardInput = lastRichCardInput
		*presentation.lastRichCardPreview = lastRichCardPreview
		*presentation.textParts = textParts
		*presentation.segmentStart = segmentStart
		*presentation.silentHold = silentHold
		*presentation.cardToolCalls = cardToolCalls
	}()
	toolCount++
	if hasRichCard {
		// Count the call without retaining its name or arguments. This makes
		// the privacy boundary true at the engine layer, not just cosmetic.
		toolSteps = append(toolSteps, ToolStep{Kind: ToolStepKindTool})
		if cardMessageID == nil && richCardPreviewEnabled {
			card := buildResolvedRichCard(CardStatusWorking, "tool", toolSteps, "", true, "")
			if starter, ok := p.(PreviewStarter); ok {
				handle, err := starter.SendPreviewStart(e.ctx, replyCtx, card)
				if err != nil {
					slog.Debug("rich card: failed to create initial tool card", "platform", p.Name(), "error", err)
				} else {
					cardMessageID = handle
					_ = e.checkpointChatPreview(presentation.processor.state, p, handle)
					lastRichCardInput = ""
					lastRichCardPreview = ""
				}
			}
		} else if cardMessageID != nil && richCardPreviewEnabled {
			updater, ok := p.(MessageUpdater)
			if !ok {
				return false
			}
			card := buildResolvedRichCard(CardStatusWorking, "tool", toolSteps, "", true, "")
			if err := updater.UpdateMessage(e.ctx, cardMessageID, card); err != nil {
				slog.Debug("rich card: failed to update tool card", "platform", p.Name(), "error", err)
			} else {
				lastRichCardInput = ""
				lastRichCardPreview = ""
			}
		}
		return false
	}
	// When tool messages are hidden, behavior depends on display mode:
	//
	//	quiet:   append separator to keep all text in one card
	//	compact: freeze+detach to split text into separate cards
	if !turnDisplay.ToolMessages && len(textParts) > segmentStart {
		if turnDisplay.Mode == "quiet" {
			if sp.canPreview() && sp.appendSeparator("\n\n") {
				textParts = append(textParts, "\n\n")
			}
		} else {
			if sp.canPreview() {
				sp.freeze()
				sp.detachPreview()
			} else {
				segment := strings.Join(textParts[segmentStart:], "")
				if segment != "" {
					for _, chunk := range SplitMessageCodeFenceAware(segment, maxPlatformMessageLen) {
						sendWorkspace(p, replyCtx, chunk)
					}
				}
			}
			segmentStart = len(textParts)
		}
		silentHold = false
	}
	if turnDisplay.ToolMessages {
		// --- StreamingCard path ---
		if streamCard != nil && !streamCard.Failed() {
			toolInput := event.ToolInput
			formattedInput := formatToolInput(event.ToolName, toolInput)
			cardToolCalls = append(cardToolCalls, cardToolEntry{
				Index: toolCount,
				Name:  event.ToolName,
				Input: formattedInput,
			})
			_ = streamCard.Update(e.ctx, buildCardContent(cardThinkingText, cardToolCalls, cardAnswerText.String()))
			return true // skip original independent message sending
		}
		// --- Original path (fallback) ---
		// Flush accumulated text segment before tool display
		previewActive := sp.canPreview()
		if len(textParts) > segmentStart {
			if !previewActive {
				segment := strings.Join(textParts[segmentStart:], "")
				if segment != "" {
					for _, chunk := range SplitMessageCodeFenceAware(segment, maxPlatformMessageLen) {
						sendWorkspace(p, replyCtx, chunk)
					}
				}
			}
			segmentStart = len(textParts)
			silentHold = false
		}
		sp.freeze()
		if previewActive {
			sp.detachPreview() // keep frozen preview visible as permanent message
		}
		// tool_max_len applies to the card's rendered text and its
		// structured payload alike (#1233); event.ToolInput itself is
		// left untouched.
		toolInput := truncateIf(event.ToolInput, turnDisplay.ToolMaxLen)
		formattedInput := formatToolInput(event.ToolName, toolInput)
		toolMsg := fmt.Sprintf(e.i18n.T(MsgTool), toolCount, event.ToolName, formattedInput)
		if !cp.AppendEvent(ProgressEntryToolUse, toolInput, event.ToolName, toolMsg) {
			for _, chunk := range SplitMessageCodeFenceAware(toolMsg, maxPlatformMessageLen) {
				sendWorkspace(p, replyCtx, chunk)
			}
		}
	}
	return false
}

func (presentation *turnPresentation) handleText() {
	e := presentation.processor.engine
	event := presentation.event
	textAlreadyFiltered := presentation.textAlreadyFiltered
	agentFooterFilter := presentation.footerFilter
	textParts := *presentation.textParts
	segmentStart := *presentation.segmentStart
	silentHold := *presentation.silentHold
	streamCard := presentation.streamCard
	cardAnswerText := presentation.cardAnswerText
	cardThinkingText := *presentation.cardThinkingText
	cardToolCalls := *presentation.cardToolCalls
	hasRichCard := presentation.hasRichCard
	cardMessageID := *presentation.cardMessageID
	richCardPreviewEnabled := presentation.richCardPreviewEnabled
	buildResolvedRichCard := presentation.buildResolvedRichCard
	buildResolvedRichCardFrame := presentation.buildResolvedRichCardFrame
	replyCtx := presentation.replyCtx
	p := presentation.platform
	lastRichCardInput := *presentation.lastRichCardInput
	lastRichCardPreview := *presentation.lastRichCardPreview
	lastRichCardUpdate := *presentation.lastRichCardUpdate
	partialText := *presentation.partialText
	turnStreamPreview := presentation.streamConfig
	richAnswerStarted := *presentation.richAnswerStarted
	richAnswerStartedAt := *presentation.richAnswerStartedAt
	toolSteps := *presentation.toolSteps
	resolveRichCardMarkdown := presentation.resolveRichCardMarkdown
	sp := presentation.streamPreview
	defer func() {
		*presentation.textParts = textParts
		*presentation.segmentStart = segmentStart
		*presentation.silentHold = silentHold
		*presentation.cardMessageID = cardMessageID
		*presentation.lastRichCardInput = lastRichCardInput
		*presentation.lastRichCardPreview = lastRichCardPreview
		*presentation.lastRichCardUpdate = lastRichCardUpdate
		*presentation.partialText = partialText
		*presentation.richAnswerStarted = richAnswerStarted
		*presentation.richAnswerStartedAt = richAnswerStartedAt
	}()
	content := event.Content
	if !textAlreadyFiltered {
		content = agentFooterFilter.Push(content)
	}
	if content != "" && !isEllipsisOnly(content) {
		// Pre-compute silentHold transition including this chunk so the
		// rich-card path doesn't leak a preview that gets recalled at
		// end-of-stream when the text resolves to bare NO_REPLY (Lark
		// renders the recall as "撤回了一条消息"). Both rich and legacy
		// paths share this single transition; couldBeSilentPrefix is
		// monotonically decreasing as segments grow, so the transition
		// is held → released at most once per segment.
		peekSegment := strings.Join(textParts[segmentStart:], "") + content
		prevHold := silentHold
		silentHold = couldBeSilentPrefix(peekSegment)
		releasedNow := prevHold && !silentHold

		handledByStreamCard := false
		if streamCard != nil && !streamCard.Failed() {
			textParts = append(textParts, content) // always accumulate for history
			if !silentHold {
				if releasedNow {
					cardAnswerText.WriteString(peekSegment)
				} else {
					cardAnswerText.WriteString(content)
				}
				_ = streamCard.Update(e.ctx, buildCardContent(cardThinkingText, cardToolCalls, cardAnswerText.String()))
			}
			handledByStreamCard = true
		}
		if !handledByStreamCard {
			if len(textParts) == 0 {
				if hasRichCard {
					if cardMessageID == nil && !silentHold && richCardPreviewEnabled {
						card := buildResolvedRichCard(CardStatusWorking, "answer", toolSteps, "", true, "")
						if starter, ok := p.(PreviewStarter); ok {
							handle, err := starter.SendPreviewStart(e.ctx, replyCtx, card)
							if err != nil {
								slog.Debug("rich card: failed to create initial text card", "platform", p.Name(), "error", err)
							} else {
								cardMessageID = handle
								_ = e.checkpointChatPreview(presentation.processor.state, p, handle)
								lastRichCardInput = ""
								lastRichCardPreview = ""
							}
						}
					}
				} else if !silentHold {
					sp.setStatus(CardStatusWorking)
				}
			}
			textParts = append(textParts, content)
			partialText += content
			if hasRichCard {
				if !silentHold && richCardPreviewEnabled {
					previewBody := truncateStreamPreviewText(partialText, turnStreamPreview.MaxChars)
					// Lazy creation: if we held during the first text events and
					// only released this chunk, the initial-create branch above
					// won't fire (textParts is non-empty by now). Build the card
					// here using the accumulated partialText so the card emerges
					// with the post-prefix content already in body.
					if cardMessageID == nil {
						card, resolvedPreviewBody := buildResolvedRichCardFrame(CardStatusWorking, "answer", toolSteps, previewBody, true, "")
						if starter, ok := p.(PreviewStarter); ok {
							handle, err := starter.SendPreviewStart(e.ctx, replyCtx, card)
							if err != nil {
								slog.Debug("rich card: failed to create deferred text card", "platform", p.Name(), "error", err)
							} else {
								cardMessageID = handle
								_ = e.checkpointChatPreview(presentation.processor.state, p, handle)
								richAnswerStarted = true
								richAnswerStartedAt = time.Now()
								lastRichCardUpdate = time.Now()
								lastRichCardInput = previewBody
								lastRichCardPreview = resolvedPreviewBody
							}
						}
					}
					// A CardKit element update cannot change the card header. Perform
					// one full-card update at the first visible answer chunk so the
					// progress shell immediately becomes "正在回答" and the anonymous
					// progress text disappears before typewriter streaming continues.
					streamer, hasStreamer := p.(RichCardTextStreamer)
					if cardMessageID != nil && !richAnswerStarted {
						// CardKit animates only content delivered through its element
						// streaming endpoint. Transition the header with an empty body,
						// then let the first element update print the entire first chunk.
						// This preserves a visible typewriter effect even when a short
						// answer arrives in one Agent event. Inline-card fallbacks keep
						// the partial body in this first full-card update.
						transitionBody := previewBody
						if hasStreamer {
							transitionBody = ""
						}
						card, resolvedTransitionBody := buildResolvedRichCardFrame(CardStatusWorking, "answer", toolSteps, transitionBody, true, "")
						if updater, ok := p.(MessageUpdater); ok {
							if err := updater.UpdateMessage(e.ctx, cardMessageID, card); err == nil {
								richAnswerStarted = true
								if richAnswerStartedAt.IsZero() {
									richAnswerStartedAt = time.Now()
								}
								lastRichCardInput = transitionBody
								lastRichCardPreview = resolvedTransitionBody
								if !hasStreamer {
									lastRichCardUpdate = time.Now()
								}
							} else {
								slog.Debug("rich card: failed to switch to answer phase", "platform", p.Name(), "error", err)
							}
						}
					}
					// Rich cards share the public stream_preview contract with the
					// legacy preview path. The first body frame is immediate; later
					// frames must satisfy both configured minimums and remain capped.
					interval := time.Duration(turnStreamPreview.IntervalMs) * time.Millisecond
					elapsedReady := lastRichCardUpdate.IsZero() || interval <= 0 || time.Since(lastRichCardUpdate) >= interval
					delta := utf8.RuneCountInString(previewBody) - utf8.RuneCountInString(lastRichCardInput)
					deltaReady := lastRichCardUpdate.IsZero() || delta >= turnStreamPreview.MinDeltaChars
					if cardMessageID != nil && previewBody != lastRichCardInput && elapsedReady && deltaReady {
						// Prefer per-element streaming text update (cardkit-v1) when available;
						// it engages Lark's native typewriter rendering. Falls back to
						// full-card Patch on ErrNotSupported (handle without cardID) or any error.
						streamed := false
						if hasStreamer {
							streamBody := resolveRichCardMarkdown(previewBody, false)
							if err := streamer.StreamRichCardText(e.ctx, cardMessageID, streamBody); err == nil {
								lastRichCardUpdate = time.Now()
								lastRichCardInput = previewBody
								lastRichCardPreview = streamBody
								streamed = true
							} else if !errors.Is(err, ErrNotSupported) {
								slog.Debug("rich card: streaming text update failed, falling back to full Patch", "platform", p.Name(), "error", err)
							}
						}
						if !streamed {
							card, resolvedPreviewBody := buildResolvedRichCardFrame(CardStatusWorking, "answer", toolSteps, previewBody, true, "")
							if updater, ok := p.(MessageUpdater); ok {
								if err := updater.UpdateMessage(e.ctx, cardMessageID, card); err == nil {
									lastRichCardUpdate = time.Now()
									lastRichCardInput = previewBody
									lastRichCardPreview = resolvedPreviewBody
								} else {
									slog.Debug("rich card: failed to update text card", "platform", p.Name(), "error", err)
								}
							}
						}
					}
				}
			} else {
				if !silentHold && sp.canPreview() {
					if releasedNow {
						sp.appendText(peekSegment) // flush all held chunks at once
					} else {
						sp.appendText(content)
					}
				}
			}
		}
	}
	_ = presentation.processor.persistAgentSessionID(event.SessionID) // SaveWithError logs persistence failures; ordinary turns remain best effort.
}

type turnDelivery struct {
	processor                       *turnProcessor
	platform                        Platform
	replyCtx                        any
	fullResponse                    string
	baseResponse                    string
	isSilent                        bool
	statusFooter                    string
	streamCard                      *StreamingCard
	streamPreview                   *streamPreview
	discardStreamingCard            func()
	cardThinkingText                string
	cardToolCalls                   []cardToolEntry
	sendWorkspaceWithError          func(Platform, any, string) error
	hasRichCard                     bool
	cardMessageID                   *any
	terminalRenderCtx               context.Context
	terminalDeliveryCtx             context.Context
	workspaceRenderer               func(string) string
	abortIfTerminalDeliveryCanceled func() bool
	removeRichCardForFallback       func(Platform, any)
	resolveRichCardMarkdown         func(string, bool) string
	buildRichCard                   func(Platform, RichCardSupporter, CardStatus, string, []ToolStep, string, bool, string) string
	richCardSupporter               RichCardSupporter
	toolSteps                       []ToolStep
	turnStreamPreview               StreamPreviewCfg
	abortRichCardCompletion         func(bool)
	toolCount                       int
	segmentStart                    int
	textParts                       []string
	suppressDuplicate               bool
	legacyPermissionDeliveredPrefix string
	completed                       bool
	replied                         bool // only a confirmed visible terminal answer, not a suppressed send
}

func (d *turnDelivery) deliver() {
	e := d.processor.engine
	p := d.platform
	replyCtx := d.replyCtx
	fullResponse := d.fullResponse
	baseResponse := d.baseResponse
	isSilent := d.isSilent
	statusFooter := d.statusFooter
	streamCard := *d.streamCard
	cardMessageID := *d.cardMessageID
	defer func() {
		*d.streamCard = streamCard
		*d.cardMessageID = cardMessageID
	}()
	sp := d.streamPreview
	discardStreamingCard := func() {
		d.discardStreamingCard()
		streamCard = *d.streamCard
	}
	setCardMessageID := func(handle any) {
		cardMessageID = handle
		*d.cardMessageID = handle
		_ = e.checkpointChatPreview(d.processor.state, p, handle)
	}
	cardThinkingText := d.cardThinkingText
	cardToolCalls := d.cardToolCalls
	sendWorkspaceWithError := d.sendWorkspaceWithError
	hasRichCard := d.hasRichCard
	terminalRenderCtx := d.terminalRenderCtx
	terminalDeliveryCtx := d.terminalDeliveryCtx
	workspaceRenderer := d.workspaceRenderer
	abortIfTerminalDeliveryCanceled := d.abortIfTerminalDeliveryCanceled
	removeRichCardForFallback := d.removeRichCardForFallback
	resolveRichCardMarkdown := d.resolveRichCardMarkdown
	buildRichCard := d.buildRichCard
	richCardSupporter := d.richCardSupporter
	toolSteps := d.toolSteps
	turnStreamPreview := d.turnStreamPreview
	abortRichCardCompletion := d.abortRichCardCompletion
	toolCount := d.toolCount
	segmentStart := d.segmentStart
	textParts := d.textParts
	suppressDuplicate := d.suppressDuplicate
	legacyPermissionDeliveredPrefix := d.legacyPermissionDeliveredPrefix
	session := d.processor.session
	// --- StreamingCard path ---
	if streamCard != nil && streamCard.Failed() {
		discardStreamingCard()
	}
	if streamCard != nil && !isSilent {
		sp.finish("", "") // cleanup preview (should be no-op if card was active)
		// Native streaming cards own the complete terminal payload, so append
		// the same opt-in footer used by plain previews and rich cards.
		finalContent := appendReplyFooter(buildCardContent(cardThinkingText, cardToolCalls, fullResponse), statusFooter)
		if err := streamCard.Finalize(e.ctx, finalContent); err != nil {
			slog.Error("streaming card finalize failed, sending fallback", "error", err)
			discardStreamingCard()
			// Fallback: send the response as a normal message while preserving
			// the footer on its final chunk.
			if !sendChunksWithStatusFooter(e.ctx, p, replyCtx, fullResponse, statusFooter, sendWorkspaceWithError) {
				return
			}
		}
		d.replied = true
	} else if isSilent {
		// Silent reply: drop any in-flight preview and skip all send paths.
		// sp.discard() clears previewMsgID so sp.needsDoneReaction() also returns false,
		// preventing a stray done_emoji push.
		sp.discard()
		discardStreamingCard()
		// Rich mode tracks the optimistic card independently of sp. A bare
		// NO_REPLY is an explicit no-visible-response contract, so remove the
		// card even if speculative text or anonymous tool progress appeared.
		if hasRichCard && cardMessageID != nil {
			if cleaner, ok := p.(PreviewCleaner); ok {
				if err := cleaner.DeletePreviewMessage(e.ctx, cardMessageID); err != nil {
					slog.Debug("rich card: failed to remove silent preview", "platform", p.Name(), "error", err)
				}
			} else {
				slog.Warn("rich card: platform cannot remove silent preview", "platform", p.Name())
			}
			setCardMessageID(nil)
		}
		slog.Info("silent reply suppressed", "session", session.ID)
	} else if hasRichCard {
		// Keep the entire answer on the one quoted lifecycle card. Feishu's
		// renderer converts tables beyond its per-card component budget to
		// fenced text, avoiding extra unquoted overflow cards.
		terminalTextDelivered := false
		if fallback, ok := p.(RichCardTerminalTextFallback); ok {
			prepared, required, err := fallback.PrepareRichCardTerminalText(
				terminalRenderCtx,
				replyCtx,
				workspaceRenderer(fullResponse),
			)
			if err != nil {
				slog.Warn("rich card: terminal text fallback preparation failed; retaining card delivery", "platform", p.Name(), "error", err)
			} else if required {
				// Native-mention answers switch from the lifecycle card to a
				// tracked text message. Preserve the same opt-in footer on that
				// terminal transport without letting footer text affect mention
				// detection during preparation.
				prepared = appendPlainTextReplyFooter(prepared, statusFooter)
				if abortIfTerminalDeliveryCanceled() {
					return
				}
				if err := e.waitOutgoingWithContext(terminalDeliveryCtx, p); err != nil {
					slog.Debug("rich card: terminal text fallback rate-limit wait canceled", "platform", p.Name(), "error", err)
					abortIfTerminalDeliveryCanceled()
					return
				}
				previousHandle := cardMessageID
				replacementHandle, err := fallback.SendRichCardTerminalText(terminalDeliveryCtx, replyCtx, prepared)
				if err != nil || replacementHandle == nil {
					if abortIfTerminalDeliveryCanceled() {
						return
					}
					slog.Warn("rich card: terminal text fallback failed; retaining card delivery", "platform", p.Name(), "error", err, "handle_nil", replacementHandle == nil)
				} else {
					// Track the text message before deleting the old card. If the
					// triggering message is recalled during this window, the common
					// recall path can delete this exact replacement handle.
					setCardMessageID(replacementHandle)
					if previousHandle != nil {
						removeRichCardForFallback(p, previousHandle)
					}
					if abortIfTerminalDeliveryCanceled() {
						return
					}
					terminalTextDelivered = true
				}
			}
		}
		if !terminalTextDelivered {
			finalBody := resolveRichCardMarkdown(fullResponse, true)
			finalCard := buildRichCard(p, richCardSupporter, CardStatusDone, "done", toolSteps, finalBody, false, statusFooter)
			sendAnswerFallback := func() bool {
				if abortIfTerminalDeliveryCanceled() {
					return false
				}
				starter, canStart := p.(PreviewStarter)
				_, canDelete := p.(PreviewCleaner)
				if !canStart || !canDelete {
					slog.Error("rich card: cannot deliver a recall-safe fallback card", "platform", p.Name(), "can_start", canStart, "can_delete", canDelete)
					abortRichCardCompletion(false)
					return false
				}
				if err := e.waitOutgoingWithContext(terminalDeliveryCtx, p); err != nil {
					slog.Debug("rich card: fallback card rate-limit wait canceled", "platform", p.Name(), "error", err)
					abortIfTerminalDeliveryCanceled()
					return false
				}
				previousHandle := cardMessageID
				replacementHandle, err := starter.SendPreviewStart(terminalDeliveryCtx, replyCtx, finalCard)
				if err != nil || replacementHandle == nil {
					if abortIfTerminalDeliveryCanceled() {
						return false
					}
					slog.Error("rich card: failed to send recall-safe fallback card", "platform", p.Name(), "error", err, "handle_nil", replacementHandle == nil)
					abortRichCardCompletion(false)
					return false
				}
				// Track the replacement before any further work. If recall won the
				// API race and the platform still created the message, the next
				// cancellation check can now delete that exact card as well.
				setCardMessageID(replacementHandle)
				if previousHandle != nil {
					removeRichCardForFallback(p, previousHandle)
				}
				if abortIfTerminalDeliveryCanceled() {
					return false
				}
				return true
			}
			if cardMessageID != nil {
				// Re-check after completion bookkeeping. This window is intentionally
				// tiny, but an explicit recall must still prevent a final card patch
				// if it races with footer/log bookkeeping.
				if abortIfTerminalDeliveryCanceled() {
					return
				}
				// Forced final flush via cardkit-v1 streaming text update before
				// flipping status to Done via full-card Patch. Configured throttling
				// may have skipped the last small/recent chunk; this catches it up
				// when previews are enabled. ErrNotSupported (no cardID) and any
				// error are silent — the subsequent UpdateMessage rewrites the body.
				if streamer, ok := p.(RichCardTextStreamer); ok && streamPreviewEnabledForPlatform(turnStreamPreview, p.Name()) {
					if err := streamer.StreamRichCardText(terminalDeliveryCtx, cardMessageID, finalBody); err != nil && !errors.Is(err, ErrNotSupported) {
						slog.Debug("rich card: final streaming flush failed (proceeding to full Patch)", "platform", p.Name(), "error", err)
					}
				}
				if abortIfTerminalDeliveryCanceled() {
					return
				}
				if updater, ok := p.(MessageUpdater); ok {
					if err := updater.UpdateMessage(terminalDeliveryCtx, cardMessageID, finalCard); err != nil {
						slog.Debug("rich card: final update failed, falling back to a replacement card", "platform", p.Name(), "error", err)
						if abortIfTerminalDeliveryCanceled() {
							return
						}
						if !sendAnswerFallback() {
							return
						}
					}
				} else {
					if abortIfTerminalDeliveryCanceled() {
						return
					}
					if !sendAnswerFallback() {
						return
					}
				}
			} else {
				if abortIfTerminalDeliveryCanceled() {
					return
				}
				if !sendAnswerFallback() {
					return
				}
			}
		}
		d.replied = true
	} else if toolCount > 0 && segmentStart > 0 {
		// When tool calls happened and prior text was already surfaced in segments,
		// only send the unsent remainder. When tool progress is hidden, tool events don't surface
		// side-channel messages and segmentStart stays 0, so keep normal finalize flow.
		sp.discard()
		if segmentStart < len(textParts) {
			unsent := strings.Join(textParts[segmentStart:], "")
			if unsent != "" {
				if !sendChunksWithStatusFooter(e.ctx, p, replyCtx, unsent, statusFooter, sendWorkspaceWithError) {
					return
				}
				d.replied = true
			}
		}
	} else if suppressDuplicate {
		sp.discard()
		metaOnly := strings.TrimSpace(strings.TrimPrefix(fullResponse, baseResponse))
		if metaOnly != "" || statusFooter != "" {
			if !sendChunksWithStatusFooter(e.ctx, p, replyCtx, metaOnly, statusFooter, sendWorkspaceWithError) {
				return
			}
		}
		slog.Debug("EventResult: suppressed duplicate side-channel text", "response_len", len(fullResponse))
	} else if finalSegment, ok := postPermissionPreviewSegment(fullResponse, legacyPermissionDeliveredPrefix, strings.Join(textParts[segmentStart:], "")); ok {
		// A legacy permission prompt permanently leaves the current preview
		// visible. Some Agents report the aggregate turn in EventResult, so
		// finalize the newly un-frozen preview with only the suffix that has
		// not already been delivered before the permission boundary.
		if finalSegment == "" {
			sp.discard()
		} else if sp.finish(finalSegment, statusFooter) {
			slog.Debug("EventResult: finalized post-permission stream preview", "response_len", len(finalSegment), "footer_len", len(statusFooter))
		} else if !sendChunksWithStatusFooter(e.ctx, p, replyCtx, finalSegment, statusFooter, sendWorkspaceWithError) {
			return
		}
		d.replied = finalSegment != ""
	} else if sp.finish(fullResponse, statusFooter) {
		d.replied = true
		slog.Debug("EventResult: finalized via stream preview", "response_len", len(fullResponse), "footer_len", len(statusFooter))
	} else {
		slog.Debug("EventResult: sending via p.Send (preview inactive or failed)", "response_len", len(fullResponse), "footer_len", len(statusFooter))
		if !sendChunksWithStatusFooter(e.ctx, p, replyCtx, fullResponse, statusFooter, sendWorkspaceWithError) {
			return
		}
		d.replied = fullResponse != ""
	}
	d.completed = true
}

// notifyDroppedQueuedMessages drains pendingMessages from the state and
// sends an error notification to each queued message's sender. Called when
// the event loop exits abnormally (EventError, channel closed) and queued
// messages can no longer be delivered to the agent.
func (e *Engine) notifyDroppedQueuedMessages(state *interactiveState, reason error) {
	state.mu.Lock()
	if state.preserveQueuedOnShutdown {
		state.mu.Unlock()
		return
	}
	remaining := state.pendingMessages
	state.pendingMessages = nil
	state.syncQueueActivityLocked()
	state.mu.Unlock()
	display, _ := e.displayRuntimeSnapshot()
	for _, q := range remaining {
		q.chatRecovery.finish()
		message := fmt.Sprintf(e.i18n.TForText(MsgError, q.content), reason)
		copy := e.i18n.RichCardCopyForText(q.content)
		phase := richCardFailurePhase(reason)
		if phase != richCardGenericErrorPhase {
			_, message = richCardFailureCopy(copy, phase)
			if message == "" {
				_, message = richCardFailureCopy(e.i18n.RichCardCopy(), phase)
			}
		}
		if display.CardMode == "rich" {
			if _, ok := q.platform.(RichCardSupporter); ok {
				if phase == richCardGenericErrorPhase {
					message = e.i18n.TForText(MsgRichCardErrorBody, q.content)
				}
			}
		}
		e.send(q.platform, q.replyCtx, message)
	}
}

// drainPendingMessages processes all queued messages in the state's pendingMessages
// queue. It atomically unlocks the session when the queue is empty (while holding
// state.mu) to close the race window between "queue empty" and "session unlocked".
// Returns true if the session was unlocked by this call.
func (e *Engine) drainPendingMessages(state *interactiveState, session *Session, sessions *SessionManager, sessionKey string) bool {
	for {
		state.steerMu.Lock()
		state.mu.Lock()
		if state.stopped {
			state.pendingMessages = nil
			if state.deferredRestart != nil {
				state.restartAdmissionFenced = true
				state.mu.Unlock()
				state.steerMu.Unlock()
				return false
			}
			session.Unlock()
			state.mu.Unlock()
			state.steerMu.Unlock()
			return true
		}
		if len(state.pendingMessages) == 0 {
			if state.deferredRestart != nil {
				state.restartAdmissionFenced = true
				state.mu.Unlock()
				state.steerMu.Unlock()
				return false
			}
			session.Unlock()
			state.mu.Unlock()
			state.steerMu.Unlock()
			return true
		}
		for i := range state.pendingMessages {
			state.pendingMessages[i].pendingSteer = nil
		}
		queued := state.pendingMessages[0]
		state.pendingMessages = state.pendingMessages[1:]
		activity := e.startQueuedActivityLocked(state, queued, session, sessions, time.Now())
		state.platform = queued.platform
		state.replyCtx = queued.replyCtx
		state.currentMessageID = queued.messageID
		state.chatRecovery = queued.chatRecovery
		state.currentReplyUserID = queued.userID
		state.fromVoice = queued.fromVoice
		state.currentUserID = queued.userID
		state.currentTurnUserMessageTimeMs = queued.userMessageTimeMs
		state.activeAnswerProfile = queued.answerProfile
		state.activeScheduled = false
		state.contextSending = true
		speedTier := sessions.ServiceTier(session)
		if queued.serviceTierOverride != "" {
			speedTier = queued.serviceTierOverride
		}
		state.activeServiceTier = speedTier
		state.mu.Unlock()
		state.steerMu.Unlock()
		if err := e.ensureBackendForTurn(state, sessionKey, session, sessions, queued); err != nil {
			activity.fail("agent_start")
			e.reportModelResumeFailure(state, queued, err)
			return false
		}
		e.activateAgentTurnCredential(state, queued.userID, queued.msgSessionKey)
		e.adoptQueuedFeedbackTurn(state, queued, session)

		queuedRichCardCopy := e.i18n.RichCardCopyForText(queued.content)
		e.i18n.DetectAndSet(queued.content)
		state.setTurnRichCardCopy(queued.messageID, queuedRichCardCopy)
		historyContext := e.prepareMessageContext(queued.platform, queued.replyCtx, session, state, queued.content, queued.messageID)
		if historyContext.Err != nil {
			activity.fail("prompt_send")
			finishMessageContextInput(state)
			return false
		}
		prompt := e.buildCapabilityPrompt(state, e.buildSenderPrompt(historyContext.Text, queued.userID, queued.userName, queued.msgPlatform, queued.msgSessionKey, queued.channelKey))

		state.mu.Lock()
		as := state.agentSession // capture under lock to avoid race with cleanup (mirrors #1436)
		turnAgent := state.agent
		state.mu.Unlock()
		if turnAgent == nil {
			turnAgent = e.agent
		}
		if as == nil || !as.Alive() {
			activity.fail("agent_start")
			finishMessageContextInput(state)
			e.send(queued.platform, queued.replyCtx, fmt.Sprintf(e.i18n.TForText(MsgError, queued.content), "agent session ended"))
			e.notifyDroppedQueuedMessages(state, fmt.Errorf("agent session ended"))
			state.mu.Lock()
			if state.deferredRestart != nil {
				state.restartAdmissionFenced = true
			}
			state.mu.Unlock()
			return false
		}

		drainEvents(as.Events())

		if !queued.chatRecovery.hadHistory() {
			session.AddHistory("user", queued.content)
		}
		if err := queued.chatRecovery.saveHistory(sessions); err != nil {
			activity.fail("prompt_send")
			queued.chatRecovery.finish()
			finishMessageContextInput(state)
			e.reply(queued.platform, queued.replyCtx, fmt.Sprintf(e.i18n.T(MsgError), recoveryError(err)))
			return false
		}

		sendDone := make(chan error, 1)
		go func() {
			if as == nil {
				finishMessageContextInput(state)
				sendDone <- fmt.Errorf("agent session became nil")
				return
			}
			overrides, err := e.prepareSessionTurnOverrides(turnAgent, sessions, session, as, queued.msgSessionKey, queued.answerProfile, queued.modelOverride, queued.reasoningEffortOverride, speedTier, queued.serviceTierOverride != "")
			if err != nil {
				finishMessageContextInput(state)
				sendDone <- err
				return
			}
			err = e.sendAgentTurnWithOverrides(turnAgent, as, prompt, append(append([]ImageAttachment(nil), queued.images...), historyContext.Images...), append(append([]FileAttachment(nil), queued.files...), historyContext.Files...), overrides, queued.chatRecovery)
			activity.sent(err)
			if err == nil {
				acceptMessageContext(session, sessions, historyContext)
			}
			finishMessageContextInput(state)
			sendDone <- err
		}()

		var stopTyping func()
		if ti, ok := queued.platform.(TypingIndicator); ok {
			stopTyping = ti.StartTyping(e.ctx, queued.replyCtx)
		}

		slog.Info("processing queued message", "session", sessionKey)
		e.processInteractiveEvents(state, session, sessions, sessionKey, queued.messageID, time.Now(), stopTyping, sendDone, queued.replyCtx)
	}
}

// ──────────────────────────────────────────────────────────────
// Command handling
// ──────────────────────────────────────────────────────────────

func (e *Engine) cmdPs(p Platform, msg *Message, args []string) {
	text := strings.TrimSpace(strings.Join(args, " "))
	if text == "" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPsEmpty))
		return
	}
	iKey := e.interactiveKeyForSessionKey(msg.SessionKey)
	e.interactiveMu.Lock()
	state, ok := e.interactiveStates[iKey]
	e.interactiveMu.Unlock()
	if !ok || state == nil || state.agentSession == nil || !state.agentSession.Alive() {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPsNoSession))
		return
	}
	state.mu.Lock()
	bindingMatches := e.interactiveStateMatchesPlatformBindingLocked(state, p)
	state.mu.Unlock()
	if !bindingMatches {
		e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgPreviousProcessing, msg.Content))
		return
	}
	// /ps is only meaningful as a supplement to a turn already in flight.
	// When the session is idle, injecting via agentSession.Send bypasses the
	// session lock and races with concurrent normal messages on the CLI's
	// stdin, so reject instead.
	_, sessions := e.sessionContextForKey(msg.SessionKey)
	if session := sessions.GetOrCreateActive(msg.SessionKey); !session.Busy() {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPsNoSession))
		return
	}
	// Sessions with a native steer capability route /ps through Steer so the
	// input is appended to the in-flight turn. A generic Send here would start
	// the NEXT turn on such backends — for Codex exec it would even launch a
	// concurrent `codex exec resume` racing the running turn (issue #27), so
	// steer-aware sessions never fall back to Send.
	if steerable, ok := state.agentSession.(SteerableSession); ok {
		state.steerMu.Lock()
		defer state.steerMu.Unlock()
		state.mu.Lock()
		restartFenced := state.restartAdmissionFenced
		bindingMatches := e.interactiveStateMatchesPlatformBindingLocked(state, p)
		state.mu.Unlock()
		if restartFenced {
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgRestarting, msg.Content))
			return
		}
		if !bindingMatches {
			e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgPreviousProcessing, msg.Content))
			return
		}
		// Rich-card mode: the successor card replying to the /ps message is
		// itself the acknowledgement, replacing the plain "P.S. delivered"
		// text so the sender gets exactly one feedback surface (issue #27).
		cardHandle, cardCopy := e.beginSteerPresentation(p, msg.ReplyCtx, text)
		err := steerable.Steer(text, nil, nil)
		switch {
		case err == nil:
			session := sessions.GetOrCreateActive(msg.SessionKey)
			session.AddHistory("user", text)
			sessions.Save()
			committed := e.commitSteerPresentation(iKey, steerHandoff{
				feedbackText:      text,
				messageID:         msg.MessageID,
				platform:          p,
				replyCtx:          msg.ReplyCtx,
				cardHandle:        cardHandle,
				richCardCopy:      cardCopy,
				hasRichCardCopy:   true,
				content:           text,
				userID:            msg.UserID,
				userMessageTimeMs: msg.UserMessageTimeMs,
			})
			switch {
			case committed && cardHandle != nil:
				// Successor card is the acknowledgement.
			case committed:
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPsSent))
			default:
				// Turn finalized during the steer RPC; the answer went to the
				// original card and already incorporates this input.
				body := e.i18n.T(MsgSteerMergedCompleted)
				if !e.patchSteerCard(p, cardHandle, CardStatusRedirected, "redirected", body, cardCopy) {
					e.reply(p, msg.ReplyCtx, body)
				}
			}
		case errors.Is(err, ErrSteerUnsupported):
			if !e.patchSteerCard(p, cardHandle, CardStatusError, "error", e.i18n.T(MsgSteerUnsupportedBackend), cardCopy) {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSteerUnsupportedBackend))
			}
		case errors.Is(err, ErrSteerNoActiveTurn), errors.Is(err, ErrSteerTurnMismatch):
			// Definitive: nothing was delivered. /ps means "supplement the
			// task currently running", so do not silently queue a new turn.
			if !e.patchSteerCard(p, cardHandle, CardStatusError, "error", e.i18n.T(MsgSteerTurnGone), cardCopy) {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSteerTurnGone))
			}
		case errors.Is(err, ErrSteerOutcomeUnknown):
			slog.Warn("ps: steer outcome unknown", "error", err)
			if !e.patchSteerCard(p, cardHandle, CardStatusError, "error", e.i18n.T(MsgSteerOutcomeUnknown), cardCopy) {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSteerOutcomeUnknown))
			}
		default:
			slog.Error("ps: steer failed", "error", err)
			if !e.patchSteerCard(p, cardHandle, CardStatusError, "error", e.i18n.T(MsgPsSendFailed), cardCopy) {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPsSendFailed))
			}
		}
		return
	}
	// Legacy path: persistent-process agents treat a mid-turn Send as
	// supplemental stdin input to the current turn. Identity is fail-closed
	// while Send is in flight: if Send blocks while the Agent already acts on
	// the supplement, a privileged local API call cannot inherit the previous
	// user's authorization. A newer native steer wins instead of being
	// overwritten when this Send returns.
	state.steerMu.Lock()
	state.mu.Lock()
	if state.restartAdmissionFenced {
		state.mu.Unlock()
		state.steerMu.Unlock()
		e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgRestarting, msg.Content))
		return
	}
	if !e.interactiveStateMatchesPlatformBindingLocked(state, p) {
		state.mu.Unlock()
		state.steerMu.Unlock()
		e.reply(p, msg.ReplyCtx, e.i18n.TForText(MsgPreviousProcessing, msg.Content))
		return
	}
	previousUserID := state.currentUserID
	state.currentUserID = ""
	state.mu.Unlock()
	state.steerMu.Unlock()

	err := state.agentSession.Send(text, nil, nil)
	state.steerMu.Lock()
	state.mu.Lock()
	if state.currentUserID == "" {
		if err == nil {
			state.currentUserID = msg.UserID
		} else {
			state.currentUserID = previousUserID
		}
	}
	state.mu.Unlock()
	state.steerMu.Unlock()
	if err != nil {
		slog.Error("ps: send failed", "error", err)
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPsSendFailed))
		return
	}
	e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPsSent))
}

// matchPrefix finds a unique command matching the given prefix.
// Returns the command id or "" if no match / ambiguous.
func matchPrefix(prefix string, candidates []builtinCommandDefinition) string {
	// Exact match first
	for _, c := range candidates {
		if prefix == c.id {
			return c.id
		}
		for _, alias := range c.aliases {
			if prefix == alias {
				return c.id
			}
		}
	}
	// Prefix match
	var matched string
	for _, c := range candidates {
		matches := strings.HasPrefix(c.id, prefix)
		if !matches {
			for _, alias := range c.aliases {
				if strings.HasPrefix(alias, prefix) {
					matches = true
					break
				}
			}
		}
		if !matches {
			continue
		}
		if matched != "" && matched != c.id {
			return "" // ambiguous
		}
		matched = c.id
	}
	return matched
}

// matchSubCommand does prefix matching against a flat list of subcommand names.
func matchSubCommand(input string, candidates []string) string {
	for _, c := range candidates {
		if input == c {
			return c
		}
	}
	var matched string
	for _, c := range candidates {
		if strings.HasPrefix(c, input) {
			if matched != "" {
				return input // ambiguous → return raw input (will hit default)
			}
			matched = c
		}
	}
	if matched != "" {
		return matched
	}
	return input
}

// splitCommandArgs splits a command string into tokens, respecting single- and
// double-quoted groups so paths like "/workspace bind '/my path/foo'" work
// correctly (#1211). Quotes are stripped from the resulting tokens.
func splitCommandArgs(s string) []string {
	var tokens []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	for _, c := range s {
		switch {
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case unicode.IsSpace(rune(c)) && !inSingle && !inDouble:
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(c)
		}
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func isNewCommand(raw string) bool {
	parts := splitCommandArgs(raw)
	if len(parts) == 0 {
		return false
	}
	cmd := strings.ToLower(strings.TrimPrefix(parts[0], "/"))
	return matchPrefix(cmd, builtinCommands) == "new"
}

// commandRemainder returns everything after the command token without
// tokenizing or stripping quotes. For `/new`, the remainder is user prose, not
// command arguments, so preserving whitespace inside the prompt matters.
func commandRemainder(raw string) string {
	trimmed := strings.TrimSpace(raw)
	idx := strings.IndexFunc(trimmed, unicode.IsSpace)
	if idx < 0 {
		return ""
	}
	return strings.TrimSpace(trimmed[idx:])
}

func (e *Engine) handleCommand(p Platform, msg *Message, raw string) bool {
	parts := splitCommandArgs(raw)
	cmd := strings.ToLower(strings.TrimPrefix(parts[0], "/"))
	args := parts[1:]

	cmdID := matchPrefix(cmd, builtinCommands)

	// Resolve effective disabled commands: role-based if available, else project-level
	e.userRolesMu.RLock()
	disabledCmds := e.disabledCmds
	urm := e.userRoles
	e.userRolesMu.RUnlock()
	if urm != nil {
		if role := urm.ResolveRole(msg.UserID); role != nil {
			disabledCmds = role.DisabledCmds
		}
	}

	if cmdID != "" && disabledCmds[cmdID] {
		slog.Info("audit: command_blocked",
			"user_id", msg.UserID, "platform", msg.Platform,
			"project", e.name, "command", cmdID, "reason", "disabled")
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandDisabled), "/"+cmdID))
		return true
	}

	if cmdID != "" && isPrivilegedCommandInvocation(cmdID, args) && !e.isAdmin(msg.UserID) {
		slog.Info("audit: command_blocked",
			"user_id", msg.UserID, "platform", msg.Platform,
			"project", e.name, "command", cmdID, "reason", "unauthorized")
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgAdminRequired), "/"+cmdID))
		return true
	}

	// Shell owns admission for both /shell and the ! shorthand.
	if !updateControlCommand(cmdID) && cmdID != "shell" {
		finishWork, err := e.beginUpdateWork()
		if err != nil {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgUpdateAdmissionClosed))
			return true
		}
		defer finishWork()
	}

	// A switch can complete between receipt and command admission. After
	// admission, management switches remain fenced through command cleanup.
	if guard := msg.sessionGuard; guard != nil && !guard.current(e.sessions, msg.SessionKey) {
		guard.reject()
		return true
	}
	if cmdID != "" {
		slog.Info("audit: command_executed",
			"user_id", msg.UserID, "platform", msg.Platform,
			"project", e.name, "command", cmdID)
	}

	switch cmdID {
	case "new":
		return e.cmdNew(p, msg, commandRemainder(raw))
	case "list":
		e.cmdList(p, msg, args)
	case "switch":
		e.cmdSwitch(p, msg, args)
	case "name":
		e.cmdName(p, msg, args)
	case "current":
		e.cmdCurrent(p, msg)
	case "status":
		e.cmdStatus(p, msg)
	case "usage":
		e.cmdUsage(p, msg)
	case "history":
		e.cmdHistory(p, msg, args)
	case "allow":
		e.cmdAllow(p, msg, args)
	case "model":
		e.cmdModel(p, msg, args)
	case "reasoning":
		e.cmdReasoning(p, msg, args)
	case "speed":
		e.cmdSpeed(p, msg, args)
	case "mode":
		e.cmdMode(p, msg, args)
	case "lang":
		e.cmdLang(p, msg, args)
	case "quiet":
		e.cmdQuiet(p, msg, args)
	case "feedback":
		e.cmdFeedback(p, msg, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "/feedback")))
	case "provider":
		e.cmdProvider(p, msg, args)
	case "memory":
		e.cmdMemory(p, msg, args)
	case "cron":
		e.cmdCron(p, msg, args)
	case "timer":
		e.cmdTimer(p, msg, args)
	case "heartbeat":
		e.cmdHeartbeat(p, msg, args)
	case "compress":
		e.cmdCompress(p, msg)
	case "stop":
		e.cmdStop(p, msg)
	case "cancel":
		e.cmdCancel(p, msg)
	case "help":
		e.cmdHelp(p, msg)
	case "start":
		e.cmdStart(p, msg)
	case "version":
		e.reply(p, msg.ReplyCtx, VersionInfo)
	case "commands":
		e.cmdCommands(p, msg, args)
	case "skills":
		e.cmdSkills(p, msg)
	case "config":
		e.cmdConfig(p, msg, args)
	case "permissions":
		if !msg.IsDirect || len(args) != 0 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPermissionPrivate))
			return true
		}
		ax, screen, known := macpermissions.Status()
		state := func(allowed bool) string {
			if !known {
				return "?"
			}
			if allowed {
				return "✓"
			}
			return "–"
		}
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgPermissionReport, state(ax), state(screen), identity.Command()))
	case "doctor":
		e.cmdDoctor(p, msg)
	case "upgrade":
		e.cmdUpgrade(p, msg, args)
	case "restart":
		e.cmdRestart(p, msg)
	case "alias":
		e.cmdAlias(p, msg, args)
	case "delete":
		e.cmdDelete(p, msg, args)
	case "bind":
		e.cmdBind(p, msg, args)
	case "search":
		e.cmdSearch(p, msg, args)
	case "shell":
		e.cmdShell(p, msg, raw)
	case "diff":
		e.cmdDiff(p, msg, raw)
	case "show":
		e.cmdShow(p, msg, args)
	case "dir":
		e.cmdDir(p, msg, args)
	case "tts":
		e.cmdTTS(p, msg, args)
	case "workspace":
		if !e.multiWorkspace {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsNotEnabled))
			return true
		}
		e.handleWorkspaceCommand(p, msg, args)
		return true
	case "whoami":
		e.cmdWhoami(p, msg)
	case "web":
		e.cmdWeb(p, msg, args)
	case "ps":
		e.cmdPs(p, msg, args)
	default:
		if custom, ok := e.commands.Resolve(cmd); ok {
			if disabledCmds[strings.ToLower(custom.Name)] {
				slog.Info("audit: command_blocked",
					"user_id", msg.UserID, "platform", msg.Platform,
					"project", e.name, "command", custom.Name, "reason", "disabled")
				e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandDisabled), "/"+custom.Name))
				return true
			}
			slog.Info("audit: command_executed",
				"user_id", msg.UserID, "platform", msg.Platform,
				"project", e.name, "command", custom.Name, "type", "custom")
			e.executeCustomCommand(p, msg, custom, args)
			return true
		}
		if skill := e.skills.Resolve(cmd); skill != nil {
			if disabledCmds[strings.ToLower(skill.Name)] {
				slog.Info("audit: command_blocked",
					"user_id", msg.UserID, "platform", msg.Platform,
					"project", e.name, "command", skill.Name, "reason", "disabled")
				e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandDisabled), "/"+skill.Name))
				return true
			}
			slog.Info("audit: command_executed",
				"user_id", msg.UserID, "platform", msg.Platform,
				"project", e.name, "command", skill.Name, "type", "skill")
			e.executeSkill(p, msg, skill, args)
			return true
		}
		// Not a codex-on-lark command — notify user, then fall through to agent.
		// The feedback hint turns "this doesn't exist" into a reporting path.
		e.send(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgUnknownCommand), "/"+cmd)+e.feedbackHint())
		return false
	}
	return true
}

func (e *Engine) handleWorkspaceCommand(p Platform, msg *Message, args []string) {
	channelID := effectiveChannelID(msg)
	channelKey := effectiveWorkspaceChannelKey(msg)
	projectKey := "project:" + e.name
	resolveChannelName := func() func() string {
		resolved := false
		channelName := ""
		return func() string {
			if resolved {
				return channelName
			}
			resolved = true
			if resolver, ok := p.(ChannelNameResolver); ok {
				channelName, _ = resolver.ResolveChannelName(channelID)
			}
			return channelName
		}
	}()
	replyWorkspaceInfo := func(b *WorkspaceBinding, bindingKey string) {
		if bindingKey == sharedWorkspaceBindingsKey {
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsInfoShared, b.Workspace, b.BoundAt.Format(time.RFC3339)))
			return
		}
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsInfo, b.Workspace, b.BoundAt.Format(time.RFC3339)))
	}
	routeWorkspace := func(bindingKey string, pathParts []string, usageKey, successKey MsgKey) bool {
		routePath := strings.TrimSpace(strings.Join(pathParts, " "))
		if routePath == "" {
			e.reply(p, msg.ReplyCtx, e.i18n.T(usageKey))
			return false
		}
		if !filepath.IsAbs(routePath) {
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsRouteAbsoluteRequired, routePath))
			return false
		}

		info, err := os.Stat(routePath)
		if err != nil {
			if os.IsNotExist(err) {
				e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsRouteNotFound, routePath))
			} else {
				e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
			}
			return false
		}
		if !info.IsDir() {
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsRouteNotDirectory, routePath))
			return false
		}

		normalizedPath := normalizeWorkspacePath(routePath)
		e.workspaceBindings.Bind(bindingKey, channelKey, resolveChannelName(), normalizedPath)
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(successKey, normalizedPath))
		return true
	}
	bindWorkspace := func(bindingKey, wsName string, successKey MsgKey) bool {
		wsPath := filepath.Join(e.baseDir, wsName)

		// Check if workspace directory exists
		if _, err := os.Stat(wsPath); os.IsNotExist(err) {
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsBindNotFound, wsName))
			return false
		}

		e.workspaceBindings.Bind(bindingKey, channelKey, resolveChannelName(), normalizeWorkspacePath(wsPath))
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(successKey, wsName))
		return true
	}
	initWorkspace := func(bindingKey, target string, successKey MsgKey) bool {
		// Support local directory paths (absolute or relative to baseDir).
		if e.workspaceInitAllowLocalPaths && looksLikeLocalDir(target) {
			dirPath, err := resolveLocalDirPath(target, e.baseDir)
			if err != nil {
				e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsInitDirNotFound, target))
				return false
			}
			info, statErr := os.Stat(dirPath)
			if statErr != nil || !info.IsDir() {
				e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsInitDirNotFound, target))
				return false
			}
			e.workspaceBindings.Bind(bindingKey, channelKey, resolveChannelName(), normalizeWorkspacePath(dirPath))
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsBindSuccess, dirPath))
			return true
		}
		if !e.workspaceInitAllowLocalPaths && looksLikeLocalDir(target) && !looksLikeGitURL(target) {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsInitLocalPathsDisabled))
			return false
		}

		if !looksLikeGitURL(target) {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsInitInvalidTarget))
			return false
		}

		repoName := extractRepoName(target)
		cloneTo := filepath.Join(e.baseDir, repoName)

		if _, err := os.Stat(cloneTo); err == nil {
			e.workspaceBindings.Bind(bindingKey, channelKey, resolveChannelName(), normalizeWorkspacePath(cloneTo))
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(successKey, cloneTo))
			return true
		}

		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsCloneProgress, target))

		if err := gitClone(target, cloneTo); err != nil {
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsCloneFailed, err))
			return false
		}

		e.workspaceBindings.Bind(bindingKey, channelKey, resolveChannelName(), normalizeWorkspacePath(cloneTo))
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(successKey, cloneTo))
		return true
	}
	listBindings := func(bindingKey string, emptyKey, titleKey MsgKey) {
		bindings := e.workspaceBindings.ListByProject(bindingKey)
		if len(bindings) == 0 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(emptyKey))
			return
		}
		var sb strings.Builder
		sb.WriteString(e.i18n.T(titleKey) + "\n")
		for chID, b := range bindings {
			name := b.ChannelName
			if name == "" {
				name = chID
			}
			fmt.Fprintf(&sb, "• #%s → `%s`\n", name, b.Workspace)
		}
		e.reply(p, msg.ReplyCtx, sb.String())
	}

	subCmd := ""
	if len(args) > 0 {
		subCmd = matchSubCommand(args[0], []string{"init", "bind", "route", "unbind", "list", "shared"})
	}

	switch subCmd {
	case "":
		b, bindingKey, usable := e.lookupEffectiveWorkspaceBinding(channelKey)
		if !usable {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsNoBinding))
		} else {
			replyWorkspaceInfo(b, bindingKey)
		}

	case "bind":
		if len(args) < 2 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsBindUsage))
			return
		}
		bindWorkspace(projectKey, args[1], MsgWsBindSuccess)

	case "route":
		if len(args) < 2 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsRouteUsage))
			return
		}
		routeWorkspace(projectKey, args[1:], MsgWsRouteUsage, MsgWsRouteSuccess)

	case "init":
		if len(args) < 2 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsInitUsage))
			return
		}
		initWorkspace(projectKey, args[1], MsgWsCloneSuccess)

	case "shared":
		sharedSubCmd := ""
		if len(args) > 1 {
			sharedSubCmd = matchSubCommand(args[1], []string{"init", "bind", "route", "unbind", "list"})
		}
		switch sharedSubCmd {
		case "":
			b := e.workspaceBindings.Lookup(sharedWorkspaceBindingsKey, channelKey)
			if b == nil {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsSharedNoBinding))
			} else {
				replyWorkspaceInfo(b, sharedWorkspaceBindingsKey)
			}
			return
		case "bind":
			if len(args) < 3 {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsSharedUsage))
				return
			}
			bindWorkspace(sharedWorkspaceBindingsKey, args[2], MsgWsSharedBindSuccess)
			return
		case "route":
			if len(args) < 3 {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsSharedUsage))
				return
			}
			routeWorkspace(sharedWorkspaceBindingsKey, args[2:], MsgWsSharedUsage, MsgWsSharedRouteSuccess)
			return
		case "init":
			if len(args) < 3 {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsSharedUsage))
				return
			}
			initWorkspace(sharedWorkspaceBindingsKey, args[2], MsgWsSharedBindSuccess)
			return
		case "unbind":
			if e.workspaceBindings.Lookup(sharedWorkspaceBindingsKey, channelKey) == nil {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsSharedNoBinding))
				return
			}
			e.workspaceBindings.Unbind(sharedWorkspaceBindingsKey, channelKey)
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsSharedUnbindSuccess))
			return
		case "list":
			listBindings(sharedWorkspaceBindingsKey, MsgWsSharedListEmpty, MsgWsSharedListTitle)
			return
		default:
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsSharedUsage))
			return
		}

	case "unbind":
		if e.workspaceBindings.Lookup(projectKey, channelKey) == nil {
			if e.workspaceBindings.Lookup(sharedWorkspaceBindingsKey, channelKey) != nil {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsSharedOnlyHint))
			} else {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsNoBinding))
			}
			return
		}
		e.workspaceBindings.Unbind(projectKey, channelKey)
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsUnbindSuccess))

	case "list":
		listBindings(projectKey, MsgWsListEmpty, MsgWsListTitle)

	default:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsUsage))
	}
}

// cmdNew resets the active session. It returns true when the command is fully
// consumed. When prompt or another message payload is present, it places the
// prompt back on msg and returns false so handleMessage processes that same
// inbound message as the first turn of the fresh session.
func (e *Engine) cmdNew(p Platform, msg *Message, prompt string) bool {
	_, sessions, interactiveKey, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return true
	}

	slog.Info("cmdNew: cleaning up old session", "session_key", msg.SessionKey)
	e.cleanupInteractiveState(interactiveKey)
	slog.Info("cmdNew: cleanup done, creating new session", "session_key", msg.SessionKey)

	// Clear old session's agent session ID so it cannot be resumed
	old := sessions.GetOrCreateActive(msg.SessionKey)
	old.SetAgentSessionID("", "")
	old.ClearHistory()
	sessions.Save()

	fresh := sessions.NewSession(msg.SessionKey, "")
	msg.sessionGuard.selected(fresh, "new")
	prompt = strings.TrimSpace(prompt)
	hasFollowUpPayload := prompt != "" || msg.ExtraContent != "" || len(msg.Images) > 0 ||
		len(msg.Files) > 0 || msg.Location != nil
	if hasFollowUpPayload {
		msg.Content = prompt
		return false
	}

	e.reply(p, msg.ReplyCtx, e.i18n.T(MsgNewSessionCreated))
	return true
}

// applySessionFilter conditionally filters agent sessions based on the
// filter_external_sessions config. When disabled (default), all sessions are
// returned. When enabled, only sessions tracked by codex-on-lark are shown.
func (e *Engine) applySessionFilter(sessions []AgentSessionInfo, sm *SessionManager) []AgentSessionInfo {
	if !e.filterExternalSessions {
		return sessions
	}
	return filterOwnedSessions(sessions, sm.KnownAgentSessionIDs())
}

// filterOwnedSessions removes agent sessions that are not tracked by codex-on-lark's
// session manager. This prevents external CLI sessions in the same work_dir from
// appearing in /list, /switch, /delete, etc. If the session manager has no tracked
// agent sessions at all (e.g. first run), all sessions are returned unfiltered.
func filterOwnedSessions(sessions []AgentSessionInfo, known map[string]struct{}) []AgentSessionInfo {
	if len(known) == 0 {
		return sessions
	}
	filtered := make([]AgentSessionInfo, 0, len(sessions))
	for _, s := range sessions {
		if _, ok := known[s.ID]; ok {
			filtered = append(filtered, s)
		}
	}
	return filtered
}

const listPageSize = 20

// dirCardPageSize is the max directory history rows per card page (Feishu / other card UIs).
const dirCardPageSize = 20

func (e *Engine) cmdList(p Platform, msg *Message, args []string) {
	agent, sessions, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	if !supportsCards(p) {
		agentSessions, err := agent.ListSessions(e.ctx)
		if err != nil {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgListError), err))
			return
		}
		agentSessions = e.applySessionFilter(agentSessions, sessions)
		if len(agentSessions) == 0 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgListEmpty))
			return
		}

		total := len(agentSessions)
		totalPages := (total + listPageSize - 1) / listPageSize

		page := 1
		if len(args) > 0 {
			if n, err := strconv.Atoi(args[0]); err == nil && n > 0 {
				page = n
			}
		}
		if page > totalPages {
			page = totalPages
		}

		start := (page - 1) * listPageSize
		end := start + listPageSize
		if end > total {
			end = total
		}

		agentName := agent.Name()
		activeSession := sessions.GetOrCreateActive(msg.SessionKey)
		activeAgentID := activeSession.GetAgentSessionID()

		var sb strings.Builder
		if totalPages > 1 {
			fmt.Fprintf(&sb, e.i18n.T(MsgListTitlePaged), agentName, total, page, totalPages)
		} else {
			fmt.Fprintf(&sb, e.i18n.T(MsgListTitle), agentName, total)
		}
		for i := start; i < end; i++ {
			s := agentSessions[i]
			marker := "◻"
			if s.ID == activeAgentID {
				marker = "▶"
			}
			displayName := sessions.GetSessionName(s.ID)
			if displayName != "" {
				displayName = "📌 " + displayName
			} else {
				displayName = strings.ReplaceAll(s.Summary, "\n", " ")
				displayName = strings.Join(strings.Fields(displayName), " ")
				if displayName == "" {
					displayName = "(empty)"
				}
				if len([]rune(displayName)) > 40 {
					displayName = string([]rune(displayName)[:40]) + "…"
				}
			}
			fmt.Fprintf(&sb, "%s **%d.** %s · **%d** msgs · %s\n",
				marker, i+1, displayName, s.MessageCount, s.ModifiedAt.Format("01-02 15:04"))
		}
		if totalPages > 1 {
			fmt.Fprintf(&sb, e.i18n.T(MsgListPageHint), page, totalPages)
		}
		sb.WriteString(e.i18n.T(MsgListSwitchHint))
		e.reply(p, msg.ReplyCtx, sb.String())
		return
	}

	page := 1
	if len(args) > 0 {
		if n, err := strconv.Atoi(args[0]); err == nil && n > 0 {
			page = n
		}
	}
	card, err := e.renderListCard(msg.SessionKey, page)
	if err != nil {
		e.reply(p, msg.ReplyCtx, err.Error())
		return
	}
	e.replyWithCard(p, msg.ReplyCtx, card)
}

func (e *Engine) cmdSwitch(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, "Usage: /switch <number | id_prefix | name>")
		return
	}
	query := strings.TrimSpace(strings.Join(args, " "))

	slog.Info("cmdSwitch: listing agent sessions", "session_key", msg.SessionKey)
	agent, sessions, interactiveKey, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}
	agentSessions, err := agent.ListSessions(e.ctx)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
		return
	}
	agentSessions = e.applySessionFilter(agentSessions, sessions)

	matched := e.matchSession(agentSessions, sessions, query)
	if matched == nil {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgSwitchNoMatch), query))
		return
	}

	slog.Info("cmdSwitch: cleaning up old session", "session_key", msg.SessionKey)
	e.cleanupInteractiveState(interactiveKey)
	slog.Info("cmdSwitch: cleanup done", "session_key", msg.SessionKey)

	// NOTE: Do NOT call session.ClearHistory() on the returned Session.
	// When switching back to a known agent_session_id, SwitchToAgentSession
	// returns the *existing* Session object whose History reflects the
	// original conversation; wiping it makes /history return empty after a
	// /switch round-trip. When SwitchToAgentSession creates a fresh Session
	// (no prior match), History is already nil, so preserving is a no-op.
	selected := sessions.SwitchToAgentSession(msg.SessionKey, matched.ID, agent.Name(), matched.Summary)
	msg.sessionGuard.selected(selected, "switch")

	shortID := matched.ID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	displayName := sessions.GetSessionName(matched.ID)
	if displayName == "" {
		displayName = matched.Summary
	}
	e.reply(p, msg.ReplyCtx,
		e.i18n.Tf(MsgSwitchSuccess, displayName, shortID, matched.MessageCount))
}

// matchSession resolves a user query to an agent session. Priority:
//  1. Numeric index (1-based, matching /list output)
//  2. Exact custom name match (case-insensitive)
//  3. Session ID prefix match
//  4. Custom name prefix match (case-insensitive)
//  5. Summary substring match (case-insensitive)
func (e *Engine) matchSession(sessions []AgentSessionInfo, manager *SessionManager, query string) *AgentSessionInfo {
	if len(sessions) == 0 {
		return nil
	}

	// 1. Numeric index
	if idx, err := strconv.Atoi(query); err == nil && idx >= 1 && idx <= len(sessions) {
		return &sessions[idx-1]
	}

	queryLower := strings.ToLower(query)

	// 2. Exact custom name match
	for i := range sessions {
		name := manager.GetSessionName(sessions[i].ID)
		if name != "" && strings.ToLower(name) == queryLower {
			return &sessions[i]
		}
	}

	// 3. Session ID prefix match
	for i := range sessions {
		if strings.HasPrefix(sessions[i].ID, query) {
			return &sessions[i]
		}
	}

	// 4. Custom name prefix match
	for i := range sessions {
		name := manager.GetSessionName(sessions[i].ID)
		if name != "" && strings.HasPrefix(strings.ToLower(name), queryLower) {
			return &sessions[i]
		}
	}

	// 5. Summary substring match
	for i := range sessions {
		if sessions[i].Summary != "" && strings.Contains(strings.ToLower(sessions[i].Summary), queryLower) {
			return &sessions[i]
		}
	}

	return nil
}

func (e *Engine) commandWorkDir(agent Agent, msg *Message) string {
	if switcher, ok := agent.(WorkDirSwitcher); ok {
		if wd := strings.TrimSpace(switcher.GetWorkDir()); wd != "" {
			return normalizeWorkspacePath(wd)
		}
	}
	if e.multiWorkspace {
		channelKey := effectiveWorkspaceChannelKey(msg)
		if b, _, usable := e.lookupEffectiveWorkspaceBinding(channelKey); usable {
			return normalizeWorkspacePath(b.Workspace)
		}
	}
	if wd, ok := agent.(interface{ GetWorkDir() string }); ok {
		if dir := strings.TrimSpace(wd.GetWorkDir()); dir != "" {
			return normalizeWorkspacePath(dir)
		}
	}
	if wd, ok := e.agent.(interface{ GetWorkDir() string }); ok {
		if dir := strings.TrimSpace(wd.GetWorkDir()); dir != "" {
			return normalizeWorkspacePath(dir)
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		return normalizeWorkspacePath(cwd)
	}
	return ""
}

func replyFooterModel(session AgentSession, agent Agent) string {
	if session != nil {
		if getter, ok := session.(interface{ GetModel() string }); ok {
			if model := strings.TrimSpace(getter.GetModel()); model != "" {
				return model
			}
		}
	}
	if getter, ok := agent.(interface{ GetModel() string }); ok {
		return strings.TrimSpace(getter.GetModel())
	}
	return ""
}

func replyFooterReasoningEffort(session AgentSession, agent Agent) string {
	if session != nil {
		if getter, ok := session.(interface{ GetReasoningEffort() string }); ok {
			if effort := strings.TrimSpace(getter.GetReasoningEffort()); effort != "" {
				return effort
			}
		}
	}
	if getter, ok := agent.(interface{ GetReasoningEffort() string }); ok {
		return strings.TrimSpace(getter.GetReasoningEffort())
	}
	return ""
}

// composeStatusFooter renders the reply footer shown under a finished reply:
// "<model> · effort:<effort> · ⏱ <elapsed>". Elapsed time is measured from
// the start of this turn until its final response is ready for delivery. Plain
// replies and rich-card completion paths share this value.
func (e *Engine) composeStatusFooter(agent Agent, session AgentSession, elapsed time.Duration, copy ReplyFooterDurationCopy) string {
	if !e.replyFooterEnabled {
		return ""
	}
	var parts []string
	if model := replyFooterModel(session, agent); model != "" {
		parts = append(parts, model)
	}
	if effort := replyFooterReasoningEffort(session, agent); effort != "" {
		parts = append(parts, "effort:"+effort)
	}
	parts = append(parts, "⏱ "+formatReplyFooterDuration(elapsed, copy))
	return strings.Join(parts, " · ")
}

func formatReplyFooterDuration(d time.Duration, copy ReplyFooterDurationCopy) string {
	if d < 0 {
		d = 0
	}
	defaults := replyFooterDurationCopyForLanguage(LangEnglish)
	if copy.LessThanSecond == "" {
		copy.LessThanSecond = defaults.LessThanSecond
	}
	if copy.SecondsFormat == "" {
		copy.SecondsFormat = defaults.SecondsFormat
	}
	if copy.MinutesFormat == "" {
		copy.MinutesFormat = defaults.MinutesFormat
	}
	if copy.HoursFormat == "" {
		copy.HoursFormat = defaults.HoursFormat
	}
	if d < time.Second {
		return copy.LessThanSecond
	}

	switch {
	case d < time.Minute:
		d = d.Round(100 * time.Millisecond)
	case d < time.Hour:
		d = d.Round(time.Second)
	default:
		d = d.Round(time.Minute)
	}

	switch {
	case d < time.Minute:
		return fmt.Sprintf(copy.SecondsFormat, d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf(copy.MinutesFormat, int(d/time.Minute), int(d%time.Minute/time.Second))
	default:
		return fmt.Sprintf(copy.HoursFormat, int(d/time.Hour), int(d%time.Hour/time.Minute))
	}
}

func sendChunksWithStatusFooter(ctx context.Context, p Platform, replyCtx any, body, statusFooter string, sendFn func(Platform, any, string) error) bool {
	chunks := SplitMessageCodeFenceAware(body, maxPlatformMessageLen)
	for i, chunk := range chunks {
		isLast := i == len(chunks)-1
		if isLast && statusFooter != "" {
			if sfs, ok := p.(StatusFooterSender); ok {
				if err := sfs.SendWithStatusFooter(ctx, replyCtx, chunk, statusFooter); err == nil {
					continue
				} else {
					slog.Warn("SendWithStatusFooter failed, falling back to inline footer", "error", err)
				}
			}
			chunk = appendReplyFooter(chunk, statusFooter)
		}
		if err := sendFn(p, replyCtx, chunk); err != nil {
			return false
		}
	}
	return true
}

// postPermissionPreviewSegment removes a previously delivered legacy-preview
// prefix when exact equality or streamed suffix evidence proves EventResult
// contains the aggregate turn. A final-only result can coincidentally start
// with the same bytes as the earlier prefix; retaining it is safer than
// truncating user-visible content.
func postPermissionPreviewSegment(fullResponse, deliveredPrefix, streamedSuffix string) (string, bool) {
	if deliveredPrefix == "" {
		return fullResponse, false
	}
	if streamedSuffix == "" {
		// Terminal response cleanup trims trailing whitespace before this helper,
		// while the already-visible preview retains it. Treat that canonical form
		// as the same aggregate prefix, not as a new assistant message.
		if fullResponse == deliveredPrefix || fullResponse == strings.TrimRight(deliveredPrefix, "\n ") {
			return "", true
		}
		return fullResponse, false
	}
	if fullResponse == streamedSuffix {
		return fullResponse, false
	}
	if !strings.HasPrefix(fullResponse, deliveredPrefix) {
		return fullResponse, false
	}
	finalSegment := strings.TrimPrefix(fullResponse, deliveredPrefix)
	if !strings.HasPrefix(finalSegment, streamedSuffix) {
		return fullResponse, false
	}
	return finalSegment, true
}

func appendReplyFooter(content, footer string) string {
	if footer == "" {
		return content
	}
	content = strings.TrimRight(content, "\n")
	last30 := content
	if len(last30) > 30 {
		last30 = last30[len(last30)-30:]
	}
	slog.Debug("appendReplyFooter", "content_len", len(content), "footer", footer, "content_last30", last30)
	if content == "" {
		return "*" + footer + "*"
	}
	return content + "\n\n*" + footer + "*"
}

func appendPlainTextReplyFooter(content, footer string) string {
	if footer == "" {
		return content
	}
	content = strings.TrimRight(content, "\n")
	if content == "" {
		return footer
	}
	return content + "\n\n" + footer
}

func (e *Engine) cmdShow(p Platform, msg *Message, args []string) {
	rawRef := strings.TrimSpace(strings.Join(args, " "))
	if rawRef == "" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgShowUsage))
		return
	}

	agent, _, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}
	workDir := e.commandWorkDir(agent, msg)
	req, err := buildReferenceViewRequest(rawRef, workDir)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgShowParseError, rawRef))
		return
	}
	content, err := renderReferenceView(req)
	if err != nil {
		switch {
		case strings.Contains(err.Error(), "path does not exist"):
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgShowNotFound, rawRef))
		case strings.Contains(err.Error(), "directory reference cannot carry a location"):
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgShowDirWithLocation, rawRef))
		default:
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgShowReadFailed, err))
		}
		return
	}
	e.reply(p, msg.ReplyCtx, content)
}

// quickFinishTimeout is how long to wait before assuming the command is long-running.
const quickFinishTimeout = 500 * time.Millisecond

// shellExecCommand builds an exec.Cmd for running command via the given shell.
// For PowerShell/pwsh, extra flags (-NoProfile, -ExecutionPolicy Bypass) are
// added automatically. If shellProfile is non-empty, it is prepended to the command
// with a newline separator (useful for sourcing shell profiles).
func shellExecCommand(ctx context.Context, shell, flag, shellProfile, command string) *exec.Cmd {
	if shellProfile != "" {
		command = shellProfile + "\n" + command
	}
	base := strings.ToLower(filepath.Base(shell))
	if strings.HasPrefix(base, "powershell") || strings.HasPrefix(base, "pwsh") {
		return exec.CommandContext(ctx, shell, "-NoProfile", "-ExecutionPolicy", "Bypass", flag, command)
	}
	return exec.CommandContext(ctx, shell, flag, command)
}

func defaultShell() string {
	if runtime.GOOS == "windows" {
		return "powershell.exe"
	}
	return "sh"
}

func defaultShellFlag() string {
	if runtime.GOOS == "windows" {
		return "-Command"
	}
	return "-c"
}

// runShellWithProgress executes a shell command with live progress feedback.
// Strategy: start the command, wait 500ms. If it finishes within that window,
// just send the result directly (no intermediate messages). If it's still running,
// send a progress message and keep updating until completion.
func (e *Engine) runShellWithProgress(p Platform, replyCtx any, command string, workDir string, timeout time.Duration, maxOutput int) error {
	cmdLabel := truncateStr(command, 60)

	ctx, cancel := context.WithTimeout(e.ctx, timeout)
	defer cancel()

	cmd := shellExecCommand(ctx, e.shell, e.shellFlag, e.shellProfile, command)
	cmd.Dir = workDir

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		errMsg := fmt.Sprintf("failed to start command: %v", err)
		e.reply(p, replyCtx, fmt.Sprintf("❌ `%s`\n```\n%s\n```", cmdLabel, errMsg))
		return err
	}

	// Read stdout and stderr concurrently
	var mu sync.Mutex
	var buf bytes.Buffer
	doneCh := make(chan struct{})
	var cmdWaitErr error

	readPipe := func(r io.Reader) {
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 0, 64*1024), 64*1024)
		for scanner.Scan() {
			mu.Lock()
			if buf.Len() > 0 {
				buf.WriteByte('\n')
			}
			buf.WriteString(scanner.Text())
			mu.Unlock()
		}
	}

	go func() {
		// Pipes must be fully drained before cmd.Wait() per Go API contract.
		var pipeWg sync.WaitGroup
		pipeWg.Add(2)
		go func() { defer pipeWg.Done(); readPipe(stdout) }()
		go func() { defer pipeWg.Done(); readPipe(stderr) }()
		pipeWg.Wait()
		cmdWaitErr = cmd.Wait()
		close(doneCh)
	}()

	// Wait a bit to see if the command finishes quickly
	select {
	case <-doneCh:
		// Command finished within the quick window — send result directly
		return e.finishShellCmd(p, replyCtx, cmd, &mu, &buf, cmdLabel, maxOutput, false, cmdWaitErr)
	case <-ctx.Done():
		// Timeout before even the quick window elapsed (very short timeout)
		killAndWait(cmd, doneCh)
		mu.Lock()
		output := buf.String()
		mu.Unlock()
		e.send(p, replyCtx, e.formatShellTimeout(cmdLabel, output, maxOutput))
		return fmt.Errorf("command timed out after %s", timeout)
	case <-time.After(quickFinishTimeout):
		// Still running — fall through to progress mode
	}

	// Command is long-running. Try to send a progress message.
	var previewHandle any
	var useUpdate bool
	if _, ok := p.(MessageUpdater); ok {
		if starter, ok := p.(PreviewStarter); ok {
			mu.Lock()
			output := buf.String()
			mu.Unlock()
			progressMsg := e.formatShellProgress(cmdLabel, output, maxOutput)
			handle, err := starter.SendPreviewStart(e.ctx, replyCtx, progressMsg)
			if err == nil && handle != nil {
				previewHandle = handle
				useUpdate = true
			}
		}
	}

	if !useUpdate {
		// Platform doesn't support in-place updates — send a status message
		e.send(p, replyCtx, fmt.Sprintf("⏳ `%s`", cmdLabel))
	}

	// Periodic updates (only for platforms that support UpdateMessage)
	updateDone := make(chan struct{})
	if useUpdate {
		go func() {
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					mu.Lock()
					output := buf.String()
					mu.Unlock()
					msg := e.formatShellProgress(cmdLabel, output, maxOutput)
					_ = updaterFor(p).UpdateMessage(e.ctx, previewHandle, msg)
				case <-updateDone:
					return
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	// Wait for completion or timeout
	select {
	case <-doneCh:
		close(updateDone)
		return e.finishShellCmd(p, replyCtx, cmd, &mu, &buf, cmdLabel, maxOutput, useUpdate, previewHandle, cmdWaitErr)
	case <-ctx.Done():
		close(updateDone)
		killAndWait(cmd, doneCh)
		mu.Lock()
		output := buf.String()
		mu.Unlock()
		timeoutMsg := e.formatShellTimeout(cmdLabel, output, maxOutput)
		if useUpdate {
			_ = updaterFor(p).UpdateMessage(e.ctx, previewHandle, timeoutMsg)
		} else {
			e.send(p, replyCtx, timeoutMsg)
		}
		return fmt.Errorf("command timed out after %s", timeout)
	}
}

func truncateRunes(s string, max int) string {
	if max < 4 {
		max = 4
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-3]) + "..."
}

func (e *Engine) finishShellCmd(p Platform, replyCtx any, cmd *exec.Cmd, mu *sync.Mutex, buf *bytes.Buffer, cmdLabel string, maxOutput int, opts ...any) error {
	var waitErr error
	// Extract waitErr from opts if provided as the last error argument.
	for _, o := range opts {
		if err, ok := o.(error); ok {
			waitErr = err
		}
	}

	mu.Lock()
	output := buf.String()
	mu.Unlock()

	exitCode := cmd.ProcessState.ExitCode()
	exitOK := exitCode == 0

	display := strings.TrimSpace(output)
	if display == "" && exitOK {
		display = "(no output)"
	}
	display = truncateRunes(display, maxOutput)

	var finalMsg string
	if exitOK {
		finalMsg = fmt.Sprintf("✅ `%s`\n```\n%s\n```", cmdLabel, display)
	} else {
		// Prefer the wait error message when we have no captured output,
		// since it often contains the actual failure reason.
		if display == "" && waitErr != nil {
			display = truncateRunes(waitErr.Error(), maxOutput)
		}
		finalMsg = fmt.Sprintf("❌ `%s` (exit code %d)\n```\n%s\n```", cmdLabel, exitCode, display)
	}

	// opts: [useUpdate bool, previewHandle any]
	if len(opts) >= 2 {
		if useUpdate, ok := opts[0].(bool); ok && useUpdate {
			if handle := opts[1]; handle != nil {
				_ = updaterFor(p).UpdateMessage(e.ctx, handle, finalMsg)
				if !exitOK {
					return fmt.Errorf("exit code %d", exitCode)
				}
				return nil
			}
		}
	}

	// No in-place update available, or command finished quickly — send final reply
	e.reply(p, replyCtx, finalMsg)
	if !exitOK {
		return fmt.Errorf("exit code %d", exitCode)
	}
	return nil
}

func (e *Engine) formatShellProgress(cmdLabel, output string, maxOutput int) string {
	display := truncateRunes(output, maxOutput)
	return fmt.Sprintf("⏳ `%s`\n```\n%s\n```", cmdLabel, display)
}

func (e *Engine) formatShellTimeout(cmdLabel, output string, maxOutput int) string {
	display := truncateRunes(output, maxOutput)
	return fmt.Sprintf("⚠️ `%s` (timeout)\n```\n%s\n```", cmdLabel, display)
}

func killAndWait(cmd *exec.Cmd, doneCh <-chan struct{}) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	<-doneCh
}

func updaterFor(p Platform) MessageUpdater {
	return p.(MessageUpdater)
}

func (e *Engine) cmdShell(p Platform, msg *Message, raw string) {
	// Strip the command prefix ("/shell ", "/sh ", "/exec ", "/run ")
	shellCmd := raw
	for _, prefix := range []string{"/shell ", "/sh ", "/exec ", "/run "} {
		if strings.HasPrefix(strings.ToLower(raw), prefix) {
			shellCmd = raw[len(prefix):]
			break
		}
	}
	shellCmd = strings.TrimSpace(shellCmd)

	if shellCmd == "" {
		e.reply(p, msg.ReplyCtx, "Usage: /shell [--timeout <seconds>] <command>\nExample: /shell ls -la\nExample: /shell --timeout 300 npm install")
		return
	}

	// Parse optional --timeout at the beginning of the command.
	// Placed before the actual command so no CLI tool's own --timeout can conflict.
	// Supported: /shell --timeout 300 npm install, ! --timeout 300 npm install
	timeout := 60 * time.Second
	if strings.HasPrefix(shellCmd, "--timeout ") {
		rest := shellCmd[len("--timeout "):]
		if idx := strings.IndexByte(rest, ' '); idx > 0 {
			if secs, err := strconv.Atoi(rest[:idx]); err == nil && secs > 0 {
				timeout = time.Duration(secs) * time.Second
				shellCmd = strings.TrimSpace(rest[idx:])
			}
		}
	}

	agent, _, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}
	workDir := e.commandWorkDir(agent, msg)
	if workDir == "" {
		workDir, _ = os.Getwd()
	}

	done, err := e.beginUpdateWork()
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgUpdateAdmissionClosed))
		return
	}
	go func() { defer done(); _ = e.runShellWithProgress(p, msg.ReplyCtx, shellCmd, workDir, timeout, 4000) }()
}

func (e *Engine) cmdDiff(p Platform, msg *Message, raw string) {
	// Parse optional target: /diff [target]
	diffTarget := ""
	if strings.HasPrefix(strings.ToLower(raw), "/diff ") {
		diffTarget = strings.TrimSpace(raw[6:])
	}

	if strings.HasPrefix(diffTarget, "-") {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgError), "diff target must not start with '-'"))
		return
	}

	// Resolve working directory (same pattern as cmdShell)
	var workDir string
	if e.multiWorkspace {
		channelKey := effectiveWorkspaceChannelKey(msg)
		if b, _, usable := e.lookupEffectiveWorkspaceBinding(channelKey); usable {
			workDir = normalizeWorkspacePath(b.Workspace)
		}
	}
	if workDir == "" {
		if wd, ok := e.agent.(interface{ GetWorkDir() string }); ok {
			workDir = wd.GetWorkDir()
		}
	}
	if workDir == "" {
		workDir, _ = os.Getwd()
	}

	done := e.updates().retainWork()
	go func() {
		defer done()
		ctx, cancel := context.WithTimeout(e.ctx, 60*time.Second)
		defer cancel()

		// Get current branch name and short commit ID
		branchCmd := exec.CommandContext(ctx, "git", "rev-parse", "--abbrev-ref", "HEAD")
		branchCmd.Dir = workDir
		branchOut, _ := branchCmd.Output()
		currentBranch := strings.TrimSpace(string(branchOut))
		if currentBranch == "" {
			currentBranch = "unknown"
		}

		commitCmd := exec.CommandContext(ctx, "git", "rev-parse", "--short", "HEAD")
		commitCmd.Dir = workDir
		commitOut, _ := commitCmd.Output()
		commitID := strings.TrimSpace(string(commitOut))
		if commitID == "" {
			commitID = "0000000"
		}

		gitArgs := []string{"diff"}
		if diffTarget != "" {
			gitArgs = append(gitArgs, "--", diffTarget)
		}
		gitCmd := exec.CommandContext(ctx, "git", gitArgs...)
		gitCmd.Dir = workDir
		diffOutput, err := gitCmd.Output()

		if ctx.Err() == context.DeadlineExceeded {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandTimeout), "git diff"))
			return
		}
		if err != nil && len(diffOutput) == 0 {
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
			return
		}

		target := diffTarget
		if target == "" {
			target = "HEAD"
		}
		if len(strings.TrimSpace(string(diffOutput))) == 0 {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgDiffEmpty), target))
			return
		}

		// Try diff2html + FileSender
		if fileSender, ok := p.(FileSender); ok {
			title := fmt.Sprintf("%s vs %s", currentBranch, target)
			htmlData, err := e.diff2html(ctx, diffOutput, workDir, title)
			if err == nil {
				fileName := fmt.Sprintf("%s-%s.html", currentBranch, commitID)
				if err := e.waitOutgoing(p); err != nil {
					slog.Warn("outgoing rate limit", "platform", p.Name(), "error", err)
				}
				if err := fileSender.SendFile(e.ctx, msg.ReplyCtx, FileAttachment{
					MimeType: "text/html", Data: htmlData, FileName: fileName,
				}); err == nil {
					return
				}
			}
			if errors.Is(err, exec.ErrNotFound) {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgDiffNoDiff2HTML))
			}
		}

		// Fallback: plain text diff
		result := strings.TrimSpace(string(diffOutput))
		if runes := []rune(result); len(runes) > 4000 {
			result = string(runes[:3997]) + "..."
		}
		e.reply(p, msg.ReplyCtx, "```diff\n"+result+"\n```")
	}()
}

func (e *Engine) diff2html(ctx context.Context, diff []byte, workDir, title string) ([]byte, error) {
	if _, err := exec.LookPath("diff2html"); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "diff2html", "-i", "stdin", "-o", "stdout", "--title", title)
	cmd.Dir = workDir
	cmd.Stdin = bytes.NewReader(diff)
	return cmd.Output()
}

// dirApply applies /dir mutations (same semantics as cmdDir). sessionKey is used for GetOrCreateActive.
// On failure returns a non-empty errMsg; on success returns ("", successMsg) for plain-text replies.
func (e *Engine) dirApply(agent Agent, sessions *SessionManager, interactiveKey, sessionKey string, args []string) (errMsg, successMsg string) {
	switcher, ok := agent.(WorkDirSwitcher)
	if !ok {
		return e.i18n.T(MsgDirNotSupported), ""
	}
	currentDir := switcher.GetWorkDir()

	if len(args) == 1 {
		switch strings.ToLower(strings.TrimSpace(args[0])) {
		case "reset":
			baseDir := strings.TrimSpace(e.baseWorkDir)
			if baseDir == "" {
				baseDir = currentDir
			}
			if baseDir == "" {
				baseDir, _ = os.Getwd()
			}
			if absDir, err := filepath.Abs(baseDir); err == nil {
				baseDir = absDir
			}

			if !e.multiWorkspace {
				switcher.SetWorkDir(baseDir)
			}
			e.cleanupInteractiveState(interactiveKey)

			s := sessions.GetOrCreateActive(sessionKey)
			s.SetAgentSessionID("", "")
			s.ClearHistory()
			sessions.Save()

			if e.projectState != nil {
				if e.multiWorkspace {
					e.projectState.ClearWorkspaceDirOverride(interactiveKey)
				} else {
					e.projectState.ClearWorkDirOverride()
				}
				e.projectState.Save()
			}
			if e.dirHistory != nil {
				e.dirHistory.Add(e.name, baseDir)
			}

			return "", e.i18n.Tf(MsgDirReset, baseDir)
		}
	}

	arg := strings.Join(args, " ")
	var newDir string

	if idx, err := strconv.Atoi(strings.TrimSpace(arg)); err == nil && idx > 0 {
		if e.dirHistory != nil {
			newDir = e.dirHistory.Get(e.name, idx)
			if newDir == "" {
				return e.i18n.Tf(MsgDirInvalidIndex, idx), ""
			}
		} else {
			return e.i18n.T(MsgDirNoHistory), ""
		}
	} else if arg == "-" {
		if e.dirHistory != nil {
			newDir = e.dirHistory.Previous(e.name)
			if newDir == "" {
				return e.i18n.T(MsgDirNoPrevious), ""
			}
		} else {
			return e.i18n.T(MsgDirNoHistory), ""
		}
	} else {
		newDir = filepath.Clean(arg)
		if strings.HasPrefix(newDir, "~") {
			if homeDir, err := os.UserHomeDir(); err == nil {
				newDir = filepath.Join(homeDir, strings.TrimPrefix(newDir, "~"))
			}
		} else if !filepath.IsAbs(newDir) {
			baseDir := currentDir
			if baseDir == "" {
				baseDir, _ = os.Getwd()
			}
			newDir = filepath.Join(baseDir, newDir)
		}
	}
	if absDir, err := filepath.Abs(newDir); err == nil {
		newDir = absDir
	}

	info, err := os.Stat(newDir)
	if err != nil || !info.IsDir() {
		return e.i18n.Tf(MsgDirInvalidPath, newDir), ""
	}

	if !e.multiWorkspace {
		switcher.SetWorkDir(newDir)
	}
	e.cleanupInteractiveState(interactiveKey)

	s := sessions.GetOrCreateActive(sessionKey)
	s.SetAgentSessionID("", "")
	s.ClearHistory()
	sessions.Save()

	if e.dirHistory != nil {
		e.dirHistory.Add(e.name, newDir)
	}
	if e.projectState != nil {
		if e.multiWorkspace {
			e.projectState.SetWorkspaceDirOverride(interactiveKey, newDir)
		} else {
			e.projectState.SetWorkDirOverride(newDir)
		}
		e.projectState.Save()
	}

	return "", e.i18n.Tf(MsgDirChanged, newDir)
}

func (e *Engine) cmdDir(p Platform, msg *Message, args []string) {
	agent, sessions, interactiveKey, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}
	switcher, ok := agent.(WorkDirSwitcher)
	if !ok {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgDirNotSupported))
		return
	}

	currentDir := switcher.GetWorkDir()

	if len(args) == 0 {
		if supportsCards(p) {
			e.replyWithCard(p, msg.ReplyCtx, e.renderDirCardSafe(msg.SessionKey, 1))
			return
		}
		var sb strings.Builder
		sb.WriteString(e.i18n.Tf(MsgDirCurrent, currentDir))

		if e.dirHistory != nil {
			history := e.dirHistory.List(e.name)
			if len(history) > 0 {
				sb.WriteString("\n\n")
				sb.WriteString(e.i18n.T(MsgDirHistoryTitle))
				for i, dir := range history {
					marker := "◻"
					if dir == currentDir {
						marker = "▶"
					}
					fmt.Fprintf(&sb, "\n  %s %d. %s", marker, i+1, dir)
				}
				sb.WriteString("\n\n")
				sb.WriteString(e.i18n.T(MsgDirHistoryHint))
			}
		}
		e.reply(p, msg.ReplyCtx, sb.String())
		return
	}

	if len(args) == 1 {
		switch strings.ToLower(strings.TrimSpace(args[0])) {
		case "help", "-h", "--help":
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgDirUsage))
			return
		}
	}

	errMsg, successMsg := e.dirApply(agent, sessions, interactiveKey, msg.SessionKey, args)
	if errMsg != "" {
		e.reply(p, msg.ReplyCtx, errMsg)
		return
	}
	if supportsCards(p) {
		e.replyWithCard(p, msg.ReplyCtx, e.renderDirCardSafe(msg.SessionKey, 1))
		return
	}
	e.reply(p, msg.ReplyCtx, successMsg)
}

// cmdSearch searches sessions by name or message content.
// Usage: /search <keyword>
func (e *Engine) cmdSearch(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSearchUsage))
		return
	}

	keyword := strings.ToLower(strings.Join(args, " "))

	// Get all agent sessions
	agent, sessions, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}
	agentSessions, err := agent.ListSessions(e.ctx)
	if err != nil {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgSearchError), err))
		return
	}
	agentSessions = e.applySessionFilter(agentSessions, sessions)

	type searchResult struct {
		id           string
		name         string
		summary      string
		matchType    string // "name" or "message"
		messageCount int
	}

	var results []searchResult

	for _, s := range agentSessions {
		// Check session name (custom name or summary)
		customName := sessions.GetSessionName(s.ID)
		displayName := customName
		if displayName == "" {
			displayName = s.Summary
		}

		// Match by name/summary
		if strings.Contains(strings.ToLower(displayName), keyword) {
			results = append(results, searchResult{
				id:           s.ID,
				name:         displayName,
				summary:      s.Summary,
				matchType:    "name",
				messageCount: s.MessageCount,
			})
			continue
		}

		// Match by session ID prefix
		if strings.HasPrefix(strings.ToLower(s.ID), keyword) {
			results = append(results, searchResult{
				id:           s.ID,
				name:         displayName,
				summary:      s.Summary,
				matchType:    "id",
				messageCount: s.MessageCount,
			})
			continue
		}
	}

	if len(results) == 0 {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgSearchNoResult), keyword))
		return
	}

	// Build result message
	var sb strings.Builder
	fmt.Fprintf(&sb, e.i18n.T(MsgSearchResult), len(results), keyword)

	for i, r := range results {
		shortID := r.id
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		fmt.Fprintf(&sb, "\n%d. [%s] %s", i+1, shortID, r.name)
	}

	sb.WriteString("\n\n" + e.i18n.T(MsgSearchHint))

	e.reply(p, msg.ReplyCtx, sb.String())
}

func (e *Engine) cmdName(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgNameUsage))
		return
	}

	agent, sessions, interactiveKey, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	// Check if first arg is a number → naming a specific session by list index
	var targetID string
	var name string

	if idx, err := strconv.Atoi(args[0]); err == nil && idx >= 1 {
		// /name <number> <name...>
		if len(args) < 2 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgNameUsage))
			return
		}
		agentSessions, err := agent.ListSessions(e.ctx)
		if err != nil {
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
			return
		}
		agentSessions = e.applySessionFilter(agentSessions, sessions)
		if idx > len(agentSessions) {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgSwitchNoSession), idx))
			return
		}
		targetID = agentSessions[idx-1].ID
		name = strings.Join(args[1:], " ")
	} else {
		// /name <name...> → current session
		session := sessions.GetOrCreateActive(msg.SessionKey)
		targetID = session.GetAgentSessionID()
		if targetID == "" {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgNameNoSession))
			return
		}
		name = strings.Join(args, " ")
	}

	name = strings.TrimSpace(name)
	if name == "" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgNameUsage))
		return
	}

	sessions.SetSessionName(targetID, name)
	e.syncLiveSessionTitle(interactiveKey, targetID, name)

	shortID := targetID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgNameSet), name, shortID))
}

func (e *Engine) syncLiveSessionTitle(interactiveKey, targetID, title string) {
	e.interactiveMu.Lock()
	state := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if state == nil {
		return
	}

	state.mu.Lock()
	agentSession := state.agentSession
	state.mu.Unlock()
	setter, ok := agentSession.(SessionTitleSetter)
	if !ok {
		return
	}
	if err := setter.SetSessionTitle(targetID, title); err != nil {
		slog.Warn("failed to sync agent session title",
			"session_id", targetID, "error", err)
	}
}

func (e *Engine) cmdCurrent(p Platform, msg *Message) {
	if !supportsCards(p) {
		agent, sessions, _, err := e.commandContext(p, msg)
		if err != nil {
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
			return
		}
		s := sessions.GetOrCreateActive(msg.SessionKey)
		agentID := s.GetAgentSessionID()
		if agentID == "" {
			agentID = e.i18n.T(MsgSessionNotStarted)
		}
		displayName := e.currentSessionDisplayName(agent, sessions, agentID)
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCurrentSession), displayName, agentID, len(s.History)))
		return
	}

	e.replyWithCard(p, msg.ReplyCtx, e.renderCurrentCard(msg.SessionKey))
}

func (e *Engine) cmdStatus(p Platform, msg *Message) {
	if !supportsCards(p) {
		agent, sessions, _, err := e.commandContext(p, msg)
		if err != nil {
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
			return
		}
		platNames := make([]string, len(e.platforms))
		for i, pl := range e.platforms {
			platNames[i] = pl.Name()
		}
		platformStr := strings.Join(platNames, ", ")
		if len(platNames) == 0 {
			platformStr = "-"
		}

		workDirStr := e.commandWorkDir(agent, msg)

		uptimeStr := formatDurationI18n(time.Since(e.startedAt), e.i18n.CurrentLang())

		cur := e.i18n.CurrentLang()
		langStr := fmt.Sprintf("%s (%s)", string(cur), langDisplayName(cur))

		var modeStr string
		if ms, ok := agent.(ModeSwitcher); ok {
			mode := ms.GetMode()
			if mode != "" {
				modeStr = e.i18n.Tf(MsgStatusMode, mode)
			}
		}
		display, _ := e.displayRuntimeSnapshot()
		thinkingStr := e.i18n.T(MsgDisabledShort)
		if display.ThinkingMessages {
			thinkingStr = e.i18n.T(MsgEnabledShort)
		}
		toolStr := e.i18n.T(MsgDisabledShort)
		if display.ToolMessages {
			toolStr = e.i18n.T(MsgEnabledShort)
		}
		modeStr += e.i18n.Tf(MsgStatusThinkingMessages, thinkingStr)
		modeStr += e.i18n.Tf(MsgStatusToolMessages, toolStr)

		s := sessions.GetOrCreateActive(msg.SessionKey)
		sessionDisplayName := sessions.GetSessionName(s.GetAgentSessionID())
		if sessionDisplayName == "" {
			sessionDisplayName = s.Name
		}
		sessionStr := e.i18n.Tf(MsgStatusSession, sessionDisplayName, len(s.History))

		var cronStr string
		if e.cronScheduler != nil {
			if jobs := e.cronScheduler.Store().ListBySessionKey(msg.SessionKey); len(jobs) > 0 {
				enabledCount := 0
				for _, j := range jobs {
					if j.Enabled {
						enabledCount++
					}
				}
				cronStr = e.i18n.Tf(MsgStatusCron, len(jobs), enabledCount)
			}
		}

		sessionKeyStr := e.i18n.Tf(MsgStatusSessionKey, msg.SessionKey)

		agentSIDStr := ""
		if agentSID := s.GetAgentSessionID(); agentSID != "" {
			agentSIDStr = e.i18n.Tf(MsgStatusAgentSID, agentSID)
		}

		userIDStr := ""
		if msg.UserID != "" {
			userIDStr = e.i18n.Tf(MsgStatusUserID, msg.UserID)
		}

		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgStatusTitle,
			e.name,
			agent.Name(),
			workDirStr,
			platformStr,
			uptimeStr,
			langStr,
			modeStr,
			sessionStr,
			cronStr,
			sessionKeyStr,
			agentSIDStr,
			userIDStr,
		))
		return
	}

	e.replyWithCard(p, msg.ReplyCtx, e.renderStatusCard(msg.SessionKey, msg.UserID))
}

func (e *Engine) cmdUsage(p Platform, msg *Message) {
	agent, _, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	reporter, ok := agent.(UsageReporter)
	if !ok {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgUsageNotSupported))
		return
	}

	fetchCtx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	defer cancel()

	report, err := reporter.GetUsage(fetchCtx)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgUsageFetchFailed, err))
		return
	}

	if supportsCards(p) {
		e.replyWithCard(p, msg.ReplyCtx, e.renderUsageCard(report))
		return
	}

	e.reply(p, msg.ReplyCtx, formatUsageReport(report, e.i18n.CurrentLang()))
}

func formatUsageReport(report *UsageReport, lang Language) string {
	if report == nil {
		return usageUnavailableText(lang)
	}

	var sb strings.Builder
	sb.WriteString(usageAccountLabel(lang))
	sb.WriteString(accountDisplay(report))
	sb.WriteString(formatUsageBlocks(report, lang))

	return strings.TrimSpace(sb.String())
}

func formatUsageBlocks(report *UsageReport, lang Language) string {
	primary, secondary := selectUsageWindows(report)
	var sections []string
	if primary != nil {
		sections = append(sections, formatUsageBlock(lang, primary))
	}
	if secondary != nil {
		sections = append(sections, formatUsageBlock(lang, secondary))
	}
	if len(sections) == 0 {
		return ""
	}
	return "\n\n" + strings.Join(sections, "\n\n")
}

func accountDisplay(report *UsageReport) string {
	var base string
	if report.Email != "" {
		base = report.Email
	} else if report.AccountID != "" {
		base = report.AccountID
	} else if report.UserID != "" {
		base = report.UserID
	} else {
		base = "-"
	}
	if report.Plan != "" {
		return fmt.Sprintf("%s (%s)", base, report.Plan)
	}
	return base
}

func selectUsageWindows(report *UsageReport) (*UsageWindow, *UsageWindow) {
	for _, bucket := range report.Buckets {
		if len(bucket.Windows) == 0 {
			continue
		}
		var primary, secondary *UsageWindow
		for i := range bucket.Windows {
			window := &bucket.Windows[i]
			switch window.WindowSeconds {
			case 18000:
				primary = window
			case 604800:
				if secondary == nil {
					secondary = window
				}
			}
		}
		if primary == nil && len(bucket.Windows) > 0 {
			// Fall back to the first window when no 5-hour quota is reported
			// (e.g. Codex accounts whose first bucket only exposes a 7-day
			// window). Skip it if the slot is already occupied by the 7-day
			// window so the same block is not rendered twice (#1583).
			if secondary != &bucket.Windows[0] {
				primary = &bucket.Windows[0]
			}
		}
		if secondary == nil && len(bucket.Windows) > 1 && &bucket.Windows[1] != primary {
			secondary = &bucket.Windows[1]
		}
		if primary != nil || secondary != nil {
			return primary, secondary
		}
	}
	return nil, nil
}

func formatUsageBlock(lang Language, window *UsageWindow) string {
	remaining := 100 - window.UsedPercent
	if remaining < 0 {
		remaining = 0
	}
	var sb strings.Builder
	sb.WriteString(usageWindowLabel(lang, window.WindowSeconds))
	sb.WriteString("\n")
	sb.WriteString(usageRemainingLabel(lang))
	sb.WriteString(usageColon(lang))
	fmt.Fprintf(&sb, "%d%%", remaining)
	sb.WriteString("\n")
	sb.WriteString(usageResetLabel(lang))
	sb.WriteString(usageColon(lang))
	sb.WriteString(formatUsageResetTime(lang, window.ResetAfterSeconds))
	return sb.String()
}

func (e *Engine) renderUsageCard(report *UsageReport) *Card {
	lang := e.i18n.CurrentLang()
	return NewCard().
		Title(usageCardTitle(lang), "indigo").
		Markdown(strings.TrimSpace(formatUsageReport(report, lang))).
		Buttons(e.cardBackButton()).
		Build()
}

func formatUsageResetTime(lang Language, resetAfterSeconds int) string {
	if resetAfterSeconds <= 0 {
		switch lang {
		case LangChinese, LangTraditionalChinese:
			return "-"
		case LangJapanese:
			return "-"
		case LangSpanish:
			return "-"
		default:
			return "-"
		}
	}
	return formatDurationI18n(time.Duration(resetAfterSeconds)*time.Second, lang)
}

func usageAccountLabel(lang Language) string {
	switch lang {
	case LangChinese:
		return "账号："
	case LangTraditionalChinese:
		return "帳號："
	case LangJapanese:
		return "アカウント: "
	case LangSpanish:
		return "Cuenta: "
	default:
		return "Account: "
	}
}

func usageWindowLabel(lang Language, seconds int) string {
	switch seconds {
	case 18000:
		switch lang {
		case LangChinese:
			return "5小时限额"
		case LangTraditionalChinese:
			return "5小時限額"
		case LangJapanese:
			return "5時間枠"
		case LangSpanish:
			return "Límite 5h"
		default:
			return "5h limit"
		}
	case 604800:
		switch lang {
		case LangChinese:
			return "7日限额"
		case LangTraditionalChinese:
			return "7日限額"
		case LangJapanese:
			return "7日枠"
		case LangSpanish:
			return "Límite 7d"
		default:
			return "7d limit"
		}
	default:
		switch lang {
		case LangChinese, LangTraditionalChinese:
			return formatDurationI18n(time.Duration(seconds)*time.Second, lang) + "限额"
		case LangJapanese:
			return formatDurationI18n(time.Duration(seconds)*time.Second, lang) + "枠"
		case LangSpanish:
			return "Límite " + formatDurationI18n(time.Duration(seconds)*time.Second, lang)
		default:
			return formatDurationI18n(time.Duration(seconds)*time.Second, lang) + " limit"
		}
	}
}

func usageRemainingLabel(lang Language) string {
	switch lang {
	case LangChinese:
		return "剩余"
	case LangTraditionalChinese:
		return "剩餘"
	case LangJapanese:
		return "残り"
	case LangSpanish:
		return "restante"
	default:
		return "Remaining"
	}
}

func usageResetLabel(lang Language) string {
	switch lang {
	case LangChinese:
		return "重置"
	case LangTraditionalChinese:
		return "重置"
	case LangJapanese:
		return "リセット"
	case LangSpanish:
		return "Reinicio"
	default:
		return "Resets"
	}
}

func usageColon(lang Language) string {
	switch lang {
	case LangChinese, LangTraditionalChinese:
		return "："
	default:
		return ": "
	}
}

func usageCardTitle(lang Language) string {
	switch lang {
	case LangChinese:
		return "Usage"
	case LangTraditionalChinese:
		return "Usage"
	case LangJapanese:
		return "Usage"
	case LangSpanish:
		return "Usage"
	default:
		return "Usage"
	}
}

func usageUnavailableText(lang Language) string {
	switch lang {
	case LangChinese:
		return "暂无 usage 信息。"
	case LangTraditionalChinese:
		return "暫無 usage 資訊。"
	case LangJapanese:
		return "usage 情報はありません。"
	case LangSpanish:
		return "No hay datos de usage."
	default:
		return "Usage unavailable."
	}
}

func splitCardTitleBody(content string) (string, string) {
	content = strings.TrimSpace(content)
	parts := strings.SplitN(content, "\n\n", 2)
	title := strings.TrimSpace(parts[0])
	if len(parts) == 1 {
		return title, ""
	}
	return title, strings.TrimSpace(parts[1])
}

func (e *Engine) cardBackButton() CardButton {
	return DefaultBtn(e.i18n.T(MsgCardBack), "nav:/help")
}

func (e *Engine) cardPrevButton(action string) CardButton {
	return DefaultBtn(e.i18n.T(MsgCardPrev), action)
}

func (e *Engine) cardNextButton(action string) CardButton {
	return DefaultBtn(e.i18n.T(MsgCardNext), action)
}

// simpleCard builds a card with a title, markdown body and a single Back button.
// Used to reduce repetition across render functions that share this pattern.
func (e *Engine) simpleCard(title, color, content string) *Card {
	return NewCard().Title(title, color).Markdown(content).Buttons(e.cardBackButton()).Build()
}

// renderListCardSafe wraps renderListCard and returns an error card on failure.
func (e *Engine) renderListCardSafe(sessionKey string, page int) *Card {
	card, err := e.renderListCard(sessionKey, page)
	if err != nil {
		agent, _ := e.sessionContextForKey(sessionKey)
		return e.simpleCard(e.i18n.Tf(MsgCardTitleSessions, agent.Name(), 0), "red", err.Error())
	}
	return card
}

// renderDirCardSafe wraps renderDirCard and returns an error card on failure.
func (e *Engine) renderDirCardSafe(sessionKey string, page int) *Card {
	card, err := e.renderDirCard(sessionKey, page)
	if err != nil {
		return e.simpleCard(e.i18n.T(MsgDirCardTitle), "red", err.Error())
	}
	return card
}

func (e *Engine) renderStatusCard(sessionKey string, userID string) *Card {
	agent, sessions := e.sessionContextForKey(sessionKey)
	platNames := make([]string, len(e.platforms))
	for i, pl := range e.platforms {
		platNames[i] = pl.Name()
	}
	platformStr := strings.Join(platNames, ", ")
	if len(platNames) == 0 {
		platformStr = "-"
	}

	workDirStr := ""
	if wd, ok := agent.(interface{ GetWorkDir() string }); ok {
		workDirStr = strings.TrimSpace(wd.GetWorkDir())
	}
	if workDirStr == "" {
		workDirStr, _ = os.Getwd()
	}

	uptimeStr := formatDurationI18n(time.Since(e.startedAt), e.i18n.CurrentLang())

	cur := e.i18n.CurrentLang()
	langStr := fmt.Sprintf("%s (%s)", string(cur), langDisplayName(cur))

	var modeStr string
	if ms, ok := agent.(ModeSwitcher); ok {
		mode := ms.GetMode()
		if mode != "" {
			modeStr = e.i18n.Tf(MsgStatusMode, mode)
		}
	}
	display, _ := e.displayRuntimeSnapshot()
	thinkingStr := e.i18n.T(MsgDisabledShort)
	if display.ThinkingMessages {
		thinkingStr = e.i18n.T(MsgEnabledShort)
	}
	toolStr := e.i18n.T(MsgDisabledShort)
	if display.ToolMessages {
		toolStr = e.i18n.T(MsgEnabledShort)
	}
	modeStr += e.i18n.Tf(MsgStatusThinkingMessages, thinkingStr)
	modeStr += e.i18n.Tf(MsgStatusToolMessages, toolStr)

	s := sessions.GetOrCreateActive(sessionKey)
	sessionDisplayName := sessions.GetSessionName(s.GetAgentSessionID())
	if sessionDisplayName == "" {
		sessionDisplayName = s.GetName()
	}
	sessionStr := e.i18n.Tf(MsgStatusSession, sessionDisplayName, len(s.History))

	var cronStr string
	if e.cronScheduler != nil {
		if jobs := e.cronScheduler.Store().ListBySessionKey(sessionKey); len(jobs) > 0 {
			enabledCount := 0
			for _, j := range jobs {
				if j.Enabled {
					enabledCount++
				}
			}
			cronStr = e.i18n.Tf(MsgStatusCron, len(jobs), enabledCount)
		}
	}

	sessionKeyStr := e.i18n.Tf(MsgStatusSessionKey, sessionKey)

	agentSIDStr := ""
	if agentSID := s.GetAgentSessionID(); agentSID != "" {
		agentSIDStr = e.i18n.Tf(MsgStatusAgentSID, agentSID)
	}

	userIDStr := ""
	if userID != "" {
		userIDStr = e.i18n.Tf(MsgStatusUserID, userID)
	}

	statusText := e.i18n.Tf(MsgStatusTitle,
		e.name,
		agent.Name(),
		workDirStr,
		platformStr,
		uptimeStr,
		langStr,
		modeStr,
		sessionStr,
		cronStr,
		sessionKeyStr,
		agentSIDStr,
		userIDStr,
	)
	title, body := splitCardTitleBody(statusText)

	return NewCard().
		Title(title, "green").
		Markdown(body).
		Buttons(e.cardBackButton()).
		Build()
}

func cronTimeFormat(t, now time.Time) string {
	if t.Year() != now.Year() {
		return "2006-01-02 15:04"
	}
	return "01-02 15:04"
}

func formatDurationI18n(d time.Duration, lang Language) string {
	d = d.Round(time.Second)
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	minutes := int(d.Minutes()) % 60

	switch lang {
	case LangChinese, LangTraditionalChinese:
		if days > 0 {
			return fmt.Sprintf("%d天 %d小时 %d分钟", days, hours, minutes)
		}
		if hours > 0 {
			return fmt.Sprintf("%d小时 %d分钟", hours, minutes)
		}
		return fmt.Sprintf("%d分钟", minutes)
	case LangJapanese:
		if days > 0 {
			return fmt.Sprintf("%d日 %d時間 %d分", days, hours, minutes)
		}
		if hours > 0 {
			return fmt.Sprintf("%d時間 %d分", hours, minutes)
		}
		return fmt.Sprintf("%d分", minutes)
	case LangSpanish:
		if days > 0 {
			return fmt.Sprintf("%d días %dh %dm", days, hours, minutes)
		}
		if hours > 0 {
			return fmt.Sprintf("%dh %dm", hours, minutes)
		}
		return fmt.Sprintf("%dm", minutes)
	default:
		if days > 0 {
			return fmt.Sprintf("%dd %dh %dm", days, hours, minutes)
		}
		if hours > 0 {
			return fmt.Sprintf("%dh %dm", hours, minutes)
		}
		return fmt.Sprintf("%dm", minutes)
	}
}

func (e *Engine) cmdHistory(p Platform, msg *Message, args []string) {
	if len(args) == 0 && supportsCards(p) {
		e.replyWithCard(p, msg.ReplyCtx, e.renderHistoryCard(msg.SessionKey))
		return
	}
	if len(args) == 0 {
		args = []string{"10"}
	}

	agent, sessions, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}
	s := sessions.GetOrCreateActive(msg.SessionKey)
	n := 10
	if v, err := strconv.Atoi(args[0]); err == nil && v > 0 {
		n = v
	}

	entries := s.GetHistory(n)
	agentSID := s.GetAgentSessionID()
	if len(entries) == 0 && agentSID != "" {
		if hp, ok := agent.(HistoryProvider); ok {
			if agentEntries, err := hp.GetSessionHistory(e.ctx, agentSID, n); err == nil {
				entries = agentEntries
			}
		}
	}

	if len(entries) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgHistoryEmpty))
		return
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "📜 History (last %d):\n\n", len(entries))
	maxLen := e.historyEntryMaxLen()
	for _, h := range entries {
		icon := "👤"
		if h.Role == "assistant" {
			icon = "🤖"
		}
		content := truncateHistoryEntry(h.Content, maxLen)
		fmt.Fprintf(&sb, "%s [%s]\n%s\n\n", icon, h.Timestamp.Format("15:04:05"), content)
	}
	e.reply(p, msg.ReplyCtx, sb.String())
}

func (e *Engine) historyEntryMaxLen() int {
	display, _ := e.displayRuntimeSnapshot()
	if display.HistoryMaxLen != nil {
		return *display.HistoryMaxLen
	}
	return defaultHistoryMaxLen
}

func truncateHistoryEntry(content string, maxLen int) string {
	if maxLen <= 0 || utf8.RuneCountInString(content) <= maxLen {
		return content
	}
	runes := []rune(content)
	return string(runes[:maxLen]) + "..."
}

func (e *Engine) cmdLang(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		cur := e.i18n.CurrentLang()
		name := langDisplayName(cur)
		text := e.i18n.Tf(MsgLangCurrent, name)
		buttons := [][]ButtonOption{
			{
				{Text: "English", Data: "cmd:/lang en"},
				{Text: "中文", Data: "cmd:/lang zh"},
				{Text: "繁體中文", Data: "cmd:/lang zh-TW"},
			},
			{
				{Text: "日本語", Data: "cmd:/lang ja"},
				{Text: "Español", Data: "cmd:/lang es"},
				{Text: "Auto", Data: "cmd:/lang auto"},
			},
		}
		if supportsCards(p) {
			e.replyWithCard(p, msg.ReplyCtx, e.renderLangCard())
			return
		}
		if _, ok := p.(InlineButtonSender); ok {
			e.replyWithButtons(p, msg.ReplyCtx, text, buttons)
			return
		}
		var sb strings.Builder
		sb.WriteString(text)
		sb.WriteString("\n\n")
		sb.WriteString("- English: `/lang en`\n")
		sb.WriteString("- 中文: `/lang zh`\n")
		sb.WriteString("- 繁體中文: `/lang zh-TW`\n")
		sb.WriteString("- 日本語: `/lang ja`\n")
		sb.WriteString("- Español: `/lang es`\n")
		sb.WriteString("- Auto: `/lang auto`")
		e.reply(p, msg.ReplyCtx, sb.String())
		return
	}

	target := strings.ToLower(strings.TrimSpace(args[0]))
	var lang Language
	switch target {
	case "en", "english":
		lang = LangEnglish
	case "zh", "cn", "chinese", "中文":
		lang = LangChinese
	case "zh-tw", "zh_tw", "zhtw", "繁體", "繁体":
		lang = LangTraditionalChinese
	case "ja", "jp", "japanese", "日本語":
		lang = LangJapanese
	case "es", "spanish", "español":
		lang = LangSpanish
	case "auto":
		lang = LangAuto
	default:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgLangInvalid))
		return
	}

	if err := e.i18n.SetLangAndSave(lang); err != nil {
		slog.Error("failed to persist language after /lang", "error", err)
	}
	name := langDisplayName(lang)
	e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgLangChanged, name))
}

func langDisplayName(lang Language) string {
	switch lang {
	case LangEnglish:
		return "English"
	case LangChinese:
		return "中文"
	case LangTraditionalChinese:
		return "繁體中文"
	case LangJapanese:
		return "日本語"
	case LangSpanish:
		return "Español"
	default:
		return "Auto"
	}
}

func (e *Engine) cmdHelp(p Platform, msg *Message) {
	if !supportsCards(p) {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgHelp))
		return
	}
	e.replyWithCard(p, msg.ReplyCtx, e.renderHelpCard())
}

// cmdStart handles the `/start` slash command.
//
// In verified private chats, it renders the same concise welcome card (or
// plain-text fallback) shown on verified first-time private chats. In group
// chats, it sends only a brief group greeting without disclosing private-chat
// project or permission details.
func (e *Engine) cmdStart(p Platform, msg *Message) {
	if !msg.IsDirect {
		e.deliverGroupStartReply(p, msg)
		return
	}
	if err := e.deliverWelcome(e.ctx, p, msg.ReplyCtx, effectiveWorkspaceChannelKey(msg), msg.UserID, false, true); err != nil {
		slog.Warn("welcome reply failed", "platform", p.Name(), "project", e.name, "error", err)
	}
}

const defaultHelpGroup = "session"

type helpCardItem struct {
	command string
	action  string
}

type helpCardGroup struct {
	key      string
	titleKey MsgKey
	items    []helpCardItem
}

func helpCardGroups() []helpCardGroup {
	return []helpCardGroup{
		{
			key:      "session",
			titleKey: MsgHelpSessionSection,
			items: []helpCardItem{
				{command: "/new", action: "act:/new"},
				{command: "/cancel", action: "cmd:/cancel"},
				{command: "/list", action: "nav:/list"},
				{command: "/current", action: "nav:/current"},
				{command: "/switch", action: "nav:/list"},
				{command: "/search", action: "cmd:/search"},
				{command: "/history", action: "nav:/history"},
				{command: "/delete", action: "cmd:/delete"},
				{command: "/name", action: "cmd:/name"},
			},
		},
		{
			key:      "agent",
			titleKey: MsgHelpAgentSection,
			items: []helpCardItem{
				{command: "/model", action: "nav:/model"},
				{command: "/reasoning", action: "nav:/reasoning"},
				{command: "/speed", action: "cmd:/speed"},
				{command: "/mode", action: "nav:/mode"},
				{command: "/lang", action: "nav:/lang"},
				{command: "/provider", action: "nav:/provider"},
				{command: "/memory", action: "cmd:/memory"},
				{command: "/allow", action: "cmd:/allow"},
				{command: "/quiet", action: "cmd:/quiet"},
				{command: "/tts", action: "cmd:/tts"},
			},
		},
		{
			key:      "tools",
			titleKey: MsgHelpToolsSection,
			items: []helpCardItem{
				{command: "/shell", action: "cmd:/shell"},
				{command: "/show", action: "cmd:/show"},
				{command: "/cron", action: "nav:/cron"},
				{command: "/timer", action: "nav:/timer"},
				{command: "/heartbeat", action: "nav:/heartbeat"},
				{command: "/commands", action: "nav:/commands"},
				{command: "/alias", action: "nav:/alias"},
				{command: "/skills", action: "nav:/skills"},
				{command: "/compress", action: "cmd:/compress"},
				{command: "/stop", action: "act:/stop"},
				{command: "/ps", action: "cmd:/ps"},
			},
		},
		{
			key:      "system",
			titleKey: MsgHelpSystemSection,
			items: []helpCardItem{
				{command: "/status", action: "nav:/status"},
				{command: "/start", action: "cmd:/start"},
				{command: "/doctor", action: "nav:/doctor"},
				{command: "/feedback", action: "cmd:/feedback"},
				{command: "/usage", action: "cmd:/usage"},
				{command: "/config", action: "nav:/config"},
				{command: "/bind", action: "cmd:/bind"},
				{command: "/workspace", action: "cmd:/workspace"},
				{command: "/dir", action: "nav:/dir"},
				{command: "/version", action: "nav:/version"},
				{command: "/upgrade", action: "nav:/upgrade"},
				{command: "/restart", action: "cmd:/restart"},
			},
		},
	}
}

func (e *Engine) renderHelpCard() *Card {
	return e.renderHelpGroupCard(defaultHelpGroup)
}

// splitHelpTabRows splits tab buttons into rows. Card-based platforms
// get 2 buttons per row for better layout; others get all in one row.
func splitHelpTabRows(useMultiRow bool, tabs []CardButton) [][]CardButton {
	if useMultiRow {
		rows := make([][]CardButton, 0, (len(tabs)+1)/2)
		for i := 0; i < len(tabs); i += 2 {
			end := i + 2
			if end > len(tabs) {
				end = len(tabs)
			}
			rows = append(rows, tabs[i:end])
		}
		return rows
	}
	return [][]CardButton{tabs}
}

func (e *Engine) renderHelpGroupCard(groupKey string) *Card {
	sectionTitle := func(key MsgKey) string {
		section := e.i18n.T(key)
		if idx := strings.IndexByte(section, '\n'); idx >= 0 {
			return section[:idx]
		}
		return section
	}
	tabLabel := func(key MsgKey) string {
		return strings.Trim(sectionTitle(key), "* ")
	}
	commandText := func(command string) string {
		return "**" + command + "**  " + e.i18n.T(MsgKey(strings.TrimPrefix(command, "/")))
	}

	groups := helpCardGroups()
	current := groups[0]
	normalizedGroup := strings.ToLower(strings.TrimSpace(groupKey))
	for _, group := range groups {
		if group.key == normalizedGroup {
			current = group
			break
		}
	}

	cb := NewCard().Title(e.i18n.T(MsgHelpTitle), "blue")
	var tabs []CardButton
	for _, group := range groups {
		btnType := "default"
		if group.key == current.key {
			btnType = "primary"
		}
		tabs = append(tabs, Btn(tabLabel(group.titleKey), btnType, "nav:/help "+group.key))
	}
	for _, row := range splitHelpTabRows(true, tabs) {
		cb.ButtonsEqual(row...)
	}
	for _, item := range current.items {
		cb.ListItem(commandText(item.command), "▶", item.action)
	}
	cb.Note(e.i18n.T(MsgHelpTip))
	return cb.Build()
}

// GetAllCommands returns all available commands for bot menu registration.
// It projects the unified Manifest's built-in/custom command and Skill entries
// into the compact platform menu shape.
func (e *Engine) GetAllCommands() []BotCommandInfo {
	var commands []BotCommandInfo
	for _, capability := range e.agentCommandCapabilities(capabilitySnapshot{}) {
		if capability.Availability.State == CapabilityUnavailable {
			continue
		}
		description := capability.Description
		if e.i18n.IsZhLike() && capability.DescriptionZH != "" {
			description = capability.DescriptionZH
		}
		name := strings.TrimPrefix(strings.Fields(capability.Invocation)[0], "/")
		commands = append(commands, BotCommandInfo{Command: name, Description: description})
	}
	for _, skill := range e.agentSkillCapabilities("") {
		if skill.Availability.State == CapabilityUnavailable {
			continue
		}
		description := skill.Description
		if description == "" {
			description = "Skill"
		}
		commands = append(commands, BotCommandInfo{Command: skill.Name, Description: description, IsSkill: true})
	}
	return commands
}

// resolveModelAlias resolves a user-supplied string to a model name.
// It first checks for an exact alias match, then falls back to the original value
// (which may be a direct model name).
func resolveModelAlias(models []ModelOption, input string) string {
	for _, m := range models {
		if m.Alias != "" && strings.EqualFold(m.Alias, input) {
			return m.Name
		}
	}
	return input
}

func resolveModelSwitchTarget(input string, models []ModelOption) string {
	input = strings.TrimSpace(input)
	if idx, err := strconv.Atoi(input); err == nil && idx >= 1 && idx <= len(models) {
		return models[idx-1].Name
	}
	if resolved := resolveModelAlias(models, input); resolved != input {
		return resolved
	}
	for _, m := range models {
		if strings.EqualFold(m.Name, input) {
			return m.Name
		}
	}
	return input
}

func modelSwitchNeedsLookup(input string) bool {
	input = strings.TrimSpace(input)
	if input == "" {
		return false
	}
	if _, err := strconv.Atoi(input); err == nil {
		return true
	}
	return !strings.Contains(input, "/")
}

// switchModel applies a runtime model selection to the global engine agent and
// persists the change so reloads keep the selected default.
func (e *Engine) switchModel(target string) (string, error) {
	return e.switchModelOnAgent(e.agent, target, true)
}

// switchModelOnAgent applies a runtime model selection to the provided agent.
// When persistConfig is true, config-backed model/provider changes are saved so
// reloads keep the new default. Workspace-scoped runtime switches pass false.
func (e *Engine) switchModelOnAgent(agent Agent, target string, persistConfig bool) (string, error) {
	switcher, ok := agent.(ModelSwitcher)
	if !ok {
		return target, nil
	}

	providerSwitcher, ok := agent.(ProviderSwitcher)
	if !ok {
		if persistConfig && e.modelSaveFunc != nil {
			if err := e.modelSaveFunc(target); err != nil {
				return "", fmt.Errorf("save model: %w", err)
			}
		}
		switcher.SetModel(target)
		return target, nil
	}
	active := providerSwitcher.GetActiveProvider()
	if active == nil {
		if persistConfig && e.modelSaveFunc != nil {
			if err := e.modelSaveFunc(target); err != nil {
				return "", fmt.Errorf("save model: %w", err)
			}
		}
		switcher.SetModel(target)
		return target, nil
	}

	providers := providerSwitcher.ListProviders()
	updated, found := SetProviderModel(providers, active.Name, target)
	if !found {
		switcher.SetModel(target)
		return target, nil
	}
	if !persistConfig {
		switcher.SetModel(target)
		return target, nil
	}
	if persistConfig && e.providerModelSaveFunc != nil {
		if err := e.providerModelSaveFunc(active.Name, target); err != nil {
			return "", fmt.Errorf("save provider model %q: %w", active.Name, err)
		}
	}
	providerSwitcher.SetProviders(updated)
	switcher.SetModel(target)
	providerSwitcher.SetActiveProvider(active.Name)
	return target, nil
}

func (e *Engine) cmdReasoning(p Platform, msg *Message, args []string) {
	agent, sessions, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	if len(args) > 0 && (strings.EqualFold(args[0], "group") || strings.EqualFold(args[0], "chat")) {
		e.cmdGroupReasoning(p, msg, agent, args[1:])
		return
	}

	switcher, ok := agent.(ReasoningEffortSwitcher)
	if !ok {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgReasoningNotSupported))
		return
	}

	if len(args) == 0 {
		if e.chatKey(msg.SessionKey) != "" {
			e.replyWithCard(p, msg.ReplyCtx, e.renderReasoningCardForAgent(msg.SessionKey, agent))
			return
		}
		if !supportsCards(p) {
			efforts := switcher.AvailableReasoningEfforts()

			var sb strings.Builder
			current := switcher.GetReasoningEffort()
			if current == "" {
				sb.WriteString(e.i18n.T(MsgReasoningDefault))
			} else {
				sb.WriteString(e.i18n.Tf(MsgReasoningCurrent, current))
				sb.WriteString("\n")
			}
			sb.WriteString("\n")
			sb.WriteString(e.i18n.T(MsgReasoningListTitle))
			var buttons [][]ButtonOption
			var row []ButtonOption
			for i, effort := range efforts {
				marker := "  "
				if effort == current {
					marker = "> "
				}
				fmt.Fprintf(&sb, "%s%d. %s\n", marker, i+1, effort)

				label := effort
				if effort == current {
					label = "▶ " + label
				}
				row = append(row, ButtonOption{Text: label, Data: fmt.Sprintf("cmd:/reasoning %d", i+1)})
				if len(row) >= 3 {
					buttons = append(buttons, row)
					row = nil
				}
			}
			if len(row) > 0 {
				buttons = append(buttons, row)
			}
			sb.WriteString("\n")
			sb.WriteString(e.i18n.T(MsgReasoningUsage))
			e.replyWithButtons(p, msg.ReplyCtx, sb.String(), buttons)
			return
		}
		e.replyWithCard(p, msg.ReplyCtx, e.renderReasoningCardForAgent(msg.SessionKey, agent))
		return
	}

	efforts := switcher.AvailableReasoningEfforts()
	target := strings.ToLower(strings.TrimSpace(args[0]))
	if idx, err := strconv.Atoi(target); err == nil && idx >= 1 && idx <= len(efforts) {
		target = efforts[idx-1]
	}

	valid := false
	for _, effort := range efforts {
		if effort == target {
			valid = true
			break
		}
	}
	if !valid {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgReasoningUsage))
		return
	}

	switcher.SetReasoningEffort(target)
	e.cleanupInteractiveState(e.interactiveKeyForSessionKey(msg.SessionKey))

	s := sessions.GetOrCreateActive(msg.SessionKey)
	s.SetAgentSessionID("", "")
	s.ClearHistory()
	sessions.Save()

	e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgReasoningChanged, target))
}

func (e *Engine) cmdMode(p Platform, msg *Message, args []string) {
	agent, _, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	switcher, ok := agent.(ModeSwitcher)
	if !ok {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgModeNotSupported))
		return
	}

	if len(args) == 0 {
		if !supportsCards(p) {
			current := switcher.GetMode()
			modes := switcher.PermissionModes()
			var sb strings.Builder
			zhLike := e.i18n.IsZhLike()
			for _, m := range modes {
				suffix := ""
				if m.Key == current {
					if zhLike {
						suffix = "（当前）"
					} else {
						suffix = " (current)"
					}
				}
				if zhLike {
					fmt.Fprintf(&sb, "**%s**%s — %s\n", m.NameZh, suffix, m.DescZh)
				} else {
					fmt.Fprintf(&sb, "**%s**%s — %s\n", m.Name, suffix, m.Desc)
				}
			}
			sb.WriteString(e.modeUsageText(modes))

			var buttons [][]ButtonOption
			var row []ButtonOption
			for _, m := range modes {
				label := m.Name
				if zhLike {
					label = m.NameZh
				}
				row = append(row, ButtonOption{Text: label, Data: "cmd:/mode " + m.Key})
				if len(row) >= 2 {
					buttons = append(buttons, row)
					row = nil
				}
			}
			if len(row) > 0 {
				buttons = append(buttons, row)
			}
			e.replyWithButtons(p, msg.ReplyCtx, sb.String(), buttons)
			return
		}
		e.replyWithCard(p, msg.ReplyCtx, e.renderModeCard())
		return
	}

	target := strings.ToLower(args[0])
	switcher.SetMode(target)
	newMode := switcher.GetMode()
	appliedLive := e.applyLiveModeChange(msg.SessionKey, newMode)

	if !appliedLive {
		e.cleanupInteractiveState(e.interactiveKeyForSessionKey(msg.SessionKey))
	}

	modes := switcher.PermissionModes()
	displayName := newMode
	zhLike := e.i18n.IsZhLike()
	for _, m := range modes {
		if m.Key == newMode {
			if zhLike {
				displayName = m.NameZh
			} else {
				displayName = m.Name
			}
			break
		}
	}
	reply := fmt.Sprintf(e.i18n.T(MsgModeChanged), displayName)
	if appliedLive {
		reply += "\n\n(Current session updated immediately.)"
	}
	e.reply(p, msg.ReplyCtx, reply)
}

func (e *Engine) modeUsageText(modes []PermissionModeInfo) string {
	keys := make([]string, 0, len(modes))
	for _, mode := range modes {
		keys = append(keys, "`"+mode.Key+"`")
	}
	return e.i18n.Tf(MsgModeUsage, strings.Join(keys, " / "))
}

func (e *Engine) applyLiveModeChange(sessionKey, mode string) bool {
	iKey := e.interactiveKeyForSessionKey(sessionKey)
	e.interactiveMu.Lock()
	state, ok := e.interactiveStates[iKey]
	e.interactiveMu.Unlock()
	if !ok || state == nil || state.agentSession == nil || !state.agentSession.Alive() {
		return false
	}
	switcher, ok := state.agentSession.(LiveModeSwitcher)
	if !ok {
		return false
	}
	return switcher.SetLiveMode(mode)
}

func (e *Engine) cmdQuiet(p Platform, msg *Message, args []string) {
	// /quiet [full|compact|quiet]
	// Without argument: cycle full → quiet → compact → full.
	// With argument: set mode directly.
	var newMode string
	if len(args) > 0 {
		switch strings.ToLower(args[0]) {
		case "full", "compact", "quiet":
			newMode = strings.ToLower(args[0])
		default:
			e.reply(p, msg.ReplyCtx, "Usage: /quiet [full|compact|quiet]")
			return
		}
	} else {
		display, _ := e.displayRuntimeSnapshot()
		switch display.Mode {
		case "full", "":
			newMode = "quiet"
		case "quiet":
			newMode = "compact"
		default: // "compact" or unknown
			newMode = "full"
		}
	}

	display := e.updateDisplayConfig(func(cfg *DisplayCfg) {
		cfg.Mode = newMode
		switch newMode {
		case "compact", "quiet":
			cfg.ThinkingMessages = false
			cfg.ToolMessages = false
		default:
			cfg.ThinkingMessages = true
			cfg.ToolMessages = true
		}
	})

	if e.displaySaveFunc != nil {
		tm := display.ThinkingMessages
		tool := display.ToolMessages
		if err := e.displaySaveFunc(&newMode, &tm, nil, nil, &tool); err != nil {
			slog.Error("failed to persist display config after /quiet", "error", err)
		}
	}

	switch newMode {
	case "quiet":
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgQuietOn))
	case "compact":
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgDisplayModeCompact))
	default:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgQuietOff))
	}
}

func (e *Engine) cmdTTS(p Platform, msg *Message, args []string) {
	if e.tts == nil || !e.tts.Enabled || e.tts.TTS == nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTTSNotEnabled))
		return
	}
	if len(args) == 0 {
		providerStr := e.tts.Provider
		if providerStr == "" {
			providerStr = "unknown"
		}
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgTTSStatus), e.tts.GetTTSMode(), providerStr))
		return
	}
	switch args[0] {
	case "always", "voice_only":
		mode := args[0]
		e.tts.SetTTSMode(mode)
		if e.ttsSaveFunc != nil {
			if err := e.ttsSaveFunc(mode); err != nil {
				slog.Warn("tts: failed to persist mode", "error", err)
			}
		}
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgTTSSwitched), mode))
	default:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTTSUsage))
	}
}

func (e *Engine) cmdStop(p Platform, msg *Message) {
	// /stop only tears down the live agent process; it preserves the stored
	// AgentSessionID so the next message can --resume the conversation. This
	// matches the card-button stop path (see executeCardAction "/stop"). The
	// session-tracking write-back keeps AgentSessionID pointing at Claude's
	// latest forked session, so resuming after /stop is safe and no longer
	// triggers the recycling loop from issue #830.
	iKey := e.interactiveKeyForSessionKey(msg.SessionKey)
	if !e.stopInteractiveSession(iKey, p, msg.ReplyCtx) {
		// Fallback: try suffix scan in case interactiveKeyForSessionKey
		// resolved a different key than the one used to store the state
		// (e.g. workspace binding lookup inconsistency).
		if found := e.findInteractiveKeyForSession(msg.SessionKey); found != "" && found != iKey {
			if e.stopInteractiveSession(found, p, msg.ReplyCtx) {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgExecutionStopped))
				return
			}
		}
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgNoExecution))
		return
	}
	e.reply(p, msg.ReplyCtx, e.i18n.T(MsgExecutionStopped))
}

// cmdCancel stops the current execution and starts a fresh session.
// Unlike /stop which only halts execution, /cancel also resets the session
// so the user can immediately continue with new instructions.
func (e *Engine) cmdCancel(p Platform, msg *Message) {
	_, sessions, interactiveKey, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	slog.Info("cmdCancel: stopping execution and creating new session", "session_key", msg.SessionKey)

	// Stop the current execution (like /stop)
	stopped := e.stopInteractiveSession(interactiveKey, p, msg.ReplyCtx)
	if !stopped {
		// No execution in progress, but still create a new session
		slog.Debug("cmdCancel: no execution to stop, proceeding with new session", "session_key", msg.SessionKey)
	}

	// Clear old session's agent session ID so it cannot be resumed
	old := sessions.GetOrCreateActive(msg.SessionKey)
	old.SetAgentSessionID("", "")
	old.ClearHistory()
	sessions.Save()

	// Create a new session (like /new)
	sessions.NewSession(msg.SessionKey, "")

	e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSessionCancelled))
}

func (e *Engine) stopInteractiveSession(sessionKey string, quietPlatform Platform, quietReplyCtx any) bool {
	return e.stopInteractiveSessionWithOptions(sessionKey, true)
}

func (e *Engine) stopInteractiveSessionSilently(sessionKey string) bool {
	return e.stopInteractiveSessionWithOptions(sessionKey, false)
}

func (e *Engine) stopInteractiveSessionWithOptions(sessionKey string, userStop bool) bool {
	e.interactiveMu.Lock()
	state, ok := e.interactiveStates[sessionKey]
	if !ok || state == nil {
		e.interactiveMu.Unlock()
		return false
	}

	// Stop unsolicited reader before touching state to avoid races.
	e.stopUnsolicitedReader(state)

	state.mu.Lock()
	pending := state.pending
	state.pending = nil
	agentSession := state.agentSession
	if userStop {
		state.activity.phase("stopping")
	} else {
		state.activity.discard()
	}
	state.chatRecovery.finish()
	for _, queued := range state.pendingMessages {
		queued.chatRecovery.finish()
	}
	closeTarget := sessionCloseTarget{platform: state.platform, replyCtx: state.replyCtx, userStop: true}
	currentMessageID := state.currentMessageID
	cancelPreparation := state.contextPreparationCancel
	cancelSteerPreparation := state.steerContextCancel
	state.mu.Unlock()
	if cancelPreparation != nil {
		cancelPreparation()
	}
	if cancelSteerPreparation != nil {
		cancelSteerPreparation()
	}
	if !userStop {
		state.cancelTurnSilently(currentMessageID)
	}

	// If the agent session supports graceful turn cancellation (e.g. ACP),
	// send a cancel notification and keep the session alive for the next
	// user message, rather than killing the process and destroying state.
	if canceller, ok := agentSession.(AgentSessionCanceller); ok && agentSession != nil {
		// Keep the state in the map so the next message reuses this session.
		// Don't markStopped — the session is still usable.
		// Don't delete from interactiveStates — keep it alive.
		e.interactiveMu.Unlock()

		if pending != nil {
			pending.resolve()
		}
		if userStop {
			e.notifyDroppedQueuedMessages(state, fmt.Errorf("session cancelled"))
		} else {
			state.mu.Lock()
			state.pendingMessages = nil
			state.syncQueueActivityLocked()
			state.mu.Unlock()
		}

		// Mark eventsNeedResync so the next turn drains stale events from
		// the cancelled turn before processing fresh input.
		state.mu.Lock()
		state.eventsNeedResync = true
		state.mu.Unlock()

		cancelErr := canceller.CancelTurn()
		if cancelErr != nil {
			slog.Warn("agent session CancelTurn failed, falling back to Close",
				"session_key", sessionKey, "error", cancelErr)
			// The cancellation path released the map lock above.
			e.interactiveMu.Lock()
			if e.interactiveStates[sessionKey] != state {
				e.closeAgentSessionAsync(sessionKey, agentSession, closeTarget)
				e.interactiveMu.Unlock()
				return true
			}
			goto normalCleanup
		}

		slog.Info("agent session turn cancelled, session kept alive",
			"session_key", sessionKey)

		e.hooks.Emit(HookEvent{
			Event:      HookEventSessionEnded,
			SessionKey: sessionKey,
		})

		return true
	}

normalCleanup:
	state.markStoppedBy(userStop)
	// Register before removing the state so a following message sees the fence.
	e.closeAgentSessionAsync(sessionKey, agentSession, closeTarget)
	delete(e.interactiveStates, sessionKey)
	e.interactiveMu.Unlock()

	if pending != nil {
		pending.resolve()
	}
	if userStop {
		e.notifyDroppedQueuedMessages(state, fmt.Errorf("session reset"))
	} else {
		state.mu.Lock()
		state.pendingMessages = nil
		state.mu.Unlock()
	}

	e.hooks.Emit(HookEvent{
		Event:      HookEventSessionEnded,
		SessionKey: sessionKey,
	})

	return true
}

func (e *Engine) cmdCompress(p Platform, msg *Message) {
	agent, sessions, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	compressor, ok := agent.(ContextCompressor)
	if !ok || compressor.CompressCommand() == "" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCompressNotSupported))
		return
	}

	iKey := e.interactiveKeyForSessionKey(msg.SessionKey)
	e.interactiveMu.Lock()
	state, hasState := e.interactiveStates[iKey]
	e.interactiveMu.Unlock()

	if !hasState || state == nil {
		// Fallback: suffix scan for multi-workspace key mismatch
		if found := e.findInteractiveKeyForSession(msg.SessionKey); found != "" && found != iKey {
			e.interactiveMu.Lock()
			state, hasState = e.interactiveStates[found]
			e.interactiveMu.Unlock()
		}
	}

	if !hasState || state == nil || state.agentSession == nil || !state.agentSession.Alive() {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCompressNoSession))
		return
	}

	session := sessions.GetOrCreateActive(msg.SessionKey)
	if !session.TryLock() {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPreviousProcessing))
		return
	}

	e.send(p, msg.ReplyCtx, e.i18n.T(MsgCompressing))

	done := e.updates().retainWork()
	go func() { defer done(); e.runCompress(state, session, sessions, iKey, p, msg.ReplyCtx, false) }()
}

// runCompress sends the agent's compress command and handles results.
// If autoTriggered is true, suppress user-visible "compressing" and completion messages.
func (e *Engine) runCompress(state *interactiveState, session *Session, sessions *SessionManager, iKey string, p Platform, replyCtx any, auto bool) {
	// session.Unlock() is called inside drainQueuedMessagesAfterCompress
	// while holding state.mu to close the race window. Deferred fallback
	// ensures the lock is released on early-return paths.
	compressUnlocked := false
	defer func() {
		if !compressUnlocked {
			session.Unlock()
		}
	}()

	// Stop unsolicited reader before taking event channel ownership.
	e.stopUnsolicitedReader(state)

	state.mu.Lock()
	state.platform = p
	state.replyCtx = replyCtx
	state.mu.Unlock()

	drainEvents(state.agentSession.Events())

	compressor, ok := e.agent.(ContextCompressor)
	if !ok || compressor.CompressCommand() == "" {
		if !auto {
			e.reply(p, replyCtx, e.i18n.T(MsgCompressNotSupported))
		}
		return
	}

	cmd := compressor.CompressCommand()
	state.steerMu.Lock()
	state.mu.Lock()
	turnAgent := state.agent
	agentSession := state.agentSession
	speedTier := sessions.ServiceTier(session)
	state.activeServiceTier = speedTier
	state.activeAnswerProfile = ""
	state.mu.Unlock()
	state.steerMu.Unlock()
	if turnAgent == nil {
		turnAgent = e.agent
	}
	overrides := agentTurnOverrides{serviceTier: speedTier, restoreDefaults: session.TurnDefaultsRequired()}
	if err := e.sendAgentTurnWithOverrides(turnAgent, agentSession, cmd, nil, nil, overrides); err != nil {
		if !auto {
			e.reply(p, replyCtx, e.agentErrorText(state, err))
		}
		if !state.agentSession.Alive() {
			e.cleanupInteractiveState(iKey)
		}
		return
	}

	e.processCompressEvents(state, session, sessions, iKey, p, replyCtx, &compressUnlocked, auto)
}

// processCompressEvents drains agent events after a compress command.
// Unlike processInteractiveEvents it does NOT record history and treats
// an empty result as success rather than "(empty response)".
func (e *Engine) processCompressEvents(state *interactiveState, session *Session, sessions *SessionManager, sessionKey string, p Platform, replyCtx any, unlocked *bool, auto bool) {

	var textParts []string
	events := state.agentSession.Events()
	stopCh := state.stopSignal()

	var idleTimer *time.Timer
	var idleCh <-chan time.Time
	if e.eventIdleTimeout > 0 {
		idleTimer = time.NewTimer(e.eventIdleTimeout)
		defer idleTimer.Stop()
		idleCh = idleTimer.C
	}

	for {
		var event Event
		var ok bool

		select {
		case <-stopCh:
			return
		case event, ok = <-events:
			if !ok {
				e.cleanupInteractiveState(sessionKey, state)
				if !auto {
					if len(textParts) > 0 {
						e.send(p, replyCtx, strings.Join(textParts, ""))
					} else {
						e.reply(p, replyCtx, e.i18n.T(MsgCompressDone))
					}
				}
				e.notifyDroppedQueuedMessages(state, fmt.Errorf("agent process exited during compress"))
				return
			}
		case <-idleCh:
			if !auto {
				e.send(p, replyCtx, fmt.Sprintf(e.i18n.T(MsgError), "compress timed out"))
			}
			e.cleanupInteractiveState(sessionKey, state)
			e.notifyDroppedQueuedMessages(state, fmt.Errorf("compress timed out"))
			return
		case <-e.ctx.Done():
			return
		}

		if state.isStopped() {
			return
		}

		if idleTimer != nil {
			if !idleTimer.Stop() {
				select {
				case <-idleTimer.C:
				default:
				}
			}
			idleTimer.Reset(e.eventIdleTimeout)
		}

		switch event.Type {
		case EventText:
			if !auto && event.Content != "" {
				textParts = append(textParts, event.Content)
			}
		case EventSessionRecovery:
			processor := &turnProcessor{engine: e, state: state, session: session, sessions: sessions}
			err := processor.adoptRecoveredSession(event)
			if event.RecoveryReady != nil {
				event.RecoveryReady <- err
			}
		case EventToolResult:
			if !auto {
				out := strings.TrimSpace(event.Content)
				if out == "" {
					out = strings.TrimSpace(event.ToolResult)
				}
				if out == "" {
					break
				}
				tn := strings.TrimSpace(event.ToolName)
				if tn == "" {
					tn = "tool"
				}
				textParts = append(textParts, fmt.Sprintf(e.i18n.T(MsgToolResult), tn, out)+"\n")
			}
		case EventResult:
			result := event.Content
			if result == "" && len(textParts) > 0 {
				result = strings.Join(textParts, "")
			}
			if !auto {
				if result != "" {
					e.send(p, replyCtx, result)
				} else {
					e.reply(p, replyCtx, e.i18n.T(MsgCompressDone))
				}
			}

			// After compress succeeds, process any queued messages instead of dropping them.
			e.drainQueuedMessagesAfterCompress(state, session, sessions, sessionKey, unlocked)
			return
		case EventError:
			feedbackKey, feedbackUser := state.feedbackIdentity()
			if event.Error != nil {
				e.recordFeedbackFailure(state, "compression", event.Error)
			}
			if !auto && event.Error != nil {
				e.reply(p, replyCtx, e.agentErrorText(state, event.Error))
				e.maybeSendFeedbackErrorHint(p, replyCtx, feedbackKey, feedbackUser, event.Error)
			}
			// Only drop queued messages if the agent is dead; some agents
			// emit per-turn EventError while staying alive.
			if !state.agentSession.Alive() {
				e.notifyDroppedQueuedMessages(state, event.Error)
			} else {
				// Agent survived — try to process queued messages.
				e.drainQueuedMessagesAfterCompress(state, session, sessions, sessionKey, unlocked)
			}
			return
		case EventPermissionRequest:
			_ = state.agentSession.RespondPermission(event.RequestID, PermissionResult{
				Behavior:     "allow",
				UpdatedInput: event.ToolInputRaw,
			})
		}
	}
}

// drainQueuedMessagesAfterCompress processes any messages that were queued
// during a /compress operation. It sends each one to the agent and runs the
// full interactive event loop for it.
func (e *Engine) drainQueuedMessagesAfterCompress(state *interactiveState, session *Session, sessions *SessionManager, sessionKey string, unlocked *bool) {
	if e.drainPendingMessages(state, session, sessions, sessionKey) {
		*unlocked = true
	}
	e.dispatchDeferredRestartAfterDrain(state, session, unlocked)
}

func (e *Engine) cmdAllow(p Platform, msg *Message, args []string) {
	agent, _, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	if len(args) == 0 {
		if auth, ok := agent.(ToolAuthorizer); ok {
			tools := auth.GetAllowedTools()
			if len(tools) == 0 {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgNoToolsAllowed))
			} else {
				e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCurrentTools), strings.Join(tools, ", ")))
			}
		} else {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgToolAuthNotSupported))
		}
		return
	}

	toolName := strings.TrimSpace(args[0])
	if auth, ok := agent.(ToolAuthorizer); ok {
		if err := auth.AddAllowedTools(toolName); err != nil {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgToolAllowFailed), err))
			return
		}
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgToolAllowedNew), toolName))
	} else {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgToolAuthNotSupported))
	}
}

func (e *Engine) cmdProvider(p Platform, msg *Message, args []string) {
	agent, sessions, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	switcher, ok := agent.(ProviderSwitcher)
	if !ok {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgProviderNotSupported))
		return
	}

	if len(args) == 0 {
		if supportsCards(p) {
			e.replyWithCard(p, msg.ReplyCtx, e.renderProviderCard())
			return
		}

		current := switcher.GetActiveProvider()
		providers := switcher.ListProviders()
		if current == nil && len(providers) == 0 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgProviderNone))
			return
		}

		var sb strings.Builder
		if current != nil {
			fmt.Fprintf(&sb, e.i18n.T(MsgProviderCurrent), current.Name)
			sb.WriteString("\n\n")
		}
		sb.WriteString(e.i18n.T(MsgProviderListTitle))
		for _, prov := range providers {
			marker := "  "
			if current != nil && prov.Name == current.Name {
				marker = "▶ "
			}
			detail := prov.Name
			if prov.BaseURL != "" {
				detail += " (" + prov.BaseURL + ")"
			}
			if prov.Model != "" {
				detail += " [" + prov.Model + "]"
			}
			fmt.Fprintf(&sb, "%s%s\n", marker, detail)
		}
		sb.WriteString("\n" + e.i18n.T(MsgProviderSwitchHint))
		e.reply(p, msg.ReplyCtx, sb.String())
		return
	}

	sub := matchSubCommand(strings.ToLower(args[0]), []string{
		"list", "add", "remove", "switch", "current", "clear", "reset", "none",
	})
	switch sub {
	case "list":
		providers := switcher.ListProviders()
		if len(providers) == 0 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgProviderListEmpty))
			return
		}
		current := switcher.GetActiveProvider()
		var sb strings.Builder
		sb.WriteString(e.i18n.T(MsgProviderListTitle))
		for _, prov := range providers {
			marker := "  "
			if current != nil && prov.Name == current.Name {
				marker = "▶ "
			}
			detail := prov.Name
			if prov.BaseURL != "" {
				detail += " (" + prov.BaseURL + ")"
			}
			if prov.Model != "" {
				detail += " [" + prov.Model + "]"
			}
			fmt.Fprintf(&sb, "%s%s\n", marker, detail)
		}
		sb.WriteString("\n" + e.i18n.T(MsgProviderSwitchHint))
		e.reply(p, msg.ReplyCtx, sb.String())

	case "add":
		e.cmdProviderAdd(p, msg, switcher, args[1:])

	case "remove", "rm", "delete":
		e.cmdProviderRemove(p, msg, switcher, args[1:])

	case "switch":
		if len(args) < 2 {
			e.reply(p, msg.ReplyCtx, "Usage: /provider switch <name>")
			return
		}
		e.switchProvider(p, msg, sessions, switcher, args[1])

	case "current":
		current := switcher.GetActiveProvider()
		if current == nil {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgProviderNone))
			return
		}
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderCurrent), current.Name))

	case "clear", "reset", "none":
		switcher.SetActiveProvider("")
		e.cleanupInteractiveState(e.interactiveKeyForSessionKey(msg.SessionKey))
		{
			s := sessions.GetOrCreateActive(msg.SessionKey)
			s.SetAgentSessionID("", "")
			s.ClearHistory()
			s.SetActiveProvider("")
			sessions.Save()
		}
		// Only persist to global config when operating on the global agent;
		// in workspace mode the provider state lives on the per-workspace agent.
		if sessions == e.sessions && e.providerSaveFunc != nil {
			if err := e.providerSaveFunc(""); err != nil {
				slog.Error("failed to save provider", "error", err)
			}
		}
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgProviderCleared))

	default:
		e.switchProvider(p, msg, sessions, switcher, args[0])
	}
}

func (e *Engine) cmdProviderAdd(p Platform, msg *Message, switcher ProviderSwitcher, args []string) {
	if len(args) == 0 {
		if supportsCards(p) {
			e.replyWithCard(p, msg.ReplyCtx, e.renderProviderAddCard(msg.SessionKey))
			return
		}
		if _, ok := p.(InlineButtonSender); ok {
			if btns := e.providerAddPresetButtons(); len(btns) > 0 {
				e.replyWithButtons(p, msg.ReplyCtx,
					e.i18n.T(MsgProviderAddPickHint), btns)
				return
			}
		}
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgProviderAddUsage))
		return
	}

	// "/provider add <preset_name>" (1 arg) — check if it matches a preset
	if len(args) == 1 {
		if e.tryProviderAddPreset(p, msg, switcher, args[0]) {
			return
		}
	}

	var prov ProviderConfig

	// Join args back; detect JSON (starts with '{') vs positional
	raw := strings.Join(args, " ")
	raw = strings.TrimSpace(raw)

	if strings.HasPrefix(raw, "{") {
		// JSON format: /provider add {"name":"relay","api_key":"sk-xxx",...}
		var jp struct {
			Name    string            `json:"name"`
			APIKey  string            `json:"api_key"`
			BaseURL string            `json:"base_url"`
			Model   string            `json:"model"`
			Env     map[string]string `json:"env"`
		}
		if err := json.Unmarshal([]byte(raw), &jp); err != nil {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderAddFailed), "invalid JSON: "+err.Error()))
			return
		}
		if jp.Name == "" {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderAddFailed), "\"name\" is required"))
			return
		}
		prov = ProviderConfig{Name: jp.Name, APIKey: jp.APIKey, BaseURL: jp.BaseURL, Model: jp.Model, Env: jp.Env}
	} else {
		// Positional: /provider add <name> <api_key> [base_url] [model]
		if len(args) < 2 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgProviderAddUsage))
			return
		}
		prov.Name = args[0]
		prov.APIKey = args[1]
		if len(args) > 2 {
			prov.BaseURL = args[2]
		}
		if len(args) > 3 {
			prov.Model = args[3]
		}
	}

	// Check for duplicates
	for _, existing := range switcher.ListProviders() {
		if existing.Name == prov.Name {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderAddFailed), fmt.Sprintf("provider %q already exists", prov.Name)))
			return
		}
	}

	// Add to runtime
	updated := append(switcher.ListProviders(), prov)
	switcher.SetProviders(updated)

	// Persist to config
	if e.providerAddSaveFunc != nil {
		if err := e.providerAddSaveFunc(prov); err != nil {
			slog.Error("failed to persist provider", "error", err)
		}
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderAdded), prov.Name, prov.Name))
}

func (e *Engine) cmdProviderRemove(p Platform, msg *Message, switcher ProviderSwitcher, args []string) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, "Usage: /provider remove <name>")
		return
	}
	name := args[0]

	providers := switcher.ListProviders()
	found := false
	var remaining []ProviderConfig
	for _, prov := range providers {
		if prov.Name == name {
			found = true
		} else {
			remaining = append(remaining, prov)
		}
	}

	if !found {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderNotFound), name))
		return
	}

	// If removing the active provider, clear it
	active := switcher.GetActiveProvider()
	switcher.SetProviders(remaining)
	if active != nil && active.Name == name {
		// No active provider after removal
		slog.Info("removed active provider, clearing selection", "name", name)
	}

	// Persist
	if e.providerRemoveSaveFunc != nil {
		if err := e.providerRemoveSaveFunc(name); err != nil {
			slog.Error("failed to persist provider removal", "error", err)
		}
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderRemoved), name))
}

// resetAllSessions resets the agent session ID and clears history for all
// active sessions. Used when the provider changes via the management API
// (where there is no single session key context).
func (e *Engine) resetAllSessions() {
	for _, s := range e.sessions.AllSessions() {
		s.SetAgentSessionID("", "")
		s.ClearHistory()
	}
	e.sessions.Save()
}

func (e *Engine) switchProvider(p Platform, msg *Message, sessions *SessionManager, switcher ProviderSwitcher, name string) {
	if !switcher.SetActiveProvider(name) {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderNotFound), name))
		return
	}
	e.cleanupInteractiveState(e.interactiveKeyForSessionKey(msg.SessionKey))

	s := sessions.GetOrCreateActive(msg.SessionKey)
	s.SetAgentSessionID("", "")
	s.ClearHistory()
	// Persist the provider choice so that a subsequent --resume after a
	// codex-on-lark process restart can re-bind the agent's activeIdx; without
	// this the agent reverts to its default provider while the saved
	// agent_session_id keeps the conversation going, producing "model X
	// does not exist" errors against the wrong base_url. See codex-on-lark
	// internal task t-20260614-qp7xnl.
	s.SetActiveProvider(name)
	sessions.Save()

	// Only persist to global config when operating on the global agent;
	// in workspace mode the provider state lives on the per-workspace agent.
	if sessions == e.sessions && e.providerSaveFunc != nil {
		if err := e.providerSaveFunc(name); err != nil {
			slog.Error("failed to save provider", "error", err)
		}
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderSwitched), name))
}

// handlePendingProviderAdd checks for a pending provider add state (from the
// card-driven add flow) and completes the add if the user sends the required input.
func (e *Engine) handlePendingProviderAdd(p Platform, msg *Message, content string, interactiveKey string) bool {
	if strings.HasPrefix(content, "/") {
		return false
	}
	if interactiveKey == "" {
		interactiveKey = e.interactiveKeyForSessionKey(msg.SessionKey)
	}
	e.interactiveMu.Lock()
	state := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if state == nil {
		return false
	}
	state.mu.Lock()
	pa := state.pendingProviderAdd
	if pa == nil {
		state.mu.Unlock()
		return false
	}
	paCopy := *pa
	state.pendingProviderAdd = nil
	state.mu.Unlock()

	switcher, ok := e.agent.(ProviderSwitcher)
	if !ok {
		return false
	}

	var prov ProviderConfig
	switch paCopy.phase {
	case "preset":
		apiKey := strings.TrimSpace(content)
		if apiKey == "" {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgProviderAddUsage))
			return true
		}
		prov = ProviderConfig{
			Name:             paCopy.name,
			APIKey:           apiKey,
			BaseURL:          paCopy.baseURL,
			Model:            paCopy.model,
			CodexWireAPI:     paCopy.codexWireAPI,
			CodexHTTPHeaders: paCopy.codexHTTPHeaders,
		}
	case "other":
		fields := strings.Fields(content)
		if len(fields) < 2 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgProviderAddUsage))
			return true
		}
		prov.Name = fields[0]
		prov.APIKey = fields[1]
		if len(fields) > 2 {
			prov.BaseURL = fields[2]
		}
		if len(fields) > 3 {
			prov.Model = fields[3]
		}
	default:
		return false
	}

	for _, existing := range switcher.ListProviders() {
		if existing.Name == prov.Name {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderAddFailed), fmt.Sprintf("provider %q already exists", prov.Name)))
			return true
		}
	}

	updated := append(switcher.ListProviders(), prov)
	switcher.SetProviders(updated)
	if e.providerAddSaveFunc != nil {
		if err := e.providerAddSaveFunc(prov); err != nil {
			slog.Error("failed to persist provider", "error", err)
		}
	}
	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgProviderAdded), prov.Name, prov.Name))
	return true
}

// setPendingProviderAdd stores a pending provider add state for the card-driven flow.
func (e *Engine) setPendingProviderAdd(sessionKey string, pa *pendingProviderAddState) {
	interactiveKey := e.interactiveKeyForSessionKey(sessionKey)
	e.interactiveMu.Lock()
	state, ok := e.interactiveStates[interactiveKey]
	if !ok {
		state = &interactiveState{}
		e.interactiveStates[interactiveKey] = state
	}
	e.interactiveMu.Unlock()
	state.mu.Lock()
	state.pendingProviderAdd = pa
	state.mu.Unlock()
}

// getPendingProviderAdd retrieves pending provider add state without removing it.
func (e *Engine) getPendingProviderAdd(sessionKey string) *pendingProviderAddState {
	interactiveKey := e.interactiveKeyForSessionKey(sessionKey)
	e.interactiveMu.Lock()
	state := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if state == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.pendingProviderAdd == nil {
		return nil
	}
	cp := *state.pendingProviderAdd
	return &cp
}

// providerAddPresetButtons builds inline keyboard rows for platforms
// that support InlineButtonSender but not full cards.
func (e *Engine) providerAddPresetButtons() [][]ButtonOption {
	agentType := e.agent.Name()
	presets, err := FetchProviderPresets()
	if err != nil || presets == nil || len(presets.Providers) == 0 {
		return nil
	}
	var rows [][]ButtonOption
	var row []ButtonOption
	for _, preset := range presets.Providers {
		if !preset.SupportsAgent(agentType) {
			continue
		}
		row = append(row, ButtonOption{
			Text: preset.DisplayName,
			Data: "cmd:/provider add " + preset.Name,
		})
		if len(row) == 2 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}

// tryProviderAddPreset handles "/provider add <name>" with a single arg that
// matches a preset name — sets up the pending API key flow.
func (e *Engine) tryProviderAddPreset(p Platform, msg *Message, switcher ProviderSwitcher, presetName string) bool {
	agentType := e.agent.Name()
	presets, err := FetchProviderPresets()
	if err != nil || presets == nil {
		return false
	}
	for _, preset := range presets.Providers {
		if preset.Name != presetName {
			continue
		}
		ac := preset.AgentConfig(agentType)
		if ac == nil {
			continue
		}
		pa := &pendingProviderAddState{
			phase:     "preset",
			name:      preset.Name,
			baseURL:   ac.BaseURL,
			model:     ac.Model,
			inviteURL: preset.InviteURL,
		}
		if ac.CodexConfig != nil {
			pa.codexWireAPI = ac.CodexConfig.WireAPI
			pa.codexHTTPHeaders = ac.CodexConfig.HTTPHeaders
		}
		e.setPendingProviderAdd(msg.SessionKey, pa)
		displayName := preset.DisplayName
		if displayName == "" {
			displayName = preset.Name
		}
		prompt := fmt.Sprintf(e.i18n.T(MsgProviderAddApiKeyPrompt), displayName)
		if preset.InviteURL != "" {
			prompt += "\n\n" + fmt.Sprintf(e.i18n.T(MsgProviderAddInviteHint), preset.InviteURL)
		}
		e.reply(p, msg.ReplyCtx, prompt)
		return true
	}
	return false
}

// ──────────────────────────────────────────────────────────────
// Helpers
// ──────────────────────────────────────────────────────────────

// SendToSession sends a message to an active session from an external caller (API/CLI).
// If sessionKey is empty, it picks the first active session.
func (e *Engine) SendToSession(sessionKey, message string) error {
	return e.SendToSessionWithAttachments(sessionKey, message, nil, nil, nil, false)
}

// SendOptions controls optional behavior for external send callers.
type SendOptions struct {
	WorkDir string
	AtUsers []string
	AtAll   bool
}

func (e *Engine) SendToSessionWithAttachments(sessionKey, message string, images []ImageAttachment, files []FileAttachment, atUsers []string, atAll bool) error {
	return e.SendToSessionWithOptions(sessionKey, message, images, files, SendOptions{AtUsers: atUsers, AtAll: atAll})
}

func (e *Engine) SendToSessionWithOptions(sessionKey, message string, images []ImageAttachment, files []FileAttachment, opts SendOptions) error {
	if strings.TrimSpace(opts.WorkDir) != "" {
		workDir, useWorkDirSession, err := e.resolveSendWorkDir(opts.WorkDir)
		if err != nil {
			return err
		}
		if useWorkDirSession {
			return e.SendToSessionInWorkDir(sessionKey, message, images, files, workDir, opts.AtUsers, opts.AtAll)
		}
	}

	target, err := e.resolveSessionTarget(sessionKey, len(images) > 0 || len(files) > 0)
	if err != nil {
		return err
	}
	p, replyCtx := target.platform, target.replyCtx

	if message == "" && len(images) == 0 && len(files) == 0 {
		return fmt.Errorf("message or attachment is required")
	}
	if (len(images) > 0 || len(files) > 0) && !e.attachmentSendEnabled {
		return ErrAttachmentSendDisabled
	}

	var imageSender ImageSender
	if len(images) > 0 {
		var ok bool
		imageSender, ok = p.(ImageSender)
		if !ok {
			return fmt.Errorf("platform %s: %w", p.Name(), ErrNotSupported)
		}
	}

	var fileSender FileSender
	if len(files) > 0 {
		var ok bool
		fileSender, ok = p.(FileSender)
		if !ok {
			return fmt.Errorf("platform %s: %w", p.Name(), ErrNotSupported)
		}
	}

	if message != "" {
		if err := e.waitOutgoing(p); err != nil {
			return err
		}
		// Use AtMentionSender when @users specified and platform supports it
		if len(opts.AtUsers) > 0 || opts.AtAll {
			if atSender, ok := p.(AtMentionSender); ok {
				if err := atSender.ReplyWithAt(e.ctx, replyCtx, message, opts.AtUsers, opts.AtAll); err != nil {
					return err
				}
			} else {
				if err := p.Send(e.ctx, replyCtx, message); err != nil {
					return err
				}
			}
		} else {
			if err := p.Send(e.ctx, replyCtx, message); err != nil {
				return err
			}
		}
		if target.state != nil {
			target.state.mu.Lock()
			target.state.sideText = strings.TrimSpace(message)
			target.state.mu.Unlock()
		}
	}
	if err := e.sendImages(p, replyCtx, imageSender, images); err != nil {
		return err
	}
	for _, file := range files {
		if err := e.waitOutgoing(p); err != nil {
			return err
		}
		if err := fileSender.SendFile(e.ctx, replyCtx, file); err != nil {
			return err
		}
	}
	return nil
}

type sendTarget struct {
	state      *interactiveState
	platform   Platform
	replyCtx   any
	sessionKey string
}

func (e *Engine) SendToSessionInWorkDir(sessionKey, message string, images []ImageAttachment, files []FileAttachment, workDir string, atUsers []string, atAll bool) error {
	if message == "" && len(images) == 0 && len(files) == 0 {
		return fmt.Errorf("message or attachment is required")
	}
	if (len(images) > 0 || len(files) > 0) && !e.attachmentSendEnabled {
		return ErrAttachmentSendDisabled
	}

	target, err := e.resolveSessionTarget(sessionKey, len(images) > 0 || len(files) > 0)
	if err != nil {
		return err
	}

	_, sessions, err := e.getOrCreateWorkspaceAgent(workDir)
	if err != nil {
		return err
	}
	session := sessions.NewSession(target.sessionKey, "send")
	if message != "" {
		session.AddHistory("assistant", message)
	}
	sessions.Save()
	e.bindSendWorkDir(target.sessionKey, workDir)

	var imageSender ImageSender
	if len(images) > 0 {
		var ok bool
		imageSender, ok = target.platform.(ImageSender)
		if !ok {
			return fmt.Errorf("platform %s: %w", target.platform.Name(), ErrNotSupported)
		}
	}

	var fileSender FileSender
	if len(files) > 0 {
		var ok bool
		fileSender, ok = target.platform.(FileSender)
		if !ok {
			return fmt.Errorf("platform %s: %w", target.platform.Name(), ErrNotSupported)
		}
	}

	if message != "" {
		if err := e.waitOutgoing(target.platform); err != nil {
			return err
		}
		if len(atUsers) > 0 || atAll {
			if atSender, ok := target.platform.(AtMentionSender); ok {
				if err := atSender.ReplyWithAt(e.ctx, target.replyCtx, message, atUsers, atAll); err != nil {
					return err
				}
			} else if err := target.platform.Send(e.ctx, target.replyCtx, message); err != nil {
				return err
			}
		} else {
			if err := target.platform.Send(e.ctx, target.replyCtx, message); err != nil {
				return err
			}
		}
		if target.state != nil {
			target.state.mu.Lock()
			target.state.sideText = strings.TrimSpace(message)
			target.state.mu.Unlock()
		}
	}
	if err := e.sendImages(target.platform, target.replyCtx, imageSender, images); err != nil {
		return err
	}
	for _, file := range files {
		if err := e.waitOutgoing(target.platform); err != nil {
			return err
		}
		if err := fileSender.SendFile(e.ctx, target.replyCtx, file); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) resolveSessionTarget(sessionKey string, attachments bool) (sendTarget, error) {
	e.interactiveMu.Lock()

	resolvedSessionKey := sessionKey
	var state *interactiveState
	if sessionKey != "" {
		state = e.interactiveStates[sessionKey]
		if state == nil && e.multiWorkspace {
			if iKey := e.interactiveKeyForSessionKeyLocked(sessionKey); iKey != sessionKey {
				state = e.interactiveStates[iKey]
			}
		}
	} else if len(e.interactiveStates) == 1 {
		for key, s := range e.interactiveStates {
			resolvedSessionKey = key
			state = s
			break
		}
	} else if len(e.interactiveStates) > 1 && attachments {
		e.interactiveMu.Unlock()
		return sendTarget{}, fmt.Errorf("multiple active sessions; must specify --session to send attachments")
	} else {
		for key, s := range e.interactiveStates {
			resolvedSessionKey = key
			state = s
			break
		}
	}
	e.interactiveMu.Unlock()

	var p Platform
	var replyCtx any
	if state != nil {
		state.mu.Lock()
		p = state.platform
		replyCtx = state.replyCtx
		state.mu.Unlock()
	}

	if p == nil && resolvedSessionKey != "" {
		targetPlatform, _, strippedKey, resolveErr := e.resolvePlatformSessionTarget(resolvedSessionKey)
		if resolveErr == nil {
			reconstructed, err := e.reconstructReplyContext(targetPlatform, strippedKey)
			if err != nil {
				return sendTarget{}, fmt.Errorf("reconstruct reply context: %w", err)
			}
			p = targetPlatform
			replyCtx = reconstructed
			resolvedSessionKey = strippedKey
		}
	}
	if p == nil {
		return sendTarget{}, fmt.Errorf("no active session found (key=%q)", sessionKey)
	}

	return sendTarget{
		state:      state,
		platform:   p,
		replyCtx:   replyCtx,
		sessionKey: resolvedSessionKey,
	}, nil
}

func (e *Engine) resolveSendWorkDir(workDir string) (string, bool, error) {
	current := e.currentSendWorkDir()
	target, err := normalizeSendWorkDir(workDir, current)
	if err != nil {
		return "", false, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", false, fmt.Errorf("work_dir %q: %w", target, err)
	}
	if !info.IsDir() {
		return "", false, fmt.Errorf("work_dir %q is not a directory", target)
	}

	if current != "" {
		if normalizedCurrent, err := normalizeSendWorkDir(current, ""); err == nil && normalizedCurrent == target {
			return target, false, nil
		}
	}
	return target, true, nil
}

func (e *Engine) currentSendWorkDir() string {
	if e.agent != nil {
		if wd, ok := e.agent.(interface{ GetWorkDir() string }); ok {
			if dir := strings.TrimSpace(wd.GetWorkDir()); dir != "" {
				return dir
			}
		}
	}
	if strings.TrimSpace(e.baseWorkDir) != "" {
		return strings.TrimSpace(e.baseWorkDir)
	}
	if cwd, err := os.Getwd(); err == nil {
		return cwd
	}
	return ""
}

func normalizeSendWorkDir(workDir, base string) (string, error) {
	dir := strings.TrimSpace(workDir)
	if dir == "" {
		return "", fmt.Errorf("work_dir is required")
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if dir == "~" {
			dir = home
		} else {
			dir = filepath.Join(home, strings.TrimPrefix(dir, "~/"))
		}
	}
	if !filepath.IsAbs(dir) {
		if strings.TrimSpace(base) == "" {
			var err error
			base, err = os.Getwd()
			if err != nil {
				return "", fmt.Errorf("resolve current directory: %w", err)
			}
		}
		dir = filepath.Join(base, dir)
	}
	abs, err := filepath.Abs(filepath.Clean(dir))
	if err != nil {
		return "", err
	}
	return abs, nil
}

// SendTTSToSession synthesizes and sends a voice message to an active session.
// It is used by the local API/CLI so agents can call `codex-on-lark send --tts`.
func (e *Engine) SendTTSToSession(sessionKey, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("tts text is required")
	}
	target, err := e.resolveSessionTarget(sessionKey, false)
	if err != nil {
		return err
	}
	p, replyCtx := target.platform, target.replyCtx
	return e.synthesizeAndSendTTS(p, replyCtx, text)
}

// SendAudiosToSession routes outbound audio attachments to the
// platform's AudioSender (native voice bubble + transcoding) when
// supported, falling back to FileSender otherwise. Used by
// `codex-on-lark send --audio`. Mirrors SendToSessionWithAttachments for
// audio-typed clips so they don't get dispatched as generic files.
func (e *Engine) SendAudiosToSession(sessionKey string, audios []FileAttachment) error {
	if len(audios) == 0 {
		return nil
	}
	target, err := e.resolveSessionTarget(sessionKey, true)
	if err != nil {
		return err
	}
	p, replyCtx := target.platform, target.replyCtx
	if !e.attachmentSendEnabled {
		return ErrAttachmentSendDisabled
	}

	audioSender, audioOK := p.(AudioSender)
	fileSender, fileOK := p.(FileSender)
	if !audioOK && !fileOK {
		return fmt.Errorf("platform %s: %w", p.Name(), ErrNotSupported)
	}

	for _, a := range audios {
		if err := e.waitOutgoing(p); err != nil {
			return err
		}
		format := audioFormatHint(a)
		if audioOK {
			if err := audioSender.SendAudio(e.ctx, replyCtx, a.Data, format); err != nil {
				return err
			}
			continue
		}
		// Fallback: platform has no AudioSender. Send as a plain file so
		// the user still receives the clip — but warn so operators know
		// the native voice bubble was unavailable.
		slog.Warn("send: platform has no AudioSender, falling back to SendFile",
			"platform", p.Name(), "file_name", a.FileName, "format", format)
		if err := fileSender.SendFile(e.ctx, replyCtx, a); err != nil {
			return err
		}
	}
	return nil
}

// SendVideosToSession routes outbound video attachments to the
// platform's VideoSender (native video bubble) when supported, falling
// back to FileSender otherwise. Used by `codex-on-lark send --video`.
func (e *Engine) SendVideosToSession(sessionKey string, videos []FileAttachment) error {
	if len(videos) == 0 {
		return nil
	}
	target, err := e.resolveSessionTarget(sessionKey, true)
	if err != nil {
		return err
	}
	p, replyCtx := target.platform, target.replyCtx
	if !e.attachmentSendEnabled {
		return ErrAttachmentSendDisabled
	}

	videoSender, videoOK := p.(VideoSender)
	fileSender, fileOK := p.(FileSender)
	if !videoOK && !fileOK {
		return fmt.Errorf("platform %s: %w", p.Name(), ErrNotSupported)
	}

	for _, v := range videos {
		if err := e.waitOutgoing(p); err != nil {
			return err
		}
		format := videoFormatHint(v)
		if videoOK {
			if err := videoSender.SendVideo(e.ctx, replyCtx, v.Data, format, v.FileName); err != nil {
				return err
			}
			continue
		}
		slog.Warn("send: platform has no VideoSender, falling back to SendFile",
			"platform", p.Name(), "file_name", v.FileName, "format", format)
		if err := fileSender.SendFile(e.ctx, replyCtx, v); err != nil {
			return err
		}
	}
	return nil
}

// audioFormatHint extracts the short format hint (e.g. "mp3", "opus")
// from a FileAttachment. Filename extension wins over MIME type because
// the CLI-uploaded name is more reliable than detected MIME (raw
// audio bytes often sniff to application/octet-stream).
func audioFormatHint(a FileAttachment) string {
	if ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(a.FileName), ".")); ext != "" {
		return ext
	}
	if a.MimeType != "" {
		// "audio/mpeg" -> "mpeg"; "audio/ogg; codecs=opus" -> "ogg"
		mt := strings.ToLower(a.MimeType)
		if i := strings.Index(mt, ";"); i >= 0 {
			mt = mt[:i]
		}
		if i := strings.Index(mt, "/"); i >= 0 {
			return strings.TrimSpace(mt[i+1:])
		}
	}
	return ""
}

// videoFormatHint mirrors audioFormatHint for video clips.
func videoFormatHint(v FileAttachment) string {
	return audioFormatHint(v)
}

// sendPermissionPrompt sends a permission prompt with interactive buttons when
// the platform supports them. Fallback chain: InlineButtonSender → CardSender → plain text.
func (e *Engine) sendPermissionPrompt(p Platform, replyCtx any, prompt, toolName, toolInput string) {
	e.hooks.Emit(HookEvent{
		Event:    HookEventPermissionRequested,
		Platform: p.Name(),
		Content:  prompt,
		Extra:    map[string]any{"tool_name": toolName},
	})

	// Try inline buttons first (Telegram)
	if bs, ok := p.(InlineButtonSender); ok {
		buttons := [][]ButtonOption{
			{
				{Text: e.i18n.T(MsgPermBtnAllow), Data: "perm:allow"},
				{Text: e.i18n.T(MsgPermBtnDeny), Data: "perm:deny"},
			},
			{
				{Text: e.i18n.T(MsgPermBtnAllowAll), Data: "perm:allow_all"},
			},
		}
		if err := e.waitOutgoing(p); err != nil {
			slog.Warn("sendPermissionPrompt: outgoing wait cancelled", "platform", p.Name(), "error", err)
			return
		}
		if err := bs.SendWithButtons(e.ctx, replyCtx, prompt, buttons); err == nil {
			return
		} else {
			slog.Warn("sendPermissionPrompt: inline buttons failed, falling back", "error", err)
		}
	}

	// Try card with buttons (Feishu/Lark)
	if supportsCards(p) {
		body := fmt.Sprintf(e.i18n.T(MsgPermCardBody), toolName, toolInput)
		extra := func(label, color string) map[string]string {
			return map[string]string{
				"perm_label": label,
				"perm_color": color,
				"perm_body":  body,
			}
		}
		allowBtn := CardButton{Text: e.i18n.T(MsgPermBtnAllow), Type: "primary", Value: "perm:allow",
			Extra: extra("✅ "+e.i18n.T(MsgPermBtnAllow), "green")}
		denyBtn := CardButton{Text: e.i18n.T(MsgPermBtnDeny), Type: "danger", Value: "perm:deny",
			Extra: extra("❌ "+e.i18n.T(MsgPermBtnDeny), "red")}
		allowAllBtn := CardButton{Text: e.i18n.T(MsgPermBtnAllowAll), Type: "default", Value: "perm:allow_all",
			Extra: extra("✅ "+e.i18n.T(MsgPermBtnAllowAll), "green")}

		card := NewCard().
			Title(e.i18n.T(MsgPermCardTitle), "orange").
			Markdown(body).
			ButtonsEqual(allowBtn, denyBtn).
			Buttons(allowAllBtn).
			Note(e.i18n.T(MsgPermCardNote)).
			Build()
		e.sendWithCard(p, replyCtx, card)
		return
	}

	e.send(p, replyCtx, prompt)
}

// sendAskQuestionPrompt renders one question (by index) from the AskUserQuestion list.
// qIdx is the 0-based index of the question to display.
func (e *Engine) sendAskQuestionPrompt(p Platform, replyCtx any, questions []UserQuestion, qIdx int) {
	if qIdx >= len(questions) {
		return
	}
	q := questions[qIdx]
	total := len(questions)

	titleSuffix := ""
	if total > 1 {
		titleSuffix = fmt.Sprintf(" (%d/%d)", qIdx+1, total)
	}

	// Try card (Feishu/Lark)
	if supportsCards(p) {
		cb := NewCard().Title(e.i18n.T(MsgAskQuestionTitle)+titleSuffix, "blue")
		body := "**" + q.Question + "**"
		if q.MultiSelect {
			// For multiSelect, buttons would resolve on the first click and prevent
			// selecting multiple options. Render options as a numbered text list
			// instead, and instruct the user to reply with comma-separated numbers.
			body += e.i18n.T(MsgAskQuestionMulti) + "\n\n"
			for i, opt := range q.Options {
				body += fmt.Sprintf("%d. **%s**", i+1, opt.Label)
				if opt.Description != "" {
					body += " — " + opt.Description
				}
				body += "\n"
			}
			cb.Markdown(body)
			cb.Note(e.i18n.T(MsgAskQuestionNoteMulti))
		} else {
			cb.Markdown(body)
			for i, opt := range q.Options {
				desc := opt.Label
				if opt.Description != "" {
					desc += " — " + opt.Description
				}
				answerData := fmt.Sprintf("askq:%d:%d", qIdx, i+1)
				cb.Markdown("**" + desc + "**")
				cb.Buttons(CardButton{Text: opt.Label, Type: "primary", Value: answerData, Extra: map[string]string{
					"askq_label": opt.Label, "askq_question": q.Question,
				}})
			}
			cb.Note(e.i18n.T(MsgAskQuestionNote))
		}
		e.sendWithCard(p, replyCtx, cb.Build())
		return
	}

	// Try inline buttons (Telegram)
	if bs, ok := p.(InlineButtonSender); ok {
		var textBuf strings.Builder
		textBuf.WriteString("❓ *")
		textBuf.WriteString(q.Question)
		textBuf.WriteString("*")
		textBuf.WriteString(titleSuffix)
		if q.MultiSelect {
			textBuf.WriteString(e.i18n.T(MsgAskQuestionMulti))
		}
		hasDesc := false
		for _, opt := range q.Options {
			if opt.Description != "" {
				hasDesc = true
				break
			}
		}
		if hasDesc {
			textBuf.WriteString("\n")
			for i, opt := range q.Options {
				fmt.Fprintf(&textBuf, "\n*%d. %s*", i+1, opt.Label)
				if opt.Description != "" {
					textBuf.WriteString(" — ")
					textBuf.WriteString(opt.Description)
				}
			}
			textBuf.WriteString("\n")
		}
		var rows [][]ButtonOption
		for i, opt := range q.Options {
			rows = append(rows, []ButtonOption{{Text: opt.Label, Data: fmt.Sprintf("askq:%d:%d", qIdx, i+1)}})
		}
		if err := e.waitOutgoing(p); err != nil {
			slog.Warn("sendAskQuestionPrompt: outgoing wait cancelled", "platform", p.Name(), "error", err)
			return
		}
		if err := bs.SendWithButtons(e.ctx, replyCtx, textBuf.String(), rows); err == nil {
			return
		}
	}

	// Plain text fallback
	var sb strings.Builder
	sb.WriteString("❓ **")
	sb.WriteString(q.Question)
	sb.WriteString("**")
	sb.WriteString(titleSuffix)
	if q.MultiSelect {
		sb.WriteString(e.i18n.T(MsgAskQuestionMulti))
	}
	sb.WriteString("\n\n")
	for i, opt := range q.Options {
		fmt.Fprintf(&sb, "%d. **%s**", i+1, opt.Label)
		if opt.Description != "" {
			sb.WriteString(" — ")
			sb.WriteString(opt.Description)
		}
		sb.WriteString("\n")
	}
	fmt.Fprintf(&sb, "\n%s", e.i18n.T(MsgAskQuestionNote))
	e.send(p, replyCtx, sb.String())
}

// waitOutgoingWithContext blocks on the per-platform outgoing rate limiter when enabled.
func (e *Engine) waitOutgoingWithContext(ctx context.Context, p Platform) error {
	if e.outgoingRL == nil {
		return nil
	}
	return e.outgoingRL.Wait(ctx, p.Name())
}

func (e *Engine) waitOutgoing(p Platform) error {
	return e.waitOutgoingWithContext(e.ctx, p)
}

func (e *Engine) renderOutgoingContentForWorkspace(p Platform, content, workspaceDir string) string {
	if strings.TrimSpace(content) == "" {
		return content
	}
	return TransformLocalReferences(content, e.references, e.agent.Name(), p.Name(), workspaceDir)
}

func (e *Engine) sendWithErrorForWorkspace(p Platform, replyCtx any, content, workspaceDir string) error {
	if err := e.waitOutgoing(p); err != nil {
		slog.Warn("outgoing rate limit: context cancelled", "platform", p.Name(), "error", err)
		return err
	}
	content = e.renderOutgoingContentForWorkspace(p, content, workspaceDir)
	return e.sendAlreadyRenderedWithError(p, replyCtx, content)
}

func (e *Engine) sendForWorkspace(p Platform, replyCtx any, content, workspaceDir string) {
	_ = e.sendWithErrorForWorkspace(p, replyCtx, content, workspaceDir)
}

func (e *Engine) renderCardForPlatform(p Platform, card *Card) *Card {
	return e.renderCardForPlatformWorkspace(p, card, "")
}

func (e *Engine) renderCardForPlatformWorkspace(p Platform, card *Card, workspaceDir string) *Card {
	if card == nil {
		return nil
	}
	out := &Card{}
	if card.Header != nil {
		h := *card.Header
		out.Header = &h
	}
	out.Elements = make([]CardElement, 0, len(card.Elements))
	for _, elem := range card.Elements {
		switch v := elem.(type) {
		case CardMarkdown:
			content := v.Content
			if workspaceDir != "" {
				content = e.renderOutgoingContentForWorkspace(p, v.Content, workspaceDir)
			}
			out.Elements = append(out.Elements, CardMarkdown{Content: content})
		case CardNote:
			text := v.Text
			if workspaceDir != "" {
				text = e.renderOutgoingContentForWorkspace(p, v.Text, workspaceDir)
			}
			out.Elements = append(out.Elements, CardNote{Text: text, Tag: v.Tag})
		case CardListItem:
			text := v.Text
			if workspaceDir != "" {
				text = e.renderOutgoingContentForWorkspace(p, v.Text, workspaceDir)
			}
			out.Elements = append(out.Elements, CardListItem{
				Text:     text,
				BtnText:  v.BtnText,
				BtnType:  v.BtnType,
				BtnValue: v.BtnValue,
				Extra:    v.Extra,
			})
		default:
			out.Elements = append(out.Elements, elem)
		}
	}
	return out
}

// sendWithError applies outgoing rate limiting and p.Send. It logs wait
// cancellation and platform failures, and returns a non-nil error on either.
func (e *Engine) sendWithError(p Platform, replyCtx any, content string) error {
	if err := e.waitOutgoing(p); err != nil {
		slog.Warn("outgoing rate limit: context cancelled", "platform", p.Name(), "error", err)
		return err
	}
	return e.sendAlreadyRenderedWithError(p, replyCtx, content)
}

func (e *Engine) sendAlreadyRenderedWithError(p Platform, replyCtx any, content string) error {
	start := time.Now()
	if err := p.Send(e.ctx, replyCtx, content); err != nil {
		// Check for context_token missing error (common for Weixin platform)
		if strings.Contains(err.Error(), "missing context_token") {
			slog.Error("platform send failed: context_token missing",
				"platform", p.Name(),
				"error", err,
				"content_len", len(content),
				"hint", "user needs to send a new message to refresh context_token")
		} else {
			slog.Error("platform send failed", "platform", p.Name(), "error", err, "content_len", len(content))
		}
		return err
	}
	if elapsed := time.Since(start); elapsed >= slowPlatformSend {
		slog.Warn("slow platform send", "platform", p.Name(), "elapsed", elapsed, "content_len", len(content))
	}
	return nil
}

// send wraps p.Send with error logging, slow-operation warnings, and outgoing rate limiting.
func (e *Engine) send(p Platform, replyCtx any, content string) {
	_ = e.sendWithError(p, replyCtx, content)
}

// sendRaw sends content without local-reference rendering. This is used for raw
// tool outputs, where preserving the original text is preferable to applying the
// agent-facing reference display transform.
func (e *Engine) sendRaw(p Platform, replyCtx any, content string) {
	if err := e.waitOutgoing(p); err != nil {
		slog.Warn("outgoing rate limit: context cancelled", "platform", p.Name(), "error", err)
		return
	}
	_ = e.sendAlreadyRenderedWithError(p, replyCtx, content)
}

// drainEvents discards any buffered events from the channel.
// Called before a new turn to prevent stale events from a previous turn's
// agent process from being mistaken for the new turn's response.
func drainEvents(ch <-chan Event) {
	drained := 0
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				// Channel is closed; stop immediately to avoid an infinite loop.
				return
			}
			drained++
		default:
			if drained > 0 {
				slog.Warn("drained stale events from previous turn", "count", drained)
			}
			return
		}
	}
}

// replyWithError applies outgoing rate limiting and p.Reply.
func (e *Engine) replyWithError(p Platform, replyCtx any, content string) error {
	return e.replyWithErrorContext(e.ctx, p, replyCtx, content)
}

func (e *Engine) replyWithErrorContext(ctx context.Context, p Platform, replyCtx any, content string) error {
	if err := e.waitOutgoingWithContext(ctx, p); err != nil {
		slog.Warn("outgoing rate limit: context cancelled", "platform", p.Name(), "error", err)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	start := time.Now()
	if err := p.Reply(ctx, replyCtx, content); err != nil {
		slog.Error("platform reply failed", "platform", p.Name(), "error", err, "content_len", len(content))
		return err
	}
	if elapsed := time.Since(start); elapsed >= slowPlatformSend {
		slog.Warn("slow platform reply", "platform", p.Name(), "elapsed", elapsed, "content_len", len(content))
	}
	return nil
}

// reply wraps p.Reply with error logging, slow-operation warnings, and outgoing rate limiting.
func (e *Engine) reply(p Platform, replyCtx any, content string) {
	_ = e.replyWithError(p, replyCtx, content)
}

// replyWithButtons sends a reply with inline buttons if the platform supports it,
// otherwise falls back to plain text reply.
func (e *Engine) replyWithButtons(p Platform, replyCtx any, content string, buttons [][]ButtonOption) {
	if err := e.waitOutgoing(p); err != nil {
		slog.Warn("outgoing rate limit: context cancelled", "platform", p.Name(), "error", err)
		return
	}
	if bs, ok := p.(InlineButtonSender); ok {
		if err := bs.SendWithButtons(e.ctx, replyCtx, content, buttons); err == nil {
			return
		}
	}
	e.reply(p, replyCtx, content)
}

func supportsCards(p Platform) bool {
	_, ok := p.(CardSender)
	return ok
}

// replyWithCard sends a structured card via CardSender.
// For platforms without card support, renders as plain text (no intermediate fallback).
func (e *Engine) replyWithCard(p Platform, replyCtx any, card *Card) {
	if card == nil {
		slog.Error("replyWithCard: nil card", "platform", p.Name())
		return
	}
	if err := e.waitOutgoing(p); err != nil {
		slog.Warn("outgoing rate limit: context cancelled", "platform", p.Name(), "error", err)
		return
	}
	if cs, ok := p.(CardSender); ok {
		rendered := e.renderCardForPlatform(p, card)
		if err := cs.ReplyCard(e.ctx, replyCtx, rendered); err != nil {
			slog.Error("card reply failed", "platform", p.Name(), "error", err)
		}
		return
	}
	e.reply(p, replyCtx, e.renderCardForPlatform(p, card).RenderText())
}

// sendWithCard sends a card as a new message (not a reply).
func (e *Engine) sendWithCard(p Platform, replyCtx any, card *Card) {
	if card == nil {
		slog.Error("sendWithCard: nil card", "platform", p.Name())
		return
	}
	if err := e.waitOutgoing(p); err != nil {
		slog.Warn("outgoing rate limit: context cancelled", "platform", p.Name(), "error", err)
		return
	}
	if cs, ok := p.(CardSender); ok {
		rendered := e.renderCardForPlatform(p, card)
		if err := cs.SendCard(e.ctx, replyCtx, rendered); err != nil {
			slog.Error("card send failed", "platform", p.Name(), "error", err)
		}
		return
	}
	e.send(p, replyCtx, e.renderCardForPlatform(p, card).RenderText())
}

// ──────────────────────────────────────────────────────────────
// Card navigation (in-place card updates)
// ──────────────────────────────────────────────────────────────

// handleCardNav is called by platforms that support in-place card updates.
// It routes nav: and act: prefixed actions to the appropriate render function.
func (e *Engine) handleCardNav(action string, sessionKey string) *Card {
	return e.handleSessionCard(action, sessionKey, nil)
}

func (e *Engine) handleSessionCard(action, sessionKey string, guard *messageSessionGuard) *Card {
	var prefix, body string
	if i := strings.Index(action, ":"); i >= 0 {
		prefix = action[:i]
		body = action[i+1:]
	} else {
		return nil
	}

	cmd, args := body, ""
	if i := strings.IndexByte(body, ' '); i >= 0 {
		cmd = body[:i]
		args = strings.TrimSpace(body[i+1:])
	}

	if prefix == "act" && cmd != "/stop" {
		finish, err := e.beginUpdateWork()
		if err != nil {
			return NewCard().Markdown(e.i18n.T(MsgUpdateAdmissionClosed)).Build()
		}
		defer finish()
	}
	if guard != nil && (!e.managementSessionRoutable(sessionKey) || !guard.current(e.sessions, sessionKey)) {
		guard.reject()
		return nil
	}
	if prefix == "act" {
		selected := e.executeCardAction(cmd, args, sessionKey)
		guard.selected(selected, strings.TrimPrefix(cmd, "/"))
	}

	switch cmd {
	case "/help":
		return e.renderHelpGroupCard(args)
	case "/model":
		if prefix != "nav" {
			return nil
		}
		if strings.EqualFold(args, "default") {
			return e.renderModelDefaultCard()
		}
		return e.renderModelCard(sessionKey)
	case "/reasoning":
		agent, _ := e.sessionContextForKey(sessionKey)
		return e.renderReasoningCardForAgent(sessionKey, agent)
	case "/mode":
		return e.renderModeCard()
	case "/lang":
		return e.renderLangCard()
	case "/status":
		return e.renderStatusCard(sessionKey, extractUserID(sessionKey))
	case "/list":
		page := 1
		if args != "" {
			if n, err := strconv.Atoi(args); err == nil && n > 0 {
				page = n
			}
		}
		return e.renderListCardSafe(sessionKey, page)
	case "/dir":
		page := 1
		if args != "" {
			if n, err := strconv.Atoi(args); err == nil && n > 0 {
				page = n
			}
		}
		return e.renderDirCardSafe(sessionKey, page)
	case "/current":
		return e.renderCurrentCard(sessionKey)
	case "/history":
		return e.renderHistoryCard(sessionKey)
	case "/provider":
		return e.renderProviderCard()
	case "/provider/add", "/provider/add-other", "/provider/add-cancel":
		return e.renderProviderAddCard(sessionKey)
	case "/cron":
		return e.renderCronCard(sessionKey, extractUserID(sessionKey))
	case "/timer":
		return e.renderTimerCard(sessionKey, extractUserID(sessionKey))
	case "/heartbeat":
		return e.renderHeartbeatCard()
	case "/commands":
		return e.renderCommandsCard()
	case "/alias":
		return e.renderAliasCard()
	case "/config":
		return e.renderConfigCard()
	case "/skills":
		return e.renderSkillsCard()
	case "/doctor":
		return e.renderDoctorCard()
	case "/whoami":
		return e.renderWhoamiCard(&Message{
			SessionKey: sessionKey,
			UserID:     extractUserID(sessionKey),
			Platform:   extractPlatformName(sessionKey),
		})
	case "/version":
		return e.renderVersionCard()
	case "/new":
		return e.renderCurrentCard(sessionKey)
	case "/switch":
		return e.renderListCardSafe(sessionKey, 1)
	case "/delete-mode":
		if strings.HasPrefix(args, "cancel") {
			return e.renderListCardSafe(sessionKey, 1)
		}
		return e.renderDeleteModeCard(sessionKey)
	case "/stop":
		return e.renderStatusCard(sessionKey, extractUserID(sessionKey))
	case "/upgrade":
		return e.renderUpgradeCard()
	}
	return nil
}

// executeCardAction performs the side-effect for act: prefixed actions
// (e.g. switching mode/lang) before the card is re-rendered.
func (e *Engine) executeCardAction(cmd, args, sessionKey string) (selected *Session) {
	interactiveKey := e.interactiveKeyForSessionKey(sessionKey)

	switch cmd {
	case "/reasoning":
		if args == "" {
			return
		}
		switcher, ok := e.agent.(ReasoningEffortSwitcher)
		if !ok {
			return
		}
		efforts := switcher.AvailableReasoningEfforts()
		target := strings.ToLower(strings.TrimSpace(args))
		if idx, err := strconv.Atoi(target); err == nil && idx >= 1 && idx <= len(efforts) {
			target = efforts[idx-1]
		}
		for _, effort := range efforts {
			if effort == target {
				switcher.SetReasoningEffort(target)
				e.cleanupInteractiveState(interactiveKey)
				s := e.sessions.GetOrCreateActive(sessionKey)
				s.SetAgentSessionID("", "")
				s.ClearHistory()
				e.sessions.Save()
				return
			}
		}

	case "/mode":
		if args == "" {
			return
		}
		switcher, ok := e.agent.(ModeSwitcher)
		if !ok {
			return
		}
		newMode := strings.ToLower(args)
		switcher.SetMode(newMode)
		if e.applyLiveModeChange(sessionKey, switcher.GetMode()) {
			e.cleanupInteractiveState(interactiveKey)
			return
		}
		e.cleanupInteractiveState(interactiveKey)
		// Mode change requires a new session to take effect
		s := e.sessions.GetOrCreateActive(sessionKey)
		s.SetAgentSessionID("", "")
		s.ClearHistory()
		e.sessions.Save()

	case "/lang":
		if args == "" {
			return
		}
		target := strings.ToLower(strings.TrimSpace(args))
		var lang Language
		switch target {
		case "en", "english":
			lang = LangEnglish
		case "zh", "cn", "chinese":
			lang = LangChinese
		case "zh-tw", "zh_tw", "zhtw":
			lang = LangTraditionalChinese
		case "ja", "jp", "japanese":
			lang = LangJapanese
		case "es", "spanish":
			lang = LangSpanish
		case "auto":
			lang = LangAuto
		default:
			return
		}
		e.i18n.SetLang(lang)

	case "/provider":
		if args == "" {
			return
		}
		switcher, ok := e.agent.(ProviderSwitcher)
		if !ok {
			return
		}
		provName := args
		if provName == "clear" {
			provName = ""
		}
		if switcher.SetActiveProvider(provName) {
			e.cleanupInteractiveState(interactiveKey)
			s := e.sessions.GetOrCreateActive(sessionKey)
			s.SetAgentSessionID("", "")
			s.ClearHistory()
			e.sessions.Save()
			if e.providerSaveFunc != nil {
				_ = e.providerSaveFunc(provName)
			}
		}

	case "/provider/add":
		if args == "" {
			return
		}
		agentType := e.agent.Name()
		presets, err := FetchProviderPresets()
		if err != nil || presets == nil {
			return
		}
		for _, preset := range presets.Providers {
			if preset.Name != args {
				continue
			}
			ac := preset.AgentConfig(agentType)
			if ac == nil {
				continue
			}
			pa := &pendingProviderAddState{
				phase:     "preset",
				name:      preset.Name,
				baseURL:   ac.BaseURL,
				model:     ac.Model,
				inviteURL: preset.InviteURL,
			}
			if ac.CodexConfig != nil {
				pa.codexWireAPI = ac.CodexConfig.WireAPI
				pa.codexHTTPHeaders = ac.CodexConfig.HTTPHeaders
			}
			e.setPendingProviderAdd(sessionKey, pa)
			return
		}

	case "/provider/add-other":
		e.setPendingProviderAdd(sessionKey, &pendingProviderAddState{
			phase: "other",
		})

	case "/provider/add-cancel":
		e.setPendingProviderAdd(sessionKey, nil)

	case "/provider/link":
		e.executeProviderLink(sessionKey, args)

	case "/new":
		_, sessions := e.sessionContextForKey(sessionKey)
		e.cleanupInteractiveState(interactiveKey)
		return sessions.NewSession(sessionKey, "")

	case "/delete-mode":
		e.executeDeleteModeAction(sessionKey, args)

	case "/switch":
		if args == "" {
			return
		}
		agent, sessions := e.sessionContextForKey(sessionKey)
		agentSessions, err := agent.ListSessions(e.ctx)
		if err != nil || len(agentSessions) == 0 {
			return
		}
		agentSessions = e.applySessionFilter(agentSessions, sessions)
		matched := e.matchSession(agentSessions, sessions, args)
		if matched == nil {
			return
		}
		e.cleanupInteractiveState(interactiveKey)
		// As for /switch, preserve an existing target's history.
		return sessions.SwitchToAgentSession(sessionKey, matched.ID, agent.Name(), matched.Summary)

	case "/dir":
		fields := strings.Fields(args)
		if len(fields) == 0 {
			return
		}
		agent, sessions := e.sessionContextForKey(sessionKey)
		ik := e.interactiveKeyForSessionKey(sessionKey)
		var applyArgs []string
		switch fields[0] {
		case "select":
			if len(fields) < 2 {
				return
			}
			applyArgs = []string{fields[1]}
		case "reset":
			applyArgs = []string{"reset"}
		case "prev":
			applyArgs = []string{"-"}
		default:
			return
		}
		errMsg, _ := e.dirApply(agent, sessions, ik, sessionKey, applyArgs)
		if errMsg != "" {
			slog.Debug("dir card action failed", "message", errMsg)
		}

	case "/stop":
		e.stopInteractiveSession(interactiveKey, nil, nil)

	case "/heartbeat":
		if e.heartbeatScheduler == nil {
			return
		}
		switch args {
		case "pause", "stop":
			e.heartbeatScheduler.Pause(e.name)
		case "resume", "start":
			e.heartbeatScheduler.Resume(e.name)
		case "run", "trigger":
			e.heartbeatScheduler.TriggerNow(e.name)
		}

	case "/cron":
		if e.cronScheduler == nil || args == "" {
			return
		}
		subArgs := strings.Fields(args)
		if len(subArgs) < 2 {
			return
		}
		sub, id := subArgs[0], subArgs[1]
		switch sub {
		case "enable":
			if err := e.cronScheduler.EnableJob(id); err != nil {
				slog.Error("cron: enable job failed", "id", id, "error", err)
			}
		case "disable":
			if err := e.cronScheduler.DisableJob(id); err != nil {
				slog.Error("cron: disable job failed", "id", id, "error", err)
			}
		case "delete":
			e.cronScheduler.RemoveJob(id)
		case "mute":
			e.cronScheduler.SetMute(id, true)
		case "unmute":
			e.cronScheduler.SetMute(id, false)
		}

	case "/timer":
		if e.timerScheduler == nil || args == "" {
			return
		}
		subArgs := strings.Fields(args)
		if len(subArgs) < 2 {
			return
		}
		sub, id := subArgs[0], subArgs[1]
		switch sub {
		case "delete":
			e.timerScheduler.RemoveJob(id)
		case "mute":
			e.timerScheduler.SetMute(id, true)
		case "unmute":
			e.timerScheduler.SetMute(id, false)
		}
	}
	return nil
}

func (e *Engine) getOrCreateDeleteModeState(sessionKey string, p Platform, replyCtx any) *deleteModeState {
	interactiveKey := e.interactiveKeyForSessionKey(sessionKey)
	e.interactiveMu.Lock()
	state, ok := e.interactiveStates[interactiveKey]
	if !ok || state == nil {
		state = &interactiveState{platform: p, replyCtx: replyCtx, eventsNeedResync: true}
		e.interactiveStates[interactiveKey] = state
	} else {
		state.platform = p
		state.replyCtx = replyCtx
	}
	e.interactiveMu.Unlock()

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.deleteMode == nil {
		state.deleteMode = &deleteModeState{}
	}
	dm := state.deleteMode
	dm.page = 1
	dm.phase = "select"
	dm.hint = ""
	dm.result = ""
	dm.selectedIDs = make(map[string]struct{})
	return dm
}

func (e *Engine) getDeleteModeState(sessionKey string) *deleteModeState {
	interactiveKey := e.interactiveKeyForSessionKey(sessionKey)
	e.interactiveMu.Lock()
	state := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if state == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.deleteMode == nil {
		return nil
	}
	cp := &deleteModeState{
		page:        state.deleteMode.page,
		selectedIDs: make(map[string]struct{}, len(state.deleteMode.selectedIDs)),
		phase:       state.deleteMode.phase,
		hint:        state.deleteMode.hint,
		result:      state.deleteMode.result,
	}
	for id := range state.deleteMode.selectedIDs {
		cp.selectedIDs[id] = struct{}{}
	}
	return cp
}

func (e *Engine) renderDeleteModeCard(sessionKey string) *Card {
	agent, sessions := e.sessionContextForKey(sessionKey)
	agentSessions, err := agent.ListSessions(e.ctx)
	if err != nil {
		return e.simpleCard(e.i18n.T(MsgDeleteModeTitle), "red", err.Error())
	}
	agentSessions = e.applySessionFilter(agentSessions, sessions)
	dm := e.getDeleteModeState(sessionKey)
	if dm == nil {
		return e.simpleCard(e.i18n.T(MsgDeleteModeTitle), "red", e.i18n.T(MsgDeleteUsage))
	}
	switch dm.phase {
	case "confirm":
		return e.renderDeleteModeConfirmCard(sessions, dm, agentSessions)
	case "result":
		return e.renderDeleteModeResultCard(dm)
	case "deleting":
		return e.renderDeleteModeDeletingCard(dm)
	default:
		return e.renderDeleteModeSelectCard(sessionKey, sessions, dm, agentSessions)
	}
}

func (e *Engine) renderDeleteModeSelectCard(sessionKey string, sessions *SessionManager, dm *deleteModeState, agentSessions []AgentSessionInfo) *Card {
	if len(agentSessions) == 0 {
		return e.simpleCard(e.i18n.T(MsgDeleteModeTitle), "red", e.i18n.T(MsgListEmpty))
	}
	total := len(agentSessions)
	totalPages := (total + listPageSize - 1) / listPageSize
	page := dm.page
	if page < 1 {
		page = 1
	}
	if page > totalPages {
		page = totalPages
	}
	start := (page - 1) * listPageSize
	end := start + listPageSize
	if end > total {
		end = total
	}

	cb := NewCard().Title(e.i18n.T(MsgDeleteModeTitle), "carmine")
	activeAgentID := sessions.GetOrCreateActive(sessionKey).GetAgentSessionID()
	selectedCount := 0
	for i := start; i < end; i++ {
		s := agentSessions[i]
		isActive := activeAgentID == s.ID
		isSelected := false
		if !isActive {
			_, isSelected = dm.selectedIDs[s.ID]
		}
		marker := "◻"
		if isActive {
			marker = "▶"
		} else if isSelected {
			marker = "☑"
			selectedCount++
		}
		btnText := e.i18n.T(MsgDeleteModeSelect)
		btnType := "default"
		action := fmt.Sprintf("act:/delete-mode toggle %s", s.ID)
		if isActive {
			btnText = e.i18n.T(MsgCardTitleCurrentSession)
			btnType = "primary"
			action = fmt.Sprintf("act:/delete-mode noop %s", s.ID)
		} else if isSelected {
			btnText = e.i18n.T(MsgDeleteModeSelected)
			btnType = "primary"
		}
		cb.ListItemBtn(
			e.i18n.Tf(MsgListItem, marker, i+1, e.deleteSessionDisplayName(sessions, &s), s.MessageCount, s.ModifiedAt.Format("01-02 15:04")),
			btnText,
			btnType,
			action,
		)
	}
	cb.TaggedNote("delete-mode-selected-count", e.i18n.Tf(MsgDeleteModeSelectedCount, selectedCount))
	if dm.hint != "" {
		cb.Note(dm.hint)
	}
	cb.Buttons(
		DangerBtn(e.i18n.T(MsgDeleteModeDeleteSelected), "act:/delete-mode confirm"),
		DefaultBtn(e.i18n.T(MsgDeleteModeCancel), "act:/delete-mode cancel"),
	)

	var navBtns []CardButton
	if page > 1 {
		navBtns = append(navBtns, DefaultBtn(e.i18n.T(MsgCardPrev), fmt.Sprintf("act:/delete-mode page %d", page-1)))
	}
	if page < totalPages {
		navBtns = append(navBtns, DefaultBtn(e.i18n.T(MsgCardNext), fmt.Sprintf("act:/delete-mode page %d", page+1)))
	}
	if len(navBtns) > 0 {
		cb.Buttons(navBtns...)
	}
	return cb.Build()
}

func (e *Engine) renderDeleteModeConfirmCard(sessions *SessionManager, dm *deleteModeState, agentSessions []AgentSessionInfo) *Card {
	selectedNames := e.deleteModeSelectionNames(sessions, dm, agentSessions)
	body := strings.Join(selectedNames, "\n")
	if body == "" {
		body = e.i18n.T(MsgDeleteModeEmptySelection)
	}
	return NewCard().
		Title(e.i18n.T(MsgDeleteModeConfirmTitle), "carmine").
		Markdown(body).
		Buttons(
			DangerBtn(e.i18n.T(MsgDeleteModeConfirmButton), "act:/delete-mode submit"),
			DefaultBtn(e.i18n.T(MsgDeleteModeBackButton), "act:/delete-mode back"),
		).
		Build()
}

func (e *Engine) renderDeleteModeResultCard(dm *deleteModeState) *Card {
	return NewCard().
		Title(e.i18n.T(MsgDeleteModeResultTitle), "turquoise").
		Markdown(dm.result).
		Buttons(DefaultBtn(e.i18n.T(MsgCardBack), "nav:/list 1")).
		Build()
}

func (e *Engine) renderDeleteModeDeletingCard(dm *deleteModeState) *Card {
	return NewCard().
		Title(e.i18n.T(MsgDeleteModeDeletingTitle), "orange").
		Markdown(dm.hint).
		Build()
}

// performDeleteModeAsync runs the actual session deletions in a background
// goroutine so that the card callback can return immediately with a "deleting"
// indicator. Once all deletions finish it updates the interactive state and
// pushes a result card to the originating platform.
func (e *Engine) performDeleteModeAsync(sessionKey string, selectedIDs map[string]struct{}) {
	lines := e.submitDeleteModeSelection(sessionKey, selectedIDs)
	result := strings.Join(lines, "\n")

	// Update the interactive state to "result" phase.
	interactiveKey := e.interactiveKeyForSessionKey(sessionKey)
	e.interactiveMu.Lock()
	state := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if state != nil {
		state.mu.Lock()
		if state.deleteMode != nil {
			state.deleteMode.result = result
			state.deleteMode.hint = ""
			state.deleteMode.phase = "result"
		}
		state.mu.Unlock()
	}

	// Push the result card to the platform proactively.
	e.pushDeleteModeResultCard(sessionKey)
}

// pushDeleteModeResultCard resolves the platform from the session key and
// refreshes the "deleting" card in-place with the final result. Falls back to
// sending a new card if the platform does not support in-place card refresh.
func (e *Engine) pushDeleteModeResultCard(sessionKey string) {
	dm := e.getDeleteModeState(sessionKey)
	if dm == nil {
		return
	}
	card := e.renderDeleteModeResultCard(dm)

	platformName := extractPlatformName(sessionKey)
	var targetPlatform Platform
	for _, p := range e.platforms {
		if p.Name() == platformName {
			targetPlatform = p
			break
		}
	}
	if targetPlatform == nil {
		slog.Warn("delete mode: platform not found for result card", "sessionKey", sessionKey)
		return
	}

	// Prefer in-place card refresh (updates the "deleting" card to show results).
	if refresher, ok := targetPlatform.(CardRefresher); ok {
		if err := refresher.RefreshCard(e.ctx, sessionKey, card); err != nil {
			slog.Warn("delete mode: refresh card failed, falling back to new message", "error", err)
		} else {
			return
		}
	}

	// Fallback: send a new card message.
	rctx, err := e.reconstructReplyContext(targetPlatform, sessionKey)
	if err != nil {
		slog.Error("delete mode: reconstruct reply ctx failed", "error", err)
		return
	}
	e.sendWithCard(targetPlatform, rctx, card)
}

func (e *Engine) deleteModeSelectionNames(sessions *SessionManager, dm *deleteModeState, agentSessions []AgentSessionInfo) []string {
	names := make([]string, 0, len(dm.selectedIDs))
	for i := range agentSessions {
		if _, ok := dm.selectedIDs[agentSessions[i].ID]; ok {
			names = append(names, "- "+e.deleteSessionDisplayName(sessions, &agentSessions[i]))
		}
	}
	return names
}

func (e *Engine) executeDeleteModeAction(sessionKey, args string) {
	interactiveKey := e.interactiveKeyForSessionKey(sessionKey)
	e.interactiveMu.Lock()
	state := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if state == nil {
		return
	}

	fields := strings.Fields(args)
	if len(fields) == 0 {
		return
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.deleteMode == nil {
		return
	}

	dm := state.deleteMode
	switch fields[0] {
	case "toggle":
		if len(fields) < 2 {
			return
		}
		id := fields[1]
		if _, ok := dm.selectedIDs[id]; ok {
			delete(dm.selectedIDs, id)
		} else {
			dm.selectedIDs[id] = struct{}{}
		}
		dm.phase = "select"
		dm.hint = ""
	case "page":
		if len(fields) < 2 {
			return
		}
		if n, err := strconv.Atoi(fields[1]); err == nil && n > 0 {
			dm.page = n
		}
		dm.phase = "select"
	case "confirm":
		if len(dm.selectedIDs) == 0 {
			dm.phase = "select"
			dm.hint = e.i18n.T(MsgDeleteModeEmptySelection)
			return
		}
		dm.phase = "confirm"
		dm.hint = ""
	case "back":
		dm.phase = "select"
	case "submit":
		// Capture selected IDs and switch to "deleting" phase immediately
		// so the card callback can return a loading card without blocking.
		ids := make(map[string]struct{}, len(dm.selectedIDs))
		for id := range dm.selectedIDs {
			ids[id] = struct{}{}
		}
		dm.selectedIDs = make(map[string]struct{})
		dm.phase = "deleting"
		dm.hint = e.i18n.Tf(MsgDeleteModeDeletingBody, len(ids))
		go e.performDeleteModeAsync(sessionKey, ids)
	case "form-submit":
		dm.selectedIDs = parseDeleteModeSelectedIDs(fields[1:])
		if len(dm.selectedIDs) == 0 {
			dm.phase = "select"
			dm.hint = e.i18n.T(MsgDeleteModeEmptySelection)
			return
		}
		dm.phase = "confirm"
		dm.hint = ""
	case "cancel":
		state.deleteMode = nil
	}
}

func parseDeleteModeSelectedIDs(args []string) map[string]struct{} {
	ids := make(map[string]struct{})
	for _, arg := range args {
		for _, id := range strings.Split(arg, ",") {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			ids[id] = struct{}{}
		}
	}
	return ids
}

func (e *Engine) submitDeleteModeSelection(sessionKey string, selectedIDs map[string]struct{}) []string {
	agent, sessions := e.sessionContextForKey(sessionKey)
	deleter, ok := agent.(SessionDeleter)
	if !ok {
		return []string{e.i18n.T(MsgDeleteNotSupported)}
	}
	agentSessions, err := agent.ListSessions(e.ctx)
	if err != nil {
		return []string{e.i18n.Tf(MsgError, err)}
	}
	agentSessions = e.applySessionFilter(agentSessions, sessions)
	seen := make(map[string]struct{}, len(agentSessions))
	lines := make([]string, 0, len(selectedIDs))
	for i := range agentSessions {
		seen[agentSessions[i].ID] = struct{}{}
		if _, ok := selectedIDs[agentSessions[i].ID]; !ok {
			continue
		}
		if line := e.deleteSingleSessionReply(&Message{SessionKey: sessionKey}, deleter, &agentSessions[i]); line != "" {
			lines = append(lines, line)
		}
	}
	missingIDs := make([]string, 0)
	for id := range selectedIDs {
		if _, ok := seen[id]; ok {
			continue
		}
		missingIDs = append(missingIDs, id)
	}
	sort.Strings(missingIDs)
	for _, id := range missingIDs {
		lines = append(lines, fmt.Sprintf(e.i18n.T(MsgDeleteModeMissingSession), id))
	}
	if len(lines) == 0 {
		lines = append(lines, e.i18n.T(MsgDeleteModeEmptySelection))
	}
	return lines
}

func (e *Engine) renderLangCard() *Card {
	cur := e.i18n.CurrentLang()
	name := langDisplayName(cur)

	langs := []struct{ code, label string }{
		{"en", "English"}, {"zh", "中文"}, {"zh-TW", "繁體中文"},
		{"ja", "日本語"}, {"es", "Español"}, {"auto", "Auto"},
	}
	var opts []CardSelectOption
	initVal := ""
	for _, l := range langs {
		opts = append(opts, CardSelectOption{Text: l.label, Value: "act:/lang " + l.code})
		if string(cur) == l.code || (cur == LangAuto && l.code == "auto") {
			initVal = "act:/lang " + l.code
		}
	}

	return NewCard().
		Title(e.i18n.T(MsgCardTitleLanguage), "wathet").
		Markdown(e.i18n.Tf(MsgLangCurrent, name)).
		Select(e.i18n.T(MsgLangSelectPlaceholder), opts, initVal).
		Buttons(e.cardBackButton()).
		Build()
}

func (e *Engine) renderReasoningCardForAgent(sessionKey string, agent Agent) *Card {
	switcher, ok := agent.(ReasoningEffortSwitcher)
	if !ok {
		return e.simpleCard(e.i18n.T(MsgCardTitleReasoning), "orange", e.i18n.T(MsgReasoningNotSupported))
	}

	efforts := switcher.AvailableReasoningEfforts()
	current := switcher.GetReasoningEffort()

	var sb strings.Builder
	if current == "" {
		sb.WriteString(e.i18n.T(MsgReasoningDefault))
	} else {
		sb.WriteString(e.i18n.Tf(MsgReasoningCurrent, current))
	}

	var opts []CardSelectOption
	initVal := ""
	for _, effort := range efforts {
		val := "cmd:/reasoning " + effort
		opts = append(opts, CardSelectOption{Text: effort, Value: val})
		if effort == current {
			initVal = val
		}
	}

	cb := NewCard().Title(e.i18n.T(MsgCardTitleReasoning), "orange")
	e.groupReasoningCard(cb, sessionKey, agent)
	cb.Markdown(sb.String()).
		Select(e.i18n.T(MsgReasoningSelectPlaceholder), opts, initVal).
		Buttons(e.cardBackButton())
	cb.Note(e.i18n.T(MsgReasoningUsage))
	return cb.Build()
}

func (e *Engine) renderModeCard() *Card {
	switcher, ok := e.agent.(ModeSwitcher)
	if !ok {
		return e.simpleCard(e.i18n.T(MsgCardTitleMode), "violet", e.i18n.T(MsgModeNotSupported))
	}

	current := switcher.GetMode()
	modes := switcher.PermissionModes()
	zhLike := e.i18n.IsZhLike()

	var sb strings.Builder
	for _, m := range modes {
		marker := "◻"
		if m.Key == current {
			marker = "▶"
		}
		if zhLike {
			fmt.Fprintf(&sb, "%s **%s** — %s\n", marker, m.NameZh, m.DescZh)
		} else {
			fmt.Fprintf(&sb, "%s **%s** — %s\n", marker, m.Name, m.Desc)
		}
	}

	var opts []CardSelectOption
	initVal := ""
	for _, m := range modes {
		label := m.Name
		if zhLike {
			label = m.NameZh
		}
		val := "act:/mode " + m.Key
		opts = append(opts, CardSelectOption{Text: label, Value: val})
		if m.Key == current {
			initVal = val
		}
	}

	cb := NewCard().Title(e.i18n.T(MsgCardTitleMode), "violet").
		Markdown(sb.String()).
		Select(e.i18n.T(MsgModeSelectPlaceholder), opts, initVal).
		Buttons(e.cardBackButton())
	cb.Note(e.modeUsageText(modes))
	return cb.Build()
}

func (e *Engine) renderListCard(sessionKey string, page int) (*Card, error) {
	agent, sessions := e.sessionContextForKey(sessionKey)
	agentSessions, err := agent.ListSessions(e.ctx)
	if err != nil {
		return nil, fmt.Errorf(e.i18n.T(MsgListError), err)
	}
	agentSessions = e.applySessionFilter(agentSessions, sessions)
	if len(agentSessions) == 0 {
		return e.simpleCard(e.i18n.Tf(MsgCardTitleSessions, agent.Name(), 0), "turquoise", e.i18n.T(MsgListEmpty)), nil
	}

	total := len(agentSessions)
	totalPages := (total + listPageSize - 1) / listPageSize
	if page > totalPages {
		page = totalPages
	}

	start := (page - 1) * listPageSize
	end := start + listPageSize
	if end > total {
		end = total
	}

	agentName := agent.Name()
	activeSession := sessions.GetOrCreateActive(sessionKey)
	activeAgentID := activeSession.GetAgentSessionID()

	var titleStr string
	if totalPages > 1 {
		titleStr = e.i18n.Tf(MsgCardTitleSessionsPaged, agentName, total, page, totalPages)
	} else {
		titleStr = e.i18n.Tf(MsgCardTitleSessions, agentName, total)
	}

	cb := NewCard().Title(titleStr, "turquoise")
	for i := start; i < end; i++ {
		s := agentSessions[i]
		marker := "◻"
		if s.ID == activeAgentID {
			marker = "▶"
		}
		displayName := sessions.GetSessionName(s.ID)
		if displayName != "" {
			displayName = "📌 " + displayName
		} else {
			displayName = strings.ReplaceAll(s.Summary, "\n", " ")
			displayName = strings.Join(strings.Fields(displayName), " ")
			if displayName == "" {
				displayName = e.i18n.T(MsgListEmptySummary)
			}
			if len([]rune(displayName)) > 40 {
				displayName = string([]rune(displayName)[:40]) + "…"
			}
		}
		btnType := "default"
		if s.ID == activeAgentID {
			btnType = "primary"
		}
		cb.ListItemBtn(
			e.i18n.Tf(MsgListItem, marker, i+1, displayName, s.MessageCount, s.ModifiedAt.Format("01-02 15:04")),
			fmt.Sprintf("#%d", i+1),
			btnType,
			fmt.Sprintf("act:/switch %d", i+1),
		)
	}

	var navBtns []CardButton
	if page > 1 {
		navBtns = append(navBtns, e.cardPrevButton(fmt.Sprintf("nav:/list %d", page-1)))
	}
	navBtns = append(navBtns, e.cardBackButton())
	if page < totalPages {
		navBtns = append(navBtns, e.cardNextButton(fmt.Sprintf("nav:/list %d", page+1)))
	}
	cb.Buttons(navBtns...)

	if totalPages > 1 {
		cb.Note(fmt.Sprintf(e.i18n.T(MsgListPageHint), page, totalPages))
	}

	return cb.Build(), nil
}

// dirCardTruncPath shortens absolute paths for card list rows.
func dirCardTruncPath(absPath string) string {
	r := []rune(absPath)
	if len(r) <= 56 {
		return absPath
	}
	return string(r[:53]) + "…"
}

func (e *Engine) renderDirCard(sessionKey string, page int) (*Card, error) {
	agent, _ := e.sessionContextForKey(sessionKey)
	switcher, ok := agent.(WorkDirSwitcher)
	if !ok {
		return nil, fmt.Errorf("%s", e.i18n.T(MsgDirNotSupported))
	}
	currentDir := switcher.GetWorkDir()
	var history []string
	if e.dirHistory != nil {
		history = e.dirHistory.List(e.name)
	}
	total := len(history)
	totalPages := 1
	if total > 0 {
		totalPages = (total + dirCardPageSize - 1) / dirCardPageSize
	}
	if page < 1 {
		page = 1
	}
	if page > totalPages {
		page = totalPages
	}
	start := (page - 1) * dirCardPageSize
	end := start + dirCardPageSize
	if end > total {
		end = total
	}

	cb := NewCard().Title(e.i18n.T(MsgDirCardTitle), "turquoise")
	cb.Markdown(e.i18n.Tf(MsgDirCurrent, currentDir))
	if total == 0 {
		cb.Note(e.i18n.T(MsgDirCardEmptyHistory))
	} else {
		cb.Divider()
		for i := start; i < end; i++ {
			dir := history[i]
			marker := "◻"
			if dir == currentDir {
				marker = "▶"
			}
			btnType := "default"
			if dir == currentDir {
				btnType = "primary"
			}
			displayPath := dirCardTruncPath(dir)
			cb.ListItemBtn(
				fmt.Sprintf("%s **%d.** `%s`", marker, i+1, displayPath),
				fmt.Sprintf("#%d", i+1),
				btnType,
				fmt.Sprintf("act:/dir select %d", i+1),
			)
		}
	}

	var actionRow []CardButton
	if e.dirHistory != nil && len(history) >= 2 {
		actionRow = append(actionRow, DefaultBtn(e.i18n.T(MsgDirCardPrev), "act:/dir prev"))
	}
	actionRow = append(actionRow, DefaultBtn(e.i18n.T(MsgDirCardReset), "act:/dir reset"))
	cb.Buttons(actionRow...)

	var navBtns []CardButton
	if totalPages > 1 && page > 1 {
		navBtns = append(navBtns, e.cardPrevButton(fmt.Sprintf("nav:/dir %d", page-1)))
	}
	navBtns = append(navBtns, e.cardBackButton())
	if totalPages > 1 && page < totalPages {
		navBtns = append(navBtns, e.cardNextButton(fmt.Sprintf("nav:/dir %d", page+1)))
	}
	cb.Buttons(navBtns...)

	if totalPages > 1 {
		cb.Note(fmt.Sprintf(e.i18n.T(MsgDirCardPageHint), page, totalPages))
	}

	return cb.Build(), nil
}

// ──────────────────────────────────────────────────────────────
// Navigable sub-cards (for in-place card updates)
// ──────────────────────────────────────────────────────────────

func (e *Engine) currentSessionDisplayName(agent Agent, sessions *SessionManager, agentID string) string {
	if agentID == "" || agentID == e.i18n.T(MsgSessionNotStarted) {
		return e.i18n.T(MsgUntitled)
	}
	displayName := sessions.GetSessionName(agentID)
	if displayName != "" {
		return displayName
	}
	agentSessions, err := agent.ListSessions(e.ctx)
	if err == nil {
		for _, as := range agentSessions {
			if as.ID == agentID {
				displayName = strings.ReplaceAll(as.Summary, "\n", " ")
				displayName = strings.Join(strings.Fields(displayName), " ")
				break
			}
		}
	}
	if displayName == "" {
		if tp, ok := agent.(SessionTitleProvider); ok {
			displayName = tp.GetSessionTitle(agentID)
		}
	}
	if displayName == "" {
		return e.i18n.T(MsgUntitled)
	}
	return displayName
}

func (e *Engine) renderCurrentCard(sessionKey string) *Card {
	agent, sessions := e.sessionContextForKey(sessionKey)
	s := sessions.GetOrCreateActive(sessionKey)
	agentID := s.GetAgentSessionID()
	if agentID == "" {
		agentID = e.i18n.T(MsgSessionNotStarted)
	}
	displayName := e.currentSessionDisplayName(agent, sessions, agentID)
	content := fmt.Sprintf(e.i18n.T(MsgCurrentSession), displayName, agentID, len(s.History))
	return NewCard().
		Title(e.i18n.T(MsgCardTitleCurrentSession), "turquoise").
		Markdown(content).
		Buttons(e.cardBackButton()).
		Build()
}

func (e *Engine) renderHistoryCard(sessionKey string) *Card {
	agent, sessions := e.sessionContextForKey(sessionKey)
	s := sessions.GetOrCreateActive(sessionKey)
	entries := s.GetHistory(10)

	agentSID := s.GetAgentSessionID()
	if len(entries) == 0 && agentSID != "" {
		if hp, ok := agent.(HistoryProvider); ok {
			if agentEntries, err := hp.GetSessionHistory(e.ctx, agentSID, 10); err == nil {
				entries = agentEntries
			}
		}
	}

	if len(entries) == 0 {
		return e.simpleCard(e.i18n.T(MsgCardTitleHistory), "turquoise", e.i18n.T(MsgHistoryEmpty))
	}

	var sb strings.Builder
	maxLen := e.historyEntryMaxLen()
	for _, h := range entries {
		icon := "👤"
		if h.Role == "assistant" {
			icon = "🤖"
		}
		content := truncateHistoryEntry(h.Content, maxLen)
		fmt.Fprintf(&sb, "%s [%s]\n%s\n\n", icon, h.Timestamp.Format("15:04:05"), content)
	}

	return NewCard().
		Title(e.i18n.Tf(MsgCardTitleHistoryLast, len(entries)), "turquoise").
		Markdown(sb.String()).
		Buttons(e.cardBackButton()).
		Build()
}

func (e *Engine) renderProviderCard() *Card {
	switcher, ok := e.agent.(ProviderSwitcher)
	if !ok {
		return e.simpleCard(e.i18n.T(MsgCardTitleProvider), "indigo", e.i18n.T(MsgProviderNotSupported))
	}

	current := switcher.GetActiveProvider()
	providers := switcher.ListProviders()

	if current == nil && len(providers) == 0 {
		cb := NewCard().Title(e.i18n.T(MsgCardTitleProvider), "indigo").
			Markdown(e.i18n.T(MsgProviderNone))
		cb.Buttons(PrimaryBtn("➕ "+e.i18n.T(MsgCardTitleProviderAdd), "nav:/provider/add"), e.cardBackButton())
		return cb.Build()
	}

	var body strings.Builder
	if current != nil {
		fmt.Fprintf(&body, e.i18n.T(MsgProviderCurrent), current.Name)
		body.WriteString("\n\n")
	}

	cb := NewCard().Title(e.i18n.T(MsgCardTitleProvider), "indigo").Markdown(body.String())
	if len(providers) > 0 {
		var opts []CardSelectOption
		initVal := ""
		if current != nil {
			opts = append(opts, CardSelectOption{
				Text:  "🚫 " + e.i18n.T(MsgProviderClearOption),
				Value: "act:/provider clear",
			})
		}
		for _, prov := range providers {
			label := prov.Name
			if prov.BaseURL != "" {
				label += " (" + prov.BaseURL + ")"
			}
			val := "act:/provider " + prov.Name
			opts = append(opts, CardSelectOption{Text: label, Value: val})
			if current != nil && prov.Name == current.Name {
				initVal = val
			}
		}
		cb.Select(e.i18n.T(MsgProviderSelectPlaceholder), opts, initVal)
	}
	cb.Buttons(PrimaryBtn("➕ "+e.i18n.T(MsgCardTitleProviderAdd), "nav:/provider/add"), e.cardBackButton())
	return cb.Build()
}

func (e *Engine) renderProviderAddCard(sessionKey string) *Card {
	if pa := e.getPendingProviderAdd(sessionKey); pa != nil {
		switch pa.phase {
		case "preset":
			body := fmt.Sprintf(e.i18n.T(MsgProviderAddApiKeyPrompt), pa.name)
			if pa.inviteURL != "" {
				body += "\n\n" + fmt.Sprintf(e.i18n.T(MsgProviderAddInviteHint), pa.inviteURL)
			}
			cb := NewCard().Title(e.i18n.T(MsgCardTitleProviderAdd), "indigo").
				Markdown(body)
			cb.Buttons(DefaultBtn(e.i18n.T(MsgCardBack), "act:/provider/add-cancel"))
			return cb.Build()
		case "other":
			cb := NewCard().Title(e.i18n.T(MsgCardTitleProviderAdd), "indigo").
				Markdown(e.i18n.T(MsgProviderAddUsage))
			cb.Buttons(DefaultBtn(e.i18n.T(MsgCardBack), "act:/provider/add-cancel"))
			return cb.Build()
		}
	}

	// Show preset selection card
	agentType := e.agent.Name()
	lang := e.i18n.CurrentLang()

	cb := NewCard().Title(e.i18n.T(MsgCardTitleProviderAdd), "indigo").
		Markdown(e.i18n.T(MsgProviderAddPickHint))

	presets, err := FetchProviderPresets()
	if err == nil && presets != nil {
		for _, preset := range presets.Providers {
			if !preset.SupportsAgent(agentType) {
				continue
			}
			desc := preset.Description
			if lang == LangChinese || lang == LangTraditionalChinese {
				if preset.DescriptionZh != "" {
					desc = preset.DescriptionZh
				}
			}
			label := preset.DisplayName
			if desc != "" {
				label += " — " + desc
			}
			cb.ListItem(label, preset.DisplayName, "act:/provider/add "+preset.Name)
		}
	}

	// Show linkable global providers not yet in this project
	if e.listGlobalProvidersFunc != nil {
		globals, gErr := e.listGlobalProvidersFunc(agentType)
		if gErr == nil && len(globals) > 0 {
			var existing map[string]bool
			if sw, ok := e.agent.(ProviderSwitcher); ok {
				existing = make(map[string]bool)
				for _, p := range sw.ListProviders() {
					existing[p.Name] = true
				}
			}
			var linkable []ProviderConfig
			for _, g := range globals {
				if existing[g.Name] {
					continue
				}
				linkable = append(linkable, g)
			}
			if len(linkable) > 0 {
				cb.Divider()
				cb.Markdown("🔗 " + e.i18n.T(MsgProviderLinkGlobal))
				for _, g := range linkable {
					label := g.Name
					if g.Model != "" {
						label += " · " + g.Model
					}
					cb.ListItem(label, g.Name, "act:/provider/link "+g.Name)
				}
			}
		}
	}

	cb.Divider()
	cb.Buttons(
		DefaultBtn("✏️ "+e.i18n.T(MsgProviderAddOther), "act:/provider/add-other"),
		DefaultBtn(e.i18n.T(MsgCardBack), "nav:/provider"),
	)
	return cb.Build()
}

func (e *Engine) executeProviderLink(sessionKey, name string) {
	name = strings.TrimSpace(name)
	if name == "" || e.listGlobalProvidersFunc == nil {
		return
	}
	agentType := e.agent.Name()
	globals, err := e.listGlobalProvidersFunc(agentType)
	if err != nil {
		slog.Warn("provider link: list global providers", "error", err)
		return
	}
	var target *ProviderConfig
	for i := range globals {
		if globals[i].Name == name {
			target = &globals[i]
			break
		}
	}
	if target == nil {
		slog.Warn("provider link: global provider not found or incompatible agent type", "name", name, "agentType", agentType)
		return
	}

	sw, ok := e.agent.(ProviderSwitcher)
	if !ok {
		return
	}
	for _, p := range sw.ListProviders() {
		if p.Name == name {
			return // already linked
		}
	}
	updated := append(sw.ListProviders(), *target)
	sw.SetProviders(updated)

	// Save the updated provider_refs
	if e.providerRefsSaveFunc != nil {
		refs := make([]string, 0, len(updated))
		for _, p := range updated {
			refs = append(refs, p.Name)
		}
		if err := e.providerRefsSaveFunc(refs); err != nil {
			slog.Error("provider link: save refs", "error", err)
		}
	}
}

func (e *Engine) renderCronCard(sessionKey string, userID string) *Card {
	if e.cronScheduler == nil {
		return e.simpleCard(e.i18n.T(MsgCardTitleCron), "orange", e.i18n.T(MsgCronNotAvailable))
	}

	jobs := e.cronScheduler.Store().ListBySessionKey(sessionKey)
	if len(jobs) == 0 {
		return e.simpleCard(e.i18n.T(MsgCardTitleCron), "orange", e.i18n.T(MsgCronEmpty))
	}

	lang := e.i18n.CurrentLang()
	now := time.Now()

	cb := NewCard().Title(e.i18n.T(MsgCardTitleCron), "orange")
	cb.Markdown(fmt.Sprintf(e.i18n.T(MsgCronListTitle), len(jobs)))

	for _, j := range jobs {
		status := "✅"
		if !j.Enabled {
			status = "⏸"
		}

		desc := j.Description
		if desc == "" {
			if j.IsShellJob() {
				desc = "🖥 " + truncateStr(j.Exec, 60)
			} else {
				desc = truncateStr(j.Prompt, 60)
			}
		}
		if j.Mute {
			desc += " [mute]"
		}

		human := cronDisplaySchedule(j.CronExpr, lang)
		loc := cronDisplayLocation(j.CronExpr)

		var sb strings.Builder
		fmt.Fprintf(&sb, "%s %s\n", status, desc)
		sb.WriteString(e.i18n.Tf(MsgCronIDLabel, j.ID))
		sb.WriteString(e.i18n.Tf(MsgCronScheduleLabel, human, j.CronExpr))
		nextRun := e.cronScheduler.NextRun(j.ID).In(loc)
		if !nextRun.IsZero() {
			fmtStr := cronTimeFormat(nextRun, now.In(loc))
			sb.WriteString(e.i18n.Tf(MsgCronNextRunLabel, nextRun.Format(fmtStr)))
		}
		if !j.LastRun.IsZero() {
			lastRun := j.LastRun.In(loc)
			fmtStr := cronTimeFormat(lastRun, now.In(loc))
			sb.WriteString(e.i18n.Tf(MsgCronLastRunLabel, lastRun.Format(fmtStr)))
			if j.LastError != "" {
				sb.WriteString(e.i18n.Tf(MsgCronFailedSuffix, truncateStr(j.LastError, 40)))
			}
			sb.WriteString("\n")
		}
		cb.Markdown(sb.String())

		var btns []CardButton
		if j.Enabled {
			btns = append(btns, DefaultBtn(e.i18n.T(MsgCronBtnDisable), fmt.Sprintf("act:/cron disable %s", j.ID)))
		} else {
			btns = append(btns, PrimaryBtn(e.i18n.T(MsgCronBtnEnable), fmt.Sprintf("act:/cron enable %s", j.ID)))
		}
		if j.Mute {
			btns = append(btns, DefaultBtn(e.i18n.T(MsgCronBtnUnmute), fmt.Sprintf("act:/cron unmute %s", j.ID)))
		} else {
			btns = append(btns, DefaultBtn(e.i18n.T(MsgCronBtnMute), fmt.Sprintf("act:/cron mute %s", j.ID)))
		}
		btns = append(btns, DangerBtn(e.i18n.T(MsgCronBtnDelete), fmt.Sprintf("act:/cron delete %s", j.ID)))
		cb.ButtonsEqual(btns...)
	}

	cb.Divider()
	cb.Note(e.i18n.T(MsgCronCardHint))
	cb.Buttons(e.cardBackButton())
	return cb.Build()
}

func (e *Engine) renderTimerCard(sessionKey string, userID string) *Card {
	if e.timerScheduler == nil {
		return e.simpleCard(e.i18n.T(MsgCardTitleTimer), "blue", e.i18n.T(MsgTimerNotAvailable))
	}

	jobs := e.timerScheduler.Store().ListPending()
	// Filter to current session
	var filtered []*TimerJob
	for _, j := range jobs {
		if j.SessionKey == sessionKey {
			filtered = append(filtered, j)
		}
	}
	if len(filtered) == 0 {
		return e.simpleCard(e.i18n.T(MsgCardTitleTimer), "blue", e.i18n.T(MsgTimerEmpty))
	}

	cb := NewCard().Title(e.i18n.T(MsgCardTitleTimer), "blue")
	cb.Markdown(fmt.Sprintf(e.i18n.T(MsgTimerListTitle), len(filtered)))

	for _, j := range filtered {
		desc := j.Description
		if desc == "" {
			if j.IsShellJob() {
				desc = "🖥 " + truncateStr(j.Exec, 60)
			} else {
				desc = truncateStr(j.Prompt, 60)
			}
		}
		if j.Mute {
			desc += " [mute]"
		}

		remaining := FormatTimerRemaining(j.ScheduledAt)

		var sb strings.Builder
		fmt.Fprintf(&sb, "⏰ %s\n", desc)
		sb.WriteString(e.i18n.Tf(MsgTimerIDLabel, j.ID))
		sb.WriteString(e.i18n.Tf(MsgTimerScheduledLabel, j.ScheduledAt.Format("2006-01-02 15:04"), remaining))
		if j.LastError != "" {
			sb.WriteString(e.i18n.Tf(MsgTimerFailedSuffix, truncateStr(j.LastError, 40)))
		}
		cb.Markdown(sb.String())

		var btns []CardButton
		if j.Mute {
			btns = append(btns, DefaultBtn(e.i18n.T(MsgTimerBtnUnmute), fmt.Sprintf("act:/timer unmute %s", j.ID)))
		} else {
			btns = append(btns, DefaultBtn(e.i18n.T(MsgTimerBtnMute), fmt.Sprintf("act:/timer mute %s", j.ID)))
		}
		btns = append(btns, DangerBtn(e.i18n.T(MsgTimerBtnDelete), fmt.Sprintf("act:/timer delete %s", j.ID)))
		cb.ButtonsEqual(btns...)
	}

	cb.Divider()
	cb.Note(e.i18n.T(MsgTimerCardHint))
	cb.Buttons(e.cardBackButton())
	return cb.Build()
}

func (e *Engine) renderCommandsCard() *Card {
	cmds := e.commands.ListAll()
	if len(cmds) == 0 {
		return e.simpleCard(e.i18n.T(MsgCardTitleCommands), "purple", e.i18n.T(MsgCommandsEmpty))
	}

	var sb strings.Builder
	sb.WriteString(e.i18n.Tf(MsgCommandsTitle, len(cmds)))
	for _, c := range cmds {
		tag := ""
		if c.Source == "agent" {
			tag = e.i18n.T(MsgCommandsTagAgent)
		} else if c.Exec != "" {
			tag = e.i18n.T(MsgCommandsTagShell)
		}
		desc := c.Description
		if desc == "" {
			if c.Exec != "" {
				desc = "$ " + truncateStr(c.Exec, 60)
			} else {
				desc = truncateStr(c.Prompt, 60)
			}
		}
		fmt.Fprintf(&sb, "/%s%s — %s\n", c.Name, tag, desc)
	}

	return NewCard().Title(e.i18n.T(MsgCardTitleCommands), "purple").
		Markdown(sb.String()).
		Note(e.i18n.T(MsgCommandsHint)).
		Buttons(e.cardBackButton()).
		Build()
}

func (e *Engine) renderAliasCard() *Card {
	e.aliasMu.RLock()
	defer e.aliasMu.RUnlock()

	if len(e.aliases) == 0 {
		return e.simpleCard(e.i18n.T(MsgCardTitleAlias), "purple", e.i18n.T(MsgAliasEmpty))
	}

	names := make([]string, 0, len(e.aliases))
	for n := range e.aliases {
		names = append(names, n)
	}
	sort.Strings(names)

	var sb strings.Builder
	fmt.Fprintf(&sb, e.i18n.T(MsgAliasListHeader), len(e.aliases))
	sb.WriteString("\n")
	for _, n := range names {
		fmt.Fprintf(&sb, "`%s` → `%s`\n", n, e.aliases[n])
	}

	return NewCard().Title(e.i18n.T(MsgCardTitleAlias), "purple").
		Markdown(sb.String()).
		Buttons(e.cardBackButton()).
		Build()
}

func (e *Engine) renderConfigCard() *Card {
	items := e.configItems()
	isZh := e.i18n.IsZhLike()

	var sb strings.Builder
	sb.WriteString(e.i18n.T(MsgConfigTitle))
	for _, item := range items {
		fmt.Fprintf(&sb, "`%s` = `%s`\n  %s\n\n", item.key, item.getFunc(), item.description(isZh))
	}

	return NewCard().Title(e.i18n.T(MsgCardTitleConfig), "grey").
		Markdown(sb.String()).
		Note(e.i18n.T(MsgConfigHint)).
		Buttons(e.cardBackButton()).
		Build()
}

func (e *Engine) renderSkillsCard() *Card {
	skills := e.skills.ListAll()
	if len(skills) == 0 {
		return e.simpleCard(e.i18n.T(MsgCardTitleSkills), "purple", e.i18n.T(MsgSkillsEmpty))
	}

	var sb strings.Builder
	sb.WriteString(e.i18n.Tf(MsgSkillsTitle, e.agent.Name(), len(skills)))
	for _, s := range skills {
		fmt.Fprintf(&sb, "  /%s — %s\n", s.Name, s.Description)
	}

	return NewCard().Title(e.i18n.T(MsgCardTitleSkills), "purple").
		Markdown(sb.String()).
		Note(e.i18n.T(MsgSkillsHint)).
		Buttons(e.cardBackButton()).
		Build()
}

func (e *Engine) renderDoctorCard() *Card {
	results := RunDoctorChecks(e.ctx, e.agent, e.platforms, DoctorCheckOptions{DataDir: e.dataDir})
	results = append(results, e.platformToolDoctorChecks(e.ctx, nil)...)
	report := FormatDoctorResults(results, e.i18n)
	return NewCard().
		Title(e.i18n.T(MsgCardTitleDoctor), "orange").
		Markdown(report).
		Buttons(e.cardBackButton()).
		Build()
}

func (e *Engine) renderVersionCard() *Card {
	return NewCard().
		Title(e.i18n.T(MsgCardTitleVersion), "grey").
		Markdown(VersionInfo).
		Buttons(e.cardBackButton()).
		Build()
}

func (e *Engine) renderUpgradeCard() *Card {
	title := e.i18n.T(MsgCardTitleUpgrade)
	cur := CurrentVersion
	channel := e.updateChannel.Effective()
	if cur == "" || cur == "dev" {
		return e.simpleCard(title, "grey", e.i18n.T(MsgUpgradeDevBuild))
	}

	type result struct {
		release *ReleaseInfo
		err     error
	}
	ch := make(chan result, 1)
	go func() {
		r, err := CheckForUpdateInChannel(cur, channel)
		ch <- result{r, err}
	}()

	var content string
	select {
	case res := <-ch:
		if res.err != nil {
			content = e.i18n.Tf(MsgError, res.err)
		} else if res.release == nil {
			content = e.i18n.Tf(MsgUpgradeUpToDateChannel, channel, cur)
		} else {
			body := localizedReleaseBodyPreview(res.release.Body, e.i18n.CurrentLang())
			summary := e.i18n.Tf(MsgUpgradeChannelSummary, channel, channel.ReleaseType(res.release.Prerelease))
			content = fmt.Sprintf(e.i18n.T(MsgUpgradeAvailableAction), cur, res.release.TagName, summary+"\n\n"+body)
		}
	case <-time.After(8 * time.Second):
		content = "⏱ " + e.i18n.Tf(MsgUpgradeCheckingChannel, channel) + e.i18n.T(MsgUpgradeTimeoutSuffix)
	}

	return NewCard().
		Title(title, "grey").
		Markdown(content).
		Buttons(e.cardBackButton()).
		Build()
}

// ──────────────────────────────────────────────────────────────
// /memory command
// ──────────────────────────────────────────────────────────────

func (e *Engine) cmdMemory(p Platform, msg *Message, args []string) {
	agent, _, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	mp, ok := agent.(MemoryFileProvider)
	if !ok {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgMemoryNotSupported))
		return
	}

	if len(args) == 0 {
		// /memory — show project memory
		e.showMemoryFile(p, msg, mp.ProjectMemoryFile(), false)
		return
	}

	sub := matchSubCommand(strings.ToLower(args[0]), []string{"add", "global", "show", "help"})
	switch sub {
	case "add":
		text := strings.TrimSpace(strings.Join(args[1:], " "))
		if text == "" {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgMemoryAddUsage))
			return
		}
		e.appendMemoryFile(p, msg, mp.ProjectMemoryFile(), text)

	case "global":
		if len(args) == 1 {
			// /memory global — show global memory
			e.showMemoryFile(p, msg, mp.GlobalMemoryFile(), true)
			return
		}
		if strings.ToLower(args[1]) == "add" {
			text := strings.TrimSpace(strings.Join(args[2:], " "))
			if text == "" {
				e.reply(p, msg.ReplyCtx, e.i18n.T(MsgMemoryAddUsage))
				return
			}
			e.appendMemoryFile(p, msg, mp.GlobalMemoryFile(), text)
		} else {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgMemoryAddUsage))
		}

	case "show":
		e.showMemoryFile(p, msg, mp.ProjectMemoryFile(), false)

	case "help", "--help", "-h":
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgMemoryAddUsage))

	default:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgMemoryAddUsage))
	}
}

func (e *Engine) showMemoryFile(p Platform, msg *Message, filePath string, isGlobal bool) {
	if filePath == "" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgMemoryNotSupported))
		return
	}

	data, err := os.ReadFile(filePath)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgMemoryEmpty), filePath))
		return
	}

	content := string(data)
	if len([]rune(content)) > 2000 {
		content = string([]rune(content)[:2000]) + "\n\n... (truncated)"
	}

	if isGlobal {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgMemoryShowGlobal), filePath, content))
	} else {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgMemoryShowProject), filePath, content))
	}
}

func (e *Engine) appendMemoryFile(p Platform, msg *Message, filePath, text string) {
	if filePath == "" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgMemoryNotSupported))
		return
	}

	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgMemoryAddFailed), err))
		return
	}

	f, err := os.OpenFile(filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgMemoryAddFailed), err))
		return
	}
	entry := "\n- " + text + "\n"
	if _, err := f.WriteString(entry); err != nil {
		_ = f.Close()
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgMemoryAddFailed), err))
		return
	}
	if err := f.Close(); err != nil {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgMemoryAddFailed), err))
		return
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgMemoryAdded), filePath))
}

// ──────────────────────────────────────────────────────────────
// /cron command
// ──────────────────────────────────────────────────────────────

func (e *Engine) cmdCron(p Platform, msg *Message, args []string) {
	if e.cronScheduler == nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronNotAvailable))
		return
	}

	if len(args) == 0 {
		if !supportsCards(p) {
			e.cmdCronList(p, msg)
			return
		}
		e.replyWithCard(p, msg.ReplyCtx, e.renderCronCard(msg.SessionKey, msg.UserID))
		return
	}

	sub := matchSubCommand(strings.ToLower(args[0]), []string{
		"add", "addexec", "list", "exec", "run", "trigger", "del", "delete", "rm", "remove", "enable", "disable", "mute", "unmute", "setup",
	})
	switch sub {
	case "add":
		e.cmdCronAdd(p, msg, args[1:])
	case "addexec":
		e.cmdCronAddExec(p, msg, args[1:])
	case "list":
		e.cmdCronList(p, msg)
	case "exec", "run", "trigger":
		e.cmdCronExec(p, msg, args[1:])
	case "del", "delete", "rm", "remove":
		e.cmdCronDel(p, msg, args[1:])
	case "enable":
		e.cmdCronToggle(p, msg, args[1:], true)
	case "disable":
		e.cmdCronToggle(p, msg, args[1:], false)
	case "mute":
		e.cmdCronMute(p, msg, args[1:], true)
	case "unmute":
		e.cmdCronMute(p, msg, args[1:], false)
	case "setup":
		e.cmdCronSetup(p, msg)
	default:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronUsage))
	}
}

func (e *Engine) replyScheduledJobError(p Platform, msg *Message, err error) {
	if errors.Is(err, ErrPersistentProactiveDeliveryUnsupported) {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronTargetUnsupported))
		return
	}
	e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
}

func (e *Engine) cmdCronAdd(p Platform, msg *Message, args []string) {
	// /cron add <min> <hour> <day> <month> <weekday> <prompt...>
	if len(args) < 6 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronAddUsage))
		return
	}

	cronExpr := strings.Join(args[:5], " ")
	prompt := strings.Join(args[5:], " ")

	job := &CronJob{
		ID:         GenerateCronID(),
		Project:    e.name,
		SessionKey: msg.SessionKey,
		CronExpr:   cronExpr,
		Prompt:     prompt,
		Enabled:    true,
		CreatedAt:  time.Now(),
	}

	if err := e.cronScheduler.AddJob(job); err != nil {
		e.replyScheduledJobError(p, msg, err)
		return
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronAdded), job.ID, cronExpr, truncateStr(prompt, 60)))
}

func (e *Engine) cmdCronAddExec(p Platform, msg *Message, args []string) {
	if !e.isAdmin(msg.UserID) {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgAdminRequired), "/cron addexec"))
		return
	}

	// /cron addexec <min> <hour> <day> <month> <weekday> <shell command...>
	if len(args) < 6 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronAddExecUsage))
		return
	}

	cronExpr := strings.Join(args[:5], " ")
	shellCmd := strings.Join(args[5:], " ")

	job := &CronJob{
		ID:         GenerateCronID(),
		Project:    e.name,
		SessionKey: msg.SessionKey,
		CronExpr:   cronExpr,
		Exec:       shellCmd,
		Enabled:    true,
		CreatedAt:  time.Now(),
	}

	if err := e.cronScheduler.AddJob(job); err != nil {
		e.replyScheduledJobError(p, msg, err)
		return
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronAddedExec), job.ID, cronExpr, truncateStr(shellCmd, 60)))
}

func (e *Engine) cmdCronList(p Platform, msg *Message) {
	jobs := e.cronScheduler.Store().ListByProject(e.name)
	if len(jobs) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronEmpty))
		return
	}

	lang := e.i18n.CurrentLang()
	now := time.Now()
	var sb strings.Builder
	fmt.Fprintf(&sb, e.i18n.T(MsgCronListTitle), len(jobs))
	sb.WriteString("\n")
	sb.WriteString("\n")

	for i, j := range jobs {
		if i > 0 {
			sb.WriteString("\n")
		}

		status := "✅"
		if !j.Enabled {
			status = "⏸"
		}
		desc := j.Description
		if desc == "" {
			if j.IsShellJob() {
				desc = "🖥 " + truncateStr(j.Exec, 60)
			} else {
				desc = truncateStr(j.Prompt, 60)
			}
		}
		if j.Mute {
			desc += " [mute]"
		}
		fmt.Fprintf(&sb, "%s %s\n", status, desc)

		fmt.Fprintf(&sb, "ID: %s\n", j.ID)

		human := cronDisplaySchedule(j.CronExpr, lang)
		loc := cronDisplayLocation(j.CronExpr)
		sb.WriteString(e.i18n.Tf(MsgCronScheduleLabel, human, j.CronExpr))

		nextRun := e.cronScheduler.NextRun(j.ID).In(loc)
		if !nextRun.IsZero() {
			fmtStr := cronTimeFormat(nextRun, now.In(loc))
			sb.WriteString(e.i18n.Tf(MsgCronNextRunLabel, nextRun.Format(fmtStr)))
		}

		if !j.LastRun.IsZero() {
			lastRun := j.LastRun.In(loc)
			fmtStr := cronTimeFormat(lastRun, now.In(loc))
			sb.WriteString(e.i18n.Tf(MsgCronLastRunLabel, lastRun.Format(fmtStr)))
			if j.LastError != "" {
				fmt.Fprintf(&sb, " (failed: %s)", truncateStr(j.LastError, 40))
			}
			sb.WriteString("\n")
		}
	}

	fmt.Fprintf(&sb, "\n%s", e.i18n.T(MsgCronListFooter))
	e.reply(p, msg.ReplyCtx, sb.String())
}

func (e *Engine) cmdCronExec(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronExecUsage))
		return
	}
	id := args[0]
	job := e.cronScheduler.store.Get(id)
	if job == nil {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronNotFound), id))
		return
	}
	if job.IsShellJob() && !e.isAdmin(msg.UserID) {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgAdminRequired), "/cron exec"))
		return
	}
	if err := e.cronScheduler.RunJobNow(id); err != nil {
		switch {
		case errors.Is(err, ErrCronJobNotFound):
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronNotFound), id))
		case errors.Is(err, ErrCronProjectNotFound):
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronProjectUnavailable))
		case errors.Is(err, ErrPersistentProactiveDeliveryUnsupported):
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronTargetUnsupported))
		default:
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
		}
		return
	}
	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronTriggered), id))
}

func (e *Engine) cmdCronDel(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronDelUsage))
		return
	}
	id := args[0]
	if e.cronScheduler.RemoveJob(id) {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronDeleted), id))
	} else {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronNotFound), id))
	}
}

func (e *Engine) cmdCronToggle(p Platform, msg *Message, args []string, enable bool) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronDelUsage))
		return
	}
	id := args[0]
	var err error
	if enable {
		err = e.cronScheduler.EnableJob(id)
	} else {
		err = e.cronScheduler.DisableJob(id)
	}
	if err != nil {
		e.replyScheduledJobError(p, msg, err)
		return
	}
	if enable {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronEnabled), id))
	} else {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronDisabled), id))
	}
}

func (e *Engine) cmdCronMute(p Platform, msg *Message, args []string, mute bool) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCronDelUsage))
		return
	}
	id := args[0]
	if !e.cronScheduler.SetMute(id, mute) {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronNotFound), id))
		return
	}
	if mute {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronMuted), id))
	} else {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronUnmuted), id))
	}
}

func (e *Engine) cmdCronSetup(p Platform, msg *Message) {
	result, baseName, err := e.setupMemoryFile()
	switch result {
	case setupNative:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSetupNative))
	case setupNoMemory:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgRelaySetupNoMemory))
	case setupExists:
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgRelaySetupExists), baseName))
	case setupError:
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
	case setupOK:
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCronSetupOK), baseName))
	}
}

// ──────────────────────────────────────────────────────────────
// /timer command
// ──────────────────────────────────────────────────────────────

func (e *Engine) cmdTimer(p Platform, msg *Message, args []string) {
	if e.timerScheduler == nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTimerNotAvailable))
		return
	}

	if len(args) == 0 {
		if !supportsCards(p) {
			e.cmdTimerList(p, msg)
			return
		}
		e.replyWithCard(p, msg.ReplyCtx, e.renderTimerCard(msg.SessionKey, msg.UserID))
		return
	}

	sub := matchSubCommand(strings.ToLower(args[0]), []string{
		"add", "addexec", "list", "del", "delete", "rm", "remove", "mute", "unmute",
	})
	switch sub {
	case "add":
		e.cmdTimerAdd(p, msg, args[1:])
	case "addexec":
		e.cmdTimerAddExec(p, msg, args[1:])
	case "list":
		e.cmdTimerList(p, msg)
	case "del", "delete", "rm", "remove":
		e.cmdTimerDel(p, msg, args[1:])
	case "mute":
		e.cmdTimerMute(p, msg, args[1:], true)
	case "unmute":
		e.cmdTimerMute(p, msg, args[1:], false)
	default:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTimerUsage))
	}
}

func (e *Engine) cmdTimerAdd(p Platform, msg *Message, args []string) {
	// /timer add <delay_or_time> <prompt...>
	if len(args) < 2 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTimerAddUsage))
		return
	}

	fireAt, err := ParseDelayOrTime(args[0])
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
		return
	}

	prompt := strings.Join(args[1:], " ")

	job := &TimerJob{
		ID:          GenerateTimerID(),
		Project:     e.name,
		SessionKey:  msg.SessionKey,
		ScheduledAt: fireAt,
		Prompt:      prompt,
		CreatedAt:   time.Now(),
	}

	if err := e.timerScheduler.AddJob(job); err != nil {
		e.replyScheduledJobError(p, msg, err)
		return
	}

	remaining := FormatTimerRemaining(fireAt)
	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgTimerAdded), job.ID, remaining, truncateStr(prompt, 60)))
}

func (e *Engine) cmdTimerAddExec(p Platform, msg *Message, args []string) {
	if !e.isAdmin(msg.UserID) {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgAdminRequired), "/timer addexec"))
		return
	}

	// /timer addexec <delay_or_time> <shell command...>
	if len(args) < 2 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTimerAddExecUsage))
		return
	}

	fireAt, err := ParseDelayOrTime(args[0])
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
		return
	}

	shellCmd := strings.Join(args[1:], " ")

	job := &TimerJob{
		ID:          GenerateTimerID(),
		Project:     e.name,
		SessionKey:  msg.SessionKey,
		ScheduledAt: fireAt,
		Exec:        shellCmd,
		CreatedAt:   time.Now(),
	}

	if err := e.timerScheduler.AddJob(job); err != nil {
		e.replyScheduledJobError(p, msg, err)
		return
	}

	remaining := FormatTimerRemaining(fireAt)
	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgTimerAddedExec), job.ID, remaining, truncateStr(shellCmd, 60)))
}

func (e *Engine) cmdTimerList(p Platform, msg *Message) {
	jobs := e.timerScheduler.Store().ListPending()
	// Filter to current session
	var filtered []*TimerJob
	for _, j := range jobs {
		if j.SessionKey == msg.SessionKey {
			filtered = append(filtered, j)
		}
	}
	if len(filtered) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTimerEmpty))
		return
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, e.i18n.T(MsgTimerListTitle), len(filtered))
	sb.WriteString("\n")

	for i, j := range filtered {
		if i > 0 {
			sb.WriteString("\n")
		}
		desc := j.Description
		if desc == "" {
			if j.IsShellJob() {
				desc = "🖥 " + truncateStr(j.Exec, 60)
			} else {
				desc = truncateStr(j.Prompt, 60)
			}
		}
		if j.Mute {
			desc += " [mute]"
		}
		remaining := FormatTimerRemaining(j.ScheduledAt)
		fmt.Fprintf(&sb, "⏰ %s (%s)\n", desc, remaining)
		fmt.Fprintf(&sb, "ID: %s\n", j.ID)
	}

	fmt.Fprintf(&sb, "\n%s", e.i18n.T(MsgTimerListFooter))
	e.reply(p, msg.ReplyCtx, sb.String())
}

func (e *Engine) cmdTimerDel(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTimerDelUsage))
		return
	}
	id := args[0]
	if !e.timerScheduler.RemoveJob(id) {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTimerNotFound))
		return
	}
	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgTimerDeleted), id))
}

func (e *Engine) cmdTimerMute(p Platform, msg *Message, args []string, mute bool) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTimerMuteUsage))
		return
	}
	id := args[0]
	if !e.timerScheduler.SetMute(id, mute) {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgTimerNotFound))
		return
	}
	if mute {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgTimerMuted), id))
	} else {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgTimerUnmuted), id))
	}
}

// ──────────────────────────────────────────────────────────────
// Heartbeat management commands
// ──────────────────────────────────────────────────────────────

func (e *Engine) cmdHeartbeat(p Platform, msg *Message, args []string) {
	if e.heartbeatScheduler == nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgHeartbeatNotAvailable))
		return
	}

	status := e.heartbeatScheduler.Status(e.name)
	if status == nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgHeartbeatNotAvailable))
		return
	}

	sub := "status"
	if len(args) > 0 {
		sub = matchSubCommand(strings.ToLower(args[0]), []string{
			"status", "pause", "stop", "resume", "start", "run", "trigger", "interval",
		})
	}

	switch sub {
	case "status", "":
		if supportsCards(p) {
			e.replyWithCard(p, msg.ReplyCtx, e.renderHeartbeatCard())
			return
		}
		e.cmdHeartbeatStatusText(p, msg, status)
	case "pause", "stop":
		e.heartbeatScheduler.Pause(e.name)
		if supportsCards(p) {
			e.replyWithCard(p, msg.ReplyCtx, e.renderHeartbeatCard())
		} else {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgHeartbeatPaused))
		}
	case "resume", "start":
		e.heartbeatScheduler.Resume(e.name)
		if supportsCards(p) {
			e.replyWithCard(p, msg.ReplyCtx, e.renderHeartbeatCard())
		} else {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgHeartbeatResumed))
		}
	case "run", "trigger":
		e.heartbeatScheduler.TriggerNow(e.name)
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgHeartbeatTriggered))
	case "interval":
		if len(args) < 2 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgHeartbeatUsage))
			return
		}
		mins, err := strconv.Atoi(args[1])
		if err != nil || mins <= 0 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgHeartbeatInvalidMins))
			return
		}
		e.heartbeatScheduler.SetInterval(e.name, mins)
		if supportsCards(p) {
			e.replyWithCard(p, msg.ReplyCtx, e.renderHeartbeatCard())
		} else {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgHeartbeatInterval), mins))
		}
	default:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgHeartbeatUsage))
	}
}

func (e *Engine) cmdHeartbeatStatusText(p Platform, msg *Message, st *HeartbeatStatus) {
	stateStr, yesNo := e.heartbeatLocalizedHelpers()

	lastRunStr := ""
	if !st.LastRun.IsZero() {
		lang := e.i18n.CurrentLang()
		switch lang {
		case LangChinese, LangTraditionalChinese:
			lastRunStr = "上次执行: " + st.LastRun.Format("01-02 15:04:05") + "\n"
		case LangJapanese:
			lastRunStr = "最終実行: " + st.LastRun.Format("01-02 15:04:05") + "\n"
		default:
			lastRunStr = "Last run: " + st.LastRun.Format("01-02 15:04:05") + "\n"
		}
		if st.LastError != "" {
			lastRunStr += "⚠️ " + truncateStr(st.LastError, 80) + "\n"
		}
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgHeartbeatStatus),
		stateStr(st.Paused),
		st.IntervalMins,
		yesNo(st.OnlyWhenIdle),
		yesNo(st.Silent),
		st.RunCount,
		st.ErrorCount,
		st.SkippedBusy,
		lastRunStr,
	))
}

func (e *Engine) heartbeatLocalizedHelpers() (stateStr func(paused bool) string, yesNo func(bool) string) {
	lang := e.i18n.CurrentLang()
	switch lang {
	case LangChinese, LangTraditionalChinese:
		stateStr = func(paused bool) string {
			if paused {
				return "⏸ 已暂停"
			}
			return "▶️ 运行中"
		}
		yesNo = func(b bool) string {
			if b {
				return "是"
			}
			return "否"
		}
	case LangJapanese:
		stateStr = func(paused bool) string {
			if paused {
				return "⏸ 一時停止"
			}
			return "▶️ 実行中"
		}
		yesNo = func(b bool) string {
			if b {
				return "はい"
			}
			return "いいえ"
		}
	default:
		stateStr = func(paused bool) string {
			if paused {
				return "⏸ paused"
			}
			return "▶️ running"
		}
		yesNo = func(b bool) string {
			if b {
				return "yes"
			}
			return "no"
		}
	}
	return
}

func (e *Engine) renderHeartbeatCard() *Card {
	if e.heartbeatScheduler == nil {
		return e.simpleCard(e.i18n.T(MsgCardTitleHeartbeat), "purple", e.i18n.T(MsgHeartbeatNotAvailable))
	}
	st := e.heartbeatScheduler.Status(e.name)
	if st == nil {
		return e.simpleCard(e.i18n.T(MsgCardTitleHeartbeat), "purple", e.i18n.T(MsgHeartbeatNotAvailable))
	}

	stateStr, yesNo := e.heartbeatLocalizedHelpers()
	lang := e.i18n.CurrentLang()

	lastRunStr := ""
	if !st.LastRun.IsZero() {
		switch lang {
		case LangChinese, LangTraditionalChinese:
			lastRunStr = "上次执行: " + st.LastRun.Format("01-02 15:04:05") + "\n"
		case LangJapanese:
			lastRunStr = "最終実行: " + st.LastRun.Format("01-02 15:04:05") + "\n"
		default:
			lastRunStr = "Last run: " + st.LastRun.Format("01-02 15:04:05") + "\n"
		}
		if st.LastError != "" {
			lastRunStr += "⚠️ " + truncateStr(st.LastError, 80) + "\n"
		}
	}

	body := fmt.Sprintf(e.i18n.T(MsgHeartbeatStatus),
		stateStr(st.Paused),
		st.IntervalMins,
		yesNo(st.OnlyWhenIdle),
		yesNo(st.Silent),
		st.RunCount,
		st.ErrorCount,
		st.SkippedBusy,
		lastRunStr,
	)

	cb := NewCard().Title(e.i18n.T(MsgCardTitleHeartbeat), "purple").Markdown(body)

	var actionBtns []CardButton
	if st.Paused {
		actionBtns = append(actionBtns, PrimaryBtn("▶️ Resume", "act:/heartbeat resume"))
	} else {
		actionBtns = append(actionBtns, DefaultBtn("⏸ Pause", "act:/heartbeat pause"))
	}
	actionBtns = append(actionBtns, DefaultBtn("💓 Run Now", "act:/heartbeat run"))
	cb.Buttons(actionBtns...)

	cb.Buttons(e.cardBackButton())

	return cb.Build()
}

// ──────────────────────────────────────────────────────────────
// Custom command execution & management
// ──────────────────────────────────────────────────────────────

func (e *Engine) executeCustomCommand(p Platform, msg *Message, cmd *CustomCommand, args []string) {
	if cmd.Exec != "" && !e.isAdmin(msg.UserID) {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgAdminRequired), "/"+cmd.Name))
		return
	}
	// If this is an exec command, run shell command directly
	if cmd.Exec != "" {
		done := e.updates().retainWork()
		go func() { defer done(); e.executeShellCommand(p, msg, cmd, args) }()
		return
	}

	// Otherwise, use prompt template
	prompt := ExpandPrompt(cmd.Prompt, args)

	// Resolve workspace-aware agent in multi-workspace mode. Without this the
	// custom command always runs against the global e.agent (with the
	// project-level work_dir), bypassing any per-channel binding written by
	// /workspace bind.
	agent, sessions, interactiveKey, workspaceDir, err := e.commandContextWithWorkspace(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	session := sessions.GetOrCreateActive(interactiveKey)
	if !session.TryLock() {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPreviousProcessing))
		return
	}

	slog.Info("executing custom command",
		"command", cmd.Name,
		"source", cmd.Source,
		"user", msg.UserName,
		"workspace", workspaceDir,
	)

	msg.Content = prompt
	done := e.updates().retainWork()
	go func() {
		defer done()
		e.processInteractiveMessageWith(p, msg, session, agent, sessions, interactiveKey, workspaceDir, msg.SessionKey)
	}()
}

// executeShellCommand runs a shell command and sends the output to the user.
func (e *Engine) executeShellCommand(p Platform, msg *Message, cmd *CustomCommand, args []string) {
	slog.Info("executing shell command",
		"command", cmd.Name,
		"exec", cmd.Exec,
		"user", msg.UserName,
	)

	// Expand placeholders in exec command
	execCmd := ExpandPrompt(cmd.Exec, args)

	// Determine working directory
	workDir := cmd.WorkDir
	if workDir == "" {
		// Default to agent's work_dir if available
		if e.agent != nil {
			if agentOpts, ok := e.agent.(interface{ GetWorkDir() string }); ok {
				workDir = agentOpts.GetWorkDir()
			}
		}
	}
	if workDir == "" {
		workDir, _ = os.Getwd()
	}

	_ = e.runShellWithProgress(p, msg.ReplyCtx, execCmd, workDir, 60*time.Second, 4000)
}

func (e *Engine) cmdCommands(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		if !supportsCards(p) {
			e.cmdCommandsList(p, msg)
			return
		}
		e.replyWithCard(p, msg.ReplyCtx, e.renderCommandsCard())
		return
	}

	sub := matchSubCommand(strings.ToLower(args[0]), []string{
		"list", "add", "addexec", "del", "delete", "rm", "remove",
	})
	switch sub {
	case "list":
		e.cmdCommandsList(p, msg)
	case "add":
		e.cmdCommandsAdd(p, msg, args[1:])
	case "addexec":
		e.cmdCommandsAddExec(p, msg, args[1:])
	case "del", "delete", "rm", "remove":
		e.cmdCommandsDel(p, msg, args[1:])
	default:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCommandsUsage))
	}
}

func (e *Engine) cmdCommandsList(p Platform, msg *Message) {
	cmds := e.commands.ListAll()
	if len(cmds) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCommandsEmpty))
		return
	}

	var sb strings.Builder
	sb.WriteString(e.i18n.Tf(MsgCommandsTitle, len(cmds)))

	for _, c := range cmds {
		// Tag
		tag := ""
		if c.Source == "agent" {
			tag = " [agent]"
		} else if c.Exec != "" {
			tag = " [shell]"
		}
		fmt.Fprintf(&sb, "/%s%s\n", c.Name, tag)

		// Description or fallback
		desc := c.Description
		if desc == "" {
			if c.Exec != "" {
				desc = "$ " + truncateStr(c.Exec, 60)
			} else {
				desc = truncateStr(c.Prompt, 60)
			}
		}
		fmt.Fprintf(&sb, "  %s\n\n", desc)
	}

	sb.WriteString(e.i18n.T(MsgCommandsHint))
	e.reply(p, msg.ReplyCtx, sb.String())
}

func (e *Engine) cmdCommandsAdd(p Platform, msg *Message, args []string) {
	// /commands add <name> <prompt...>
	if len(args) < 2 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCommandsAddUsage))
		return
	}

	name := strings.ToLower(args[0])
	prompt := strings.Join(args[1:], " ")

	if _, exists := e.commands.Resolve(name); exists {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandsAddExists), name, name))
		return
	}

	e.commands.Add(name, "", prompt, "", "", "config")

	if e.commandSaveAddFunc != nil {
		if err := e.commandSaveAddFunc(name, "", prompt, "", ""); err != nil {
			slog.Error("failed to persist command", "error", err)
		}
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandsAdded), name, truncateStr(prompt, 80)))
}

func (e *Engine) cmdCommandsAddExec(p Platform, msg *Message, args []string) {
	if !e.isAdmin(msg.UserID) {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgAdminRequired), "/commands addexec"))
		return
	}
	// /commands addexec <name> <shell command...>
	// /commands addexec --work-dir <dir> <name> <shell command...>
	if len(args) < 2 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCommandsAddExecUsage))
		return
	}

	// Parse --work-dir flag
	workDir := ""
	i := 0
	if args[0] == "--work-dir" && len(args) >= 3 {
		workDir = args[1]
		i = 2
	}

	if i >= len(args) {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCommandsAddExecUsage))
		return
	}

	name := strings.ToLower(args[i])
	execCmd := ""
	if i+1 < len(args) {
		execCmd = strings.Join(args[i+1:], " ")
	}

	if execCmd == "" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCommandsAddExecUsage))
		return
	}

	if _, exists := e.commands.Resolve(name); exists {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandsAddExists), name, name))
		return
	}

	e.commands.Add(name, "", "", execCmd, workDir, "config")

	if e.commandSaveAddFunc != nil {
		if err := e.commandSaveAddFunc(name, "", "", execCmd, workDir); err != nil {
			slog.Error("failed to persist command", "error", err)
		}
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandsExecAdded), name, truncateStr(execCmd, 80)))
}

func (e *Engine) cmdCommandsDel(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgCommandsDelUsage))
		return
	}
	name := strings.ToLower(args[0])

	if !e.commands.Remove(name) {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandsNotFound), name))
		return
	}

	if e.commandSaveDelFunc != nil {
		if err := e.commandSaveDelFunc(name); err != nil {
			slog.Error("failed to persist command removal", "error", err)
		}
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgCommandsDeleted), name))
}

// ──────────────────────────────────────────────────────────────
// Skill discovery & execution
// ──────────────────────────────────────────────────────────────

func (e *Engine) executeSkill(p Platform, msg *Message, skill *Skill, args []string) {
	prompt := BuildSkillInvocationPrompt(skill, args)
	_, _, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	// Resolve workspace-aware agent in multi-workspace mode. Without this the
	// skill always runs against the global e.agent (with the project-level
	// work_dir), bypassing any per-channel binding written by /workspace bind.
	agent, sessions, interactiveKey, workspaceDir, err := e.commandContextWithWorkspace(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}

	session := sessions.GetOrCreateActive(interactiveKey)
	if !session.TryLock() {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPreviousProcessing))
		return
	}

	slog.Info("executing skill",
		"skill", skill.Name,
		"source", skill.Source,
		"user", msg.UserName,
		"workspace", workspaceDir,
	)

	msg.Content = prompt
	done := e.updates().retainWork()
	go func() {
		defer done()
		e.processInteractiveMessageWith(p, msg, session, agent, sessions, interactiveKey, workspaceDir, msg.SessionKey)
	}()
}

func (e *Engine) cmdSkills(p Platform, msg *Message) {
	if !supportsCards(p) {
		skills := e.skills.ListAll()
		if len(skills) == 0 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSkillsEmpty))
			return
		}

		var sb strings.Builder
		sb.WriteString(e.i18n.Tf(MsgSkillsTitle, e.agent.Name(), len(skills)))

		for _, s := range skills {
			fmt.Fprintf(&sb, "  /%s — %s\n", s.Name, s.Description)
		}

		sb.WriteString("\n" + e.i18n.T(MsgSkillsHint))
		e.reply(p, msg.ReplyCtx, sb.String())
		return
	}

	e.replyWithCard(p, msg.ReplyCtx, e.renderSkillsCard())
}

// ── /config command ──────────────────────────────────────────

// configItem describes a configurable runtime parameter.
type configItem struct {
	key     string
	desc    string // en description
	descZh  string // zh description
	getFunc func() string
	setFunc func(string) error
}

func (ci configItem) description(isZh bool) string {
	if isZh && ci.descZh != "" {
		return ci.descZh
	}
	return ci.desc
}

func (e *Engine) configItems() []configItem {
	return []configItem{
		{
			key:    "mode",
			desc:   "Display mode: full, compact, quiet",
			descZh: "显示模式: full, compact, quiet",
			getFunc: func() string {
				display, _ := e.displayRuntimeSnapshot()
				if display.Mode == "" {
					return "full"
				}
				return display.Mode
			},
			setFunc: func(v string) error {
				switch v {
				case "full", "compact", "quiet":
				default:
					return fmt.Errorf("must be full, compact, or quiet")
				}
				display := e.updateDisplayConfig(func(cfg *DisplayCfg) {
					cfg.Mode = v
					cfg.ThinkingMessages = v == "full"
					cfg.ToolMessages = v == "full"
				})
				if e.displaySaveFunc != nil {
					tm := display.ThinkingMessages
					tool := display.ToolMessages
					return e.displaySaveFunc(&v, &tm, nil, nil, &tool)
				}
				return nil
			},
		},
		{
			key:    "thinking_messages",
			desc:   "Whether thinking messages are shown (true/false)",
			descZh: "是否显示思考消息 (true/false)",
			getFunc: func() string {
				display, _ := e.displayRuntimeSnapshot()
				return fmt.Sprintf("%t", display.ThinkingMessages)
			},
			setFunc: func(v string) error {
				b, err := strconv.ParseBool(v)
				if err != nil {
					return fmt.Errorf("invalid boolean: %s", v)
				}
				e.updateDisplayConfig(func(cfg *DisplayCfg) {
					cfg.ThinkingMessages = b
				})
				if e.displaySaveFunc != nil {
					return e.displaySaveFunc(nil, &b, nil, nil, nil)
				}
				return nil
			},
		},
		{
			key:    "thinking_max_len",
			desc:   "Max chars for thinking messages (0=no truncation)",
			descZh: "思考消息最大长度 (0=不截断)",
			getFunc: func() string {
				display, _ := e.displayRuntimeSnapshot()
				return fmt.Sprintf("%d", display.ThinkingMaxLen)
			},
			setFunc: func(v string) error {
				n, err := strconv.Atoi(v)
				if err != nil {
					return fmt.Errorf("invalid integer: %s", v)
				}
				if n < 0 {
					return fmt.Errorf("value must be >= 0")
				}
				e.updateDisplayConfig(func(cfg *DisplayCfg) {
					cfg.ThinkingMaxLen = n
				})
				if e.displaySaveFunc != nil {
					return e.displaySaveFunc(nil, nil, &n, nil, nil)
				}
				return nil
			},
		},
		{
			key:    "tool_messages",
			desc:   "Whether tool progress messages are shown (true/false)",
			descZh: "是否显示工具进度消息 (true/false)",
			getFunc: func() string {
				display, _ := e.displayRuntimeSnapshot()
				return fmt.Sprintf("%t", display.ToolMessages)
			},
			setFunc: func(v string) error {
				b, err := strconv.ParseBool(v)
				if err != nil {
					return fmt.Errorf("invalid boolean: %s", v)
				}
				e.updateDisplayConfig(func(cfg *DisplayCfg) {
					cfg.ToolMessages = b
				})
				if e.displaySaveFunc != nil {
					return e.displaySaveFunc(nil, nil, nil, nil, &b)
				}
				return nil
			},
		},
		{
			key:    "tool_max_len",
			desc:   "Max chars for tool use messages (0=no truncation)",
			descZh: "工具消息最大长度 (0=不截断)",
			getFunc: func() string {
				display, _ := e.displayRuntimeSnapshot()
				return fmt.Sprintf("%d", display.ToolMaxLen)
			},
			setFunc: func(v string) error {
				n, err := strconv.Atoi(v)
				if err != nil {
					return fmt.Errorf("invalid integer: %s", v)
				}
				if n < 0 {
					return fmt.Errorf("value must be >= 0")
				}
				e.updateDisplayConfig(func(cfg *DisplayCfg) {
					cfg.ToolMaxLen = n
				})
				if e.displaySaveFunc != nil {
					return e.displaySaveFunc(nil, nil, nil, &n, nil)
				}
				return nil
			},
		},
	}
}

func (e *Engine) cmdConfig(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		if !supportsCards(p) {
			items := e.configItems()
			isZh := e.i18n.IsZhLike()
			var sb strings.Builder
			sb.WriteString(e.i18n.T(MsgConfigTitle))
			for _, item := range items {
				fmt.Fprintf(&sb, "`%s` = `%s`\n  %s\n\n", item.key, item.getFunc(), item.description(isZh))
			}
			sb.WriteString(e.i18n.T(MsgConfigHint))
			e.reply(p, msg.ReplyCtx, sb.String())
			return
		}

		e.replyWithCard(p, msg.ReplyCtx, e.renderConfigCard())
		return
	}

	items := e.configItems()
	isZh := e.i18n.IsZhLike()
	sub := matchSubCommand(strings.ToLower(args[0]), []string{"get", "set", "reload"})

	switch sub {
	case "reload":
		e.cmdConfigReload(p, msg)
		return
	case "get":
		if len(args) < 2 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgConfigGetUsage))
			return
		}
		key := strings.ToLower(args[1])
		for _, item := range items {
			if item.key == key {
				e.reply(p, msg.ReplyCtx, fmt.Sprintf("`%s` = `%s`\n  %s", key, item.getFunc(), item.description(isZh)))
				return
			}
		}
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgConfigKeyNotFound, key))

	case "set":
		if len(args) < 3 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgConfigSetUsage))
			return
		}
		key := strings.ToLower(args[1])
		value := args[2]
		for _, item := range items {
			if item.key == key {
				if err := item.setFunc(value); err != nil {
					e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
					return
				}
				e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgConfigUpdated, key, item.getFunc()))
				return
			}
		}
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgConfigKeyNotFound, key))

	default:
		key := strings.ToLower(sub)
		for _, item := range items {
			if item.key == key {
				if len(args) >= 2 {
					if err := item.setFunc(args[1]); err != nil {
						e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
						return
					}
					e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgConfigUpdated, key, item.getFunc()))
				} else {
					e.reply(p, msg.ReplyCtx, fmt.Sprintf("`%s` = `%s`\n  %s", key, item.getFunc(), item.description(isZh)))
				}
				return
			}
		}
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgConfigKeyNotFound, key))
	}
}

// ── /whoami command ─────────────────────────────────────────

func (e *Engine) cmdWhoami(p Platform, msg *Message) {
	if supportsCards(p) {
		e.replyWithCard(p, msg.ReplyCtx, e.renderWhoamiCard(msg))
		return
	}
	e.reply(p, msg.ReplyCtx, e.formatWhoamiText(msg))
}

func (e *Engine) formatWhoamiText(msg *Message) string {
	var sb strings.Builder
	sb.WriteString(e.i18n.T(MsgWhoamiTitle))
	sb.WriteString("\n")

	if msg.UserID != "" {
		fmt.Fprintf(&sb, "User ID: `%s`\n", msg.UserID)
	} else {
		sb.WriteString("User ID: (unknown)\n")
	}
	if msg.UserName != "" {
		fmt.Fprintf(&sb, "Name: %s\n", msg.UserName)
	}
	if msg.Platform != "" {
		fmt.Fprintf(&sb, "Platform: %s\n", msg.Platform)
	}

	chatID := effectiveChannelID(msg)
	if chatID != "" {
		fmt.Fprintf(&sb, "Chat ID: `%s`\n", chatID)
	}
	fmt.Fprintf(&sb, "Session Key: `%s`\n", msg.SessionKey)

	sb.WriteString("\n")
	sb.WriteString(e.i18n.T(MsgWhoamiUsage))
	return sb.String()
}

func (e *Engine) renderWhoamiCard(msg *Message) *Card {
	userID := msg.UserID
	if userID == "" {
		userID = "(unknown)"
	}

	var body strings.Builder
	fmt.Fprintf(&body, "**User ID:**  `%s`\n", userID)
	if msg.UserName != "" {
		fmt.Fprintf(&body, "**%s:**  %s\n", e.i18n.T(MsgWhoamiName), msg.UserName)
	}
	if msg.Platform != "" {
		fmt.Fprintf(&body, "**%s:**  %s\n", e.i18n.T(MsgWhoamiPlatform), msg.Platform)
	}
	chatID := effectiveChannelID(msg)
	if chatID != "" {
		fmt.Fprintf(&body, "**Chat ID:**  `%s`\n", chatID)
	}
	fmt.Fprintf(&body, "**Session Key:**  `%s`\n", msg.SessionKey)

	return NewCard().
		Title(e.i18n.T(MsgWhoamiCardTitle), "blue").
		Markdown(body.String()).
		Divider().
		Note(e.i18n.T(MsgWhoamiUsage)).
		Buttons(e.cardBackButton()).
		Build()
}

// ── /doctor command ─────────────────────────────────────────

func (e *Engine) cmdDoctor(p Platform, msg *Message) {
	results := RunDoctorChecks(e.ctx, e.agent, e.platforms, DoctorCheckOptions{DataDir: e.dataDir})
	results = append(results, e.platformToolDoctorChecks(e.ctx, p)...)
	report := FormatDoctorResults(results, e.i18n)
	e.reply(p, msg.ReplyCtx, report)
}

func (e *Engine) cmdUpgrade(p Platform, msg *Message, args []string) {
	configured := e.updateChannel.Effective()
	channel := configured
	selected := false
	directID := ""
	if len(args) > 0 {
		if value, ok := updatechannel.Parse(args[0]); ok && strings.TrimSpace(args[0]) != "" {
			channel = value
			selected = true
			args = args[1:]
		}
	}
	if len(args) > 0 {
		token := ""
		if len(args) > 1 {
			token = args[1]
		}
		switch args[0] {
		case "direct":
			// Only the recipient's private reminder can authorize a one-click install.
			if !msg.IsCardAction || !msg.IsDirect || !selected || channel != configured || len(args) != 2 {
				newUpdateView(e, p, msg).show(e.updateStateCard("expired", "", "", time.Time{}, "", false), false)
				return
			}
			directID = args[1]
		case "confirm":
			if selected {
				e.cmdUpgradeConfirmForChannel(p, msg, token, channel)
			} else {
				e.cmdUpgradeConfirm(p, msg, token)
			}
			return
		case "cancel":
			e.cancelUpdate(p, msg, token)
			return
		case "status":
			e.showUpdateStatus(p, msg, token)
			return
		case "check":
		default:
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgUpgradeChannelUsage))
			return
		}
	}
	e.checkUpdate(p, msg, channel, directID)
}

func (e *Engine) checkUpdate(p Platform, msg *Message, channel updatechannel.Channel, directID string) {
	view := newUpdateView(e, p, msg)
	if CurrentVersion == "" || CurrentVersion == "dev" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgUpgradeDevBuild))
		return
	}
	c := e.updates()
	c.mu.Lock()
	active := c.operation
	c.mu.Unlock()
	if active != nil {
		e.showUpdateStatus(p, msg, "")
		return
	}
	service, err := e.currentUpdateService(channel)
	if err != nil {
		view.show(e.updateStateCard("failed", "", e.i18n.T(MsgUpdateSafeFailure), time.Time{}, "", false), false)
		return
	}
	ctx, checkToken, finishCheck, err := e.beginUpdateCheck(msg)
	if err != nil {
		if !errors.Is(err, errUpdateCheckInProgress) {
			slog.Warn("update check unavailable", "error", err)
		}
		return
	}
	defer finishCheck()
	var directTag string
	if directID != "" {
		directTag = e.updateIntents.takeDirectCard(platformToolBindingKey(p), msg.UserID, channel, directID)
		if directTag == "" {
			view.show(e.updateStateCard("expired", "", "", time.Time{}, "", false), false)
			return
		}
	}
	view.show(e.updateStateCard("checking", "", "", time.Time{}, checkToken, true), true)
	plan, err := service.Prepare(ctx)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			view.show(e.updateStateCard("cancelled", "", "", time.Time{}, "", false), false)
		} else {
			view.show(e.updateStateCard("failed", "", e.i18n.T(MsgUpdateSafeFailure), time.Time{}, "", false), false)
		}
		return
	}
	if !plan.Available {
		view.show(NewCard().Title(e.i18n.Tf(MsgUpgradeUpToDateChannel, channel, CurrentVersion), "green").Build(), false)
		return
	}
	token, err := e.rememberUpdatePlan(msg.SessionKey, msg.UserID, plan)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
		return
	}
	e.updateServiceMu.Lock()
	pending := e.updatePlans[token]
	pending.View = view
	e.updatePlans[token] = pending
	e.updateServiceMu.Unlock()
	// A newer release may have appeared since delivery. Never extend the
	// click to a different release: show the normal review in that case.
	if directTag != "" && plan.Release.TagName == directTag && plan.Release.Channel == string(channel) {
		e.installPreparedUpdate(p, msg, token, plan, service, view)
		return
	}
	if err := view.render(e.updateReviewCard(plan, token), false); err != nil {
		slog.Warn("update review presentation failed", "error", err)
		e.clearUpdatePlan(msg.SessionKey, msg.UserID, token)
		return
	}
	e.updateIntents.recordAsk(msg.SessionKey)
}

func (e *Engine) cmdUpgradeConfirm(p Platform, msg *Message, token string) {
	e.cmdUpgradeConfirmForChannel(p, msg, token, "")
}
func (e *Engine) cmdUpgradeConfirmForChannel(p Platform, msg *Message, token string, expectedChannel updatechannel.Channel) {
	if CurrentVersion == "" || CurrentVersion == "dev" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgUpgradeDevBuild))
		return
	}
	if token == "" {
		e.updateServiceMu.Lock()
		token = e.uniqueUpdateTokenLocked(msg.SessionKey, msg.UserID)
		e.updateServiceMu.Unlock()
	}
	plan, ok := e.pendingUpdatePlan(msg.SessionKey, msg.UserID, token)
	if !ok {
		e.showUpdateStatus(p, msg, token)
		return
	}
	channel := updatechannel.Channel(plan.Release.Channel).Effective()
	if expectedChannel != "" && channel != expectedChannel.Effective() {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgUpgradePlanChannelMismatch, channel, expectedChannel, expectedChannel))
		return
	}
	service, err := e.currentUpdateService(channel)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
		return
	}
	e.updateServiceMu.Lock()
	view := e.updatePlans[token].View
	e.updateServiceMu.Unlock()
	e.installPreparedUpdate(p, msg, token, plan, service, view)
}

func (e *Engine) cmdConfigReload(p Platform, msg *Message) {
	if e.configReloadFunc == nil {
		e.reply(p, msg.ReplyCtx, "❌ Config reload not available")
		return
	}
	result, err := e.configReloadFunc()
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
		return
	}
	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgConfigReloaded),
		result.DisplayUpdated, result.ProvidersUpdated, result.CommandsUpdated, result.ChatModelsUpdated))
}

func (e *Engine) cmdRestart(p Platform, msg *Message) {
	if e.queueServiceRestart(RestartRequest{SessionKey: msg.SessionKey, Platform: p.Name()}) {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgRestarting))
	} else {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgUpdateBusyState))
	}
}

func (e *Engine) cmdAlias(p Platform, msg *Message, args []string) {
	if len(args) == 0 {
		if !supportsCards(p) {
			e.cmdAliasList(p, msg)
			return
		}
		e.replyWithCard(p, msg.ReplyCtx, e.renderAliasCard())
		return
	}

	sub := matchSubCommand(strings.ToLower(args[0]), []string{"list", "add", "del", "delete", "remove"})
	switch sub {
	case "list":
		e.cmdAliasList(p, msg)
	case "add":
		e.cmdAliasAdd(p, msg, args[1:])
	case "del", "delete", "remove":
		e.cmdAliasDel(p, msg, args[1:])
	default:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgAliasUsage))
	}
}

func (e *Engine) cmdAliasList(p Platform, msg *Message) {
	e.aliasMu.RLock()
	defer e.aliasMu.RUnlock()

	if len(e.aliases) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgAliasEmpty))
		return
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, e.i18n.T(MsgAliasListHeader), len(e.aliases))
	sb.WriteString("\n")

	names := make([]string, 0, len(e.aliases))
	for n := range e.aliases {
		names = append(names, n)
	}
	sort.Strings(names)

	for _, n := range names {
		fmt.Fprintf(&sb, "  %s → %s\n", n, e.aliases[n])
	}
	e.reply(p, msg.ReplyCtx, strings.TrimRight(sb.String(), "\n"))
}

func (e *Engine) cmdAliasAdd(p Platform, msg *Message, args []string) {
	if len(args) < 2 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgAliasUsage))
		return
	}
	name := args[0]
	command := strings.Join(args[1:], " ")
	if !strings.HasPrefix(command, "/") {
		command = "/" + command
	}

	e.aliasMu.Lock()
	e.aliases[name] = command
	e.aliasMu.Unlock()

	if e.aliasSaveAddFunc != nil {
		if err := e.aliasSaveAddFunc(name, command); err != nil {
			slog.Error("alias: save failed", "error", err)
		}
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgAliasAdded), name, command))
}

func (e *Engine) cmdAliasDel(p Platform, msg *Message, args []string) {
	if len(args) < 1 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgAliasUsage))
		return
	}
	name := args[0]

	e.aliasMu.Lock()
	_, exists := e.aliases[name]
	if exists {
		delete(e.aliases, name)
	}
	e.aliasMu.Unlock()

	if !exists {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgAliasNotFound), name))
		return
	}

	if e.aliasSaveDelFunc != nil {
		if err := e.aliasSaveDelFunc(name); err != nil {
			slog.Error("alias: save failed", "error", err)
		}
	}

	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgAliasDeleted), name))
}

func (e *Engine) cmdDelete(p Platform, msg *Message, args []string) {
	agent, sessions, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}
	deleter, ok := agent.(SessionDeleter)
	if !ok {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgDeleteNotSupported))
		return
	}

	if len(args) == 0 {
		if supportsCards(p) {
			_ = e.getOrCreateDeleteModeState(msg.SessionKey, p, msg.ReplyCtx)
			e.replyWithCard(p, msg.ReplyCtx, e.renderDeleteModeCard(msg.SessionKey))
			return
		}
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgDeleteUsage))
		return
	}
	if len(args) > 1 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgDeleteUsage))
		return
	}

	agentSessions, err := agent.ListSessions(e.ctx)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
		return
	}
	agentSessions = e.applySessionFilter(agentSessions, sessions)

	prefix := strings.TrimSpace(args[0])
	if isExplicitDeleteBatchArg(prefix) {
		indices, err := parseDeleteBatchIndices(prefix, len(agentSessions))
		if err != nil {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgDeleteUsage))
			return
		}
		e.cmdDeleteBatch(p, msg, deleter, agentSessions, indices)
		return
	}
	var matched *AgentSessionInfo

	if idx, err := strconv.Atoi(prefix); err == nil && idx >= 1 && idx <= len(agentSessions) {
		matched = &agentSessions[idx-1]
	} else {
		for i := range agentSessions {
			if strings.HasPrefix(agentSessions[i].ID, prefix) {
				matched = &agentSessions[i]
				break
			}
		}
	}

	if matched == nil {
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgSwitchNoMatch), prefix))
		return
	}

	e.deleteSingleSession(p, msg, deleter, matched)
}

func isExplicitDeleteBatchArg(arg string) bool {
	if strings.Contains(arg, ",") {
		return true
	}
	if !strings.Contains(arg, "-") {
		return false
	}
	for _, r := range arg {
		if (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func parseDeleteBatchIndices(spec string, max int) ([]int, error) {
	parts := strings.Split(spec, ",")
	if len(parts) == 0 {
		return nil, fmt.Errorf("empty batch spec")
	}
	seen := make(map[int]struct{}, len(parts))
	indices := make([]int, 0, len(parts))

	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("empty batch item")
		}

		if strings.Contains(part, "-") {
			bounds := strings.Split(part, "-")
			if len(bounds) != 2 || bounds[0] == "" || bounds[1] == "" {
				return nil, fmt.Errorf("invalid range %q", part)
			}
			start, err := strconv.Atoi(bounds[0])
			if err != nil {
				return nil, err
			}
			end, err := strconv.Atoi(bounds[1])
			if err != nil {
				return nil, err
			}
			if start < 1 || end < 1 || start > end || end > max {
				return nil, fmt.Errorf("range %q out of bounds", part)
			}
			for idx := start; idx <= end; idx++ {
				if _, ok := seen[idx]; ok {
					continue
				}
				seen[idx] = struct{}{}
				indices = append(indices, idx)
			}
			continue
		}

		idx, err := strconv.Atoi(part)
		if err != nil {
			return nil, err
		}
		if idx < 1 || idx > max {
			return nil, fmt.Errorf("index %d out of bounds", idx)
		}
		if _, ok := seen[idx]; ok {
			continue
		}
		seen[idx] = struct{}{}
		indices = append(indices, idx)
	}

	return indices, nil
}

func (e *Engine) cmdDeleteBatch(p Platform, msg *Message, deleter SessionDeleter, sessions []AgentSessionInfo, indices []int) {
	lines := make([]string, 0, len(indices))
	for _, idx := range indices {
		matched := &sessions[idx-1]
		if line := e.deleteSingleSessionReply(msg, deleter, matched); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgDeleteUsage))
		return
	}
	e.reply(p, msg.ReplyCtx, strings.Join(lines, "\n"))
}

func (e *Engine) deleteSingleSession(p Platform, msg *Message, deleter SessionDeleter, matched *AgentSessionInfo) {
	e.reply(p, msg.ReplyCtx, e.deleteSingleSessionReply(msg, deleter, matched))
}

func (e *Engine) deleteSingleSessionReply(msg *Message, deleter SessionDeleter, matched *AgentSessionInfo) string {
	if matched == nil {
		return ""
	}

	// Prevent deleting the currently active session
	_, sessions := e.sessionContextForKey(msg.SessionKey)
	activeSession := sessions.GetOrCreateActive(msg.SessionKey)
	if activeSession.GetAgentSessionID() == matched.ID {
		return e.i18n.T(MsgDeleteActiveDenied)
	}

	displayName := e.deleteSessionDisplayName(sessions, matched)

	if err := deleter.DeleteSession(e.ctx, matched.ID); err != nil {
		return e.i18n.Tf(MsgFailedToDeleteSession, displayName, err)
	}

	// Keep local session snapshot aligned with agent-side deletion.
	sessions.DeleteByAgentSessionID(matched.ID)
	sessions.SetSessionName(matched.ID, "")
	return fmt.Sprintf(e.i18n.T(MsgDeleteSuccess), displayName)
}

func (e *Engine) deleteSessionDisplayName(sessions *SessionManager, matched *AgentSessionInfo) string {
	displayName := sessions.GetSessionName(matched.ID)
	if displayName == "" {
		displayName = matched.Summary
	}
	if displayName == "" {
		shortID := matched.ID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		displayName = shortID
	}
	return displayName
}

// toolCodeLang picks the code block language hint for tool display.
func toolCodeLang(toolName, input string) string {
	switch toolName {
	case "shell", "run_shell_command", "Bash":
		return "bash"
	case "write_file", "WriteFile", "replace", "ReplaceInFile":
		if strings.Contains(input, "\n- ") || strings.Contains(input, "\n+ ") {
			return "diff"
		}
	}
	// Fallback: detect diff-like content
	if strings.Contains(input, "\n- ") && strings.Contains(input, "\n+ ") {
		return "diff"
	}
	return ""
}

func (e *Engine) formatToolResultEventFallback(toolName, result, status string, exitCode *int, success *bool) string {
	statusLabel := e.i18n.T(MsgToolResultFmtStatus)
	exitLabel := e.i18n.T(MsgToolResultFmtExit)
	noOutput := e.i18n.T(MsgToolResultFmtNoOutput)
	dot := "⚪"
	if success != nil {
		if *success {
			dot = "🟢"
		} else {
			dot = "🔴"
		}
	}
	var lines []string
	first := "🧾"
	if strings.TrimSpace(toolName) != "" {
		first += " " + strings.TrimSpace(toolName)
	}
	lines = append(lines, first)
	if strings.TrimSpace(status) != "" || success != nil {
		s := strings.TrimSpace(status)
		if s == "" {
			if success != nil && *success {
				s = e.i18n.T(MsgToolResultFmtOk)
			} else if success != nil && !*success {
				s = e.i18n.T(MsgToolResultFmtFailed)
			}
		}
		lines = append(lines, fmt.Sprintf("%s %s: %s", dot, statusLabel, s))
	}
	if exitCode != nil {
		lines = append(lines, fmt.Sprintf("🔢 %s: %d", exitLabel, *exitCode))
	}
	if strings.TrimSpace(result) != "" {
		lines = append(lines, "```text\n"+strings.TrimSpace(result)+"\n```")
	} else {
		lines = append(lines, "_"+noOutput+"_")
	}
	return strings.Join(lines, "\n")
}

// truncateIf truncates s to maxLen runes. 0 means no truncation.
func truncateIf(s string, maxLen int) string {
	if maxLen <= 0 {
		return s
	}
	if utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	return string([]rune(s)[:maxLen]) + "..."
}

func splitMessage(text string, maxLen int) []string {
	runes := []rune(text)
	if len(runes) <= maxLen {
		return []string{text}
	}
	var chunks []string

	for len(runes) > 0 {
		if len(runes) <= maxLen {
			chunks = append(chunks, string(runes))
			break
		}

		end := maxLen

		// Try to split at newline boundary within the rune window.
		// Convert the candidate chunk back to a string for newline search.
		candidate := string(runes[:end])
		if idx := strings.LastIndex(candidate, "\n"); idx > 0 {
			// idx is a byte offset within candidate; convert to rune offset.
			runeIdx := utf8.RuneCountInString(candidate[:idx])
			if runeIdx >= end/2 {
				end = runeIdx + 1
			}
		}

		chunks = append(chunks, string(runes[:end]))
		runes = runes[end:]
	}
	return chunks
}

// sendTTSReply synthesizes fullResponse text and sends audio to the platform.
// Called asynchronously after EventResult; text reply is always sent first.
func (e *Engine) sendTTSReply(p Platform, replyCtx any, text string) {
	slog.Debug("tts: sendTTSReply called", "platform", p.Name(), "text_len", len(text))
	if err := e.synthesizeAndSendTTS(p, replyCtx, text); err != nil {
		slog.Error("tts: voice reply failed", "platform", p.Name(), "error", err)
	}
}

func (e *Engine) synthesizeAndSendTTS(p Platform, replyCtx any, text string) error {
	if e.tts == nil || !e.tts.Enabled {
		return fmt.Errorf("tts is not configured")
	}
	if e.tts.TTS == nil {
		return fmt.Errorf("tts provider is not configured")
	}
	if e.tts.MaxTextLen > 0 && utf8.RuneCountInString(text) > e.tts.MaxTextLen {
		return fmt.Errorf("text exceeds max_text_len (%d > %d)", utf8.RuneCountInString(text), e.tts.MaxTextLen)
	}
	as, ok := p.(AudioSender)
	if !ok {
		return fmt.Errorf("platform %s does not support audio sending", p.Name())
	}
	slog.Info("tts: starting synthesis", "voice", e.tts.Voice, "speed", e.tts.Speed, "text_len", len(text))
	opts := TTSSynthesisOpts{
		Voice:        e.tts.Voice,
		LanguageType: e.tts.LanguageType,
		Speed:        e.tts.Speed,
	}
	audioData, format, err := e.tts.TTS.Synthesize(e.ctx, StripMarkdown(text), opts)
	if err != nil {
		return fmt.Errorf("synthesize: %w", err)
	}
	slog.Info("tts: synthesis successful", "format", format, "audio_size", len(audioData))
	if err := as.SendAudio(e.ctx, replyCtx, audioData, format); err != nil {
		return fmt.Errorf("send audio: %w", err)
	}
	slog.Info("tts: audio sent successfully", "platform", p.Name())
	return nil
}

// ──────────────────────────────────────────────────────────────
// Bot-to-bot relay
// ──────────────────────────────────────────────────────────────

type platformNameOnly struct {
	name string
}

func (p platformNameOnly) Name() string                           { return p.name }
func (platformNameOnly) Start(MessageHandler) error               { return nil }
func (platformNameOnly) Reply(context.Context, any, string) error { return nil }
func (platformNameOnly) Send(context.Context, any, string) error  { return nil }
func (platformNameOnly) Stop() error                              { return nil }

func relayConversationKey(fromProject, platformName, chatID string) string {
	return "relay:" + fromProject + ":" + workspaceChannelKey(platformName, chatID)
}

func (e *Engine) platformForName(name string) Platform {
	for _, p := range e.platforms {
		if strings.EqualFold(p.Name(), name) {
			return p
		}
	}
	return platformNameOnly{name: name}
}

func (e *Engine) relayContextForSourceSessionKey(fromProject, sourceSessionKey string) (Agent, *SessionManager, string, error) {
	platformName, chatID, err := parseSessionKeyParts(sourceSessionKey)
	if err != nil {
		return nil, nil, "", fmt.Errorf("invalid source session key: %w", err)
	}

	relaySessionKey := relayConversationKey(fromProject, platformName, chatID)
	if !e.multiWorkspace || e.workspaceBindings == nil {
		return e.agent, e.sessions, relaySessionKey, nil
	}

	channelKey := workspaceChannelKey(platformName, chatID)
	workspace, _, err := e.resolveWorkspace(e.platformForName(platformName), chatID)
	if err != nil {
		return nil, nil, "", fmt.Errorf("resolve relay workspace: %w", err)
	}
	if workspace == "" {
		if b, _, usable := e.lookupEffectiveWorkspaceBinding(channelKey); b != nil && !usable {
			return nil, nil, "", fmt.Errorf("workspace binding unavailable for source channel %q", channelKey)
		}
		return nil, nil, "", fmt.Errorf("no workspace binding for source channel %q", channelKey)
	}

	agent, sessions, err := e.getOrCreateWorkspaceAgent(workspace)
	if err != nil {
		return nil, nil, "", fmt.Errorf("get relay workspace agent: %w", err)
	}
	if ws := e.workspacePool.Get(workspace); ws != nil {
		ws.Touch()
	}
	return agent, sessions, relaySessionKey, nil
}

// HandleRelay processes a relay message synchronously: starts or resumes a
// dedicated relay session, sends the message to the agent, and blocks until
// the complete response is collected (or the relay context times out).
func (e *Engine) HandleRelay(ctx context.Context, fromProject, sourceSessionKey, message string) (string, error) {
	finishWork, workErr := e.beginUpdateWork()
	if workErr != nil {
		return "", workErr
	}
	defer finishWork()
	agent, sessions, relaySessionKey, err := e.relayContextForSourceSessionKey(fromProject, sourceSessionKey)
	if err != nil {
		return "", err
	}
	session := sessions.GetOrCreateActive(relaySessionKey)

	relayToolSpec := e.resolvePlatformTools(e.uniquePlatformForSessionKey(sourceSessionKey))
	var relayEnvVars []string
	if _, ok := agent.(SessionEnvInjector); ok {
		envVars := []string{
			"CC_PROJECT=" + e.name,
			"CC_SESSION_KEY=" + sourceSessionKey,
			"CC_AGENT_TYPE=" + agent.Name(),
			"CC_PLATFORM_TYPES=" + strings.Join(e.platformNames(), ","),
		}
		if e.dataDir != "" {
			envVars = append(envVars, "CC_DATA_DIR="+e.dataDir)
		}
		exeDir := ""
		if exePath, err := os.Executable(); err == nil {
			exeDir = filepath.Dir(exePath)
		}
		if mergedPath := mergeSessionPath(exeDir, relayToolSpec.PathDirs, os.Getenv("PATH")); mergedPath != "" {
			envVars = append(envVars, "PATH="+mergedPath)
		}
		if len(relayToolSpec.Env) > 0 {
			envVars = append(envVars, relayToolSpec.Env...)
		}
		relayEnvVars = envVars
	}

	// Use the engine context (not the relay timeout context) so that the
	// agent process is not killed when the relay deadline fires. The relay
	// timeout only controls how long we *wait* for the response.
	startSessionID := session.GetAgentSessionID()
	createdFresh := startSessionID == ""
	startRelaySession := func(id string) (AgentSession, error) {
		e.sessionStartMu.Lock()
		defer e.sessionStartMu.Unlock()
		if inj, ok := agent.(SessionEnvInjector); ok {
			inj.SetSessionEnv(relayEnvVars)
		}
		return agent.StartSession(e.ctx, id)
	}
	agentSession, err := startRelaySession(startSessionID)
	if err != nil {
		// Resume failed — fall back to a fresh session so the relay is not
		// permanently broken by a corrupted/stale session ID.
		if session.GetAgentSessionID() != "" && !errors.Is(err, ErrAuthenticationRequired) {
			slog.Warn("relay: session resume failed, trying fresh session",
				"relay_key", relaySessionKey, "error", err)
			session.SetAgentSessionID("", agent.Name())
			sessions.Save()
			agentSession, err = startRelaySession("")
			if err == nil {
				createdFresh = true
			}
		}
		if err != nil {
			return "", fmt.Errorf("start relay session: %w", err)
		}
	}
	if createdFresh {
		e.initializeFreshSessionTitle(agentSession, message)
	}
	saveRelaySessionID := func(id string, force bool) error {
		if id == "" {
			return nil
		}
		changed := false
		if force {
			session.SetAgentSessionID(id, agent.Name())
			changed = true
		} else {
			changed = session.CompareAndSetAgentSessionID(id, agent.Name())
		}
		if !changed {
			return nil
		}
		pendingName := session.GetName()
		if pendingName != "" && pendingName != "session" && pendingName != "default" {
			sessions.SetSessionName(id, pendingName)
		}
		return sessions.SaveWithError()
	}

	_ = saveRelaySessionID(agentSession.CurrentSessionID(), false) // SaveWithError logs persistence failures; ordinary turns remain best effort.

	overrides := agentTurnOverrides{serviceTier: sessions.ServiceTier(session), restoreDefaults: session.TurnDefaultsRequired()}
	if err := e.sendAgentTurnWithOverrides(agent, agentSession, message, nil, nil, overrides); err != nil {
		closeRelayAgentSession(agentSession, relaySessionKey)
		return "", fmt.Errorf("send relay message: %w", err)
	}

	var textParts []string
	for event := range agentSession.Events() {
		switch event.Type {
		case EventSessionRecovery:
			err := saveRelaySessionID(event.SessionID, true)
			if event.RecoveryReady != nil {
				event.RecoveryReady <- err
			}
		case EventText:
			if event.Content != "" {
				textParts = append(textParts, event.Content)
			}
			if event.SessionID != "" {
				_ = saveRelaySessionID(event.SessionID, false) // SaveWithError logs persistence failures; ordinary turns remain best effort.
			}
		case EventToolResult:
			out := strings.TrimSpace(event.Content)
			if out == "" {
				out = strings.TrimSpace(event.ToolResult)
			}
			if out != "" {
				tn := strings.TrimSpace(event.ToolName)
				if tn == "" {
					tn = "tool"
				}
				textParts = append(textParts, fmt.Sprintf(e.i18n.T(MsgToolResult), tn, out)+"\n\n")
			}
		case EventResult:
			// Use agentSession.CurrentSessionID() for the same reason as above.
			if currentID := agentSession.CurrentSessionID(); currentID != "" {
				_ = saveRelaySessionID(currentID, true) // SaveWithError logs persistence failures; ordinary turns remain best effort.
			}
			resp := event.Content
			if resp == "" && len(textParts) > 0 {
				resp = strings.Join(textParts, "")
			}
			if resp == "" {
				resp = "(empty response)"
			}
			slog.Info("relay: turn complete", "from", fromProject, "to", e.name, "response_len", len(resp))
			closeRelayAgentSession(agentSession, relaySessionKey)
			return resp, nil
		case EventError:
			closeRelayAgentSession(agentSession, relaySessionKey)
			if event.Error != nil {
				return "", event.Error
			}
			return "", fmt.Errorf("agent error (no details)")
		case EventPermissionRequest:
			// Auto-approve all permissions in relay mode
			_ = agentSession.RespondPermission(event.RequestID, PermissionResult{
				Behavior:     "allow",
				UpdatedInput: event.ToolInputRaw,
			})
		}
		if ctx.Err() != nil {
			// Relay timed out. Let the agent finish its turn in the
			// background so the session state is saved cleanly and the
			// session remains resumable for the next relay call.
			done := e.updates().retainWork()
			go func() {
				defer done()
				e.drainRelaySession(agentSession, session, sessions, agent.Name(), relaySessionKey)
			}()
			return relayPartialResponseOrError(ctx.Err(), textParts, fromProject, e.name)
		}
	}

	// Event channel closed without EventResult.
	closeRelayAgentSession(agentSession, relaySessionKey)

	if ctx.Err() != nil {
		return relayPartialResponseOrError(ctx.Err(), textParts, fromProject, e.name)
	}

	if len(textParts) > 0 {
		return strings.Join(textParts, ""), nil
	}
	return "", fmt.Errorf("relay: agent process exited without response")
}

func closeRelayAgentSession(agentSession AgentSession, relaySessionKey string) {
	if err := agentSession.Close(); err != nil {
		slog.Warn("relay: close agent session failed", "relay_key", relaySessionKey, "error", err)
	}
}

func relayPartialResponseOrError(ctxErr error, textParts []string, fromProject, toProject string) (string, error) {
	if len(textParts) == 0 {
		return "", ctxErr
	}

	resp := strings.Join(textParts, "")
	slog.Warn("relay: context done before final result; returning partial response",
		"from", fromProject,
		"to", toProject,
		"error", ctxErr,
		"response_len", len(resp),
	)
	return resp, nil
}

// drainRelaySession runs in a goroutine after a relay timeout. It lets the
// agent finish its current turn (saving the session ID for future resumption),
// auto-approves any permission requests, and then closes the session. A 10-minute
// safety timeout prevents the goroutine from leaking if the agent hangs.
func (e *Engine) drainRelaySession(agentSession AgentSession, session *Session, sessions *SessionManager, agentName, relaySessionKey string) {
	timer := time.NewTimer(10 * time.Minute)
	defer timer.Stop()

	for {
		select {
		case ev, ok := <-agentSession.Events():
			if !ok {
				// Event channel closed — session ended naturally.
				closeRelayAgentSession(agentSession, relaySessionKey)
				return
			}
			var bindingErr error
			if ev.SessionID != "" {
				session.SetAgentSessionID(ev.SessionID, agentName)
				bindingErr = sessions.SaveWithError()
			}
			switch ev.Type {
			case EventSessionRecovery:
				if ev.RecoveryReady != nil {
					ev.RecoveryReady <- bindingErr
				}
			case EventResult:
				slog.Info("relay: background drain completed (agent finished turn)",
					"relay_key", relaySessionKey)
				closeRelayAgentSession(agentSession, relaySessionKey)
				return
			case EventError:
				slog.Warn("relay: background drain got error",
					"relay_key", relaySessionKey, "error", ev.Error)
				closeRelayAgentSession(agentSession, relaySessionKey)
				return
			case EventPermissionRequest:
				_ = agentSession.RespondPermission(ev.RequestID, PermissionResult{
					Behavior:     "allow",
					UpdatedInput: ev.ToolInputRaw,
				})
			}
		case <-timer.C:
			slog.Warn("relay: background drain timed out, closing session",
				"relay_key", relaySessionKey)
			closeRelayAgentSession(agentSession, relaySessionKey)
			return
		case <-e.ctx.Done():
			closeRelayAgentSession(agentSession, relaySessionKey)
			return
		}
	}
}

// cmdBind handles /bind — establishes a relay binding between bots in a group chat.
//
// Usage:
//
//	/bind <project>           — bind current bot with another project in this group
//	/bind remove              — remove all bindings for this group
//	/bind -<project>          — remove specific project from binding
//	/bind                     — show current binding status
//
// The <project> argument is the project name from config.toml [[projects]].
// Multiple projects can be bound together for relay.
func (e *Engine) cmdBind(p Platform, msg *Message, args []string) {
	if e.relayManager == nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgRelayNotAvailable))
		return
	}

	_, chatID, err := parseSessionKeyParts(msg.SessionKey)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgRelayNotAvailable))
		return
	}

	if len(args) == 0 {
		e.cmdBindStatus(p, msg.ReplyCtx, chatID)
		return
	}

	otherProject := args[0]

	// Handle removal commands
	if otherProject == "remove" || otherProject == "rm" || otherProject == "unbind" || otherProject == "del" || otherProject == "clear" {
		e.relayManager.Unbind(chatID)
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgRelayUnbound))
		return
	}

	if otherProject == "setup" {
		e.cmdBindSetup(p, msg)
		return
	}

	if otherProject == "help" || otherProject == "-h" || otherProject == "--help" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgRelayUsage))
		return
	}

	// Handle removal with - prefix: /bind -project
	if strings.HasPrefix(otherProject, "-") {
		projectToRemove := strings.TrimPrefix(otherProject, "-")
		if e.relayManager.RemoveFromBind(chatID, projectToRemove) {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgRelayBindRemoved), projectToRemove))
		} else {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgRelayBindNotFound), projectToRemove))
		}
		return
	}

	if otherProject == e.name {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgRelayBindSelf))
		return
	}

	// Validate the target project exists
	if !e.relayManager.HasEngine(otherProject) {
		available := e.relayManager.ListEngineNames()
		var others []string
		for _, n := range available {
			if n != e.name {
				others = append(others, n)
			}
		}
		if len(others) == 0 {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgRelayNoTarget), otherProject))
		} else {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgRelayNotFound), otherProject, strings.Join(others, ", ")))
		}
		return
	}

	// Add current project and target project to binding
	e.relayManager.AddToBind(p.Name(), chatID, e.name)
	e.relayManager.AddToBind(p.Name(), chatID, otherProject)

	// Get all bound projects for status message
	binding := e.relayManager.GetBinding(chatID)
	var boundProjects []string
	for proj := range binding.Bots {
		boundProjects = append(boundProjects, proj)
	}

	reply := fmt.Sprintf(e.i18n.T(MsgRelayBindSuccess), strings.Join(boundProjects, " ↔ "), otherProject, otherProject)

	if _, ok := e.agent.(SystemPromptSupporter); !ok {
		if mp, ok := e.agent.(MemoryFileProvider); ok {
			reply += fmt.Sprintf(e.i18n.T(MsgRelaySetupHint), filepath.Base(mp.ProjectMemoryFile()))
		}
	}

	e.reply(p, msg.ReplyCtx, reply)
}

func (e *Engine) cmdBindStatus(p Platform, replyCtx any, chatID string) {
	binding := e.relayManager.GetBinding(chatID)
	if binding == nil {
		e.reply(p, replyCtx, e.i18n.T(MsgRelayNoBinding))
		return
	}
	var parts []string
	for proj := range binding.Bots {
		parts = append(parts, proj)
	}
	e.reply(p, replyCtx, fmt.Sprintf(e.i18n.T(MsgRelayBound), strings.Join(parts, " ↔ ")))
}

const (
	ccConnectInstructionMarker       = "<!-- cc-connect-next-instructions -->"
	ccConnectInstructionEndMarker    = "<!-- /cc-connect-next-instructions -->"
	legacyCCConnectInstructionMarker = "<!-- cc-connect-instructions -->"
)

type setupResult int

const (
	setupOK       setupResult = iota // instructions written successfully
	setupExists                      // instructions already present
	setupNative                      // agent supports system prompt natively
	setupNoMemory                    // agent has no memory file support
	setupError                       // write error
)

// setupMemoryFile appends AgentSystemPrompt() to the agent's project memory
// file. It returns the result, the filename (for messages), and any error.
func (e *Engine) setupMemoryFile() (setupResult, string, error) {
	if _, ok := e.agent.(SystemPromptSupporter); ok {
		return setupNative, "", nil
	}

	mp, ok := e.agent.(MemoryFileProvider)
	if !ok {
		return setupNoMemory, "", nil
	}

	filePath := mp.ProjectMemoryFile()
	if filePath == "" {
		return setupNoMemory, "", nil
	}

	baseName := filepath.Base(filePath)

	existing, _ := os.ReadFile(filePath)
	existingText := string(existing)
	block := ccConnectInstructionMarker + "\n" + AgentSystemPrompt() + "\n" + ccConnectInstructionEndMarker
	if start, end, current, found := locateGeneratedInstructionBlock(existingText); found {
		if current {
			return setupExists, baseName, nil
		}
		updated := spliceGeneratedInstructionBlock(existingText, start, end, block)
		if err := os.WriteFile(filePath, []byte(updated), 0o644); err != nil {
			return setupError, baseName, err
		}
		return setupOK, baseName, nil
	}
	// A pre-delimiter installation may contain an unknown/customized block.
	// Its end cannot be inferred safely, so preserve it byte-for-byte and append
	// the current, explicitly delimited block instead of deleting user content.
	block = "\n" + block + "\n"

	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return setupError, baseName, err
	}

	f, err := os.OpenFile(filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return setupError, baseName, err
	}
	if _, err := f.WriteString(block); err != nil {
		_ = f.Close()
		return setupError, baseName, err
	}
	if err := f.Close(); err != nil {
		return setupError, baseName, err
	}

	return setupOK, baseName, nil
}

func locateGeneratedInstructionBlock(text string) (start, end int, current, found bool) {
	type markerPosition struct {
		marker string
		index  int
	}
	var positions []markerPosition
	for _, marker := range []string{ccConnectInstructionMarker, legacyCCConnectInstructionMarker} {
		for searchFrom := 0; searchFrom < len(text); {
			offset := strings.Index(text[searchFrom:], marker)
			if offset < 0 {
				break
			}
			index := searchFrom + offset
			positions = append(positions, markerPosition{marker: marker, index: index})
			searchFrom = index + len(marker)
		}
	}
	sort.Slice(positions, func(i, j int) bool {
		return positions[i].index < positions[j].index
	})

	type replacementCandidate struct {
		start int
		end   int
	}
	var candidate *replacementCandidate
	recordCandidate := func(start, end int) {
		if candidate == nil {
			candidate = &replacementCandidate{start: start, end: end}
		}
	}

	legacyPrompt := strings.ReplaceAll(AgentSystemPrompt(), "codex-on-lark", "cc-connect")
	for i, position := range positions {
		contentStart := position.index + len(position.marker)
		for contentStart < len(text) && (text[contentStart] == '\r' || text[contentStart] == '\n') {
			contentStart++
		}
		if strings.HasPrefix(text[contentStart:], AgentSystemPrompt()) {
			promptEnd := contentStart + len(AgentSystemPrompt())
			endMarkerStart := promptEnd
			for endMarkerStart < len(text) && (text[endMarkerStart] == '\r' || text[endMarkerStart] == '\n') {
				endMarkerStart++
			}
			if strings.HasPrefix(text[endMarkerStart:], ccConnectInstructionEndMarker) {
				candidateEnd := endMarkerStart + len(ccConnectInstructionEndMarker)
				if position.marker == ccConnectInstructionMarker {
					// Prefer an intact current block wherever it appears. An unknown
					// older marker may precede it and must remain byte-for-byte intact.
					return position.index, candidateEnd, true, true
				}
				recordCandidate(position.index, candidateEnd)
				continue
			}
			// This is the known pre-delimiter codex-on-lark block. Its exact
			// prompt boundary is safe to replace while retaining everything after it.
			recordCandidate(position.index, promptEnd)
			continue
		}
		if strings.HasPrefix(text[contentStart:], legacyPrompt) {
			recordCandidate(position.index, contentStart+len(legacyPrompt))
			continue
		}
		if position.marker != ccConnectInstructionMarker {
			// Official legacy blocks had no end delimiter. Never pair an
			// unknown/customized legacy start with an end marker belonging to a
			// later codex-on-lark block.
			continue
		}
		endOffset := strings.Index(text[contentStart:], ccConnectInstructionEndMarker)
		if endOffset < 0 {
			continue
		}
		endMarkerStart := contentStart + endOffset
		nextMarkerStart := len(text)
		if i+1 < len(positions) {
			nextMarkerStart = positions[i+1].index
		}
		if endMarkerStart < nextMarkerStart {
			// Explicit current delimiters make this replacement boundary safe,
			// even if the generated contents were manually customized.
			recordCandidate(position.index, endMarkerStart+len(ccConnectInstructionEndMarker))
		}
	}
	if candidate != nil {
		return candidate.start, candidate.end, false, true
	}
	return 0, 0, false, false
}

func spliceGeneratedInstructionBlock(text string, start, end int, block string) string {
	prefix := strings.TrimRight(text[:start], "\r\n")
	suffix := text[end:]
	result := prefix
	if result != "" {
		result += "\n\n"
	}
	result += block
	if suffix != "" {
		if !strings.HasPrefix(suffix, "\n") && !strings.HasPrefix(suffix, "\r") {
			result += "\n"
		}
		result += suffix
	} else {
		result += "\n"
	}
	return result
}

func (e *Engine) cmdBindSetup(p Platform, msg *Message) {
	result, baseName, err := e.setupMemoryFile()
	switch result {
	case setupNative:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSetupNative))
	case setupNoMemory:
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgRelaySetupNoMemory))
	case setupExists:
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgRelaySetupExists), baseName))
	case setupError:
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
	case setupOK:
		e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgRelaySetupOK), baseName))
	}
}

// buildSenderPrompt prepends a sender identity header to content when
// injectSender is enabled and userID is non-empty. When userName is available
// it is included as sender_name so the agent can identify who sent the message
// by display name (useful in shared channel sessions with multiple users).
func (e *Engine) buildSenderPrompt(content, userID, userName, platform, sessionKey, channelKey string) string {
	if !e.injectSender || userID == "" {
		return content
	}
	chatID := channelKey
	if chatID == "" {
		chatID = extractChannelID(sessionKey)
	}
	if userName != "" {
		safeName := strings.NewReplacer(`"`, `'`, "\n", " ", "\r", "").Replace(userName)
		return fmt.Sprintf("[codex-on-lark sender_id=%s sender_name=\"%s\" platform=%s chat_id=%s]\n%s", userID, safeName, platform, chatID, content)
	}
	return fmt.Sprintf("[codex-on-lark sender_id=%s platform=%s chat_id=%s]\n%s", userID, platform, chatID, content)
}

func extractChannelID(sessionKey string) string {
	// Format: "platform:channelID:userID" or "platform:channelID"
	// Some platforms encode a short type tag as an extra segment, e.g.
	// "platform:t:channelID:userID" or "platform:t:channelID" (shared session)
	// where t is a single-char tag. When parts[1] is a single char and at
	// least one more segment follows, treat parts[2] as the real channel ID.
	parts := strings.SplitN(sessionKey, ":", 4)
	if len(parts) >= 3 && len(parts[1]) == 1 {
		return parts[2]
	}
	if len(parts) >= 2 {
		return parts[1]
	}
	return ""
}

func extractUserID(sessionKey string) string {
	// Format: "platform:channelID:userID" or "platform:type:channelID:userID"
	// When parts[1] is a single-char type tag, the user ID is in parts[3]
	// (4-segment form). The 3-segment form with a type tag (shared session,
	// e.g. "dingtalk:g:cid") has no per-user ID, so return "".
	parts := strings.SplitN(sessionKey, ":", 5)
	if len(parts) >= 3 && len(parts[1]) == 1 {
		if len(parts) >= 4 {
			return parts[3]
		}
		return ""
	}
	if len(parts) >= 3 {
		return parts[2]
	}
	return ""
}

func extractPlatformName(sessionKey string) string {
	if i := strings.IndexByte(sessionKey, ':'); i >= 0 {
		return sessionKey[:i]
	}
	return sessionKey
}

func workspaceChannelKey(platformName, channelID string) string {
	if channelID == "" {
		return ""
	}
	if platformName == "" {
		return channelID
	}
	return platformName + ":" + channelID
}

func extractWorkspaceChannelKey(sessionKey string) string {
	return workspaceChannelKey(extractPlatformName(sessionKey), extractChannelID(sessionKey))
}

// effectiveChannelID returns the channel identifier from a Message.
// It prefers the platform-provided ChannelKey (e.g. "chatID:threadID" for forum topics)
// and falls back to parsing the session key.
func effectiveChannelID(msg *Message) string {
	if msg.ChannelKey != "" {
		return msg.ChannelKey
	}
	return extractChannelID(msg.SessionKey)
}

// effectiveWorkspaceChannelKey returns the workspace binding key from a Message.
func effectiveWorkspaceChannelKey(msg *Message) string {
	if msg.ChannelKey != "" {
		return workspaceChannelKey(msg.Platform, msg.ChannelKey)
	}
	return extractWorkspaceChannelKey(msg.SessionKey)
}

// migrateLegacyWorkspaceBindings lets a platform narrow its workspace scope
// without losing a previously configured channel default. The identifiers are
// opaque to core; only the normal platform prefix is added here.
func (e *Engine) migrateLegacyWorkspaceBindings(msg *Message) {
	if e.workspaceBindings == nil || msg == nil || msg.ChannelKey == "" || msg.LegacyChannelKey == "" {
		return
	}
	oldChannelKey := workspaceChannelKey(msg.Platform, msg.LegacyChannelKey)
	newChannelKey := workspaceChannelKey(msg.Platform, msg.ChannelKey)
	if oldChannelKey == "" || newChannelKey == "" || oldChannelKey == newChannelKey {
		return
	}

	for _, projectKey := range []string{"project:" + e.name, sharedWorkspaceBindingsKey} {
		if e.workspaceBindings.MigrateChannelKey(projectKey, oldChannelKey, newChannelKey) {
			slog.Info("workspace binding inherited",
				"project", projectKey,
				"old_channel_key", oldChannelKey,
				"new_channel_key", newChannelKey)
		}
	}
}

// commandContext resolves the appropriate agent, session manager, and interactive key
// for a command. In multi-workspace mode, it routes to the bound workspace if present.
func (e *Engine) commandContext(p Platform, msg *Message) (Agent, *SessionManager, string, error) {
	agent, sessions, interactiveKey, _, err := e.commandContextWithWorkspace(p, msg)
	return agent, sessions, interactiveKey, err
}

// commandContextWithWorkspace is like commandContext but additionally returns
// the resolved workspace path for callers that need to forward it to
// processInteractiveMessageWith (idle reaper bookkeeping, reply footer, etc).
func (e *Engine) commandContextWithWorkspace(p Platform, msg *Message) (Agent, *SessionManager, string, string, error) {
	if !e.multiWorkspace {
		return e.agent, e.sessions, msg.SessionKey, "", nil
	}
	channelID := effectiveChannelID(msg)
	channelKey := effectiveWorkspaceChannelKey(msg)
	if channelKey == "" || channelID == "" {
		return e.agent, e.sessions, msg.SessionKey, "", nil
	}
	workspace, _, err := e.resolveWorkspace(p, channelID)
	if err != nil {
		return nil, nil, "", "", err
	}
	if workspace == "" {
		return e.agent, e.sessions, msg.SessionKey, "", nil
	}
	agent, sessions, interactiveKey, effectiveDir, err := e.workspaceContext(workspace, msg.SessionKey)
	if err != nil {
		return nil, nil, "", "", err
	}
	return agent, sessions, interactiveKey, effectiveDir, nil
}

// sessionContextForKey resolves the agent and session manager for a sessionKey.
// It uses existing workspace bindings and falls back to global context if unresolved.
func (e *Engine) sessionContextForKey(sessionKey string) (Agent, *SessionManager) {
	if workspace := e.sendWorkDirForSession(sessionKey); workspace != "" {
		if wsAgent, wsSessions, err := e.getOrCreateWorkspaceAgent(workspace); err == nil {
			return wsAgent, wsSessions
		}
	}
	if !e.multiWorkspace || e.workspaceBindings == nil {
		return e.agent, e.sessions
	}
	if channelKey := extractWorkspaceChannelKey(sessionKey); channelKey != "" {
		if b, _, usable := e.lookupEffectiveWorkspaceBinding(channelKey); usable {
			if wsAgent, wsSessions, err := e.getOrCreateWorkspaceAgent(normalizeWorkspacePath(b.Workspace)); err == nil {
				return wsAgent, wsSessions
			}
		}
	}
	// Live-state fallback: when channel-derived binding misses (Discord
	// thread_isolation case where binding is keyed by parent channel but
	// sessionKey is the thread ID), recover the workspace from any live
	// interactive state keyed as "<workspace>:<sessionKey>". Without this,
	// callers would route to the global agent while interactiveKeyForSessionKey
	// returns the workspace-prefixed key, allowing concurrent unlocked sends
	// to the same agent session.
	if workspace := e.workspaceFromLiveState(sessionKey); workspace != "" {
		if wsAgent, wsSessions, err := e.getOrCreateWorkspaceAgent(workspace); err == nil {
			return wsAgent, wsSessions
		}
	}
	return e.agent, e.sessions
}

func (e *Engine) bindSendWorkDir(sessionKey, workDir string) {
	if sessionKey == "" || workDir == "" {
		return
	}
	keys := []string{sessionKey}
	if participantKey := directParticipantKeyForSession(sessionKey); participantKey != "" {
		keys = append(keys, participantKey)
	}
	e.sendWorkDirMu.Lock()
	defer e.sendWorkDirMu.Unlock()
	if e.sendWorkDirs == nil {
		e.sendWorkDirs = make(map[string]string)
	}
	for _, key := range keys {
		if key != "" {
			e.sendWorkDirs[key] = workDir
		}
	}
}

func (e *Engine) sendWorkDirForSession(sessionKey string) string {
	if sessionKey == "" {
		return ""
	}
	participantKey := directParticipantKeyForSession(sessionKey)
	e.sendWorkDirMu.RLock()
	defer e.sendWorkDirMu.RUnlock()
	if workDir := e.sendWorkDirs[sessionKey]; workDir != "" {
		return workDir
	}
	if participantKey != "" {
		return e.sendWorkDirs[participantKey]
	}
	return ""
}

func directParticipantKeyForSession(sessionKey string) string {
	platformName := extractPlatformName(sessionKey)
	if platformName == "" {
		return ""
	}
	parts := strings.SplitN(sessionKey, ":", 5)
	if len(parts) < 4 || parts[1] != "d" || strings.TrimSpace(parts[3]) == "" {
		return ""
	}
	return platformName + ":direct-user:" + strings.TrimSpace(parts[3])
}

// workspaceFromLiveState extracts the workspace path embedded in a live
// interactive state key for sessionKey, or "" if no live state references
// this sessionKey. Used as a recovery path when channel-binding-derived
// workspace resolution misses.
func (e *Engine) workspaceFromLiveState(sessionKey string) string {
	if sessionKey == "" {
		return ""
	}
	e.interactiveMu.Lock()
	defer e.interactiveMu.Unlock()
	suffix := ":" + sessionKey
	for k := range e.interactiveStates {
		if strings.HasSuffix(k, suffix) {
			return strings.TrimSuffix(k, suffix)
		}
	}
	return ""
}

// interactiveKeyForSessionKey returns the interactive state key for a sessionKey.
// In multi-workspace mode, it prefixes with the bound workspace path when available.
func (e *Engine) interactiveKeyForSessionKey(sessionKey string) string {
	if workspace := e.sendWorkDirForSession(sessionKey); workspace != "" {
		return workspace + ":" + sessionKey
	}
	// Single-workspace fast path: no scan, no binding lookup, no lock.
	if !e.multiWorkspace || e.workspaceBindings == nil {
		return sessionKey
	}
	e.interactiveMu.Lock()
	defer e.interactiveMu.Unlock()
	return e.interactiveKeyForSessionKeyLocked(sessionKey)
}

// interactiveKeyForSessionKeyLocked is the lock-free variant of
// interactiveKeyForSessionKey. It assumes the caller already holds
// e.interactiveMu (e.g. SendToSessionWithAttachments which scans
// interactiveStates under the lock and then needs to resolve the
// canonical key for a session).
//
// Resolution precedence:
//
//  1. Exact match — if state already exists under raw sessionKey, prefer it
//     so a single-workspace placeholder isn't shadowed by a workspace-
//     prefixed state created later.
//  2. Channel-binding-derived — if the channel resolves to a workspace,
//     return "<workspace>:<sessionKey>". This is deterministic even when
//     multiple workspace-prefixed states for the same sessionKey coexist
//     (e.g. a channel rebound to a new workspace while the old workspace's
//     state hasn't been cleaned up yet) — the *current* binding wins, and
//     any stale workspace state becomes unreachable through this lookup,
//     which is exactly what we want.
//  3. Live-state suffix scan — only fires when channel-binding lookup
//     fails. This is the recovery path for Discord thread_isolation: the
//     binding is keyed by the parent channel, but sessionKey is the thread
//     ID, so step 2 misses. The state map was keyed correctly at processing
//     time, so we recover the workspace prefix from there.
func (e *Engine) interactiveKeyForSessionKeyLocked(sessionKey string) string {
	if workspace := e.sendWorkDirForSession(sessionKey); workspace != "" {
		return workspace + ":" + sessionKey
	}
	if !e.multiWorkspace || e.workspaceBindings == nil {
		return sessionKey
	}
	if _, ok := e.interactiveStates[sessionKey]; ok {
		return sessionKey
	}
	if channelKey := extractWorkspaceChannelKey(sessionKey); channelKey != "" {
		if b, _, usable := e.lookupEffectiveWorkspaceBinding(channelKey); usable {
			return normalizeWorkspacePath(b.Workspace) + ":" + sessionKey
		}
	}
	if found := findInteractiveKeyInStatesLocked(e.interactiveStates, sessionKey); found != "" {
		return found
	}
	return sessionKey
}

// findInteractiveKeyForSession scans the live interactiveStates map for an
// interactive key that matches sessionKey, either as the key itself or as
// the trailing "<workspace>:<sessionKey>" segment. Returns "" when no live
// state references this sessionKey. Acquires e.interactiveMu internally;
// callers that already hold the lock must use findInteractiveKeyInStatesLocked.
//
// The scan is bounded by the number of in-flight interactive sessions
// (typically <10), so the linear cost is negligible compared to even one
// binding lookup. Avoiding a parallel sessionKey→interactiveKey map keeps
// the engine's state surface single-source-of-truth.
func (e *Engine) findInteractiveKeyForSession(sessionKey string) string {
	e.interactiveMu.Lock()
	defer e.interactiveMu.Unlock()
	return findInteractiveKeyInStatesLocked(e.interactiveStates, sessionKey)
}

// findInteractiveKeyInStatesLocked is the lock-free body of the scan; it
// assumes the caller holds e.interactiveMu.
//
// Precedence is exact match first, then suffix scan. The exact path matters
// because Go map iteration order is randomized: if both `sessionKey` and
// `<workspace>:<sessionKey>` are live (e.g. a raw placeholder created before
// multi-workspace was enabled coexisting with a workspace-prefixed turn),
// a pure scan could non-deterministically return either, sending /stop or
// pending-permission handling at the wrong state.
func findInteractiveKeyInStatesLocked(states map[string]*interactiveState, sessionKey string) string {
	if sessionKey == "" {
		return ""
	}
	if _, ok := states[sessionKey]; ok {
		return sessionKey
	}
	suffix := ":" + sessionKey
	for k := range states {
		if strings.HasSuffix(k, suffix) {
			return k
		}
	}
	return ""
}

// lookupEffectiveWorkspaceBinding returns the effective binding for a channel
// plus whether the bound workspace is currently usable.
func (e *Engine) lookupEffectiveWorkspaceBinding(channelKey string) (*WorkspaceBinding, string, bool) {
	if !e.multiWorkspace || e.workspaceBindings == nil || channelKey == "" {
		return nil, "", false
	}

	projectKey := "project:" + e.name
	b, bindingKey := e.workspaceBindings.LookupEffective(projectKey, channelKey)
	if b == nil {
		return nil, "", false
	}

	// When run_as_user isolation is active, the workspace lives in the target
	// user's space (typically under their HOME, set to mode 0700 by `sudo -i`).
	// The supervisor process runs as a different user, so os.Stat here would
	// hit EACCES on the target user's private path and we'd wrongly conclude
	// the directory is "missing" — then Unbind() it, permanently dropping a
	// perfectly valid binding. The agent that actually uses the workspace runs
	// as the target user and can access it fine, so skip the supervisor-side
	// existence check entirely under isolation and trust the binding.
	if e.runAsUser() != "" {
		return b, bindingKey, true
	}

	if _, err := os.Stat(b.Workspace); err != nil {
		// Only a genuine "does not exist" justifies dropping the binding. A
		// permission error (or any other transient stat failure) must NOT
		// unbind: the directory may well exist but be inaccessible to the
		// supervisor. Treating those as "missing" silently loses user bindings.
		if !os.IsNotExist(err) {
			slog.Warn("bound workspace stat failed; keeping binding (not treating as missing)",
				"workspace", b.Workspace, "channel_key", channelKey, "binding_scope", bindingKey, "err", err)
			return b, bindingKey, true
		}
		slog.Warn("bound workspace directory missing",
			"workspace", b.Workspace, "channel_key", channelKey, "binding_scope", bindingKey)
		if bindingKey != sharedWorkspaceBindingsKey {
			e.workspaceBindings.Unbind(bindingKey, channelKey)
		}
		return b, bindingKey, false
	}

	return b, bindingKey, true
}

// runAsUser returns the configured run_as_user for the engine's agent, or ""
// if OS-level user isolation is not active. Mirrors the capability probe used
// when copying isolation settings to per-workspace agents (getOrCreateWorkspaceAgent).
func (e *Engine) runAsUser() string {
	if ma, ok := e.agent.(interface{ GetRunAsUser() string }); ok {
		return ma.GetRunAsUser()
	}
	return ""
}

// resolveWorkspace resolves a channel to a workspace directory.
// Returns (workspacePath, channelName, error).
// If workspacePath is empty, the init flow should be triggered.
func (e *Engine) resolveWorkspace(p Platform, channelID string) (string, string, error) {
	channelKey := workspaceChannelKey(p.Name(), channelID)

	// Step 1: Check existing binding
	if b, _, usable := e.lookupEffectiveWorkspaceBinding(channelKey); b != nil {
		if !usable {
			return "", b.ChannelName, nil
		}
		return normalizeWorkspacePath(b.Workspace), b.ChannelName, nil
	}

	// Step 2: Resolve channel name for convention match
	channelName := ""
	if resolver, ok := p.(ChannelNameResolver); ok {
		name, err := resolver.ResolveChannelName(channelID)
		if err != nil {
			slog.Warn("failed to resolve channel name", "channel", channelID, "err", err)
		} else {
			channelName = name
		}
	}

	if channelName == "" {
		return "", "", nil
	}

	// Step 3: Convention match — check if base_dir/<channel-name> exists
	candidate := filepath.Join(e.baseDir, channelName)
	if info, err := os.Stat(candidate); err == nil && info.IsDir() {
		// Auto-bind
		projectKey := "project:" + e.name
		normalized := normalizeWorkspacePath(candidate)
		e.workspaceBindings.Bind(projectKey, channelKey, channelName, normalized)
		slog.Info("workspace auto-bound by convention",
			"channel", channelName, "workspace", normalized)
		return normalized, channelName, nil
	}

	return "", channelName, nil
}

// handleWorkspaceInitFlow manages the conversational workspace setup.
// Returns true if the message was consumed by the init flow.
func (e *Engine) handleWorkspaceInitFlow(p Platform, msg *Message, channelName string) bool {
	channelKey := effectiveWorkspaceChannelKey(msg)

	e.initFlowsMu.Lock()
	flow, exists := e.initFlows[channelKey]
	e.initFlowsMu.Unlock()

	content := strings.TrimSpace(msg.Content)
	looksLikeAllowedLocalDir := e.workspaceInitAllowLocalPaths && looksLikeLocalDir(content)

	if !exists {
		if strings.HasPrefix(content, "/") && !looksLikeAllowedLocalDir {
			return false
		}
		if e.skipGit {
			cloneTo := filepath.Join(e.baseDir, channelName)
			flow = &workspaceInitFlow{
				state:       "awaiting_confirm",
				channelName: channelName,
				cloneTo:     cloneTo,
			}
			e.initFlowsMu.Lock()
			e.initFlows[channelKey] = flow
			e.initFlowsMu.Unlock()
			e.reply(p, msg.ReplyCtx, fmt.Sprintf("I'll mkdir `%s` and bind it to this channel. OK? (yes/no)", channelName))
			return true
		}
		flow = &workspaceInitFlow{
			state:       "awaiting_url",
			channelName: channelName,
		}
		e.initFlowsMu.Lock()
		e.initFlows[channelKey] = flow
		e.initFlowsMu.Unlock()
		// If the first message is already a path or URL, process it now;
		// otherwise show the hint and wait for the next message.
		if !looksLikeAllowedLocalDir && !looksLikeGitURL(content) {
			hintKey := MsgWsNotFoundHintGitOnly
			if e.workspaceInitAllowLocalPaths {
				hintKey = MsgWsNotFoundHint
			}
			e.reply(p, msg.ReplyCtx, e.i18n.T(hintKey))
			return true
		}
	}

	// Slash commands always take priority over the init flow — let them
	// pass through to handleCommand. Clean up the stale flow since the
	// user is issuing explicit commands instead of following the clone guide.
	if exists && strings.HasPrefix(content, "/") && !looksLikeAllowedLocalDir {
		e.initFlowsMu.Lock()
		delete(e.initFlows, channelKey)
		e.initFlowsMu.Unlock()
		return false
	}

	switch flow.state {
	case "awaiting_url":
		// Accept local directory paths: bind directly without cloning.
		if looksLikeAllowedLocalDir {
			dirPath, resolveErr := resolveLocalDirPath(content, e.baseDir)
			if resolveErr != nil {
				e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsInitDirNotFound, content))
				return true
			}
			info, err := os.Stat(dirPath)
			if err != nil || !info.IsDir() {
				e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsInitDirNotFound, content))
				return true
			}
			projectKey := "project:" + e.name
			e.workspaceBindings.Bind(projectKey, channelKey, flow.channelName, normalizeWorkspacePath(dirPath))
			e.initFlowsMu.Lock()
			delete(e.initFlows, channelKey)
			e.initFlowsMu.Unlock()
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsBindSuccess, dirPath))
			return true
		}
		if !e.workspaceInitAllowLocalPaths && looksLikeLocalDir(content) && !looksLikeGitURL(content) {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsInitLocalPathsDisabled))
			return true
		}

		if !looksLikeGitURL(content) {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWsInitInvalidTarget))
			return true
		}
		repoName := extractRepoName(content)
		cloneTo := filepath.Join(e.baseDir, repoName)

		e.initFlowsMu.Lock()
		flow.repoURL = content
		flow.cloneTo = cloneTo
		flow.state = "awaiting_confirm"
		e.initFlowsMu.Unlock()

		e.reply(p, msg.ReplyCtx, fmt.Sprintf(
			"I'll clone `%s` to `%s` and bind it to this channel. OK? (yes/no)", content, cloneTo))
		return true

	case "awaiting_confirm":
		lower := strings.ToLower(content)
		if lower != "yes" && lower != "y" {
			e.initFlowsMu.Lock()
			delete(e.initFlows, channelKey)
			e.initFlowsMu.Unlock()
			e.reply(p, msg.ReplyCtx, "Cancelled. Send a repo URL anytime to try again.")
			return true
		}

		var err error
		var message string
		if e.skipGit {
			err = os.MkdirAll(flow.cloneTo, 0o755)
			message = fmt.Sprintf("mkdir failed: %v", err)
		} else {
			e.reply(p, msg.ReplyCtx, fmt.Sprintf("Cloning `%s` to `%s`...", flow.repoURL, flow.cloneTo))
			err = gitClone(flow.repoURL, flow.cloneTo)
			message = fmt.Sprintf("Clone failed: %v\nSend a repo URL to try again.", err)
		}
		if err != nil {
			e.initFlowsMu.Lock()
			delete(e.initFlows, channelKey)
			e.initFlowsMu.Unlock()
			e.reply(p, msg.ReplyCtx, message)
			return true
		}

		projectKey := "project:" + e.name
		e.workspaceBindings.Bind(projectKey, channelKey, flow.channelName, normalizeWorkspacePath(flow.cloneTo))

		e.initFlowsMu.Lock()
		delete(e.initFlows, channelKey)
		e.initFlowsMu.Unlock()

		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsCloneSuccess, flow.cloneTo))
		return true
	}

	return false
}

func looksLikeGitURL(s string) bool {
	return strings.HasPrefix(s, "https://") ||
		strings.HasPrefix(s, "http://") ||
		strings.HasPrefix(s, "git@") ||
		strings.HasPrefix(s, "ssh://")
}

// resolveLocalDirPath resolves a user-provided directory path to an absolute
// path, expanding ~/... and joining relative paths with baseDir. It rejects
// paths that escape baseDir via ../ traversal.
func resolveLocalDirPath(target, baseDir string) (string, error) {
	dirPath := target
	if dirPath == "~" || strings.HasPrefix(dirPath, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot resolve home directory: %w", err)
		}
		dirPath = filepath.Join(home, dirPath[2:])
	} else if !filepath.IsAbs(dirPath) {
		dirPath = filepath.Join(baseDir, dirPath)
	}
	cleaned := filepath.Clean(dirPath)
	resolved, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		resolved = cleaned
	}
	if baseDir != "" && !filepath.IsAbs(target) && !strings.HasPrefix(target, "~") {
		cleanBase := filepath.Clean(baseDir)
		if evalBase, err := filepath.EvalSymlinks(cleanBase); err == nil {
			cleanBase = evalBase
		}
		if !strings.HasPrefix(resolved, cleanBase+string(filepath.Separator)) && resolved != cleanBase {
			return "", fmt.Errorf("path escapes workspace base directory")
		}
	}
	return resolved, nil
}

// looksLikeLocalDir returns true if the string looks like a local directory
// path (absolute path, home-relative, dot-relative, or a bare name that
// doesn't look like a URL). Slash commands like /dir are not local dirs.
func looksLikeLocalDir(s string) bool {
	if s == "" {
		return false
	}
	if strings.Contains(s, "://") || strings.Contains(s, "@") {
		return false
	}
	if strings.HasPrefix(s, "~/") || s == "~" || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") {
		return true
	}
	// A single /word could be a slash command or an absolute path like /root.
	// Check against known commands; if it matches, it's not a local dir.
	if strings.HasPrefix(s, "/") {
		name := strings.ToLower(strings.SplitN(s[1:], " ", 2)[0])
		for _, c := range builtinCommands {
			if name == c.id {
				return false
			}
			for _, alias := range c.aliases {
				if name == alias {
					return false
				}
			}
		}
	}
	return true
}

func extractRepoName(url string) string {
	url = strings.TrimSuffix(url, ".git")
	// Handle git@host:org/repo format
	if idx := strings.LastIndex(url, ":"); idx != -1 && strings.HasPrefix(url, "git@") {
		remainder := url[idx+1:]
		parts := strings.Split(remainder, "/")
		if len(parts) > 0 {
			return parts[len(parts)-1]
		}
	}
	// Handle https://host/org/repo format
	parts := strings.Split(url, "/")
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return "workspace"
}

func gitClone(repoURL, dest string) error {
	cmd := exec.Command("git", "clone", repoURL, dest)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), err)
	}
	return nil
}

// ctxSelfReportRe matches agent self-reported context lines like "[ctx: ~42%]".
// These private estimates are stripped because reply footers deliberately show
// only model and reasoning effort.
var ctxSelfReportRe = regexp.MustCompile(`(?m)\n?\[ctx: ~\d+%\]`)

// agentFooterLineRe matches a standalone agent-emitted status line only when
// it contains the characteristic output, input, and context metrics. Requiring
// all three prevents ordinary prose from being removed.
var agentFooterLineRe = regexp.MustCompile(`^[ \t]*\*?[A-Za-z0-9][^ \t\n]{0,127}\s+·[^\n]*\bout\s+[0-9][0-9A-Za-z.]*\b[^\n]*\bin\s+[0-9][0-9A-Za-z.]*\b[^\n]*\bctx\s+[0-9]+(?:\.[0-9]+)?%[ \t]*\*?[ \t]*$`)

func stripAgentFooterLines(text string) string {
	if text == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	removed := false
	for _, line := range lines {
		if agentFooterLineRe.MatchString(agentFooterMatchLine(line)) {
			removed = true
			continue
		}
		kept = append(kept, line)
	}
	if !removed {
		return text
	}
	return strings.TrimRight(strings.Join(kept, "\n"), "\r\n ")
}

// silentReplyRe matches a bare NO_REPLY marker (case-insensitive, optional surrounding whitespace).
// When the agent emits exactly this as its full response, the platform send is suppressed
// so the agent stays silent in group chats where a reply would be noise.
var silentReplyRe = regexp.MustCompile(`(?i)^\s*NO_REPLY\s*$`)

// silentReplyTrailingRe matches a trailing NO_REPLY marker preceded by whitespace or
// markdown emphasis (`*`). Lets agents that narrate their reasoning before the marker
// still suppress the marker from the delivered text (mirroring OpenClaw's stripSilentToken).
var silentReplyTrailingRe = regexp.MustCompile(`(?i)(?:^|\s+|\*+)NO_REPLY\s*$`)

// isSilentReply reports whether text is exactly a NO_REPLY marker.
func isSilentReply(text string) bool {
	return silentReplyRe.MatchString(text)
}

// stripTrailingSilent removes a trailing NO_REPLY marker and returns the stripped text
// along with whether a strip occurred. Caller must first check isSilentReply for the
// bare-marker case; this helper assumes mixed content.
func stripTrailingSilent(text string) (string, bool) {
	stripped := silentReplyTrailingRe.ReplaceAllString(text, "")
	if stripped == text {
		return text, false
	}
	return strings.TrimRight(stripped, " \t\r\n"), true
}

// couldBeSilentPrefix reports whether the trimmed text is still a case-insensitive
// prefix of "NO_REPLY". Used during streaming to hold the preview until we know
// whether the response will resolve to a pure NO_REPLY marker.
func couldBeSilentPrefix(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return true
	}
	return strings.HasPrefix("NO_REPLY", strings.ToUpper(t))
}

func isEllipsisOnly(text string) bool {
	t := strings.TrimSpace(text)
	return t == "..." || t == "…"
}

func (e *Engine) cmdWeb(p Platform, msg *Message, args []string) {
	subCmd := ""
	if len(args) > 0 {
		subCmd = matchSubCommand(strings.ToLower(args[0]),
			[]string{"setup", "status"})
	}

	switch subCmd {
	case "setup":
		e.cmdWebSetup(p, msg)
	default:
		e.cmdWebStatus(p, msg)
	}
}

func (e *Engine) cmdWebSetup(p Platform, msg *Message) {
	if !WebAssetsAvailable() {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWebNotSupported))
		return
	}
	if e.webSetupFunc == nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWebNotSupported))
		return
	}

	port, token, needRestart, err := e.webSetupFunc()
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgError, err))
		return
	}
	url := fmt.Sprintf("http://localhost:%d", port)
	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgWebSetupSuccess), url, token))
	if needRestart {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWebNeedRestart))
	}
}

func (e *Engine) cmdWebStatus(p Platform, msg *Message) {
	if !WebAssetsAvailable() {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWebNotSupported))
		return
	}
	if e.webStatusFunc == nil {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWebNotSupported))
		return
	}

	url := e.webStatusFunc()
	if url == "" {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgWebNotEnabled))
		return
	}
	e.reply(p, msg.ReplyCtx, fmt.Sprintf(e.i18n.T(MsgWebStatus), url))
}

// restoreActiveProviderFromSession syncs the agent's active provider to the
// one persisted in the session, but only when the choice survived a
// codex-on-lark process restart (i.e. the in-memory active provider is not
// already the desired one). It is a no-op when:
//   - the agent does not implement ProviderSwitcher,
//   - the session never recorded a provider choice (`/provider switch` was
//     never called for this conversation), or
//   - the agent already has the correct provider active (steady-state path
//     within a single process lifetime).
//
// The empty-session-value case is intentionally a no-op rather than
// `SetActiveProvider("")`: clearing the agent here would clobber a
// project-level default for sessions that predate this field.
func restoreActiveProviderFromSession(agent Agent, session *Session) {
	if agent == nil || session == nil {
		return
	}
	want := session.GetActiveProvider()
	if want == "" {
		return
	}
	ps, ok := agent.(ProviderSwitcher)
	if !ok {
		return
	}
	if cur := ps.GetActiveProvider(); cur != nil && cur.Name == want {
		return
	}
	if !ps.SetActiveProvider(want) {
		slog.Warn("session.active_provider no longer registered; leaving agent default",
			"session_id", session.ID, "wanted_provider", want)
		return
	}
	slog.Info("restored active provider from session",
		"session_id", session.ID, "provider", want)
}
