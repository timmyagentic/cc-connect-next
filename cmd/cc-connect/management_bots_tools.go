package main

import (
	"context"
	"time"

	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/larkcli"
)

// Bot profile resolution keys on app ID. Do not certify a different domain's
// profile when a project has duplicate app IDs, even across different domains.
func (r *projectLarkCLIRuntime) managementBinding(platform, appID string) (larkBotBinding, bool) {
	binding, ok := r.byAppID[appID]
	if !ok || binding.PlatformType != platform || appID == "" {
		return larkBotBinding{}, false
	}
	for _, other := range r.bindings {
		if other.AppID == appID && other.PlatformIndex != binding.PlatformIndex {
			return larkBotBinding{}, false
		}
	}
	return binding, true
}

// An unpinned profile is a real configuration, distinct from an unknown
// binding. Keep comparison keys internal even though they contain no raw name.
func managementProfileKey(profile string) string {
	return core.BindingFingerprint("profile\x00" + profile)
}

// BotToolsBindingKey reads the immutable startup pin, not a cached whoami
// result: a later setup can change the saved pin without changing this process.
func (r *projectLarkCLIRuntime) BotToolsBindingKey(project, platform, appID string) string {
	binding, ok := r.managementBinding(platform, appID)
	if !ok || r.projectName != project {
		return ""
	}
	return managementProfileKey(binding.ConfiguredProfile)
}

// CachedBotToolsState only reads the existing runtime cache. In particular,
// listing the directory never causes a subprocess, network lookup or refresh.
func (r *projectLarkCLIRuntime) CachedBotToolsState(platform, appID string) string {
	binding, ok := r.managementBinding(platform, appID)
	if !ok {
		return "unknown"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	probe := r.probeResult
	if !r.probeCached || r.now().Sub(r.probeAt) >= r.effectiveTTL(probe.Status == larkcli.StatusReady) {
		return "unknown"
	}
	if probe.Status != larkcli.StatusReady {
		if probe.Status == larkcli.StatusTimeout {
			return "unknown"
		}
		return "unavailable"
	}
	cached, ok := r.profiles[probe.BinaryPath+"\x00"+appID+"\x00"+binding.ConfiguredProfile]
	if !ok || r.now().Sub(cached.checkedAt) >= r.effectiveTTL(cached.resolution.Status == larkcli.ProfileReady) {
		return "unknown"
	}
	if cached.resolution.Status != larkcli.ProfileReady || cached.resolution.AppID != appID {
		return "unavailable"
	}
	return "ready"
}

// Reuse setup verify-tools' read-only Probe and ResolveVerifiedProfile paths
// through the runtime; bypass cached results only for an explicit diagnosis.
func managementToolChecks(ctx context.Context, bot core.ManagementBot, rt *projectLarkCLIRuntime, proc larkcli.Process) []core.ManagementBotCheck {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if rt == nil {
		rt = &projectLarkCLIRuntime{proc: proc, now: time.Now}
	}
	cli := core.ManagementBotCheck{ID: "lark_cli", State: "ok"}
	skills := core.ManagementBotCheck{ID: "lark_skills", State: "skipped"}
	identity := core.ManagementBotCheck{ID: "lark_identity", State: "skipped"}
	probe := rt.probe(ctx, true)
	switch probe.Status {
	case larkcli.StatusReady:
		skills.State = "ok"
	case larkcli.StatusTimeout:
		cli.State, cli.Detail, cli.Remediation = "unknown", "timeout", "check_tools"
	case larkcli.StatusOutdated:
		skills.State, skills.Detail, skills.Remediation = "error", "outdated", "check_tools"
	case larkcli.StatusBroken:
		if probe.Version != "" {
			skills.State, skills.Detail, skills.Remediation = "error", "broken", "check_tools"
		} else {
			cli.State, cli.Detail, cli.Remediation = "error", "broken", "check_tools"
		}
	case larkcli.StatusMissing:
		cli.State, cli.Detail, cli.Remediation = "error", "missing", "check_tools"
	default:
		cli.State = "unknown"
	}
	if probe.Status == larkcli.StatusReady {
		binding, ok := rt.managementBinding(bot.Platform, bot.AppID)
		if !ok || rt.projectName != bot.Project {
			identity.State, identity.Detail, identity.Remediation = "unknown", "not_configured", "check_profile"
		} else {
			res := rt.resolveProfile(ctx, probe.BinaryPath, binding, true)
			switch {
			case ctx.Err() != nil:
				identity.State, identity.Detail, identity.Remediation = "unknown", "timeout", "check_profile"
			case res.Status == larkcli.ProfileReady && res.AppID == bot.AppID:
				identity.State = "ok"
			default:
				identity.State, identity.Detail, identity.Remediation = "error", string(res.Status), "check_profile"
			}
		}
	}
	if bot.ToolsPending {
		// Probe only the live identity. A pass cannot certify its replacement;
		// retain failures and skipped probes while suggesting the next step.
		if identity.State == "ok" {
			identity.State = "warning"
		}
		identity.Detail, identity.Remediation = "profile_pending", "restart_service"
	}
	return []core.ManagementBotCheck{cli, skills, identity}
}
