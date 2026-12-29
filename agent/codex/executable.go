package codex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/privacyguard"
)

const (
	modernCodexLayout = "Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"
	legacyCodexLayout = "Contents/Resources/codex"
)

func desktopApplications() []string {
	apps := []string{"/Applications/Codex.app", "/Applications/ChatGPT.app"}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		apps = append(apps, filepath.Join(home, "Applications/Codex.app"), filepath.Join(home, "Applications/ChatGPT.app"))
	}
	return apps
}

func resolveCodexExecutable(command string) (string, error) {
	return resolveCodexRuntime(context.Background(), command, privacyguard.Active())
}

func resolveCodexRuntime(ctx context.Context, command string, privacy bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return findCodexExecutable(command, runtime.GOOS, desktopApplications(), func(bin string) error {
		return verifyDesktopCodex(ctx, bin, privacy)
	})
}

// Explicit commands (including "codex") must resolve as configured. Only
// automatic discovery tries another installation, and only before sign-in.
func findCodexExecutable(command, goos string, applications []string, verify func(string) error) (string, error) {
	var desktopErr error
	if command == "" && goos == "darwin" {
		for _, app := range applications {
			for _, layout := range []string{modernCodexLayout, legacyCodexLayout} {
				path, err := exec.LookPath(filepath.Join(app, layout))
				if err != nil {
					continue
				}
				if err := verify(path); err == nil {
					return path, nil
				} else if desktopErr == nil {
					desktopErr = err
				}
			}
		}
	}
	if command == "" {
		command = "codex"
	}
	path, err := exec.LookPath(command)
	if err != nil {
		if desktopErr != nil && errors.Is(err, exec.ErrNotFound) {
			return "", desktopErr
		}
		return "", err
	}
	if goos == "darwin" {
		if native := desktopCodexBinary(path, applications); native != "" {
			if err := verify(native); err != nil {
				return "", err
			}
			return native, nil
		}
	}
	return path, nil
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
		launcher := filepath.Join(app, "Contents/Resources/codex-cli/bin/codex")
		legacy := filepath.Join(app, legacyCodexLayout)
		// A known bundle path must still go through signature checks if
		// the app is replaced with a symlink between turns.
		switch {
		case path == bin || path == launcher || resolved == bin || resolved == launcher:
			return bin
		case path == legacy || resolved == legacy:
			return legacy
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
	// Never let diagnostics execute a rejected path after an app update.
	return ""
}

func (a *Agent) CLIDisplayName() string { return "Codex" }

// CheckFirstUse checks the default local Codex installation before a QR code
// is issued. No model turn is needed and login output stays private.
func (a *Agent) CheckFirstUse(ctx context.Context, privacy bool) error {
	a.mu.RLock()
	command, dir := a.cmd, a.workDir
	a.mu.RUnlock()
	bin, err := resolveCodexRuntime(ctx, command, privacy)
	if err != nil {
		return err
	}
	if privacy && runtime.GOOS == "darwin" {
		if err := checkPrivacyRuntime(ctx, bin, dir, nil); err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, bin, "login", "status")
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if runtime.GOOS == "darwin" && errors.As(err, &exit) && exit.ExitCode() == 1 &&
			bin == desktopCodexBinary(bin, desktopApplications()) {
			return core.WrapAuthenticationRequired(err)
		}
		return fmt.Errorf("codex login status: %w", err)
	}
	return nil
}
