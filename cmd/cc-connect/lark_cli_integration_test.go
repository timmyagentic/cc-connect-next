package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
	"github.com/timmyagentic/cc-connect-next/internal/larkcli"
)

type boundTestPlatform struct {
	name      string
	bindingID string
}

func (p *boundTestPlatform) Name() string                             { return p.name }
func (p *boundTestPlatform) Start(core.MessageHandler) error          { return nil }
func (p *boundTestPlatform) Reply(context.Context, any, string) error { return nil }
func (p *boundTestPlatform) Send(context.Context, any, string) error  { return nil }
func (p *boundTestPlatform) Stop() error                              { return nil }
func (p *boundTestPlatform) RuntimeBindingID() string                 { return p.bindingID }

func TestFeishuSetup_EarlyPreflightRefusalAndInstallFailuresStopBeforeQR(t *testing.T) {
	t.Run("interactive refusal stops before QR and does not install", func(t *testing.T) {
		path, _ := firstSetupTestDir(t)
		proc := newReadyFakeLarkCLI()
		proc.missing = true
		scans := 0
		deps := feishuSetupDeps{
			tools:       proc,
			interactive: func() bool { return true },
			checkCodex:  func(string, bool) error { return nil },
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				scans++
				return nil, errors.New("should not scan")
			},
		}
		var out bytes.Buffer
		err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader("n\n"), deps)
		if err == nil || !strings.Contains(err.Error(), "declined") {
			t.Fatalf("expected user refusal error, got err=%v out=%q", err, out.String())
		}
		if scans != 0 {
			t.Fatalf("scans = %d, want 0", scans)
		}
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Fatalf("config file must not be written on refusal: %v", statErr)
		}
		for _, c := range proc.calls {
			if c.name == proc.npmPath {
				t.Fatalf("npm must not run after user declined: %#v", c)
			}
		}
	})

	t.Run("non-interactive missing without flag refuses silent install before QR", func(t *testing.T) {
		_, _ = firstSetupTestDir(t)
		proc := newReadyFakeLarkCLI()
		proc.missing = true
		scans := 0
		deps := feishuSetupDeps{
			tools:       proc,
			interactive: func() bool { return false },
			checkCodex:  func(string, bool) error { return nil },
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				scans++
				return nil, nil
			},
		}
		var out bytes.Buffer
		err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
		if err == nil || !strings.Contains(err.Error(), "--lark-cli") {
			t.Fatalf("expected non-interactive remediation error, got err=%v", err)
		}
		if scans != 0 {
			t.Fatalf("scans = %d, want 0", scans)
		}
	})

	t.Run("outdated CLI upgraded with --lark-cli before QR via official npm only", func(t *testing.T) {
		_, _ = firstSetupTestDir(t)
		proc := newReadyFakeLarkCLI()
		proc.outdated = true
		proc.version = "0.8.0"
		scans := 0
		starts := 0
		deps := feishuSetupDeps{
			tools:       proc,
			interactive: func() bool { return false },
			checkCodex:  func(string, bool) error { return nil },
			register: func(registrationFlowOptions) (*registrationFlowResult, error) {
				scans++
				return &registrationFlowResult{AppID: "cli_up", AppSecret: "sec_up", OwnerOpenID: "ou_owner", Platform: "feishu"}, nil
			},
			botInfo: func(_, _, _ string, _ bool) setupBot { return setupBot{openID: "ou_bot", name: "Up Bot"} },
			start:   func(string, feishuSetupTarget) error { starts++; return nil },
		}
		var out bytes.Buffer
		err := executeFeishuSetup([]string{"--lark-cli"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
		if err != nil {
			t.Fatalf("setup with --lark-cli failed: %v", err)
		}
		if scans != 1 || starts != 1 {
			t.Fatalf("scans=%d starts=%d", scans, starts)
		}
		sawNPM := false
		for _, c := range proc.calls {
			if c.name == proc.npmPath && slices.Equal(c.args, []string{"install", "-g", "--no-audit", "--no-fund", "@larksuite/cli@latest"}) {
				sawNPM = true
			}
			if strings.Contains(strings.Join(c.args, " "), "skills add") || c.name == "npx" {
				t.Fatalf("global skills installer must never run: %#v", c)
			}
		}
		if !sawNPM {
			t.Fatalf("expected official npm upgrade call, calls=%#v", proc.calls)
		}
	})

	t.Run("install EACCES / offline / timeout / skills-read failure give recoverable hints", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			setup    func(*statefulFakeLarkCLI)
			wantText string
		}{
			{
				name: "permission denied",
				setup: func(p *statefulFakeLarkCLI) {
					p.missing = true
					p.installErr = errors.New("exit status 243")
					p.installStderr = "npm ERR! code EACCES permission denied"
				},
				wantText: "permission denied",
			},
			{
				name: "offline",
				setup: func(p *statefulFakeLarkCLI) {
					p.missing = true
					p.installErr = errors.New("exit status 1")
					p.installStderr = "npm ERR! code ENOTFOUND registry.npmjs.org"
				},
				wantText: "network unavailable",
			},
			{
				name: "timeout",
				setup: func(p *statefulFakeLarkCLI) {
					p.missing = true
					p.installErr = context.DeadlineExceeded
				},
				wantText: "timed out",
			},
			{
				name: "skills read broken",
				setup: func(p *statefulFakeLarkCLI) {
					p.skillsReadErr = errors.New("embedded skill corrupted")
					p.installErr = errors.New("still broken")
				},
				wantText: "still broken",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, _ = firstSetupTestDir(t)
				proc := newReadyFakeLarkCLI()
				tc.setup(proc)
				deps := feishuSetupDeps{
					tools:       proc,
					interactive: func() bool { return false },
					checkCodex:  func(string, bool) error { return nil },
					register: func(registrationFlowOptions) (*registrationFlowResult, error) {
						t.Fatal("must not scan when preflight fails")
						return nil, nil
					},
				}
				var out bytes.Buffer
				err := executeFeishuSetup([]string{"--lark-cli"}, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), tc.wantText) {
					t.Fatalf("err = %v, want %q", err, tc.wantText)
				}
			})
		}
	})
}

func TestFeishuSetup_LegacyPendingSkipToolsIsIgnoredOnResume(t *testing.T) {
	path, _ := firstSetupTestDir(t)
	proc := newReadyFakeLarkCLI()
	lookups := 0
	starts := 0
	deps := feishuSetupDeps{
		tools:      proc,
		checkCodex: func(string, bool) error { return nil },
		register: func(registrationFlowOptions) (*registrationFlowResult, error) {
			return &registrationFlowResult{AppID: "cli_legacy", AppSecret: "sec_legacy", OwnerOpenID: "ou_owner", Platform: "feishu"}, nil
		},
		botInfo: func(_, _, _ string, _ bool) setupBot {
			lookups++
			if lookups <= 2 {
				return setupBot{} // trigger pending owner verification
			}
			return setupBot{openID: "ou_bot", name: "Legacy Bot"}
		},
		start: func(string, feishuSetupTarget) error {
			starts++
			return nil
		},
	}

	var out bytes.Buffer
	if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err == nil {
		t.Fatal("expected pending owner pause")
	}

	// Simulate an older version's pending file with SkipTools=true.
	wd, _ := os.Getwd()
	target, err := planFeishuSetup(path, "", wd, 0)
	if err != nil {
		t.Fatal(err)
	}
	pendingPath := target.pendingStartPath(path)
	raw, err := os.ReadFile(pendingPath)
	if err != nil {
		t.Fatal(err)
	}
	var pending pendingQROwner
	if err := json.Unmarshal(raw, &pending); err != nil {
		t.Fatal(err)
	}
	pending.SkipTools = true
	rewritten, _ := json.Marshal(pending)
	if err := os.WriteFile(pendingPath, rewritten, 0600); err != nil {
		t.Fatal(err)
	}

	// Force whoami failure on resume: even with legacy SkipTools=true, setup must NOT silently skip lark-cli or claim ready!
	proc.whoamiErr = errors.New("token check failed")
	out.Reset()
	if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err == nil {
		t.Fatal("resume with legacy SkipTools=true must not silently skip required lark-cli")
	}
	if starts != 0 || strings.Contains(out.String(), "/client/bot/open") {
		t.Fatalf("must not start or report ready when lark-cli verification fails: starts=%d out=%q", starts, out.String())
	}

	// Recover without rescanning once lark-cli succeeds.
	proc.whoamiErr = nil
	out.Reset()
	if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil {
		t.Fatalf("resume after lark-cli recovery failed: %v", err)
	}
	if starts != 1 {
		t.Fatalf("starts = %d, want 1", starts)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Projects[0].FeishuToolProfileForApp("cli_legacy"); got == "" {
		t.Fatal("verified lark_cli_profile was not persisted on resume")
	}
}

func TestAttachWebSetupLarkCLIStatus_NeverInstallsFromHTTPAndReportsTruthfully(t *testing.T) {
	prev := config.ConfigPath
	t.Cleanup(func() { config.ConfigPath = prev })
	dir := t.TempDir()
	config.ConfigPath = filepath.Join(dir, "config.toml")

	req := core.FeishuSetupSaveRequest{
		ProjectName:  "web-proj",
		AppID:        "cli_web1",
		AppSecret:    "sec_web1",
		PlatformType: "feishu",
		OwnerOpenID:  "ou_owner",
		WorkDir:      dir,
		AgentType:    "codex",
		Mode:         core.FeishuSetupModeCreate,
	}
	res, saved, err := saveWebFeishuSetupDetailed(req, func(_, _, _ string, _ bool) setupBot {
		return setupBot{openID: "ou_bot", name: "Web Bot"}
	})
	if err != nil {
		t.Fatal(err)
	}

	// Missing lark-cli: must report lark_cli_ready=false, NEVER invoke npm!
	missingProc := newReadyFakeLarkCLI()
	missingProc.missing = true
	attachWebSetupLarkCLIStatus(res, saved, req, missingProc)
	if res.LarkCLIReady == nil || *res.LarkCLIReady {
		t.Fatalf("expected lark_cli_ready=false, got %+v", res)
	}
	if res.LarkCLIStatus != string(larkcli.StatusMissing) || !strings.Contains(res.LarkCLIRemediation, "cc-connect-next lark-cli setup") {
		t.Fatalf("unexpected web lark-cli metadata: %+v", res)
	}
	for _, c := range missingProc.calls {
		if c.name == missingProc.npmPath {
			t.Fatalf("HTTP setup save must never run npm install: %#v", c)
		}
	}

	// Ready lark-cli: binds isolated profile for bot #1 and bot #2 (add mode) without changing global default!
	readyProc := newReadyFakeLarkCLI(larkCLIProfile{Name: "personal", AppID: "cli_personal", Active: true, Effective: true})
	attachWebSetupLarkCLIStatus(res, saved, req, readyProc)
	if res.LarkCLIReady == nil || !*res.LarkCLIReady {
		t.Fatalf("expected lark_cli_ready=true, got %+v", res)
	}

	addReq := core.FeishuSetupSaveRequest{
		ProjectName:  "web-proj",
		AppID:        "cli_web2",
		AppSecret:    "sec_web2",
		PlatformType: "lark",
		OwnerOpenID:  "ou_owner2",
		Mode:         core.FeishuSetupModeAdd,
	}
	addRes, addSaved, err := saveWebFeishuSetupDetailed(addReq, func(_, _, _ string, _ bool) setupBot {
		return setupBot{openID: "ou_bot2", name: "Web Bot 2"}
	})
	if err != nil {
		t.Fatal(err)
	}
	attachWebSetupLarkCLIStatus(addRes, addSaved, addReq, readyProc)
	if addRes.LarkCLIReady == nil || !*addRes.LarkCLIReady {
		t.Fatalf("expected second bot lark_cli_ready=true, got %+v", addRes)
	}

	cfg, err := config.Load(config.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	p1 := cfg.Projects[0].FeishuToolProfileForApp("cli_web1")
	p2 := cfg.Projects[0].FeishuToolProfileForApp("cli_web2")
	if p1 == "" || p2 == "" || p1 == p2 {
		t.Fatalf("expected distinct verified per-bot profiles, got p1=%q p2=%q", p1, p2)
	}
	if !readyProc.profiles[0].Active || readyProc.profiles[0].Name != "personal" {
		t.Fatalf("global personal default was modified: %+v", readyProc.profiles)
	}
}

func TestUpdatePreflightBlocksWhenLarkCLIMissingPreservingServiceAndConfig(t *testing.T) {
	missingProc := newReadyFakeLarkCLI()
	missingProc.missing = true
	preflight := larkCLIUpdatePreflight(missingProc)

	// CLI update preflight must block before touching network/installation.
	if err := runChannelUpdateWithPreflight(updateOptions{}, preflight); err == nil || !strings.Contains(err.Error(), "upgrade preflight blocked") {
		t.Fatalf("expected CLI update preflight block, got err=%v", err)
	}

	// Outdated lark-cli must also block.
	outdatedProc := newReadyFakeLarkCLI()
	outdatedProc.outdated = true
	outdatedProc.version = "0.7.0"
	if err := larkCLIUpdatePreflight(outdatedProc)(t.Context()); err == nil || !strings.Contains(err.Error(), "upgrade preflight blocked") {
		t.Fatalf("expected outdated CLI to block update preflight, got err=%v", err)
	}

	// Ready lark-cli passes preflight.
	if err := larkCLIUpdatePreflight(newReadyFakeLarkCLI())(t.Context()); err != nil {
		t.Fatalf("ready lark-cli failed update preflight: %v", err)
	}
}

func TestProjectLarkCLIRuntime_MultiBotConcurrencyAndFailClosed(t *testing.T) {
	proj := config.ProjectConfig{
		Name: "multi-bot",
		Agent: config.AgentConfig{
			Type: "codex",
			Options: map[string]any{
				"work_dir":             t.TempDir(),
				"env":                  map[string]any{"CUSTOM_ENV": "keep-me"},
				"append_system_prompt": "Keep custom user instructions.",
			},
		},
		Platforms: []config.PlatformConfig{
			{Type: "feishu", Options: map[string]any{"app_id": "cli_botA", "app_secret": "secA", "lark_cli_profile": "prof-a"}},
			{Type: "lark", Options: map[string]any{"app_id": "cli_botB", "app_secret": "secB", "lark_cli_profile": "prof-b"}},
			{Type: "feishu", Options: map[string]any{"app_id": "cli_botC", "app_secret": "secC"}}, // unbound!
		},
	}

	proc := newReadyFakeLarkCLI(
		larkCLIProfile{Name: "personal", AppID: "cli_personal", Active: true, Effective: true},
		larkCLIProfile{Name: "prof-a", AppID: "cli_botA"},
		larkCLIProfile{Name: "prof-b", AppID: "cli_botB"},
	)
	rt := newProjectLarkCLIRuntime(proj, proc)

	platA := &boundTestPlatform{name: "feishu", bindingID: "cli_botA"}
	platB := &boundTestPlatform{name: "lark", bindingID: "cli_botB"}
	platC := &boundTestPlatform{name: "feishu", bindingID: "cli_botC"}

	// Concurrent resolution across Bot A, Bot B, and unbound Bot C under -race.
	var wg sync.WaitGroup
	errs := make(chan string, 60)
	for i := 0; i < 20; i++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			spec := rt.ResolvePlatformTools(t.Context(), platA)
			if !slices.Contains(spec.Env, "LARKSUITE_CLI_PROFILE=prof-a") || !strings.Contains(spec.PromptBrief, `app_id="cli_botA"`) || strings.Contains(spec.PromptBrief, "cli_botB") {
				errs <- "botA got wrong spec: " + strings.Join(spec.Env, ",")
			}
			if !strings.Contains(spec.PromptBrief, "lark-cli skills list") || !strings.Contains(spec.PromptBrief, "lark-cli skills read") {
				errs <- "botA brief missing on-demand skills guidance"
			}
			if strings.Contains(spec.PromptBrief, "\n\n") {
				errs <- "botA brief must be single-block with no blank lines"
			}
		}()
		go func() {
			defer wg.Done()
			spec := rt.ResolvePlatformTools(t.Context(), platB)
			if !slices.Contains(spec.Env, "LARKSUITE_CLI_PROFILE=prof-b") || !strings.Contains(spec.PromptBrief, `app_id="cli_botB"`) || strings.Contains(spec.PromptBrief, "cli_botA") {
				errs <- "botB got wrong spec: " + strings.Join(spec.Env, ",")
			}
		}()
		go func() {
			defer wg.Done()
			spec := rt.ResolvePlatformTools(t.Context(), platC)
			if !slices.Contains(spec.Env, "LARKSUITE_CLI_PROFILE="+larkcli.UnboundProfileSentinel) {
				errs <- "unbound botC did not fail closed with sentinel profile"
			}
			if !strings.Contains(spec.PromptBrief, "UNAVAILABLE") || !strings.Contains(spec.PromptBrief, "cc-connect-next lark-cli setup") {
				errs <- "unbound botC brief missing truthful unavailability + repair"
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}

	// Verify caching prevented per-message CLI spam (should be a tiny constant number of calls, NOT 60 * 4!).
	proc.mu.Lock()
	callCount := len(proc.calls)
	proc.mu.Unlock()
	if callCount > 15 {
		t.Fatalf("expected cached probes without per-call CLI execution, got %d calls", callCount)
	}

	// Global personal default profile must NEVER be modified.
	if !proc.profiles[0].Active || proc.profiles[0].Name != "personal" {
		t.Fatalf("personal default profile changed: %+v", proc.profiles)
	}

	// Unbound manifest query on multi-bot project reports conditional lark-cli and fails closed env.
	unboundSpec := rt.ResolvePlatformTools(t.Context(), nil)
	if !slices.Contains(unboundSpec.Env, "LARKSUITE_CLI_PROFILE="+larkcli.UnboundProfileSentinel) {
		t.Fatalf("nil platform must fail closed: %+v", unboundSpec.Env)
	}
	if len(unboundSpec.Tools) != 2 || unboundSpec.Tools[0].Availability.State != core.CapabilityConditional {
		t.Fatalf("expected conditional multi-bot manifest tool, got %+v", unboundSpec.Tools)
	}

	// Local doctor checks report pass for A and B, fail for unbound C, without mutating anything.
	checks := rt.LocalDoctorChecks(t.Context())
	if len(checks) != 4 {
		t.Fatalf("expected 4 doctor checks (CLI + 3 bots), got %+v", checks)
	}
	if checks[0].Status != core.DoctorPass || checks[1].Status != core.DoctorPass || checks[2].Status != core.DoctorPass || checks[3].Status != core.DoctorFail {
		t.Fatalf("unexpected doctor statuses: %+v", checks)
	}
}

func TestProjectLarkCLIRuntime_CacheExpiryRefreshesAfterRepair(t *testing.T) {
	proj := config.ProjectConfig{
		Name: "refresh",
		Platforms: []config.PlatformConfig{
			{Type: "feishu", Options: map[string]any{"app_id": "cli_r1", "app_secret": "sec", "lark_cli_profile": "prof-r1"}},
		},
	}
	proc := newReadyFakeLarkCLI()
	proc.missing = true
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	rt := newProjectLarkCLIRuntime(proj, proc)
	rt.now = func() time.Time { return now }
	plat := &boundTestPlatform{name: "feishu", bindingID: "cli_r1"}

	before := rt.ResolvePlatformTools(t.Context(), plat)
	if before.Tools[0].Availability.State != core.CapabilityUnavailable {
		t.Fatalf("expected unavailable before install: %+v", before.Tools)
	}

	// Simulate operator installing lark-cli and binding profile externally, then TTL elapsing.
	proc.missing = false
	proc.profiles = append(proc.profiles, larkCLIProfile{Name: "prof-r1", AppID: "cli_r1"})
	now = now.Add(2 * time.Minute)

	after := rt.ResolvePlatformTools(t.Context(), plat)
	if after.Tools[0].Availability.State != core.CapabilityAvailable || !slices.Contains(after.Env, "LARKSUITE_CLI_PROFILE=prof-r1") {
		t.Fatalf("expected refreshed ready state after TTL: %+v", after)
	}
	if strings.Contains(after.PromptBrief, "unless the user explicitly asks") {
		t.Fatalf("readySpec prompt must stay strict bot-only without user-identity exception: %q", after.PromptBrief)
	}
	if !strings.Contains(after.PromptBrief, "Always keep `--as bot`") {
		t.Fatalf("readySpec prompt missing strict bot-only rule: %q", after.PromptBrief)
	}
}

func TestPreflightRequiredLarkCLI_ExplicitConsentOnlyAndDevNullNotInteractive(t *testing.T) {
	t.Run("eof_declines_without_running_npm", func(t *testing.T) {
		proc := newReadyFakeLarkCLI()
		proc.missing = true
		var out bytes.Buffer
		_, err := preflightRequiredLarkCLI(t.Context(), &out, strings.NewReader(""), false, true, proc)
		if err == nil {
			t.Fatal("expected EOF to decline install")
		}
		for _, call := range proc.calls {
			if call.name == proc.npmPath || call.name == "npm" {
				t.Fatalf("EOF must not run npm install, calls=%v", proc.calls)
			}
		}
	})

	t.Run("empty_enter_declines_without_running_npm", func(t *testing.T) {
		proc := newReadyFakeLarkCLI()
		proc.missing = true
		var out bytes.Buffer
		_, err := preflightRequiredLarkCLI(t.Context(), &out, strings.NewReader("\n"), false, true, proc)
		if err == nil {
			t.Fatal("expected empty newline to decline install")
		}
		for _, call := range proc.calls {
			if call.name == proc.npmPath || call.name == "npm" {
				t.Fatalf("empty input must not run npm install, calls=%v", proc.calls)
			}
		}
	})

	t.Run("noninteractive_without_flag_declines_even_with_yes_input", func(t *testing.T) {
		proc := newReadyFakeLarkCLI()
		proc.missing = true
		var out bytes.Buffer
		_, err := preflightRequiredLarkCLI(t.Context(), &out, strings.NewReader("y\n"), false, false, proc)
		if err == nil {
			t.Fatal("expected non-interactive without --lark-cli to fail")
		}
		for _, call := range proc.calls {
			if call.name == proc.npmPath || call.name == "npm" {
				t.Fatalf("non-interactive must not run npm install without flag, calls=%v", proc.calls)
			}
		}
	})

	t.Run("explicit_yes_installs_via_official_npm", func(t *testing.T) {
		proc := newReadyFakeLarkCLI()
		proc.missing = true
		var out bytes.Buffer
		probe, err := preflightRequiredLarkCLI(t.Context(), &out, strings.NewReader("y\n"), false, true, proc)
		if err != nil || probe.Status != larkcli.StatusReady {
			t.Fatalf("explicit yes failed: probe=%+v err=%v", probe, err)
		}
	})

	t.Run("dev_null_is_not_interactive_terminal", func(t *testing.T) {
		devNull, err := os.Open(os.DevNull)
		if err != nil {
			t.Skipf("cannot open %s: %v", os.DevNull, err)
		}
		defer func() { _ = devNull.Close() }()
		if fileIsInteractiveTerminal(devNull) {
			t.Fatalf("%s must not be treated as an interactive terminal", os.DevNull)
		}
	})
}

func writeMultiBotConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	raw := `[[projects]]
name = "multi"

[projects.agent]
type = "codex"

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_botA"
app_secret = "secA"
lark_cli_profile = "prof-a"

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_botB"
app_secret = "secB"
lark_cli_profile = "prof-b"

[[projects.platforms]]
type = "lark"

[projects.platforms.options]
app_id = "cli_botC"
app_secret = "secC"
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCrossBoundarySanitization_ChatDoctorWebManifestPromptAndMultiBotSlotOne(t *testing.T) {
	cfgPath := writeMultiBotConfig(t)
	prevCfg := config.ConfigPath
	config.ConfigPath = cfgPath
	t.Cleanup(func() { config.ConfigPath = prevCfg })

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	proj := cfg.Projects[0]

	t.Run("chat_doctor_hides_host_paths_raw_stderr_and_other_bots", func(t *testing.T) {
		proc := newReadyFakeLarkCLI(
			larkCLIProfile{Name: "prof-a", AppID: "cli_botA"},
			larkCLIProfile{Name: "prof-b", AppID: "cli_botB"},
		)
		proc.binPath = "/Users/private-owner/.nvm/versions/node/v24.18.0/bin/lark-cli"
		proc.whoamiErrByProfile = map[string]string{
			"prof-a": "RAW_WHOAMI_STDERR_SECRET /Users/private-owner/secret.key",
		}

		rt := newProjectLarkCLIRuntime(proj, proc)
		platA := &boundTestPlatform{name: "feishu", bindingID: "cli_botA"}

		// Chat /doctor scoped to platA: must NOT expose host path, raw stderr, or bot B's profile/app.
		chatChecks := rt.DoctorChecksForPlatform(t.Context(), platA)
		var chatCombined strings.Builder
		for _, c := range chatChecks {
			chatCombined.WriteString(c.Name + ": " + c.Detail + "\n")
		}
		chatOut := chatCombined.String()
		for _, forbidden := range []string{"/Users/private-owner", "RAW_WHOAMI_STDERR_SECRET", "prof-b", "cli_botB", "cli_botC"} {
			if strings.Contains(chatOut, forbidden) {
				t.Fatalf("chat /doctor leaked %q:\n%s", forbidden, chatOut)
			}
		}
		// Multi-bot slot #1 repair command must include --platform-index 1 and be accepted by resolveLarkCLITarget.
		if !strings.Contains(chatOut, "--project multi --platform-index 1") {
			t.Fatalf("multi-bot slot #1 chat /doctor missing --platform-index 1:\n%s", chatOut)
		}
		if _, err := resolveLarkCLITarget(cfgPath, "multi", 1); err != nil {
			t.Fatalf("repair command target (multi, 1) must be accepted by resolveLarkCLITarget: %v", err)
		}

		// Card /doctor (p == nil) must only report aggregate count, never individual bot profiles or host paths.
		cardChecks := rt.DoctorChecksForPlatform(t.Context(), nil)
		var cardCombined strings.Builder
		for _, c := range cardChecks {
			cardCombined.WriteString(c.Name + ": " + c.Detail + "\n")
		}
		cardOut := cardCombined.String()
		for _, forbidden := range []string{"/Users/private-owner", "RAW_WHOAMI_STDERR_SECRET", "prof-a", "prof-b", "cli_botA", "cli_botB"} {
			if strings.Contains(cardOut, forbidden) {
				t.Fatalf("card /doctor leaked %q:\n%s", forbidden, cardOut)
			}
		}

		// Local CLI doctor retains host binary path and per-bot details for the local operator.
		localChecks := rt.LocalDoctorChecks(t.Context())
		if len(localChecks) != 4 || !strings.Contains(localChecks[0].Detail, "/Users/private-owner/.nvm") {
			t.Fatalf("local doctor should preserve operator details: %+v", localChecks)
		}

		// Model prompt & capability manifest unavailableSpec must NOT leak raw stderr or host paths.
		specA := rt.ResolvePlatformTools(t.Context(), platA)
		for _, surface := range []string{specA.PromptBrief, specA.Tools[0].Availability.Reason, specA.Tools[0].Availability.ReasonZH} {
			for _, forbidden := range []string{"RAW_WHOAMI_STDERR_SECRET", "/Users/private-owner"} {
				if strings.Contains(surface, forbidden) {
					t.Fatalf("cross-boundary surface leaked %q: %q", forbidden, surface)
				}
			}
		}
		if !strings.Contains(specA.PromptBrief, "--platform-index 1") {
			t.Fatalf("slot #1 unavailable prompt brief missing --platform-index 1: %q", specA.PromptBrief)
		}
	})

	t.Run("web_setup_sanitizes_stderr_and_includes_slot_one_platform_index", func(t *testing.T) {
		proc := newReadyFakeLarkCLI()
		proc.skillsListStderr = "RAW_SKILLS_STDERR /Users/private-owner/internal"
		res := &core.FeishuSetupSaveResult{ProjectName: "multi", ConfigSaved: true}
		saved := &config.FeishuCredentialUpdateResult{ProjectName: "multi", PlatformType: "feishu", PlatformAbsIndex: 0}
		attachWebSetupLarkCLIStatus(res, saved, core.FeishuSetupSaveRequest{AppID: "cli_botA", AppSecret: "secA"}, proc)
		if res.LarkCLIReady == nil || *res.LarkCLIReady {
			t.Fatalf("expected lark_cli_ready=false: %+v", res)
		}
		for _, forbidden := range []string{"RAW_SKILLS_STDERR", "/Users/private-owner"} {
			if strings.Contains(res.LarkCLIReason, forbidden) || strings.Contains(res.Message, forbidden) {
				t.Fatalf("Web response leaked %q: reason=%q msg=%q", forbidden, res.LarkCLIReason, res.Message)
			}
		}
		if !strings.Contains(res.LarkCLIRemediation, "--project multi --platform-index 1") {
			t.Fatalf("Web remediation for multi-bot slot #1 missing --platform-index 1: %q", res.LarkCLIRemediation)
		}

		// Also verify bind-error path does not leak raw stderr.
		procBindFail := newReadyFakeLarkCLI()
		procBindFail.whoamiErrByProfile = map[string]string{
			"cc-connect-next-multi": "BIND_RAW_STDERR_DETAIL /etc/secret",
		}
		res2 := &core.FeishuSetupSaveResult{ProjectName: "multi", ConfigSaved: true}
		attachWebSetupLarkCLIStatus(res2, saved, core.FeishuSetupSaveRequest{AppID: "cli_botA", AppSecret: "secA"}, procBindFail)
		if res2.LarkCLIReady == nil || *res2.LarkCLIReady {
			t.Fatalf("expected lark_cli_ready=false on bind failure: %+v", res2)
		}
		if strings.Contains(res2.LarkCLIReason, "BIND_RAW_STDERR_DETAIL") || strings.Contains(res2.LarkCLIReason, "/etc/secret") {
			t.Fatalf("Web bind failure leaked raw stderr: %q", res2.LarkCLIReason)
		}
	})
}

func TestMigrateCommand_PreflightBlocksBeforeCutoverAndCustomTargetWritesProfile(t *testing.T) {
	sourceTOML := `language = "zh"

[[projects]]
name = "alpha"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "."

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_migA"
app_secret = "sec_migA"
`

	t.Run("switch_preflight_blocks_before_stopping_old_service_or_writing_target", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		src := filepath.Join(home, ".cc-connect")
		dst := filepath.Join(home, "custom-next")
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "config.toml"), []byte(sourceTOML), 0o600); err != nil {
			t.Fatal(err)
		}

		proc := newReadyFakeLarkCLI()
		proc.missing = true
		cutoverCalled := false
		var stdout, stderr bytes.Buffer
		code := runMigrateCommandWithDeps(
			[]string{"--source", src, "--target", dst, "--switch"},
			&stdout, &stderr, strings.NewReader(""), false, proc,
			func() migrationCutoverDeps {
				cutoverCalled = true
				return defaultMigrationCutoverDeps()
			},
		)
		if code == 0 {
			t.Fatalf("expected non-zero exit when lark-cli preflight fails, got 0; stdout=%s stderr=%s", stdout.String(), stderr.String())
		}
		if cutoverCalled {
			t.Fatal("cutover must NEVER run (official daemon must not be stopped) when lark-cli preflight fails")
		}
		if _, err := os.Stat(dst); !os.IsNotExist(err) {
			t.Fatalf("target directory %s must not be created when preflight fails (err=%v)", dst, err)
		}
		if strings.Contains(stdout.String(), "Production cutover complete") {
			t.Fatalf("must not print cutover complete on preflight failure: %s", stdout.String())
		}
	})

	t.Run("dry_run_stays_read_only_when_lark_cli_missing", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		src := filepath.Join(home, ".cc-connect")
		dst := filepath.Join(home, "dry-next")
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "config.toml"), []byte(sourceTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		proc := newReadyFakeLarkCLI()
		proc.missing = true
		var stdout, stderr bytes.Buffer
		code := runMigrateCommandWithDeps(
			[]string{"--source", src, "--target", dst, "--dry-run"},
			&stdout, &stderr, strings.NewReader(""), false, proc, nil,
		)
		if code != 0 {
			t.Fatalf("dry-run code = %d, stderr=%s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "dry-run made no lark-cli changes") {
			t.Fatalf("missing dry-run tool status: %s", stdout.String())
		}
		if _, err := os.Stat(dst); !os.IsNotExist(err) {
			t.Fatalf("dry-run wrote target %s", dst)
		}
		for _, call := range proc.calls {
			if call.name == proc.npmPath || call.name == "npm" {
				t.Fatalf("dry-run ran npm: %v", proc.calls)
			}
		}
	})

	t.Run("custom_target_saves_profile_to_target_config_not_global_config", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		src := filepath.Join(home, ".cc-connect")
		dst := filepath.Join(home, "custom-target")
		decoy := filepath.Join(home, "decoy-config.toml")
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "config.toml"), []byte(sourceTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(decoy, []byte(sourceTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		prevCfg := config.ConfigPath
		config.ConfigPath = decoy
		t.Cleanup(func() { config.ConfigPath = prevCfg })

		proc := newReadyFakeLarkCLI()
		var stdout, stderr bytes.Buffer
		code := runMigrateCommandWithDeps(
			[]string{"--source", src, "--target", dst},
			&stdout, &stderr, strings.NewReader(""), false, proc, nil,
		)
		if code != 0 {
			t.Fatalf("migrate code = %d, stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		dstBytes, err := os.ReadFile(filepath.Join(dst, "config.toml"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(dstBytes), `lark_cli_profile = "cc-connect-next-alpha"`) {
			t.Fatalf("custom target config missing bound lark_cli_profile:\n%s", string(dstBytes))
		}
		decoyBytes, err := os.ReadFile(decoy)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(decoyBytes), "lark_cli_profile") {
			t.Fatalf("migrate mutated unrelated package-global ConfigPath:\n%s", string(decoyBytes))
		}
	})

	t.Run("post_save_profile_bind_failure_returns_nonzero_and_does_not_tell_user_to_redo_migration", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		src := filepath.Join(home, ".cc-connect")
		dst := filepath.Join(home, "bind-fail-target")
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "config.toml"), []byte(sourceTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		proc := newReadyFakeLarkCLI()
		proc.whoamiErrByProfile = map[string]string{
			"cc-connect-next-alpha": "token verify failed",
		}

		var stdout, stderr bytes.Buffer
		code := runMigrateCommandWithDeps(
			[]string{"--source", src, "--target", dst},
			&stdout, &stderr, strings.NewReader(""), false, proc, nil,
		)
		if code == 0 {
			t.Fatalf("expected non-zero exit when post-save lark-cli binding fails, got 0")
		}
		if _, err := os.Stat(filepath.Join(dst, "config.toml")); err != nil {
			t.Fatalf("migrated config should remain saved: %v", err)
		}
		errOut := stderr.String()
		if !strings.Contains(errOut, "do not re-run migration") || !strings.Contains(errOut, "--config "+filepath.Join(dst, "config.toml")) {
			t.Fatalf("expected clear non-destructive repair hint in stderr, got: %q", errOut)
		}
	})
}

func TestVerifyWebSetupLarkCLI_ReadOnlyReverifyLifecycle(t *testing.T) {
	cfgPath := writeMultiBotConfig(t)
	origBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	fpA := core.BindingFingerprint("cli_botA")

	t.Run("unready_sanitizes_stderr_and_never_mutates_config_or_runs_install", func(t *testing.T) {
		proc := newReadyFakeLarkCLI()
		proc.skillsListStderr = "RAW_WEB_VERIFY_STDERR /Users/private-owner/.nvm/secret"
		res, err := verifyWebSetupLarkCLI(t.Context(), cfgPath, core.FeishuSetupVerifyToolsRequest{
			ProjectName:        "multi",
			PlatformType:       "feishu",
			BindingFingerprint: fpA,
		}, proc)
		if err != nil {
			t.Fatalf("verifyWebSetupLarkCLI error: %v", err)
		}
		if !res.BindingMatched || res.LarkCLIReady {
			t.Fatalf("res = %+v, want binding_matched=true lark_cli_ready=false", res)
		}
		for _, forbidden := range []string{"RAW_WEB_VERIFY_STDERR", "/Users/private-owner"} {
			if strings.Contains(res.LarkCLIReason, forbidden) || strings.Contains(res.LarkCLIRemediation, forbidden) {
				t.Fatalf("verifyWebSetupLarkCLI leaked %q: %+v", forbidden, res)
			}
		}
		if !strings.Contains(res.LarkCLIRemediation, "--project multi --platform-index 1") {
			t.Fatalf("slot #1 remediation missing --platform-index 1: %q", res.LarkCLIRemediation)
		}
		for _, call := range proc.calls {
			if call.name == proc.npmPath || (len(call.args) >= 2 && call.args[0] == "profile" && call.args[1] != "list") {
				t.Fatalf("read-only verify must not install or mutate profiles: %+v", call)
			}
		}
		afterBytes, _ := os.ReadFile(cfgPath)
		if string(afterBytes) != string(origBytes) {
			t.Fatal("read-only verify mutated config.toml")
		}
	})

	t.Run("repaired_cli_and_bound_profile_passes_read_only_recheck", func(t *testing.T) {
		proc := newReadyFakeLarkCLI(
			larkCLIProfile{Name: "prof-a", AppID: "cli_botA"},
			larkCLIProfile{Name: "prof-b", AppID: "cli_botB"},
		)
		res, err := verifyWebSetupLarkCLI(t.Context(), cfgPath, core.FeishuSetupVerifyToolsRequest{
			ProjectName:        "multi",
			PlatformType:       "feishu",
			BindingFingerprint: fpA,
		}, proc)
		if err != nil {
			t.Fatalf("verifyWebSetupLarkCLI error: %v", err)
		}
		if !res.BindingMatched || !res.LarkCLIReady || res.LarkCLIStatus != string(larkcli.StatusReady) {
			t.Fatalf("res = %+v, want binding_matched=true lark_cli_ready=true", res)
		}
		for _, call := range proc.calls {
			if call.name == proc.npmPath || (len(call.args) >= 2 && call.args[0] == "profile" && call.args[1] != "list") {
				t.Fatalf("read-only verify must not install or mutate profiles: %+v", call)
			}
		}
	})

	t.Run("binding_fingerprint_mismatch_returns_binding_mismatch", func(t *testing.T) {
		proc := newReadyFakeLarkCLI(larkCLIProfile{Name: "prof-a", AppID: "cli_botA"})
		res, err := verifyWebSetupLarkCLI(t.Context(), cfgPath, core.FeishuSetupVerifyToolsRequest{
			ProjectName:        "multi",
			PlatformType:       "feishu",
			BindingFingerprint: core.BindingFingerprint("cli_changed_bot"),
		}, proc)
		if err != nil {
			t.Fatalf("verifyWebSetupLarkCLI error: %v", err)
		}
		if res.BindingMatched || res.LarkCLIReady || res.LarkCLIStatus != "binding_mismatch" {
			t.Fatalf("res = %+v, want binding_mismatch", res)
		}
		if len(proc.calls) != 0 {
			t.Fatalf("binding mismatch should return immediately without invoking CLI, calls=%+v", proc.calls)
		}
	})
}

func TestLarkCLIUpdatePreflight_SanitizesSensitiveStderrForChatUpgradeCard(t *testing.T) {
	proc := newReadyFakeLarkCLI()
	proc.skillsListStderr = "SENSITIVE_UPGRADE_STDERR /Users/private-owner/.nvm/secret_token"

	preflight := larkCLIUpdatePreflight(proc)
	err := preflight(t.Context())
	if err == nil {
		t.Fatal("expected preflight failure when skills list fails")
	}
	msg := err.Error()
	for _, forbidden := range []string{"SENSITIVE_UPGRADE_STDERR", "/Users/private-owner", "secret_token"} {
		if strings.Contains(msg, forbidden) {
			t.Fatalf("larkCLIUpdatePreflight leaked sensitive stderr %q into error: %q", forbidden, msg)
		}
	}
	if !strings.Contains(msg, "cc-connect-next lark-cli doctor") || !strings.Contains(msg, "npm install -g @larksuite/cli@latest") {
		t.Fatalf("expected actionable remediation in preflight error, got: %q", msg)
	}
}
