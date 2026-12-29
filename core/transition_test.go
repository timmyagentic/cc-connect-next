package core

import (
	"context"
	"strings"
	"testing"
)

func TestTransitionNoticeAndKeepAreScopedToExplicitPrivateAdmin(t *testing.T) {
	withCurrentVersion(t, "v0.4.1")
	e, p := newUpdateNoticeTestEngine(t, "feishu")
	e.SetDataDir(t.TempDir())
	checks := 0
	e.SetTransitionCheck(func(context.Context, bool) ([]MsgKey, string) { checks++; return nil, "" })
	n, _ := newTestNotifier(t, nil)
	n.RegisterEngine("demo", e)
	n.CheckOnce()
	n.CheckOnce()
	if got := p.sentTexts(); len(got) != 1 || !strings.Contains(got[0], "/upgrade prepare") || checks != 0 {
		t.Fatal(got, checks)
	}
	m := &Message{Platform: "feishu", UserID: "ou_admin", SessionKey: "test:x"}
	e.cmdUpgrade(p, m, []string{"keep"})
	if e.hasTransitionMarker("keep") {
		t.Fatal("group changed preferences")
	}
	m.IsDirect = true
	e.cmdUpgrade(p, m, []string{"keep"})
	if !e.hasTransitionMarker("keep") {
		t.Fatal("missing opt-out")
	}
	n.checkFn = func(string) (*ReleaseInfo, error) { return &ReleaseInfo{TagName: "v0.5.0"}, nil }
	n.CheckOnce()
	if len(p.sentTexts()) != 1 {
		t.Fatal("ignored opt-out")
	}
	e.cmdUpgrade(p, m, []string{"resume"})
	n.CheckOnce()
	if len(p.sentTexts()) != 2 {
		t.Fatal("did not resume")
	}
}
func TestTransitionRechecksBeforeApplyingExactPlan(t *testing.T) {
	withCurrentVersion(t, "v0.4.1")
	p := &stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetAdminFrom("ou_admin")
	e.SetDataDir(t.TempDir())
	svc := &stubCoreUpdateService{plan: PreparedUpdate{Available: true, Release: ReleaseInfo{TagName: "v0.5.0"}, token: "exact"}}
	e.SetUpdateService(svc)
	called := []bool{}
	e.SetTransitionCheck(func(_ context.Context, save bool) ([]MsgKey, string) {
		called = append(called, save)
		if save {
			return []MsgKey{MsgBridgeBackupError}, ""
		}
		return nil, ""
	})
	msg := &Message{Platform: "feishu", UserID: "ou_admin", SessionKey: "test:session", IsDirect: true}
	e.cmdUpgrade(p, msg, nil)
	p.mu.Lock()
	action := feedbackAskButtons(t, p.repliedCards[1])[0].Value
	p.mu.Unlock()
	e.handleCommand(p, msg, strings.TrimPrefix(action, "cmd:"))
	if svc.applyCalls != 0 || len(called) != 2 || called[0] || !called[1] {
		t.Fatal(svc.applyCalls, called)
	}
}
func TestTransitionThreshold(t *testing.T) {
	for tag, want := range map[string]bool{"v0.4.2": false, "v0.5.0-beta.4": true, "v0.5.0": true, "v1.0.0": true} {
		if IsProductTransition(tag) != want {
			t.Fatal(tag)
		}
	}
}

func TestTransitionCardRetainsPinnedReviewAndDirectUpdate(t *testing.T) {
	e, _ := newUpdateNoticeTestEngine(t, "test")
	e.SetTransitionCheck(func(_ context.Context, _ bool) ([]MsgKey, string) { return nil, "" })
	card := e.updateNoticeCard(ReleaseInfo{TagName: "v0.5.0", HTMLURL: "https://github.com/timmyagentic/codex-on-lark/releases/tag/v0.5.0"}, "stable", "opaque")
	btns := feedbackAskButtons(t, card)
	for _, want := range []string{"cmd:/upgrade prepare", "cmd:/upgrade stable", "cmd:/upgrade stable direct opaque"} {
		found := false
		for _, b := range btns {
			if b.Value == want {
				found = true
			}
		}
		if !found {
			t.Fatal(want, btns)
		}
	}
}
