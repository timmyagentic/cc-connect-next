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

func TestSharedWSGroup_RegisterAndAllPlatforms(t *testing.T) {
	// Clean up global state for test isolation.
	cleanup := func() {
		sharedWSMu.Lock()
		defer sharedWSMu.Unlock()
		for k := range sharedWSGroups {
			delete(sharedWSGroups, k)
		}
	}
	cleanup()
	defer cleanup()

	p1 := &Platform{appID: "cli_test", domain: "feishu.cn"}
	p2 := &Platform{appID: "cli_test", domain: "feishu.cn"}

	// Register first platform — should be primary.
	g1, isPrimary1 := registerSharedWS(p1)
	if !isPrimary1 {
		t.Fatal("first platform should be primary")
	}
	if len(g1.allPlatforms()) != 1 {
		t.Fatalf("expected 1 platform, got %d", len(g1.allPlatforms()))
	}

	// Register second platform — should be secondary, same group.
	g2, isPrimary2 := registerSharedWS(p2)
	if isPrimary2 {
		t.Fatal("second platform should not be primary")
	}
	if g1 != g2 {
		t.Fatal("both platforms should share the same group")
	}
	if len(g1.allPlatforms()) != 2 {
		t.Fatalf("expected 2 platforms, got %d", len(g1.allPlatforms()))
	}
}

func TestSharedWSGroup_Unregister(t *testing.T) {
	cleanup := func() {
		sharedWSMu.Lock()
		defer sharedWSMu.Unlock()
		for k := range sharedWSGroups {
			delete(sharedWSGroups, k)
		}
	}
	cleanup()
	defer cleanup()

	p1 := &Platform{appID: "cli_test", domain: "feishu.cn"}
	p2 := &Platform{appID: "cli_test", domain: "feishu.cn"}

	g, _ := registerSharedWS(p1)
	registerSharedWS(p2)

	// Unregister first — one remains.
	remaining := unregisterSharedWS(p1)
	if remaining != 1 {
		t.Fatalf("expected 1 remaining, got %d", remaining)
	}
	platforms := g.allPlatforms()
	if len(platforms) != 1 || platforms[0] != p2 {
		t.Fatal("expected only p2 to remain")
	}

	// Unregister last — group deleted.
	remaining = unregisterSharedWS(p2)
	if remaining != 0 {
		t.Fatalf("expected 0 remaining, got %d", remaining)
	}
	sharedWSMu.Lock()
	_, exists := sharedWSGroups[sharedWSKey("cli_test", "feishu.cn")]
	sharedWSMu.Unlock()
	if exists {
		t.Fatal("group should be deleted when empty")
	}
}

func TestSharedWSGroup_DifferentAppIDs(t *testing.T) {
	cleanup := func() {
		sharedWSMu.Lock()
		defer sharedWSMu.Unlock()
		for k := range sharedWSGroups {
			delete(sharedWSGroups, k)
		}
	}
	cleanup()
	defer cleanup()

	p1 := &Platform{appID: "cli_aaa", domain: "feishu.cn"}
	p2 := &Platform{appID: "cli_bbb", domain: "feishu.cn"}

	g1, isPrimary1 := registerSharedWS(p1)
	g2, isPrimary2 := registerSharedWS(p2)

	if !isPrimary1 || !isPrimary2 {
		t.Fatal("different app_ids should each be primary")
	}
	if g1 == g2 {
		t.Fatal("different app_ids should have separate groups")
	}

	unregisterSharedWS(p1)
	unregisterSharedWS(p2)
}

func makeSharedTestEvent(id, chatID, chatType, userID string, mentionBot bool) *larkim.P2MessageReceiveV1 {
	senderType, kind := "user", "text"
	body := `{"text":"@_user_1 check this"}`
	if !mentionBot {
		body = `{"text":"check this"}`
	}
	created := strconv.FormatInt(time.Now().UnixMilli(), 10)
	msg := &larkim.EventMessage{
		MessageId:   &id,
		ChatId:      &chatID,
		ChatType:    &chatType,
		MessageType: &kind,
		Content:     &body,
		CreateTime:  &created,
	}
	if mentionBot {
		bot, key := "ou_bot", "@_user_1"
		msg.Mentions = []*larkim.MentionEvent{{Key: &key, Id: &larkim.UserId{OpenId: &bot}}}
	}
	return &larkim.P2MessageReceiveV1{
		Event: &larkim.P2MessageReceiveV1Data{
			Message: msg,
			Sender: &larkim.EventSender{
				SenderType: &senderType,
				SenderId:   &larkim.UserId{OpenId: &userID},
			},
		},
	}
}

func TestSharedAppID_GroupMentionRoutesOnlyToMatchingOwner(t *testing.T) {
	api, _ := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{}})
	},
		"/open-apis/im/v1/messages/om_from_bob/reply",
		"/open-apis/im/v1/messages/om_from_alice/reply",
		"/open-apis/im/v1/messages/om_from_stranger/reply",
	)
	newShared := func(project, allowFrom string) (*Platform, chan *core.Message) {
		t.Helper()
		v, err := New(map[string]any{
			"app_id":      "cli_shared_bot",
			"app_secret":  "fixture",
			"allow_from":  allowFrom,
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
		p.chatNameCache.Store("oc_team", "Team")
		ch := make(chan *core.Message, 4)
		p.handler = func(_ core.Platform, m *core.Message) { ch <- m }
		return p, ch
	}

	projA, chA := newShared("proj-a", "ou_alice")
	projB, chB := newShared("proj-b", "ou_bob")
	group := &sharedWSGroup{platforms: []*Platform{projA, projB}}
	projA.sharedGroup, projB.sharedGroup = group, group

	// Group @mention from ou_bob goes ONLY to proj-b.
	if err := projA.onSharedMessage(context.Background(), makeSharedTestEvent("om_from_bob", "oc_team", "group", "ou_bob", true)); err != nil {
		t.Fatal(err)
	}
	gotB := waitAnyMessage(t, chB, time.Second, "proj-b should receive bob's group mention")
	if gotB.UserID != "ou_bob" {
		t.Fatalf("unexpected sender: %q", gotB.UserID)
	}
	waitNoMessage(t, chA, 30*time.Millisecond, "proj-a must not receive bob's group mention")

	// Group @mention from ou_alice goes ONLY to proj-a.
	if err := projA.onSharedMessage(context.Background(), makeSharedTestEvent("om_from_alice", "oc_team", "group", "ou_alice", true)); err != nil {
		t.Fatal(err)
	}
	gotA := waitAnyMessage(t, chA, time.Second, "proj-a should receive alice's group mention")
	if gotA.UserID != "ou_alice" {
		t.Fatalf("unexpected sender: %q", gotA.UserID)
	}
	waitNoMessage(t, chB, 30*time.Millisecond, "proj-b must not receive alice's group mention")

	// Group @mention from an unauthorized member triggers NEITHER project.
	if err := projA.onSharedMessage(context.Background(), makeSharedTestEvent("om_from_stranger", "oc_team", "group", "ou_charlie", true)); err != nil {
		t.Fatal(err)
	}
	waitNoMessage(t, chA, 30*time.Millisecond, "proj-a must reject unauthorized group member")
	waitNoMessage(t, chB, 30*time.Millisecond, "proj-b must reject unauthorized group member")
}

func TestPlaceholderAllowFrom_BlocksPrivateAndGroupMessages(t *testing.T) {
	api, _ := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{}})
	},
		"/open-apis/im/v1/messages/om_dm_blocked/reply",
		"/open-apis/im/v1/messages/om_grp_blocked/reply",
	)
	v, err := New(map[string]any{
		"app_id":      "cli_locked",
		"app_secret":  "fixture",
		"allow_from":  "your-feishu-open-id",
		"cc_project":  "locked-proj",
		"cc_data_dir": t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	p := v.(*interactivePlatform).Platform
	p.BindProject("locked-proj")
	p.botOpenID = "ou_bot"
	p.client = api.client
	p.userNameCache.Store("ou_anyone", "Anyone")
	p.chatNameCache.Store("oc_team", "Team")
	ch := make(chan *core.Message, 4)
	p.handler = func(_ core.Platform, m *core.Message) { ch <- m }

	if err := p.onMessage(context.Background(), makeSharedTestEvent("om_dm_blocked", "oc_p2p", "p2p", "ou_anyone", false)); err != nil {
		t.Fatal(err)
	}
	if err := p.onMessage(context.Background(), makeSharedTestEvent("om_grp_blocked", "oc_team", "group", "ou_anyone", true)); err != nil {
		t.Fatal(err)
	}
	waitNoMessage(t, ch, 30*time.Millisecond, "fail-closed allow_from placeholder must block both DM and group messages")
}
