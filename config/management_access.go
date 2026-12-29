package config

import (
	"bytes"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/timmyagentic/codex-on-lark/core"
)

// ReadManagementAccess never expands a secret into a response or into a file
// that will be written back. Only the application identity is resolved, and
// only its fingerprint is exposed. Indirect ACLs remain configuration-owned.
func ReadManagementAccess() (*core.AccessSnapshot, error) {
	configMu.Lock()
	defer configMu.Unlock()
	data, err := os.ReadFile(ConfigPath)
	if err != nil {
		return nil, err
	}
	_, snapshot, err := decodeAccess(data)
	return snapshot, err
}

func decodeAccess(data []byte) (*Config, *core.AccessSnapshot, error) {
	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, nil, core.ErrAccessLayout
	}
	snapshot := &core.AccessSnapshot{
		Revision: core.BindingFingerprint(string(data)),
		Projects: make([]core.AccessProject, 0, len(cfg.Projects)),
	}
	names := make(map[string]int)
	for _, p := range cfg.Projects {
		names[p.Name]++
	}
	for _, p := range cfg.Projects {
		project := ManagementAccessProject(p)
		if names[p.Name] != 1 || p.Name == "" || envPlaceholderPattern.MatchString(p.Name) {
			project.Editable = false
			for i := range project.Bots {
				project.Bots[i].Editable = false
			}
		}
		snapshot.Projects = append(snapshot.Projects, project)
	}
	return &cfg, snapshot, nil
}

// ManagementAccessProject projects one project for the editor or reload preflight.
func ManagementAccessProject(p ProjectConfig) core.AccessProject {
	project := core.AccessProject{Name: p.Name, Editable: IsSupportedAgentType(p.Agent.Type),
		Bots: make([]core.AccessBot, 0, len(p.Platforms)), AdminFrom: strings.TrimSpace(p.AdminFrom),
		DisabledCommands: append([]string{}, p.DisabledCommands...), Mode: stringOption(p.Agent.Options["mode"]),
		Users: accessUsers(p.Users),
	}
	for _, option := range core.AgentConfigOptions(p.Agent.Type) {
		if option.Key == "mode" {
			project.Modes = option.Values
			if project.Mode == "" {
				project.Mode = option.Default
			}
		}
	}
	if indirectAccess(project.AdminFrom, project.Mode) || indirectAccess(project.DisabledCommands...) || indirectRoles(project.Users) {
		project.Editable = false
	}
	type key struct{ kind, fingerprint string }
	counts := make(map[key]int)
	for _, platform := range p.Platforms {
		opts := platform.Options
		appID := resolveEnvPlaceholders(stringOption(opts["app_id"]))
		if appID == PlaceholderFeishuAppID || strings.TrimSpace(appID) == "" {
			appID = ""
		}
		groupOnly, _ := opts["group_only"].(bool)
		bot := core.AccessBot{Type: platform.Type, BindingFingerprint: core.BindingFingerprint(appID),
			AllowFrom: strings.TrimSpace(stringOption(opts["allow_from"])), AllowChat: strings.TrimSpace(stringOption(opts["allow_chat"])), GroupOnly: groupOnly}
		counts[key{bot.Type, bot.BindingFingerprint}]++
		project.Bots = append(project.Bots, bot)
	}
	for i := range project.Bots {
		b := &project.Bots[i]
		b.Editable = b.BindingFingerprint != "" && counts[key{b.Type, b.BindingFingerprint}] == 1 &&
			IsSupportedPlatformType(b.Type) && !indirectAccess(b.AllowFrom, b.AllowChat, p.AdminFrom)
	}
	return project
}

func indirectAccess(values ...string) bool {
	return slices.ContainsFunc(values, envPlaceholderPattern.MatchString)
}

func indirectRoles(users *core.AccessUsers) bool {
	if users == nil {
		return false
	}
	for _, role := range users.Roles {
		if indirectAccess(role.UserIDs...) || indirectAccess(role.DisabledCommands...) {
			return true
		}
	}
	return indirectAccess(users.DefaultRole)
}

func accessUsers(users *UsersConfig) *core.AccessUsers {
	if users == nil {
		return nil
	}
	// Keep the implicit fallback implicit. A role named member need not exist;
	// unmatched users may instead fall through to wildcard or project rules.
	result := &core.AccessUsers{DefaultRole: users.DefaultRole, Roles: make(map[string]core.AccessRole)}
	for name, role := range users.Roles {
		r := core.AccessRole{UserIDs: append([]string{}, role.UserIDs...), DisabledCommands: append([]string{}, role.DisabledCommands...)}
		if limit := role.RateLimit; limit != nil {
			r.RateLimit = &core.AccessRateLimit{MaxMessages: 20, WindowSecs: 60}
			if limit.MaxMessages != nil {
				r.RateLimit.MaxMessages = *limit.MaxMessages
			}
			if limit.WindowSecs != nil {
				r.RateLimit.WindowSecs = *limit.WindowSecs
			}
		}
		result.Roles[name] = r
	}
	return result
}

// SaveManagementAccess serializes with all config writers, re-resolves the
// exact target against the submitted revision, then commits all edits or none.
func SaveManagementAccess(update core.AccessUpdate) (*core.AccessSnapshot, error) {
	configMu.Lock()
	defer configMu.Unlock()
	data, err := os.ReadFile(ConfigPath)
	if err != nil {
		return nil, err
	}
	if update.Revision == "" || update.Revision != core.BindingFingerprint(string(data)) {
		return nil, core.ErrAccessConflict
	}
	cfg, snapshot, err := decodeAccess(data)
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(snapshot.Projects, func(p core.AccessProject) bool { return p.Name == update.Project })
	if idx < 0 {
		return nil, core.ErrAccessBinding
	}
	bot, err := applyAccess(&cfg.Projects[idx], snapshot.Projects[idx], update)
	if err != nil {
		return nil, err
	}
	candidate, err := patchAccess(data, idx, bot, cfg.Projects[idx], update)
	if err != nil {
		return nil, err
	}
	// Never trust a textual match alone. Reject unfamiliar TOML layouts that
	// failed to edit exactly the intended binding or changed another value.
	actual, result, err := decodeAccess(candidate)
	if err != nil || !reflect.DeepEqual(actual, cfg) {
		return nil, core.ErrAccessLayout
	}
	current, err := os.ReadFile(ConfigPath)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(data, current) {
		return nil, core.ErrAccessConflict
	}
	if err := core.AtomicWriteFile(ConfigPath, candidate, 0600); err != nil {
		return nil, err
	}
	result.RestartRequired = update.Bot != nil || update.Mode != nil
	result.ReloadRequired = !result.RestartRequired
	return result, nil
}

func applyAccess(p *ProjectConfig, before core.AccessProject, u core.AccessUpdate) (int, error) {
	projectChange := u.AdminFrom != nil || u.DisabledCommands != nil || u.Users != nil || u.Mode != nil
	if projectChange && !before.Editable {
		return -1, core.ErrAccessBinding
	}
	if !projectChange && u.Bot == nil {
		return -1, core.ErrAccessInvalid
	}
	idx := -1
	if b := u.Bot; b != nil {
		idx = slices.IndexFunc(before.Bots, func(bot core.AccessBot) bool {
			return bot.Editable && bot.Type == b.Type && bot.BindingFingerprint == b.BindingFingerprint
		})
		if idx < 0 {
			return -1, core.ErrAccessBinding
		}
		if b.AllowFrom == nil && b.AllowChat == nil {
			return -1, core.ErrAccessInvalid
		}
		for key, field := range map[string]*string{"allow_from": b.AllowFrom, "allow_chat": b.AllowChat} {
			if field == nil {
				continue
			}
			value, ok := accessList(*field, key == "allow_chat")
			if !ok {
				return -1, core.ErrAccessInvalid
			}
			if (value == "" || value == "*") && !slices.Contains(u.ConfirmRisks, key) {
				return -1, core.ErrAccessConfirm
			}
			p.Platforms[idx].Options[key] = value
		}
	}
	if u.AdminFrom != nil {
		admins, ok := accessList(*u.AdminFrom, false)
		if !ok {
			return -1, core.ErrAccessInvalid
		}
		if admins == "" && before.AdminFrom != "" {
			return -1, core.ErrAccessAdmin
		}
		if admins == "*" && !slices.Contains(u.ConfirmRisks, "admin_from") {
			return -1, core.ErrAccessConfirm
		}
		// Never infer whether an app-specific administrator can still enter
		// through a list owned by an environment variable.
		if slices.ContainsFunc(before.Bots, func(bot core.AccessBot) bool { return indirectAccess(bot.AllowFrom) }) {
			return -1, core.ErrAccessBinding
		}
		p.AdminFrom = admins
	}
	if u.AdminFrom != nil || (u.Bot != nil && u.Bot.AllowFrom != nil) {
		if losesBindingAdmin(before, ManagementAccessProject(*p)) {
			return -1, core.ErrAccessAdmin
		}
	}
	if u.Mode != nil {
		if !slices.Contains(before.Modes, *u.Mode) {
			return -1, core.ErrAccessInvalid
		}
		if *u.Mode == "yolo" && !slices.Contains(u.ConfirmRisks, "full_access") {
			return -1, core.ErrAccessConfirm
		}
		if p.Agent.Options == nil {
			p.Agent.Options = map[string]any{}
		}
		p.Agent.Options["mode"] = *u.Mode
	}
	if u.DisabledCommands != nil {
		if !validAccessCommands(u.DisabledCommands) {
			return -1, core.ErrAccessInvalid
		}
		p.DisabledCommands = u.DisabledCommands
	}
	if u.Users != nil {
		users, err := checkedAccessUsers(u.Users, u.ConfirmRisks)
		if err != nil {
			return -1, err
		}
		p.Users = users
	}
	return idx, nil
}

// open_id belongs to one application. Access through a different bot (even
// one with an open list) is not evidence that this bot's owner can get back
// in. Require staged hand-off: first add the successor, then remove the last
// original administrator. Neither the application nor its order is editable.
func losesBindingAdmin(before, after core.AccessProject) bool {
	if before.AdminFrom == "" {
		return false
	}
	for i, bot := range before.Bots {
		if bot.BindingFingerprint == "" || bot.AllowFrom == PlaceholderFeishuAllowFrom {
			continue
		}
		users := before.AdminFrom
		if users == "*" {
			users = bot.AllowFrom
			if users == "" || users == "*" {
				// Previously unrestricted: any new reachable administrator suffices.
				if after.AdminFrom == "*" {
					continue
				}
				users = after.AdminFrom
			}
		}
		hadAdmin, retained := false, false
		for _, id := range strings.Split(users, ",") {
			id = strings.TrimSpace(id)
			if !IsFeishuOwner(id) || !core.AllowList(bot.AllowFrom, id) {
				continue
			}
			hadAdmin = true
			if core.AllowList(after.AdminFrom, id) && core.AllowList(after.Bots[i].AllowFrom, id) {
				retained = true
				break
			}
		}
		if hadAdmin && !retained {
			return true
		}
	}
	return false
}

var accessChatID = regexp.MustCompile(`^oc_[a-zA-Z0-9_-]+$`)
var accessName = regexp.MustCompile(`^[\pL\pN_][\pL\pN_.-]{0,127}$`)

func accessList(raw string, chat bool) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "*" {
		return raw, true
	}
	ids := strings.Split(raw, ",")
	seen := map[string]bool{}
	for i, id := range ids {
		id = strings.TrimSpace(id)
		if seen[strings.ToLower(id)] || (chat && !accessChatID.MatchString(id)) || (!chat && !IsFeishuOwner(id)) {
			return "", false
		}
		seen[strings.ToLower(id)] = true
		ids[i] = id
	}
	return strings.Join(ids, ","), true
}

func validAccessCommands(commands []string) bool {
	for _, command := range commands {
		if command == "*" && len(commands) == 1 {
			continue
		}
		if !accessName.MatchString(strings.TrimPrefix(command, "/")) {
			return false
		}
	}
	return true
}

func checkedAccessUsers(in *core.AccessUsers, confirmed []string) (*UsersConfig, error) {
	if in.Roles == nil {
		return nil, core.ErrAccessRoles
	}
	if len(in.Roles) == 0 {
		if !slices.Contains(confirmed, "clear_roles") {
			return nil, core.ErrAccessConfirm
		}
		return nil, nil
	}
	out := &UsersConfig{DefaultRole: in.DefaultRole, Roles: map[string]RoleConfig{}}
	for name, r := range in.Roles {
		if !accessName.MatchString(name) || !validAccessCommands(r.DisabledCommands) {
			return nil, core.ErrAccessRoles
		}
		for _, id := range r.UserIDs {
			if id == "*" && len(r.UserIDs) == 1 {
				if !slices.Contains(confirmed, "role_wildcard") {
					return nil, core.ErrAccessConfirm
				}
				continue
			}
			if id != strings.TrimSpace(id) || !IsFeishuOwner(id) {
				return nil, core.ErrAccessRoles
			}
		}
		role := RoleConfig{UserIDs: r.UserIDs, DisabledCommands: append([]string(nil), r.DisabledCommands...)}
		if limit := r.RateLimit; limit != nil {
			if int64(limit.WindowSecs) > int64((1<<63-1)/time.Second) {
				return nil, core.ErrAccessRoles
			}
			role.RateLimit = &RateLimitConfig{MaxMessages: &limit.MaxMessages, WindowSecs: &limit.WindowSecs}
		}
		out.Roles[name] = role
	}
	if err := validateUsersConfig("projects", out); err != nil {
		return nil, core.ErrAccessRoles
	}
	return out, nil
}
