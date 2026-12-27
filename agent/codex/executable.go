package codex

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
)

const modernCodexLayout = "Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"

var desktopApplications = []string{"/Applications/ChatGPT.app", "/Applications/Codex.app"}

// An empty command enables discovery. Explicit commands (including "codex")
// must resolve as configured; a typo must not select a different installation.
func resolveCodexExecutable(command string) (string, error) {
	return findCodexExecutable(command, runtime.GOOS, desktopApplications)
}

func findCodexExecutable(command, goos string, applications []string) (string, error) {
	name := command
	if name == "" {
		name = "codex"
	}
	path, err := exec.LookPath(name)
	if err == nil && goos == "darwin" {
		if native := desktopCodexBinary(path, applications); native != "" {
			return exec.LookPath(native)
		}
	}
	// Only an absent implicit command permits fallback. Preserve ErrDot.
	if command != "" || goos != "darwin" || !errors.Is(err, exec.ErrNotFound) {
		return path, err
	}
	for _, application := range applications {
		for _, layout := range []string{modernCodexLayout, "Contents/Resources/codex"} {
			if path, err := exec.LookPath(filepath.Join(application, layout)); err == nil {
				return path, nil
			}
		}
	}
	return "", err
}

// PATH can point at the desktop shell launcher or a symlink. Use the same
// native executable for signature checks, login status and session startup.
func desktopCodexBinary(path string, applications []string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	for _, app := range applications {
		bin := filepath.Join(app, modernCodexLayout)
		if resolved == bin || resolved == filepath.Join(app, "Contents/Resources/codex-cli/bin/codex") {
			return bin
		}
	}
	return ""
}

// The doctor uses the same executable as turns and metadata queries.
func (a *Agent) CLIBinaryName() string {
	a.mu.RLock()
	command := a.cmd
	a.mu.RUnlock()
	if path, err := resolveCodexExecutable(command); err == nil {
		return path
	}
	if command != "" {
		return command
	}
	return "codex"
}

func (a *Agent) CLIDisplayName() string { return "Codex" }

// CheckFirstUse checks the default local Codex installation before a QR code
// is issued. No model turn is needed and login output stays private.
func (a *Agent) CheckFirstUse(ctx context.Context, privacy bool) error {
	bin, dir := a.CLIBinaryName(), a.GetWorkDir()
	if privacy && runtime.GOOS == "darwin" {
		if err := checkPrivacyRuntime(ctx, bin, dir, nil); err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, bin, "login", "status")
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("codex login status: %w", err)
	}
	return nil
}
