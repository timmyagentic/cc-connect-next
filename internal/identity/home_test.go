package identity

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestUpgradeSharesStateAndBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require developer mode")
	}
	h := t.TempDir()
	old, current := filepath.Join(h, "."+Legacy), filepath.Join(h, "."+Name)
	if err := Prepare(h); err != nil || Home(h) != current {
		t.Fatal("fresh install", err)
	}
	files := []string{"config.toml", "sessions/project.json", "cron.json", "daemon.json", "run/keys", "history/active"}
	for _, name := range files {
		path := filepath.Join(old, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if Home(h) != old {
		t.Fatal("read-only discovery lost old store")
	}
	if err := os.Symlink(h, filepath.Join(old, "external")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Prepare(h); err != nil {
			t.Fatal(err)
		}
	}
	backups, _ := filepath.Glob(old + "-backup-*")
	if len(backups) != 1 || Home(h) != current {
		t.Fatal(backups)
	}
	for _, name := range files {
		for _, dir := range []string{current, old, backups[0]} {
			if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != name {
				t.Fatalf("lost %s: %v", name, err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(current, "config.toml"), []byte("updated"), 0600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(old, "config.toml")); string(b) != "updated" {
		t.Fatal("split store")
	}
	if b, _ := os.ReadFile(filepath.Join(backups[0], "config.toml")); string(b) != "config.toml" {
		t.Fatal("backup changed")
	}
	if _, err := os.Lstat(filepath.Join(backups[0], "external")); !os.IsNotExist(err) {
		t.Fatal("followed external symlink")
	}
}
func TestConflictNeverOverwrites(t *testing.T) {
	h := t.TempDir()
	for _, name := range []string{Name, Legacy} {
		if err := os.Mkdir(filepath.Join(h, "."+name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if Prepare(h) == nil {
		t.Fatal("separate stores accepted")
	}
}
func TestUpgradeVerifierNames(t *testing.T) {
	for _, path := range []string{Legacy, Legacy + ".exe", "." + Legacy + "-v1.0.0-darwin-arm64.staged-0123", "." + Legacy + "-staged-123"} {
		if VersionName(path) != Legacy {
			t.Fatal(path)
		}
	}
	if VersionName(Name) != Name {
		t.Fatal(Name)
	}
}
