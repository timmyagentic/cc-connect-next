package core

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// UnauthorizedAccessMessage is safe to show to an inbound sender when the
// platform boundary rejects their identity. Keep it user-facing: do not mention
// allow_from, user IDs, or chat IDs.
const UnauthorizedAccessMessage = "角色未授权，请联系管理员添加权限。"

// MergeEnv returns base env with entries from extra overriding same-key entries.
// This prevents duplicate keys (e.g. two PATH entries) which cause the override
// to be silently ignored on Linux (getenv returns the first match).
func MergeEnv(base, extra []string) []string {
	keys := make(map[string]bool, len(extra))
	for _, e := range extra {
		if k, _, ok := strings.Cut(e, "="); ok {
			keys[k] = true
		}
	}
	merged := make([]string, 0, len(base)+len(extra))
	for _, e := range base {
		if k, _, ok := strings.Cut(e, "="); ok && keys[k] {
			continue
		}
		merged = append(merged, e)
	}
	return append(merged, extra...)
}

// CheckAllowFrom logs a security warning at startup when allow_from is not
// configured (defaults to permit-all). Platforms should call this during init.
func CheckAllowFrom(platform, allowFrom string) {
	if strings.TrimSpace(allowFrom) == "" {
		slog.Warn("allow_from is not set — all users are permitted. "+
			"Set allow_from in config to restrict access.",
			"platform", platform)
	}
}

// RedactToken replaces a secret token in text with [REDACTED] to prevent
// token leakage in logs or error messages.
func RedactToken(text, token string) string {
	if token == "" || text == "" {
		return text
	}
	return strings.ReplaceAll(text, token, "[REDACTED]")
}

// AllowList checks whether a user ID is permitted based on a comma-separated
// allow_from string. Returns true if allowFrom is empty or "*" (allow all),
// or if the userID is in the list. Comparison is case-insensitive.
func AllowList(allowFrom, userID string) bool {
	allowFrom = strings.TrimSpace(allowFrom)
	if allowFrom == "" || allowFrom == "*" {
		return true
	}
	for _, id := range strings.Split(allowFrom, ",") {
		if strings.EqualFold(strings.TrimSpace(id), userID) {
			return true
		}
	}
	return false
}

// ImageAttachment represents an image sent by the user.
type ImageAttachment struct {
	MimeType string // e.g. "image/png", "image/jpeg"
	Data     []byte // raw image bytes
	FileName string // original filename (optional)
}

// FileAttachment represents a file (PDF, doc, spreadsheet, etc.) sent by the user.
type FileAttachment struct {
	MimeType  string // e.g. "application/pdf", "text/plain"
	Data      []byte // raw file bytes
	FileName  string // original filename
	MessageID string // source message ID used to isolate duplicate filenames
}

// SaveFilesToDisk saves file attachments to workDir/.codex-on-lark/attachments/
// and returns the list of absolute file paths. Agents can reference these paths
// in their prompts so the CLI can read them with built-in tools.
//
// The attachment FileName is treated as untrusted user input (it comes from
// the IM/HTTP upload metadata) and is sanitized to a basename before being
// joined into attachDir. Without this, FileName="../../escape.txt" was
// written to workDir/escape.txt — outside the intended attachments
// directory.
func SaveFilesToDisk(workDir string, files []FileAttachment) []string {
	if len(files) == 0 {
		return nil
	}
	baseDir := filepath.Join(absoluteWorkDir(workDir), ".codex-on-lark", "attachments")

	var paths []string
	for _, f := range files {
		attachDir := baseDir
		if messageID := sanitizeAttachmentFileName(f.MessageID); messageID != "" {
			attachDir = filepath.Join(baseDir, messageID)
		}
		paths = append(paths, SaveFilesToDir(attachDir, []FileAttachment{f})...)
	}
	return paths
}

// StageFilesToDisk is the strict agent-input contract. A failed or partial
// batch must not become a successful prompt with missing attachments.
func StageFilesToDisk(workDir string, files []FileAttachment) ([]string, error) {
	paths := SaveFilesToDisk(workDir, files)
	if len(paths) != len(files) {
		return nil, fmt.Errorf("stage files: saved %d of %d attachments", len(paths), len(files))
	}
	return paths, nil
}

// SaveFilesToDir saves files directly under dir using the same sanitization and
// collision handling as SaveFilesToDisk. It is best-effort: failed items are
// logged and omitted from the returned paths.
func SaveFilesToDir(dir string, files []FileAttachment) []string {
	if len(files) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		slog.Warn("SaveFilesToDir: mkdir failed", "dir", dir, "error", err)
		return nil
	}
	paths := make([]string, 0, len(files))
	for i, file := range files {
		name := sanitizeAttachmentFileName(file.FileName)
		if name == "" {
			name = fmt.Sprintf("file_%d_%d", time.Now().UnixNano(), i)
		}
		path, err := writeUniqueAttachmentFile(dir, name, file.Data)
		if err != nil {
			continue
		}
		paths = append(paths, path)
		slog.Debug("SaveFilesToDir: file saved", "path", path, "name", file.FileName, "mime", file.MimeType, "size", len(file.Data))
	}
	return paths
}

// SaveImagesToDisk saves images under the workspace attachment directory.
// It is best-effort and returns every successfully staged absolute path.
func SaveImagesToDisk(workDir string, images []ImageAttachment) []string {
	return SaveImagesToDir(filepath.Join(absoluteWorkDir(workDir), ".codex-on-lark", "attachments"), images)
}

// SaveImagesToDir is the directory-scoped form of SaveImagesToDisk.
func SaveImagesToDir(dir string, images []ImageAttachment) []string {
	paths, err := saveImagesToDir(dir, images, false)
	if err != nil {
		slog.Warn("SaveImagesToDir: staging failed", "dir", dir, "error", err)
	}
	return paths
}

// StageImagesToDisk is the fail-fast form used by agents whose protocol cannot
// continue after an image fails to stage.
func StageImagesToDisk(workDir string, images []ImageAttachment) ([]string, error) {
	return saveImagesToDir(filepath.Join(absoluteWorkDir(workDir), ".codex-on-lark", "attachments"), images, true)
}

func saveImagesToDir(dir string, images []ImageAttachment, failFast bool) ([]string, error) {
	if len(images) == 0 {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create image attachment dir: %w", err)
	}
	paths := make([]string, 0, len(images))
	for i, image := range images {
		name := sanitizeAttachmentFileName(image.FileName)
		if name == "" {
			name = fmt.Sprintf("image_%d_%d%s", time.Now().UnixNano(), i, imageFileExtension(image.MimeType))
		}
		path, err := writeUniqueAttachmentFile(dir, name, image.Data)
		if err != nil {
			if failFast {
				return nil, err
			}
			continue
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func absoluteWorkDir(workDir string) string {
	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		slog.Warn("attachment staging: filepath.Abs failed, using raw workDir", "workDir", workDir, "error", err)
		return workDir
	}
	return absWorkDir
}

func imageFileExtension(mimeType string) string {
	switch strings.ToLower(mimeType) {
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".png"
	}
}

func writeUniqueAttachmentFile(dir, name string, data []byte) (string, error) {
	for index := 0; ; index++ {
		candidate := name
		if index > 0 {
			extension := filepath.Ext(name)
			stem := strings.TrimSuffix(name, extension)
			candidate = fmt.Sprintf("%s_%d%s", stem, index, extension)
		}
		path := filepath.Join(dir, candidate)
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			if os.IsExist(err) {
				continue
			}
			slog.Error("attachment staging: create failed", "path", path, "error", err)
			return "", err
		}
		if _, err := file.Write(data); err != nil {
			_ = file.Close()
			_ = os.Remove(path)
			slog.Error("attachment staging: write failed", "path", path, "error", err)
			return "", err
		}
		if err := file.Close(); err != nil {
			_ = os.Remove(path)
			slog.Error("attachment staging: close failed", "path", path, "error", err)
			return "", err
		}
		return path, nil
	}
}

func scopeFileAttachments(files []FileAttachment, messageID string) []FileAttachment {
	if len(files) == 0 || strings.TrimSpace(messageID) == "" {
		return files
	}
	scoped := append([]FileAttachment(nil), files...)
	for i := range scoped {
		if strings.TrimSpace(scoped[i].MessageID) == "" {
			scoped[i].MessageID = messageID
		}
	}
	return scoped
}

// sanitizeAttachmentFileName reduces a user-supplied attachment filename to a
// safe basename suitable for joining into an attachment directory. It strips
// any directory components (both `/` and `\`, the latter so Linux strips
// Windows-style paths too) and rejects parent / current-directory references.
// Returns "" when the input cannot produce a safe basename, so callers can
// fall back to a generated name.
func sanitizeAttachmentFileName(name string) string {
	// Normalize backslashes to forward slashes so filepath.Base on any OS
	// strips Windows-style separators in attacker-supplied paths too.
	name = filepath.ToSlash(name)
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return name
}

// AppendFileRefs appends file path references to a prompt string.
func AppendFileRefs(prompt string, filePaths []string) string {
	if len(filePaths) == 0 {
		return prompt
	}
	if prompt == "" {
		prompt = "Please analyze the attached file(s)."
	}
	return prompt + "\n\n(Files saved locally, please read them: " + strings.Join(filePaths, ", ") + ")"
}

// AudioAttachment represents a voice/audio message sent by the user.
type AudioAttachment struct {
	MimeType string // e.g. "audio/amr", "audio/ogg", "audio/mp4"
	Data     []byte // raw audio bytes
	Format   string // short format hint: "amr", "ogg", "m4a", "mp3", "wav", etc.
	Duration int    // duration in seconds (if known)
}

// LocationAttachment represents a geographical location sent by the user.
type LocationAttachment struct {
	Latitude             float64 // latitude coordinate
	Longitude            float64 // longitude coordinate
	HorizontalAccuracy   float64 // accuracy radius in meters (optional)
	LivePeriod           int     // time period for live location updates in seconds (optional)
	Heading              int     // direction of movement in degrees (optional)
	ProximityAlertRadius int     // maximum distance for proximity alerts in meters (optional)
}

// messageSessionGuard binds a request to the exact session observed at receipt.
// IDs are local to a manager, so compare the object as well as the active ID.
type messageSessionGuard struct {
	target  *Session
	reject  func()
	confirm func(previous, selected, reason string)
}

// Confirm only the session returned by this request, never a later lookup by key.
func (g *messageSessionGuard) selected(s *Session, reason string) {
	if g == nil || s == nil {
		return
	}
	previous := ""
	if g.target != nil {
		previous = g.target.ID
	}
	g.target = s
	if g.confirm != nil {
		g.confirm(previous, s.ID, reason)
	}
}

func (g *messageSessionGuard) current(sm *SessionManager, key string) bool {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.activeSession[key] == g.target.ID && sm.sessions[g.target.ID] == g.target
}

// Message represents a unified incoming message from any platform.
type Message struct {
	sessionGuard     *messageSessionGuard // transient; never retained for queued or running work
	chatRecovery     *chatRecovery
	synthetic        bool   // internally injected heartbeat/webhook, not ordinary chat
	steerWhenReady   bool   // ordinary supplement deferred until the active turn finishes starting
	steerDispatching bool   // pending supplement passed to the backend; guarded by interactiveState.mu
	feedbackText     string // captured before aliases, quotes and injected context
	feedbackTextSet  bool

	SessionKey   string // unique key for user context, e.g. "feishu:{chatID}:{userID}"
	Platform     string
	MessageID    string // platform message ID for tracing
	Recalled     bool   // true for platform message recall/delete events targeting MessageID
	ChannelID    string
	GroupID      string // stable group ID, set only after platform verification; excludes topic/root/user IDs
	UserID       string
	UserName     string
	ChatName     string // human-readable chat/group name (optional)
	Content      string
	Images       []ImageAttachment   // attached images (if any)
	Files        []FileAttachment    // attached files (if any)
	Audio        *AudioAttachment    // voice message (if any)
	Location     *LocationAttachment // geographical location (if any)
	ExtraContent string              // platform-enriched content (e.g. location text, reply quote) prepended for the agent
	ChannelKey   string              // platform-provided channel identifier for workspace binding (optional)
	// LegacyChannelKey identifies the older, broader workspace-binding scope.
	// When both keys are present, multi-workspace routing copies the legacy
	// default into the current scope without deleting or overwriting either.
	LegacyChannelKey        string
	ReplyCtx                any                  // platform-specific context needed for replying
	IsDirect                bool                 // true only when the platform verified a private one-to-one user conversation
	FromVoice               bool                 // true if message originated from voice transcription
	ModeOverride            string               // if set, temporarily override agent permission mode for this message
	AnswerProfile           AnswerProfileName    // optional one-shot answer profile for this message
	ModelOverride           string               // optional model for this turn only; never changes Agent defaults
	ServiceTierOverride     string               // optional service tier for this turn only
	ReasoningEffortOverride string               // optional reasoning effort for this turn only
	scheduledResult         *scheduledTurnResult // completion receipt for a model-pinned scheduled turn
	// IsCardAction marks a command synthesized from an interactive-card click.
	// Result-producing commands can use the original ReplyCtx to update that
	// exact card instead of sending an additional chat message.
	IsCardAction bool
	// IsPermissionResponse is set by inline-button / card-action paths in
	// platforms when a synthesized message is forwarded as a permission
	// decision (e.g. Telegram handleCallbackQuery for perm:allow/deny,
	// Feishu onCardAction, QQBot interaction button, bridge card_action).
	// The engine uses this flag to drop STALE callbacks silently when no
	// matching pending request exists, instead of letting the literal
	// "allow"/"deny" string reach the agent prompt stream. Plain text
	// "allow"/"deny" typed by a real user must NOT set this flag — they
	// continue to flow through the regular message handler.
	IsPermissionResponse bool
	// UserMessageTimeMs is the platform message creation time in Unix milliseconds
	// when known (e.g. Feishu im.message.message_received create_time). Used to
	// drop late redeliveries that reuse a new message_id but an older create_time
	// than a message already processed. Zero means unset (no ordering hint).
	UserMessageTimeMs int64
}

// EventType distinguishes different kinds of agent output.
type EventType string

const (
	EventHookRejected      EventType = "hook_rejected"      // Stop hook rejected the preceding assistant draft
	EventText              EventType = "text"               // intermediate or final text
	EventToolUse           EventType = "tool_use"           // tool invocation info
	EventToolResult        EventType = "tool_result"        // tool execution result
	EventResult            EventType = "result"             // final aggregated result
	EventError             EventType = "error"              // error occurred
	EventPermissionRequest EventType = "permission_request" // agent requests permission via stdio protocol
	EventThinking          EventType = "thinking"           // thinking/processing status
	EventSessionRecovery   EventType = "session_recovery"   // restoring a failed conversation without ending the user turn
)

// UserQuestion represents a structured question from AskUserQuestion.
type UserQuestion struct {
	Question    string               `json:"question"`
	Header      string               `json:"header"`
	Options     []UserQuestionOption `json:"options"`
	MultiSelect bool                 `json:"multiSelect"`
}

// UserQuestionOption is one choice in a UserQuestion.
type UserQuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// ThinkingKind distinguishes an observed reasoning item from intermediate
// text. Adapters without a structured item stream keep their text-based counts.
type ThinkingKind string

const (
	ThinkingItem ThinkingKind = "item" // a completed item, possibly without a readable summary
	ThinkingText ThinkingKind = "text" // text for legacy presentation, with no increment to the counter
)

// Event represents a single piece of agent output streamed back to the engine.
type Event struct {
	Type         EventType
	ThinkingKind ThinkingKind `json:"-"` // only used for EventThinking
	Content      string
	ToolName     string         // populated for EventToolUse, EventPermissionRequest
	ToolInput    string         // human-readable summary of tool input
	ToolInputRaw map[string]any // raw tool input (for EventPermissionRequest, used in allow response)
	ToolResult   string         // populated for EventToolResult
	ToolStatus   string         // optional status for EventToolResult (e.g. completed/failed)
	ToolExitCode *int           // optional exit code for EventToolResult
	ToolSuccess  *bool          // optional success flag for EventToolResult
	SessionID    string         // agent-managed session ID for conversation continuity
	RequestID    string         // unique request ID for EventPermissionRequest
	Questions    []UserQuestion // populated when ToolName == "AskUserQuestion"
	Done         bool
	Error        error
	Metadata     map[string]any // optional metadata from agent (e.g. compaction_continue)
	Synthetic    bool           // true if this is a synthetic/generated message (not from real user)

	// The consumer acknowledges the durable SessionID before recovery continues.
	RecoveryReady chan error `json:"-"`
	// Optional native submission checkpoint for a replacement conversation.
	// The engine durably adopts this before acknowledging RecoveryReady.
	RecoveryCheckpoint json.RawMessage `json:"-"`
	// RecoverySilent checkpoints an internal retry without a visible recovery notice.
	RecoverySilent bool `json:"-"`
}

func (e Event) countsAsThinking() bool {
	switch e.ThinkingKind {
	case ThinkingItem:
		return true
	case ThinkingText:
		return false
	default:
		return strings.TrimSpace(e.Content) != "" && !isEllipsisOnly(e.Content)
	}
}

// HistoryEntry is one turn in a conversation.
type HistoryEntry struct {
	Role      string    `json:"role"` // "user" or "assistant"
	Content   string    `json:"content"`
	Timestamp time.Time `json:"timestamp"`
}

// AgentSessionInfo describes one session as reported by the agent backend.
type AgentSessionInfo struct {
	ID           string
	Summary      string
	MessageCount int
	ModifiedAt   time.Time
	GitBranch    string
}
