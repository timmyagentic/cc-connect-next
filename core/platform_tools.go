package core

import (
	"context"
	"path/filepath"
	"strings"
)

// PlatformToolSessionSpec describes the verified external CLI tool environment,
// minimal on-demand session guidance, and capability-manifest metadata for the
// exact receiving Platform instance (for example, a specific bot binding).
type PlatformToolSessionSpec struct {
	// Env contains session-scoped environment variables injected into the Agent
	// subprocess. Later entries override inherited host environment variables.
	Env []string
	// PathDirs lists absolute binary directories prepended to PATH inside the
	// Agent subprocess so tools work identically under terminals and daemons.
	PathDirs []string
	// PromptBrief is a concise, single-block (no blank lines) instruction
	// prepended once per new session alongside the capability brief.
	PromptBrief string
	// Tools lists truthful capability-manifest tool entries for this platform.
	Tools []AgentToolCapability
}

// PlatformToolRuntime resolves external platform CLI tool state for the exact
// receiving Platform instance. Implementations must be concurrency-safe and
// avoid invoking subprocesses on every chat message.
type PlatformToolRuntime interface {
	ResolvePlatformTools(ctx context.Context, p Platform) PlatformToolSessionSpec
}

// PlatformToolDoctorProvider optionally exposes sanitized, platform-scoped
// read-only health checks for external platform tools to in-chat /doctor.
type PlatformToolDoctorProvider interface {
	DoctorChecksForPlatform(ctx context.Context, p Platform) []DoctorCheckResult
}

func platformToolBindingKey(p Platform) string {
	if p == nil {
		return ""
	}
	if binding, ok := p.(PlatformBinding); ok {
		if id := strings.TrimSpace(binding.RuntimeBindingID()); id != "" {
			return p.Name() + ":" + id
		}
	}
	return p.Name()
}

func platformToolEnvFingerprint(spec PlatformToolSessionSpec) string {
	var b strings.Builder
	for _, entry := range spec.Env {
		b.WriteString("E:")
		b.WriteString(entry)
		b.WriteByte(0)
	}
	for _, dir := range spec.PathDirs {
		b.WriteString("P:")
		b.WriteString(dir)
		b.WriteByte(0)
	}
	b.WriteString("B:")
	b.WriteString(spec.PromptBrief)
	return b.String()
}

func (e *Engine) interactiveStateMatchesPlatformBindingLocked(state *interactiveState, p Platform) bool {
	if e.platformTools == nil {
		return true
	}
	if state == nil {
		return false
	}
	have := state.toolBindingKey
	if have == "" && state.agentSession == nil && state.platform != nil {
		have = platformToolBindingKey(state.platform)
	}
	return have == platformToolBindingKey(p)
}

func mergeSessionPath(exeDir string, extraDirs []string, currentPath string) string {
	seen := make(map[string]struct{})
	var parts []string
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		parts = append(parts, clean)
	}
	add(exeDir)
	for _, d := range extraDirs {
		add(d)
	}
	for _, d := range filepath.SplitList(currentPath) {
		add(d)
	}
	return strings.Join(parts, string(filepath.ListSeparator))
}

// SetPlatformToolRuntime wires an optional external-tool runtime scoped to the
// exact receiving platform instance. Must be called before Start.
func (e *Engine) SetPlatformToolRuntime(rt PlatformToolRuntime) {
	e.platformTools = rt
}

// SetUpdatePreflightFunc registers a read-only dependency preflight checked
// before in-chat upgrades drain or replace the running service.
func (e *Engine) SetUpdatePreflightFunc(fn func(context.Context) error) {
	e.updatePreflight = fn
}

func (e *Engine) resolvePlatformTools(p Platform) PlatformToolSessionSpec {
	if e.platformTools == nil {
		return PlatformToolSessionSpec{}
	}
	ctx := e.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return e.platformTools.ResolvePlatformTools(ctx, p)
}

func (e *Engine) platformToolDoctorChecks(ctx context.Context, p Platform) []DoctorCheckResult {
	if e.platformTools == nil {
		return nil
	}
	provider, ok := e.platformTools.(PlatformToolDoctorProvider)
	if !ok {
		return nil
	}
	return provider.DoctorChecksForPlatform(ctx, p)
}

func (e *Engine) uniquePlatformForSessionKey(sessionKey string) Platform {
	prefix, _, _ := strings.Cut(sessionKey, ":")
	if prefix == "" {
		return nil
	}
	var matched Platform
	for _, p := range e.platforms {
		if p.Name() == prefix {
			if matched != nil {
				return nil
			}
			matched = p
		}
	}
	return matched
}
