package core

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestManagementAccessProtectedProjection(t *testing.T) {
	m := NewManagementServer(0, "fixture", nil)
	read, save := 0, 0
	m.SetManagementAccess(func() (*AccessSnapshot, error) {
		read++
		return &AccessSnapshot{Revision: "r1", Projects: []AccessProject{}}, nil
	}, func(u AccessUpdate) (*AccessSnapshot, error) {
		save++
		if u.Project != "test" || u.Bot == nil || u.Bot.AllowChat == nil || *u.Bot.AllowChat != "oc_one" {
			t.Fatal("bad patch")
		}
		switch u.Revision {
		case "old":
			return nil, ErrAccessConflict
		case "error":
			return nil, errors.New("fake secret in parser message")
		}
		return &AccessSnapshot{Revision: "r2", RestartRequired: true}, nil
	})
	handler := m.buildHandler(http.NewServeMux())
	patch := `{"project":"test","revision":"r1","bot":{"type":"example","binding_fingerprint":"fp","allow_chat":"oc_one"}}`
	for _, tc := range []struct {
		method, body string
		auth         bool
		code         int
		contains     string
	}{
		{"GET", "", false, 401, "unauthorized"},
		{"PATCH", patch, false, 401, "unauthorized"},
		{"POST", "", true, 405, "GET or PATCH"},
		{"GET", "", true, 200, `"shell"`},
		{"PATCH", `{"project":"test","revision":"r1","allow_chat":"*"}`, true, 400, "access_invalid"},
		{"PATCH", `{"project":"test"}`, true, 400, "access_invalid"},
		{"PATCH", patch + ` {}`, true, 400, "access_invalid"},
		{"PATCH", strings.Replace(patch, "r1", "old", 1), true, 409, "access_conflict"},
		{"PATCH", strings.Replace(patch, "r1", "error", 1), true, 500, "access_unavailable"},
		{"PATCH", patch, true, 200, `"restart_required":true`},
	} {
		r := httptest.NewRequest(tc.method, "/api/v1/access", strings.NewReader(tc.body))
		if tc.auth {
			r.Header.Set("Authorization", "Bearer fixture")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.contains) || strings.Contains(w.Body.String(), "secret") {
			t.Errorf("%s got %d %q want %d %q", tc.method, w.Code, w.Body.String(), tc.code, tc.contains)
		}
		if tc.auth && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store")
		}
	}
	if read != 1 || save != 3 {
		t.Fatalf("unauthorized/invalid request reached hooks: reads %d saves %d", read, save)
	}
}
