//go:build !no_feishu

package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/timmyagentic/cc-connect-next/config"
)

func TestFeishuSetup_RetryScannerVerification(t *testing.T) {
	for _, tc := range []string{"transient", "resume", "opt-out", "changed", "bot"} {
		t.Run(tc, func(t *testing.T) {
			path, _ := firstSetupTestDir(t)
			scans, lookups, starts := 0, 0, 0
			deps := feishuSetupDeps{
				tools:      newReadyFakeLarkCLI(),
				checkCodex: func(string, bool) error { return nil },
				register: func(registrationFlowOptions) (*registrationFlowResult, error) {
					scans++
					return &registrationFlowResult{AppID: "cli_test", AppSecret: "fixture", OwnerOpenID: "ou_owner", Platform: "lark"}, nil
				},
				botInfo: func(app, secret, platform string, visibility bool) setupBot {
					lookups++
					if app != "cli_test" || secret != "fixture" || platform != "lark" || visibility == (tc == "opt-out") {
						t.Fatal("wrong binding on retry")
					}
					if lookups == 1 || (lookups == 2 && tc != "transient") {
						return setupBot{}
					}
					if tc == "changed" {
						data, err := os.ReadFile(path)
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(path, bytes.Replace(data, []byte(config.PlaceholderFeishuAllowFrom), []byte("ou_edited"), 1), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if tc == "bot" {
						return setupBot{openID: "ou_owner"}
					}
					if !visibility {
						return setupBot{openID: "ou_bot"}
					}
					return setupBot{openID: "ou_bot", soleVisibleUser: "ou_owner", name: "Shop Bot"}
				},
				start: func(_ string, target feishuSetupTarget) error {
					starts++
					want := "*"
					if tc == "opt-out" {
						want = "ou_owner"
					}
					if target.allowFrom != want || target.appID != "cli_test" {
						t.Fatal("unverified service start")
					}
					return nil
				},
			}
			var out bytes.Buffer
			var args []string
			if tc == "opt-out" {
				args = append(args, "--no-recommended")
			}
			run := func() error {
				out.Reset()
				return executeFeishuSetup(args, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
			}
			err := run()
			if tc != "transient" {
				if err == nil || starts != 0 || strings.Contains(out.String(), "bot/open") {
					t.Fatal("unverified bot reported ready")
				}
				args = nil
				err = run()
			}
			if scans != 1 || strings.Contains(out.String(), "fixture") || strings.Contains(out.String(), "Edit ") || strings.Contains(out.String(), "工具暂未就绪") {
				t.Fatal("unexpected rescan or manual setup")
			}
			if tc == "bot" || tc == "changed" {
				cfg, e := config.Load(path)
				if e != nil {
					t.Fatal(e)
				}
				want := config.PlaceholderFeishuAllowFrom
				if tc == "changed" {
					want = "ou_edited"
				}
				if err == nil || starts != 0 || cfg.Projects[0].Platforms[0].Options["allow_from"] != want || strings.Contains(out.String(), "bot/open") {
					t.Fatal("unverified or changed owner accepted")
				}
				return
			}
			if err != nil || starts != 1 || !strings.Contains(out.String(), "https://applink.larksuite.com/client/bot/open?appId=cli_test") {
				t.Fatalf("recovery failed: lookups=%d starts=%d err=%v", lookups, starts, err)
			}
		})
	}
}
