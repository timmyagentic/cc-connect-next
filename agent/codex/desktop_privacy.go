package codex

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
)

// CheckSetupCompatibility runs before first-use registration, when the default
// macOS policy has not yet been initialized. Session launch checks again.
func (a *Agent) CheckSetupCompatibility(ctx context.Context) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	a.mu.RLock()
	command, dir := a.cmd, a.workDir
	env := append([]string(nil), a.configEnv...)
	if a.codexHome != "" {
		env = append(env, "CODEX_HOME="+a.codexHome)
	}
	a.mu.RUnlock()
	bin, err := resolveCodexExecutable(command)
	if err != nil {
		return fmt.Errorf("codex: resolve setup executable: %w", err)
	}
	return checkPrivacyRuntime(ctx, bin, dir, env)
}

// Only this bundled build has passed the native privacy enforcement suite.
// A prerelease version string from an arbitrary executable is not sufficient.
func desktopPrivacyCandidate(bin, version string) bool {
	if version != "codex-cli 0.180.0-alpha.5.1" {
		return false
	}
	for _, app := range desktopApplications {
		if bin == filepath.Join(app, desktopCodexLayout) {
			return true
		}
	}
	return false
}

// Reverify if a desktop update replaces the executable. Avoid a full signature
// scan of the bundled binary on every turn of an exec session.
var verifiedDesktop struct {
	sync.Mutex
	file os.FileInfo
}

func checkDesktopPrivacy(ctx context.Context, bin string) error {
	verifiedDesktop.Lock()
	defer verifiedDesktop.Unlock()
	info, err := os.Stat(bin)
	if err != nil {
		return fmt.Errorf("codex macOS privacy: inspect desktop CLI: %w", err)
	}
	if prev := verifiedDesktop.file; prev != nil && os.SameFile(prev, info) && prev.Size() == info.Size() && prev.ModTime().Equal(info.ModTime()) {
		return nil
	}
	const requirement = `anchor apple generic and identifier "codex" and certificate leaf[subject.OU] = "2DC432GLL2"`
	verify := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", "-R="+requirement, bin)
	if err := verify.Run(); err != nil {
		return fmt.Errorf("codex macOS privacy: verify desktop CLI signature: %w", err)
	}
	verifiedDesktop.file = info
	return nil
}
