package feishu

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/timmyagentic/cc-connect-next/core"
)

func consentTrigger(id, chat, user string) *larkim.P2MessageReceiveV1 {
	chatType, senderType, kind := "group", "user", "text"
	bot, key := "ou_bot", "@_user_1"
	body := `{"text":"@_user_1 按刚才定的怎么改？"}`
	created := strconv.FormatInt(time.Now().UnixMilli(), 10)
	msg := &larkim.EventMessage{MessageId: &id, ChatId: &chat, ChatType: &chatType, MessageType: &kind,
		Content: &body, CreateTime: &created, Mentions: []*larkim.MentionEvent{{Key: &key, Id: &larkim.UserId{OpenId: &bot}}}}
	return &larkim.P2MessageReceiveV1{Event: &larkim.P2MessageReceiveV1Data{Message: msg,
		Sender: &larkim.EventSender{SenderType: &senderType, SenderId: &larkim.UserId{OpenId: &user}}}}
}

func TestGroupConsentFirstMentionResumesOriginalTopic(t *testing.T) {
	cards := make(chan string, 4)
	api, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if r.URL.Query().Get("container_id") != "omt_thread" {
				t.Errorf("unexpected history lookup %s", r.URL)
			}
			writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []any{
				contextAPIMessage("om_history", "oc_group", "omt_thread", "ou_bob", "Bob", "Only change desktop", time.Now().Add(-time.Minute)),
				contextAPIMessage("om_else", "oc_group", "omt_other", "ou_bob", "Bob", "Not this", time.Now().Add(-time.Minute)),
			}}})
			return
		}
		var b struct {
			ReceiveID string `json:"receive_id"`
			MsgType   string `json:"msg_type"`
			Content   string
		}
		if json.NewDecoder(r.Body).Decode(&b) != nil || b.ReceiveID != "ou_owner" || b.MsgType != "interactive" || r.URL.Query().Get("receive_id_type") != "open_id" {
			t.Error("confirmation did not go to owner DM")
		}
		cards <- b.Content
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"message_id": "om_prompt", "chat_id": "oc_private"}})
	})
	dir := t.TempDir()
	received := make(chan *core.Message, 4)
	create := func(app, project, owner string) *Platform {
		v, err := New(map[string]any{"app_id": app, "app_secret": "synthetic-secret", "domain": api.domain,
			"cc_project": project, "cc_data_dir": dir, "allow_chat": "confirm", "allow_from": owner,
			"group_context": true, "group_reply_all": true, "share_session_in_channel": true})
		if err != nil {
			t.Fatal(err)
		}
		p := v.(*interactivePlatform).Platform
		p.BindProject(project)
		p.botOpenID = "ou_bot"
		p.client = api.client
		p.userNameCache.Store("ou_owner", "Owner")
		p.chatNameCache.Store("oc_group", "Checkout")
		p.handler = func(_ core.Platform, m *core.Message) { received <- m }
		return p
	}
	p := create("cli_test", "shop", "ou_owner")
	send := func(event *larkim.P2MessageReceiveV1) {
		if err := p.onMessage(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	unmentioned := consentTrigger("om_plain", "oc_group", "ou_owner")
	unmentioned.Event.Message.Mentions = nil
	send(unmentioned)
	send(consentTrigger("om_other", "oc_group", "ou_other"))
	waitNoMessage(t, received, 25*time.Millisecond, "other users and ordinary discussions")
	if calls.Load() != 0 {
		t.Fatal("unexpected network access before verified mention")
	}
	trigger := consentTrigger("om_start", "oc_group", "ou_owner")
	thread := "omt_thread"
	trigger.Event.Message.ThreadId = &thread
	send(trigger)
	send(trigger)
	var card string
	select {
	case card = <-cards:
	case <-time.After(2 * time.Second):
		t.Fatal("no private consent request")
	}
	if !strings.Contains(card, "Checkout") || !strings.Contains(card, "shop") || !strings.Contains(card, "模型") || strings.Contains(card, "按刚才定的") {
		t.Fatalf("prompt needs group, project, visibility scope and no private content: %s", card)
	}
	var content struct {
		Elements []struct {
			Actions []struct{ Value map[string]any }
		}
	}
	if err := json.Unmarshal([]byte(card), &content); err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	for _, e := range content.Elements {
		if len(e.Actions) == 2 {
			value = e.Actions[0].Value
		}
	}
	if value == nil {
		t.Fatal("confirmation buttons missing")
	}
	event := cardActionEvent("ou_owner", "")
	event.Event.Action.Tag = "button"
	event.Event.Action.Value = value
	event.Event.Context.OpenChatID = "oc_private"
	event.Event.Context.OpenMessageID = "om_wrong"
	_, _ = p.onCardAction(event)
	event.Event.Context.OpenMessageID = "om_prompt"
	event.Event.Operator.OpenID = "ou_other"
	_, _ = p.onCardAction(event)
	event.Event.Operator.OpenID = "ou_owner"
	_, _ = create("cli_test", "other", "ou_owner").onCardAction(event)
	waitNoMessage(t, received, 25*time.Millisecond, "wrong confirmation identity")
	if calls.Load() != 1 {
		t.Fatalf("read content or sent additional messages before consent: %d", calls.Load())
	}
	if resp, err := p.onCardAction(event); err != nil || resp == nil || resp.Card == nil {
		t.Fatalf("confirmation missing: %+v %v", resp, err)
	}
	_, _ = p.onCardAction(event)
	got := waitAnyMessage(t, received, time.Second, "confirmed original request")
	if got.Content != "按刚才定的怎么改？" || got.SessionKey != "feishu:oc_group:root:om_start" || got.GroupID != "oc_group" || got.MessageID != "om_start" || !p.MessageContextEnabled(got.ReplyCtx) {
		t.Fatalf("wrong resumed message %+v", got)
	}
	hist, err := p.LoadMessageContext(context.Background(), got.ReplyCtx, time.Time{})
	if err != nil || len(hist.Messages) != 1 || hist.Messages[0].Text != "Only change desktop" {
		t.Fatalf("wrong topic history %+v: %v", hist, err)
	}
	waitNoMessage(t, received, 25*time.Millisecond, "duplicate callbacks")
	for _, other := range []*Platform{create("cli_other", "shop", "ou_owner"), create("cli_test", "other", "ou_owner"), create("cli_test", "shop", "ou_other")} {
		if other.MessageContextEnabled(got.ReplyCtx) {
			t.Fatal("approval leaked outside original app, project or owner")
		}
	}
	p = create("cli_test", "shop", "ou_owner")
	send(consentTrigger("om_next", "oc_group", "ou_owner"))
	if next := waitAnyMessage(t, received, time.Second, "approved group after restart"); next.MessageID != "om_next" {
		t.Fatalf("unexpected followup %+v", next)
	}
	if calls.Load() != 2 {
		t.Fatal("re-prompted approved group")
	}
	if p.MessageContextEnabled(replyContext{chatID: "oc_another", contextEligible: true}) {
		t.Fatal("approval leaked to other group")
	}
}

func TestGroupConsentRejectsStaleAndMisdirectedDecisions(t *testing.T) {
	for _, test := range []string{"decline", "expired", "recall", "wrong recipient", "wrong chat", "missing project", "missing sender", "unpaired", "failed save", "simultaneous"} {
		t.Run(test, func(t *testing.T) {
			dir := t.TempDir()
			p := &Platform{platformName: "feishu", appID: "cli_test", allowFrom: "ou_owner", allowChat: "confirm", useInteractiveCard: true}
			p.BindProject("shop")
			if err := p.configureGroupConsent(map[string]any{"cc_data_dir": dir, "cc_project": "shop"}); err != nil {
				t.Fatal(err)
			}
			var resumed atomic.Int32
			q := &groupRequest{owner: "ou_owner", trigger: "om_trigger", receipt: "om_prompt", directChat: "oc_private", lang: core.LangChinese,
				expires: time.Now().Add(time.Minute), resume: func() { resumed.Add(1) }}
			g := p.groupConsent
			g.pending["oc_shop"] = q
			event := cardActionEvent("ou_owner", groupAccept)
			event.Event.Action.Tag = "button"
			event.Event.Action.Value[cardActionProjectKey] = "shop"
			event.Event.Action.Value[cardActionDirectUserKey] = "ou_owner"
			event.Event.Context.OpenMessageID = "om_prompt"
			event.Event.Context.OpenChatID = "oc_private"
			switch test {
			case "decline":
				event.Event.Action.Value["action"] = groupDecline
			case "expired":
				q.expires = time.Now().Add(-time.Minute)
			case "recall":
				chat := "oc_shop"
				if err := p.onMessageRecalled(context.Background(), &larkim.P2MessageRecalledV1{Event: &larkim.P2MessageRecalledV1Data{MessageId: &q.trigger, ChatId: &chat}}); err != nil {
					t.Fatal(err)
				}
			case "wrong recipient":
				event.Event.Action.Value[cardActionDirectUserKey] = "ou_other"
			case "wrong chat":
				event.Event.Context.OpenChatID = "oc_something_else"
			case "missing project":
				delete(event.Event.Action.Value, cardActionProjectKey)
			case "missing sender":
				event.Event.Operator = nil
			case "unpaired":
				p.allowFrom = "*"
			case "failed save":
				g.path = dir
			case "simultaneous":
				var wg sync.WaitGroup
				for range 8 {
					wg.Go(func() { _, _ = p.onCardAction(event) })
				}
				wg.Wait()
				if resumed.Load() != 1 || !p.allowsChat("oc_shop") {
					t.Fatal("concurrent approvals must resume exactly once")
				}
				return
			}
			_, _ = p.onCardAction(event)
			if test == "decline" {
				event.Event.Action.Value["action"] = groupAccept
				_, _ = p.onCardAction(event)
			}
			if resumed.Load() != 0 || p.allowsChat("oc_shop") {
				t.Fatal("incorrect or stale callback resumed a group task")
			}
		})
	}
}

func TestGroupConsentQuotedDecisionBeforeWebsocketFanout(t *testing.T) {
	acknowledgements := make(chan bool, 2)
	p, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Receive string `json:"receive_id"`
			Content string
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&b) != nil || b.Receive != "ou_owner" || !strings.Contains(b.Content, "已启用") {
			t.Error("unexpected request for quoted decision")
		}
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"message_id": "om_ack"}})
		acknowledgements <- true
	})
	p.BindProject("shop")
	p.allowFrom, p.allowChat, p.dedup = "ou_owner", "confirm", &core.MessageDedup{}
	if err := p.configureGroupConsent(map[string]any{"cc_data_dir": t.TempDir(), "cc_project": "shop"}); err != nil {
		t.Fatal(err)
	}
	resumed := 0
	p.groupConsent.pending["oc_group"] = &groupRequest{owner: "ou_owner", trigger: "om_trigger", receipt: "om_prompt", directChat: "oc_private", lang: core.LangChinese,
		expires: time.Now().Add(time.Minute), resume: func() { resumed++ }}
	sibling, received := newAllowFromTestPlatform(t, "*")
	sibling.client = p.client
	p.sharedGroup = &sharedWSGroup{platforms: []*Platform{sibling.Platform, p}}
	answer := consentTrigger("om_decision", "oc_private", "ou_owner")
	msg := answer.Event.Message
	parent := "om_prompt"
	*msg.ChatType = "p2p"
	msg.Mentions = nil
	msg.ParentId = &parent
	*msg.Content = `{"text":"启用并回答"}`
	for range 2 {
		if err := p.onSharedMessage(context.Background(), answer); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-acknowledgements:
	case <-time.After(time.Second):
		t.Fatal("missing private acknowledgement")
	}
	waitNoMessage(t, received, 50*time.Millisecond, "a group consent reply is not another project's task")
	if calls.Load() != 1 || resumed != 1 || !p.allowsChat("oc_group") {
		t.Fatal("quoted decision did not resume the task exactly once")
	}
}
