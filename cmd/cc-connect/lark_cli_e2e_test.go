package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/larkcli"
	"github.com/timmyagentic/codex-on-lark/internal/privacyguard"
)

type recordingE2EPlatform struct {
	name      string
	bindingID string
	mu        sync.Mutex
	sent      []string
	handler   core.MessageHandler
}

func (p *recordingE2EPlatform) Name() string             { return p.name }
func (p *recordingE2EPlatform) RuntimeBindingID() string { return p.bindingID }
func (p *recordingE2EPlatform) Start(h core.MessageHandler) error {
	p.mu.Lock()
	p.handler = h
	p.mu.Unlock()
	return nil
}
func (p *recordingE2EPlatform) Reply(_ context.Context, _ any, content string) error {
	p.mu.Lock()
	p.sent = append(p.sent, content)
	p.mu.Unlock()
	return nil
}
func (p *recordingE2EPlatform) Send(_ context.Context, _ any, content string) error {
	p.mu.Lock()
	p.sent = append(p.sent, content)
	p.mu.Unlock()
	return nil
}
func (p *recordingE2EPlatform) Stop() error { return nil }

// A queued turn can emit an acknowledgement before its backend runs.
// Only the mock agent's final answer orders the next bot's capture.
func (p *recordingE2EPlatform) completedTurns() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	completed := 0
	for _, reply := range p.sent {
		if strings.Contains(reply, "mock-ok") {
			completed++
		}
	}
	return completed
}

type codexCaptureRecord struct {
	Backend      string `json:"backend"`
	Profile      string `json:"profile"`
	NoUpdate     string `json:"no_update"`
	NoSkills     string `json:"no_skills"`
	CustomEnv    string `json:"custom_env"`
	LarkCLIFound string `json:"lark_cli_found"`
	WhoAmIExit   int    `json:"whoami_exit"`
	Prompt       string `json:"prompt"`
}

// writeMockLarkCLIBinary creates an isolated executable lark-cli script in dir
// (NOT on the default PATH) that mirrors the real official CLI's --version,
// skills list/read, profile list, and fail-closed whoami --as bot contract.
func writeMockLarkCLIBinary(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "lark-cli")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "lark-cli version 1.0.89"
  exit 0
fi
if [ "$1" = "skills" ] && [ "$2" = "list" ]; then
  echo '{"ok":true,"skills":[{"name":"lark-doc","description":"docs"},{"name":"lark-im","description":"im"}]}'
  exit 0
fi
if [ "$1" = "skills" ] && [ "$2" = "read" ]; then
  echo '{"skill":"'"$3"'","path":"SKILL.md","content":"# Official '"$3"' skill"}'
  exit 0
fi
if [ "$1" = "profile" ] && [ "$2" = "list" ]; then
  echo '[{"name":"personal","appId":"cli_personal","active":true},{"name":"prof-bot-a","appId":"cli_botA"},{"name":"prof-bot-b","appId":"cli_botB"}]'
  exit 0
fi
PROF="$LARKSUITE_CLI_PROFILE"
if [ "$1" = "--profile" ]; then
  PROF="$2"
  shift 2
fi
if [ "$1" = "whoami" ] && [ "$2" = "--as" ] && [ "$3" = "bot" ]; then
  case "$PROF" in
    prof-bot-a)
      echo '{"profile":"prof-bot-a","appId":"cli_botA","identity":"bot","available":true,"tokenStatus":"ready"}'
      exit 0
      ;;
    prof-bot-b)
      echo '{"profile":"prof-bot-b","appId":"cli_botB","identity":"bot","available":true,"tokenStatus":"ready"}'
      exit 0
      ;;
    *)
      echo '{"ok":false,"error":{"type":"config","subtype":"not_configured","message":"profile not found"}}'
      exit 3
      ;;
  esac
fi
echo "unexpected lark-cli args: $*" >&2
exit 2
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// writeMockCodexBinary creates a credential-free mock codex executable that
// supports both `codex exec --json` and `codex app-server` (stdio JSON-RPC),
// recording every turn's exact prompt and inherited process environment.
func writeMockCodexBinary(t *testing.T, dir, captureLog string) string {
	t.Helper()
	bin := filepath.Join(dir, "codex")
	script := `#!/usr/bin/env python3
import json, os, shutil, subprocess, sys

CAPTURE_LOG = ` + jsonStringLiteral(captureLog) + `

def record(backend, prompt):
    found = shutil.which("lark-cli") or ""
    whoami_exit = -1
    if found:
        r = subprocess.run([found, "whoami", "--as", "bot"], stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        whoami_exit = r.returncode
    rec = {
        "backend": backend,
        "profile": os.environ.get("LARKSUITE_CLI_PROFILE", ""),
        "no_update": os.environ.get("LARKSUITE_CLI_NO_UPDATE_NOTIFIER", ""),
        "no_skills": os.environ.get("LARKSUITE_CLI_NO_SKILLS_NOTIFIER", ""),
        "custom_env": os.environ.get("CUSTOM_USER_ENV", ""),
        "lark_cli_found": found,
        "whoami_exit": whoami_exit,
        "prompt": prompt,
    }
    with open(CAPTURE_LOG, "a", encoding="utf-8") as f:
        f.write(json.dumps(rec) + "\n")

args = sys.argv[1:]
if "--version" in args or "-V" in args:
    print("codex-cli 0.200.0")
    sys.exit(0)
if "app-server" in args:
    thread_id = "thr_mock_1"
    turn_seq = 0
    while True:
        raw = sys.stdin.readline()
        if not raw:
            break
        raw = raw.strip()
        if not raw:
            continue
        msg = json.loads(raw)
        req_id = msg.get("id")
        method = msg.get("method", "")
        params = msg.get("params") or {}
        if method == "initialize":
            resp = {"jsonrpc": "2.0", "id": req_id, "result": {"protocolVersion": "1"}}
        elif method == "thread/start":
            resp = {"jsonrpc": "2.0", "id": req_id, "result": {"cwd": os.getcwd(), "model": "mock-model", "thread": {"id": thread_id}}}
        elif method == "thread/resume":
            tid = params.get("threadId") or thread_id
            resp = {"jsonrpc": "2.0", "id": req_id, "result": {"cwd": os.getcwd(), "model": "mock-model", "thread": {"id": tid}}}
        elif method == "turn/start":
            turn_seq += 1
            turn_id = f"turn_{turn_seq}"
            parts = []
            for item in params.get("input") or []:
                if isinstance(item, dict) and item.get("type") == "text":
                    parts.append(item.get("text", ""))
            record("app_server", "\n".join(parts))
            sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": req_id, "result": {"turn": {"id": turn_id}}}) + "\n")
            sys.stdout.write(json.dumps({"jsonrpc": "2.0", "method": "turn/started", "params": {"threadId": thread_id, "turn": {"id": turn_id}}}) + "\n")
            sys.stdout.write(json.dumps({"jsonrpc": "2.0", "method": "item/completed", "params": {"threadId": thread_id, "turnId": turn_id, "item": {"type": "agentMessage", "text": "mock-ok"}}}) + "\n")
            sys.stdout.write(json.dumps({"jsonrpc": "2.0", "method": "turn/completed", "params": {"threadId": thread_id, "turn": {"id": turn_id, "status": "completed"}}}) + "\n")
            sys.stdout.flush()
            continue
        elif req_id is not None:
            resp = {"jsonrpc": "2.0", "id": req_id, "result": {}}
        else:
            continue
        sys.stdout.write(json.dumps(resp) + "\n")
        sys.stdout.flush()
    sys.exit(0)

# exec backend
prompt = sys.stdin.read()
record("exec", prompt)
print(json.dumps({"type": "thread.started", "thread_id": "thr_exec_1"}))
print(json.dumps({"type": "item.completed", "item": {"type": "agent_message", "text": "mock-ok"}}))
print(json.dumps({"type": "turn.completed"}))
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func jsonStringLiteral(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func readCodexCaptures(t *testing.T, path string) []codexCaptureRecord {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read capture log: %v", err)
	}
	var out []codexCaptureRecord
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec codexCaptureRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("decode capture line %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}

func waitForCount(t *testing.T, desc string, fn func() int, want int) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if fn() >= want {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s: got %d want >= %d", desc, fn(), want)
}

func TestE2E_CodexBackends_LarkCLIEnvSkillsBriefAndMultiBotIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mock shell scripts")
	}
	_ = privacyguard.Configure(privacyguard.Settings{})
	t.Cleanup(func() { _ = privacyguard.Configure(privacyguard.Settings{}) })

	for _, backend := range []string{"app_server", "exec"} {
		t.Run(backend, func(t *testing.T) {
			root := t.TempDir()
			// Place mock lark-cli in a separate directory NOT on PATH to prove daemon PATH discovery/injection.
			larkDir := filepath.Join(root, "isolated-nvm-bin")
			codexDir := filepath.Join(root, "codex-bin")
			workDir := filepath.Join(root, "work")
			dataDir := filepath.Join(root, "data")
			for _, d := range []string{larkDir, codexDir, workDir, dataDir} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			mockLarkBin := writeMockLarkCLIBinary(t, larkDir)
			captureLog := filepath.Join(root, "captures.jsonl")
			mockCodexBin := writeMockCodexBinary(t, codexDir, captureLog)

			// Ensure the parent process PATH does NOT contain larkDir (simulating launchd/systemd!).
			basePATH := "/usr/bin:/bin:/opt/homebrew/bin:/usr/local/bin"
			t.Setenv("PATH", basePATH)
			// Also simulate a leaked host LARKSUITE_CLI_PROFILE=personal to prove per-bot isolation overrides it!
			t.Setenv("LARKSUITE_CLI_PROFILE", "personal")

			proj := config.ProjectConfig{
				Name: "e2e-proj",
				Agent: config.AgentConfig{
					Type: "codex",
					Options: map[string]any{
						"work_dir":             workDir,
						"cmd":                  mockCodexBin,
						"backend":              backend,
						"mode":                 "yolo",
						"env":                  map[string]any{"CUSTOM_USER_ENV": "preserved-value"},
						"append_system_prompt": "Keep my custom prompt.",
					},
				},
				Platforms: []config.PlatformConfig{
					{Type: "feishu", Options: map[string]any{"app_id": "cli_botA", "app_secret": "secA", "lark_cli_profile": "prof-bot-a"}},
					{Type: "lark", Options: map[string]any{"app_id": "cli_botB", "app_secret": "secB", "lark_cli_profile": "prof-bot-b"}},
					{Type: "feishu", Options: map[string]any{"app_id": "cli_unbound", "app_secret": "secU"}},
				},
			}

			agent, err := core.CreateAgent("codex", buildAgentOptions(dataDir, proj))
			if err != nil {
				t.Fatalf("CreateAgent(%s): %v", backend, err)
			}
			defer func() { _ = agent.Stop() }()

			platA := &recordingE2EPlatform{name: "feishu", bindingID: "cli_botA"}
			platB := &recordingE2EPlatform{name: "lark", bindingID: "cli_botB"}
			platU := &recordingE2EPlatform{name: "feishu", bindingID: "cli_unbound"}

			engine := core.NewEngine(proj.Name, agent, []core.Platform{platA, platB, platU}, filepath.Join(dataDir, "sessions.json"), core.LangEnglish)
			engine.SetDataDir(dataDir)
			engine.SetCapabilityBrief(core.BuildAgentCapabilityBrief(config.CapabilityCatalog("test"), "codex", []string{"feishu", "lark"}))
			engine.SetPlatformToolRuntime(newProjectLarkCLIRuntime(proj, larkcli.RealProcess{LookupDirs: []string{larkDir}}))
			if err := engine.Start(); err != nil {
				t.Fatalf("engine.Start(): %v", err)
			}
			defer func() { _ = engine.Stop() }()

			// Turn 1 on Bot A (shared chat key)
			engine.ReceiveMessage(platA, &core.Message{SessionKey: "shared:group1", Platform: "feishu", UserID: "u1", Content: "first task on bot A"})
			waitForCount(t, "botA turn 1", platA.completedTurns, 1)

			// Turn 2 on Bot A (same session): brief must NOT repeat!
			engine.ReceiveMessage(platA, &core.Message{SessionKey: "shared:group1", Platform: "feishu", UserID: "u1", Content: "second task on bot A"})
			waitForCount(t, "botA turn 2", platA.completedTurns, 2)

			// Turn 3 on Bot B (SAME shared chat key!): session MUST recycle and switch env/brief to prof-bot-b!
			engine.ReceiveMessage(platB, &core.Message{SessionKey: "shared:group1", Platform: "lark", UserID: "u1", Content: "task on bot B"})
			waitForCount(t, "botB turn 1", platB.completedTurns, 1)

			// Turn 4 on Unbound Bot U: MUST fail closed (sentinel profile -> whoami exit 3) and report truthful unavailability!
			engine.ReceiveMessage(platU, &core.Message{SessionKey: "feishu:chatU", Platform: "feishu", UserID: "u1", Content: "task on unbound bot"})
			waitForCount(t, "botU turn 1", platU.completedTurns, 1)

			captures := readCodexCaptures(t, captureLog)
			if len(captures) != 4 {
				t.Fatalf("captures = %d, want 4", len(captures))
			}

			// Verify Turn 1 (Bot A): exact env, PATH discoverability, custom env + custom prompt preserved, on-demand Skills brief once!
			c1 := captures[0]
			if c1.Profile != "prof-bot-a" || c1.WhoAmIExit != 0 || c1.LarkCLIFound != mockLarkBin || c1.CustomEnv != "preserved-value" || c1.NoUpdate != "1" || c1.NoSkills != "1" {
				t.Fatalf("%s turn 1 env mismatch: %+v", backend, c1)
			}
			for _, want := range []string{
				"Keep my custom prompt.",
				"[lark-cli bot tools]",
				`profile="prof-bot-a"`,
				`app_id="cli_botA"`,
				"lark-cli skills list",
				"lark-cli skills read <name>",
				"--as bot",
			} {
				if !strings.Contains(c1.Prompt, want) {
					t.Fatalf("%s turn 1 prompt missing %q:\n%s", backend, want, c1.Prompt)
				}
			}
			if strings.Contains(c1.Prompt, "lark-approval") || strings.Contains(c1.Prompt, "# Official lark-doc skill") {
				t.Fatalf("%s turn 1 must not dump hardcoded skill list or copy skill bodies:\n%s", backend, c1.Prompt)
			}

			// Verify Turn 2 (Bot A follow-up): brief must NOT be duplicated!
			c2 := captures[1]
			if strings.Contains(c2.Prompt, "[lark-cli bot tools]") || strings.Contains(c2.Prompt, "[codex-on-lark capability brief]") {
				t.Fatalf("%s turn 2 repeated brief unexpectedly:\n%s", backend, c2.Prompt)
			}

			// Verify Turn 3 (Bot B on same shared chat): recycled session with Bot B's exact profile and brief!
			c3 := captures[2]
			if c3.Profile != "prof-bot-b" || c3.WhoAmIExit != 0 || c3.CustomEnv != "preserved-value" {
				t.Fatalf("%s turn 3 (bot B) env mismatch: %+v", backend, c3)
			}
			if !strings.Contains(c3.Prompt, `profile="prof-bot-b"`) || !strings.Contains(c3.Prompt, `app_id="cli_botB"`) || strings.Contains(c3.Prompt, "cli_botA") {
				t.Fatalf("%s turn 3 (bot B) prompt leaked bot A or missed bot B:\n%s", backend, c3.Prompt)
			}

			// Verify Turn 4 (Unbound Bot U): fail-closed sentinel overrides leaked host LARKSUITE_CLI_PROFILE=personal!
			c4 := captures[3]
			if c4.Profile != larkcli.UnboundProfileSentinel || c4.WhoAmIExit == 0 {
				t.Fatalf("%s turn 4 (unbound) did not fail closed: %+v", backend, c4)
			}
			if !strings.Contains(c4.Prompt, "Official lark-cli is UNAVAILABLE") || !strings.Contains(c4.Prompt, "codex-on-lark lark-cli setup") {
				t.Fatalf("%s turn 4 (unbound) prompt missing truthful unavailable notice:\n%s", backend, c4.Prompt)
			}
		})
	}
}

func TestLocalOfficialLarkCLI_ReadOnlyProbe(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping local host lark-cli read-only probe in short mode")
	}
	proc := larkcli.RealProcess{}
	if _, err := proc.LookPath("lark-cli"); err != nil {
		t.Skipf("local official lark-cli not installed on this host: %v", err)
	}
	res := larkcli.Probe(t.Context(), proc)
	if res.Status != larkcli.StatusReady || !res.SkillsSupported || res.SkillCount <= 0 || res.Version == "" {
		t.Fatalf("local official lark-cli read-only probe failed: %+v", res)
	}
	t.Logf("verified local official lark-cli read-only: bin=%s version=%s skills=%d", res.BinaryPath, res.Version, res.SkillCount)
}
