package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
)

func TestRenameLoadsExistingBotHistoryAndSharedLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps the original folder")
	}
	for _, custom := range []bool{false, true} {
		t.Run(fmt.Sprint("custom-", custom), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Chdir(home)
			old := filepath.Join(home, ".cc-connect-next")
			if err := os.Mkdir(old, 0700); err != nil {
				t.Fatal(err)
			}
			data := old
			text := "# cc-connect-next configuration\n"
			if custom {
				data = filepath.Join(home, "custom")
				text += fmt.Sprintf("data_dir = %q\n", data)
			}
			text += `[[projects]]
name = "demo"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "cli_testfixture"
`
			conf := filepath.Join(old, "config.toml")
			if err := os.WriteFile(conf, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			path := sessionStorePath(data, "demo", home)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			history := `{"counter":2,"sessions":{"s1":{"id":"s1","name":"first"},"s2":{"id":"s2","name":"second","agent_type":"codex","agent_session_id":"thread-42","history":[{"role":"user","content":"keep me"}]}},"active_session":{"test:one":"s2"},"user_sessions":{"test:one":["s1","s2"]}}`
			if err := os.WriteFile(path, []byte(history), 0600); err != nil {
				t.Fatal(err)
			}
			if err := prepareUpgrade([]string{"--version"}); err != nil {
				t.Fatal(err)
			}
			if resolveConfigPath("") != conf {
				t.Fatal("inspection changed the config path")
			}
			lock, err := AcquireInstanceLock(conf)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Release()
			if err := prepareUpgrade([]string{"--config", conf}); err != nil {
				t.Fatal(err)
			}
			current := resolveConfigPath("")
			if current != filepath.Join(home, ".codex-on-lark", "config.toml") {
				t.Fatal(current)
			}
			if duplicate, err := AcquireInstanceLock(current); err == nil {
				duplicate.Release()
				t.Fatal("duplicate daemon admitted")
			}
			cfg, err := config.Load(current)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Projects[0].Platforms[0].Options["app_id"] != "cli_testfixture" {
				t.Fatal("bot binding lost")
			}
			if custom && cfg.DataDir != data {
				t.Fatal("custom data_dir ignored")
			}
			sessions := core.NewSessionManager(sessionStorePath(cfg.DataDir, "demo", home))
			active := sessions.GetOrCreateActive("test:one")
			if len(sessions.ListSessions("test:one")) != 2 || active.ID != "s2" || active.AgentSessionID != "thread-42" || len(active.History) != 1 || active.History[0].Content != "keep me" {
				t.Fatal("active session, history or agent thread changed")
			}
			for name, want := range map[string]string{conf: text, path: history} {
				if got, err := os.ReadFile(name); err != nil || string(got) != want {
					t.Fatal("original was rewritten", name, err)
				}
			}
		})
	}
}

func TestLarkCLIDiagnosticsLeaveLegacyStoreInPlace(t *testing.T) {
	for _, subcommand := range []string{"doctor", "status", "check", "help", ""} {
		t.Run(subcommand, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Chdir(home)
			old := filepath.Join(home, ".cc-connect-next")
			if err := os.Mkdir(old, 0700); err != nil {
				t.Fatal(err)
			}
			args := []string{"lark-cli"}
			if subcommand != "" {
				args = append(args, subcommand)
			}
			if err := prepareUpgrade(args); err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(home)
			if err != nil || len(entries) != 1 || resolveConfigPath("") != filepath.Join(old, "config.toml") {
				t.Fatalf("read-only CLI migrated the legacy store: %v, %v", entries, err)
			}
		})
	}
}
