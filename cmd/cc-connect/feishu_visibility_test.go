//go:build !no_feishu

package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/config"
)

func TestFeishuQRGroupMentionsRequireSoleOwner(t *testing.T) {
	const owner = `{"code":0,"data":{"is_visible_to_all":0,"has_more_users":0,"users":[{"open_id":"ou_owner"}]}}`
	for _, tc := range []struct {
		name, body string
		wantGroup  bool
	}{
		{"owner", owner, true},
		{"other user", strings.Replace(owner, "ou_owner", "ou_other", 1), false},
		{"multiple users", strings.Replace(owner, "[{", `[{"open_id":"ou_other"},{`, 1), false},
		{"department", strings.Replace(owner, `"users"`, `"departments":[{}],"users"`, 1), false},
		{"user group", strings.Replace(owner, `"users"`, `"groups":[{}],"users"`, 1), false},
		{"everyone", strings.Replace(owner, `"is_visible_to_all":0`, `"is_visible_to_all":1`, 1), false},
		{"partial", strings.Replace(owner, `"has_more_users":0`, `"has_more_users":1`, 1), false},
		{"missing flag", strings.Replace(owner, `"is_visible_to_all":0,`, "", 1), false},
		{"denied", `{"code":50009}`, false},
		{"malformed", "invalid", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, _ := firstSetupTestDir(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/open-apis/application/v2/app/visibility" || r.URL.Query().Get("app_id") != "cli_test" || r.Header.Get("Authorization") != "Bearer test" {
					t.Error("wrong availability request")
				}
				if _, err := w.Write([]byte(tc.body)); err != nil {
					t.Errorf("write visibility response: %v", err)
				}
			}))
			defer srv.Close()
			lookups := 0
			deps := feishuSetupDeps{
				checkCodex:   func(string, bool) error { return nil },
				startService: func(string, string, string) error { return nil },
				tools:        &fakeLarkCLIProcess{},
				register: func(registrationFlowOptions) (*registrationFlowResult, error) {
					return &registrationFlowResult{AppID: "cli_test", AppSecret: "fixture", OwnerOpenID: "ou_owner", Platform: "feishu"}, nil
				},
				botInfo: func(appID, _, _ string, check bool) setupBot {
					if !check {
						t.Fatal("new QR setup skipped the visibility check")
					}
					lookups++
					return setupBot{openID: "ou_bot", soleVisibleUser: soleVisibleFeishuUser(srv.Client(), srv.URL, appID, "test")}
				},
			}
			var out bytes.Buffer
			for _, args := range [][]string{nil, {"--recommended", "--no-lark-cli"}} {
				if err := executeFeishuSetup(args, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			opts := cfg.Projects[0].Platforms[0].Options
			want := "ou_owner"
			if tc.wantGroup {
				want = "*"
				if opts["group_context"] != true || opts["group_reply_all"] != false {
					t.Fatal("expected context with mentions only")
				}
			}
			if opts["allow_from"] != want || lookups != 1 {
				t.Fatalf("allow_from=%v, lookups=%d", opts["allow_from"], lookups)
			}
		})
	}
}

func TestFeishuQRKeepsExistingAndSharedProjectRestrictions(t *testing.T) {
	path, dir := firstSetupTestDir(t)
	for i, name := range []string{"first", "second", "first"} {
		sole := "ou_owner"
		if i == 0 {
			sole = ""
		}
		_, err := config.ConfigureFeishuProject(config.EnsureProjectWithFeishuOptions{
			ProjectName: name, AgentType: "codex", WorkDir: dir, CreateOnly: i == 0, QRSoleUserID: sole,
		}, config.FeishuCredentialUpdateOptions{
			ProjectName: name, AppID: "cli_same", AppSecret: "fixture", OwnerOpenID: "ou_owner", FailClosedOwner: true,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range cfg.Projects {
		if p.Platforms[0].Options["allow_from"] != "ou_owner" {
			t.Fatal("sharing or reconfiguring an existing app widened access")
		}
	}
}
