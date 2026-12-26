package feishu

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/timmyagentic/cc-connect-next/core"
)

func mentionTrigger(id, chat, user string) *larkim.P2MessageReceiveV1 {
	chatType, senderType, kind := "group", "user", "text"
	bot, key := "ou_bot", "@_user_1"
	body := `{"text":"@_user_1 按刚才定的怎么改？"}`
	created := strconv.FormatInt(time.Now().UnixMilli(), 10)
	msg := &larkim.EventMessage{MessageId: &id, ChatId: &chat, ChatType: &chatType, MessageType: &kind,
		Content: &body, CreateTime: &created, Mentions: []*larkim.MentionEvent{{Key: &key, Id: &larkim.UserId{OpenId: &bot}}}}
	return &larkim.P2MessageReceiveV1{Event: &larkim.P2MessageReceiveV1Data{Message: msg,
		Sender: &larkim.EventSender{SenderType: &senderType, SenderId: &larkim.UserId{OpenId: &user}}}}
}

func TestFirstGroupMentionFromAnyMember(t *testing.T) {
	api, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Query().Get("container_id") != "omt_thread" {
			t.Error("unexpected send or cross-topic lookup")
		}
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []any{
			contextAPIMessage("om_history", "oc_group", "omt_thread", "ou_other", "Bob", "Only change desktop", time.Now().Add(-time.Minute)),
			contextAPIMessage("om_else", "oc_group", "omt_other", "ou_other", "Bob", "Not this", time.Now().Add(-time.Minute)),
		}}})
	})
	v, err := New(map[string]any{"app_id": "cli_test", "app_secret": "fixture", "allow_chat": "mentions", "allow_from": "ou_owner", "group_context": true, "cc_project": "shop", "cc_data_dir": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	p := v.(*interactivePlatform).Platform
	p.BindProject("shop")
	p.botOpenID = "ou_bot"
	p.client = api.client
	p.chatNameCache.Store("oc_group", "Team")
	received := make(chan *core.Message, 4)
	p.handler = func(_ core.Platform, m *core.Message) { received <- m }
	send := func(e *larkim.P2MessageReceiveV1) {
		if err := p.onMessage(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	plain := mentionTrigger("om_plain", "oc_group", "ou_bob")
	plain.Event.Message.Mentions = nil
	send(plain)
	foreign := mentionTrigger("om_other", "oc_group", "ou_bob")
	*foreign.Event.Message.Mentions[0].Id.OpenId = "ou_else"
	send(foreign)
	bot := mentionTrigger("om_app", "oc_group", "ou_bob")
	*bot.Event.Sender.SenderType = "app"
	send(bot)
	waitNoMessage(t, received, 25*time.Millisecond, "no mention or nonhuman")
	for _, user := range []string{"ou_bob", "ou_alice"} {
		p.userNameCache.Store(user, user)
		e := mentionTrigger("om_"+user, "oc_group", user)
		thread := "omt_thread"
		e.Event.Message.ThreadId = &thread
		send(e)
		send(e)
		got := waitAnyMessage(t, received, time.Second, "member's first mention")
		if got.UserID != user || got.GroupID != "oc_group" || got.SessionKey != "feishu:oc_group:root:om_"+user || got.Content != "按刚才定的怎么改？" || !p.MessageContextEnabled(got.ReplyCtx) {
			t.Fatal("lost attribution or topic")
		}
		if user == "ou_bob" {
			hist, err := p.LoadMessageContext(context.Background(), got.ReplyCtx, time.Time{})
			if err != nil || len(hist.Messages) != 1 || hist.Messages[0].Text != "Only change desktop" {
				t.Fatal("wrong context", err)
			}
		}
	}
	for _, user := range []string{"ou_alice", "ou_bob"} {
		send(mentionTrigger("om_main_"+user, "oc_group", user))
		got := waitAnyMessage(t, received, time.Second, "ordinary group")
		if got.UserID != user || got.SessionKey != "feishu:oc_group" || !p.MessageContextEnabled(got.ReplyCtx) {
			t.Fatal("ordinary group did not share context")
		}
	}
	waitNoMessage(t, received, 25*time.Millisecond, "no duplicate dispatch")
	if calls.Load() != 1 || core.AllowList(p.effectiveAllowFrom(), "ou_bob") {
		t.Fatal("unexpected network calls or expanded private access")
	}
}

func TestSharedAppID_GroupMentionsNeverBroadcastsAcrossProjects(t *testing.T) {
	api, _ := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{}})
	}, "/open-apis/im/v1/messages/om_dm_alice/reply", "/open-apis/im/v1/messages/om_grp_legacy/reply")
	newSharedPlatform := func(project, allowFrom, allowChat string) (*Platform, chan *core.Message) {
		t.Helper()
		v, err := New(map[string]any{
			"app_id":      "cli_shared_bot",
			"app_secret":  "fixture",
			"allow_from":  allowFrom,
			"allow_chat":  allowChat,
			"cc_project":  project,
			"cc_data_dir": t.TempDir(),
		})
		if err != nil {
			t.Fatal(err)
		}
		p := v.(*interactivePlatform).Platform
		p.BindProject(project)
		p.botOpenID = "ou_bot"
		p.client = api.client
		for _, u := range []string{"ou_alice", "ou_bob", "ou_charlie"} {
			p.userNameCache.Store(u, u)
		}
		for _, c := range []string{"oc_team", "oc_team_b", "oc_p2p_alice"} {
			p.chatNameCache.Store(c, c)
		}
		ch := make(chan *core.Message, 4)
		p.handler = func(_ core.Platform, m *core.Message) { ch <- m }
		return p, ch
	}

	t.Run("two projects both allow_chat=mentions never double-execute group mention", func(t *testing.T) {
		a, chA := newSharedPlatform("proj-a", "ou_alice", "mentions")
		b, chB := newSharedPlatform("proj-b", "ou_bob", "mentions")
		group := &sharedWSGroup{platforms: []*Platform{a, b}}
		a.sharedGroup, b.sharedGroup = group, group

		if err := a.onSharedMessage(context.Background(), mentionTrigger("om_grp_both", "oc_team", "ou_charlie")); err != nil {
			t.Fatal(err)
		}
		waitNoMessage(t, chA, 30*time.Millisecond, "proj-a must fail closed for shared allow_chat=mentions")
		waitNoMessage(t, chB, 30*time.Millisecond, "proj-b must fail closed for shared allow_chat=mentions")

		// Private DMs still route unambiguously to their respective owner's project.
		dm := mentionTrigger("om_dm_alice", "oc_p2p_alice", "ou_alice")
		dm.Event.Message.ChatType = stringPtr("p2p")
		dm.Event.Message.Mentions = nil
		if err := a.onSharedMessage(context.Background(), dm); err != nil {
			t.Fatal(err)
		}
		got := waitAnyMessage(t, chA, time.Second, "proj-a DM")
		if got.UserID != "ou_alice" {
			t.Fatalf("unexpected DM sender: %q", got.UserID)
		}
		waitNoMessage(t, chB, 30*time.Millisecond, "proj-b must not receive alice DM")
	})

	t.Run("mentions sibling fails closed while explicit sibling routes normally", func(t *testing.T) {
		a, chA := newSharedPlatform("proj-a", "ou_alice", "mentions")
		b, chB := newSharedPlatform("proj-b", "ou_bob", "oc_team_b")
		group := &sharedWSGroup{platforms: []*Platform{a, b}}
		a.sharedGroup, b.sharedGroup = group, group

		if err := a.onSharedMessage(context.Background(), mentionTrigger("om_grp_mixed", "oc_team_b", "ou_bob")); err != nil {
			t.Fatal(err)
		}
		got := waitAnyMessage(t, chB, time.Second, "explicit proj-b must still receive its group mention")
		if got.UserID != "ou_bob" || got.GroupID != "oc_team_b" {
			t.Fatalf("unexpected explicit dispatch: %+v", got)
		}
		waitNoMessage(t, chA, 30*time.Millisecond, "mentions proj-a must not broadcast on shared app_id")
	})

	t.Run("legacy explicit per-owner routing without mentions keeps working", func(t *testing.T) {
		a, chA := newSharedPlatform("proj-a", "ou_alice", "")
		b, chB := newSharedPlatform("proj-b", "ou_bob", "")
		group := &sharedWSGroup{platforms: []*Platform{a, b}}
		a.sharedGroup, b.sharedGroup = group, group

		if err := a.onSharedMessage(context.Background(), mentionTrigger("om_grp_legacy", "oc_team", "ou_bob")); err != nil {
			t.Fatal(err)
		}
		got := waitAnyMessage(t, chB, time.Second, "legacy proj-b")
		if got.UserID != "ou_bob" {
			t.Fatalf("unexpected sender: %q", got.UserID)
		}
		waitNoMessage(t, chA, 30*time.Millisecond, "legacy proj-a must not receive bob's message")
	})
}
