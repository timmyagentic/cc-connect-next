//go:build !no_feishu

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/daemon"
	"github.com/timmyagentic/codex-on-lark/internal/larkcli"
)

func TestSaveWebFeishuSetupDetailed_MetadataAndFailClosedProtection(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.toml")
	workDir := filepath.Join(home, "alpha-app")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	prevPath := config.ConfigPath
	config.ConfigPath = path
	t.Cleanup(func() { config.ConfigPath = prevPath })

	// 1. Create a new Codex + Lark project with verified owner -> rich metadata, owner_only, Lark DM URL.
	res, saved, err := saveWebFeishuSetupDetailed(core.FeishuSetupSaveRequest{
		ProjectName:  "alpha",
		AppID:        "cli_alpha123",
		AppSecret:    "sec_alpha",
		PlatformType: "lark",
		OwnerOpenID:  "ou_user_alpha",
		WorkDir:      workDir,
		AgentType:    "codex",
		Mode:         core.FeishuSetupModeCreate,
	}, func(appID, appSecret, platformType string, checkVisibility bool) setupBot {
		if appID != "cli_alpha123" || platformType != "lark" || !checkVisibility {
			t.Fatalf("unexpected lookup args: appID=%q platform=%q checkVis=%v", appID, platformType, checkVisibility)
		}
		return setupBot{openID: "ou_bot_alpha", name: "Alpha \n Bot"}
	})
	if err != nil {
		t.Fatalf("create alpha failed: %v", err)
	}
	if !saved.Created || !res.ConfigSaved || !res.RestartRequired {
		t.Fatalf("unexpected save flags: res=%+v saved=%+v", res, saved)
	}
	if res.BindingFingerprint != core.BindingFingerprint("cli_alpha123") {
		t.Fatalf("binding fingerprint mismatch: %q", res.BindingFingerprint)
	}
	if res.BotName != "Alpha Bot" || res.BotOpenURL != "https://applink.larksuite.com/client/bot/open?appId=cli_alpha123" {
		t.Fatalf("unexpected bot info: %+v", res)
	}
	if res.AgentMode != "yolo" || res.AllowFromScope != "owner_only" || res.AllowFromClosed || !res.OwnerVerified {
		t.Fatalf("unexpected scope info: %+v", res)
	}

	// 2. Add a second Feishu bot where owner_open_id equals bot's own open_id -> must fail closed and omit DM URL.
	resAdd, savedAdd, err := saveWebFeishuSetupDetailed(core.FeishuSetupSaveRequest{
		ProjectName:  "alpha",
		AppID:        "cli_spoofed",
		AppSecret:    "sec_spoof",
		PlatformType: "feishu",
		OwnerOpenID:  "ou_same_as_bot",
		Mode:         core.FeishuSetupModeAdd,
	}, func(appID, appSecret, platformType string, checkVisibility bool) setupBot {
		if checkVisibility {
			t.Fatal("add mode must never check visibility to widen access")
		}
		return setupBot{openID: "ou_same_as_bot", name: "Spoofed Bot"}
	})
	if err != nil {
		t.Fatalf("add spoofed bot failed: %v", err)
	}
	if savedAdd.Created {
		t.Fatal("add mode must not create a new project")
	}
	if !resAdd.AllowFromClosed || resAdd.OwnerVerified || resAdd.AllowFromScope != "closed" || resAdd.BotOpenURL != "" {
		t.Fatalf("spoofed owner must fail closed without DM URL: %+v", resAdd)
	}
	if resAdd.WorkDir != workDir {
		t.Fatalf("add mode should carry existing project work_dir %q, got %q", workDir, resAdd.WorkDir)
	}

	// 3. Create another project where app is sole-visible to scanner -> group_and_app_availability.
	betaDir := filepath.Join(home, "beta-app")
	if err := os.MkdirAll(betaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	resBeta, _, err := saveWebFeishuSetupDetailed(core.FeishuSetupSaveRequest{
		ProjectName:  "beta",
		AppID:        "cli_beta456",
		AppSecret:    "sec_beta",
		PlatformType: "feishu",
		OwnerOpenID:  "ou_user_beta",
		WorkDir:      betaDir,
		AgentType:    "codex",
		Mode:         core.FeishuSetupModeCreate,
	}, func(appID, appSecret, platformType string, checkVisibility bool) setupBot {
		return setupBot{openID: "ou_bot_beta", name: "Beta Bot", soleVisibleUser: "ou_user_beta"}
	})
	if err != nil {
		t.Fatalf("create beta failed: %v", err)
	}
	if resBeta.AllowFromScope != "group_and_app_availability" || resBeta.AllowFromClosed || !resBeta.OwnerVerified {
		t.Fatalf("sole-visible beta scope = %+v", resBeta)
	}
	if resBeta.BotOpenURL != "https://applink.feishu.cn/client/bot/open?appId=cli_beta456" {
		t.Fatalf("beta DM URL = %q", resBeta.BotOpenURL)
	}

	// 4. When bot lookup returns no bot open_id, owner_verified must stay false (format check alone is not verification).
	resUnchecked, _, err := saveWebFeishuSetupDetailed(core.FeishuSetupSaveRequest{
		ProjectName:  "beta",
		AppID:        "cli_beta789",
		AppSecret:    "sec_beta789",
		PlatformType: "feishu",
		OwnerOpenID:  "ou_format_only",
		Mode:         core.FeishuSetupModeAdd,
	}, func(appID, appSecret, platformType string, checkVisibility bool) setupBot {
		return setupBot{}
	})
	if err != nil {
		t.Fatalf("add unchecked bot failed: %v", err)
	}
	if resUnchecked.OwnerVerified {
		t.Fatalf("format-checked open_id without bot lookup must not set owner_verified=true: %+v", resUnchecked)
	}
}

func TestVerifyTargetFeishuRuntime_MultiProjectAndDualDomainMatching(t *testing.T) {
	lockDir := t.TempDir()
	lockPath := filepath.Join(lockDir, ".config.toml.lock")
	if err := os.WriteFile(lockPath, []byte("5151"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := &daemon.Status{Installed: true, Running: true, PID: 5151}
	health := core.RuntimeHealth{
		Ready: false, // another project is unavailable, must not mask our ready target
		Projects: []core.RuntimeProjectHealth{
			{
				Name:  "alpha",
				Ready: true,
				Platforms: []core.RuntimePlatformHealth{
					{Name: "feishu", State: core.RuntimePlatformReady, BindingFingerprint: core.BindingFingerprint("cli_alpha_feishu")},
					{Name: "lark", State: core.RuntimePlatformReady, BindingFingerprint: core.BindingFingerprint("cli_alpha_lark")},
				},
			},
			{
				Name:  "beta",
				Ready: false,
				Platforms: []core.RuntimePlatformHealth{
					{Name: "feishu", State: core.RuntimePlatformStarting, BindingFingerprint: core.BindingFingerprint("cli_beta_starting")},
					{Name: "lark", State: core.RuntimePlatformStandby, BindingFingerprint: core.BindingFingerprint("cli_beta_standby")},
					{Name: "feishu", State: core.RuntimePlatformUnavailable, BindingFingerprint: core.BindingFingerprint("cli_beta_down"), Reason: "network error"},
				},
			},
		},
	}

	// Exact matches succeed in multi-project / multi-bot / dual-domain setup.
	if err := verifyTargetFeishuRuntime(st, health, lockPath, "alpha", "feishu", "cli_alpha_feishu"); err != nil {
		t.Fatalf("expected alpha/feishu ready, got %v", err)
	}
	if err := verifyTargetFeishuRuntime(st, health, lockPath, "alpha", "lark", "cli_alpha_lark"); err != nil {
		t.Fatalf("expected alpha/lark ready, got %v", err)
	}

	// Mismatches and non-ready states must all fail.
	cases := []struct {
		name     string
		status   *daemon.Status
		project  string
		platform string
		appID    string
	}{
		{"wrong project", st, "missing", "feishu", "cli_alpha_feishu"},
		{"wrong domain", st, "alpha", "lark", "cli_alpha_feishu"},
		{"wrong bot", st, "alpha", "feishu", "cli_other"},
		{"starting bot", st, "beta", "feishu", "cli_beta_starting"},
		{"standby bot", st, "beta", "lark", "cli_beta_standby"},
		{"unavailable bot", st, "beta", "feishu", "cli_beta_down"},
		{"wrong pid", &daemon.Status{Installed: true, Running: true, PID: 9999}, "alpha", "feishu", "cli_alpha_feishu"},
		{"stopped daemon", &daemon.Status{Installed: true, Running: false, PID: 5151}, "alpha", "feishu", "cli_alpha_feishu"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := verifyTargetFeishuRuntime(tc.status, health, lockPath, tc.project, tc.platform, tc.appID); err == nil {
				t.Fatalf("case %s: expected error, got nil", tc.name)
			}
		})
	}
}

func TestFeishuSetup_CLIShowsProgressProjectRiskAndNextSteps(t *testing.T) {
	t.Run("first QR shows project name, Full Access risk, progress, and own first task cue", func(t *testing.T) {
		_, dir := firstSetupTestDir(t)
		deps := feishuSetupDeps{
			tools:      newReadyFakeLarkCLI(),
			checkCodex: func(string, bool) error { return nil },
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				return &registrationFlowResult{
					AppID:       "cli_shop1",
					AppSecret:   "sec_shop1",
					OwnerOpenID: "ou_owner1",
					Platform:    "feishu",
				}, nil
			},
			botInfo: func(_, _, _ string, _ bool) setupBot {
				return setupBot{openID: "ou_bot1", name: "Shop Bot"}
			},
			start: func(string, feishuSetupTarget) error { return nil },
		}

		var out bytes.Buffer
		if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil {
			t.Fatalf("executeFeishuSetup failed: %v", err)
		}
		got := out.String()
		for _, want := range []string{
			"shop-web",
			dir,
			"Full Access",
			"Shop Bot",
			"https://applink.feishu.cn/client/bot/open?appId=cli_shop1",
			"[1/4]",
			"[2/4]",
			"[3/4]",
			"[4/4]",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("first QR output missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("service failure includes concrete next step without DM link", func(t *testing.T) {
		_, _ = firstSetupTestDir(t)
		deps := feishuSetupDeps{
			tools:      newReadyFakeLarkCLI(),
			checkCodex: func(string, bool) error { return nil },
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				return &registrationFlowResult{
					AppID:       "cli_fail1",
					AppSecret:   "sec_fail1",
					OwnerOpenID: "ou_owner1",
					Platform:    "lark",
				}, nil
			},
			botInfo: func(_, _, _ string, _ bool) setupBot {
				return setupBot{openID: "ou_bot1", name: "Fail Bot"}
			},
			start: func(string, feishuSetupTarget) error { return errors.New("socket timeout") },
		}

		var out bytes.Buffer
		err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
		if err == nil {
			t.Fatal("expected start failure")
		}
		if strings.Contains(out.String(), "/client/bot/open") {
			t.Fatalf("failed start must never output DM link:\n%s", out.String())
		}
		if !strings.Contains(err.Error(), "codex-on-lark daemon status") {
			t.Fatalf("service failure should include concrete next step, got: %v", err)
		}
	})

	t.Run("fail-closed receipt hides DM link", func(t *testing.T) {
		var out bytes.Buffer
		if err := printFeishuSetupReceipt(&out, "/tmp/config.toml", "proj-b", "cli_closed", "feishu", setupBot{name: "Closed Bot"}, config.PlaceholderFeishuAllowFrom, "", false); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "/client/bot/open") {
			t.Fatalf("fail-closed receipt must not expose DM link:\n%s", out.String())
		}
	})

	t.Run("read-only unready retry includes concrete next steps and withholds DM link", func(t *testing.T) {
		var out bytes.Buffer
		if err := printFeishuSetupReceipt(&out, "/tmp/config.toml", "proj-a", "cli_a", "feishu", setupBot{}, "ou_owner", "Bot saved in /tmp/config.toml. Could not confirm the background connection.", false); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "/client/bot/open") {
			t.Fatalf("unready receipt must never expose DM link before verification:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "codex-on-lark daemon status") || !strings.Contains(out.String(), "cli_a") {
			t.Fatalf("unready receipt should show concrete next step and saved app_id:\n%s", out.String())
		}
	})
}

func TestFeishuSetupRecoveryUsesInstalledCommand(t *testing.T) {
	original := os.Args[0]
	t.Cleanup(func() { os.Args[0] = original })
	for _, cli := range []string{"cc-connect-next", "codex-on-lark"} {
		os.Args[0] = filepath.Join("bin", cli)
		path := filepath.Join("work", "codex-on-lark", "config.toml")
		for _, lang := range []core.Language{core.LangEnglish, core.LangChinese, core.LangTraditionalChinese, core.LangJapanese, core.LangSpanish} {
			hint := setupServiceFailureNextStep(lang, path)
			if !strings.Contains(setupCodexNextStep(lang), cli+" feishu setup") || !strings.Contains(hint, cli+" daemon status") || !strings.Contains(hint, cli+" feishu setup") || !strings.Contains(hint, cli+" --config "+strconv.Quote(path)) {
				t.Errorf("%s recovery does not use %s or changed the config path: %s", lang, cli, hint)
			}
		}
		if got := larkcli.RepairSetupCommand("codex-on-lark", 2, 2); got != cli+" lark-cli setup --project codex-on-lark --platform-index 2" {
			t.Errorf("wrong repair command for %s: %s", cli, got)
		}
		var receipt bytes.Buffer
		if err := printFeishuSetupReceiptForSlot(&receipt, path, "demo", "cli_test", "lark", setupBot{}, "ou_owner", "", 2, false, true); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(receipt.String(), cli+" feishu setup --project demo --platform-index 2") || !strings.Contains(receipt.String(), cli+" daemon restart") {
			t.Errorf("wrong added bot recovery for %s: %s", cli, receipt.String())
		}
		receipt.Reset()
		if err := printFeishuSetupReceipt(&receipt, path, "demo", "cli_test", "lark", setupBot{}, "ou_owner", "saved", false); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(receipt.String(), cli+" daemon restart") || !strings.Contains(receipt.String(), cli+" feishu setup --project demo") {
			t.Errorf("wrong recovery commands for %s: %s", cli, receipt.String())
		}
	}
}
