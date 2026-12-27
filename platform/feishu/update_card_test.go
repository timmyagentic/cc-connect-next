package feishu

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	"github.com/timmyagentic/cc-connect-next/core"
)

func TestUpdateCardReference_BindsExactMessageAppProjectAndRecipient(t *testing.T) {
	var paths []string
	var content string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "tenant_access_token") {
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"fixture","expire":3600}`))
			return
		}
		paths = append(paths, r.Method+" "+r.URL.Path)
		var body struct {
			Content string `json:"content"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		content = body.Content
		_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
	}))
	defer server.Close()
	raw, err := New(map[string]any{"app_id": "cli_update_reference_test", "app_secret": "fixture", "cc_project": "project"})
	if err != nil {
		t.Fatal(err)
	}
	p := raw.(*interactivePlatform)
	p.BindProject("project")
	p.client = lark.NewClient(p.appID, "fixture", lark.WithOpenBaseUrl(server.URL), lark.WithHttpClient(server.Client()))
	ref, err := p.CardReference(replyContext{messageID: "om_exact", chatID: "oc_chat", sessionKey: "feishu:oc_chat:ou_owner", directUserID: "ou_owner"})
	if err != nil {
		t.Fatal(err)
	}
	var saved durableCardReference
	if err := json.Unmarshal(ref, &saved); err != nil {
		t.Fatal(err)
	}
	for _, foreign := range []durableCardReference{{AppID: "other", Project: saved.Project, MessageID: saved.MessageID}, {AppID: saved.AppID, Project: "other", MessageID: saved.MessageID}} {
		blob, _ := json.Marshal(foreign)
		if err := p.UpdateCardByReference(context.Background(), blob, core.NewCard().Build()); err == nil {
			t.Fatal("foreign reference accepted")
		}
	}
	if len(paths) != 0 {
		t.Fatal("foreign reference reached API")
	}
	card := core.NewCard().Buttons(core.PrimaryBtn("Retry", "cmd:/upgrade confirm exact")).Build()
	if err := p.UpdateCardByReference(context.Background(), ref, card); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || paths[0] != "PATCH /open-apis/im/v1/messages/om_exact" {
		t.Fatalf("wrong message: %v", paths)
	}
	for _, value := range []string{"feishu:oc_chat:ou_owner", "project", "ou_owner", "cmd:/upgrade confirm exact"} {
		if !strings.Contains(content, value) {
			t.Fatalf("lost binding %s: %s", value, content)
		}
	}
}

type cardUpdateService struct {
	release core.ReleaseInfo
	applied int
}

func (s *cardUpdateService) Prepare(context.Context) (core.PreparedUpdate, error) {
	return core.PreparedUpdate{Release: s.release, Available: true}, nil
}

func (s *cardUpdateService) Apply(_ context.Context, plan core.PreparedUpdate) (core.UpdateResult, error) {
	s.applied++
	return core.UpdateResult{Release: plan.Release, Updated: true}, nil
}

// Round-trip the actual private card through the SDK's wire format, callback
// dispatcher, Engine and PATCH requests. Only Feishu and installation are fake.
func TestUpdateNotice_DirectClickUsesOriginalFeishuCard(t *testing.T) {
	previous := core.CurrentVersion
	core.CurrentVersion = "v1.0.0"
	t.Cleanup(func() { core.CurrentVersion = previous })
	notice := make(chan string, 1)
	patches := make(chan string, 12)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "tenant_access_token") {
			writeJSON(t, w, map[string]any{"code": 0, "tenant_access_token": "fixture", "expire": 3600})
			return
		}
		var body struct {
			ReceiveID string `json:"receive_id"`
			Content   string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /open-apis/im/v1/messages":
			if body.ReceiveID != "ou_admin" || r.URL.Query().Get("receive_id_type") != "open_id" {
				t.Errorf("unexpected notice target %q", body.ReceiveID)
			}
			notice <- body.Content
		case "PATCH /open-apis/im/v1/messages/om_notice":
			patches <- body.Content
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"message_id": "om_notice"}})
	}))
	defer srv.Close()
	raw, err := newPlatform("feishu", srv.URL, map[string]any{"app_id": "cli_direct_update", "app_secret": "fixture", "allow_chat": "oc_group_only"})
	if err != nil {
		t.Fatal(err)
	}
	p := raw.(*interactivePlatform)
	p.userNameCache.Store("ou_admin", "Admin")
	p.chatNameCache.Store("oc_dm", "Private")
	e := core.NewEngine("direct-test", nil, []core.Platform{p}, "", core.LangEnglish)
	e.SetAdminFrom("ou_admin")
	service := &cardUpdateService{release: core.ReleaseInfo{TagName: "v1.1.0", Channel: "stable"}}
	e.SetUpdateService(service)
	done := make(chan struct{})
	p.handler = func(platform core.Platform, msg *core.Message) {
		e.ReceiveMessage(platform, msg)
		close(done)
	}
	if !e.NotifyUpdateAvailable(&service.release) {
		t.Fatal("private card was not delivered")
	}
	var card struct {
		Elements []struct {
			Actions []struct{ Value map[string]any }
		}
	}
	if err := json.Unmarshal([]byte(<-notice), &card); err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	for _, el := range card.Elements {
		for _, action := range el.Actions {
			if cmd, _ := action.Value["action"].(string); strings.HasPrefix(cmd, "cmd:/upgrade stable direct ") {
				value = action.Value
			}
		}
	}
	if value == nil || value["cc_direct_user"] != "ou_admin" || value["cc_project"] != "direct-test" {
		t.Fatal("missing bound direct action")
	}
	_, err = p.onCardAction(&callback.CardActionTriggerEvent{Event: &callback.CardActionTriggerRequest{
		Operator: &callback.Operator{OpenID: "ou_admin"},
		Action:   &callback.CallBackAction{Value: value},
		Context:  &callback.Context{OpenChatID: "oc_dm", OpenMessageID: "om_notice"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("update did not finish")
	}
	select {
	case request := <-core.RestartCh:
		if request.UpdateID == "" || request.Platform != p.Name() {
			t.Fatal("restart lost its update reference")
		}
	default:
		t.Fatal("no restart requested")
	}
	if service.applied != 1 || len(patches) < 2 || len(notice) != 0 {
		t.Fatalf("installations=%d edits=%d new messages=%d", service.applied, len(patches), len(notice))
	}
}
