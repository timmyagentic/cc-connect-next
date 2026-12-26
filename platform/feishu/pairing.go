package feishu

import (
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"sync/atomic"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

type ownerPairing struct {
	claim func(user, code string) error
	owner atomic.Pointer[string]
}

// SetOwnerPairing is wired by the process that owns the configuration. The
// adapter never reads the config file or gets access to the pairing secret.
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

var pairingPrefix = regexp.MustCompile(`^CCN-[A-Za-z0-9]{16}(?:\s|$)`)

// A pairing message is never forwarded to a sibling project sharing this bot.
// Keep the original SDK event immutable and dispatch just the task text.
func (p *Platform) pairPrivateTask(msg *larkim.EventMessage, sender *larkim.EventSender) *larkim.EventMessage {
	pending := p.pairing != nil && p.pairing.owner.Load() == nil
	if stringValue(msg.MessageType) != "text" || !strings.Contains(stringValue(msg.Content), "CCN-") {
		if pending {
			return nil
		}
		return msg
	}
	var body struct {
		Text string `json:"text"`
	}
	if json.Unmarshal([]byte(stringValue(msg.Content)), &body) != nil {
		return nil
	}
	text := strings.TrimSpace(body.Text)
	token := strings.TrimSpace(pairingPrefix.FindString(text))
	if token == "" {
		if pending {
			return nil
		}
		return msg
	}
	if !pending || p.groupOnly || stringValue(msg.ChatType) != "p2p" || sender == nil || stringValue(sender.SenderType) != "user" || sender.SenderId == nil || stringValue(msg.MessageId) == "" || stringValue(msg.ChatId) == "" {
		return nil
	}
	user := stringValue(sender.SenderId.OpenId)
	if user == "" || user == p.getBotOpenID() {
		return nil
	}
	if err := p.pairing.claim(user, token); err != nil {
		slog.Warn(p.tag() + ": private pairing was not accepted")
		return nil
	}
	p.pairing.owner.Store(&user)
	body.Text = strings.TrimSpace(strings.TrimPrefix(text, token))
	if body.Text == "" {
		return nil
	}
	data, _ := json.Marshal(body)
	raw := string(data)
	copy := *msg
	copy.Content = &raw
	return &copy
}
