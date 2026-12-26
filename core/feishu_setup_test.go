package core

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebFeishuSetupKeepsPairingTransient(t *testing.T) {
	m := &ManagementServer{}
	m.SetSetupFeishuSave(func(req FeishuSetupSaveRequest) (FeishuSetupResult, error) {
		if !req.CreateOnly || req.ProjectName != "new" {
			t.Fatal("missing collision guard")
		}
		return FeishuSetupResult{PairingCode: "test-challenge", BotName: "Work bot", BotURL: "https://applink.feishu.cn/client/bot/open?appId=cli_demo"}, nil
	})
	r := httptest.NewRequest(http.MethodPost, "/setup/feishu/save", strings.NewReader(`{"project":"new","app_id":"cli_demo","app_secret":"demo-secret","create_only":true}`))
	w := httptest.NewRecorder()
	m.handleSetupFeishuSave(w, r)
	body := w.Body.String()
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(body, "bot_url") || !strings.Contains(body, "Work bot") || !strings.Contains(body, "test-challenge") || !strings.Contains(body, "restart_required") || strings.Contains(body, "demo-secret") {
		t.Fatal("Web setup must only return an uncached challenge and restart notice")
	}
}

func TestPairingRecoveryRequiresAuthenticatedConsole(t *testing.T) {
	m := NewManagementServer(0, "local-test", nil)
	count := 0
	m.SetSetupFeishuPairing(func(project string) (FeishuSetupResult, error) {
		count++
		if project != "shop" {
			return FeishuSetupResult{}, errors.New("already paired")
		}
		return FeishuSetupResult{PairingCode: "fixture"}, nil
	})
	handler := m.buildHandler(http.NewServeMux())
	for _, tc := range []struct {
		project, auth string
		status        int
	}{{"shop", "", 401}, {"shop", "Bearer wrong", 401}, {"", "Bearer local-test", 400}, {"closed", "Bearer local-test", 409}, {"shop", "Bearer local-test", 200}} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/setup/feishu/pairing", strings.NewReader(`{"project":"`+tc.project+`"}`))
		req.Header.Set("Authorization", tc.auth)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.status || (tc.status == 200) != (strings.Contains(w.Body.String(), "fixture")) {
			t.Fatalf("pairing status %d expected %d", w.Code, tc.status)
		}
		if tc.status == 200 && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("challenge may be cached")
		}
	}
	if count != 2 {
		t.Fatal("unexpected recovery")
	}
}

func TestWebPreflightStopsBeforeRegistration(t *testing.T) {
	m := &ManagementServer{}
	m.SetSetupFeishuPreflight(func(agent, dir string) error {
		if agent != "codex" || dir != "/demo" {
			t.Fatal("lost directory")
		}
		return errors.New("unsupported runtime")
	})
	w := httptest.NewRecorder()
	m.handleSetupFeishuBegin(w, httptest.NewRequest("POST", "/setup/feishu/begin", strings.NewReader(`{"agent_type":"codex","work_dir":"/demo"}`)))
	if w.Code != 400 || !strings.Contains(w.Body.String(), "unsupported runtime") {
		t.Fatal("preflight did not reject incompatible CLI")
	}
}
