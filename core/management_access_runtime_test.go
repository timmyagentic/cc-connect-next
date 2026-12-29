package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestManagementAccessPendingRestartSurvivesReadAndAdminOnlyPatch(t *testing.T) {
	m := NewManagementServer(0, "", nil)
	active := &directoryPlatform{healthTestPlatform: healthTestPlatform{stubPlatform: stubPlatform{n: "example"}, bindingID: "first"}, policy: ManagementBotPolicy{AllowFrom: "ou_first"}}
	e := NewEngine("demo", &stubAgent{}, []Platform{active}, "", LangEnglish)
	t.Cleanup(func() { _ = e.Stop() })
	e.SetAdminFrom("ou_first")
	m.RegisterEngine("demo", e)
	read := func() (*AccessSnapshot, error) {
		return &AccessSnapshot{Revision: "r1", Projects: []AccessProject{{Name: "demo", AdminFrom: "ou_next", Bots: []AccessBot{{Type: active.Name(), BindingFingerprint: BindingFingerprint("first"), AllowFrom: "ou_first,ou_next"}}}}}, nil
	}
	m.SetManagementAccess(read, func(AccessUpdate) (*AccessSnapshot, error) { s, err := read(); s.ReloadRequired = true; return s, err })
	h := m.buildHandler(http.NewServeMux())
	request := func(method string) AccessSnapshot {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/access", strings.NewReader(`{"project":"demo","revision":"r1","admin_from":"ou_next"}`)))
		var out struct{ Data AccessSnapshot }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 || len(out.Data.Projects) != 1 {
			t.Fatalf("invalid access response: %s", w.Body)
		}
		return out.Data
	}
	for _, method := range []string{"GET", "PATCH"} {
		got := request(method)
		if !got.RestartRequired || got.ReloadRequired || !got.Projects[0].RestartRequired || got.Projects[0].ReloadRequired {
			t.Fatalf("%s lost restart requirement: %+v", method, got)
		}
	}
	active.policy.AllowFrom = "ou_first,ou_next"
	if got := request("GET"); got.RestartRequired || !got.ReloadRequired || !got.Projects[0].ReloadRequired {
		t.Fatal("reloaded bot policy should allow an admin reload")
	}
	e.SetAdminFrom("ou_next")
	if got := request("GET"); got.RestartRequired || got.ReloadRequired {
		t.Fatal("already applied access remained pending")
	}
}
