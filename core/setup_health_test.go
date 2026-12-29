package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type healthTestPlatform struct {
	stubPlatform
	bindingID string
	connErr   error
}

func (p *healthTestPlatform) RuntimeBindingID() string { return p.bindingID }
func (p *healthTestPlatform) ConnectionError() error   { return p.connErr }

func TestMgmt_HealthReportsPerProjectAndTargetBindingStates(t *testing.T) {
	mgmt, ts := testRealManagementServer(t, "tok")

	// Project alpha has two bots: an online Feishu bot and a Lark bot still starting.
	alphaFeishu := &healthTestPlatform{
		stubPlatform: stubPlatform{n: "feishu"},
		bindingID:    "cli_alpha_feishu",
	}
	alphaLark := &healthTestPlatform{
		stubPlatform: stubPlatform{n: "lark"},
		bindingID:    "cli_alpha_lark",
	}
	engineAlpha := NewEngine("alpha", &stubAgent{}, []Platform{alphaFeishu, alphaLark}, "", LangEnglish)
	engineAlpha.platformReady[alphaFeishu] = true
	engineAlpha.platformReady[alphaLark] = false

	// Project beta has an unavailable Feishu bot whose error contains secrets and URL creds.
	betaFeishu := &healthTestPlatform{
		stubPlatform: stubPlatform{n: "feishu"},
		bindingID:    "cli_beta_feishu",
		connErr:      errors.New("auth failed with Bearer t-secret-token-value-123456 app_secret=sec_beta_999 via https://user:pass99@proxy.invalid"),
	}
	engineBeta := NewEngine("beta", &stubAgent{}, []Platform{betaFeishu}, "", LangEnglish)
	engineBeta.platformReady[betaFeishu] = false

	// Project gamma has a standby platform.
	gammaFeishu := &healthTestPlatform{
		stubPlatform: stubPlatform{n: "feishu"},
		bindingID:    "cli_gamma_feishu",
		connErr:      ErrPlatformStandby,
	}
	engineGamma := NewEngine("gamma", &stubAgent{}, []Platform{gammaFeishu}, "", LangEnglish)
	engineGamma.platformReady[gammaFeishu] = false

	mgmt.RegisterEngine("alpha", engineAlpha)
	mgmt.RegisterEngine("beta", engineBeta)
	mgmt.RegisterEngine("gamma", engineGamma)

	r := mgmtGet(t, ts.URL+"/api/v1/health", "tok")
	if !r.OK {
		t.Fatalf("GET /api/v1/health failed: %+v", r)
	}

	var payload struct {
		Ready         bool                   `json:"ready"`
		StartedAt     string                 `json:"started_at"`
		UptimeSeconds int                    `json:"uptime_seconds"`
		Projects      []RuntimeProjectHealth `json:"projects"`
	}
	if err := json.Unmarshal(r.Data, &payload); err != nil {
		t.Fatalf("decode health data: %v", err)
	}
	if payload.Ready {
		t.Fatalf("overall ready = true, want false when some bots are not ready")
	}
	if payload.StartedAt == "" {
		t.Fatalf("started_at should be populated")
	}
	if len(payload.Projects) != 3 {
		t.Fatalf("projects count = %d, want 3", len(payload.Projects))
	}

	byName := map[string]RuntimeProjectHealth{}
	for _, p := range payload.Projects {
		byName[p.Name] = p
	}

	alpha := byName["alpha"]
	if len(alpha.Platforms) != 2 {
		t.Fatalf("alpha platforms = %+v, want 2", alpha.Platforms)
	}
	if alpha.Platforms[0].Name != "feishu" ||
		alpha.Platforms[0].State != RuntimePlatformReady ||
		alpha.Platforms[0].BindingFingerprint != BindingFingerprint("cli_alpha_feishu") {
		t.Fatalf("alpha feishu = %+v, want ready with matching fingerprint", alpha.Platforms[0])
	}
	if alpha.Platforms[1].Name != "lark" ||
		alpha.Platforms[1].State != RuntimePlatformStarting ||
		alpha.Platforms[1].BindingFingerprint != BindingFingerprint("cli_alpha_lark") {
		t.Fatalf("alpha lark = %+v, want starting with matching fingerprint", alpha.Platforms[1])
	}

	beta := byName["beta"]
	if len(beta.Platforms) != 1 || beta.Platforms[0].State != RuntimePlatformUnavailable {
		t.Fatalf("beta platform = %+v, want unavailable", beta.Platforms)
	}
	for _, secret := range []string{"t-secret-token-value-123456", "sec_beta_999", "pass99"} {
		if strings.Contains(beta.Platforms[0].Reason, secret) {
			t.Fatalf("health reason leaked secret %q: %q", secret, beta.Platforms[0].Reason)
		}
	}

	gamma := byName["gamma"]
	if len(gamma.Platforms) != 1 || gamma.Platforms[0].State != RuntimePlatformStandby {
		t.Fatalf("gamma platform = %+v, want standby", gamma.Platforms)
	}

	// Raw app_id must never appear in health response.
	rawData := string(r.Data)
	for _, secret := range []string{"cli_alpha_feishu", "cli_alpha_lark", "cli_beta_feishu", "cli_gamma_feishu"} {
		if strings.Contains(rawData, secret) {
			t.Fatalf("health response exposed raw app_id %q: %s", secret, rawData)
		}
	}
}

func TestMgmt_SetupFeishuSaveDetailedReturnsVerificationMetadataAndRedactsSecrets(t *testing.T) {
	savedAgents := agentFactories
	agentFactories = map[string]AgentFactory{"codex": func(map[string]any) (Agent, error) { return nil, nil }}
	t.Cleanup(func() { agentFactories = savedAgents })

	mgmt, ts := testRealManagementServer(t, "tok")
	mgmt.SetSetupFeishuSaveDetailed(func(req FeishuSetupSaveRequest) (*FeishuSetupSaveResult, error) {
		if req.ProjectName == "closed-proj" {
			return &FeishuSetupSaveResult{
				ProjectName:        req.ProjectName,
				PlatformType:       req.PlatformType,
				BindingFingerprint: BindingFingerprint(req.AppID),
				AllowFromScope:     "closed",
				AllowFromClosed:    true,
				OwnerVerified:      false,
				ConfigSaved:        true,
				RestartRequired:    true,
				Message:            "saved closed",
			}, nil
		}
		return &FeishuSetupSaveResult{
			ProjectName:        req.ProjectName,
			PlatformType:       req.PlatformType,
			BindingFingerprint: BindingFingerprint(req.AppID),
			BotName:            "Shop Assistant",
			BotOpenURL:         "https://applink.larksuite.com/client/bot/open?appId=" + req.AppID,
			WorkDir:            req.WorkDir,
			AgentType:          "codex",
			AgentMode:          "yolo",
			AllowFromScope:     "owner_only",
			AllowFromClosed:    false,
			OwnerVerified:      true,
			Created:            req.Mode == FeishuSetupModeCreate,
			ConfigSaved:        true,
			RestartRequired:    true,
			Message:            "saved",
		}, nil
	})

	r := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/save", "tok", map[string]any{
		"project":       "shop-lark",
		"app_id":        "cli_lark999",
		"app_secret":    "super_secret_should_not_echo",
		"platform_type": "lark",
		"owner_open_id": "ou_owner1",
		"work_dir":      "/workspace/shop",
		"agent_type":    "codex",
		"mode":          "create",
	})
	if !r.OK {
		t.Fatalf("setup/feishu/save failed: %+v", r)
	}
	if strings.Contains(string(r.Data), "super_secret_should_not_echo") {
		t.Fatalf("save response echoed app_secret: %s", string(r.Data))
	}

	var saved FeishuSetupSaveResult
	if err := json.Unmarshal(r.Data, &saved); err != nil {
		t.Fatalf("decode save result: %v", err)
	}
	if !saved.ConfigSaved || !saved.RestartRequired {
		t.Fatalf("saved flags = %+v, want config_saved=true restart_required=true", saved)
	}
	if saved.ProjectName != "shop-lark" || saved.PlatformType != "lark" || saved.BindingFingerprint != BindingFingerprint("cli_lark999") {
		t.Fatalf("unexpected identity fields: %+v", saved)
	}
	if saved.BotName != "Shop Assistant" || saved.BotOpenURL != "https://applink.larksuite.com/client/bot/open?appId=cli_lark999" {
		t.Fatalf("unexpected bot link fields: %+v", saved)
	}
	if saved.AgentMode != "yolo" || saved.AllowFromScope != "owner_only" || saved.AllowFromClosed || !saved.OwnerVerified {
		t.Fatalf("unexpected scope fields: %+v", saved)
	}

	// Closed owner save must NOT include bot_open_url even if a callback accidentally set it.
	rClosed := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/save", "tok", map[string]any{
		"project":       "closed-proj",
		"app_id":        "cli_closed",
		"app_secret":    "sec",
		"platform_type": "feishu",
		"mode":          "create",
	})
	if !rClosed.OK {
		t.Fatalf("closed save failed: %+v", rClosed)
	}
	var closedRes FeishuSetupSaveResult
	if err := json.Unmarshal(rClosed.Data, &closedRes); err != nil {
		t.Fatalf("decode closed result: %v", err)
	}
	if !closedRes.AllowFromClosed || closedRes.BotOpenURL != "" {
		t.Fatalf("closed save = %+v, want allow_from_closed=true and empty bot_open_url", closedRes)
	}
}

func TestMgmt_SetupFeishuPollValidatesBaseURLAndPreservesLarkDomain(t *testing.T) {
	mgmt, ts := testRealManagementServer(t, "tok")

	// Reject untrusted base_url to prevent SSRF.
	rBad := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/poll", "tok", map[string]any{
		"device_code": "dc_1",
		"base_url":    "http://127.0.0.1:9999",
	})
	if rBad.OK || !strings.Contains(rBad.Error, "base_url") {
		t.Fatalf("poll with untrusted base_url = %+v, want rejection", rBad)
	}

	// Mock registration upstream that completes on Lark domain without repeating tenant_brand.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":     "cli_lark_final",
			"client_secret": "sec_lark_final",
			"user_info": map[string]any{
				"open_id": "ou_lark_owner",
			},
		})
	}))
	defer upstream.Close()
	mgmt.setupFeishuAccountsBaseURL = upstream.URL
	mgmt.setupLarkAccountsBaseURL = upstream.URL + "/lark"

	rLark := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/poll", "tok", map[string]any{
		"device_code": "dc_2",
		"base_url":    mgmt.setupLarkAccountsBaseURL,
	})
	if !rLark.OK {
		t.Fatalf("lark poll failed: %+v", rLark)
	}
	var pollData struct {
		Status   string `json:"status"`
		Platform string `json:"platform"`
		AppID    string `json:"app_id"`
	}
	if err := json.Unmarshal(rLark.Data, &pollData); err != nil {
		t.Fatalf("decode poll data: %v", err)
	}
	if pollData.Status != "completed" || pollData.Platform != "lark" || pollData.AppID != "cli_lark_final" {
		t.Fatalf("lark pollData = %+v, want completed + platform=lark", pollData)
	}
}

func TestMgmt_SetupFeishuVerifyToolsEnforcesAuthValidationAndReadOnlyResult(t *testing.T) {
	mgmt, ts := testRealManagementServer(t, "tok")

	// Unauthorized request must be rejected by the same management auth boundary.
	reqUnauth, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/setup/feishu/verify-tools", strings.NewReader(`{"project":"alpha","platform_type":"feishu","binding_fingerprint":"fp1"}`))
	respUnauth, err := http.DefaultClient.Do(reqUnauth)
	if err != nil {
		t.Fatalf("unauth request error: %v", err)
	}
	_ = respUnauth.Body.Close()
	if respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", respUnauth.StatusCode)
	}

	// Missing fields / invalid platform rejected with 400.
	rBad := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/verify-tools", "tok", map[string]any{
		"project":             "alpha",
		"platform_type":       "telegram",
		"binding_fingerprint": "fp1",
	})
	if rBad.OK || !strings.Contains(rBad.Error, "platform_type") {
		t.Fatalf("invalid verify-tools payload = %+v, want 400 validation error", rBad)
	}

	// Wired callback receives request context + normalized payload and returns structured result.
	var gotReq FeishuSetupVerifyToolsRequest
	var sawCtx bool
	mgmt.SetSetupFeishuVerifyTools(func(ctx context.Context, req FeishuSetupVerifyToolsRequest) (*FeishuSetupVerifyToolsResult, error) {
		sawCtx = ctx != nil
		gotReq = req
		return &FeishuSetupVerifyToolsResult{
			ProjectName:        req.ProjectName,
			PlatformType:       req.PlatformType,
			BindingFingerprint: req.BindingFingerprint,
			BindingMatched:     true,
			LarkCLIReady:       true,
			LarkCLIStatus:      "ready",
		}, nil
	})

	rOK := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/verify-tools", "tok", map[string]any{
		"project":             "alpha",
		"platform_type":       "Feishu",
		"binding_fingerprint": "fp-bot-1",
	})
	if !rOK.OK || !sawCtx {
		t.Fatalf("verify-tools ok=%v sawCtx=%v err=%q", rOK.OK, sawCtx, rOK.Error)
	}
	if gotReq.ProjectName != "alpha" || gotReq.PlatformType != "feishu" || gotReq.BindingFingerprint != "fp-bot-1" {
		t.Fatalf("normalized req = %+v", gotReq)
	}
	var res FeishuSetupVerifyToolsResult
	if err := json.Unmarshal(rOK.Data, &res); err != nil {
		t.Fatalf("decode verify-tools result: %v", err)
	}
	if !res.BindingMatched || !res.LarkCLIReady || res.LarkCLIStatus != "ready" {
		t.Fatalf("verify-tools result = %+v", res)
	}
}

func TestMgmt_SetupFeishuBeginNewAppAvatar(t *testing.T) {
	mgmt, ts := testRealManagementServer(t, "tok")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.FormValue("action") {
		case "init":
			_, _ = w.Write([]byte("{}"))
		case "begin":
			_, _ = w.Write([]byte(`{"device_code":"mock","verification_uri_complete":"https://open.feishu.cn/scan?user_code=a%2Bb&state=one&state=two#scan"}`))
		default:
			t.Error("unexpected registration action")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer upstream.Close()
	mgmt.setupFeishuAccountsBaseURL = upstream.URL
	result := mgmtPost(t, ts.URL+"/api/v1/setup/feishu/begin", "tok", map[string]any{})
	if !result.OK {
		t.Fatal(result.Error)
	}
	var data struct {
		URL string `json:"qr_url"`
	}
	if err := json.Unmarshal(result.Data, &data); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(data.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("avatar") != "https://codex-on-lark.timmyagentic.si/icons/a7.png" ||
		q.Get("name") != "{user}的 Codex on Lark" || q.Get("createOnly") != "true" ||
		q.Get("user_code") != "a+b" || strings.Join(q["state"], ",") != "one,two" || len(q) != 5 || u.Fragment != "scan" {
		t.Fatalf("unexpected new app link: %s", data.URL)
	}
}
