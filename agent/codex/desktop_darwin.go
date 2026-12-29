package codex

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/mod/semver"
)

// Discovery, setup, metadata and every new turn can all resolve the same
// executable. Reuse only successful checks for the unchanged native file.
type desktopCheck struct {
	mu      sync.Mutex
	file    os.FileInfo
	privacy bool
}

var desktopChecks sync.Map // native path -> *desktopCheck

func verifyDesktopCodex(ctx context.Context, bin string, privacy bool) error {
	if resolved, err := filepath.EvalSymlinks(bin); err != nil || resolved != bin {
		return fmt.Errorf("codex: invalid desktop executable path")
	}
	entry, _ := desktopChecks.LoadOrStore(bin, &desktopCheck{})
	check := entry.(*desktopCheck)
	check.mu.Lock()
	defer check.mu.Unlock()
	info, err := os.Stat(bin)
	if err != nil {
		return err
	}
	if sameDesktopFile(check.file, info) && (!privacy || check.privacy) {
		return nil
	}
	// Authenticate before running anything from an application bundle,
	// including --version and login status.
	const requirement = `anchor apple generic and identifier "codex" and certificate leaf[subject.OU] = "2DC432GLL2"`
	if err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", "-R="+requirement, bin).Run(); err != nil {
		return fmt.Errorf("codex: verify desktop signature: %w", err)
	}
	if privacy {
		if err := checkDesktopPrivacy(ctx, bin); err != nil {
			return fmt.Errorf("codex macOS privacy: update the Codex desktop app: %w", err)
		}
	}
	after, err := os.Stat(bin)
	if err != nil || !sameDesktopFile(info, after) {
		return fmt.Errorf("codex: desktop app changed during verification, retry")
	}
	check.file, check.privacy = info, privacy
	return nil
}

func sameDesktopFile(a, b os.FileInfo) bool {
	return a != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) &&
		a.Sys().(*syscall.Stat_t).Ctimespec == b.Sys().(*syscall.Stat_t).Ctimespec
}

var desktopPreview = regexp.MustCompile(`^codex-cli ([0-9]+\.[0-9]+\.[0-9]+-(?:alpha|beta|rc)(?:\.[0-9]+)+)$`)

func supportedDesktopPreview(version string) bool {
	match := desktopPreview.FindStringSubmatch(version)
	return match != nil && semver.Compare("v"+match[1], "v0.163.0") >= 0
}

func checkDesktopPrivacy(ctx context.Context, bin string) error {
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return fmt.Errorf("cannot read desktop version: %w", err)
	}
	version := strings.TrimSpace(string(out))
	if !supportedDesktopPreview(version) {
		return validatePrivacyVersion(version)
	}
	return probeDesktopPrivacy(ctx, bin)
}

// Desktop previews change independently of stable releases. Test native
// profile enforcement against synthetic files, without the user's home,
// project, credentials, or a model request. An ignored profile fails closed.
func probeDesktopPrivacy(ctx context.Context, bin string) error {
	root, err := os.MkdirTemp("", "cc-connect-privacy-*")
	if err != nil {
		return err
	}
	defer func(tmp string) { _ = os.RemoveAll(tmp) }(root)
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	project, denied := filepath.Join(root, "project"), filepath.Join(root, "private")
	for _, dir := range []string{project, denied} {
		if err := os.Mkdir(dir, 0700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "sample"), []byte("ok"), 0600); err != nil {
			return err
		}
	}
	policy, err := buildCodexPrivacyPolicy(project, []string{denied}, nil)
	if err != nil {
		return err
	}
	const probe = `
		[ "$(/bin/cat sample)" = ok ] || exit 1
		/bin/cat "$1/sample" >/dev/null 2>&1 && exit 2
		/usr/bin/touch "$1/writable" 2>/dev/null && exit 5
		if /usr/bin/touch writable 2>/dev/null; then
			[ "$2" != suggest ] || exit 3
		else
			[ "$2" = suggest ] || exit 4
		fi
		echo verified`
	for _, mode := range []string{"suggest", "full-auto", "yolo"} {
		args := append([]string{"sandbox"}, policy.launchArgs(mode, "never")...)
		args = append(args, "--", "/bin/sh", "-c", probe, "sh", denied, mode)
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = project
		cmd.Env = []string{"HOME=" + root, "CODEX_HOME=" + root, "PATH=/usr/bin:/bin"}
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != "verified" {
			return fmt.Errorf("cannot confirm native filesystem permissions for %s", mode)
		}
	}
	return nil
}
