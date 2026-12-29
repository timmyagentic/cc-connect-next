package core

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/timmyagentic/codex-on-lark/internal/feishuqr"
)

const (
	feishuAccountsBaseURL = "https://accounts.feishu.cn"
	larkAccountsBaseURL   = "https://accounts.larksuite.com"
)

// ── Request types for setup save callbacks ──────────────────

type FeishuSetupSaveRequest struct {
	ProjectName  string `json:"project"`
	AppID        string `json:"app_id"`
	AppSecret    string `json:"app_secret"`
	PlatformType string `json:"platform_type"`
	OwnerOpenID  string `json:"owner_open_id"`
	WorkDir      string `json:"work_dir"`
	AgentType    string `json:"agent_type"`
	// Mode selects what the scan may change. "create" (also the default when
	// omitted) only creates a new project and refuses an existing name;
	// "add" appends another bot to an existing project. Neither mode ever
	// rewrites an existing bot binding: deliberate rebinding stays an
	// explicit CLI operation (feishu bind --platform-index).
	Mode string `json:"mode,omitempty"`
}

const (
	FeishuSetupModeCreate = "create"
	FeishuSetupModeAdd    = "add"
)

// FeishuSetupSaveResult describes the persisted Feishu/Lark onboarding target
// so the Web UI can distinguish config persistence from live runtime readiness
// and verify the exact project, domain, and bot binding after restart.
type FeishuSetupSaveResult struct {
	ProjectName        string `json:"project"`
	PlatformType       string `json:"platform_type"`
	BindingFingerprint string `json:"binding_fingerprint"`
	BotName            string `json:"bot_name,omitempty"`
	BotOpenURL         string `json:"bot_open_url,omitempty"`
	WorkDir            string `json:"work_dir,omitempty"`
	AgentType          string `json:"agent_type,omitempty"`
	AgentMode          string `json:"agent_mode,omitempty"`
	AllowFromScope     string `json:"allow_from_scope,omitempty"`
	AllowFromClosed    bool   `json:"allow_from_closed"`
	OwnerVerified      bool   `json:"owner_verified"`
	Created            bool   `json:"created"`
	ConfigSaved        bool   `json:"config_saved"`
	RestartRequired    bool   `json:"restart_required"`
	LarkCLIReady       *bool  `json:"lark_cli_ready,omitempty"`
	LarkCLIStatus      string `json:"lark_cli_status,omitempty"`
	LarkCLIReason      string `json:"lark_cli_reason,omitempty"`
	LarkCLIRemediation string `json:"lark_cli_remediation,omitempty"`
	Message            string `json:"message"`
}

// FeishuSetupVerifyToolsRequest identifies a previously saved Feishu/Lark bot
// binding for read-only verification of required official lark-cli, built-in
// Skills, and bot profile identity (no config write, no install, no re-scan).
type FeishuSetupVerifyToolsRequest struct {
	ProjectName        string `json:"project"`
	PlatformType       string `json:"platform_type"`
	BindingFingerprint string `json:"binding_fingerprint"`
}

// FeishuSetupVerifyToolsResult reports the sanitized, read-only verification
// status for the exact target bot binding.
type FeishuSetupVerifyToolsResult struct {
	ProjectName        string `json:"project"`
	PlatformType       string `json:"platform_type"`
	BindingFingerprint string `json:"binding_fingerprint"`
	BindingMatched     bool   `json:"binding_matched"`
	LarkCLIReady       bool   `json:"lark_cli_ready"`
	LarkCLIStatus      string `json:"lark_cli_status"`
	LarkCLIReason      string `json:"lark_cli_reason,omitempty"`
	LarkCLIRemediation string `json:"lark_cli_remediation,omitempty"`
}

func (m *ManagementServer) feishuAccountsURL() string {
	if strings.TrimSpace(m.setupFeishuAccountsBaseURL) != "" {
		return strings.TrimSpace(m.setupFeishuAccountsBaseURL)
	}
	return feishuAccountsBaseURL
}

func (m *ManagementServer) larkAccountsURL() string {
	if strings.TrimSpace(m.setupLarkAccountsBaseURL) != "" {
		return strings.TrimSpace(m.setupLarkAccountsBaseURL)
	}
	return larkAccountsBaseURL
}

// NormalizeFeishuSetupMode returns the effective save mode, defaulting to the
// non-destructive create mode, or an error for unknown values.
func NormalizeFeishuSetupMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", FeishuSetupModeCreate:
		return FeishuSetupModeCreate, nil
	case FeishuSetupModeAdd:
		return FeishuSetupModeAdd, nil
	default:
		return "", fmt.Errorf("unsupported setup mode %q (want create or add)", raw)
	}
}

// ── Feishu / Lark QR Setup ──────────────────────────────────

func (m *ManagementServer) handleSetupFeishuBegin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		mgmtError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}

	client := &http.Client{Timeout: 15 * time.Second}
	feishuBase := m.feishuAccountsURL()

	initResp, err := feishuRegistrationCall(client, feishuBase, "init", nil)
	if err != nil {
		mgmtError(w, http.StatusBadGateway, "feishu init: "+redactHealthReason(err.Error()))
		return
	}
	if errMsg, _ := initResp["error"].(string); errMsg != "" {
		desc, _ := initResp["error_description"].(string)
		mgmtError(w, http.StatusBadGateway, "feishu init: "+redactHealthReason(fmt.Sprintf("%s: %s", errMsg, desc)))
		return
	}

	beginResp, err := feishuRegistrationCall(client, feishuBase, "begin", map[string]string{
		"archetype":         "PersonalAgent",
		"auth_method":       "client_secret",
		"request_user_info": "open_id",
	})
	if err != nil {
		mgmtError(w, http.StatusBadGateway, "feishu begin: "+redactHealthReason(err.Error()))
		return
	}
	if errMsg, _ := beginResp["error"].(string); errMsg != "" {
		desc, _ := beginResp["error_description"].(string)
		mgmtError(w, http.StatusBadGateway, "feishu begin: "+redactHealthReason(fmt.Sprintf("%s: %s", errMsg, desc)))
		return
	}

	deviceCode, _ := beginResp["device_code"].(string)
	verificationURL, _ := beginResp["verification_uri_complete"].(string)
	interval, _ := beginResp["interval"].(float64)
	expiresIn, _ := beginResp["expire_in"].(float64)
	if deviceCode == "" || verificationURL == "" {
		mgmtError(w, http.StatusBadGateway, "feishu begin: incomplete response")
		return
	}

	qrURL, err := feishuqr.NewAppURL(verificationURL)
	if err != nil {
		mgmtError(w, http.StatusBadGateway, "feishu begin: "+err.Error())
		return
	}

	mgmtJSON(w, http.StatusOK, map[string]any{
		"device_code": deviceCode,
		"qr_url":      qrURL,
		"interval":    int(interval),
		"expires_in":  int(expiresIn),
	})
}

func (m *ManagementServer) handleSetupFeishuPoll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		mgmtError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}

	var req struct {
		DeviceCode string `json:"device_code"`
		BaseURL    string `json:"base_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		mgmtError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.DeviceCode == "" {
		mgmtError(w, http.StatusBadRequest, "device_code required")
		return
	}

	feishuBase := m.feishuAccountsURL()
	larkBase := m.larkAccountsURL()
	baseURL := feishuBase
	if raw := strings.TrimSpace(req.BaseURL); raw != "" {
		if raw != feishuBase && raw != larkBase {
			mgmtError(w, http.StatusBadRequest, "invalid base_url")
			return
		}
		baseURL = raw
	}

	client := &http.Client{Timeout: 15 * time.Second}

	// Retry up to 2 times to handle feishu→lark base URL auto-switch
	for attempt := 0; attempt < 2; attempt++ {
		pollResp, err := feishuRegistrationCall(client, baseURL, "poll", map[string]string{
			"device_code": req.DeviceCode,
		})
		if err != nil {
			mgmtError(w, http.StatusBadGateway, "feishu poll: "+redactHealthReason(err.Error()))
			return
		}

		if userInfo, ok := pollResp["user_info"].(map[string]any); ok {
			if brand, _ := userInfo["tenant_brand"].(string); strings.EqualFold(brand, "lark") {
				if baseURL != larkBase {
					baseURL = larkBase
					continue
				}
			}
		}

		platform := "feishu"
		if baseURL == larkBase {
			platform = "lark"
		}
		result := map[string]any{
			"status":   "pending",
			"base_url": baseURL,
			"platform": platform,
		}

		clientID, _ := pollResp["client_id"].(string)
		clientSecret, _ := pollResp["client_secret"].(string)
		if clientID != "" && clientSecret != "" {
			if userInfo, ok := pollResp["user_info"].(map[string]any); ok {
				if brand, _ := userInfo["tenant_brand"].(string); strings.EqualFold(brand, "lark") {
					platform = "lark"
				}
				if oid, _ := userInfo["open_id"].(string); oid != "" {
					result["owner_open_id"] = oid
				}
			}
			result["status"] = "completed"
			result["app_id"] = clientID
			result["app_secret"] = clientSecret
			result["platform"] = platform
			mgmtJSON(w, http.StatusOK, result)
			return
		}

		if errCode, _ := pollResp["error"].(string); errCode != "" {
			switch errCode {
			case "authorization_pending":
				// still pending
			case "slow_down":
				result["slow_down"] = true
			case "access_denied":
				result["status"] = "denied"
			case "expired_token":
				result["status"] = "expired"
			default:
				desc, _ := pollResp["error_description"].(string)
				result["status"] = "error"
				result["error"] = fmt.Sprintf("%s: %s", errCode, desc)
			}
		}

		mgmtJSON(w, http.StatusOK, result)
		return
	}

	mgmtJSON(w, http.StatusOK, map[string]any{"status": "pending", "base_url": baseURL})
}

func (m *ManagementServer) handleSetupFeishuSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		mgmtError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	var req FeishuSetupSaveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		mgmtError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.ProjectName == "" || req.AppID == "" || req.AppSecret == "" {
		mgmtError(w, http.StatusBadRequest, "project, app_id, app_secret required")
		return
	}
	platType := strings.ToLower(strings.TrimSpace(req.PlatformType))
	if platType != "" && platType != "feishu" && platType != "lark" {
		mgmtError(w, http.StatusBadRequest, fmt.Sprintf("unsupported platform %q", platType))
		return
	}
	req.PlatformType = platType
	if at := strings.TrimSpace(req.AgentType); at != "" && !IsRegisteredAgent(at) {
		mgmtError(w, http.StatusBadRequest, fmt.Sprintf("unsupported agent %q", at))
		return
	}
	mode, err := NormalizeFeishuSetupMode(req.Mode)
	if err != nil {
		mgmtError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Mode = mode
	if m.setupFeishuSaveDetailed != nil {
		res, err := m.setupFeishuSaveDetailed(req)
		if err != nil {
			mgmtError(w, http.StatusInternalServerError, "save: "+redactHealthReason(RedactToken(err.Error(), req.AppSecret)))
			return
		}
		if res == nil {
			res = &FeishuSetupSaveResult{}
		}
		if res.ProjectName == "" {
			res.ProjectName = req.ProjectName
		}
		if res.PlatformType == "" {
			if platType != "" {
				res.PlatformType = platType
			} else {
				res.PlatformType = "feishu"
			}
		}
		if res.BindingFingerprint == "" {
			res.BindingFingerprint = BindingFingerprint(req.AppID)
		}
		if res.AllowFromClosed {
			res.BotOpenURL = ""
		}
		res.ConfigSaved = true
		res.RestartRequired = true
		if res.Message == "" {
			res.Message = fmt.Sprintf("feishu platform configuration saved for project %q; restart required to connect", res.ProjectName)
		}
		mgmtJSON(w, http.StatusOK, res)
		return
	}
	if m.setupFeishuSave == nil {
		mgmtError(w, http.StatusServiceUnavailable, "feishu setup save not configured")
		return
	}
	if err := m.setupFeishuSave(req); err != nil {
		mgmtError(w, http.StatusInternalServerError, "save: "+redactHealthReason(RedactToken(err.Error(), req.AppSecret)))
		return
	}
	effectivePlat := platType
	if effectivePlat == "" {
		effectivePlat = "feishu"
	}
	mgmtJSON(w, http.StatusOK, FeishuSetupSaveResult{
		ProjectName:        req.ProjectName,
		PlatformType:       effectivePlat,
		BindingFingerprint: BindingFingerprint(req.AppID),
		WorkDir:            req.WorkDir,
		AgentType:          req.AgentType,
		ConfigSaved:        true,
		RestartRequired:    true,
		Message:            fmt.Sprintf("feishu platform configured for project %q", req.ProjectName),
	})
}

func (m *ManagementServer) handleSetupFeishuVerifyTools(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		mgmtError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	var req FeishuSetupVerifyToolsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		mgmtError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.ProjectName = strings.TrimSpace(req.ProjectName)
	req.PlatformType = strings.ToLower(strings.TrimSpace(req.PlatformType))
	req.BindingFingerprint = strings.TrimSpace(req.BindingFingerprint)
	if req.ProjectName == "" || req.BindingFingerprint == "" || (req.PlatformType != "feishu" && req.PlatformType != "lark") {
		mgmtError(w, http.StatusBadRequest, "project, platform_type (feishu|lark), and binding_fingerprint are required")
		return
	}
	if m.setupFeishuVerifyTools == nil {
		mgmtError(w, http.StatusServiceUnavailable, "feishu tool verification not configured")
		return
	}
	res, err := m.setupFeishuVerifyTools(r.Context(), req)
	if err != nil {
		mgmtError(w, http.StatusInternalServerError, "verify tools failed")
		return
	}
	if res == nil {
		mgmtError(w, http.StatusInternalServerError, "verify tools returned empty result")
		return
	}
	if res.ProjectName == "" {
		res.ProjectName = req.ProjectName
	}
	if res.PlatformType == "" {
		res.PlatformType = req.PlatformType
	}
	if res.BindingFingerprint == "" {
		res.BindingFingerprint = req.BindingFingerprint
	}
	mgmtJSON(w, http.StatusOK, res)
}

func feishuRegistrationCall(client *http.Client, baseURL, action string, params map[string]string) (map[string]any, error) {
	form := url.Values{}
	form.Set("action", action)
	for k, v := range params {
		form.Set(k, v)
	}

	req, err := http.NewRequest(http.MethodPost, baseURL+"/oauth/v1/app/registration", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}

	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return result, nil
}

// ── Generic platform add (manual config) ─────────────────────

type AddPlatformRequest struct {
	Type      string         `json:"type"`
	Options   map[string]any `json:"options"`
	WorkDir   string         `json:"work_dir"`
	AgentType string         `json:"agent_type"`
}

func (m *ManagementServer) handleProjectAddPlatform(w http.ResponseWriter, r *http.Request, projectName string) {
	if r.Method != http.MethodPost {
		mgmtError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	var req AddPlatformRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		mgmtError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.Type == "" {
		mgmtError(w, http.StatusBadRequest, "type is required")
		return
	}
	if !IsRegisteredPlatform(req.Type) {
		mgmtError(w, http.StatusBadRequest, fmt.Sprintf("unsupported platform %q", req.Type))
		return
	}
	if at := strings.TrimSpace(req.AgentType); at != "" && !IsRegisteredAgent(at) {
		mgmtError(w, http.StatusBadRequest, fmt.Sprintf("unsupported agent %q", at))
		return
	}
	if m.addPlatformToProject == nil {
		mgmtError(w, http.StatusServiceUnavailable, "config persistence not available")
		return
	}
	if err := m.addPlatformToProject(projectName, req.Type, req.Options, req.WorkDir, req.AgentType); err != nil {
		mgmtError(w, http.StatusInternalServerError, "save config: "+err.Error())
		return
	}
	mgmtJSON(w, http.StatusCreated, map[string]any{
		"message":          fmt.Sprintf("platform %q added to project %q", req.Type, projectName),
		"restart_required": true,
	})
}
