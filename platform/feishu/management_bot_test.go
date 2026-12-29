package feishu

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/timmyagentic/codex-on-lark/core"
)

func TestManagementBotDisplayReusesVerifiedIdentity(t *testing.T) {
	var calls atomic.Int32
	const avatar = "https://cdn.feishucdn.com/bot/avatar.png"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			writeJSON(t, w, map[string]any{"code": 0, "tenant_access_token": "test-token", "expire": 3600})
		case "/open-apis/bot/v3/info":
			calls.Add(1)
			writeJSON(t, w, map[string]any{"code": 0, "bot": map[string]any{"open_id": "ou_first", "app_name": "Support", "avatar_url": avatar}})
		default:
			t.Errorf("unexpected network request: %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	p := &Platform{platformName: "feishu", appSecret: "fixture-credential", client: lark.NewClient("cli_display", "fixture-credential", lark.WithOpenBaseUrl(srv.URL), lark.WithHttpClient(srv.Client()))}
	if err := p.recoverBotIdentity(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if name, url, err := p.ManagementBotIdentity(); name != "Support" || url != avatar || err {
			t.Fatalf("display = %q %q %t", name, url, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("display data must not trigger additional requests")
	}
	p.markBotIdentityUnavailable(errors.New("private failure"))
	if name, url, unavailable := p.ManagementBotIdentity(); name != "" || url != "" || !unavailable {
		t.Fatal("unverified identity published")
	}
	if err := p.setBotIdentity("ou_second"); err != nil {
		t.Fatal(err)
	}
	if name, url, _ := p.ManagementBotIdentity(); name != "" || url != "" {
		t.Fatal("reused another bot's metadata")
	}
	for _, unsafe := range []any{avatar + "?token=private", "https://feishu.cn.example.com/i.png", "http://feishu.cn/i.png", "https://user:secret@feishu.cn/i.png", "https://feishu.cn/fixture-credential.jpg", "javascript:alert(1)", 42} {
		p.rememberBotDisplay("ou_second", "fixture-credential", unsafe)
		if name, url, _ := p.ManagementBotIdentity(); name != "" || url != "" {
			t.Fatalf("unsafe display: %q %q", name, url)
		}
	}
}

func TestManagementBotPolicyMatchesPlatform(t *testing.T) {
	for _, opts := range []map[string]any{
		{}, {"thread_isolation": true, "group_context": true, "share_session_in_channel": false, "require_mention": false},
		{"allow_from": "ou_a", "allow_chat": "oc_b", "group_only": true, "group_reply_all": true, "group_reply_all_chats": "oc_b,oc_c", "thread_isolation": false},
	} {
		opts["app_id"], opts["app_secret"] = "cli_fake", "fake-only"
		platform, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		actual := platform.(interface {
			ManagementBotPolicy() core.ManagementBotPolicy
		}).ManagementBotPolicy()
		saved := ConfiguredBotPolicy(opts)
		if saved == nil || *saved != actual {
			t.Fatalf("configured %+v vs runtime %+v", saved, actual)
		}
		if actual.GroupReplyAllChatCount > 0 && actual.GroupReplyAll {
			t.Fatal("chat allowlist must override reply-all")
		}
	}
}

func TestManagementBotDisplayConcurrentIdentityRecovery(t *testing.T) {
	p := &Platform{}
	if err := p.setBotIdentity("ou_current"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			p.rememberBotDisplay("ou_other", "unrelated", "")
			p.rememberBotDisplay("ou_current", "current", "")
		}
	}()
	for range 100 {
		if name, _, _ := p.ManagementBotIdentity(); name != "" && name != "current" {
			t.Fatal("identity lookup raced a different bot's display")
		}
	}
	<-done
}
