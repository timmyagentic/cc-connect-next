package core

import (
	"context"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/internal/updatechannel"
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
	if got := p.sentTexts(); len(got) != 0 || checks != 0 {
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
	if len(p.sentTexts()) != 0 {
		t.Fatal("ignored opt-out")
	}
	e.cmdUpgrade(p, m, []string{"resume"})
	n.CheckOnce()
	if len(p.sentTexts()) != 1 || !strings.Contains(p.sentTexts()[0], "Codex on Lark") {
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

func TestTransitionOnlyAnnouncesThePublishedStableRelease(t *testing.T) {
	withCurrentVersion(t, "v0.4.1")
	p := &stubCardPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}
	e := NewEngine("demo", &stubAgent{}, []Platform{p}, "", LangChinese)
	e.SetAdminFrom("ou_admin")
	e.SetDataDir(t.TempDir())
	e.SetTransitionCheck(func(context.Context, bool) ([]MsgKey, string) {
		t.Fatal("a notice cannot probe or install")
		return nil, ""
	})
	dir := t.TempDir()
	var candidate *ReleaseInfo
	run := func() {
		n := NewUpdateNotifier(dir)
		n.RegisterEngine("demo", e)
		n.checkFn = func(string) (*ReleaseInfo, error) { return candidate, nil }
		n.CheckOnce()
	}
	run()
	candidate = &ReleaseInfo{TagName: "v0.5.0-beta.4", Prerelease: true, Channel: "beta"}
	run()
	if len(p.sentCards) != 0 {
		t.Fatal("unexpected preparation or beta message")
	}
	candidate = &ReleaseInfo{TagName: "v0.5.1", Channel: "stable", HTMLURL: "https://github.com/timmyagentic/codex-on-lark/releases/tag/v0.5.1", Body: "### 更新亮点\n- release details"}
	run()
	run()
	if len(p.sentCards) != 1 {
		t.Fatalf("expected one notice across restarts, got %d", len(p.sentCards))
	}
	card := p.sentCards[0]
	if card.Header == nil || !strings.Contains(card.Header.Title, "Codex on Lark") || !strings.Contains(card.Header.Title, candidate.TagName) {
		t.Fatalf("release header: %+v", card.Header)
	}
	body := cardMarkdown(card)
	for _, want := range []string{"CC Connect Next", "飞书", "备份", "重启", "历史会话"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "/upgrade") || strings.Contains(body, "transition check") || strings.Contains(body, "release details") {
		t.Fatal(body)
	}
	if labels := strings.Join(cardButtonLabels(card), "|"); labels != "查看更新|直接更新" {
		t.Fatal(labels)
	}
	buttons := feedbackAskButtons(t, card)
	const prefix = "cmd:/upgrade stable direct "
	if buttons[0].Value != "cmd:/upgrade stable" || !strings.HasPrefix(buttons[1].Value, prefix) {
		t.Fatal(buttons)
	}
	id := strings.TrimPrefix(buttons[1].Value, prefix)
	if e.updateIntents.takeDirectCard("feishu", "ou_other", "stable", id) != "" || e.updateIntents.takeDirectCard("feishu", "ou_admin", "stable", id) != candidate.TagName {
		t.Fatal("lost recipient or version binding")
	}
}

func TestTransitionSpecialCopyExcludesMaintenanceAndOptInBeta(t *testing.T) {
	e, _ := newUpdateNoticeTestEngine(t, "test")
	e.SetTransitionCheck(func(context.Context, bool) ([]MsgKey, string) { return nil, "" })
	for _, rel := range []ReleaseInfo{{TagName: "v0.4.2", Channel: "stable"}, {TagName: "v0.5.0-beta.4", Channel: "beta", Prerelease: true}} {
		card := e.updateNoticeCard(rel, updatechannel.Channel(rel.Channel), "opaque")
		if card.Header != nil && strings.Contains(card.Header.Title, "Codex on Lark") {
			t.Fatal("wrong release", rel.TagName)
		}
		if strings.Contains(cardMarkdown(card), "prepare") || strings.Contains(strings.Join(cardButtonLabels(card), " "), "Check compatibility") {
			t.Fatal("extra preparation step")
		}
	}
}
