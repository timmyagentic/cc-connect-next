package core

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/timmyagentic/cc-connect-next/internal/updatechannel"
	"golang.org/x/mod/semver"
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
	}
	if release.Channel != string(n.channel) || (n.channel == updatechannel.Stable && (release.Prerelease || semver.Prerelease(release.TagName) != "")) {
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
		if e == nil || already || (e.transitionCheck != nil && IsProductTransition(release.TagName) && e.hasTransitionMarker("keep")) {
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

func (e *Engine) directUserNoticePlatform() (Platform, DirectUserSender, bool) {
	var platform Platform
	var sender DirectUserSender
	for _, candidate := range e.platforms {
		direct, ok := candidate.(DirectUserSender)
		if !ok {
			continue
		}
		if sender != nil {
			return nil, nil, false
		}
		platform = candidate
		sender = direct
	}
	return platform, sender, sender != nil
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
	targets := e.updateNoticeTargets()
	if len(targets) == 0 {
		return false
	}
	channel := updatechannel.Channel(release.Channel).Effective()
	text := e.i18n.Tf(MsgUpdateNoticeAvailable, release.TagName, channel, CurrentVersion)
	if e.isStableTransition(*release, channel) {
		text = strings.Join([]string{e.i18n.Tf(MsgBridgeRelease, release.TagName), e.i18n.T(MsgBridgeContinuity), e.i18n.T(MsgBridgeSwitch), e.i18n.T(MsgUpdateHintReplyUpdate)}, "\n")
	}
	delivered := 0
	for _, target := range targets {
		shortcut, err := e.sendUpdateNoticeTarget(target, *release, channel, text)
		if err != nil {
			slog.Debug("update notice: admin private send failed",
				"project", e.name, "platform", target.platform.Name(), "error", err)
			continue
		}
		e.updateIntents.recordDirectNotice(target.platform.Name(), target.userID, shortcut)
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
	if e.isStableTransition(release, channel) {
		return NewCard().Title(e.i18n.Tf(MsgBridgeRelease, release.TagName), "blue").
			Markdown(e.i18n.T(MsgBridgeContinuity)).
			Markdown(e.i18n.T(MsgBridgeSwitch)).
			Buttons(buttons...).Build()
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
	if !ok || card.channel != channel || card.id != id {
		return ""
	}
	delete(s.directCards, key)
	return card.tag
}

func (e *Engine) sendUpdateNoticeTarget(target updateNoticeTarget, release ReleaseInfo, channel updatechannel.Channel, text string) (directUpdateCard, error) {
	if cards, ok := target.platform.(DirectUserCardSender); ok {
		id, err := newPendingActionToken()
		if err != nil {
			return directUpdateCard{}, err
		}
		card := e.updateNoticeCard(release, channel, id)
		if err := cards.SendDirectUserCard(e.ctx, target.userID, e.renderCardForPlatform(target.platform, card)); err == nil {
			return directUpdateCard{id: id, tag: release.TagName, channel: channel}, nil
		}
	}
	return directUpdateCard{}, target.sender.SendDirectUser(e.ctx, target.userID, text)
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
