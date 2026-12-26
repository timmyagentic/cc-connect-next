package feishu

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/timmyagentic/cc-connect-next/core"
)

type ownerPairing struct {
	claim func(user, code string) error
	owner atomic.Pointer[string]
}

// SetOwnerPairing is wired by the process that owns the configuration. The
// adapter never reads the config file or stores the challenge.
func (p *Platform) SetOwnerPairing(claim func(user, code string) error) {
	p.pairing = &ownerPairing{claim: claim}
}

func (p *Platform) effectiveAllowFrom() string {
	if p.pairing != nil {
		if v := p.pairing.owner.Load(); v != nil {
			return *v
		}
	}
	return p.allowFrom
}

// One SDK event may reach several projects. Decide only after fan-out so
// a non-matching project cannot send a spurious failure for a successful task.
type pairingHint struct {
	platform      *Platform
	message, user string
	lang          core.Language
	key           core.MsgKey
	delivered     bool
	sharedPending bool
}

func (h *pairingHint) send() {
	if h.platform == nil || h.delivered {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		p := h.platform
		if p.isMessageRecalled(h.message) {
			return
		}
		text := core.NewI18n(h.lang).T(h.key)
		body, _ := json.Marshal(map[string]string{"text": text})
		_, err := p.createMessageToReceiveIDWithUUID(ctx, h.user, larkim.CreateMessageV1ReceiveIDTypeOpenId,
			larkim.MsgTypeText, string(body), "send private pairing hint", completionNotificationID("pair", h.message))
		if err != nil {
			slog.Warn(p.tag() + ": unable to deliver private pairing hint")
		}
	}()
}

var pairingCode = regexp.MustCompile(`^CCN-[A-Z0-9]{16}$`)
var pairingMarker = regexp.MustCompile(`(?i)CCN-[A-Z0-9]{16}`)
var pairingPrefix = regexp.MustCompile(`(?i)CCN-`)

func (p *Platform) pendingPairing() bool {
	return p.pairing != nil && p.pairing.owner.Load() == nil
}

// Keep the shared SDK event immutable. A challenge is accepted only from
// human DMs. A malformed, misplaced or replayed challenge is never a task.
func (p *Platform) pairPrivateTask(msg *larkim.EventMessage, sender *larkim.EventSender, hint *pairingHint) *larkim.EventMessage {
	pending := p.pendingPairing()
	raw := stringValue(msg.Content)
	var body struct {
		Text string `json:"text"`
	}
	if !pending && !hint.sharedPending && !pairingMarker.MatchString(raw) {
		return msg
	}
	if stringValue(msg.MessageType) == "text" {
		if json.Unmarshal([]byte(raw), &body) != nil {
			return nil
		}
	}
	text := strings.TrimSpace(body.Text)
	hasMarker := pairingMarker.MatchString(raw) || pairingMarker.MatchString(text)
	if pending || hint.sharedPending {
		hasMarker = hasMarker || pairingPrefix.MatchString(raw) || pairingPrefix.MatchString(text)
	}
	if !pending {
		if hasMarker {
			return nil
		}
		return msg
	}
	if p.groupOnly || stringValue(msg.ChatType) != "p2p" || sender == nil || sender.SenderId == nil ||
		stringValue(sender.SenderType) != "user" || stringValue(msg.MessageId) == "" || stringValue(msg.ChatId) == "" ||
		hint.key == core.MsgPairDone || hint.delivered {
		return nil
	}
	user := stringValue(sender.SenderId.OpenId)
	if !strings.HasPrefix(user, "ou_") || len(user) <= 3 || !isValidFeishuLookupID(user) || user == p.getBotOpenID() {
		return nil
	}
	lang := core.DetectLanguage(text)
	if p.platformName == "feishu" && (text == "" || pairingCode.MatchString(text)) {
		lang = core.LangChinese
	}
	hint.platform, hint.message, hint.user = p, stringValue(msg.MessageId), user
	hint.lang, hint.key = lang, core.MsgPairGuide
	if !hasMarker {
		return nil
	}
	hint.key = core.MsgPairRetry
	fields := strings.Fields(text)
	if len(fields) == 0 || !pairingCode.MatchString(fields[0]) {
		return nil
	}
	token := fields[0]
	body.Text = strings.TrimSpace(strings.TrimPrefix(text, token))
	if pairingPrefix.MatchString(body.Text) {
		return nil
	}
	if err := p.pairing.claim(user, token); err != nil {
		slog.Warn(p.tag() + ": private pairing was not accepted")
		return nil
	}
	p.pairing.owner.Store(&user)
	hint.key = core.MsgPairDone
	if body.Text == "" {
		return nil
	}
	data, _ := json.Marshal(body)
	task := string(data)
	copy := *msg
	copy.Content = &task
	return &copy
}
