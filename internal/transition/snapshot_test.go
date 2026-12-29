package transition

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotProtectsCustomDataWithoutFollowingLinks(t *testing.T) {
	home := t.TempDir()
	data := filepath.Join(home, "outside")
	cfg := filepath.Join(home, "private.toml")
	exe := filepath.Join(home, "cc-connect-next")
	for _, f := range []string{cfg, exe, filepath.Join(data, "sessions/p.json"), filepath.Join(data, "crons/jobs.json"), filepath.Join(data, "timers/schedule.json"), filepath.Join(data, "projects/a.json"), filepath.Join(data, "workspace_bindings.json"), filepath.Join(data, "a.sessions.json"), filepath.Join(data, "unrelated.json")} {
		if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(f), 0600); err != nil {
			t.Fatal(err)
		}
	}
	in := Inputs{Home: home, Config: cfg, Data: data, Executable: exe, LegacySessions: []string{"a.sessions.json"}}
	ctx := context.Background()
	dir, err := Save(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"config.toml", cfg}, {"cc-connect-next", exe}, {"data/sessions/p.json", filepath.Join(data, "sessions/p.json")}, {"data/crons/jobs.json", filepath.Join(data, "crons/jobs.json")}, {"data/timers/schedule.json", filepath.Join(data, "timers/schedule.json")}, {"data/projects/a.json", filepath.Join(data, "projects/a.json")}, {"data/workspace_bindings.json", filepath.Join(data, "workspace_bindings.json")}, {"data/a.sessions.json", filepath.Join(data, "a.sessions.json")}} {
		p := filepath.Join(dir, pair[0])
		b, err := os.ReadFile(p)
		if err != nil || string(b) != pair[1] {
			t.Fatal(pair, err)
		}
		if st, _ := os.Stat(p); st.Mode().Perm()&0077 != 0 && os.PathSeparator == '/' {
			t.Fatal(st.Mode())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "data/unrelated.json")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(cfg, filepath.Join(data, "sessions/escape")); err == nil {
		if _, err = Save(ctx, in); err == nil {
			t.Fatal("snapshot followed or silently ignored symlink")
		}
		entries, err := os.ReadDir(filepath.Dir(dir))
		if err != nil || len(entries) != 1 {
			t.Fatal("partial backup", err)
		}
	}
}

func TestSnapshotRejectsUntrustedRootAndCancellation(t *testing.T) {
	h := t.TempDir()
	in := Inputs{Home: h, Data: h}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Save(ctx, in); err == nil {
		t.Fatal("cancelled backup")
	}
	if os.Symlink(t.TempDir(), filepath.Join(h, RecoveryDir)) == nil {
		if _, err := Save(context.Background(), in); err == nil {
			t.Fatal("symlink root")
		}
	}
}

func TestRollbackVerifiesProgramAndNeverRewindsUserState(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, "config.toml")
	exe := filepath.Join(home, binaryName())
	for _, f := range []string{cfg, exe} {
		if err := os.WriteFile(f, []byte("old"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := Save(context.Background(), Inputs{Home: home, Config: cfg, Data: home, Executable: exe})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{cfg, exe} {
		if err := os.WriteFile(f, []byte("new"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	saved := filepath.Join(dir, binaryName())
	r, err := ReadRecovery(home, saved)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Restore(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(cfg)
	b, _ := os.ReadFile(exe)
	if string(a) != "new" || string(b) != "old" {
		t.Fatal("bad restoration")
	}
	if err = os.WriteFile(saved, []byte("corrupt"), 0700); err != nil {
		t.Fatal(err)
	}
	if r.Restore(context.Background(), dir) == nil {
		t.Fatal("restored corrupted copy")
	}
}

func TestChangedConfigurationStopsBeforePublishingBackup(t *testing.T) {
	h := t.TempDir()
	config := filepath.Join(h, "config.toml")
	if err := os.WriteFile(config, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Save(context.Background(), Inputs{Home: h, Config: config, ConfigDigest: sha256.Sum256([]byte("approved")), Data: h, Executable: config})
	if err == nil {
		t.Fatal("stale config accepted")
	}
	entries, err := os.ReadDir(filepath.Join(h, RecoveryDir))
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial snapshot: %v %v", entries, err)
	}
}
