package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/timmyagentic/cc-connect-next/core"
)

// An explicit allow_chat policy. A missing value or a normal chat allowlist
// must never start collecting approvals on an existing installation.
type groupConsent struct {
	mu            sync.Mutex
	project, path string
	approved      map[string]bool
	pending       map[string]*groupRequest // one outstanding question per group
	directChat    string
}

type groupRequest struct {
	owner, trigger, receipt, directChat string
	label                               string
	lang                                core.Language
	expires                             time.Time
	resume                              func()
}

const (
	groupAccept     = "group:accept"
	groupDecline    = "group:decline"
	groupRequestTTL = 5 * time.Minute
)

func validateGroupConsentOwner(opts map[string]any) error {
	mode, _ := opts["allow_chat"].(string)
	if strings.TrimSpace(mode) != "confirm" {
		return nil
	}
	owner, _ := opts["allow_from"].(string)
	owner = strings.TrimSpace(owner)
	if owner == "pair" || strings.HasPrefix(owner, "pair:") || (strings.HasPrefix(owner, "ou_") && len(owner) > 3 && isValidFeishuLookupID(owner)) {
		return nil
	}
	return fmt.Errorf("allow_chat=confirm requires a single paired owner")
}

func (p *Platform) configureGroupConsent(opts map[string]any) error {
	if strings.TrimSpace(p.allowChat) != "confirm" {
		return nil
	}
	dir, _ := opts["cc_data_dir"].(string)
	project, _ := opts["cc_project"].(string)
	if dir == "" || project == "" {
		return fmt.Errorf("allow_chat=confirm requires injected cc_data_dir and cc_project")
	}
	// Separate grants if the app, project or scope of shared history changes.
	// Only opaque owner/group pairs persist. No message body or pending
	// decision survives restart.
	scope := completionNotificationID(project, p.platformName, p.appID, p.domain,
		fmt.Sprint(p.groupContext.enabled), fmt.Sprint(p.groupContext.includePeerBots))
	g := &groupConsent{project: project, path: filepath.Join(dir, "feishu-group-consents", scope+".json"),
		approved: map[string]bool{}, pending: map[string]*groupRequest{}}
	if data, err := os.ReadFile(g.path); err == nil {
		if err := json.Unmarshal(data, &g.approved); err != nil || g.approved == nil {
			return fmt.Errorf("invalid group consent store")
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read group consent: %w", err)
	}
	p.groupConsent = g
	return nil
}

func (p *Platform) consentOwner(id string) bool {
	return p.groupConsent != nil && p.boundProjectName() == p.groupConsent.project &&
		strings.HasPrefix(id, "ou_") && len(id) > 3 && isValidFeishuLookupID(id) &&
		strings.TrimSpace(p.effectiveAllowFrom()) == id
}

func (p *Platform) allowsChat(chatID string) bool {
	g := p.groupConsent
	if g == nil {
		return core.AllowList(p.allowChat, chatID)
	}
	owner := strings.TrimSpace(p.effectiveAllowFrom())
	if !p.consentOwner(owner) {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.approved[completionNotificationID(owner, chatID)]
}

// Called before any history lookup, media download or Agent delivery.
// Retain only the original in-memory dispatch, never the message on disk.
func (p *Platform) requestGroupConsent(owner, chatID, trigger, content string, resume func()) {
	g := p.groupConsent
	g.mu.Lock()
	defer g.mu.Unlock()
	if !p.consentOwner(owner) || p.isMessageRecalled(trigger) {
		return
	}
	if prior := g.pending[chatID]; prior != nil && (prior.trigger == trigger || prior.resume != nil) {
		return
	}
	if g.approved[completionNotificationID(owner, chatID)] {
		resume()
		return
	}
	q := &groupRequest{owner: owner, trigger: trigger, lang: core.DetectLanguage(content),
		expires: time.Now().Add(groupRequestTTL), resume: resume}
	g.pending[chatID] = q
	time.AfterFunc(groupRequestTTL, func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if live := g.pending[chatID]; live != nil && live.trigger == trigger {
			delete(g.pending, chatID)
		}
	})
	go p.sendGroupConsent(chatID, q)
}

func (p *Platform) sendGroupConsent(group string, q *groupRequest) {
	g := p.groupConsent
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	i := core.NewI18n(q.lang)
	name := completionNotificationText(p.resolveChatNameContext(ctx, group), 80)
	title := i.Tf(core.MsgGroupConsentTitle, g.project, name)
	scope := i.T(core.MsgGroupConsentScope)
	if p.groupContext.enabled {
		scope += "\n" + i.T(core.MsgGroupConsentHistory)
	}
	approve, decline := i.T(core.MsgGroupConsentAllow), i.T(core.MsgGroupConsentDeny)
	hint := i.Tf(core.MsgGroupConsentReply, approve, decline)
	kind := larkim.MsgTypeInteractive
	var data []byte
	var err error
	if p.useInteractiveCard {
		card := core.NewCard().Title(title, "blue").Markdown(scope).Buttons(
			core.Btn(approve, "primary", groupAccept), core.Btn(decline, "default", groupDecline)).Note(hint).Build()
		payload := p.renderBoundCardMap(card, "", q.owner)
		payload["config"] = map[string]any{"enable_forward": false, "enable_forward_interaction": false}
		data, err = json.Marshal(payload)
	} else {
		kind = larkim.MsgTypeText
		data, err = json.Marshal(map[string]string{"text": strings.Join([]string{title, scope, hint}, "\n")})
	}
	var receipt *larkim.CreateMessageRespData
	if err == nil && p.consentOwner(q.owner) && !p.isMessageRecalled(q.trigger) {
		receipt, err = p.createMessageReceipt(ctx, q.owner, larkim.CreateMessageV1ReceiveIDTypeOpenId,
			kind, string(data), "send group confirmation", completionNotificationID(g.project, q.owner, q.trigger))
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending[group] != q {
		return
	}
	if err != nil || receipt == nil || stringValue(receipt.MessageId) == "" || stringValue(receipt.ChatId) == "" {
		delete(g.pending, group)
		slog.Warn(p.tag() + ": private group confirmation unavailable; group remains disabled")
		return
	}
	q.receipt, q.directChat = stringValue(receipt.MessageId), stringValue(receipt.ChatId)
	q.label = g.project + " · " + name
}

// Both paths require the exact private message returned by the send API.
// The target group and original request come only from our pending entry.
func (q *groupRequest) matches(user, chatID, group string) bool {
	return q.owner == user && chatID != "" && chatID != group && q.directChat == chatID
}

// Caller holds groupConsent.mu. Drop the dispatch reference immediately,
// but remember the receipt through its TTL to swallow duplicate text replies.
func (p *Platform) finishGroupConsent(group string, q *groupRequest, accept bool) core.MsgKey {
	g := p.groupConsent
	resume := q.resume
	q.resume = nil
	if resume == nil || !time.Now().Before(q.expires) || p.isMessageRecalled(q.trigger) || p.isMessageRecalled(q.receipt) {
		return core.MsgGroupConsentExpired
	}
	if !accept {
		return core.MsgGroupConsentDenied
	}
	key := completionNotificationID(q.owner, group)
	g.approved[key] = true
	if err := g.save(); err != nil {
		delete(g.approved, key)
		slog.Error(p.tag()+": persist group consent failed", "error", err)
		return core.MsgGroupConsentFailed
	}
	// Reserve inbound order before releasing the grant to later messages.
	resume()
	return core.MsgGroupConsentApproved
}

func (g *groupConsent) save() error {
	if err := os.MkdirAll(filepath.Dir(g.path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(g.approved)
	if err != nil {
		return err
	}
	return core.AtomicWriteFile(g.path, data, 0600)
}

func (p *Platform) onGroupConsentAction(action *callback.CallBackAction, user, chatID, messageID string) *callback.CardActionTriggerResponse {
	if !p.useInteractiveCard || action.Tag != "button" || !p.consentOwner(user) || !p.isBoundDirectUserCardAction(action.Value, user) {
		return nil
	}
	g := p.groupConsent
	g.mu.Lock()
	defer g.mu.Unlock()
	for group, q := range g.pending {
		if messageID == "" || q.receipt != messageID || !q.matches(user, chatID, group) {
			continue
		}
		key := p.finishGroupConsent(group, q, action.Value["action"] == groupAccept)
		if key == core.MsgGroupConsentExpired || key == core.MsgGroupConsentFailed {
			return cardHookToast(key, "error")
		}
		color := "grey"
		if key == core.MsgGroupConsentApproved {
			color = "green"
		}
		card := core.NewCard().Title(core.NewI18n(q.lang).T(key), color).Note(q.label).Build()
		return &callback.CardActionTriggerResponse{Card: &callback.Card{Type: "raw", Data: p.renderBoundCardMap(card, "", user)}}
	}
	return cardHookToast(core.MsgGroupConsentExpired, "error")
}

// A native reply to the exact private prompt also works when card callbacks
// aren't available. Consume it before shared WebSocket fan-out so it can't
// become a prompt in another project or a second task in the private chat.
func (p *Platform) quotedGroupDecision(event *larkim.P2MessageReceiveV1) bool {
	g := p.groupConsent
	if g == nil || event == nil || event.Event == nil {
		return false
	}
	msg, sender := event.Event.Message, event.Event.Sender
	if msg == nil || sender == nil || sender.SenderId == nil || stringValue(msg.ChatType) != "p2p" ||
		stringValue(msg.ParentId) == "" || stringValue(sender.SenderType) != "user" {
		return false
	}
	id, user := stringValue(msg.MessageId), stringValue(sender.SenderId.OpenId)
	chat, receipt := stringValue(msg.ChatId), stringValue(msg.ParentId)
	g.mu.Lock()
	defer g.mu.Unlock()
	for group, q := range g.pending {
		if q.receipt != receipt {
			continue
		}
		if q.resume == nil || id == "" || p.isMessageRecalled(id) || !p.consentOwner(user) || !q.matches(user, chat, group) || p.dedup.IsDuplicate(id) {
			return true
		}
		var answer struct{ Text string }
		if stringValue(msg.MessageType) != "text" || json.Unmarshal([]byte(stringValue(msg.Content)), &answer) != nil {
			return true
		}
		i := core.NewI18n(q.lang)
		response := i.Tf(core.MsgGroupConsentReply, i.T(core.MsgGroupConsentAllow), i.T(core.MsgGroupConsentDeny))
		switch strings.TrimSpace(answer.Text) {
		case i.T(core.MsgGroupConsentAllow):
			response = i.T(p.finishGroupConsent(group, q, true))
		case i.T(core.MsgGroupConsentDeny):
			response = i.T(p.finishGroupConsent(group, q, false))
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := p.SendDirectUser(ctx, user, response); err != nil {
				slog.Warn(p.tag() + ": could not deliver group confirmation result")
			}
		}()
		return true
	}
	return false
}
