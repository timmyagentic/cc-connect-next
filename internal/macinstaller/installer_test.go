package macinstaller

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func tarFixture(t *testing.T, name string, extra bool) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	data := []byte("fixture-runtime")
	for _, n := range []string{name} {
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0700, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write(data)
	}
	if extra {
		_ = tw.WriteHeader(&tar.Header{Name: "extra", Mode: 0600, Size: 1, Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte("x"))
	}
	_ = tw.Close()
	_ = gz.Close()
	return b.Bytes()
}
func fixture(t *testing.T, wrong, extra bool) (Installer, *atomic.Int32) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	name := "codex-on-lark-v0.5.0-beta.12-darwin-arm64"
	archive := tarFixture(t, name, extra)
	digest := fmt.Sprintf("%x", sha256.Sum256(archive))
	if wrong {
		digest = strings.Repeat("0", 64)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		switch filepath.Base(r.URL.Path) {
		case "checksums.txt":
			_, _ = fmt.Fprintf(w, "%s  %s.tar.gz\n", digest, name)
		case name + ".tar.gz":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	i := Installer{Home: home, Version: "v0.5.0-beta.12", Arch: "arm64", Client: server.Client(), BaseURL: server.URL, Probe: func() ([]string, error) { return nil, nil }, Verify: func(_ context.Context, path, version, arch string) error {
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if string(b) != "fixture-runtime" || version != "v0.5.0-beta.12" || arch != "arm64" {
			return fmt.Errorf("bad fixture")
		}
		return nil
	}}
	return i, &count
}
func TestInstall_VerifiedAtomicAndIdempotent(t *testing.T) {
	i, c := fixture(t, false, false)
	ctx := context.Background()
	s, e := i.Inspect(ctx)
	if e != nil || s.Reason != "fresh_install" {
		t.Fatalf("%+v %v", s, e)
	}
	if _, e = os.Stat(i.root()); !os.IsNotExist(e) {
		t.Fatal("inspect wrote files")
	}
	s, e = i.Install(ctx, nil)
	if e != nil || s.Reason != "runtime_verified" || s.ServiceReady || s.ReplyVerified {
		t.Fatalf("%+v %v", s, e)
	}
	if c.Load() != 2 {
		t.Fatal(c.Load())
	}
	s, e = i.Install(ctx, nil)
	if e != nil || s.Reason != "runtime_verified" || c.Load() != 2 {
		t.Fatalf("rerun %+v %v %d", s, e, c.Load())
	}
}
func TestInstall_ExistingSourceNotTouched(t *testing.T) {
	i, c := fixture(t, false, false)
	i.Probe = func() ([]string, error) { return []string{"existing npm"}, nil }
	s, e := i.Install(context.Background(), nil)
	if e != nil || s.Reason != "existing_installation" || c.Load() != 0 {
		t.Fatalf("%+v %v", s, e)
	}
	if _, e = os.Stat(i.root()); !os.IsNotExist(e) {
		t.Fatal("existing install was touched")
	}
}
func TestInstall_VerificationFailuresDoNotPublish(t *testing.T) {
	for _, tc := range []struct{ wrong, extra, sign bool }{{true, false, false}, {false, true, false}, {false, false, true}} {
		i, _ := fixture(t, tc.wrong, tc.extra)
		if tc.sign {
			i.Verify = func(context.Context, string, string, string) error { return fmt.Errorf("signature") }
		}
		s, e := i.Install(context.Background(), nil)
		if e == nil || s.Status != "blocked" {
			t.Fatalf("%+v %v", s, e)
		}
		if _, e = os.Stat(i.RuntimePath()); !os.IsNotExist(e) {
			t.Fatal("unverified binary published")
		}
	}
}
func TestInstall_DoesNotOverwriteUnownedOrTampered(t *testing.T) {
	i, c := fixture(t, false, false)
	if e := os.MkdirAll(filepath.Dir(i.RuntimePath()), 0700); e != nil {
		t.Fatal(e)
	}
	_ = os.WriteFile(i.RuntimePath(), []byte("external"), 0700)
	s, e := i.Install(context.Background(), nil)
	if e == nil || s.Reason != "existing_runtime_needs_review" || c.Load() != 0 {
		t.Fatalf("%+v %v", s, e)
	}
	b, _ := os.ReadFile(i.RuntimePath())
	if string(b) != "external" {
		t.Fatal("overwrite")
	}
}
func TestInstall_RecheckConflictBeforePublication(t *testing.T) {
	i, _ := fixture(t, false, false)
	calls := 0
	i.Probe = func() ([]string, error) {
		calls++
		if calls >= 3 {
			return []string{"new daemon"}, nil
		}
		return nil, nil
	}
	s, e := i.Install(context.Background(), nil)
	if e != nil || s.Reason != "existing_installation" {
		t.Fatalf("%+v %v", s, e)
	}
	if _, e = os.Stat(i.RuntimePath()); !os.IsNotExist(e) {
		t.Fatal("published despite conflict")
	}
}
func TestManifestRejectsDuplicateAndWrongDigest(t *testing.T) {
	for _, m := range []string{"bad name", strings.Repeat("0", 64) + " name\n" + strings.Repeat("0", 64) + " name\n", ""} {
		if _, e := parseManifest([]byte(m), "name"); e == nil {
			t.Fatalf("accepted %q", m)
		}
	}
}

func TestInstall_RejectsSymlinkAncestorBeforeWriting(t *testing.T) {
	i, c := fixture(t, false, false)
	outside := t.TempDir()
	if e := os.Symlink(outside, filepath.Join(i.Home, "Library")); e != nil {
		t.Fatal(e)
	}
	s, e := i.Install(context.Background(), nil)
	if e == nil || s.Reason != "unsafe_directory" || c.Load() != 0 {
		t.Fatalf("%+v %v", s, e)
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatal("wrote through symlink")
	}
}

func TestInstall_LocalHandoffRequiresPinnedDigest(t *testing.T) {
	i, c := fixture(t, false, false)
	name := i.manifestName()
	archive := tarFixture(t, name, false)
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, name+".tar.gz"), archive, 0600); e != nil {
		t.Fatal(e)
	}
	i.AssetDir = dir
	s, e := i.Install(context.Background(), nil)
	if e == nil || s.Reason != "invalid_configuration" {
		t.Fatalf("%+v %v", s, e)
	}
	i.ExpectedDigest = fmt.Sprintf("%x", sha256.Sum256(archive))
	s, e = i.Install(context.Background(), nil)
	if e != nil || s.Reason != "runtime_verified" || c.Load() != 0 {
		t.Fatalf("%+v %v %d", s, e, c.Load())
	}
}
func TestInstall_RejectsManifestMismatchAgainstPinnedDigest(t *testing.T) {
	i, _ := fixture(t, false, false)
	i.ExpectedDigest = strings.Repeat("0", 64)
	s, e := i.Install(context.Background(), nil)
	if e == nil || s.Reason != "manifest_mismatch" {
		t.Fatalf("%+v %v", s, e)
	}
}
