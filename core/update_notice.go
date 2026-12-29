package core

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/timmyagentic/codex-on-lark/internal/updatechannel"
)

// Update notice: a daemon-side reminder that a newer release exists on the
// explicitly configured channel (Stable by default).
//
// Before this, every update surface was pull-only (`/upgrade`, the
// `check-update` CLI command, and the CLI usage-page hint), so a user running
// an old daemon would never learn that a newer version had shipped. The
// UpdateNotifier closes that gap: it periodically compares CurrentVersion
// against the newest GitHub release on that channel and, when one appears,
// sends one localized private notice to each project's explicit admin_from
// users. Recent chats, groups, and topics are never notification targets. A
// project/version is complete only when one pass reaches every administrator;
// after a partial failure the next pass deliberately retries the full list.

const (
	updateNoticeInitialDelay = 2 * time.Minute
	updateNoticeInterval     = 24 * time.Hour
	updateNoticeStateFile    = "update_notice.json"
)

// UpdateNotifier periodically checks its configured release channel and retries
// each project's full explicit-administrator list until one pass succeeds.
type UpdateNotifier struct {
	mu       sync.Mutex
	engines  map[string]*Engine
	order    []string // registration order for deterministic iteration
	dataDir  string
	notified map[string]string
	channel  updatechannel.Channel

	initialDelay time.Duration
	interval     time.Duration
	stopCh       chan struct{}
	stopOnce     sync.Once

	// checkFn is a test seam; production uses CheckForUpdate.
	checkFn func(currentVersion string) (*ReleaseInfo, error)
}

// NewUpdateNotifier creates a notifier whose once-per-version state persists
// under dataDir/run/update_notice.json.
func NewUpdateNotifier(dataDir string, configured ...string) *UpdateNotifier {
	channel := updatechannel.Stable
	if len(configured) > 0 {
		channel = updatechannel.Channel(configured[0]).Effective()
	}
	n := &UpdateNotifier{
		engines:      make(map[string]*Engine),
		dataDir:      dataDir,
		notified:     make(map[string]string),
		initialDelay: updateNoticeInitialDelay,
		interval:     updateNoticeInterval,
		stopCh:       make(chan struct{}),
		channel:      channel,
		checkFn: func(cur string) (*ReleaseInfo, error) {
			return CheckForUpdateInChannel(cur, channel)
		},
	}
	n.loadState()
	return n
}

// RegisterEngine adds a project engine as a notification target.
func (n *UpdateNotifier) RegisterEngine(name string, e *Engine) {
	if name == "" || e == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, exists := n.engines[name]; !exists {
		n.order = append(n.order, name)
	}
	n.engines[name] = e
}

// Start launches the periodic check loop. The first check runs after a short
// delay so platforms have connected and a fresh install is not greeted with
// network traffic during setup.
func (n *UpdateNotifier) Start() {
	go func() {
		initial := time.NewTimer(n.initialDelay)
		defer initial.Stop()
		select {
		case <-initial.C:
		case <-n.stopCh:
			return
		}
		n.CheckOnce()

		ticker := time.NewTicker(n.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				n.CheckOnce()
			case <-n.stopCh:
				return
			}
		}
	}()
}

// Stop terminates the check loop. Safe to call multiple times.
func (n *UpdateNotifier) Stop() {
	n.stopOnce.Do(func() { close(n.stopCh) })
}

// CheckOnce performs a single check-and-notify pass. Exposed for tests and
// callable independently of the Start loop.
func (n *UpdateNotifier) CheckOnce() {
	cur := CurrentVersion
	if cur == "" || cur == "dev" {
		return
	}
	release, err := n.checkFn(cur)
	if err != nil {
		slog.Debug("update notice: version check failed", "error", err)
		return
	}
	if release == nil || release.TagName == "" {
		return
	}

	if release.Channel == "" {
		release.Channel = string(n.channel)
	} else if release.Channel != string(n.channel) {
		slog.Warn("update notice: unexpected release channel")
		return
	}
	slog.Info("update notice: newer release available",
		"current", cur,
		"latest", release.TagName,
		"channel", n.channel,
	)

	n.mu.Lock()
	names := append([]string(nil), n.order...)
	n.mu.Unlock()

	changed := false
	for _, name := range names {
		n.mu.Lock()
		e := n.engines[name]
		already := updateNoticeAlreadyDelivered(n.notified[name], n.channel, release.TagName)
		n.mu.Unlock()
		if e == nil || already {
			continue
		}
		if !e.NotifyUpdateAvailable(release) {
			continue
		}
		n.mu.Lock()
		n.notified[name] = updateNoticeVersionKey(n.channel, release.TagName)
		n.mu.Unlock()
		changed = true
	}
	if changed {
		n.saveState()
	}
}

func updateNoticeVersionKey(channel updatechannel.Channel, tag string) string {
	return string(channel.Effective()) + ":" + tag
}

func updateNoticeAlreadyDelivered(stored string, channel updatechannel.Channel, tag string) bool {
	if stored == updateNoticeVersionKey(channel, tag) {
		return true
	}
	// v0.2.x stored stable tags without a channel prefix. Preserve that
	// once-only promise when upgrading an existing daemon.
	return channel.Effective() == updatechannel.Stable && stored == tag
}

func (n *UpdateNotifier) statePath() string {
	return filepath.Join(n.dataDir, "run", updateNoticeStateFile)
}

func (n *UpdateNotifier) loadState() {
	if n.dataDir == "" {
		return
	}
	data, err := os.ReadFile(n.statePath())
	if err != nil {
		return
	}
	state := make(map[string]string)
	if json.Unmarshal(data, &state) != nil {
		return
	}
	n.mu.Lock()
	n.notified = state
	n.mu.Unlock()
}

func (n *UpdateNotifier) saveState() {
	if n.dataDir == "" {
		return
	}
	n.mu.Lock()
	data, err := json.Marshal(n.notified)
	n.mu.Unlock()
	if err != nil {
		return
	}
	dir := filepath.Dir(n.statePath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		slog.Debug("update notice: mkdir failed", "dir", dir, "error", err)
		return
	}
	if err := os.WriteFile(n.statePath(), data, 0o644); err != nil {
		slog.Debug("update notice: persist failed", "error", err)
	}
}

// SetUpdateNoticeBinding pins reminders to the exact application, not a platform name.
func (e *Engine) SetUpdateNoticeBinding(binding string) {
	e.updateIntents.deliveryMu.Lock()
	defer e.updateIntents.deliveryMu.Unlock()
	e.setUpdateNoticeBindingLocked(binding)
}

// ReloadUpdateNotice refreshes the pair from disk under the same narrow lock
// as management edits. The callback may verify local access policy but must
// not perform network I/O or re-enter notice configuration.
func (e *Engine) ReloadUpdateNotice(read func() (string, string, error)) error {
	e.updateIntents.deliveryMu.Lock()
	defer e.updateIntents.deliveryMu.Unlock()
	if e.updateIntents.delivering {
		return errors.New("update reminder delivery in progress")
	}
	admins, binding, err := read()
	if err != nil {
		return err
	}
	e.SetAdminFrom(admins)
	e.setUpdateNoticeBindingLocked(binding)
	return nil
}

func (e *Engine) setUpdateNoticeBindingLocked(binding string) {
	e.updateServiceMu.Lock()
	defer e.updateServiceMu.Unlock()
	if e.updateNoticeBinding == binding {
		return
	}
	e.updateNoticeBinding = binding
	// A previously delivered shortcut must not outlive a binding change.
	s := &e.updateIntents
	s.mu.Lock()
	defer s.mu.Unlock()
	s.directCards = nil
	for key := range s.noticeAt {
		if strings.HasPrefix(key, "direct-user:") {
			delete(s.noticeAt, key)
		}
	}
}

func (e *Engine) noticeBinding() string {
	e.updateServiceMu.Lock()
	defer e.updateServiceMu.Unlock()
	return e.updateNoticeBinding
}

func (e *Engine) explicitAdminUserIDs() []string {
	e.userRolesMu.RLock()
	raw := e.adminFrom
	e.userRolesMu.RUnlock()
	seen := make(map[string]struct{})
	users := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		userID := strings.TrimSpace(part)
		if userID == "*" {
			return nil
		}
		if userID == "" {
			continue
		}
		key := strings.ToLower(userID)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		users = append(users, userID)
	}
	sort.Slice(users, func(i, j int) bool {
		return strings.ToLower(users[i]) < strings.ToLower(users[j])
	})
	return users
}

type noticeSender struct {
	platform Platform
	sender   DirectUserSender
	binding  string
}

func (e *Engine) noticeSenders() []noticeSender {
	e.platformLifecycleMu.Lock()
	platforms := append([]Platform(nil), e.platforms...)
	e.platformLifecycleMu.Unlock()
	var senders []noticeSender
	for _, p := range platforms {
		sender, ok := p.(DirectUserSender)
		if !ok {
			continue
		}
		senders = append(senders, noticeSender{p, sender, updateBindingFingerprint(p)})
	}
	return senders
}

// Sending, display, and edits must agree on one exact sender. Never filter by
// health before resolving: an offline bot must not redirect to another bot.
func selectNoticeSender(senders []noticeSender, binding string) (noticeSender, string) {
	var selected noticeSender
	for _, candidate := range senders {
		if binding != "" && candidate.binding != binding {
			continue
		}
		if selected.sender != nil {
			return noticeSender{}, "ambiguous"
		}
		selected = candidate
	}
	if selected.sender == nil {
		if binding != "" {
			return selected, "missing_binding"
		}
		return selected, "unsupported"
	}
	return selected, ""
}

func (e *Engine) directUserNoticePlatform() (Platform, DirectUserSender, bool) {
	selected, reason := selectNoticeSender(e.noticeSenders(), e.noticeBinding())
	return selected.platform, selected.sender, reason == ""
}

type updateNoticeTarget struct {
	userID   string
	platform Platform
	sender   DirectUserSender
}

func (e *Engine) updateNoticeTargets() []updateNoticeTarget {
	admins := e.explicitAdminUserIDs()
	if len(admins) == 0 {
		slog.Debug("update notice: no explicit admin_from private target", "project", e.name)
		return nil
	}
	platform, sender, ok := e.directUserNoticePlatform()
	if !ok {
		slog.Debug("update notice: direct-user platform is missing or ambiguous", "project", e.name)
		return nil
	}
	targets := make([]updateNoticeTarget, 0, len(admins))
	for _, userID := range admins {
		targets = append(targets, updateNoticeTarget{
			userID: userID, platform: platform, sender: sender,
		})
	}
	return targets
}

// NotifyUpdateAvailable sends one localized update notice to every explicit
// admin_from user through exactly one platform that supports private direct
// delivery. It never borrows a recent chat/session target. Returns true only
// when every configured admin received the notice. A partial failure leaves
// the project/version unfinished, so the next notifier pass retries every
// explicit administrator rather than maintaining per-recipient state.
//
// Private cards offer review or direct installation of the advertised release.
// A plain "更新" reply still opens review before installation.
func (e *Engine) NotifyUpdateAvailable(release *ReleaseInfo) bool {
	if release == nil || release.TagName == "" {
		return false
	}
	channel, valid := updatechannel.Parse(release.Channel)
	if !valid {
		return false
	}
	// Keep the target pair stable without holding a mutex during network I/O.
	s := &e.updateIntents
	s.deliveryMu.Lock()
	if s.delivering {
		s.deliveryMu.Unlock()
		return false
	}
	s.delivering = true
	s.deliveryMu.Unlock()
	defer func() {
		s.deliveryMu.Lock()
		s.delivering = false
		s.deliveryMu.Unlock()
	}()
	targets := e.updateNoticeTargets()
	if len(targets) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(e.ctx, 45*time.Second)
	defer cancel()
	text := e.i18n.Tf(MsgUpdateNoticeAvailable, release.TagName, channel, CurrentVersion)
	delivered := 0
	for _, target := range targets {
		if ctx.Err() != nil || !e.isAdmin(target.userID) {
			return false
		}
		shortcut, err := e.sendUpdateNoticeTarget(ctx, target, *release, channel, text)
		if err != nil {
			slog.Debug("update notice: admin private send failed",
				"project", e.name, "platform", target.platform.Name())
			continue
		}
		e.updateIntents.recordDirectNotice(platformToolBindingKey(target.platform), target.userID, shortcut)
		delivered++
	}
	if delivered != len(targets) {
		slog.Debug("update notice: partial admin delivery",
			"project", e.name, "delivered", delivered, "expected", len(targets),
			"retry", "all explicit admins")
		return false
	}
	slog.Info("update notice: delivered to explicit admins",
		"project", e.name, "platform", targets[0].platform.Name(), "count", delivered)
	return true
}

func (e *Engine) updateNoticeCard(release ReleaseInfo, channel updatechannel.Channel, id string) *Card {
	lang := e.i18n.CurrentLang()
	command := "cmd:/upgrade " + string(channel)
	buttons := []CardButton{
		DefaultBtn(e.i18n.T(MsgUpdateBtnNow), command),
		PrimaryBtn(e.i18n.T(MsgUpdateBtnDirect), command+" direct "+id),
	}
	details := releaseNotesLink(release, e.i18n.T(MsgUpdateDetails))
	if details == "" {
		buttons = append(buttons, DefaultBtn(e.i18n.T(MsgUpdateDetails), "nav:/upgrade"))
	}
	return NewCard().
		Markdown(e.i18n.Tf(MsgUpdateNoticeAvailableAction, release.TagName, channel, CurrentVersion)).
		Markdown(updateSummary(release.Body, lang)).
		Markdown(updateImportantNotes(release.Body, lang)).
		Markdown(e.i18n.T(MsgUpdateImpact)).
		Buttons(buttons...).Markdown(details).Note(e.i18n.T(MsgUpdateHintReplyUpdate)).Build()
}

// Only the last successfully delivered card per recipient can skip review.
// Consuming its ID before checking also covers delayed callbacks after cancel.
type directUpdateCard struct {
	id, tag string
	channel updatechannel.Channel
}

func (s *updateIntentState) recordDirectNotice(platform, userID string, card directUpdateCard) {
	key := directUpdateNoticeKey(platform, userID)
	s.recordNotice(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	if card.id == "" {
		delete(s.directCards, key)
		return
	}
	if s.directCards == nil {
		s.directCards = make(map[string]directUpdateCard)
	}
	s.directCards[key] = card
}

func (s *updateIntentState) takeDirectCard(platform, userID string, channel updatechannel.Channel, id string) string {
	key := directUpdateNoticeKey(platform, userID)
	s.mu.Lock()
	defer s.mu.Unlock()
	card, ok := s.directCards[key]
	if !ok || card.channel != channel || card.id != id || time.Since(s.noticeAt[key]) >= updateNoticeConsentTTL {
		return ""
	}
	delete(s.directCards, key)
	return card.tag
}

func (e *Engine) sendUpdateNoticeTarget(ctx context.Context, target updateNoticeTarget, release ReleaseInfo, channel updatechannel.Channel, text string) (directUpdateCard, error) {
	if cards, ok := target.platform.(DirectUserCardSender); ok {
		id, err := newPendingActionToken()
		if err != nil {
			return directUpdateCard{}, err
		}
		card := e.updateNoticeCard(release, channel, id)
		if err := cards.SendDirectUserCard(ctx, target.userID, e.renderCardForPlatform(target.platform, card)); err == nil {
			return directUpdateCard{id: id, tag: release.TagName, channel: channel}, nil
		}
	}
	return directUpdateCard{}, target.sender.SendDirectUser(ctx, target.userID, text)
}

// notifyMostRecentSessionFn invokes deliver for candidates ordered by recent
// user activity until one succeeds. It returns the receiving session key so
// callers can associate follow-up state with that conversation.
func (e *Engine) notifyMostRecentSessionFn(logTag string, deliver func(string, Platform, any) error) (string, bool) {
	sessions := e.sessions.AllSessions()
	idToKey, _ := e.sessions.SessionKeyMap()
	type candidate struct {
		key      string
		lastSeen time.Time
	}
	seen := make(map[string]time.Time)
	for _, s := range sessions {
		key := idToKey[s.ID]
		if key == "" {
			continue
		}
		last := s.GetLastUserActivity()
		if last.IsZero() {
			last = s.UpdatedAt
		}
		if last.After(seen[key]) {
			seen[key] = last
		}
	}
	candidates := make([]candidate, 0, len(seen))
	for key, last := range seen {
		candidates = append(candidates, candidate{key: key, lastSeen: last})
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].lastSeen.After(candidates[j].lastSeen)
	})

	for _, c := range candidates {
		platformName := ""
		if idx := strings.Index(c.key, ":"); idx > 0 {
			platformName = c.key[:idx]
		}
		var target Platform
		for _, p := range e.platforms {
			if p.Name() == platformName {
				target = p
				break
			}
		}
		if target == nil {
			continue
		}
		replyCtx, err := e.reconstructReplyContext(target, c.key)
		if err != nil {
			slog.Debug(logTag+": reconstruct reply context failed",
				"session_key", c.key, "error", err)
			continue
		}
		if err := deliver(c.key, target, replyCtx); err != nil {
			slog.Debug(logTag+": send failed", "session_key", c.key, "error", err)
			continue
		}
		slog.Info(logTag+": delivered",
			"project", e.name,
			"session_key", c.key,
		)
		return c.key, true
	}
	return "", false
}
