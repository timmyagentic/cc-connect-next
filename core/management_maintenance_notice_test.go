package core

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

type boundNoticeStub struct {
	*updateNoticeDirectStub
	app string
}

func (p *boundNoticeStub) RuntimeBindingID() string { return p.app }
func newBoundNoticeStub(id string) *boundNoticeStub {
	return &boundNoticeStub{newUpdateNoticeDirectStub("chat"), "bot-application-" + id}
}

func TestManagementMaintenanceNoticeBindsOneSenderAndOnlyProjectAdmins(t *testing.T) {
	one, two, other := newBoundNoticeStub("1111"), newBoundNoticeStub("2222"), newBoundNoticeStub("3333")
	f := newMaintenanceFixture(t, one, two)
	f.e.SetAdminFrom("private-admin-1111,private-admin-2222")
	f.e.markPlatformReady(one)
	f.e.markPlatformReady(two)
	otherProject := NewEngine("second", &stubAgent{}, []Platform{other}, "", LangEnglish)
	otherProject.SetUpdateCoordinator(f.e.updates())
	otherProject.SetAdminFrom("private-admin-3333")
	f.RegisterEngine(otherProject.name, otherProject)
	var saved string
	writes := 0
	f.SetMaintenance("stable", true, func(project, previous, binding, admin string) error {
		if project != "demo" || previous != saved || admin != "private-admin-1111,private-admin-2222" {
			t.Fatal("wrong project, recipients or previous binding")
		}
		if binding == BindingFingerprint(one.app) {
			return errors.New("sensitive-internal-detail")
		}
		saved = binding
		writes++
		return nil
	})
	first := f.get(t).Notices[0]
	if first.Reason != "ambiguous" || first.Selected != "" || len(first.Bots) != 2 || first.AdminCount != 2 || len(first.AdminHints) != 2 || !first.CanSave {
		t.Fatalf("bad status: %+v", first)
	}
	if f.e.NotifyUpdateAvailable(&f.service.plan.Release) {
		t.Fatal("automatic mode picked one of two applications")
	}
	patch := func(project, binding string, code int) maintenanceStatus {
		t.Helper()
		return f.call(t, "PATCH", "/notice", fmt.Sprintf(`{"project":%q,"binding":%q,"previous":%q}`, project, binding, saved), code)
	}
	patch("demo", BindingFingerprint(other.app), 409)
	patch("second", BindingFingerprint(two.app), 409)
	patch("demo", two.app, 409)
	patch("missing", "", 409)
	if writes != 0 {
		t.Fatal("invalid selection reached persistence")
	}
	selected := patch("demo", BindingFingerprint(two.app), 200).Notices[0]
	if saved != BindingFingerprint(two.app) || selected.Binding != saved || selected.Selected != saved || selected.Reason != "" || !selected.Bots[1].Ready {
		t.Fatalf("selection not applied %+v", selected)
	}
	f.call(t, "PATCH", "/notice", `{"project":"demo","binding":""}`, 400)
	f.call(t, "PATCH", "/notice", `{"project":"demo","binding":"","previous":null}`, 400)
	f.call(t, "PATCH", "/notice", `{"project":"demo","binding":"","previous":""}`, 409)
	if writes != 1 || f.e.noticeBinding() != selected.Binding {
		t.Fatal("stale page overwrote a newer selection")
	}
	patch("demo", BindingFingerprint(one.app), 409)
	if f.e.noticeBinding() != saved || len(two.directSnapshot()) != 0 {
		t.Fatal("failed save switched bot or sent a message")
	}
	if !f.e.NotifyUpdateAvailable(&f.service.plan.Release) {
		t.Fatal("private delivery failed")
	}
	calls := two.directSnapshot()
	if len(calls) != 2 || calls[0].userID != "private-admin-1111" || calls[1].userID != "private-admin-2222" || len(one.directSnapshot())+len(other.directSnapshot()) > 0 {
		t.Fatal("wrong sender or wrong recipients")
	}
	two.failUsers = map[string]error{"private-admin-2222": errors.New("offline")}
	if f.e.NotifyUpdateAvailable(&f.service.plan.Release) || len(one.directSnapshot()) != 0 {
		t.Fatal("failed delivery fell back to another bot")
	}
	patch("demo", "", 200)
	if f.e.noticeBinding() != "" || f.e.NotifyUpdateAvailable(&f.service.plan.Release) {
		t.Fatal("cleared binding did not restore ambiguity")
	}
}

func TestManagementMaintenanceNoticeMissingDuplicateWildcardNeverFallsBack(t *testing.T) {
	one := newBoundNoticeStub("one")
	f := newMaintenanceFixture(t, one)
	f.e.SetAdminFrom("admin")
	f.e.SetUpdateNoticeBinding(BindingFingerprint("removed"))
	if n := f.get(t).Notices[0]; n.Reason != "missing_binding" || n.Selected != "" || f.e.NotifyUpdateAvailable(&f.service.plan.Release) {
		t.Fatalf("missing binding: %+v", n)
	}
	f.e.SetUpdateNoticeBinding(BindingFingerprint(one.app))
	f.e.SetAdminFrom("*")
	if n := f.get(t).Notices[0]; n.Reason != "no_admin" || n.AdminCount != 0 || f.e.NotifyUpdateAvailable(&f.service.plan.Release) {
		t.Fatalf("wildcard: %+v", n)
	}
	f.e.SetAdminFrom("admin")
	f.e.AddPlatform(newBoundNoticeStub("one"))
	if n := f.get(t).Notices[0]; n.Reason != "ambiguous" || len(n.Bots) > 0 || f.e.NotifyUpdateAvailable(&f.service.plan.Release) {
		t.Fatalf("duplicate: %+v", n)
	}
	if len(one.directSnapshot()) > 0 {
		t.Fatal("ambiguous recipient received data")
	}
}

type boundUpdateCardStub struct {
	*updateExperiencePlatform
	id string
}

func (p *boundUpdateCardStub) RuntimeBindingID() string { return p.id }

func TestUpdateNoticeBindingPrivateCardAndManifestFollowSelectedApplication(t *testing.T) {
	a := &boundUpdateCardStub{updateTestPlatform(), "one"}
	b := &boundUpdateCardStub{updateTestPlatform(), "two"}
	f := newMaintenanceFixture(t, a, b)
	f.e.SetAdminFrom("admin")
	f.e.SetUpdateNoticeBinding(BindingFingerprint(b.id))
	for _, p := range []*boundUpdateCardStub{a, b} {
		caps := f.e.platformRuntimeCapabilities(p, PlatformStatus{Ready: true}, capabilitySnapshot{})
		got := findRuntimeFeature(t, caps.Capabilities, "direct_update").Availability.State
		if (p == a && got != CapabilityUnavailable) || (p == b && got != CapabilityConditional) {
			t.Fatalf("wrong shortcut state %s: %s", p.id, got)
		}
	}
	if !f.e.NotifyUpdateAvailable(&f.service.plan.Release) || len(a.sentCards) != 0 || len(b.sentCards) != 1 {
		t.Fatal("wrong card destination")
	}
	content := updateButtonCommand(t, b.sentCards[0], "Update now")
	click := func(p Platform) {
		f.e.ReceiveMessage(p, &Message{Platform: p.Name(), SessionKey: "test:admin", UserID: "admin", IsDirect: true, IsCardAction: true, Content: content, ReplyCtx: "card"})
	}
	click(a)
	if f.service.prepareCalls != 0 {
		t.Fatal("another same-name application consumed a card")
	}
	f.e.SetUpdateNoticeBinding(BindingFingerprint(a.id))
	click(b)
	if f.service.prepareCalls != 0 {
		t.Fatal("former sender could still exercise the old approval")
	}
	if !f.e.NotifyUpdateAvailable(&f.service.plan.Release) {
		t.Fatal("new sender unavailable")
	}
	content = updateButtonCommand(t, a.sentCards[0], "Update now")
	key := directUpdateNoticeKey(platformToolBindingKey(a), "admin")
	f.e.updateIntents.noticeAt[key] = time.Now().Add(-updateNoticeConsentTTL - time.Second)
	click(a)
	if f.service.prepareCalls != 0 {
		t.Fatal("expired card reached installer")
	}
}

func TestUpdateCoordinatorRestartReservationCannotBeStolenOrStranded(t *testing.T) {
	f := newMaintenanceFixture(t)
	c := f.e.updates()
	req := RestartRequest{SessionKey: "request"}
	finish, ok := f.reserveIdleWindow()
	if !ok {
		t.Fatal("idle window unavailable")
	}
	if f.e.queueServiceRestart(req) || c.reserveRestart() || f.e.queueReservedRestart(req) {
		t.Fatal("chat interrupted reload")
	}
	finish(false)
	if !c.reserveRestart() || c.reserveRestart() || f.e.queueServiceRestart(req) {
		t.Fatal("replaced a deferred reservation")
	}
	RestartCh <- RestartRequest{SessionKey: "channel occupied"}
	if f.e.queueReservedRestart(req) {
		t.Fatal("full queue reported success")
	}
	<-RestartCh
	if !c.reserveRestart() || !f.e.queueReservedRestart(req) {
		t.Fatal("dispatch failure stranded reservation")
	}
	if got := <-RestartCh; got.SessionKey != req.SessionKey {
		t.Fatal("wrong deferred request")
	}
	if f.e.queueServiceRestart(req) || f.e.queueReservedRestart(req) || c.reserveRestart() {
		t.Fatal("repeated queued restart")
	}
	second := NewEngine("second", &stubAgent{}, nil, "", LangEnglish)
	if !second.queueServiceRestart(req) {
		t.Fatal("normal chat restart blocked")
	}
	<-RestartCh
}
