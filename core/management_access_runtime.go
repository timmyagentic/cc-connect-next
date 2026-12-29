package core

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
)

// ErrAccessRestartRequired is safe to expose: no user, binding or config data.
var ErrAccessRestartRequired = errors.New("access changes require a service restart; bot access lists and project permissions must take effect together")

// CheckAccessReload prevents a new project policy from being enforced against
// the previous set of platform filters. Unrelated reloads remain possible.
func (e *Engine) CheckAccessReload(saved AccessProject) error {
	if e == nil || e.name != saved.Name || (e.projectAccessChanged(saved) && e.botAccessChanged(saved.Bots)) {
		return ErrAccessRestartRequired
	}
	return nil
}

// Recompute from the running engine on every read and after every save. An
// admin-only PATCH must not hide an earlier, unapplied allow-list change.
func (m *ManagementServer) markPendingAccess(snapshot *AccessSnapshot, target string) {
	m.mu.RLock()
	engines := maps.Clone(m.engines)
	m.mu.RUnlock()
	for i := range snapshot.Projects {
		project := &snapshot.Projects[i]
		e := engines[project.Name]
		restart := e == nil || e.name != project.Name || e.botAccessChanged(project.Bots)
		if !restart && project.Mode != "" {
			if agent, ok := e.agent.(interface{ GetMode() string }); ok {
				restart = agent.GetMode() != project.Mode
			}
		}
		project.RestartRequired = restart
		project.ReloadRequired = !restart && e.projectAccessChanged(*project)
		if target == "" || target == project.Name {
			snapshot.RestartRequired = snapshot.RestartRequired || restart
			snapshot.ReloadRequired = snapshot.ReloadRequired || project.ReloadRequired
		}
	}
	if snapshot.RestartRequired {
		snapshot.ReloadRequired = false
	}
}

// Compare both sides of the join. A missing, retired, duplicate or unidentified
// binding is not evidence of equivalence. Bridges are not configured bots.
func (e *Engine) botAccessChanged(saved []AccessBot) bool {
	e.platformLifecycleMu.Lock()
	platforms := slices.Clone(e.platforms)
	e.platformLifecycleMu.Unlock()
	type key struct{ kind, fingerprint string }
	remaining := make(map[key]AccessBot, len(saved))
	for _, bot := range saved {
		k := key{bot.Type, bot.BindingFingerprint}
		if _, dup := remaining[k]; dup || k.fingerprint == "" || k.kind == "" {
			return true
		}
		remaining[k] = bot
	}
	for _, p := range platforms {
		if _, ok := p.(*BridgePlatform); ok {
			continue
		}
		binding, ok := p.(PlatformBinding)
		provider, known := p.(interface{ ManagementBotPolicy() ManagementBotPolicy })
		if !ok || !known {
			return true
		}
		k := key{p.Name(), BindingFingerprint(binding.RuntimeBindingID())}
		bot, found := remaining[k]
		if !found {
			return true
		}
		active := provider.ManagementBotPolicy()
		if !sameAllowList(active.AllowFrom, bot.AllowFrom) || !sameAllowList(active.AllowChat, bot.AllowChat) || active.GroupOnly != bot.GroupOnly {
			return true
		}
		delete(remaining, k)
	}
	return len(remaining) != 0
}

func sameAllowList(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	openA, openB := a == "" || a == "*", b == "" || b == "*"
	if openA || openB {
		return openA == openB
	}
	return maps.Equal(accessIDSet(strings.Split(a, ",")), accessIDSet(strings.Split(b, ",")))
}

func accessIDSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[strings.ToLower(strings.TrimSpace(id))] = true
	}
	return set
}

func (e *Engine) projectAccessChanged(saved AccessProject) bool {
	e.userRolesMu.RLock()
	defer e.userRolesMu.RUnlock()
	if e.adminFrom != strings.TrimSpace(saved.AdminFrom) || !maps.Equal(e.disabledCmds, resolveDisabledCmds(saved.DisabledCommands)) {
		return true
	}
	current, users := e.userRoles, saved.Users
	if current == nil || users == nil {
		return (current == nil) != (users == nil)
	}
	current.mu.RLock()
	defer current.mu.RUnlock()
	fallback := users.DefaultRole
	if fallback == "" {
		fallback = "member"
	}
	if current.defaultRole != fallback || len(current.roles) != len(users.Roles) {
		return true
	}
	for _, entry := range current.roles {
		role, ok := users.Roles[entry.roleName]
		if !ok {
			return true
		}
		// Role IDs, unlike the comma-separated bot lists, are not trimmed by Configure.
		ids := make(map[string]bool, len(role.UserIDs))
		for _, id := range role.UserIDs {
			ids[strings.ToLower(id)] = true
		}
		if entry.wildcard != ids["*"] {
			return true
		}
		delete(ids, "*")
		active := current.roleMap[entry.roleName]
		if !maps.Equal(entry.userIDs, ids) || !maps.Equal(active.DisabledCmds, resolveDisabledCmds(role.DisabledCommands)) {
			return true
		}
		limit := active.RateLimitCfg
		if (limit == nil) != (role.RateLimit == nil) {
			return true
		}
		if limit != nil && (limit.MaxMessages != role.RateLimit.MaxMessages || limit.Window/time.Second != time.Duration(role.RateLimit.WindowSecs)) {
			return true
		}
	}
	return false
}
