package feishu

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/timmyagentic/cc-connect-next/core"
)

var _ core.DirectWelcomeSource = (*Platform)(nil)
var _ core.DirectWelcomeSource = (*interactivePlatform)(nil)

// firstDMStore tracks users who have already received an automatic first-DM
// welcome or have already interacted in a private chat with this project.
//
// When dataDir is configured, each user gets one O(1) hashed marker file under
// <dataDir>/feishu-first-dm/<scopeHash>/<userHash> created atomically with
// O_CREATE|O_EXCL (mode 0600). Only salted hashes are stored on disk — never
// raw user IDs, chat IDs, message text, or credentials.
type firstDMStore struct {
	mu      sync.Mutex
	seen    map[string]struct{}
	cancels map[string]context.CancelFunc
}

func newFirstDMStore() *firstDMStore {
	return &firstDMStore{
		seen:    make(map[string]struct{}),
		cancels: make(map[string]context.CancelFunc),
	}
}

func (p *Platform) SetDirectWelcomeCallbacks(cb core.DirectWelcomeCallbacks) {
	p.mu.Lock()
	p.firstDMCallbacks = cb
	p.mu.Unlock()
}

func (p *Platform) getDirectWelcomeCallbacks() core.DirectWelcomeCallbacks {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.firstDMCallbacks
}

func (p *Platform) isStopped() bool {
	p.firstDMRunMu.Lock()
	defer p.firstDMRunMu.Unlock()
	return p.stopped
}

func (p *Platform) firstDMStoreInstance() *firstDMStore {
	p.mu.Lock()
	if p.firstDM == nil {
		p.firstDM = newFirstDMStore()
	}
	store := p.firstDM
	p.mu.Unlock()
	return store
}

func (p *Platform) firstDMEventDedupInstance() *core.MessageDedup {
	p.mu.Lock()
	if p.firstDMEventDedup == nil {
		p.firstDMEventDedup = &core.MessageDedup{}
	}
	dedup := p.firstDMEventDedup
	p.mu.Unlock()
	return dedup
}

func (p *Platform) firstDMScopeParts() (project, platformName, domain, appID string) {
	project = p.boundProjectName()
	platformName = p.platformName
	if platformName == "" {
		platformName = "feishu"
	}
	return project, platformName, p.domain, p.appID
}

func (p *Platform) firstDMUserKey(userID string) string {
	project, platformName, domain, appID := p.firstDMScopeParts()
	return completionNotificationID(project, platformName, domain, appID, strings.TrimSpace(userID))
}

func (p *Platform) firstDMMarkerPath(userID string) string {
	if strings.TrimSpace(p.dataDir) == "" {
		return ""
	}
	project, platformName, domain, appID := p.firstDMScopeParts()
	scope := completionNotificationID(project, platformName, domain, appID)
	return filepath.Join(p.dataDir, "feishu-first-dm", scope, p.firstDMUserKey(userID))
}

// tryClaimFirstDMMarker atomically claims durable dedup for userID BEFORE any
// automatic welcome is sent. Returns (true, nil) only when this call owns the
// first claim; returns (false, nil) if already seen; returns (false, err) if
// durable storage failed so callers fail closed without sending.
func (p *Platform) tryClaimFirstDMMarker(userID string) (claimed bool, err error) {
	store := p.firstDMStoreInstance()
	key := p.firstDMUserKey(userID)
	path := p.firstDMMarkerPath(userID)

	store.mu.Lock()
	defer store.mu.Unlock()
	if _, exists := store.seen[key]; exists {
		return false, nil
	}
	if path != "" {
		created, err := createFirstDMMarkerFile(path)
		if err != nil {
			return false, err
		}
		store.seen[key] = struct{}{}
		return created, nil
	}
	store.seen[key] = struct{}{}
	return true, nil
}

func (p *Platform) isFirstDMClaimed(userID string) (claimed bool, err error) {
	store := p.firstDMStoreInstance()
	key := p.firstDMUserKey(userID)
	path := p.firstDMMarkerPath(userID)

	store.mu.Lock()
	defer store.mu.Unlock()
	if _, exists := store.seen[key]; exists {
		return true, nil
	}
	if path == "" {
		return false, nil
	}
	_, statErr := os.Stat(path)
	if statErr == nil {
		store.seen[key] = struct{}{}
		return true, nil
	}
	if os.IsNotExist(statErr) {
		return false, nil
	}
	return false, statErr
}

func createFirstDMMarkerFile(path string) (created bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return false, nil
		}
		return false, err
	}
	if closeErr := f.Close(); closeErr != nil {
		_ = os.Remove(path)
		return false, closeErr
	}
	return true, nil
}

func (p *Platform) registerFirstDMCancel(userID string, cancel context.CancelFunc) {
	store := p.firstDMStoreInstance()
	key := p.firstDMUserKey(userID)
	store.mu.Lock()
	store.cancels[key] = cancel
	store.mu.Unlock()
}

func (p *Platform) clearFirstDMCancel(userID string) {
	store := p.firstDMStoreInstance()
	key := p.firstDMUserKey(userID)
	store.mu.Lock()
	delete(store.cancels, key)
	store.mu.Unlock()
}

func (p *Platform) cancelAllFirstDMWelcomes() {
	store := p.firstDMStoreInstance()
	store.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(store.cancels))
	for k, cancel := range store.cancels {
		cancels = append(cancels, cancel)
		delete(store.cancels, k)
	}
	store.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// markFirstDMEngaged records in-memory engagement immediately (O(1), no disk
// I/O on the inbound message hot path), cancels any in-flight automatic welcome
// waiting on outgoing rate limits, and persists the single O(1) marker file
// asynchronously so temporary storage failures never block real messages.
func (p *Platform) markFirstDMEngaged(userID string) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return
	}
	store := p.firstDMStoreInstance()
	key := p.firstDMUserKey(userID)
	store.mu.Lock()
	_, already := store.seen[key]
	store.seen[key] = struct{}{}
	cancel := store.cancels[key]
	delete(store.cancels, key)
	store.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if already {
		return
	}
	path := p.firstDMMarkerPath(userID)
	if path == "" {
		return
	}
	p.firstDMRunMu.Lock()
	if p.stopped {
		p.firstDMRunMu.Unlock()
		return
	}
	p.firstDMWG.Add(1)
	p.firstDMRunMu.Unlock()
	go func() {
		defer p.firstDMWG.Done()
		if _, err := createFirstDMMarkerFile(path); err != nil {
			slog.Warn(p.tag()+": persist first-dm engagement marker failed", "error", err)
		}
	}()
}

func (p *Platform) firstDMCoordLock() *sync.Mutex {
	if p.sharedGroup != nil {
		return &p.sharedGroup.firstDMMu
	}
	return &p.firstDMSingleMu
}

func (p *Platform) makeDirectSessionKey(chatID, userID string) string {
	chatType := "p2p"
	return p.makeSessionKey(&larkim.EventMessage{ChatType: &chatType}, chatID, userID)
}

// authorizedP2PSiblings returns all non-stopped sibling platforms sharing this
// connection that accept private chats from userID.
func (p *Platform) authorizedP2PSiblings(userID string) []*Platform {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil
	}
	candidates := []*Platform{p}
	if p.sharedGroup != nil {
		candidates = p.sharedGroup.allPlatforms()
	}
	siblings := make([]*Platform, 0, len(candidates))
	for _, c := range candidates {
		if c == nil || c.groupOnly || c.isStopped() {
			continue
		}
		if botID := c.getBotOpenID(); botID != "" && strings.EqualFold(botID, userID) {
			continue
		}
		if !core.AllowList(c.allowFrom, userID) {
			continue
		}
		siblings = append(siblings, c)
	}
	sort.Slice(siblings, func(i, j int) bool {
		pi, pj := siblings[i].boundProjectName(), siblings[j].boundProjectName()
		if pi != pj {
			return pi < pj
		}
		if siblings[i].platformName != siblings[j].platformName {
			return siblings[i].platformName < siblings[j].platformName
		}
		return siblings[i].appID < siblings[j].appID
	})
	return siblings
}

func (p *Platform) onSharedP2PChatEntered(ctx context.Context, event *larkim.P2ChatAccessEventBotP2pChatEnteredV1) error {
	if event == nil || event.Event == nil {
		return nil
	}
	if event.EventV2Base != nil && event.EventV2Base.Header != nil {
		if appID := strings.TrimSpace(event.EventV2Base.Header.AppID); appID != "" && p.appID != "" && appID != p.appID {
			slog.Debug(p.tag() + ": ignoring bot_p2p_chat_entered for mismatched app_id")
			return nil
		}
		if createTime := strings.TrimSpace(event.EventV2Base.Header.CreateTime); createTime != "" {
			if ms, err := strconv.ParseInt(createTime, 10, 64); err == nil && ms > 0 {
				if core.IsOldMessage(time.Unix(ms/1000, (ms%1000)*int64(time.Millisecond))) {
					slog.Debug(p.tag()+": ignoring stale bot_p2p_chat_entered event", "create_time", createTime)
					return nil
				}
			}
		}
		if eventID := strings.TrimSpace(event.EventV2Base.Header.EventID); eventID != "" {
			if p.firstDMEventDedupInstance().IsDuplicate("p2p_entered:" + eventID) {
				slog.Debug(p.tag()+": duplicate bot_p2p_chat_entered ignored", "event_id", eventID)
				return nil
			}
		}
	}

	chatID := strings.TrimSpace(stringValue(event.Event.ChatId))
	userID := strings.TrimSpace(userIDFromEvent(event.Event.OperatorId))
	if chatID == "" || userID == "" {
		return nil
	}

	p2pSiblings := p.authorizedP2PSiblings(userID)
	if len(p2pSiblings) == 0 {
		return nil
	}

	hasVisibleHistory := strings.TrimSpace(stringValue(event.Event.LastMessageId)) != "" ||
		strings.TrimSpace(stringValue(event.Event.LastMessageCreateTime)) != ""
	if hasVisibleHistory {
		slog.Debug(p.tag()+": returning user entered p2p chat; suppressing first-dm welcome", "user", userID)
		for _, sibling := range p2pSiblings {
			sibling.markFirstDMEngaged(userID)
		}
		return nil
	}

	p.triggerFirstDMWelcome(p2pSiblings, chatID, userID, "bot_p2p_chat_entered")
	return nil
}

func (p *Platform) onSharedP1P2PChatCreated(ctx context.Context, event *larkim.P1P2PChatCreatedV1) error {
	if event == nil || event.Event == nil {
		return nil
	}
	if event.EventBase != nil {
		if ts := strings.TrimSpace(event.EventBase.Ts); ts != "" {
			if sec, err := strconv.ParseFloat(ts, 64); err == nil && !math.IsNaN(sec) && !math.IsInf(sec, 0) && sec > 0 {
				secInt := int64(sec)
				nsec := int64((sec - float64(secInt)) * float64(time.Second))
				if core.IsOldMessage(time.Unix(secInt, nsec)) {
					slog.Debug(p.tag()+": ignoring stale p2p_chat_create event", "ts", ts)
					return nil
				}
			}
		}
		if uuid := strings.TrimSpace(event.EventBase.UUID); uuid != "" {
			if p.firstDMEventDedupInstance().IsDuplicate("p2p_created:" + uuid) {
				slog.Debug(p.tag()+": duplicate p2p_chat_create ignored", "uuid", uuid)
				return nil
			}
		}
	}

	if appID := strings.TrimSpace(event.Event.AppID); appID != "" && p.appID != "" && appID != p.appID {
		return nil
	}
	chatID := strings.TrimSpace(event.Event.ChatID)
	user := event.Event.User
	op := event.Event.Operator
	if chatID == "" || user == nil || op == nil {
		return nil
	}

	userOpenID, userUserID := strings.TrimSpace(user.OpenId), strings.TrimSpace(user.UserId)
	userID := userOpenID
	if userID == "" {
		userID = userUserID
	}
	opOpenID, opUserID := strings.TrimSpace(op.OpenId), strings.TrimSpace(op.UserId)
	if userID == "" || (opOpenID == "" && opUserID == "") || !p1OperatorMatchesUser(userOpenID, userUserID, opOpenID, opUserID) {
		return nil
	}

	p2pSiblings := p.authorizedP2PSiblings(userID)
	if len(p2pSiblings) == 0 {
		return nil
	}
	for _, sibling := range p2pSiblings {
		if botID := sibling.getBotOpenID(); botID != "" && strings.EqualFold(botID, opOpenID) {
			return nil
		}
	}

	p.triggerFirstDMWelcome(p2pSiblings, chatID, userID, "p2p_chat_create")
	return nil
}

func p1OperatorMatchesUser(userOpenID, userUserID, opOpenID, opUserID string) bool {
	if opOpenID != "" && userOpenID != "" {
		return strings.EqualFold(opOpenID, userOpenID)
	}
	if opUserID != "" && userUserID != "" {
		return strings.EqualFold(opUserID, userUserID)
	}
	return false
}

func (p *Platform) triggerFirstDMWelcome(p2pSiblings []*Platform, chatID, userID, source string) {
	ambiguous := len(p2pSiblings) > 1

	welcomeEligible := make([]*Platform, 0, len(p2pSiblings))
	for _, sibling := range p2pSiblings {
		cb := sibling.getDirectWelcomeCallbacks()
		if cb.SendWelcome == nil {
			continue
		}
		if cb.WelcomeAllowed != nil && !cb.WelcomeAllowed(userID) {
			continue
		}
		welcomeEligible = append(welcomeEligible, sibling)
	}
	if len(welcomeEligible) == 0 {
		return
	}

	coordMu := p.firstDMCoordLock()
	coordMu.Lock()

	// Suppress automatic welcome if any authorized P2P project already saw this
	// user, has prior conversation history, or has unreadable dedup storage.
	for _, sibling := range p2pSiblings {
		claimed, err := sibling.isFirstDMClaimed(userID)
		if err != nil {
			slog.Warn(sibling.tag()+": first-dm state unavailable; skipping automatic welcome", "error", err)
			coordMu.Unlock()
			return
		}
		if claimed {
			coordMu.Unlock()
			return
		}
		cb := sibling.getDirectWelcomeCallbacks()
		if cb.HasPriorConversation != nil && cb.HasPriorConversation(sibling.makeDirectSessionKey(chatID, userID), chatID) {
			coordMu.Unlock()
			for _, s := range p2pSiblings {
				s.markFirstDMEngaged(userID)
			}
			return
		}
	}

	// Atomically persist durable dedup markers BEFORE sending so restarts,
	// concurrent events, and uncertain timeouts never produce duplicate welcomes.
	type claimedMarker struct {
		sibling *Platform
		path    string
	}
	claimedMarkers := make([]claimedMarker, 0, len(welcomeEligible))
	rollbackClaimed := func() {
		for _, m := range claimedMarkers {
			if m.path != "" {
				_ = os.Remove(m.path)
			}
			store := m.sibling.firstDMStoreInstance()
			key := m.sibling.firstDMUserKey(userID)
			store.mu.Lock()
			delete(store.seen, key)
			store.mu.Unlock()
		}
	}
	for _, sibling := range welcomeEligible {
		created, err := sibling.tryClaimFirstDMMarker(userID)
		if err != nil {
			slog.Warn(sibling.tag()+": failed to persist first-dm dedup marker; skipping automatic welcome", "error", err)
			rollbackClaimed()
			coordMu.Unlock()
			return
		}
		if !created {
			rollbackClaimed()
			coordMu.Unlock()
			return
		}
		claimedMarkers = append(claimedMarkers, claimedMarker{
			sibling: sibling,
			path:    sibling.firstDMMarkerPath(userID),
		})
	}

	welcomeCtx, cancel := context.WithCancel(context.Background())
	for _, sibling := range p2pSiblings {
		sibling.registerFirstDMCancel(userID, cancel)
	}
	coordMu.Unlock()

	leader := welcomeEligible[0]
	leader.firstDMRunMu.Lock()
	if leader.stopped {
		leader.firstDMRunMu.Unlock()
		cancel()
		for _, sibling := range p2pSiblings {
			sibling.clearFirstDMCancel(userID)
		}
		return
	}
	leader.firstDMWG.Add(1)
	leader.firstDMRunMu.Unlock()

	go func() {
		defer leader.firstDMWG.Done()
		defer func() {
			cancel()
			for _, sibling := range p2pSiblings {
				sibling.clearFirstDMCancel(userID)
			}
		}()

		cb := leader.getDirectWelcomeCallbacks()
		if cb.SendWelcome == nil || welcomeCtx.Err() != nil {
			return
		}
		sessionKey := leader.makeDirectSessionKey(chatID, userID)
		ev := core.DirectWelcomeEvent{
			Context:           welcomeCtx,
			Platform:          leader.platformName,
			SessionKey:        sessionKey,
			ChannelKey:        chatID,
			UserID:            userID,
			ReplyCtx:          replyContext{chatID: chatID, sessionKey: sessionKey, directUserID: userID},
			AmbiguousProjects: ambiguous,
		}
		if err := cb.SendWelcome(leader.dispatchPlatform(), ev); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn(leader.tag()+": first-dm welcome delivery failed",
				"source", source, "project", leader.boundProjectName(), "error", err)
		}
	}()
}
