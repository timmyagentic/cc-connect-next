package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/timmyagentic/codex-on-lark/internal/appfeatures"
	"github.com/timmyagentic/codex-on-lark/internal/updatechannel"
	"golang.org/x/mod/semver"
)

// One Web plan per process. Neither the service token nor chat approvals are
// serialized into the HTTP response. The coordinator owns all installations.
type maintenanceState struct {
	mu            sync.Mutex
	channel       updatechannel.Channel
	noticeEnabled bool
	saveBinding   func(project, previous, binding, adminFrom string) error
	// Prepare supersedes prior plans on the same service. Web and chat own
	// separate plan generations, but reserve the same process coordinator.
	service UpdateService
	check   *maintenanceCheck
	last    *updateOperation
}

type maintenanceCheck struct {
	engine  *Engine
	from    string
	service UpdateService
	plan    PreparedUpdate
	cancel  context.CancelFunc
	status  maintenanceUpdate
}

type maintenanceStatus struct {
	CurrentVersion string                `json:"current_version"`
	Installation   string                `json:"installation"`
	Channel        updatechannel.Channel `json:"channel"`
	ActiveTasks    int                   `json:"active_tasks"`
	NoticeEnabled  bool                  `json:"notice_enabled"`
	CanCheck       bool                  `json:"can_check"`
	Reason         string                `json:"reason,omitempty"`
	Update         maintenanceUpdate     `json:"update"`
	Notices        []maintenanceNotice   `json:"notices"`
}

type maintenanceUpdate struct {
	Stage              string    `json:"stage"`
	ID                 string    `json:"id,omitempty"`
	TargetVersion      string    `json:"target_version,omitempty"`
	ArchiveAsset       string    `json:"archive_asset,omitempty"`
	Notes              string    `json:"notes,omitempty"`
	ExpiresAt          time.Time `json:"expires_at,omitzero"`
	CanConfirm         bool      `json:"can_confirm"`
	CanCancel          bool      `json:"can_cancel"`
	Reason             string    `json:"reason,omitempty"`
	Recovery           string    `json:"recovery,omitempty"`
	ConnectionsPending bool      `json:"connections_pending,omitempty"`
}

// SetMaintenance wires the process settings before starting the HTTP server.
func (m *ManagementServer) SetMaintenance(channel string, enabled bool, save func(project, previous, binding, adminFrom string) error) {
	m.maintenance.channel, _ = updatechannel.Parse(channel)
	m.maintenance.noticeEnabled = enabled
	m.maintenance.saveBinding = save
}

func (m *ManagementServer) registerMaintenanceRoutes(mux *http.ServeMux, prefix string) {
	register := func(method, path string, fields ...string) {
		mux.HandleFunc(prefix+"/maintenance"+path, m.wrap(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			// The generic API also accepts query tokens and tokenless embedders.
			// Neither is an administrator credential for installation.
			if m.token == "" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				mgmtError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			if r.Method != method {
				mgmtError(w, http.StatusMethodNotAllowed, "method_not_allowed")
				return
			}
			code := http.StatusOK
			if method != http.MethodGet {
				body, ok := maintenanceInput(w, r, fields)
				if !ok {
					mgmtError(w, http.StatusBadRequest, "invalid_request")
					return
				}
				var reason string
				switch path {
				case "/check":
					reason = m.checkMaintenance(r.Context())
				case "/confirm":
					reason = m.confirmMaintenance(body["id"], body["channel"], body["target_version"])
					code = http.StatusAccepted
				case "/cancel":
					reason = m.cancelMaintenance(body["id"])
				case "/notice":
					reason = m.saveMaintenanceNotice(body["project"], body["binding"], body["previous"])
				}
				if reason != "" {
					mgmtError(w, http.StatusConflict, reason)
					return
				}
			}
			mgmtJSON(w, code, m.maintenanceStatus())
		}))
	}
	register(http.MethodGet, "")
	register(http.MethodPost, "/check")
	register(http.MethodPost, "/confirm", "id", "channel", "target_version")
	register(http.MethodPost, "/cancel", "id")
	register(http.MethodPatch, "/notice", "project", "binding", "previous")
}

// Accept exactly the listed string keys, including an explicit empty binding
// when clearing it. Null, duplicate keys, other installation fields and trailing
// JSON must not silently turn into a different request.
func maintenanceInput(w http.ResponseWriter, r *http.Request, fields []string) (map[string]string, bool) {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	values := make(map[string]string, len(fields))
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if _, duplicate := values[name]; err != nil || !ok || duplicate || !slices.Contains(fields, name) {
			return nil, false
		}
		var value *string
		if d.Decode(&value) != nil || value == nil || (name != "binding" && name != "previous" && *value == "") {
			return nil, false
		}
		values[name] = *value
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') || len(values) != len(fields) {
		return nil, false
	}
	_, err := d.Token()
	return values, err == io.EOF
}

func (m *ManagementServer) maintenanceEngines() []*Engine {
	m.mu.RLock()
	defer m.mu.RUnlock()
	engines := make([]*Engine, 0, len(m.engines))
	for name, e := range m.engines {
		if e != nil && name == e.name {
			engines = append(engines, e)
		}
	}
	slices.SortFunc(engines, func(a, b *Engine) int { return strings.Compare(a.name, b.name) })
	return engines
}

// Called with s.mu held. Never pick a project with a different release line
// or an isolated work counter for what is a process-wide operation.
func (s *maintenanceState) availability(engines []*Engine) string {
	if len(engines) == 0 || s.channel == "" {
		return "unavailable"
	}
	if !semver.IsValid(CurrentVersion) {
		return "dev_build"
	}
	c := engines[0].updates()
	for _, e := range engines {
		if e.updates() != c || e.ctx.Err() != nil {
			return "unavailable"
		}
		e.updateServiceMu.Lock()
		channel := e.updateChannel.Effective()
		e.updateServiceMu.Unlock()
		if channel != s.channel {
			return "channel_mismatch"
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.operation != nil || c.restartPending || c.draining || (s.check != nil && s.check.status.Stage == "checking") {
		return "busy"
	}
	return ""
}

func (m *ManagementServer) checkMaintenance(request context.Context) string {
	engines := m.maintenanceEngines()
	s := &m.maintenance
	s.mu.Lock()
	if reason := s.availability(engines); reason != "" {
		s.mu.Unlock()
		return reason
	}
	id, err := newPendingActionToken()
	if err != nil {
		s.mu.Unlock()
		return "unavailable"
	}
	e := engines[0]
	ctx, cancel := context.WithTimeout(e.ctx, 45*time.Second)
	defer cancel()
	stop := context.AfterFunc(request, cancel)
	defer stop()
	check := &maintenanceCheck{engine: e, from: CurrentVersion, cancel: cancel, status: maintenanceUpdate{ID: id, Stage: "checking", CanCancel: true}}
	s.check, s.last = check, nil
	service := s.service
	if service == nil {
		service, err = newFoundationUpdateService(s.channel)
		if err == nil {
			s.service = service
		}
	}
	s.mu.Unlock()

	var plan PreparedUpdate
	if err == nil && maintenanceInstallation(service) == "unknown" {
		err = errors.New("unknown installation")
	}
	if err == nil {
		plan, err = service.Prepare(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.check != check || check.status.Stage != "checking" {
		return "" // cancelled; a late result can never restore the plan
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	check.cancel = nil
	switch {
	case errors.Is(err, context.Canceled):
		check.status = maintenanceUpdate{Stage: "cancelled"}
	case err != nil:
		reason := "check_failed"
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "timeout"
		}
		check.status = maintenanceUpdate{Stage: "failed", Reason: reason, Recovery: "check_again"}
	case !plan.Available:
		check.status = maintenanceUpdate{Stage: "up_to_date"}
	case !validMaintenancePlan(plan, check.from, s.channel):
		check.status = maintenanceUpdate{Stage: "failed", Reason: "plan_mismatch", Recovery: "check_again"}
	default:
		check.plan, check.service = plan, service
		notes := localizedReleaseBodyPreview(plan.Release.Body, e.i18n.CurrentLang())
		check.status = maintenanceUpdate{Stage: "available", ID: id, TargetVersion: plan.Release.TagName,
			ArchiveAsset: plan.ArchiveAsset, Notes: appfeatures.RedactFeedbackText(notes),
			ExpiresAt: time.Now().Add(pendingUpdatePlanTTL), CanConfirm: true, CanCancel: true}
	}
	return ""
}

func validMaintenancePlan(plan PreparedUpdate, current string, channel updatechannel.Channel) bool {
	if !plan.Available || plan.Release.Channel != string(channel) || plan.ArchiveAsset == "" ||
		len(plan.ArchiveAsset) > 255 || filepath.Base(plan.ArchiveAsset) != plan.ArchiveAsset || strings.ContainsAny(plan.ArchiveAsset, "\\\r\n") {
		return false
	}
	newer, err := appfeatures.IsNewerReleaseInChannel(appfeatures.UpdateRelease{
		Tag: plan.Release.TagName, Prerelease: plan.Release.Prerelease,
	}, current, channel)
	return err == nil && newer
}

func (m *ManagementServer) confirmMaintenance(id, channel, target string) string {
	engines := m.maintenanceEngines()
	s := &m.maintenance
	s.mu.Lock()
	defer s.mu.Unlock()
	if reason := s.availability(engines); reason != "" {
		return reason
	}
	check := s.check
	if check == nil || check.status.Stage != "available" || check.status.ID != id || !time.Now().Before(check.status.ExpiresAt) {
		return "plan_expired"
	}
	if check.engine != engines[0] || check.from != CurrentVersion || target != check.plan.Release.TagName ||
		channel != string(s.channel) || !validMaintenancePlan(check.plan, CurrentVersion, s.channel) {
		return "plan_mismatch"
	}
	e := check.engine
	waitCtx, cancel := context.WithTimeout(e.ctx, updateWaitLimit)
	op := &updateOperation{engine: e, cancel: cancel, cancellable: true, record: updateRecord{
		ID: id, Management: true, Project: e.name, FromVersion: check.from, TargetVersion: target,
		Installation: maintenanceInstallation(check.service), Stage: "waiting", Started: time.Now(), Updated: time.Now(),
	}}
	if _, ok := e.updates().reserve(op); !ok {
		cancel()
		return "busy"
	}
	// Consume before handing work off. A double click cannot queue a second
	// apply, even on failure, and closing the browser cannot abort installation.
	s.check, s.last = nil, op
	go op.run(waitCtx, check.plan, check.service)
	return ""
}

func (m *ManagementServer) cancelMaintenance(id string) string {
	s := &m.maintenance
	s.mu.Lock()
	defer s.mu.Unlock()
	if check := s.check; check != nil && check.status.ID == id && check.status.CanCancel {
		if check.status.Stage == "available" && !time.Now().Before(check.status.ExpiresAt) {
			return "plan_expired"
		}
		if check.cancel != nil {
			check.cancel()
		}
		s.check = &maintenanceCheck{status: maintenanceUpdate{Stage: "cancelled"}}
		return ""
	}
	if op := s.last; op != nil {
		op.mu.Lock()
		defer op.mu.Unlock()
		if op.record.ID == id && op.cancellable {
			op.cancellable = false
			op.cancel()
			return ""
		}
	}
	return "not_cancellable"
}
