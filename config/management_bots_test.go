package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManagementBotProjectsRefreshAndRemoval(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("TEST_BOT_APP_ID", "cli_expanded")
	if err := os.WriteFile(path, []byte(`[[projects]]
name="project"
[[projects.platforms]]
type="lark"
[projects.platforms.options]
app_id="${TEST_BOT_APP_ID}"
`), 0600); err != nil {
		t.Fatal(err)
	}
	if projects, err := ReadManagementBotProjects(path); err != nil || len(projects) != 1 || projects[0].Platforms[0].Options["app_id"] != "cli_expanded" {
		t.Fatalf("first config snapshot: %+v %v", projects, err)
	}
	if err := os.WriteFile(path, []byte("# no remaining projects\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if projects, err := ReadManagementBotProjects(path); err != nil || len(projects) != 0 {
		t.Fatalf("stale config snapshot: %+v %v", projects, err)
	}
}
