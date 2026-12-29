package core

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMgmtCenterUsesRealConnectionStatePerBinding(t *testing.T) {
	m, ts := testRealManagementServer(t, "demo")
	online := &healthTestPlatform{stubPlatform: stubPlatform{n: "sample"}, bindingID: "first"}
	offline := &healthTestPlatform{stubPlatform: stubPlatform{n: "sample"}, bindingID: "second", connErr: errors.New("offline")}
	e := NewEngine("demo", &stubAgent{}, []Platform{online, offline}, "", LangEnglish)
	e.markPlatformReady(online)
	m.RegisterEngine("demo", e)
	var detail struct {
		Platforms []struct {
			Connected bool   `json:"connected"`
			Binding   string `json:"binding_fingerprint"`
			State     string `json:"state"`
		} `json:"platforms"`
	}
	r := mgmtGet(t, ts.URL+"/api/v1/projects/demo", "demo")
	if err := json.Unmarshal(r.Data, &detail); err != nil {
		t.Fatal(err)
	}
	p := detail.Platforms
	if len(p) != 2 || !p[0].Connected || p[1].Connected || p[1].State != "unavailable" || p[0].Binding == p[1].Binding {
		t.Fatalf("not the actual per-bot state: %#v", p)
	}
	e.markPlatformUnavailable(online)
	var status struct {
		Connected []string `json:"connected_platforms"`
	}
	if err := json.Unmarshal(mgmtGet(t, ts.URL+"/api/v1/status", "demo").Data, &status); err != nil || len(status.Connected) != 0 {
		t.Fatalf("offline counted as connected: %v, %v", status, err)
	}
}

func TestMgmtCenterSwitchUsesExactIDAndHonorsBusy(t *testing.T) {
	m := NewManagementServer(0, "", nil)
	e := newTestEngine()
	sm := e.sessions
	old := sm.NewSession("chat", "s2")
	target := sm.NewSession("chat", "previous")
	cur := sm.NewSession("chat", "current")
	if old.Name != target.ID {
		t.Fatal("invalid test fixture")
	}
	req := func() int {
		w := httptest.NewRecorder()
		m.handleProjectSessionSwitch(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"session_key":"chat","session_id":"`+target.ID+`"}`)), e)
		return w.Code
	}
	for _, s := range []*Session{target, cur} {
		s.TryLock()
		if code := req(); code != http.StatusConflict || sm.ActiveSessionID("chat") != cur.ID {
			t.Fatalf("busy switch changed state: %d", code)
		}
		s.Unlock()
	}
	if code := req(); code != http.StatusOK || sm.ActiveSessionID("chat") != target.ID {
		t.Fatalf("name shadowed exact target: %d", code)
	}
}

func TestMgmtCenterNoDefaultSaveOnUnreadableSettings(t *testing.T) {
	m, ts, _ := testManagementServer(t, "test")
	m.SetGetGlobalSettings(func() map[string]any { return nil })
	r := mgmtGet(t, ts.URL+"/api/v1/settings", "test")
	if r.OK {
		t.Fatal("unavailable settings must not be reported as valid")
	}
}

func TestMgmtCenterRestartBusyRefusedBeforeEnqueue(t *testing.T) {
	m := NewManagementServer(0, "", nil)
	e := newTestEngine()
	m.RegisterEngine("demo", e)
	end, err := e.beginUpdateWork()
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	w := httptest.NewRecorder()
	m.handleRestart(w, httptest.NewRequest(http.MethodPost, "/", nil))
	if w.Code != http.StatusConflict {
		select {
		case <-RestartCh:
		default:
		}
		t.Fatalf("restart accepted while busy: %d", w.Code)
	}
}

func TestMgmtCenterSummaryOmitsSecretsAndUnknownFields(t *testing.T) {
	m, ts, _ := testManagementServer(t, "demo")
	m.SetGetGlobalSettings(func() map[string]any {
		return map[string]any{"log_level": "info", "external_value": "not-for-display", "tool_max_len": 200, "language": "not-for-display"}
	})
	res := mgmtGet(t, ts.URL+"/api/v1/config?redacted=1", "demo")
	if !res.OK || strings.Contains(string(res.Data), "not-for-display") || !strings.Contains(string(res.Data), "tool_max_len") {
		t.Fatal("expected allowlisted summary")
	}
}
func TestMgmtCenterSettingsRejectInvalidAndReportApplyMode(t *testing.T) {
	m, ts, _ := testManagementServer(t, "demo")
	n := 0
	m.SetGetGlobalSettings(func() map[string]any { return map[string]any{"revision": "new"} })
	m.SetSaveGlobalSettings(func(in map[string]any) error {
		n++
		if in["revision"] == "stale" {
			return ErrSettingsChanged
		}
		return nil
	})
	url := ts.URL + "/api/v1/settings"
	for _, v := range []map[string]any{{"log_level": "oops"}, {"rate_limit_window_secs": 0}, {"idle_timeout_mins": 1.25}, {"unexpected": 1}, {"revision": "stale"}, {"tool_messages": nil}} {
		if mgmtPatch(t, url, "demo", v).OK {
			t.Fatalf("accepted invalid input: %v", v)
		}
	}
	if n != 0 {
		t.Fatal("invalid updates were persisted")
	}
	if r := mgmtPatch(t, url, "demo", map[string]any{"revision": "stale", "tool_messages": true}); r.OK || r.Error != "settings_changed" {
		t.Fatal("expected conflict")
	}
	r := mgmtPatch(t, url, "demo", map[string]any{"revision": "new", "tool_messages": true, "log_level": "debug"})
	if !r.OK || !strings.Contains(string(r.Data), `"restart":["log_level"]`) || !strings.Contains(string(r.Data), `"reload":["tool_messages"]`) {
		t.Fatalf("missing apply modes %s", r.Data)
	}
}
func TestMgmtCenterRecentSessionsNoMessagesOrSwitch(t *testing.T) {
	m, ts := testRealManagementServer(t, "demo")
	e := newTestEngine()
	m.RegisterEngine("alpha", e)
	s := e.sessions.NewSession("demo:example", "never show this title")
	s.AddHistory("user", "private-body")
	active := e.sessions.NewSession("demo:example", "current")
	for _, p := range []string{"activity/sessions", "projects/alpha/sessions/" + s.ID} {
		r := mgmtGet(t, ts.URL+"/api/v1/"+p, "demo")
		if !r.OK {
			t.Fatal(r.Error)
		}
		if p == "activity/sessions" && (strings.Contains(string(r.Data), "private-body") || strings.Contains(string(r.Data), "never show") || !strings.Contains(string(r.Data), `"id":"`+s.ID+`"`)) {
			t.Fatalf("recent list was not metadata-only: %s", r.Data)
		}
		if e.sessions.ActiveSessionID("demo:example") != active.ID {
			t.Fatal("viewing history changed active session")
		}
	}
}

func TestMgmtCenterProjectDirectoryNotAppliedToExistingRuntime(t *testing.T) {
	m, ts, e := testManagementServer(t, "demo")
	agent := &stubWorkDirAgent{workDir: "/previous"}
	e.agent = agent
	m.SetSaveProjectSettings(func(_ string, update ProjectSettingsUpdate) error {
		if update.WorkDir == nil || *update.WorkDir != "/next" {
			t.Fatal("wrong patch")
		}
		return nil
	})
	r := mgmtPatch(t, ts.URL+"/api/v1/projects/test-project", "demo", map[string]any{"work_dir": "/next"})
	if !r.OK || !strings.Contains(string(r.Data), `"restart_required":true`) || agent.GetWorkDir() != "/previous" {
		t.Fatalf("directory was silently applied during a live session: %+v", r)
	}
}

func TestMgmtCenterReloadDoesNotReturnRawErrors(t *testing.T) {
	_, ts, e := testManagementServer(t, "demo")
	e.configReloadFunc = func() (*ConfigReloadResult, error) { return nil, errors.New("private file detail") }
	r := mgmtPost(t, ts.URL+"/api/v1/reload", "demo", nil)
	if r.OK || strings.Contains(r.Error, "private file detail") {
		t.Fatal("raw failure should not be sent to client")
	}
	end, err := e.beginUpdateWork()
	if err != nil {
		t.Fatal("reload left admission locked")
	}
	end()
}

func TestMgmtCenterHistoryRequiresIsolatedConsent(t *testing.T) {
	for _, bad := range []map[string]any{{"history_enabled": true}, {"history_enabled": true, "revision": "x"}, {"history_enabled": true, "confirm_history": true}, {"history_enabled": true, "confirm_history": true, "revision": "x", "language": "ja"}, {"confirm_history": true, "language": "ja"}} {
		if _, ok := settingsApply(bad); ok {
			t.Fatalf("accepted %v", bad)
		}
	}
	report, ok := settingsApply(map[string]any{"history_enabled": true, "confirm_history": true, "revision": "x"})
	if !ok || len(report["restart"]) != 1 || report["restart"][0] != "history_enabled" {
		t.Fatal(report)
	}
}
