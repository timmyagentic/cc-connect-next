package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/timmyagentic/codex-on-lark/internal/appfeatures"
)

type maintenanceFixture struct {
	*ManagementServer
	h       http.Handler
	e       *Engine
	service *maintenanceFake
}

type maintenanceFake struct{ stubCoreUpdateService }

func (*maintenanceFake) UpdateInstallationKind() string { return "npm" }
func (*maintenanceFake) UpdateExecutablePath() string {
	return filepath.Join(os.TempDir(), "never-run-fake-executable")
}

func newMaintenanceFixture(t *testing.T, platforms ...Platform) *maintenanceFixture {
	t.Helper()
	withCurrentVersion(t, "v1.0.0")
	drainTestRestartRequests()
	t.Cleanup(drainTestRestartRequests)
	e := NewEngine("demo", &stubAgent{}, platforms, "", LangEnglish)
	e.dataDir = t.TempDir()
	e.SetUpdateCoordinator(NewUpdateCoordinator())
	s := &maintenanceFake{}
	s.plan = PreparedUpdate{Available: true, Release: ReleaseInfo{TagName: "v1.2.0", Channel: "stable", Body: "Review this release"}, ArchiveAsset: "fixture@1.2.0", token: "opaque-fake-plan"}
	s.result = UpdateResult{Updated: true, Release: s.plan.Release}
	e.SetUpdateService(s)
	m := NewManagementServer(0, "admin-test", nil)
	m.RegisterEngine(e.name, e)
	m.SetMaintenance("stable", true, nil)
	m.maintenance.service = s
	return &maintenanceFixture{m, m.buildHandler(http.NewServeMux()), e, s}
}

func (f *maintenanceFixture) call(t *testing.T, method, path, body string, want int) maintenanceStatus {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1/maintenance"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer admin-test")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	var envelope struct {
		OK   bool              `json:"ok"`
		Data maintenanceStatus `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil || w.Code != want || envelope.OK != (want < 400) {
		t.Fatalf("%s %s: %d %s, want %d: %v", method, path, w.Code, w.Body.String(), want, err)
	}
	for _, secret := range []string{"opaque-fake-plan", "never-run-fake-executable", "sensitive-internal-detail", "private-admin-", "bot-application-", "chat-approval-id"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("leaked %s: %s", secret, w.Body.String())
		}
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cacheable maintenance response")
	}
	return envelope.Data
}
func (f *maintenanceFixture) get(t *testing.T) maintenanceStatus {
	t.Helper()
	return f.call(t, "GET", "", "", 200)
}
func (f *maintenanceFixture) plan(t *testing.T) maintenanceUpdate {
	t.Helper()
	u := f.call(t, "POST", "/check", "{}", 200).Update
	if u.Stage != "available" || !u.CanConfirm || !u.CanCancel || u.ID == "" || !u.ExpiresAt.After(time.Now()) || u.TargetVersion != "v1.2.0" || u.ArchiveAsset != "fixture@1.2.0" || u.Notes == "" {
		t.Fatalf("not a reviewable plan: %+v", u)
	}
	return u
}
func confirmJSON(id string) string {
	return fmt.Sprintf(`{"id":%q,"channel":"stable","target_version":"v1.2.0"}`, id)
}
func (f *maintenanceFixture) await(t *testing.T, stage string) maintenanceUpdate {
	t.Helper()
	var out maintenanceStatus
	waitUpdate(t, func() bool { out = f.get(t); return out.Update.Stage == stage && out.CanCheck })
	return out.Update
}

func TestManagementMaintenanceReadOnlyAdminAndStrictRequests(t *testing.T) {
	f := newMaintenanceFixture(t)
	for _, path := range []string{"", "/check", "/confirm", "/cancel", "/notice", "?token=admin-test"} {
		r := httptest.NewRequest("POST", "/api/v1/maintenance"+path, nil)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("unauthenticated %q: %d", path, w.Code)
		}
	}
	if got := f.get(t); !got.CanCheck || got.Update.Stage != "idle" || got.CurrentVersion != "v1.0.0" || got.Channel != "stable" || got.Installation != "npm" {
		t.Fatalf("bad initial state: %+v", got)
	}
	f.call(t, "GET", "/check", "", 405)
	for _, body := range []string{`{"channel":"beta"}`, `{"url":"file:///test"}`, `{"target_version":"v9.0.0"}`, `{} {}`, `null`, `[]`, strings.Repeat(" ", 4097) + "{}"} {
		f.call(t, "POST", "/check", body, 400)
	}
	f.call(t, "POST", "/confirm", `{"id":"x","channel":"stable","target_version":"v1.2.0","path":"/tmp"}`, 400)
	f.call(t, "POST", "/confirm", confirmJSON("unknown"), 409)
	f.call(t, "POST", "/cancel", `{"id":"a","id":"b"}`, 400)
	f.call(t, "PATCH", "/notice", `{"project":"demo","binding":null}`, 400)
	if f.service.prepareCalls != 0 || f.service.applyCalls != 0 {
		t.Fatal("passive or malformed request invoked the service")
	}
	if files, err := os.ReadDir(f.e.dataDir); err != nil || len(files) != 0 {
		t.Fatalf("read changed disk: %v %v", files, err)
	}
	CurrentVersion = "dev"
	if got := f.get(t); got.CanCheck || got.Reason != "dev_build" {
		t.Fatalf("dev build: %+v", got)
	}
	f.call(t, "POST", "/check", "{}", 409)
}

func TestManagementMaintenancePlanValidationExpiryAndReplay(t *testing.T) {
	f := newMaintenanceFixture(t)
	one := f.plan(t)
	two := f.plan(t)
	f.call(t, "POST", "/confirm", confirmJSON(one.ID), 409)
	body := confirmJSON(two.ID)
	f.call(t, "POST", "/confirm", strings.Replace(body, "stable", "beta", 1), 409)
	f.call(t, "POST", "/confirm", strings.Replace(body, "v1.2.0", "v1.3.0", 1), 409)
	f.e.SetUpdateChannel("beta")
	if got := f.get(t); got.Update.CanConfirm || got.Reason != "channel_mismatch" {
		t.Fatalf("allowed changed channel %+v", got)
	}
	f.call(t, "POST", "/confirm", body, 409)
	f.e.SetUpdateChannel("stable")
	f.maintenance.check.status.ExpiresAt = time.Now().Add(-time.Second)
	if got := f.get(t).Update; got.Stage != "expired" || got.CanConfirm || got.CanCancel {
		t.Fatalf("expired plan %+v", got)
	}
	f.call(t, "POST", "/confirm", body, 409)
	f.call(t, "POST", "/cancel", `{"id":"`+two.ID+`"}`, 409)
	three := f.plan(t)
	f.call(t, "POST", "/cancel", `{"id":"`+three.ID+`"}`, 200)
	f.call(t, "POST", "/confirm", confirmJSON(three.ID), 409)
	if f.service.applyCalls != 0 {
		t.Fatal("invalid plan reached installer")
	}
	for _, tag := range []string{"v0.9.0", "v1.0.0", "v1.2.0-beta.2", "bad"} {
		f.service.plan.Release.TagName = tag
		if got := f.call(t, "POST", "/check", "{}", 200).Update; got.Reason != "plan_mismatch" || got.CanConfirm || got.ID != "" {
			t.Fatalf("accepted %s: %+v", tag, got)
		}
	}
	f.service.plan.Release = ReleaseInfo{TagName: "v1.2.0-beta.1", Channel: "beta", Prerelease: true}
	if got := f.call(t, "POST", "/check", "{}", 200).Update; got.Reason != "plan_mismatch" {
		t.Fatalf("wrong channel %+v", got)
	}
	f.e.SetUpdateChannel("beta")
	f.e.SetUpdateService(f.service)
	f.SetMaintenance("beta", true, nil)
	if got := f.call(t, "POST", "/check", "{}", 200).Update; got.Stage != "available" || !got.CanConfirm {
		t.Fatalf("beta rejected %+v", got)
	}
	f.service.plan.Available = false
	if got := f.call(t, "POST", "/check", "{}", 200).Update; got.Stage != "up_to_date" || got.CanConfirm {
		t.Fatalf("not current: %+v", got)
	}
}

func TestManagementMaintenanceCancelDuringCheck(t *testing.T) {
	f := newMaintenanceFixture(t)
	s := &blockingCheckService{started: make(chan struct{})}
	f.maintenance.service = s
	done := make(chan string, 1)
	go func() { done <- f.checkMaintenance(context.Background()) }()
	select {
	case <-s.started:
	case <-time.After(2 * time.Second):
		t.Fatal("check never started")
	}
	u := f.get(t).Update
	if u.Stage != "checking" || !u.CanCancel || u.CanConfirm {
		t.Fatalf("checking: %+v", u)
	}
	f.call(t, "POST", "/check", "{}", 409)
	f.call(t, "POST", "/cancel", `{"id":"`+u.ID+`"}`, 200)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("check never stopped")
	}
	if s.calls.Load() != 1 || f.get(t).Update.Stage != "cancelled" {
		t.Fatal("check cancellation not final")
	}
}

func TestManagementMaintenanceConfirmsOnceWaitsForEveryProjectAndCancels(t *testing.T) {
	f := newMaintenanceFixture(t)
	c := f.e.updates()
	other := NewEngine("other", &stubAgent{}, nil, "", LangEnglish)
	other.SetUpdateCoordinator(c)
	f.RegisterEngine(other.name, other)
	finish, err := other.beginUpdateWork()
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	u := f.plan(t)
	body := confirmJSON(u.ID)
	got := f.call(t, "POST", "/confirm", body, 202)
	if got.ActiveTasks != 1 || got.Update.Stage != "waiting" || !got.Update.CanCancel {
		t.Fatalf("did not wait: %+v", got)
	}
	waitUpdate(t, func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.draining })
	if release, ok := c.beginWork(); ok {
		release()
		t.Fatal("new work entered drain")
	}
	if f.e.queueServiceRestart(RestartRequest{}) || c.reserveRestart() {
		t.Fatal("competing restart")
	}
	if release, ok := f.reserveIdleWindow(); ok {
		release(false)
		t.Fatal("competing reload")
	}
	f.call(t, "POST", "/confirm", body, 409)
	f.call(t, "POST", "/cancel", `{"id":"wrong"}`, 409)
	f.call(t, "POST", "/cancel", `{"id":"`+u.ID+`"}`, 200)
	f.await(t, "cancelled")
	f.call(t, "POST", "/confirm", body, 409)
	if f.service.applyCalls != 0 {
		t.Fatal("cancelled wait installed")
	}
	if release, ok := c.beginWork(); !ok {
		t.Fatal("admission remained closed")
	} else {
		release()
	}
}

func TestManagementMaintenanceApplyPersistsBeforeSimulatedRestart(t *testing.T) {
	p := updateTestPlatform()
	f := newMaintenanceFixture(t, p)
	u := f.plan(t)
	body := confirmJSON(u.ID)
	f.call(t, "POST", "/confirm", body, 202)
	var req RestartRequest
	select {
	case req = <-RestartCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("no simulated restart; state %+v", f.get(t))
	}
	if req.UpdateID != u.ID || req.ExecutablePath != f.service.UpdateExecutablePath() || req.SessionKey != "" || req.Platform != "" {
		t.Fatalf("bad restart request %+v", req)
	}
	if f.service.prepareCalls != 1 || f.service.applyCalls != 1 || f.service.appliedPlan.token != f.service.plan.token {
		t.Fatal("not the same plan/service")
	}
	if got := f.get(t).Update; got.Stage != "restarting" || got.CanCancel || got.CanConfirm {
		t.Fatalf("premature success %+v", got)
	}
	f.call(t, "POST", "/confirm", body, 409)
	f.call(t, "POST", "/cancel", `{"id":"`+u.ID+`"}`, 409)
	r, err := readUpdateRecord(f.e.dataDir)
	if err != nil || !r.Management || r.Stage != "restarting" || r.Card != nil || r.Detail != "" || r.TargetVersion != u.TargetVersion {
		t.Fatalf("checkpoint: %+v %v", r, err)
	}
	CurrentVersion = u.TargetVersion
	next := NewEngine(f.e.name, &stubAgent{}, []Platform{p}, "", LangEnglish)
	next.dataDir = f.e.dataDir
	f.RegisterEngine(next.name, next)
	f.maintenance.last = nil
	if !f.get(t).Update.ConnectionsPending {
		t.Fatal("starting platform reported ready")
	}
	r, err = readUpdateRecord(f.e.dataDir)
	if err != nil || r.Stage != "restarting" {
		t.Fatal("GET wrote recovery state")
	}
	next.RecoverUpdateResult()
	next.markPlatformReady(p)
	next.RecoverUpdateResult()
	if got := f.get(t).Update; got.Stage != "completed" || got.ConnectionsPending {
		t.Fatalf("not recovered: %+v", got)
	}
	if len(p.edits) != 0 || len(p.sentCards) != 0 || len(p.getSent()) != 0 {
		t.Fatal("Web upgrade sent chat receipt")
	}
}

func TestManagementMaintenanceRedactedFailures(t *testing.T) {
	for _, test := range []struct{ reason, recovery string }{
		{"check_failed", "check_again"}, {"timeout", "check_again"}, {"preflight_failed", "check_again"},
		{"persistence_failed", "check_again"}, {"npm_scripts_blocked", "check_installation"},
		{"verification_failed", "restore_backup"}, {"version_mismatch", "check_installation"},
		{"install_failed", "check_installation"}, {"restart_failed", "restart_manually"},
	} {
		t.Run(test.reason, func(t *testing.T) {
			f := newMaintenanceFixture(t)
			secret := errors.New("sensitive-internal-detail")
			switch test.reason {
			case "check_failed":
				f.service.prepareErr = secret
			case "timeout":
				f.service.prepareErr = context.DeadlineExceeded
			case "preflight_failed":
				e := NewEngine("other", &stubAgent{}, nil, "", LangEnglish)
				e.SetUpdateCoordinator(f.e.updates())
				e.SetUpdatePreflightFunc(func(ctx context.Context) error {
					if _, ok := ctx.Deadline(); !ok {
						return errors.New("missing deadline")
					}
					return secret
				})
				f.RegisterEngine(e.name, e)
			case "persistence_failed":
				if err := os.WriteFile(filepath.Join(f.e.dataDir, "run"), []byte("block"), 0600); err != nil {
					t.Fatal(err)
				}
			case "npm_scripts_blocked":
				f.service.applyErr = appfeatures.ErrNPMPostinstallBlocked
			case "verification_failed":
				f.service.applyErr = fmt.Errorf("%w: %v", ErrUpdateInstalledUnverified, secret)
				f.service.result.BackupRetainedAt = "/sensitive-internal-detail"
			case "version_mismatch":
				f.service.result.Release.TagName = "v2.0.0"
			case "install_failed":
				f.service.applyErr = secret
			case "restart_failed":
				RestartCh <- RestartRequest{SessionKey: "already queued"}
			}
			u := f.call(t, "POST", "/check", "{}", 200).Update
			if u.CanConfirm {
				f.call(t, "POST", "/confirm", confirmJSON(u.ID), 202)
			}
			got := f.await(t, "failed")
			if got.Reason != test.reason || got.Recovery != test.recovery || got.CanConfirm || got.CanCancel {
				t.Fatalf("bad failure: %+v", got)
			}
			if (test.reason == "preflight_failed" || test.reason == "persistence_failed") && f.service.applyCalls > 0 {
				t.Fatal("applied despite failed preconditions")
			}
			if test.reason == "restart_failed" {
				<-RestartCh
			}
			select {
			case <-RestartCh:
				t.Fatal("failed update restarted")
			default:
			}
		})
	}
}

func TestManagementMaintenanceNoCancellationAfterInstallStarts(t *testing.T) {
	f := newMaintenanceFixture(t)
	s := &progressUpdateService{stubCoreUpdateService: f.service.stubCoreUpdateService, started: make(chan struct{}), release: make(chan struct{})}
	s.applyErr = errors.New("sensitive-internal-detail")
	f.maintenance.service = s
	u := f.plan(t)
	body := confirmJSON(u.ID)
	f.call(t, "POST", "/confirm", body, 202)
	select {
	case <-s.started:
	case <-time.After(2 * time.Second):
		t.Fatal("installer never started")
	}
	if got := f.get(t); got.Update.Stage != "installing" || got.Update.CanCancel || got.CanCheck {
		t.Fatalf("unsafe install actions %+v", got)
	}
	f.call(t, "POST", "/cancel", `{"id":"`+u.ID+`"}`, 409)
	f.call(t, "POST", "/check", `{}`, 409)
	f.call(t, "POST", "/confirm", body, 409)
	close(s.release)
	f.await(t, "failed")
	f.call(t, "POST", "/confirm", body, 409)
	if s.calls.Load() != 1 {
		t.Fatal("duplicate installer run")
	}
}

func TestManagementMaintenanceCannotTakeOverChatOrPublishPrivateReceipt(t *testing.T) {
	f := newMaintenanceFixture(t)
	c := f.e.updates()
	chat := &updateOperation{engine: f.e, cancellable: true, record: updateRecord{ID: "chat-approval-id", Project: "demo", Stage: "waiting", TargetVersion: "v1.2.0", SessionKey: "sensitive-internal-detail", Detail: "sensitive-internal-detail"}}
	if _, ok := c.reserve(chat); !ok {
		t.Fatal("unable to simulate ongoing chat upgrade")
	}
	if got := f.get(t); got.CanCheck || got.Update.CanCancel || got.Update.ID != "" {
		t.Fatalf("enabled chat takeover %+v", got)
	}
	f.call(t, "POST", "/cancel", `{"id":"chat-approval-id"}`, 409)
	f.call(t, "POST", "/check", `{}`, 409)
	c.release(chat)
	if err := chat.persist(); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t); got.Update.Stage != "idle" {
		t.Fatalf("published chat receipt: %+v", got)
	}
	for _, stage := range []string{"restarting", "installing"} {
		r := updateRecord{ID: "web", Management: true, Project: "demo", Stage: stage, TargetVersion: "v1.2.0", Detail: "sensitive-internal-detail"}
		if err := writeUpdateRecord(f.e.dataDir, r); err != nil {
			t.Fatal(err)
		}
		got := f.get(t).Update
		if got.Stage != "failed" || got.Recovery != "check_installation" || got.CanConfirm || got.CanCancel {
			t.Fatalf("bad recovery: %+v", got)
		}
	}
}
