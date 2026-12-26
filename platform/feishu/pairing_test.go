package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPrivatePairingDeliversOnlyFirstTask(t *testing.T) {
	p, ch := newAllowFromTestPlatform(t, "pair")
	p.botOpenID = "ou_bot"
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
		event := consentTrigger(id, "oc_test_chat", user)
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
	send("om_first", "ou_attacker", "p2p", "user", "first contact")
	send("om_group", "ou_allowed", "group", "user", code+" group")
	send("om_app", "ou_allowed", "p2p", "app", code+" bot")
	send("om_bad", "ou_allowed", "p2p", "user", "CCN-XXXXXXXXXXXXXXXX claim")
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
}
