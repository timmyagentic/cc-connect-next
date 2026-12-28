package core

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testRealManagementServer(t *testing.T, token string) (*ManagementServer, *httptest.Server) {
	t.Helper()
	mgmt := NewManagementServer(0, token, nil)
	ts := httptest.NewServer(mgmt.buildHandler(http.NewServeMux()))
	t.Cleanup(ts.Close)
	return mgmt, ts
}

func TestMgmt_DeprecatedWeixinSetupRoutesAreUnreachable(t *testing.T) {
	_, ts := testRealManagementServer(t, "tok")

	for _, path := range []string{
		"/api/v1/setup/weixin/begin",
		"/api/v1/setup/weixin/poll",
		"/api/v1/setup/weixin/save",
	} {
		req, err := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewBufferString(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer tok")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("POST %s status = %d, want 404", path, resp.StatusCode)
		}
	}
}

func TestMgmt_SetupAndAddPlatformRejectUnsupportedAdapters(t *testing.T) {
	mgmt, ts := testRealManagementServer(t, "tok")

	// Register only codex + feishu/lark in isolated test registry state if absent.
	savedAgents := agentFactories
	savedPlatforms := platformFactories
	agentFactories = map[string]AgentFactory{"codex": func(map[string]any) (Agent, error) { return nil, nil }}
	platformFactories = map[string]PlatformFactory{
		"feishu": func(map[string]any) (Platform, error) { return nil, nil },
		"lark":   func(map[string]any) (Platform, error) { return nil, nil },
	}
	t.Cleanup(func() {
		agentFactories = savedAgents
		platformFactories = savedPlatforms
	})

	called := false
	mgmt.SetAddPlatformToProject(func(string, string, map[string]any, string, string) error {
		called = true
		return nil
	})
	mgmt.SetSetupFeishuSave(func(FeishuSetupSaveRequest) error {
		called = true
		return nil
	})

	if r := mgmtPost(t, ts.URL+"/api/v1/projects/demo/add-platform", "tok", map[string]any{
		"type":       "telegram",
		"agent_type": "codex",
		"options":    map[string]any{"token": "x"},
	}); r.OK || !strings.Contains(r.Error, "unsupported platform") {
		t.Fatalf("add-platform(telegram) = %+v, want unsupported platform error", r)
	}
	if r := mgmtPost(t, ts.URL+"/api/v1/projects/demo/add-platform", "tok", map[string]any{
		"type":       "feishu",
		"agent_type": "claudecode",
		"options":    map[string]any{"app_id": "cli_1", "app_secret": "sec"},
	}); r.OK || !strings.Contains(r.Error, "unsupported agent") {
		t.Fatalf("add-platform(claudecode) = %+v, want unsupported agent error", r)
	}
	if r := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/save", "tok", map[string]any{
		"project":       "demo",
		"app_id":        "cli_1",
		"app_secret":    "sec",
		"platform_type": "telegram",
	}); r.OK || !strings.Contains(r.Error, "unsupported platform") {
		t.Fatalf("setup/feishu/save(telegram) = %+v, want unsupported platform error", r)
	}
	if r := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/save", "tok", map[string]any{
		"project":       "demo",
		"app_id":        "cli_1",
		"app_secret":    "sec",
		"platform_type": "feishu",
		"agent_type":    "claudecode",
	}); r.OK || !strings.Contains(r.Error, "unsupported agent") {
		t.Fatalf("setup/feishu/save(claudecode) = %+v, want unsupported agent error", r)
	}
	if called {
		t.Fatal("persistence callback was invoked for unsupported adapter request")
	}
}

func TestMgmt_ProjectPatchRejectsUnsupportedAgentWithoutPartialChanges(t *testing.T) {
	mgmt, ts, e := testManagementServer(t, "tok")
	e.SetAdminFrom("ou_original")
	e.SetReplyFooterEnabled(true)
	saved := false
	mgmt.SetSaveProjectSettings(func(string, ProjectSettingsUpdate) error {
		saved = true
		return nil
	})

	r := mgmtPatch(t, ts.URL+"/api/v1/projects/test-project", "tok", map[string]any{
		"admin_from":   "*",
		"reply_footer": false,
		"agent_type":   "claudecode",
	})
	if r.OK || !strings.Contains(r.Error, "unknown agent type") {
		t.Fatalf("PATCH = %+v, want unsupported agent rejection", r)
	}
	if saved {
		t.Fatal("rejected PATCH persisted settings")
	}
	e.userRolesMu.RLock()
	admin := e.adminFrom
	e.userRolesMu.RUnlock()
	if admin != "ou_original" || !e.replyFooterEnabled {
		t.Fatalf("rejected PATCH changed runtime state: admin_from=%q reply_footer=%v", admin, e.replyFooterEnabled)
	}
}

func TestMgmt_ProjectPatchPersistFailureLeavesRuntimeUntouched(t *testing.T) {
	mgmt, ts, e := testManagementServer(t, "tok")
	e.SetAdminFrom("ou_original")
	mgmt.SetSaveProjectSettings(func(string, ProjectSettingsUpdate) error {
		return fmt.Errorf("project has several feishu bots with different allow_from lists")
	})

	r := mgmtPatch(t, ts.URL+"/api/v1/projects/test-project", "tok", map[string]any{
		"admin_from":          "*",
		"platform_allow_from": map[string]string{"feishu": "*"},
	})
	if r.OK || !strings.Contains(r.Error, "different allow_from") {
		t.Fatalf("PATCH = %+v, want persistence error", r)
	}
	e.userRolesMu.RLock()
	admin := e.adminFrom
	e.userRolesMu.RUnlock()
	if admin != "ou_original" {
		t.Fatalf("failed persistence still changed admin_from to %q", admin)
	}
}

func TestMgmt_FeishuSetupSaveModeIsExplicitAndDefaultsToCreate(t *testing.T) {
	mgmt, ts := testRealManagementServer(t, "tok")
	var got []string
	mgmt.SetSetupFeishuSave(func(req FeishuSetupSaveRequest) error {
		got = append(got, req.Mode)
		return nil
	})
	base := map[string]any{"project": "demo", "app_id": "cli_1", "app_secret": "sec", "platform_type": "feishu"}
	for _, mode := range []string{"", "create", "add"} {
		body := map[string]any{}
		for k, v := range base {
			body[k] = v
		}
		if mode != "" {
			body["mode"] = mode
		}
		if r := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/save", "tok", body); !r.OK {
			t.Fatalf("mode %q rejected: %+v", mode, r)
		}
	}
	if strings.Join(got, ",") != "create,create,add" {
		t.Fatalf("normalized modes = %v, want create,create,add", got)
	}
	body := map[string]any{"mode": "rebind"}
	for k, v := range base {
		body[k] = v
	}
	if r := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/save", "tok", body); r.OK || !strings.Contains(r.Error, "unsupported setup mode") {
		t.Fatalf("rebind mode = %+v, want rejection", r)
	}
	if len(got) != 3 {
		t.Fatalf("rejected mode reached persistence: %v", got)
	}
}
