package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestManagementMaintenancePreflightFencesAndReopensWork(t *testing.T) {
	for _, abort := range []bool{false, true} {
		name := "failure"
		if abort {
			name = "cancel"
		}
		t.Run(name, func(t *testing.T) {
			f := newMaintenanceFixture(t)
			started, finish := make(chan struct{}), make(chan struct{})
			f.e.SetUpdatePreflightFunc(func(ctx context.Context) error {
				close(started)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-finish:
					return errors.New("blocked")
				}
			})
			u := f.plan(t)
			state := f.call(t, "POST", "/confirm", confirmJSON(u.ID), 202)
			if state.Update.Stage != "waiting" || !state.Update.CanCancel {
				t.Fatalf("unexpected state %+v", state)
			}
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("preflight did not run")
			}
			if release, err := f.e.beginUpdateWork(); err == nil {
				release()
				t.Fatal("accepted work in preflight after 202")
			}
			if abort {
				f.call(t, "POST", "/cancel", `{"id":"`+u.ID+`"}`, 200)
				f.await(t, "cancelled")
			} else {
				close(finish)
				if got := f.await(t, "failed"); got.Reason != "preflight_failed" {
					t.Fatalf("bad failure %+v", got)
				}
			}
			if release, err := f.e.beginUpdateWork(); err != nil {
				t.Fatal("admission stuck")
			} else {
				release()
			}
			if f.service.applyCalls != 0 {
				t.Fatal("installed after aborted preflight")
			}
		})
	}
}

func TestUpdateExperience_PreflightCancellationRetiresChatConsent(t *testing.T) {
	p := updateTestPlatform()
	f := newMaintenanceFixture(t, p)
	f.e.SetAdminFrom("admin")
	started, done := make(chan struct{}), make(chan struct{})
	f.e.SetUpdatePreflightFunc(func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	msg, token := reviewedUpdate(t, f.e, p)
	go func() { defer close(done); f.e.cmdUpgradeConfirm(p, msg, token) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("preflight did not run")
	}
	f.e.cancelUpdate(p, msg, token)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("preflight ignored cancellation")
	}
	if _, ok := f.e.pendingUpdatePlan(msg.SessionKey, msg.UserID, token); ok || f.e.updateIntents.askActive(msg.SessionKey) {
		t.Fatal("cancelled plan or natural-language consent still active")
	}
	f.e.SetUpdatePreflightFunc(nil)
	if f.e.maybeHandleUpdateIntent(p, msg, "好") {
		t.Fatal("ordinary assent consumed after cancellation")
	}
	f.e.cmdUpgradeConfirm(p, msg, token)
	if f.service.applyCalls != 0 {
		t.Fatal("delayed confirmation installed cancelled plan")
	}
}

func TestManagementMaintenanceChatReviewDoesNotSupersedeWebPlan(t *testing.T) {
	p := updateTestPlatform()
	f := newMaintenanceFixture(t, p)
	f.e.SetAdminFrom("admin")
	chat := &stubCoreUpdateService{plan: f.service.plan}
	chat.plan.token = "chat-only"
	f.e.SetUpdateService(chat)
	f.service.applyErr = errors.New("stop before restart")
	web := f.plan(t)
	reviewedUpdate(t, f.e, p)
	f.call(t, "POST", "/confirm", confirmJSON(web.ID), 202)
	f.await(t, "failed")
	if chat.prepareCalls != 1 || chat.applyCalls != 0 || f.service.prepareCalls != 1 || f.service.applyCalls != 1 || f.service.appliedPlan.token != "opaque-fake-plan" {
		t.Fatal("chat and Web shared a plan generation")
	}
}

type boundPersistentUpdatePlatform struct {
	*persistentUpdatePlatform
	binding string
}

func (p *boundPersistentUpdatePlatform) RuntimeBindingID() string { return p.binding }
func newBoundPersistentPlatform(binding string) *boundPersistentUpdatePlatform {
	return &boundPersistentUpdatePlatform{&persistentUpdatePlatform{updateExperiencePlatform: *updateTestPlatform()}, binding}
}

func TestUpdateExperience_ReceiptPinnedToOriginalBotAcrossRestart(t *testing.T) {
	a, b := newBoundPersistentPlatform("bot-a"), newBoundPersistentPlatform("bot-b")
	f := newMaintenanceFixture(t, a, b)
	f.e.SetAdminFrom("admin")
	f.e.SetUpdateNoticeBinding(BindingFingerprint(b.binding))
	if !f.e.NotifyUpdateAvailable(&f.service.plan.Release) || len(b.sentCards) != 1 {
		t.Fatal("missing private notice on B")
	}
	action := updateButtonCommand(t, b.sentCards[0], "Update now")
	f.e.ReceiveMessage(b, &Message{Platform: b.Name(), UserID: "admin", SessionKey: "test:origin:admin", ReplyCtx: "private-card", IsDirect: true, IsCardAction: true, Content: action})
	select {
	case <-RestartCh:
	case <-time.After(2 * time.Second):
		t.Fatal("did not queue simulated restart")
	}
	r, err := readUpdateRecord(f.e.dataDir)
	if err != nil || r.BindingFingerprint != BindingFingerprint(b.binding) || r.Stage != "restarting" {
		t.Fatalf("missing original application binding %+v %v", r, err)
	}
	CurrentVersion = r.TargetVersion
	a, b = newBoundPersistentPlatform("bot-a"), newBoundPersistentPlatform("bot-b")
	a.failEdits = true // the former bug would create a replacement through A
	next := NewEngine("demo", &stubAgent{}, []Platform{a, b}, "", LangEnglish)
	next.dataDir = f.e.dataDir
	next.SetUpdateNoticeBinding(BindingFingerprint(a.binding))
	next.markPlatformReady(a)
	next.RecoverUpdateResult()
	if a.replacements != 0 || len(a.references) > 0 || len(b.references) > 0 {
		t.Fatal("offline B was redirected to A")
	}
	next.markPlatformReady(b)
	next.RecoverUpdateResult()
	if a.replacements != 0 || len(a.references) != 0 || len(b.references) != 1 || b.references[0] != `"private-card"` {
		t.Fatalf("incorrect recovery A=%v B=%v replacements=%d", a.references, b.references, a.replacements)
	}
	for _, bindings := range [][]string{{"bot-a"}, {"bot-b", "bot-b"}} {
		var ps []Platform
		for _, id := range bindings {
			ps = append(ps, newBoundPersistentPlatform(id))
		}
		e := NewEngine("demo", &stubAgent{}, ps, "", LangEnglish)
		e.markPlatformReady(ps[0])
		if e.updateReceiptPlatform(r) != nil {
			t.Fatalf("misrouted receipt to %v", bindings)
		}
	}
	r.BindingFingerprint = ""
	if next.updateReceiptPlatform(r) != nil {
		t.Fatal("ambiguous legacy receipt resolved by name")
	}
}

func TestUpdateExperience_SharedGroupCannotConfirmOrCancelAnotherBotsReview(t *testing.T) {
	a, b := newBoundPersistentPlatform("bot-a"), newBoundPersistentPlatform("bot-b")
	f := newMaintenanceFixture(t, a, b)
	f.e.SetAdminFrom("admin")
	msg := &Message{Platform: b.Name(), SessionKey: "test:shared:group", UserID: "admin", ReplyCtx: "group-card", IsCardAction: true}
	f.e.cmdUpgrade(b, msg, nil)
	f.e.updateServiceMu.Lock()
	token := f.e.uniqueUpdateTokenLocked(msg.SessionKey, msg.UserID)
	f.e.updateServiceMu.Unlock()
	if token == "" {
		t.Fatal("missing group review")
	}
	before := len(b.references)
	f.e.cancelUpdate(a, msg, token)
	f.e.cmdUpgradeConfirm(a, msg, token)
	if _, ok := f.e.pendingUpdatePlan(msg.SessionKey, msg.UserID, token); !ok || len(b.references) != before || f.service.applyCalls != 0 {
		t.Fatal("another application consumed the review or changed the original group's card")
	}
	f.e.cancelUpdate(b, msg, token)
	if _, ok := f.e.pendingUpdatePlan(msg.SessionKey, msg.UserID, token); ok {
		t.Fatal("original application could not cancel")
	}
}
