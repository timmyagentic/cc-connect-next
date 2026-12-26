package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/timmyagentic/cc-connect-next/core"
)

func pairingTestPlatform(t *testing.T) (*interactivePlatform, chan *core.Message, chan string) {
	t.Helper()
	replies := make(chan string, 16)
	mock, _ := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Receive string `json:"receive_id"`
			Content string
			UUID    string
		}
		var text struct{ Text string }
		if json.NewDecoder(r.Body).Decode(&body) != nil || json.Unmarshal([]byte(body.Content), &text) != nil || r.URL.Query().Get("receive_id_type") != "open_id" || body.UUID == "" {
			t.Error("expected one private, idempotent text reply")
		}
		replies <- body.Receive + " " + text.Text
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"message_id": "om_hint"}})
	})
	p, ch := newAllowFromTestPlatform(t, "pair")
	p.botOpenID = "ou_bot"
	p.client = mock.client
	return p, ch, replies
}

func expectPairingHint(t *testing.T, replies chan string, user, part string) {
	t.Helper()
	select {
	case text := <-replies:
		if !strings.HasPrefix(text, user+" ") || !strings.Contains(text, part) || strings.Contains(text, "CCN-") || strings.Contains(text, "sensitive") || strings.Contains(text, "ou_other") {
			t.Fatal("missing pairing guidance or leaked request")
		}
	case <-time.After(time.Second):
		t.Fatal("private pairing request silently discarded")
	}
}

func TestPrivatePairingDeliversOnlyFirstTask(t *testing.T) {
	p, ch, replies := pairingTestPlatform(t)
	const code = "CCN-TESTABCDEFGH2345"
	calls := 0
	p.SetOwnerPairing(func(user, token string) error {
		calls++
		if token != code || user != "ou_allowed" {
			return errors.New("not matched")
		}
		return nil
	})
	send := func(id, user, kind, sender, text string) {
		event := mentionTrigger(id, "oc_test_chat", user)
		msg := event.Event.Message
		event.Event.Sender.SenderType = &sender
		content, _ := json.Marshal(map[string]string{"text": text})
		raw := string(content)
		msg.Content = &raw
		msg.ChatType = &kind
		if kind == "p2p" {
			msg.Mentions = nil
		}
		if err := p.onMessage(context.Background(), event); err != nil {
			t.Fatal(err)
		}
		if *msg.Content != string(content) {
			t.Fatal("mutated shared event")
		}
	}
	send("om_first", "ou_attacker", "p2p", "user", "sensitive first contact")
	send("om_first", "ou_attacker", "p2p", "user", "sensitive first contact")
	expectPairingHint(t, replies, "ou_attacker", "pairing")
	send("om_group", "ou_allowed", "group", "user", code+" group")
	send("om_app", "ou_allowed", "p2p", "app", code+" bot")
	send("om_bad", "ou_allowed", "p2p", "user", "CCN-XXXXXXXXXXXXXXXX claim")
	expectPairingHint(t, replies, "ou_allowed", "feishu setup")
	waitNoMessage(t, ch, 25*time.Millisecond, "no pre-pairing dispatch")
	if calls != 1 {
		t.Fatalf("expected only private code verification, got %d", calls)
	}
	send("om_start", "ou_allowed", "p2p", "user", code+"  帮我看看手机端")
	first := waitAnyMessage(t, ch, time.Second, "first actual task")
	if first.Content != "帮我看看手机端" || first.UserID != "ou_allowed" || !first.IsDirect || strings.Contains(first.Content, code) {
		t.Fatal("pairing leaked into task or lost user identity")
	}
	send("om_again", "ou_allowed", "p2p", "user", code+" replay")
	send("om_more", "ou_allowed", "p2p", "user", "继续")
	if m := waitAnyMessage(t, ch, time.Second, "ordinary follow-up"); m.Content != "继续" || calls != 2 {
		t.Fatal("pairing challenge reused")
	}
	waitNoMessage(t, ch, 25*time.Millisecond, "no extra task")
	if len(replies) != 0 {
		t.Fatal("duplicate notice or a response to a group, app or replay")
	}
}

func TestPrivatePairingSharedBotAcknowledgesOnlyOnce(t *testing.T) {
	one, first, notices := pairingTestPlatform(t)
	two, second := newAllowFromTestPlatform(t, "pair")
	other, legacy, _ := pairingTestPlatform(t)
	other.allowFrom = "ou_other"
	other.client = one.client
	two.client = one.client
	two.botOpenID = "ou_bot"
	one.sharedGroup = &sharedWSGroup{platforms: []*Platform{other.Platform, one.Platform, two.Platform}}
	one.SetOwnerPairing(func(user, code string) error { return errors.New("expired") })
	const valid = "CCN-TEST123456ABCDEF"
	two.SetOwnerPairing(func(user, code string) error {
		if code == valid && user == "ou_allowed" {
			return nil
		}
		return errors.New("wrong")
	})
	send := func(id, text string) {
		t.Helper()
		event := mentionTrigger(id, "oc_test_chat", "ou_allowed")
		msg := event.Event.Message
		msg.Mentions = nil
		msg.ChatType = stringPtr("p2p")
		raw, _ := json.Marshal(map[string]string{"text": text})
		msg.Content = stringPtr(string(raw))
		if err := one.onSharedMessage(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	send("om_contact", "新任务")
	expectPairingHint(t, notices, "ou_allowed", "配对码")
	other.allowFrom = "*"
	send("om_short", "CCN-abc sensitive")
	expectPairingHint(t, notices, "ou_allowed", "feishu setup")
	send("om_embedded", "请使用 "+valid+" sensitive")
	expectPairingHint(t, notices, "ou_allowed", "feishu setup")
	send("om_code", valid)
	expectPairingHint(t, notices, "ou_allowed", "已配对")
	send("om_code", valid)
	if two.effectiveAllowFrom() != "ou_allowed" || one.effectiveAllowFrom() != "pair" {
		t.Fatal("paired wrong project")
	}
	for _, ch := range []chan *core.Message{first, second, legacy} {
		waitNoMessage(t, ch, 25*time.Millisecond, "unmatched project received pairing message")
	}
	if len(notices) != 0 {
		t.Fatal("multiple replies to same pairing request")
	}
}

func TestPairingMarkerNotReintroducedByHistoryOrQuotes(t *testing.T) {
	const secret = "CCN-DUMMYABCDEFGHIJK"
	const body = `{"text":"@_user_1 CCN-DUMMYABCDEFGHIJK sensitive"}`
	entry := parseGroupContextContent("text", body, "om_test")
	if strings.Contains(entry.Text, secret) || strings.Contains(entry.Text, "sensitive") {
		t.Fatal("history leaked the pairing message")
	}
	p, _ := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []any{map[string]any{"msg_type": "text", "body": map[string]string{"content": body}}}}})
	}, "/open-apis/im/v1/messages/om_source")
	if p.fetchSingleMessage(context.Background(), "om_source") != nil {
		t.Fatal("retrieved a pairing message by quote")
	}
}

func TestValidatePlatformOptions_RejectsGroupOnlyWithPendingPairing(t *testing.T) {
	for _, allowFrom := range []string{"pair", "pair:v2:9999999999:nonce"} {
		err := core.ValidatePlatformOptions("feishu", map[string]any{
			"app_id":     "cli_group_only",
			"app_secret": "test-secret",
			"group_only": true,
			"allow_from": allowFrom,
		})
		if err == nil {
			t.Fatalf("expected group_only=true with allow_from=%q to be rejected", allowFrom)
		}
	}
	if err := core.ValidatePlatformOptions("feishu", map[string]any{
		"app_id":     "cli_group_only",
		"app_secret": "test-secret",
		"group_only": true,
		"allow_from": "ou_verified_owner",
	}); err != nil {
		t.Fatalf("group_only=true with explicit owner should remain valid: %v", err)
	}
}
