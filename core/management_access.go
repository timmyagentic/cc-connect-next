package core

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
)

// AccessSnapshot is a projection of the saved configuration, not a claim that
// a running process, platform or existing agent session has applied it.
type AccessSnapshot struct {
	Revision        string          `json:"revision"`
	Projects        []AccessProject `json:"projects"`
	Commands        []string        `json:"commands"`
	RestartRequired bool            `json:"restart_required"`
	ReloadRequired  bool            `json:"reload_required"`
}

type AccessProject struct {
	Name             string       `json:"name"`
	Editable         bool         `json:"editable"`
	Bots             []AccessBot  `json:"bots"`
	AdminFrom        string       `json:"admin_from"`
	DisabledCommands []string     `json:"disabled_commands"`
	Mode             string       `json:"mode"`
	Modes            []string     `json:"modes"`
	Users            *AccessUsers `json:"users"`
	RestartRequired  bool         `json:"restart_required"`
	ReloadRequired   bool         `json:"reload_required"`
}

type AccessBot struct {
	Type               string `json:"type"`
	BindingFingerprint string `json:"binding_fingerprint"`
	Editable           bool   `json:"editable"`
	AllowFrom          string `json:"allow_from"`
	AllowChat          string `json:"allow_chat"`
	GroupOnly          bool   `json:"group_only"`
}

type AccessUsers struct {
	DefaultRole string                `json:"default_role"`
	Roles       map[string]AccessRole `json:"roles"`
}

type AccessRole struct {
	UserIDs          []string         `json:"user_ids"`
	DisabledCommands []string         `json:"disabled_commands"`
	RateLimit        *AccessRateLimit `json:"rate_limit,omitempty"`
}

type AccessRateLimit struct {
	MaxMessages int `json:"max_messages"`
	WindowSecs  int `json:"window_secs"`
}

// AccessUpdate keeps bot-scoped fields under a mandatory exact binding. A
// missing field is never a request to clear it. Users, if present, replaces
// the role policy as a unit; an empty role map explicitly disables roles.
type AccessUpdate struct {
	Project          string           `json:"project"`
	Revision         string           `json:"revision"`
	Bot              *AccessBotUpdate `json:"bot,omitempty"`
	AdminFrom        *string          `json:"admin_from,omitempty"`
	DisabledCommands []string         `json:"disabled_commands"`
	Mode             *string          `json:"mode,omitempty"`
	Users            *AccessUsers     `json:"users,omitempty"`
	ConfirmRisks     []string         `json:"confirm_risks,omitempty"`
}

type AccessBotUpdate struct {
	Type               string  `json:"type"`
	BindingFingerprint string  `json:"binding_fingerprint"`
	AllowFrom          *string `json:"allow_from,omitempty"`
	AllowChat          *string `json:"allow_chat,omitempty"`
}

// Only these fixed codes may cross the API boundary. In particular, TOML
// parse errors can contain credentials and must never reach a client or log.
var (
	ErrAccessConflict = errors.New("access_conflict")
	ErrAccessBinding  = errors.New("access_binding")
	ErrAccessInvalid  = errors.New("access_invalid")
	ErrAccessRoles    = errors.New("access_roles")
	ErrAccessAdmin    = errors.New("access_last_admin")
	ErrAccessConfirm  = errors.New("access_confirmation")
	ErrAccessLayout   = errors.New("access_layout")
)

type managementAccessHooks struct {
	read func() (*AccessSnapshot, error)
	save func(AccessUpdate) (*AccessSnapshot, error)
}

func (m *ManagementServer) SetManagementAccess(read func() (*AccessSnapshot, error), save func(AccessUpdate) (*AccessSnapshot, error)) {
	m.access = managementAccessHooks{read: read, save: save}
}

func (m *ManagementServer) registerAccessRoutes(mux *http.ServeMux, prefix string) {
	mux.HandleFunc(prefix+"/access", m.wrap(m.handleAccess))
}

func (m *ManagementServer) handleAccess(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if m.access.read == nil || m.access.save == nil {
		mgmtError(w, http.StatusNotImplemented, "access_unavailable")
		return
	}
	var target string
	var snapshot *AccessSnapshot
	var err error
	switch r.Method {
	case http.MethodGet:
		snapshot, err = m.access.read()
	case http.MethodPatch:
		var update AccessUpdate
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		dec.DisallowUnknownFields()
		if dec.Decode(&update) != nil || dec.Decode(new(any)) != io.EOF || update.Project == "" || update.Revision == "" {
			mgmtError(w, http.StatusBadRequest, ErrAccessInvalid.Error())
			return
		}
		target = update.Project
		snapshot, err = m.access.save(update)
	default:
		mgmtError(w, http.StatusMethodNotAllowed, "GET or PATCH only")
		return
	}
	if err != nil || snapshot == nil {
		switch err {
		case ErrAccessConflict, ErrAccessBinding, ErrAccessLayout:
			mgmtError(w, http.StatusConflict, err.Error())
		case ErrAccessInvalid, ErrAccessAdmin, ErrAccessRoles, ErrAccessConfirm:
			mgmtError(w, http.StatusBadRequest, err.Error())
		default:
			mgmtError(w, http.StatusInternalServerError, "access_unavailable")
		}
		return
	}
	m.markPendingAccess(snapshot, target)
	snapshot.Commands = make([]string, 0, len(builtinCommands))
	for _, command := range builtinCommands {
		snapshot.Commands = append(snapshot.Commands, command.id)
	}
	sort.Strings(snapshot.Commands)
	mgmtJSON(w, http.StatusOK, snapshot)
}
