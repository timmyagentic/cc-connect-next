package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/timmyagentic/cc-connect-next/core"
)

func TestGroupContextConfigurationBounds(t *testing.T) {
	cfg, err := parseGroupContextConfig(nil)
	if err != nil || cfg.enabled || cfg.maxMessages != 20 || cfg.minutes != 30 || cfg.maxChars != 8000 {
		t.Fatalf("omitted defaults = %+v, %v", cfg, err)
	}
	for _, bad := range []map[string]any{
		{"group_context": "true"}, {"group_context_max_messages": 0}, {"group_context_max_messages": 101},
		{"group_context_max_messages": 1.5}, {"group_context_window_minutes": 1441},
		{"group_context_max_chars": 511}, {"group_context_max_chars": 32001},
		{"group_context_max_chars": "8000"},
	} {
		for _, name := range []string{"feishu", "lark"} {
			opts := map[string]any{"app_id": "cli_test", "app_secret": "synthetic-secret"}
			for key, value := range bad {
				opts[key] = value
			}
			if err := validatePlatformOptions(name)(opts); err == nil {
				t.Errorf("side-effect-free validation accepted %v", bad)
			}
			if _, err := newPlatform(name, lark.FeishuBaseUrl, opts); err == nil {
				t.Errorf("runtime accepted %v", bad)
			}
		}
	}
	for _, option := range feishuConfigOptions(lark.FeishuBaseUrl) {
		if !strings.HasPrefix(option.Key, "group_context") {
			continue
		}
		if option.DefaultSource != core.ConfigDefaultBuiltin || option.ApplyMode != core.ConfigApplyRestart || option.Example == "" {
			t.Fatalf("incomplete config contract: %+v", option)
		}
		if option.Key != "group_context" && option.Key != "group_context_include_peer_bots" && (option.Minimum == nil || option.Maximum == nil || option.Type != "integer") {
			t.Fatalf("missing numeric bounds: %+v", option)
		}
		if option.Key == "group_context" && len(option.ConflictsWith) != 0 {
			t.Fatalf("context contract still rejects configured reply triggers: %+v", option)
		}
	}
}

func contextAPIPlatform(t *testing.T, handler http.HandlerFunc, allowedPaths ...string) (*Platform, *atomic.Int64) {
	t.Helper()
	requests := &atomic.Int64{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/auth/") {
			writeJSON(t, w, map[string]any{"code": 0, "expire": 7200, "tenant_access_token": "synthetic-context-token"})
			return
		}
		requests.Add(1)
		allowed := r.URL.Path == "/open-apis/im/v1/messages"
		for _, path := range allowedPaths {
			allowed = allowed || r.URL.Path == path
		}
		if !allowed {
			t.Errorf("context must not read contacts, other chats or attachments: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	cfg, _ := parseGroupContextConfig(map[string]any{"group_context": true})
	p := &Platform{platformName: "feishu", appID: "cli_context", appSecret: "synthetic-secret", groupContext: cfg, botOpenID: "ou_bot", allowChat: "oc_group", domain: server.URL, resourceDownloadHTTP: server.Client(),
		client: lark.NewClient("cli_context", "synthetic-secret", lark.WithOpenBaseUrl(server.URL), lark.WithHttpClient(server.Client()), lark.WithEnableTokenCache(false)),
	}
	return p, requests
}

func contextAPIMessage(id, chat, thread, user, name, text string, at time.Time) map[string]any {
	body, _ := json.Marshal(map[string]string{"text": text})
	return map[string]any{"message_id": id, "chat_id": chat, "thread_id": thread, "msg_type": "text", "create_time": strconv.FormatInt(at.UnixMilli(), 10),
		"sender": map[string]string{"id": user, "sender_type": "user", "sender_name": name}, "body": map[string]string{"content": string(body)}}
}

func TestGroupContextReadsOnlyMatchingChatOrRealTopic(t *testing.T) {
	for _, thread := range []string{"", "omt_topic"} {
		t.Run("thread="+thread, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Millisecond)
			a := contextAPIMessage("om_a", "oc_group", thread, "ou_a", "Alice", "The old budget was 10", now.Add(-2*time.Minute))
			b := contextAPIMessage("om_b", "oc_group", thread, "ou_b", "Bob", "The approved budget is now 20", now.Add(-time.Minute))
			b["parent_id"] = "om_a"
			deleted := contextAPIMessage("om_deleted", "oc_group", thread, "ou_b", "Bob", "withdrawn", now.Add(-time.Second))
			deleted["deleted"] = true
			bot := contextAPIMessage("om_bot", "oc_group", thread, "cli_bot", "Bot", "already known answer", now.Add(-time.Minute))
			bot["sender"] = map[string]string{"id": "cli_bot", "sender_type": "app"}
			items := []any{b, a, deleted, bot,
				contextAPIMessage("om_current", "oc_group", thread, "ou_b", "Bob", "what do you think?", now),
				contextAPIMessage("om_other_chat", "oc_other", thread, "ou_a", "Alice", "private other group", now.Add(-time.Minute)),
				contextAPIMessage("om_other_topic", "oc_group", "omt_other", "ou_a", "Alice", "private other topic", now.Add(-time.Minute)),
				contextAPIMessage("om_old", "oc_group", thread, "ou_a", "Alice", "too old", now.Add(-time.Hour)),
				contextAPIMessage("om_future", "oc_group", thread, "ou_a", "Alice", "after trigger", now.Add(time.Second)),
			}
			p, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				wantType, wantID := "chat", "oc_group"
				if thread != "" {
					wantType, wantID = "thread", thread
				}
				if q.Get("container_id_type") != wantType || q.Get("container_id") != wantID || q.Get("sort_type") != "ByCreateTimeDesc" || q.Get("with_sender_name") != "true" {
					t.Errorf("wrong history request: %s", r.URL)
				}
				if (thread != "") != (q.Get("start_time") == "" && q.Get("end_time") == "") {
					t.Errorf("thread time filters must be local: %s", r.URL)
				}
				writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": items, "has_more": false}})
			})
			rctx := replyContext{chatID: "oc_group", threadID: thread, messageID: "om_current", contextEligible: true, contextTimeMs: now.UnixMilli()}
			got, err := p.LoadMessageContext(context.Background(), rctx, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Messages) != 2 || got.Messages[0].ID != "om_a" || got.Messages[1].ID != "om_b" || got.Messages[1].SenderName != "Bob" || got.Messages[1].ReplyTo != "om_a" {
				t.Fatalf("wrong attribution or scope: %+v", got)
			}
			if got.Messages[0].Time != now.Add(-2*time.Minute) || calls.Load() != 1 {
				t.Fatalf("unexpected timestamps/reads: %+v", got)
			}
			if !got.Unreadable {
				t.Fatal("unexpected cross-chat record was silently discarded without disclosure")
			}
			for _, target := range []any{replyContext{chatID: "oc_group"}, replyContext{chatID: "oc_other", contextEligible: true}, "synthetic target"} {
				before := calls.Load()
				if c, err := p.LoadMessageContext(context.Background(), target, time.Time{}); err != nil || len(c.Messages) != 0 || calls.Load() != before {
					t.Fatal("non-mention/private/unauthorized target caused a read")
				}
			}
		})
	}
}

func TestGroupContextReadsFromDeliveredPositionBeforeApplyingLimit(t *testing.T) {
	for _, thread := range []string{"", "omt_topic"} {
		t.Run("thread="+thread, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Millisecond)
			after := now.Add(-2 * time.Hour)
			first := true
			p, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("type") == "image" {
					_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nunseen photo"))
					return
				}
				start := now.Add(-30 * time.Minute)
				if !first {
					start = after.Add(time.Millisecond)
				}
				if thread == "" && r.URL.Query().Get("start_time") != strconv.FormatInt(start.Unix(), 10) {
					t.Errorf("wrong incremental start: %s", r.URL)
				}
				photo := contextAPIMessage("new", "oc_group", thread, "alice", "Alice", "", after.Add(time.Minute))
				photo["msg_type"], photo["body"] = "image", map[string]string{"content": `{"image_key":"photo"}`}
				writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []any{
					photo,
					contextAPIMessage("seen", "oc_group", thread, "alice", "Alice", "already delivered", after),
					contextAPIMessage("old", "oc_group", thread, "alice", "Alice", "older discussion", after.Add(-time.Minute)),
				}, "has_more": false}})
			}, "/open-apis/im/v1/messages/new/resources/photo")
			target := replyContext{chatID: "oc_group", threadID: thread, messageID: "trigger", contextEligible: true, contextTimeMs: now.UnixMilli()}
			bootstrap, err := p.LoadMessageContext(context.Background(), target, time.Time{})
			if err != nil || len(bootstrap.Messages) != 0 || !bootstrap.Through.Equal(now) {
				t.Fatalf("first read did not respect bootstrap window: %+v %v", bootstrap, err)
			}
			first = false
			p.groupContext.maxMessages = 1
			increment, err := p.LoadMessageContext(context.Background(), target, after)
			if err != nil || len(increment.Messages) != 1 || increment.Messages[0].ID != "new" || increment.Incomplete {
				t.Fatalf("increment missed new discussion or counted old messages against limit: %+v %v", increment, err)
			}
			hydrated, err := p.HydrateMessageContext(context.Background(), increment.MediaTarget, increment.Messages)
			if err != nil || len(hydrated) != 1 || hydrated[0].Incomplete || len(hydrated[0].Images) != 1 {
				t.Fatalf("listed incremental photo was not delivered: %+v %v", hydrated, err)
			}
			before := calls.Load()
			seen := increment.Messages[0]
			seen.Time = after
			blocked, _ := p.HydrateMessageContext(context.Background(), increment.MediaTarget, []core.ContextMessage{seen})
			if !blocked[0].Incomplete || calls.Load() != before {
				t.Fatal("downloaded a photo at or before the delivered position")
			}
			empty, err := p.LoadMessageContext(context.Background(), target, now)
			if err != nil || len(empty.Messages) != 0 {
				t.Fatalf("same trigger read background again: %+v %v", empty, err)
			}
		})
	}
}

func TestGroupContextBoundsPagingAndDisclosesUnavailableText(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	p, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page_token")
		items := []any{}
		if page == "" {
			file := contextAPIMessage("om_file", "oc_group", "", "ou_a", "Alice", "ignored", now.Add(-time.Second))
			file["msg_type"] = "file"
			items = append(items, file)
		} else {
			for i := 0; i < 4; i++ {
				items = append(items, contextAPIMessage(fmt.Sprintf("om_%d", i), "oc_group", "", "ou_a", "Alice", fmt.Sprintf("fact %d", i), now.Add(-time.Duration(i+1)*time.Minute)))
			}
		}
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": items, "has_more": page == "", "page_token": "page-2"}})
	})
	p.groupContext.maxMessages = 2
	got, err := p.LoadMessageContext(context.Background(), replyContext{chatID: "oc_group", messageID: "trigger", contextEligible: true, contextTimeMs: now.UnixMilli()}, time.Time{})
	if err != nil || !got.Incomplete || len(got.Messages) != 2 || got.Messages[0].ID != "om_0" || got.Messages[1].ID != "om_file" || !got.Messages[1].Incomplete || calls.Load() != 2 {
		t.Fatalf("bounded newest context = %+v, calls=%d, err=%v", got, calls.Load(), err)
	}
}

func TestGroupContextHistoryFailureAndPagingBudget(t *testing.T) {
	for _, mode := range []string{"permission", "endless", "missing-token", "repeated-token", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			p, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
				if mode == "permission" {
					writeJSON(t, w, map[string]any{"code": 99991672, "msg": "missing permission"})
					return
				}
				if mode == "timeout" {
					<-r.Context().Done()
					return
				}
				next := r.URL.Query().Get("page_token") + "x"
				switch mode {
				case "endless":
					if len(next) == groupContextMaxPages {
						next = "" // the next page lies outside the page limit
					}
				case "missing-token":
					next = ""
				case "repeated-token":
					next = "same"
				}
				writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []any{}, "has_more": true, "page_token": next}})
			})
			deadline := 2 * time.Second
			if mode == "timeout" {
				deadline = 150 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), deadline)
			defer cancel()
			got, err := p.LoadMessageContext(ctx, replyContext{chatID: "oc_group", messageID: "trigger", contextEligible: true, contextTimeMs: time.Now().UnixMilli()}, time.Time{})
			if mode == "endless" {
				if err != nil || !got.Incomplete || calls.Load() != groupContextMaxPages {
					t.Fatalf("unbounded paging: %+v, %v, %d", got, err, calls.Load())
				}
			} else if err == nil || got.Incomplete {
				t.Fatal("unreadable history was reported complete")
			}
			if errors.Is(err, context.DeadlineExceeded) != (mode == "timeout") {
				t.Fatalf("unexpected deadline classification: %v", err)
			}
		})
	}
}

func TestGroupContextStopsBeforeRequiringAnotherPageToken(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	for _, tc := range []struct {
		name        string
		age         time.Duration
		wantCount   int
		wantLimited bool
	}{
		{"message limit", time.Second, 1, true},
		{"past window", time.Hour, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
				item := contextAPIMessage("m", "oc_group", "", "ou_a", "Alice", "msg", now.Add(-tc.age))
				writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []any{item}, "has_more": true}})
			})
			p.groupContext.maxMessages = 1
			got, err := p.LoadMessageContext(context.Background(), contextMediaTarget(now), time.Time{})
			if err != nil || calls.Load() != 1 || len(got.Messages) != tc.wantCount || got.Incomplete != tc.wantLimited {
				t.Fatalf("read should have stopped: %+v %v (%d calls)", got, err, calls.Load())
			}
		})
	}
}

func TestGroupContextRequiresExplicitMentionIncludingAttachments(t *testing.T) {
	p := &Platform{platformName: "feishu", botOpenID: "ou_bot", threadMode: threadIsolationTopicsOnly, groupContext: groupContextConfig{enabled: true}}
	chatType := "group"
	p.activeThreadSessions.Store("feishu:oc_group:root:om_root", time.Now())
	for _, kind := range []string{"text", "image", "file", "audio"} {
		msg := &larkim.EventMessage{ChatType: &chatType}
		if p.shouldDispatchGroupMessage(msg, kind, "oc_group", "feishu:oc_group:root:om_root", false) {
			t.Fatalf("unmentioned %s triggered a reply", kind)
		}
		bot := "ou_bot"
		msg.Mentions = []*larkim.MentionEvent{{Id: &larkim.UserId{OpenId: &bot}}}
		if !p.shouldDispatchGroupMessage(msg, kind, "oc_group", "feishu:oc_group:root:om_root", false) {
			t.Fatalf("mentioned %s ignored", kind)
		}
	}
	p.botOpenID = ""
	if p.shouldDispatchGroupMessage(&larkim.EventMessage{ChatType: &chatType}, "text", "oc_group", "key", false) {
		t.Fatal("unknown bot identity bypassed mention verification")
	}
}

func TestGroupContextCapabilityReportsConfigurationAndTarget(t *testing.T) {
	p := &Platform{}
	if got := p.RuntimeCapabilityAvailability("", nil)["recent_conversation_context"]; got.State != core.CapabilityUnavailable {
		t.Fatal(got)
	}
	p.groupContext.enabled = true
	if got := p.RuntimeCapabilityAvailability("", nil)["recent_conversation_context"]; got.State != core.CapabilityConditional {
		t.Fatal(got)
	}
	if got := p.RuntimeCapabilityAvailability("", replyContext{directUserID: "ou_user"})["recent_conversation_context"]; got.State != core.CapabilityUnavailable {
		t.Fatal(got)
	}
	if reflect.TypeOf(&interactivePlatform{Platform: p}).Implements(reflect.TypeOf((*core.MessageContextProvider)(nil)).Elem()) != true {
		t.Fatal("card wrapper lost context capability")
	}
}

func TestGroupContextPartialFailurePreservesTimeOrder(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	p, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page_token") != "" {
			writeJSON(t, w, map[string]any{"code": 99991672})
			return
		}
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []any{
			contextAPIMessage("new", "oc_group", "", "ou_b", "Bob", "newer", now.Add(-time.Minute)),
			contextAPIMessage("old", "oc_group", "", "ou_a", "Alice", "older", now.Add(-2*time.Minute)),
		}, "has_more": true, "page_token": "next"}})
	})
	got, err := p.LoadMessageContext(context.Background(), replyContext{chatID: "oc_group", contextEligible: true, contextTimeMs: now.UnixMilli()}, time.Time{})
	if err == nil || got.Incomplete || calls.Load() != 2 || len(got.Messages) != 2 || got.Messages[0].ID != "old" || got.Messages[1].ID != "new" {
		t.Fatalf("partial context lost order/bounds: %+v err=%v", got, err)
	}
}

func TestGroupContextMentionEventPreservesExplicitQuoteThroughCardWrapper(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	p, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open-apis/im/v1/messages/om_root" {
			root := contextAPIMessage("om_root", "oc_group", "omt_topic", "cli_context", "Assistant", "the alert being discussed", now.Add(-77*time.Minute))
			root["sender"].(map[string]string)["sender_type"] = "app"
			writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []any{root}}})
			return
		}
		if r.URL.Query().Get("container_id_type") != "thread" || r.URL.Query().Get("container_id") != "omt_topic" {
			t.Errorf("lost actual thread: %s", r.URL)
		}
		writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []any{contextAPIMessage("discussion", "oc_group", "omt_topic", "ou_alice", "Alice", "unmentioned fact", now.Add(-time.Minute))}, "has_more": false}})
	}, "/open-apis/im/v1/messages/om_root")
	p.dedup = &core.MessageDedup{}
	p.threadMode = threadIsolationTopicsOnly
	p.defaultGroupSharing = true
	p.userNameCache.Store("ou_bob", "Bob")
	p.chatNameCache.Store("oc_group", "Group")
	wrapper := &interactivePlatform{Platform: p}
	p.self = wrapper
	received := make(chan *core.Message, 1)
	p.handler = func(platform core.Platform, msg *core.Message) {
		if _, ok := platform.(core.MessageContextProvider); !ok {
			t.Error("wrapper dropped the context interface")
		}
		received <- msg
	}
	chat, chatType, thread, root, user, kind, senderType := "oc_group", "group", "omt_topic", "om_root", "ou_bob", "text", "user"
	body := `{"text":"@_user_1 what do you think?"}`
	created := strconv.FormatInt(now.UnixMilli(), 10)
	bot, key := p.botOpenID, "@_user_1"
	msg := &larkim.EventMessage{ChatId: &chat, ChatType: &chatType, ThreadId: &thread, RootId: &root, ParentId: &root, MessageType: &kind, Content: &body, CreateTime: &created}
	event := &larkim.P2MessageReceiveV1{Event: &larkim.P2MessageReceiveV1Data{Sender: &larkim.EventSender{SenderId: &larkim.UserId{OpenId: &user}, SenderType: &senderType}, Message: msg}}
	for _, id := range []string{"quiet-a", "quiet-b"} {
		msg.MessageId = &id
		if err := p.onMessage(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-received:
		t.Fatal("unmentioned discussion triggered an answer")
	default:
	}
	if calls.Load() != 0 {
		t.Fatal("unmentioned messages triggered history polling")
	}
	id := "mentioned"
	msg.MessageId = &id
	msg.Mentions = []*larkim.MentionEvent{{Key: &key, Id: &larkim.UserId{OpenId: &bot}}}
	if err := p.onMessage(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		if got.Content != "what do you think?" || got.ExtraContent != "" || calls.Load() != 0 {
			t.Fatalf("event fetched unbounded quote context early: %+v calls=%d", got, calls.Load())
		}
		provider := core.MessageContextProvider(wrapper)
		if !provider.MessageContextEnabled(got.ReplyCtx) {
			t.Fatal("authorized event lost context eligibility")
		}
		background, err := provider.LoadMessageContext(context.Background(), got.ReplyCtx, time.Time{})
		if err != nil || len(background.Messages) != 2 || background.Messages[0].Text != "unmentioned fact" || background.Messages[1].Text != "the alert being discussed" || calls.Load() != 2 {
			t.Fatalf("event context unavailable: %+v %v", background, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("mentioned event did not reach core")
	}
}

func TestGroupContextExplicitReferenceSharesSelectionAndMediaBudget(t *testing.T) {
	for _, incremental := range []bool{false, true} {
		t.Run(fmt.Sprintf("incremental=%v", incremental), func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Millisecond)
			old := now.Add(-31 * time.Minute)
			root := contextAPIMessage("reference", "oc_group", "", "ou_alice", "Alice", "", old)
			root["msg_type"] = "post"
			root["body"] = map[string]string{"content": `{"zh_cn":{"title":"Quoted screenshot","content":[[{"tag":"text","text":"Original problem"},{"tag":"img","image_key":"photo"}]]}}`}
			p, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("type") == "image" {
					_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nquoted image"))
					return
				}
				items := []any{root}
				if r.URL.Path == "/open-apis/im/v1/messages" {
					items = append(items, contextAPIMessage("new", "oc_group", "omt_topic", "ou_bob", "Bob", strings.Repeat("background ", 100), now.Add(-time.Second)))
				}
				writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": items, "has_more": false}})
			}, "/open-apis/im/v1/messages/reference", "/open-apis/im/v1/messages/reference/resources/photo")
			p.groupContext.maxMessages, p.groupContext.maxChars = 1, 512
			target := replyContext{chatID: "oc_group", threadID: "omt_topic", messageID: "trigger", contextEligible: true, contextTimeMs: now.UnixMilli(), contextRootID: "reference"}
			after := time.Time{}
			if incremental {
				after = now.Add(-time.Minute)
				target.contextParentID = "reference"
			}
			got, err := p.LoadMessageContext(context.Background(), target, after)
			if err != nil || len(got.Messages) != 1 || got.Messages[0].ID != "reference" || !got.Messages[0].Referenced || !got.Messages[0].Time.Equal(old) || !strings.Contains(got.Messages[0].Text, "Original problem") || calls.Load() != 2 {
				t.Fatalf("old quote lost priority, duplicated or changed timestamp: %+v, %v, calls=%d", got, err, calls.Load())
			}
			hydrated, err := p.HydrateMessageContext(context.Background(), got.MediaTarget, got.Messages)
			if err != nil || len(hydrated[0].Images) != 1 || hydrated[0].Incomplete || calls.Load() != 3 {
				t.Fatalf("old quoted image did not use existing media path: %+v, %v", hydrated, err)
			}
			// With no explicit reply, an engaged topic must not replay its root.
			target.contextParentID = ""
			got, err = p.LoadMessageContext(context.Background(), target, now.Add(-time.Minute))
			if err != nil || len(got.Messages) != 1 || got.Messages[0].ID != "new" || calls.Load() != 4 {
				t.Fatalf("ordinary incremental input replayed the root: %+v, %v", got, err)
			}
		})
	}
}

func TestGroupContextExplicitReferenceRetainsSnapshotAndScopeChecks(t *testing.T) {
	for _, invalid := range []string{"chat", "topic", "root-topic", "deleted", "recalled", "future", "edited", "missing", "failure"} {
		t.Run(invalid, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Millisecond)
			item := contextAPIMessage("reference", "oc_group", "omt_topic", "alice", "Alice", "private fact", now.Add(-time.Hour))
			switch invalid {
			case "chat":
				item["chat_id"] = "oc_other"
			case "topic", "root-topic":
				item["thread_id"] = "omt_other"
			case "deleted":
				item["deleted"] = true
			case "future":
				item["create_time"] = strconv.FormatInt(now.Add(time.Second).UnixMilli(), 10)
			case "edited":
				item["update_time"] = strconv.FormatInt(now.Add(time.Second).UnixMilli(), 10)
			}
			p, _ := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
				items, code := []any{}, 0
				if r.URL.Path != "/open-apis/im/v1/messages" && invalid != "missing" {
					items = append(items, item)
				}
				if invalid == "failure" && r.URL.Path != "/open-apis/im/v1/messages" {
					code = 999
				}
				writeJSON(t, w, map[string]any{"code": code, "data": map[string]any{"items": items, "has_more": false}})
			}, "/open-apis/im/v1/messages/reference")
			if invalid == "recalled" {
				p.markMessageRecalled("reference")
			}
			target := replyContext{chatID: "oc_group", threadID: "omt_topic", contextEligible: true, contextTimeMs: now.UnixMilli(), contextParentID: "reference"}
			if invalid == "root-topic" {
				target.contextRootID = "reference"
			}
			got, err := p.LoadMessageContext(context.Background(), target, time.Time{})
			if len(got.Messages) != 0 || (!got.Unreadable && err == nil) {
				t.Fatalf("invalid reference accepted or silently omitted: %+v %v", got, err)
			}
		})
	}
}

func TestGroupContextExplicitReferenceFallsBackToListedSource(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	root := contextAPIMessage("reference", "oc_group", "omt_topic", "alice", "Alice", "", now.Add(-time.Hour))
	root["msg_type"], root["body"] = "image", map[string]string{"content": `{"image_key":"photo"}`}
	p, calls := contextAPIPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("type") == "image" {
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nquoted image"))
			return
		}
		code := 0
		if r.URL.Path == "/open-apis/im/v1/messages/reference" {
			code = 999
		}
		writeJSON(t, w, map[string]any{"code": code, "data": map[string]any{"items": []any{root}, "has_more": false}})
	}, "/open-apis/im/v1/messages/reference", "/open-apis/im/v1/messages/reference/resources/photo")
	got, err := p.LoadMessageContext(context.Background(), replyContext{chatID: "oc_group", threadID: "omt_topic", contextEligible: true, contextTimeMs: now.UnixMilli(), contextParentID: "reference", contextRootID: "reference"}, time.Time{})
	if err == nil || len(got.Messages) != 1 || got.Messages[0].ID != "reference" || calls.Load() != 2 {
		t.Fatalf("list did not recover reference after Get failure: %+v %v", got, err)
	}
	hydrated, err := p.HydrateMessageContext(context.Background(), got.MediaTarget, got.Messages)
	if err != nil || len(hydrated[0].Images) != 1 || hydrated[0].Incomplete {
		t.Fatalf("recovered old image was not downloadable: %+v %v", hydrated, err)
	}
}

func TestGroupContextRefreshesInvalidTenantToken(t *testing.T) {
	now := time.Now().UTC()
	message := contextAPIMessage("om_history", "oc_group", "", "ou_a", "Alice", "earlier message", now.Add(-time.Minute))
	var tokens atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			token := fmt.Sprintf("token-%d", tokens.Add(1))
			writeJSON(t, w, map[string]any{"code": 0, "expire": 7200, "tenant_access_token": token})
		case "/open-apis/im/v1/messages":
			if r.Header.Get("Authorization") != "Bearer token-2" {
				writeJSON(t, w, map[string]any{"code": 99991663, "msg": "Invalid access token for authorization"})
				return
			}
			writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []any{message}}})
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg, _ := parseGroupContextConfig(map[string]any{"group_context": true})
	p := &Platform{platformName: "feishu", appID: "cli_context_retry", appSecret: "test-secret", domain: server.URL, groupContext: cfg}
	p.client = lark.NewClient(p.appID, p.appSecret, lark.WithOpenBaseUrl(server.URL), lark.WithHttpClient(server.Client()))
	rctx := replyContext{chatID: "oc_group", messageID: "om_current", contextEligible: true, contextTimeMs: now.UnixMilli()}
	got, err := p.LoadMessageContext(context.Background(), rctx, time.Time{})
	if err != nil || len(got.Messages) != 1 || got.Messages[0].ID != "om_history" || tokens.Load() != 2 {
		t.Fatalf("history = %+v, err = %v, token requests = %d", got, err, tokens.Load())
	}
}
