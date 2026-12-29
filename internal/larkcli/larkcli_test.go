package larkcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type fakeCall struct {
	name  string
	args  []string
	stdin string
}

type fakeResult struct {
	stdout string
	stderr string
	err    error
}

type fakeProcess struct {
	lookups map[string][]struct {
		path string
		err  error
	}
	results []fakeResult
	calls   []fakeCall
}

func (f *fakeProcess) addLookup(name, path string, err error) {
	if f.lookups == nil {
		f.lookups = make(map[string][]struct {
			path string
			err  error
		})
	}
	f.lookups[name] = append(f.lookups[name], struct {
		path string
		err  error
	}{path: path, err: err})
}

func (f *fakeProcess) LookPath(name string) (string, error) {
	queue := f.lookups[name]
	if len(queue) == 0 {
		return "", errors.New("not found: " + name)
	}
	item := queue[0]
	f.lookups[name] = queue[1:]
	return item.path, item.err
}

func (f *fakeProcess) Run(_ context.Context, name string, args []string, stdin string, _ ...string) (string, string, error) {
	f.calls = append(f.calls, fakeCall{name: name, args: slices.Clone(args), stdin: stdin})
	if len(f.results) == 0 {
		return "", "", errors.New("unexpected command: " + name + " " + strings.Join(args, " "))
	}
	res := f.results[0]
	f.results = f.results[1:]
	return res.stdout, res.stderr, res.err
}

func TestProbe_ReadyWithAnyVersionAndDynamicSkillSample(t *testing.T) {
	proc := &fakeProcess{
		results: []fakeResult{
			{stdout: "lark-cli version 1.2.3\n"},
			{stdout: `{"ok":true,"skills":[{"name":"lark-custom-skill","description":"demo"}]}`},
			{stdout: `{"skill":"lark-custom-skill","path":"SKILL.md","content":"# Custom Skill"}`},
		},
	}
	proc.addLookup("lark-cli", "/opt/node/bin/lark-cli", nil)

	res := Probe(t.Context(), proc)
	if res.Status != StatusReady || !res.SkillsSupported || res.Version != "1.2.3" || res.SkillCount != 1 || res.BinDir != "/opt/node/bin" {
		t.Fatalf("Probe() = %+v", res)
	}
	if len(proc.calls) != 3 {
		t.Fatalf("calls = %#v", proc.calls)
	}
	// Must dynamically probe the skill name returned by skills list, never hardcoding lark-doc.
	if !slices.Equal(proc.calls[2].args, []string{"skills", "read", "lark-custom-skill", "--json"}) {
		t.Fatalf("skills read call = %#v", proc.calls[2])
	}
}

func TestProbe_OutdatedLackingBuiltInSkills(t *testing.T) {
	proc := &fakeProcess{
		results: []fakeResult{
			{stdout: "lark-cli version 0.9.1\n"},
			{stderr: `Error: unknown command "skills" for "lark-cli"`, err: errors.New("exit status 1")},
		},
	}
	proc.addLookup("lark-cli", "/usr/local/bin/lark-cli", nil)

	res := Probe(t.Context(), proc)
	if res.Status != StatusOutdated || res.SkillsSupported || res.Version != "0.9.1" {
		t.Fatalf("Probe() = %+v, want StatusOutdated", res)
	}
	if !strings.Contains(res.Remediation, "@larksuite/cli") {
		t.Fatalf("Remediation = %q, want upgrade command", res.Remediation)
	}
}

func TestProbe_SkillsReadFailure(t *testing.T) {
	proc := &fakeProcess{
		results: []fakeResult{
			{stdout: "lark-cli version 1.0.89\n"},
			{stdout: `{"ok":true,"skills":[{"name":"lark-doc"}]}`},
			{stderr: "embedded asset unreadable", err: errors.New("exit status 1")},
		},
	}
	proc.addLookup("lark-cli", "/usr/local/bin/lark-cli", nil)

	res := Probe(t.Context(), proc)
	if res.Status != StatusOutdated || res.SkillsSupported {
		t.Fatalf("Probe() = %+v, want non-ready on skills read failure", res)
	}
}

func TestProbe_Timeout(t *testing.T) {
	proc := &fakeProcess{
		results: []fakeResult{
			{err: context.DeadlineExceeded},
		},
	}
	proc.addLookup("lark-cli", "/usr/local/bin/lark-cli", nil)

	res := Probe(t.Context(), proc)
	if res.Status != StatusTimeout {
		t.Fatalf("Probe() = %+v, want StatusTimeout", res)
	}
}

func TestInstallOrUpgrade_UsesOfficialNPMOnlyNeverGlobalSkills(t *testing.T) {
	proc := &fakeProcess{
		results: []fakeResult{
			{stdout: "added 1 package\n"},
			{stdout: "lark-cli version 1.0.101\n"},
			{stdout: `{"ok":true,"skills":[{"name":"lark-im"}]}`},
			{stdout: `{"skill":"lark-im","path":"SKILL.md","content":"# IM"}`},
		},
	}
	proc.addLookup("npm", "/opt/node/bin/npm", nil)
	proc.addLookup("lark-cli", "/opt/node/bin/lark-cli", nil)

	res, err := InstallOrUpgrade(t.Context(), proc, "sec_must_not_leak")
	if err != nil {
		t.Fatalf("InstallOrUpgrade() error = %v", err)
	}
	if res.Status != StatusReady || !res.SkillsSupported {
		t.Fatalf("res = %+v", res)
	}
	if len(proc.calls) == 0 || proc.calls[0].name != "/opt/node/bin/npm" || !slices.Equal(proc.calls[0].args, []string{"install", "-g", "--no-audit", "--no-fund", "@larksuite/cli@latest"}) {
		t.Fatalf("install call = %#v", proc.calls[0])
	}
	for _, c := range proc.calls {
		if strings.Contains(strings.Join(c.args, " "), "skills add") || c.name == "npx" {
			t.Fatalf("must never invoke global skills installer: %#v", c)
		}
	}
}

func TestInstallOrUpgrade_ClassifiesPermissionAndOfflineErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stderr string
		want   string
	}{
		{"eacces", "npm ERR! code EACCES permission denied", "permission denied"},
		{"offline", "npm ERR! code ENOTFOUND registry.npmjs.org", "network unavailable"},
		{"timeout", "npm ERR! code ETIMEDOUT", "timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proc := &fakeProcess{
				results: []fakeResult{{stderr: tc.stderr, err: errors.New("exit status 1")}},
			}
			proc.addLookup("npm", "/usr/bin/npm", nil)
			_, err := InstallOrUpgrade(t.Context(), proc)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestResolveVerifiedProfile_FailClosedOnUnboundAmbiguousAndMismatch(t *testing.T) {
	t.Run("unbound", func(t *testing.T) {
		proc := &fakeProcess{
			results: []fakeResult{{stdout: `[{"name":"personal","appId":"cli_personal","active":true}]`}},
		}
		res := ResolveVerifiedProfile(t.Context(), proc, "lark-cli", "alpha", 1, 1, "cli_botA", "")
		if res.Status != ProfileUnbound || res.ProfileName != "" {
			t.Fatalf("res = %+v, want ProfileUnbound", res)
		}
	})

	t.Run("ambiguous", func(t *testing.T) {
		proc := &fakeProcess{
			results: []fakeResult{{stdout: `[{"name":"bot-a-1","appId":"cli_botA"},{"name":"bot-a-2","appId":"cli_botA"}]`}},
		}
		res := ResolveVerifiedProfile(t.Context(), proc, "lark-cli", "alpha", 1, 1, "cli_botA", "")
		if res.Status != ProfileAmbiguous || res.ProfileName != "" {
			t.Fatalf("res = %+v, want ProfileAmbiguous", res)
		}
	})

	t.Run("configured mismatch wrong app or personal identity", func(t *testing.T) {
		for _, whoami := range []string{
			`{"profile":"bot-a","appId":"cli_other","identity":"bot","available":true}`,
			`{"profile":"bot-a","appId":"cli_botA","identity":"user","available":true}`,
			`{"profile":"bot-a","appId":"cli_botA","identity":"bot","available":false}`,
		} {
			proc := &fakeProcess{results: []fakeResult{{stdout: whoami}}}
			res := ResolveVerifiedProfile(t.Context(), proc, "lark-cli", "alpha", 1, 1, "cli_botA", "bot-a")
			if res.Status != ProfileMismatch {
				t.Fatalf("whoami=%s -> res=%+v, want ProfileMismatch", whoami, res)
			}
		}
	})

	t.Run("unique auto match verified", func(t *testing.T) {
		proc := &fakeProcess{
			results: []fakeResult{
				{stdout: `[{"name":"personal","appId":"cli_personal","active":true},{"name":"codex-on-lark-alpha","appId":"cli_botA"}]`},
				{stdout: `{"profile":"codex-on-lark-alpha","appId":"cli_botA","identity":"bot","available":true}`},
			},
		}
		res := ResolveVerifiedProfile(t.Context(), proc, "lark-cli", "alpha", 1, 1, "cli_botA", "")
		if res.Status != ProfileReady || res.ProfileName != "codex-on-lark-alpha" {
			t.Fatalf("res = %+v, want ProfileReady", res)
		}
	})
}

func TestRepairSetupCommand_MultiBotSlotOneIncludesPlatformIndex(t *testing.T) {
	if got := RepairSetupCommand("alpha", 1, 1); got != "codex-on-lark lark-cli setup --project alpha" {
		t.Fatalf("single-bot slot 1 = %q", got)
	}
	if got := RepairSetupCommand("alpha", 1, 2); got != "codex-on-lark lark-cli setup --project alpha --platform-index 1" {
		t.Fatalf("multi-bot slot 1 = %q", got)
	}
	if got := RepairSetupCommand("alpha", 2, 2); got != "codex-on-lark lark-cli setup --project alpha --platform-index 2" {
		t.Fatalf("multi-bot slot 2 = %q", got)
	}
}

type deadlineCheckingProcess struct {
	sawDeadlines []bool
	results      []fakeResult
	idx          int
}

func (p *deadlineCheckingProcess) LookPath(name string) (string, error) {
	return "/usr/local/bin/" + name, nil
}

func (p *deadlineCheckingProcess) Run(ctx context.Context, _ string, _ []string, _ string, _ ...string) (string, string, error) {
	_, ok := ctx.Deadline()
	p.sawDeadlines = append(p.sawDeadlines, ok)
	if p.idx >= len(p.results) {
		return "", "", errors.New("unexpected call")
	}
	r := p.results[p.idx]
	p.idx++
	return r.stdout, r.stderr, r.err
}

func TestProfileOperations_EnforceDefaultTimeoutWhenCallerPassesBackgroundContext(t *testing.T) {
	proc := &deadlineCheckingProcess{
		results: []fakeResult{
			{stdout: `[{"name":"p1","appId":"cli_a"}]`},
			{stdout: `{"profile":"p1","appId":"cli_a","identity":"bot","available":true}`},
			{stdout: `{"profile":"p1","appId":"cli_a","identity":"bot","available":true}`},
		},
	}
	if _, err := ListProfiles(context.Background(), proc, "lark-cli"); err != nil {
		t.Fatalf("ListProfiles: %v", err)
	}
	if err := VerifyBotProfile(context.Background(), proc, "lark-cli", "p1", "cli_a"); err != nil {
		t.Fatalf("VerifyBotProfile: %v", err)
	}
	if res := ResolveVerifiedProfile(context.Background(), proc, "lark-cli", "alpha", 1, 2, "cli_a", "p1"); res.Status != ProfileReady {
		t.Fatalf("ResolveVerifiedProfile = %+v", res)
	}
	if len(proc.sawDeadlines) != 3 {
		t.Fatalf("sawDeadlines len = %d, want 3", len(proc.sawDeadlines))
	}
	for i, had := range proc.sawDeadlines {
		if !had {
			t.Fatalf("call %d did not have a bounded context deadline", i)
		}
	}
}

func TestSafeReasons_NeverLeakRawStderrOrHostPaths(t *testing.T) {
	proc := &fakeProcess{
		results: []fakeResult{
			{stdout: "lark-cli version 1.0.89\n"},
			{stderr: "RAW_STDERR_SECRET /Users/alice/.nvm/secret/path", err: errors.New("exit 1")},
		},
	}
	probe := Probe(t.Context(), proc)
	if strings.Contains(probe.SafeReason(), "RAW_STDERR_SECRET") || strings.Contains(probe.SafeReason(), "/Users/alice") {
		t.Fatalf("Probe.SafeReason leaked stderr/path: %q", probe.SafeReason())
	}
	if strings.Contains(probe.SafeReasonZH(), "RAW_STDERR_SECRET") || strings.Contains(probe.SafeReasonZH(), "/Users/alice") {
		t.Fatalf("Probe.SafeReasonZH leaked stderr/path: %q", probe.SafeReasonZH())
	}

	profProc := &fakeProcess{
		results: []fakeResult{
			{stderr: "WHOAMI_RAW_STDERR /private/key/path", err: errors.New("exit 3")},
		},
	}
	res := ResolveVerifiedProfile(t.Context(), profProc, "/Users/alice/bin/lark-cli", "alpha", 1, 2, "cli_a", "prof-a")
	if strings.Contains(res.SafeReason(), "WHOAMI_RAW_STDERR") || strings.Contains(res.SafeReason(), "/private/key/path") {
		t.Fatalf("ProfileResolution.SafeReason leaked stderr/path: %q", res.SafeReason())
	}
	if !strings.Contains(res.Remediation, "--platform-index 1") {
		t.Fatalf("multi-bot slot 1 remediation missing --platform-index 1: %q", res.Remediation)
	}
}

func TestRealProcessLookPath_FindsFallbackDirWhenNotOnPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix executable permissions test")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "lark-cli")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'lark-cli version 1.0.99'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir()) // empty PATH without lark-cli

	proc := RealProcess{LookupDirs: []string{dir}}
	found, err := proc.LookPath("lark-cli")
	if err != nil || found != bin {
		t.Fatalf("LookPath() = %q, %v; want %q", found, err, bin)
	}
}

func TestAppendPathDir_DeduplicatesAndPreservesOrder(t *testing.T) {
	sep := string(filepath.ListSeparator)
	base := "/usr/bin" + sep + "/bin"
	got := AppendPathDir(base, "/opt/node/bin")
	if got != "/opt/node/bin"+sep+base {
		t.Fatalf("got = %q", got)
	}
	if again := AppendPathDir(got, "/opt/node/bin"); again != got {
		t.Fatalf("duplicate added: %q", again)
	}
}

func TestRenamedCLIReusesExistingBotProfileByAppID(t *testing.T) {
	old := []Profile{{Name: "cc-connect-next-demo", AppID: "cli_one"}}
	target := Target{ProjectName: "demo", AppID: "cli_one"}
	if name, reused := ChooseProfileName(old, target, ""); name != "cc-connect-next-demo" || !reused {
		t.Fatalf("existing bot lost its profile: %s %v", name, reused)
	}
	target.AppID = "cli_two"
	if name, reused := ChooseProfileName(old, target, ""); name != "codex-on-lark-demo" || reused {
		t.Fatalf("new bot should have its own profile: %s %v", name, reused)
	}
}
