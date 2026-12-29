package codex

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/privacyguard"
	"github.com/timmyagentic/codex-on-lark/internal/processgroup"
)

// ManagementBotChecks probes only local CLI metadata. Never start an Agent
// session: that can write provider credentials or start a model turn. Remote
// app servers, wrapper arguments and provider-specific auth are not equivalent
// to a local Codex login and must not inherit its status.
func (a *Agent) ManagementBotChecks(ctx context.Context) []core.ManagementBotCheck {
	a.mu.RLock()
	command, dir, home := a.cmd, a.workDir, a.codexHome
	unsupported := len(a.cliExtraArgs) != 0 || (a.backend == "app_server" && normalizeAppServerURL(a.appServerURL) != "stdio://")
	extra := append([]string(nil), a.configEnv...)
	provider := a.GetActiveProvider() != nil
	a.mu.RUnlock()
	runtimeCheck := core.ManagementBotCheck{ID: "codex_runtime", State: "unknown", Detail: "unsupported", Remediation: "check_runtime"}
	login := core.ManagementBotCheck{ID: "codex_login", State: "unknown", Detail: "unsupported", Remediation: "check_login"}
	if unsupported {
		return []core.ManagementBotCheck{runtimeCheck, login}
	}
	if home != "" {
		extra = append(extra, "CODEX_HOME="+home)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	privacy := privacyguard.Active()
	bin, err := resolveCodexRuntime(ctx, command, privacy)
	probe := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = dir
		cmd.Env = core.MergeEnv(os.Environ(), extra)
		processgroup.Prepare(cmd)
		cmd.Cancel = func() error { return processgroup.Kill(cmd) }
		cmd.WaitDelay = time.Second
		return cmd
	}
	if err == nil {
		if privacy {
			err = checkPrivacyRuntime(ctx, bin, dir, extra)
		} else {
			var output []byte
			output, err = probe("--version").Output()
			// A generic executable returning zero is not evidence of Codex.
			version, ok := strings.CutPrefix(strings.TrimSpace(string(output)), "codex-cli ")
			if err == nil && (!ok || !semver.IsValid("v"+version)) {
				return []core.ManagementBotCheck{runtimeCheck, login}
			}
		}
	}
	if err != nil {
		runtimeCheck.State, runtimeCheck.Detail = "error", "runtime_unavailable"
		if ctx.Err() != nil {
			runtimeCheck.State, runtimeCheck.Detail = "unknown", "timeout"
		}
		return []core.ManagementBotCheck{runtimeCheck, {ID: "codex_login", State: "skipped"}}
	}
	runtimeCheck = core.ManagementBotCheck{ID: "codex_runtime", State: "ok"}
	if !provider {
		// Leave stdout and stderr unset so account details are discarded.
		if err := probe("login", "status").Run(); err == nil {
			login = core.ManagementBotCheck{ID: "codex_login", State: "ok"}
		} else if ctx.Err() != nil {
			login.Detail = "timeout"
		} else {
			login.State, login.Detail = "error", "login_failed"
		}
	}
	return []core.ManagementBotCheck{runtimeCheck, login}
}
