package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/timmyagentic/cc-connect-next/internal/larkcli"
)

type fakeLarkCLICall struct {
	name  string
	args  []string
	stdin string
}

type fakeLarkCLIResult struct {
	stdout string
	stderr string
	err    error
}

type fakeLarkCLIProcess struct {
	lookPaths []string
	lookErrs  []error
	results   []fakeLarkCLIResult
	calls     []fakeLarkCLICall
}

func (f *fakeLarkCLIProcess) LookPath(string) (string, error) {
	if len(f.lookPaths) == 0 {
		return "", errors.New("unexpected LookPath")
	}
	path, err := f.lookPaths[0], f.lookErrs[0]
	f.lookPaths, f.lookErrs = f.lookPaths[1:], f.lookErrs[1:]
	return path, err
}

func (f *fakeLarkCLIProcess) Run(_ context.Context, name string, args []string, stdin string, _ ...string) (string, string, error) {
	f.calls = append(f.calls, fakeLarkCLICall{name: name, args: slices.Clone(args), stdin: stdin})
	if len(f.results) == 0 {
		return "", "", errors.New("unexpected command: " + name + " " + strings.Join(args, " "))
	}
	result := f.results[0]
	f.results = f.results[1:]
	return result.stdout, result.stderr, result.err
}

// statefulFakeLarkCLI simulates a real official lark-cli installation in memory
// (version, built-in skills list/read, profile list/add/use, whoami --as bot)
// without touching the host machine.
type statefulFakeLarkCLI struct {
	mu                 sync.Mutex
	binPath            string
	npmPath            string
	missing            bool
	outdated           bool
	version            string
	skills             []string
	skillsListStderr   string
	skillsReadErr      error
	installErr         error
	installStderr      string
	whoamiErr          error
	whoamiErrByProfile map[string]string
	whoamiIdentity     string // default "bot"
	whoamiAvailable    *bool  // default true
	profiles           []larkCLIProfile
	calls              []fakeLarkCLICall
}

func newReadyFakeLarkCLI(initial ...larkCLIProfile) *statefulFakeLarkCLI {
	profiles := make([]larkCLIProfile, 0, len(initial))
	profiles = append(profiles, initial...)
	return &statefulFakeLarkCLI{
		binPath:  "/opt/fake/bin/lark-cli",
		npmPath:  "/opt/fake/bin/npm",
		version:  "1.0.89",
		skills:   []string{"lark-doc", "lark-im", "lark-drive"},
		profiles: profiles,
	}
}

func (s *statefulFakeLarkCLI) LookPath(name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name == "npm" {
		if s.npmPath == "" {
			return "", errors.New("npm not found")
		}
		return s.npmPath, nil
	}
	if name == "lark-cli" {
		if s.missing {
			return "", errors.New("lark-cli not found")
		}
		return s.binPath, nil
	}
	return "", errors.New("not found: " + name)
}

func (s *statefulFakeLarkCLI) Run(_ context.Context, name string, args []string, stdin string, _ ...string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, fakeLarkCLICall{name: name, args: slices.Clone(args), stdin: stdin})

	if name == s.npmPath || name == "npm" {
		if s.installErr != nil {
			return "", s.installStderr, s.installErr
		}
		s.missing = false
		s.outdated = false
		if s.version == "" || strings.HasPrefix(s.version, "0.") {
			s.version = "1.0.101"
		}
		return "added 1 package\n", "", nil
	}

	if len(args) == 1 && args[0] == "--version" {
		return "lark-cli version " + s.version + "\n", "", nil
	}
	if len(args) >= 2 && args[0] == "skills" && args[1] == "list" {
		if s.skillsListStderr != "" {
			return "", s.skillsListStderr, errors.New("exit status 1")
		}
		if s.outdated {
			return "", `Error: unknown command "skills" for "lark-cli"`, errors.New("exit status 1")
		}
		type item struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		items := make([]item, 0, len(s.skills))
		for _, sk := range s.skills {
			items = append(items, item{Name: sk, Description: "official " + sk})
		}
		raw, _ := json.Marshal(map[string]any{"ok": true, "skills": items})
		return string(raw), "", nil
	}
	if len(args) >= 3 && args[0] == "skills" && args[1] == "read" {
		if s.outdated {
			return "", `Error: unknown command "skills"`, errors.New("exit status 1")
		}
		if s.skillsReadErr != nil {
			return "", s.skillsReadErr.Error(), s.skillsReadErr
		}
		raw, _ := json.Marshal(map[string]any{"skill": args[2], "path": "SKILL.md", "content": "# " + args[2]})
		return string(raw), "", nil
	}
	if len(args) >= 2 && args[0] == "profile" && args[1] == "list" {
		raw, _ := json.Marshal(s.profiles)
		return string(raw), "", nil
	}
	if len(args) >= 2 && args[0] == "profile" && args[1] == "add" {
		var prof larkCLIProfile
		use := false
		for i := 2; i < len(args); i++ {
			switch args[i] {
			case "--name":
				i++
				prof.Name = args[i]
			case "--app-id":
				i++
				prof.AppID = args[i]
			case "--brand":
				i++
				prof.Brand = args[i]
			case "--use":
				use = true
			}
		}
		if use {
			for i := range s.profiles {
				s.profiles[i].Active = false
				s.profiles[i].Effective = false
			}
			prof.Active = true
			prof.Effective = true
		}
		s.profiles = append(s.profiles, prof)
		return "", "", nil
	}
	if len(args) == 3 && args[0] == "profile" && args[1] == "use" {
		for i := range s.profiles {
			active := s.profiles[i].Name == args[2]
			s.profiles[i].Active = active
			s.profiles[i].Effective = active
		}
		return "", "", nil
	}
	if len(args) >= 5 && args[0] == "--profile" && args[2] == "config" && args[3] == "default-as" {
		return "", "", nil
	}
	if len(args) >= 5 && args[0] == "--profile" && args[2] == "whoami" && args[3] == "--as" && args[4] == "bot" {
		if s.whoamiErr != nil {
			return "", s.whoamiErr.Error(), s.whoamiErr
		}
		profName := args[1]
		if msg, ok := s.whoamiErrByProfile[profName]; ok {
			return "", msg, errors.New("exit status 3")
		}
		for _, p := range s.profiles {
			if p.Name == profName {
				identity := s.whoamiIdentity
				if identity == "" {
					identity = "bot"
				}
				avail := true
				if s.whoamiAvailable != nil {
					avail = *s.whoamiAvailable
				}
				raw, _ := json.Marshal(larkCLIWhoAmI{
					Profile:     p.Name,
					AppID:       p.AppID,
					Identity:    identity,
					Available:   avail,
					TokenStatus: "ready",
				})
				return string(raw), "", nil
			}
		}
		return "", "profile not found", errors.New("exit status 3")
	}
	return "", "unexpected args: " + strings.Join(args, " "), errors.New("unexpected command")
}

func probeOKResults() []fakeLarkCLIResult {
	return []fakeLarkCLIResult{
		{stdout: "lark-cli version 1.0.89\n"},
		{stdout: `{"ok":true,"skills":[{"name":"lark-doc","description":"docs"}]}`},
		{stdout: `{"skill":"lark-doc","path":"SKILL.md","content":"# docs"}`},
	}
}

func TestFilterLarkCLIChildEnvRemovesSecretBearingValues(t *testing.T) {
	const secret = "secret-value"
	got := larkcli.FilterChildEnv([]string{
		"PATH=/usr/bin:/bin",
		"HOME=/Users/demo",
		"FEISHU_APP_SECRET=" + secret,
		"CUSTOM_URL=https://example.test/?token=" + secret,
		"HTTPS_PROXY=http://127.0.0.1:7890",
	}, secret)
	joined := strings.Join(got, "\n")
	if strings.Contains(joined, secret) || strings.Contains(joined, "FEISHU_APP_SECRET") || strings.Contains(joined, "CUSTOM_URL") {
		t.Fatalf("secret-bearing environment survived: %q", joined)
	}
	for _, expected := range []string{"PATH=/usr/bin:/bin", "HOME=/Users/demo", "HTTPS_PROXY=http://127.0.0.1:7890"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("safe environment entry %q was removed: %q", expected, joined)
		}
	}
}

func TestVerifyLarkCLIBotIdentityAcceptsSuccessEnvelope(t *testing.T) {
	err := larkcli.VerifyWhoAmIJSON(
		`{"ok":true,"identity":"bot","data":{"profile":"next","appId":"cli_next","identity":"bot","available":true,"tokenStatus":"ready"}}`,
		"next",
		"cli_next",
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestResolveLarkCLITargetRequiresProjectForDifferentBots(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	writeMigrationFixture(t, configPath, `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_alpha"
app_secret = "secret-alpha"

[[projects]]
name = "beta"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "lark"
[projects.platforms.options]
app_id = "cli_beta"
app_secret = "secret-beta"
`)

	_, err := resolveLarkCLITarget(configPath, "", 0)
	if err == nil || !strings.Contains(err.Error(), "--project") {
		t.Fatalf("resolveLarkCLITarget() error = %v, want explicit project guidance", err)
	}
	_, err = resolveLarkCLITarget(configPath, "", 1)
	if err == nil || !strings.Contains(err.Error(), "--project") {
		t.Fatalf("platform index bypassed project ambiguity: %v", err)
	}

	target, err := resolveLarkCLITarget(configPath, "beta", 0)
	if err != nil {
		t.Fatal(err)
	}
	if target.ProjectName != "beta" || target.PlatformType != "lark" || target.AppID != "cli_beta" || target.AppSecret != "secret-beta" {
		t.Fatalf("target = %+v", target)
	}
}

func TestSetupLarkCLICompanionCreatesBotProfileWithoutSecretInArgs(t *testing.T) {
	const secret = "super-secret-that-must-stay-on-stdin"
	process := newReadyFakeLarkCLI(larkCLIProfile{
		Name: "personal", AppID: "cli_personal", Brand: "feishu", Active: true, Effective: true,
	})

	result, err := setupLarkCLICompanion(context.Background(), larkCLITarget{
		ProjectName: "alpha", PlatformType: "feishu", AppID: "cli_alpha", AppSecret: secret,
	}, larkCLISetupOptions{InstallIfMissing: true, PreserveDefaults: true}, process)
	if err != nil {
		t.Fatal(err)
	}
	if result.ProfileName != "cc-connect-next-alpha" || result.PreviousProfile != "personal" || result.Reused {
		t.Fatalf("result = %+v", result)
	}
	for _, call := range process.calls {
		if strings.Contains(strings.Join(call.args, " "), secret) || strings.Contains(call.name, secret) {
			t.Fatalf("secret leaked into argv: %#v", call)
		}
		if slices.Contains(call.args, "--use") || slices.Contains(call.args, "use") {
			t.Fatalf("PreserveDefaults must not switch global default: %#v", call)
		}
	}
	if !process.profiles[0].Active || process.profiles[0].Name != "personal" {
		t.Fatalf("personal default profile was disturbed: %+v", process.profiles)
	}
}

func TestSetupLarkCLICompanionReusesSameAppWithoutRewritingSecret(t *testing.T) {
	process := newReadyFakeLarkCLI(larkCLIProfile{
		Name: "shared-bot", AppID: "cli_alpha", Brand: "feishu", Active: true, Effective: true,
	})

	result, err := setupLarkCLICompanion(context.Background(), larkCLITarget{
		ProjectName: "alpha", PlatformType: "feishu", AppID: "cli_alpha", AppSecret: "must-not-be-used",
	}, larkCLISetupOptions{InstallIfMissing: true, PreserveDefaults: true}, process)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Reused || result.ProfileName != "shared-bot" {
		t.Fatalf("result = %+v", result)
	}
	for _, call := range process.calls {
		if call.stdin != "" || (slices.Contains(call.args, "profile") && slices.Contains(call.args, "add")) {
			t.Fatalf("existing profile was rewritten: %#v", call)
		}
	}
}

func TestSetupLarkCLICompanionDoesNotOverwriteSameNameForDifferentApp(t *testing.T) {
	process := newReadyFakeLarkCLI(larkCLIProfile{
		Name: "cc-connect-next-alpha", AppID: "cli_other", Active: true, Effective: true,
	})

	result, err := setupLarkCLICompanion(context.Background(), larkCLITarget{
		ProjectName: "alpha", PlatformType: "feishu", AppID: "cli_alpha", AppSecret: "secret",
	}, larkCLISetupOptions{InstallIfMissing: true, PreserveDefaults: true}, process)
	if err != nil {
		t.Fatal(err)
	}
	if result.ProfileName == "cc-connect-next-alpha" || !strings.HasPrefix(result.ProfileName, "cc-connect-next-alpha-") {
		t.Fatalf("collision was not isolated: %+v", result)
	}
}

func TestSetupLarkCLICompanionInstallsViaOfficialNPMOnlyWhenAllowed(t *testing.T) {
	process := newReadyFakeLarkCLI()
	process.missing = true

	result, err := setupLarkCLICompanion(context.Background(), larkCLITarget{
		ProjectName: "alpha", PlatformType: "feishu", AppID: "cli_alpha", AppSecret: "secret",
	}, larkCLISetupOptions{InstallIfMissing: true, PreserveDefaults: true}, process)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Installed {
		t.Fatalf("expected Installed=true, got %+v", result)
	}
	if len(process.calls) == 0 || process.calls[0].name != process.npmPath || !slices.Equal(process.calls[0].args, []string{"install", "-g", "--no-audit", "--no-fund", "@larksuite/cli@latest"}) {
		t.Fatalf("expected official npm CLI-only install, got %#v", process.calls[0])
	}
}

func TestSetupLarkCLICompanionUpgradesOutdatedCLILackingBuiltInSkills(t *testing.T) {
	process := newReadyFakeLarkCLI()
	process.outdated = true
	process.version = "0.8.0"

	result, err := setupLarkCLICompanion(context.Background(), larkCLITarget{
		ProjectName: "alpha", PlatformType: "feishu", AppID: "cli_alpha", AppSecret: "secret",
	}, larkCLISetupOptions{InstallIfMissing: true, UpgradeIfOutdated: true, PreserveDefaults: true}, process)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Upgraded || !result.Probe.SkillsSupported {
		t.Fatalf("expected upgraded binary with skills support, got %+v", result)
	}
}

func TestSetupLarkCLICompanionRedactsSecretFromCommandFailure(t *testing.T) {
	const secret = "redact-this-secret"
	results := append(probeOKResults(),
		fakeLarkCLIResult{stdout: `[]`},
		fakeLarkCLIResult{stderr: "rejected " + secret, err: errors.New("exit status 1")},
	)
	process := &fakeLarkCLIProcess{
		lookPaths: []string{"/usr/local/bin/lark-cli"},
		lookErrs:  []error{nil},
		results:   results,
	}

	_, err := setupLarkCLICompanion(context.Background(), larkCLITarget{
		ProjectName: "alpha", PlatformType: "feishu", AppID: "cli_alpha", AppSecret: secret,
	}, larkCLISetupOptions{InstallIfMissing: true, PreserveDefaults: true}, process)
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("error = %v, want redacted failure", err)
	}
}

func TestResolveLarkCLICompanionFlagsRejectsNoLarkCLIAndConflict(t *testing.T) {
	if _, _, err := resolveLarkCLICompanionFlags(true, true); err == nil {
		t.Fatal("conflicting --lark-cli/--no-lark-cli flags were accepted")
	}
	if _, _, err := resolveLarkCLICompanionFlags(false, true); err == nil || !strings.Contains(err.Error(), "required dependency") {
		t.Fatalf("--no-lark-cli must be rejected, got err=%v", err)
	}
}

func TestPrintUsageListsRequiredLarkCLICommands(t *testing.T) {
	out := captureStderr(t, printUsage)
	if !strings.Contains(out, "lark-cli") || !strings.Contains(out, "doctor") || !strings.Contains(out, "setup") {
		t.Fatalf("printUsage() output missing lark-cli setup/doctor:\n%s", out)
	}
}

func TestMigrateHelpListsLarkCLIFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runMigrateCommand([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("code = %d", code)
	}
	for _, flag := range []string{"--lark-cli", "--no-lark-cli", "--lark-cli-project", "--lark-cli-platform-index"} {
		if !strings.Contains(stderr.String(), flag) {
			t.Fatalf("migrate help missing %s:\n%s", flag, stderr.String())
		}
	}
}

func TestRunLarkCLICommandSetupAndDoctor(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	writeMigrationFixture(t, configPath, `[[projects]]
name = "alpha"
[projects.agent]
type = "codex"
[projects.agent.options]
work_dir = "`+filepath.ToSlash(root)+`"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_alpha"
app_secret = "secret-alpha"
`)
	process := newReadyFakeLarkCLI(larkCLIProfile{Name: "personal", AppID: "cli_personal", Active: true, Effective: true})

	var stdout, stderr bytes.Buffer
	if code := runLarkCLICommand([]string{"doctor", "--config", configPath}, &stdout, &stderr, process); code == 0 {
		t.Fatalf("doctor must fail before bot profile is bound; stdout=%q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := runLarkCLICommand([]string{"setup", "--config", configPath}, &stdout, &stderr, process); code != 0 {
		t.Fatalf("setup code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "未改动个人默认 profile") || !strings.Contains(stdout.String(), "不要用这个 profile") {
		t.Fatalf("stdout = %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := runLarkCLICommand([]string{"doctor", "--config", configPath}, &stdout, &stderr, process); code != 0 {
		t.Fatalf("doctor after setup failed: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "cc-connect-next-alpha") || !strings.Contains(stdout.String(), "built-in skills") {
		t.Fatalf("doctor stdout = %q", stdout.String())
	}
}

func TestRunLarkCLISetupHelpUsesUpdatedUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runLarkCLICommand([]string{"setup", "--help"}, &stdout, &stderr, nil); code != 0 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(stderr.String(), "Usage: cc-connect-next lark-cli <setup|doctor>") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestPrepareFirstLarkCLIRetriesOnlyProfileListAfterInstallBanner(t *testing.T) {
	results := append([]fakeLarkCLIResult{{stdout: "added\n"}}, probeOKResults()...)
	results = append(results,
		fakeLarkCLIResult{stdout: "lark-cli v1.0.102 installed successfully\n[]\n"},
		fakeLarkCLIResult{stdout: `[{"name":"personal","appId":"cli_personal","active":true}]`},
		fakeLarkCLIResult{},
		fakeLarkCLIResult{stdout: `{"profile":"cc-connect-next-alpha","appId":"cli_alpha","identity":"bot","available":true}`},
	)
	proc := &fakeLarkCLIProcess{
		lookPaths: []string{"", "/opt/bin/npm", "/opt/bin/lark-cli"},
		lookErrs:  []error{errors.New("missing"), nil, nil},
		results:   results,
	}
	target := larkCLITarget{ProjectName: "alpha", PlatformType: "lark", AppID: "cli_alpha", AppSecret: "fixture"}
	result, err := setupLarkCLICompanion(t.Context(), target, larkCLISetupOptions{InstallIfMissing: true, PreserveDefaults: true}, proc)
	if err != nil || !result.Installed || result.Reused || result.ProfileName != "cc-connect-next-alpha" {
		t.Fatalf("result = %+v err = %v", result, err)
	}
	if proc.calls[0].name != "/opt/bin/npm" || !slices.Contains(proc.calls[0].args, "@larksuite/cli@latest") {
		t.Fatalf("expected official npm install, got %#v", proc.calls[0])
	}
}

func TestPrepareFirstLarkCLIFailsClosedOnUnknownProfileOrUnavailableBot(t *testing.T) {
	for _, tail := range [][]fakeLarkCLIResult{
		{{err: errors.New("list failed")}},
		{{stdout: "invalid"}, {stdout: "still invalid"}},
		{{stdout: `{"ok":true,"data":{}}`}},
		{{stdout: `[{"name":"project","appId":"cli_alpha"}]`}, {stdout: `{"profile":"project","appId":"cli_alpha","identity":"bot","available":false}`}},
	} {
		results := append(probeOKResults(), tail...)
		proc := &fakeLarkCLIProcess{lookPaths: []string{"lark-cli"}, lookErrs: []error{nil}, results: results}
		target := larkCLITarget{ProjectName: "alpha", PlatformType: "feishu", AppID: "cli_alpha", AppSecret: "fixture"}
		result, err := setupLarkCLICompanion(t.Context(), target, larkCLISetupOptions{InstallIfMissing: true, PreserveDefaults: true}, proc)
		if err == nil || result.ProfileName != "" || len(proc.calls) != len(results) {
			t.Fatalf("unknown profile state or failed verification must fail closed: result=%+v err=%v", result, err)
		}
	}
}
