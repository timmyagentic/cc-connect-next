// Package macinstaller implements the local installer transaction shared by the
// macOS UI and Agent command. It never manages an installation it does not own.
package macinstaller

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const maxArchive = 128 << 20
const maxBinary = 256 << 20
const maxManifest = 64 << 10

var versionPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:-(?:beta|rc)\.[0-9]+)?$`)

// State is deliberately small and never contains bot credentials or raw logs.
type State struct {
	SchemaVersion int      `json:"schema_version"`
	Stage         string   `json:"stage"`
	Status        string   `json:"status"`
	Reason        string   `json:"reason,omitempty"`
	TargetVersion string   `json:"target_version"`
	Architecture  string   `json:"architecture"`
	RuntimePath   string   `json:"runtime_path,omitempty"`
	ExistingPaths []string `json:"existing_paths,omitempty"`
	ServiceReady  bool     `json:"service_ready"`
	ReplyVerified bool     `json:"reply_verified"`
	QRImage       string   `json:"qr_image,omitempty"`
	Project       string   `json:"project,omitempty"`
	BotName       string   `json:"bot_name,omitempty"`
	ChatURL       string   `json:"chat_url,omitempty"`
}

type VerifyFunc func(context.Context, string, string, string) error

type Installer struct {
	Home           string
	Version        string // v-prefixed, exact, not a mutable dist-tag
	Arch           string
	Client         *http.Client
	Verify         VerifyFunc
	Probe          func() ([]string, error)
	BaseURL        string // fixed GitHub Releases base in production; injectable for tests
	ExpectedDigest string // pinned in the signed installer bundle from the verified release manifest
	AssetDir       string // explicit local archive handoff; requires the pinned digest
}

func (i Installer) root() string {
	return filepath.Join(i.Home, "Library", "Application Support", "Codex on Lark Installer")
}
func (i Installer) RuntimePath() string { return filepath.Join(i.root(), "runtime", "codex-on-lark") }
func (i Installer) receiptPath() string { return filepath.Join(i.root(), "runtime", "receipt.json") }
func (i Installer) state(stage, status, reason string) State {
	return State{SchemaVersion: 1, Stage: stage, Status: status, Reason: reason, TargetVersion: i.Version, Architecture: i.Arch, RuntimePath: i.RuntimePath()}
}
func (i Installer) validate() error {
	if !filepath.IsAbs(i.Home) || !versionPattern.MatchString(i.Version) || (i.Arch != "arm64" && i.Arch != "amd64") || i.Verify == nil || i.Probe == nil {
		return errors.New("invalid installer configuration")
	}
	if i.ExpectedDigest != "" {
		b, e := hex.DecodeString(i.ExpectedDigest)
		if e != nil || len(b) != sha256.Size {
			return errors.New("invalid pinned release digest")
		}
	}
	if i.AssetDir != "" && (i.ExpectedDigest == "" || !filepath.IsAbs(i.AssetDir)) {
		return errors.New("local archive handoff requires an absolute directory and pinned digest")
	}
	return nil
}

type receipt struct {
	Version       string `json:"version"`
	Arch          string `json:"architecture"`
	ArchiveSHA256 string `json:"archive_sha256"`
	BinarySHA256  string `json:"binary_sha256"`
}

func regular(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("unexpected non-regular file: %s", filepath.Base(path))
	}
	return true, nil
}
func fileHash(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func (i Installer) owned(ctx context.Context) (bool, error) {
	if info, err := os.Lstat(i.root()); err == nil {
		if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return false, errors.New("unsafe installer directory")
		}
		if resolved, e := filepath.EvalSymlinks(i.root()); e != nil || resolved != i.root() {
			return false, errors.New("unsafe installer directory")
		}
		if info, e := os.Lstat(filepath.Dir(i.RuntimePath())); e == nil && (!info.IsDir() || info.Mode().Perm()&0077 != 0) {
			return false, errors.New("unsafe runtime directory")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}

	exists, e := regular(i.RuntimePath())
	if e != nil {
		return false, e
	}
	hasReceipt, e := regular(i.receiptPath())
	if e != nil {
		return false, e
	}
	if !exists && !hasReceipt {
		return false, nil
	}
	if !exists || !hasReceipt {
		return false, errors.New("partial or unowned runtime; will not overwrite")
	}
	b, e := os.ReadFile(i.receiptPath())
	if e != nil {
		return false, e
	}
	var r receipt
	if e = json.Unmarshal(b, &r); e != nil {
		return false, errors.New("invalid installation receipt")
	}
	if r.Arch != i.Arch || !versionPattern.MatchString(r.Version) {
		return false, errors.New("existing architecture or version requires deliberate migration")
	}
	h, e := fileHash(i.RuntimePath())
	if e != nil || h != r.BinarySHA256 {
		return false, errors.New("installed runtime differs from recorded bytes; use existing updater or repair manually")
	}
	if e = i.Verify(ctx, i.RuntimePath(), r.Version, r.Arch); e != nil {
		return false, errors.New("installed runtime signature or version invalid")
	}
	if r.Version != i.Version {
		return false, errors.New("existing runtime version differs; use its supported updater")
	}
	return true, nil
}

// Inspect never creates directories or starts a service. An installation owned
// by another package manager is intentionally not taken over.
func (i Installer) Inspect(ctx context.Context) (State, error) {
	s := i.state("inspect", "blocked", "invalid_configuration")
	if e := i.validate(); e != nil {
		return s, e
	}
	paths, e := i.Probe()
	if e != nil {
		s.Reason = "inspection_failed"
		return s, e
	}
	s.ExistingPaths = paths
	own, e := i.owned(ctx)
	if e != nil {
		s.Reason = "existing_runtime_needs_review"
		return s, e
	}
	if own {
		s.Status = "ready"
		s.Reason = "runtime_verified"
		return s, nil
	}
	if len(paths) > 0 {
		s.Reason = "existing_installation"
		return s, nil
	}
	s.Status = "ready"
	s.Reason = "fresh_install"
	return s, nil
}

func ensurePrivateDir(path string) error {
	// Check the nearest existing ancestor before making any directory.
	parent := path
	for {
		if _, e := os.Lstat(parent); e == nil {
			break
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		parent = filepath.Dir(parent)
	}
	if resolved, e := filepath.EvalSymlinks(parent); e != nil || resolved != parent {
		return errors.New("installer ancestor must not traverse symbolic links")
	}
	if e := os.MkdirAll(path, 0700); e != nil {
		return e
	}
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return errors.New("installer directory must be a private real directory")
	}
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil {
		return e
	}
	if filepath.Clean(resolved) != filepath.Clean(path) {
		return errors.New("installer directory must not traverse symbolic links")
	}
	return nil
}

func (i Installer) manifestName() string { return "codex-on-lark-" + i.Version + "-darwin-" + i.Arch }
func parseManifest(raw []byte, name string) (string, error) {
	found := ""
	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.Fields(line)
		if len(parts) == 0 {
			continue
		}
		if len(parts) != 2 {
			return "", errors.New("invalid release manifest")
		}
		if parts[1] != name {
			continue
		}
		if found != "" {
			return "", errors.New("duplicate archive in manifest")
		}
		decoded, e := hex.DecodeString(parts[0])
		if e != nil || len(decoded) != sha256.Size {
			return "", errors.New("invalid archive digest")
		}
		found = strings.ToLower(parts[0])
	}
	if found == "" {
		return "", errors.New("archive missing from manifest")
	}
	return found, nil
}

func (i Installer) fetch(ctx context.Context, url, path string, max int64) error {
	client := i.Client
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if e != nil {
		return e
	}
	resp, e := client.Do(req)
	if e != nil {
		return fmt.Errorf("download failed: %w", e)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > max {
		return errors.New("download exceeds size limit")
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	n, e := io.Copy(f, io.LimitReader(resp.Body, max+1))
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if n > max {
		return errors.New("download exceeds size limit")
	}
	return nil
}

func extract(archive, expected, target string) error {
	f, e := os.Open(archive)
	if e != nil {
		return e
	}
	defer func() { _ = f.Close() }()
	gz, e := gzip.NewReader(f)
	if e != nil {
		return e
	}
	defer func() { _ = gz.Close() }()
	r := tar.NewReader(gz)
	h, e := r.Next()
	if e != nil {
		return e
	}
	if h.Name != expected || h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > maxBinary {
		return errors.New("unexpected archive member")
	}
	out, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if e != nil {
		return e
	}
	_, e = io.CopyN(out, r, h.Size)
	ce := out.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if _, e = r.Next(); e != io.EOF {
		return errors.New("archive contains additional members")
	}
	return nil
}

// Install checks the live inventory again under a single process lock, downloads
// into a private transaction directory, then publishes only verified bytes with
// an atomic directory rename. Cancellation or verification failure leaves the
// existing runtime/configuration untouched. It never starts a daemon.
func (i Installer) Install(ctx context.Context, emit func(State)) (State, error) {
	s, e := i.Inspect(ctx)
	if e != nil || s.Status != "ready" || s.Reason == "runtime_verified" {
		return s, e
	}
	if e = ensurePrivateDir(i.root()); e != nil {
		return i.state("install", "blocked", "unsafe_directory"), e
	}
	unlock, e := lock(i.root())
	if e != nil {
		return i.state("install", "blocked", "another_installation"), e
	}
	defer unlock()
	s, e = i.Inspect(ctx)
	if e != nil || s.Status != "ready" || s.Reason == "runtime_verified" {
		return s, e
	}
	tmp, e := os.MkdirTemp(i.root(), "transaction-")
	if e != nil {
		return i.state("install", "blocked", "staging_failed"), e
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if emit != nil {
		emit(i.state("download", "running", ""))
	}
	base := i.BaseURL
	if base == "" {
		base = "https://github.com/timmyagentic/codex-on-lark/releases/download"
	}
	base = strings.TrimRight(base, "/") + "/" + i.Version + "/"
	name := i.manifestName()
	manifest := filepath.Join(tmp, "checksums.txt")
	archive := filepath.Join(tmp, name+".tar.gz")
	expected := strings.ToLower(i.ExpectedDigest)
	if i.AssetDir != "" {
		// The signed app contains the expected digest; never trust a manifest
		// supplied alongside a local archive.
		f, e := os.Open(filepath.Join(i.AssetDir, name+".tar.gz"))
		if e != nil {
			return i.state("download", "blocked", "archive_unavailable"), e
		}
		out, e := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			_ = f.Close()
			return i.state("download", "blocked", "archive_unavailable"), e
		}
		n, e := io.Copy(out, io.LimitReader(f, maxArchive+1))
		ce := out.Close()
		_ = f.Close()
		if e != nil || ce != nil || n > maxArchive {
			return i.state("download", "blocked", "archive_invalid"), errors.New("local archive copy failed")
		}
	} else {
		if e = i.fetch(ctx, base+"checksums.txt", manifest, maxManifest); e != nil {
			return i.state("download", "blocked", "manifest_unavailable"), e
		}
		raw, e := os.ReadFile(manifest)
		if e != nil {
			return i.state("download", "blocked", "manifest_unavailable"), e
		}
		digest, e := parseManifest(raw, name+".tar.gz")
		if e != nil {
			return i.state("verify", "blocked", "manifest_invalid"), e
		}
		if expected != "" && expected != digest {
			return i.state("verify", "blocked", "manifest_mismatch"), errors.New("manifest differs from the signed installer digest")
		}
		expected = digest
		if e = i.fetch(ctx, base+name+".tar.gz", archive, maxArchive); e != nil {
			return i.state("download", "blocked", "archive_unavailable"), e
		}
	}
	actual, e := fileHash(archive)
	if e != nil || actual != expected {
		return i.state("verify", "blocked", "checksum_mismatch"), errors.New("archive checksum mismatch")
	}
	stage := filepath.Join(tmp, "runtime")
	if e = os.Mkdir(stage, 0700); e != nil {
		return i.state("install", "blocked", "staging_failed"), e
	}
	binary := filepath.Join(stage, "codex-on-lark")
	if e = extract(archive, name, binary); e != nil {
		return i.state("verify", "blocked", "archive_invalid"), e
	}
	if emit != nil {
		emit(i.state("verify", "running", ""))
	}
	if e = i.Verify(ctx, binary, i.Version, i.Arch); e != nil {
		return i.state("verify", "blocked", "signature_or_version_invalid"), e
	}
	hash, e := fileHash(binary)
	if e != nil {
		return i.state("verify", "blocked", "hash_failed"), e
	}
	r, _ := json.Marshal(receipt{i.Version, i.Arch, expected, hash})
	if e = os.WriteFile(filepath.Join(stage, "receipt.json"), r, 0600); e != nil {
		return i.state("install", "blocked", "receipt_failed"), e
	}
	if e = ctx.Err(); e != nil {
		return i.state("install", "blocked", "cancelled"), e
	}
	s, e = i.Inspect(ctx)
	if e != nil || s.Status != "ready" || s.Reason != "fresh_install" {
		return s, e
	}
	target := filepath.Dir(i.RuntimePath())
	if _, e = os.Lstat(target); !errors.Is(e, os.ErrNotExist) {
		return i.state("install", "blocked", "existing_runtime_needs_review"), errors.New("runtime directory already exists")
	}
	if e = publishDirectory(stage, target); e != nil {
		return i.state("install", "blocked", "publish_failed"), e
	}
	return i.state("installed", "ready", "runtime_verified"), nil
}
