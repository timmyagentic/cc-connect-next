package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type directoryPlatform struct {
	healthTestPlatform
	policy ManagementBotPolicy
}

func (p *directoryPlatform) ManagementBotPolicy() ManagementBotPolicy { return p.policy }
func (p *directoryPlatform) ManagementBotIdentity() (string, string, bool) {
	return "name-" + p.bindingID, "", false
}

func managementBotRequest(m *ManagementServer, method, path, body, token string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	m.buildHandler(http.NewServeMux()).ServeHTTP(w, r)
	return w
}

func TestManagementBotDirectoryExactRuntimeJoin(t *testing.T) {
	m := NewManagementServer(0, "test", nil)
	m.SetManagementBots(func() ([]ManagementBot, ManagementBotDiagnostics, error) {
		return []ManagementBot{
			{Project: "p", Platform: "domain", AppID: "second", PlatformIndex: 1, DefaultConfig: true, ManagementBotPolicy: &ManagementBotPolicy{AllowFrom: "saved"}},
			{Project: "p", Platform: "domain", AppID: "first", PlatformIndex: 2},
			{Project: "p", Platform: "other", AppID: "first", PlatformIndex: 3},
			{Project: "new", Platform: "domain", AppID: "first", PlatformIndex: 1},
		}, nil, nil
	}, nil)
	platform := func(app string, err error) *directoryPlatform {
		return &directoryPlatform{
			healthTestPlatform: healthTestPlatform{stubPlatform: stubPlatform{n: "domain"}, bindingID: app, connErr: err},
			policy:             ManagementBotPolicy{AllowFrom: "live-" + app},
		}
	}
	first, second := platform("first", nil), platform("second", errors.New("private-credential or provider URL"))
	e := NewEngine("p", &stubAgent{}, []Platform{first, second, platform("gone", ErrPlatformStandby), platform("boot", nil), &stubPlatform{n: "bridge"}}, "", LangEnglish)
	e.platformReady[first], e.platformReady[second] = true, true
	m.RegisterEngine("p", e)
	w := managementBotRequest(m, "GET", "bots", "", "test")
	if w.Code != 200 || strings.Contains(w.Body.String(), "private-credential") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unsafe response: %s", w.Body)
	}
	var result struct {
		Data struct{ Bots []ManagementBot }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	bots := result.Data.Bots
	if len(bots) != 6 {
		t.Fatalf("bots = %+v", bots)
	}
	for i, state := range []string{"unavailable", "ready", "not_loaded", "not_loaded", "standby", "starting"} {
		b := bots[i]
		if b.State != state || b.BindingFingerprint != BindingFingerprint(b.AppID) || b.Configured != (i < 4) || b.Loaded != (i < 2 || i > 3) {
			t.Fatalf("bot %d: %+v", i, b)
		}
	}
	if b := bots[0]; b.Name != "name-second" || b.Reason != "connection_failed" || !b.SettingsPending || b.AllowFrom != "live-second" || b.PlatformIndex != 1 || !b.DefaultConfig {
		t.Fatalf("wrong metadata for second bot: %+v", b)
	}
}

func TestManagementBotDiagnosticsStrictTargetsAndAuthentication(t *testing.T) {
	m := NewManagementServer(0, "test", nil)
	bot := ManagementBot{Project: "p", Platform: "d", AppID: "one", PlatformIndex: 1, DefaultConfig: true}
	saved := []ManagementBot{bot}
	calls := 0
	var loadErr error
	m.SetManagementBots(func() ([]ManagementBot, ManagementBotDiagnostics, error) {
		return saved, func(ctx context.Context, target ManagementBot, agent Agent, tools PlatformToolRuntime) []ManagementBotCheck {
			calls++
			if _, ok := ctx.Deadline(); !ok || agent != nil || tools != nil || target.AppID != "one" {
				t.Fatalf("unexpected runtime or missing deadline: %+v", target)
			}
			return []ManagementBotCheck{{ID: "probe", State: "ok"}}
		}, loadErr
	}, nil)
	fp := BindingFingerprint("one")
	body := `{"project":"p","platform":"d","binding_fingerprint":"` + fp + `"}`
	for _, tc := range []struct {
		method, path, token, body string
		code                      int
	}{
		{"GET", "bots", "", "", 401}, {"POST", "diagnostics", "", body, 401},
		{"POST", "bots", "test", "", 405}, {"GET", "diagnostics", "test", body, 405},
		{"POST", "diagnostics", "test", body + "{}", 400},
		{"POST", "diagnostics", "test", strings.Replace(body, `{`, `{"project":"q",`, 1), 400},
		{"POST", "diagnostics", "test", strings.Replace(body, `{`, `{"cmd":"secret",`, 1), 400},
		{"POST", "diagnostics", "test", strings.Replace(body, fp, "", 1), 400},
		{"POST", "diagnostics", "test", strings.Replace(body, fp, BindingFingerprint("stale"), 1), 404},
		{"POST", "diagnostics", "test", strings.Replace(body, `"d"`, `"other"`, 1), 404},
	} {
		if w := managementBotRequest(m, tc.method, tc.path, tc.body, tc.token); w.Code != tc.code {
			t.Errorf("%+v: got %d %s", tc, w.Code, w.Body)
		}
	}
	saved = append(saved, bot)
	if w := managementBotRequest(m, "POST", "diagnostics", body, "test"); w.Code != 409 || calls != 0 {
		t.Fatal("ambiguous request reached diagnostics")
	}
	if w := managementBotRequest(m, "GET", "bots", "", "test"); strings.Contains(w.Body.String(), "platform_index") || !strings.Contains(w.Body.String(), "ambiguous_binding") {
		t.Fatalf("ambiguous binding leaked repair target: %s", w.Body)
	}
	saved = saved[:1]
	if w := managementBotRequest(m, "POST", "diagnostics", body, "test"); w.Code != 200 || calls != 1 || !strings.Contains(w.Body.String(), `"detail":"not_loaded"`) {
		t.Fatalf("unexpected diagnosis: %s", w.Body)
	}
	loadErr = errors.New("config error: confidential")
	if w := managementBotRequest(m, "GET", "bots", "", "test"); w.Code != 503 || strings.Contains(w.Body.String(), "confidential") {
		t.Fatalf("config error leaked: %s", w.Body)
	}
}

type directoryBotTools struct{ key string }

func (*directoryBotTools) ResolvePlatformTools(context.Context, Platform) PlatformToolSessionSpec {
	panic("directory must not resolve tools")
}
func (*directoryBotTools) CachedBotToolsState(string, string) string { return "ready" }
func (r *directoryBotTools) BotToolsBindingKey(project, platform, appID string) string {
	if project == "project" && platform == "domain" && appID == "bot" {
		return r.key
	}
	return ""
}

func TestManagementBotSavedProfileDoesNotCertifyRunningIdentity(t *testing.T) {
	m := NewManagementServer(0, "test", nil)
	p := &healthTestPlatform{stubPlatform: stubPlatform{n: "domain"}, bindingID: "bot"}
	e := NewEngine("project", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.platformReady[p] = true
	e.SetPlatformToolRuntime(&directoryBotTools{key: "private-live-key"})
	m.RegisterEngine("project", e)
	saved := ManagementBot{Project: "project", Platform: "domain", AppID: "bot", ToolsBindingKey: "private-saved-key"}
	m.SetManagementBots(func() ([]ManagementBot, ManagementBotDiagnostics, error) {
		return []ManagementBot{saved}, func(_ context.Context, b ManagementBot, _ Agent, runtime PlatformToolRuntime) []ManagementBotCheck {
			if !b.ToolsPending || !b.SettingsPending || runtime != e.platformTools {
				t.Fatalf("wrong runtime passed to diagnostics: %+v", b)
			}
			return nil
		}, nil
	}, nil)
	get := func() ManagementBot {
		t.Helper()
		w := managementBotRequest(m, "GET", "bots", "", "test")
		var result struct {
			Data struct{ Bots []ManagementBot }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || len(result.Data.Bots) != 1 || strings.Contains(w.Body.String(), "private-") {
			t.Fatalf("invalid directory: %s, %v", w.Body, err)
		}
		return result.Data.Bots[0]
	}
	if b := get(); !b.ToolsPending || !b.SettingsPending || b.State != "ready" || b.ToolsState != "unknown" {
		t.Fatalf("stale success: %+v", b)
	}
	body := `{"project":"project","platform":"domain","binding_fingerprint":"` + BindingFingerprint("bot") + `"}`
	if w := managementBotRequest(m, "POST", "diagnostics", body, "test"); w.Code != 200 || strings.Contains(w.Body.String(), "private-") {
		t.Fatalf("unexpected diagnostics: %s", w.Body)
	}
	e.SetPlatformToolRuntime(&directoryBotTools{key: saved.ToolsBindingKey})
	if b := get(); b.ToolsPending || b.SettingsPending || b.ToolsState != "ready" {
		t.Fatalf("updated profile still pending: %+v", b)
	}
}
