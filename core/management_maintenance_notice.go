package core

import "strings"

type maintenanceNotice struct {
	Project    string                 `json:"project"`
	Binding    string                 `json:"binding"`
	Selected   string                 `json:"selected"`
	AdminCount int                    `json:"admin_count"`
	AdminHints []string               `json:"admin_hints"`
	CanSave    bool                   `json:"can_save"`
	Reason     string                 `json:"reason,omitempty"`
	Bots       []maintenanceNoticeBot `json:"bots"`
}

type maintenanceNoticeBot struct {
	Binding  string `json:"binding"`
	Platform string `json:"platform"`
	Hint     string `json:"hint"`
	Ready    bool   `json:"ready"`
}

func noticeHint(id string) string {
	v := []rune(strings.TrimSpace(id))
	if len(v) <= 6 {
		return "••••"
	}
	return "••••" + string(v[len(v)-4:])
}

func (s *maintenanceState) noticeStatus(e *Engine) maintenanceNotice {
	admins := e.explicitAdminUserIDs()
	binding := e.noticeBinding()
	out := maintenanceNotice{Project: e.name, Binding: binding, AdminCount: len(admins),
		AdminHints: make([]string, 0, len(admins)), Bots: []maintenanceNoticeBot{}}
	for _, id := range admins {
		out.AdminHints = append(out.AdminHints, noticeHint(id))
	}
	senders := e.noticeSenders()
	selected, reason := selectNoticeSender(senders, binding)
	out.Selected, out.Reason = selected.binding, reason
	ready := false
	for _, candidate := range senders {
		if candidate.binding == "" {
			continue
		}
		if _, reason := selectNoticeSender(senders, candidate.binding); reason != "" {
			continue
		}
		e.platformLifecycleMu.Lock()
		usable := e.platformReady[candidate.platform]
		e.platformLifecycleMu.Unlock()
		if health, ok := candidate.platform.(PlatformHealth); ok && health.ConnectionError() != nil {
			usable = false
		}
		if candidate.platform == selected.platform {
			ready = usable
		}
		bot := candidate.platform.(PlatformBinding)
		out.Bots = append(out.Bots, maintenanceNoticeBot{Binding: candidate.binding,
			Platform: candidate.platform.Name(), Hint: noticeHint(bot.RuntimeBindingID()), Ready: usable})
	}
	out.CanSave = s.saveBinding != nil && (binding != "" || len(out.Bots) > 0)
	switch {
	case !s.noticeEnabled:
		out.Reason = "disabled"
	case len(admins) == 0:
		out.Reason = "no_admin"
	case reason == "" && out.Selected == "":
		out.Reason = "unsupported"
	case reason == "" && !ready:
		out.Reason = "offline"
	}
	return out
}

func (m *ManagementServer) saveMaintenanceNotice(project, binding, previous string) string {
	m.mu.RLock()
	e := m.engines[project]
	m.mu.RUnlock()
	save := m.maintenance.saveBinding
	if e == nil || e.name != project || save == nil {
		return "unavailable"
	}
	if !e.updateIntents.deliveryMu.TryLock() {
		return "busy"
	}
	defer e.updateIntents.deliveryMu.Unlock()
	if e.updateIntents.delivering {
		return "busy"
	}
	if previous != e.noticeBinding() {
		return "notice_changed"
	}
	if binding != "" {
		if _, reason := selectNoticeSender(e.noticeSenders(), binding); reason != "" {
			return reason
		}
	}
	e.userRolesMu.RLock()
	adminFrom := e.adminFrom
	e.userRolesMu.RUnlock()
	if err := save(project, previous, binding, adminFrom); err != nil {
		return "notice_save_failed"
	}
	e.setUpdateNoticeBindingLocked(binding)
	return ""
}
