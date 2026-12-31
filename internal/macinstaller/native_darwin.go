//go:build darwin

package macinstaller

import (
	"context"
	"debug/macho"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/timmyagentic/codex-on-lark/daemon"
	"golang.org/x/sys/unix"
)

const requirement = `anchor apple generic and identifier "com.timmyagentic.codex-on-lark" and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = "4356B4HF9R"`

func HostArchitecture() (string, error) {
	// GOARCH describes the helper process; hw.optional.arm64 also distinguishes
	// translated Intel execution on a physical Apple silicon host.
	if runtime.GOARCH == "arm64" {
		return "arm64", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, e := exec.CommandContext(ctx, "/usr/sbin/sysctl", "-in", "hw.optional.arm64").Output()
	if e == nil && strings.TrimSpace(string(b)) == "1" {
		return "arm64", nil
	}
	if runtime.GOARCH == "amd64" {
		return "amd64", nil
	}
	return "", errors.New("unsupported Mac architecture")
}

func VerifyRuntime(ctx context.Context, path, version, arch string) error {
	f, e := macho.Open(path)
	if e != nil {
		return errors.New("not a native Mach-O executable")
	}
	cpu := f.Cpu
	typ := f.Type
	_ = f.Close()
	if typ != macho.TypeExec || (arch == "arm64" && cpu != macho.CpuArm64) || (arch == "amd64" && cpu != macho.CpuAmd64) {
		return errors.New("unexpected runtime architecture")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	run := func(args ...string) (string, error) {
		b, e := exec.CommandContext(ctx, "/usr/bin/codesign", args...).CombinedOutput()
		return string(b), e
	}
	if _, e = run("--verify", "--strict", "--all-architectures", "-R", "="+requirement, path); e != nil {
		return errors.New("runtime signature does not match the official Developer ID")
	}
	details, e := run("--display", "--verbose=4", path)
	if e != nil || !strings.Contains(details, "Identifier=com.timmyagentic.codex-on-lark\n") || !strings.Contains(details, "TeamIdentifier=4356B4HF9R\n") || !strings.Contains(details, "(runtime)") || !strings.Contains(details, "Timestamp=") || !strings.Contains(details, "Info.plist entries=") {
		return errors.New("runtime signature metadata is incomplete")
	}
	ent, e := run("--display", "--entitlements", "-", "--xml", path)
	if e != nil || !strings.Contains(ent, "<key>com.apple.security.automation.apple-events</key><true/>") { // codesign may insert whitespace
		compact := strings.NewReplacer("\n", "", "\r", "", "\t", "", " ", "").Replace(ent)
		if e != nil || !strings.Contains(compact, "<key>com.apple.security.automation.apple-events</key><true/>") {
			return errors.New("runtime Apple Events entitlement missing")
		}
	}
	dr, e := run("--display", "-r-", path)
	if e != nil || !strings.Contains(dr, "designated =>") || !strings.Contains(dr, "anchor apple generic") || !strings.Contains(dr, "4356B4HF9R") || !strings.Contains(dr, "com.timmyagentic.codex-on-lark") || strings.Contains(dr, "cdhash") {
		return errors.New("runtime designated requirement is not stable")
	}
	// Execute only the verified architecture when it is the native host payload.
	b, e := exec.CommandContext(ctx, path, "--version").Output()
	if e != nil || strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0]) != "codex-on-lark "+version {
		return errors.New("runtime version does not match the requested release")
	}
	return nil
}

// ProbeExisting examines only conventional installation/service locations, not
// arbitrary home folders or contents of existing configuration.
func ProbeExisting(home string) ([]string, error) {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) error {
		if p == "" || seen[p] {
			return nil
		}
		_, e := os.Lstat(p)
		if e == nil {
			paths = append(paths, p)
			seen[p] = true
			return nil
		}
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		return e
	}
	for _, base := range []string{".codex-on-lark", ".cc-connect-next", ".cc-connect"} {
		if e := add(filepath.Join(home, base)); e != nil {
			return nil, e
		}
	}
	for _, label := range []string{"com.timmyagentic.codex-on-lark.service", "com.cc-connect-next.service", "com.cc-connect.service"} {
		for _, dir := range []string{filepath.Join(home, "Library", "LaunchAgents"), "/Library/LaunchAgents", "/Library/LaunchDaemons"} {
			if e := add(filepath.Join(dir, label+".plist")); e != nil {
				return nil, e
			}
		}
	}
	dirs := []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".volta", "bin"), filepath.Join(home, ".npm-global", "bin"), filepath.Join(home, ".fnm", "current", "bin"), filepath.Join(home, ".asdf", "shims"), filepath.Join(home, ".nodenv", "shims"), "/usr/local/bin", "/opt/homebrew/bin"}
	bins, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin"))
	dirs = append(dirs, bins...)
	dirs = append(dirs, filepath.SplitList(os.Getenv("PATH"))...)
	if p := os.Getenv("NPM_CONFIG_PREFIX"); p != "" {
		dirs = append(dirs, filepath.Join(p, "bin"))
	}
	if p := os.Getenv("NVM_BIN"); p != "" {
		dirs = append(dirs, p)
	}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, name := range []string{"codex-on-lark", "cc-connect-next", "cc-connect"} {
			if e := add(filepath.Join(dir, name)); e != nil {
				return nil, e
			}
		}
	}
	manager, e := daemon.NewManager()
	if e != nil {
		return paths, e
	}
	st, e := manager.Status()
	if e != nil {
		return paths, e
	}
	if st.Installed {
		paths = append(paths, "launchd:registered")
	}
	// Original CC Connect can be loaded without a remaining plist. Do not add a
	// competing consumer just because its registration metadata is missing.
	for _, domain := range []string{fmt.Sprintf("gui/%d", os.Getuid()), fmt.Sprintf("user/%d", os.Getuid()), "system"} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		e := exec.CommandContext(ctx, "/bin/launchctl", "print", domain+"/com.cc-connect.service").Run()
		cancel()
		if e == nil {
			paths = append(paths, "launchd:"+domain+"/com.cc-connect.service")
		}
	}
	return paths, nil
}

func publishDirectory(from, to string) error { return unix.RenamexNp(from, to, unix.RENAME_EXCL) }
