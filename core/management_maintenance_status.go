package core

import (
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/timmyagentic/codex-on-lark/internal/appfeatures"
	"golang.org/x/mod/semver"
)

func maintenanceInstallation(service UpdateService) string {
	var kind string
	if info, ok := service.(interface{ UpdateInstallationKind() string }); ok {
		kind = info.UpdateInstallationKind()
	} else if install, err := appfeatures.DetectUpdateInstallation(""); err == nil {
		kind = string(install.Kind)
	}
	switch appfeatures.InstallKind(kind) {
	case appfeatures.InstallStandalone, appfeatures.InstallNPM:
		return kind
	default:
		return "unknown"
	}
}

func (m *ManagementServer) maintenanceStatus() maintenanceStatus {
	engines := m.maintenanceEngines()
	s := &m.maintenance
	out := maintenanceStatus{CurrentVersion: CurrentVersion, Channel: s.channel.Effective(), NoticeEnabled: s.noticeEnabled,
		Update: maintenanceUpdate{Stage: "idle"}, Notices: make([]maintenanceNotice, 0, len(engines))}
	s.mu.Lock()
	service := s.service
	s.mu.Unlock()
	out.Installation = maintenanceInstallation(service)
	for _, e := range engines {
		out.Notices = append(out.Notices, s.noticeStatus(e))
	}
	s.mu.Lock()
	out.Reason = s.availability(engines)
	if out.Installation == "unknown" && out.Reason == "" {
		out.Reason = "unavailable"
	}
	out.CanCheck = out.Reason == ""
	var op *updateOperation
	if len(engines) > 0 {
		c := engines[0].updates()
		c.mu.Lock()
		op, out.ActiveTasks = c.operation, c.active
		c.mu.Unlock()
	}
	if op == nil {
		op = s.last
	}
	if op != nil {
		op.mu.Lock()
		out.Update = maintenanceOperationStatus(op.record)
		out.Update.CanCancel = op.record.Management && op.cancellable
		op.mu.Unlock()
	} else if check := s.check; check != nil {
		out.Update = check.status
		if out.Update.Stage == "available" {
			if !time.Now().Before(out.Update.ExpiresAt) {
				out.Update = maintenanceUpdate{Stage: "expired", Reason: "plan_expired", Recovery: "check_again"}
			} else {
				out.Update.CanConfirm = out.CanCheck && check.engine == engines[0] && check.from == CurrentVersion
			}
		}
	}
	s.mu.Unlock()
	// During startup the first HTTP read can precede receipt recovery. Reflect
	// the actual running version without sending a card or writing the record.
	if out.Update.Stage == "idle" && len(engines) > 0 {
		e := engines[0]
		records, err := readUpdateRecords(e.dataDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("could not read Web update outcomes")
		}
		for _, r := range records {
			if r.Management {
				out.Update = maintenanceOperationStatus(e.recoveredMaintenanceRecord(r))
				break
			}
		}
	}
	return out
}

// Deliberately do not expose raw detail, paths, user, session, card data or
// chat action tokens, including for data read back from an older binary.
func maintenanceOperationStatus(r updateRecord) maintenanceUpdate {
	u := maintenanceUpdate{Stage: r.Stage, ConnectionsPending: r.ConnectionsPending}
	switch r.Stage {
	case "waiting", "downloading", "verifying-package", "installing", "verifying", "restarting", "completed", "failed", "cancelled":
	default:
		return maintenanceUpdate{Stage: "failed", Reason: "interrupted", Recovery: "check_installation"}
	}
	if r.Management {
		u.ID = r.ID
		switch r.Reason {
		case "plan_mismatch", "preflight_failed", "wait_timeout", "install_failed", "verification_failed", "restart_failed", "version_mismatch", "interrupted", "npm_scripts_blocked", "persistence_failed", "timeout":
			u.Reason = r.Reason
		}
		switch r.Recovery {
		case "check_again", "check_installation", "restore_backup", "restart_manually":
			u.Recovery = r.Recovery
		}
	}
	if semver.IsValid(r.TargetVersion) {
		u.TargetVersion = r.TargetVersion
	}
	return u
}

func (e *Engine) recoveredMaintenanceRecord(r updateRecord) updateRecord {
	if r.ReceiptDelivered && !r.ConnectionsPending {
		return r
	}
	switch r.Stage {
	case "restarting", "completed":
		if strings.TrimPrefix(CurrentVersion, "v") != strings.TrimPrefix(r.TargetVersion, "v") {
			r.Stage, r.Reason, r.Recovery = "failed", "version_mismatch", "check_installation"
			r.ConnectionsPending = false
		} else {
			r.Stage = "completed"
			r.ConnectionsPending = !e.updates().connectionsReady()
		}
	case "failed", "cancelled":
	default:
		r.Stage, r.Reason, r.Recovery = "failed", "interrupted", "check_installation"
	}
	r.ReceiptDelivered = true // Web updates have no chat receipt to send.
	if r.Finished.IsZero() {
		r.Finished = time.Now()
	}
	return r
}

func (e *Engine) recoverMaintenanceRecord(r updateRecord) {
	recovered := e.recoveredMaintenanceRecord(r)
	if r.ReceiptDelivered && r.ConnectionsPending && recovered.ConnectionsPending {
		return
	}
	if err := writeUpdateRecord(e.dataDir, recovered); err != nil {
		slog.Warn("could not persist Web update outcome")
	}
}
