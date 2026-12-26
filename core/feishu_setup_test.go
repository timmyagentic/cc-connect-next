package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebFeishuSetupKeepsPairingTransient(t *testing.T) {
	m := &ManagementServer{}
	m.SetSetupFeishuSave(func(req FeishuSetupSaveRequest) (string, error) {
		if !req.CreateOnly || req.ProjectName != "new" {
			t.Fatal("missing collision guard")
		}
		return "test-challenge", nil
	})
	r := httptest.NewRequest(http.MethodPost, "/setup/feishu/save", strings.NewReader(`{"project":"new","app_id":"cli_demo","app_secret":"demo-secret","create_only":true}`))
	w := httptest.NewRecorder()
	m.handleSetupFeishuSave(w, r)
	body := w.Body.String()
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(body, "test-challenge") || !strings.Contains(body, "restart_required") || strings.Contains(body, "demo-secret") {
		t.Fatal("Web setup must only return an uncached challenge and restart notice")
	}
}
