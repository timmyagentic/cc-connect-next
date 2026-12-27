//go:build !no_feishu

package main

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

func interruptedQR(t *testing.T) (string, string, feishuSetupDeps) {
	t.Helper()
	path, dir := firstSetupTestDir(t)
	interrupted := errors.New("interrupted")
	deps := feishuSetupDeps{
		checkCodex: func(string, bool) error { return nil },
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{AppID: "cli_demo", AppSecret: "fixture", Platform: "lark", OwnerOpenID: "ou_owner"}, nil
		},
		botInfo: func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot"} },
		start:   func(string, feishuSetupTarget) error { return interrupted },
	}
	var out bytes.Buffer
	if err := executeFeishuSetup([]string{"--no-lark-cli"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps); !errors.Is(err, interrupted) {
		t.Fatalf("first run: %v", err)
	}
	deps.register = func(registrationFlowOptions) (*registrationFlowResult, error) {
		t.Fatal("unexpected second scan")
		return nil, nil
	}
	return path, dir, deps
}

func TestFeishuSetup_ResumeRequiresOriginalDirectoryAndAccess(t *testing.T) {
	for _, change := range []string{"missing work dir", "directory during login", "access during login", "marker revoked during login"} {
		t.Run(change, func(t *testing.T) {
			path, _, deps := interruptedQR(t)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			edit := func(key, value string) {
				t.Helper()
				lines := strings.Split(string(data), "\n")
				for i, line := range lines {
					if strings.HasPrefix(strings.TrimSpace(line), key+" = ") {
						lines[i] = value
						if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0600); err != nil {
							t.Fatal(err)
						}
						return
					}
				}
				t.Fatalf("missing %s", key)
			}
			if change == "missing work dir" {
				edit("work_dir", "")
			}
			deps.checkCodex = func(dir string, _ bool) error {
				switch change {
				case "directory during login":
					edit("work_dir", `work_dir = "other"`)
				case "access during login":
					edit("allow_from", `allow_from = "*"`)
				case "marker revoked during login":
					target, err := planFeishuSetup(path, "", dir, 0)
					if err != nil {
						t.Fatal(err)
					}
					target.clearPendingStart(path)
				}
				return nil
			}
			deps.start = func(string, feishuSetupTarget) error {
				t.Fatal("started after the verified binding changed")
				return nil
			}
			var out bytes.Buffer
			_ = executeFeishuSetup([]string{"--no-lark-cli"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
			if strings.Contains(out.String(), "后台已连接") {
				t.Fatal("reported ready after the binding changed")
			}
		})
	}
}
