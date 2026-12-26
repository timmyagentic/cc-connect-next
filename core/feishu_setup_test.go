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

func TestWebManagement_NoPairingRecoveryEndpoint(t *testing.T) {
	m := NewManagementServer(0, "local-test", nil)
	handler := m.buildHandler(http.NewServeMux())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/setup/feishu/pairing", strings.NewReader(`{"project":"shop"}`))
	req.Header.Set("Authorization", "Bearer local-test")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected /api/v1/setup/feishu/pairing to be removed (404), got %d", w.Code)
	}
}
