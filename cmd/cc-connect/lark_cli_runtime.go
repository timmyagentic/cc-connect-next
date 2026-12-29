package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	ccconfig "github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/identity"
	"github.com/timmyagentic/codex-on-lark/internal/larkcli"
)

const (
	defaultLarkCLIRuntimeCacheTTL         = 60 * time.Second
	defaultLarkCLIRuntimeNegativeCacheTTL = 10 * time.Second
)

type larkBotBinding struct {
	PlatformIndex     int
	PlatformType      string
	AppID             string
	ConfiguredProfile string
}

type cachedLarkProfile struct {
	resolution larkcli.ProfileResolution
	checkedAt  time.Time
}

// projectLarkCLIRuntime implements core.PlatformToolRuntime and
// core.PlatformToolDoctorProvider for one project. It resolves and verifies
// official lark-cli + per-bot profile identity without mutating global defaults
// or running subprocesses on every chat message.
type projectLarkCLIRuntime struct {
	projectName string
	bindings    []larkBotBinding
	byAppID     map[string]larkBotBinding
	proc        larkcli.Process
	ttl         time.Duration
	negativeTTL time.Duration
	now         func() time.Time

	mu          sync.Mutex
	probeMu     sync.Mutex
	probeCached bool
	probeAt     time.Time
	probeResult larkcli.ProbeResult
	profiles    map[string]cachedLarkProfile
}

func newProjectLarkCLIRuntime(proj ccconfig.ProjectConfig, proc larkcli.Process) *projectLarkCLIRuntime {
	if proc == nil {
		proc = larkcli.RealProcess{}
	}
	rt := &projectLarkCLIRuntime{
		projectName: proj.Name,
		byAppID:     make(map[string]larkBotBinding),
		proc:        proc,
		ttl:         defaultLarkCLIRuntimeCacheTTL,
		negativeTTL: defaultLarkCLIRuntimeNegativeCacheTTL,
		now:         time.Now,
		profiles:    make(map[string]cachedLarkProfile),
	}
	familyIdx := 0
	for _, plat := range proj.Platforms {
		if plat.Type != "feishu" && plat.Type != "lark" {
			continue
		}
		familyIdx++
		appID, _ := plat.Options["app_id"].(string)
		appID = strings.TrimSpace(appID)
		b := larkBotBinding{
			PlatformIndex:     familyIdx,
			PlatformType:      plat.Type,
			AppID:             appID,
			ConfiguredProfile: proj.FeishuToolProfileForApp(appID),
		}
		rt.bindings = append(rt.bindings, b)
		if appID != "" {
			rt.byAppID[appID] = b
		}
	}
	return rt
}

func (r *projectLarkCLIRuntime) hasFeishuBindings() bool {
	return len(r.bindings) > 0
}

func (r *projectLarkCLIRuntime) effectiveTTL(ready bool) time.Duration {
	if ready {
		return r.ttl
	}
	if r.negativeTTL > 0 && (r.ttl <= 0 || r.negativeTTL < r.ttl) {
		return r.negativeTTL
	}
	return r.ttl
}

func (r *projectLarkCLIRuntime) probe(ctx context.Context, bypassCache bool) larkcli.ProbeResult {
	if !bypassCache {
		r.mu.Lock()
		if r.probeCached {
			ttl := r.effectiveTTL(r.probeResult.Status == larkcli.StatusReady)
			if ttl > 0 && r.now().Sub(r.probeAt) < ttl {
				res := r.probeResult
				r.mu.Unlock()
				return res
			}
		}
		r.mu.Unlock()
	}

	r.probeMu.Lock()
	defer r.probeMu.Unlock()

	if !bypassCache {
		r.mu.Lock()
		if r.probeCached {
			ttl := r.effectiveTTL(r.probeResult.Status == larkcli.StatusReady)
			if ttl > 0 && r.now().Sub(r.probeAt) < ttl {
				res := r.probeResult
				r.mu.Unlock()
				return res
			}
		}
		r.mu.Unlock()
	}

	res := larkcli.Probe(ctx, r.proc)

	r.mu.Lock()
	r.probeCached = true
	r.probeAt = r.now()
	r.probeResult = res
	r.mu.Unlock()
	return res
}

func (r *projectLarkCLIRuntime) resolveProfile(ctx context.Context, binary string, b larkBotBinding, bypassCache bool) larkcli.ProfileResolution {
	cacheKey := binary + "\x00" + b.AppID + "\x00" + b.ConfiguredProfile
	if !bypassCache {
		r.mu.Lock()
		if cached, ok := r.profiles[cacheKey]; ok {
			ttl := r.effectiveTTL(cached.resolution.Status == larkcli.ProfileReady)
			if ttl > 0 && r.now().Sub(cached.checkedAt) < ttl {
				r.mu.Unlock()
				return cached.resolution
			}
		}
		r.mu.Unlock()
	}

	r.probeMu.Lock()
	defer r.probeMu.Unlock()

	if !bypassCache {
		r.mu.Lock()
		if cached, ok := r.profiles[cacheKey]; ok {
			ttl := r.effectiveTTL(cached.resolution.Status == larkcli.ProfileReady)
			if ttl > 0 && r.now().Sub(cached.checkedAt) < ttl {
				r.mu.Unlock()
				return cached.resolution
			}
		}
		r.mu.Unlock()
	}

	res := larkcli.ResolveVerifiedProfile(ctx, r.proc, binary, r.projectName, b.PlatformIndex, len(r.bindings), b.AppID, b.ConfiguredProfile)

	r.mu.Lock()
	r.profiles[cacheKey] = cachedLarkProfile{resolution: res, checkedAt: r.now()}
	r.mu.Unlock()
	return res
}

// ResolvePlatformTools resolves the exact session environment, PATH directory,
// concise on-demand Skills brief, and capability-manifest entries for platform p.
func (r *projectLarkCLIRuntime) ResolvePlatformTools(ctx context.Context, p core.Platform) core.PlatformToolSessionSpec {
	if !r.hasFeishuBindings() {
		return core.PlatformToolSessionSpec{}
	}

	probe := r.probe(ctx, false)
	if probe.Status != larkcli.StatusReady {
		return r.unavailableSpec(probe.SafeReason(), probe.SafeReasonZH(), probe.Remediation, probe.RemediationZH)
	}

	if p == nil {
		if len(r.bindings) > 1 {
			return r.conditionalMultiBotSpec(probe)
		}
		if len(r.bindings) == 1 {
			res := r.resolveProfile(ctx, probe.BinaryPath, r.bindings[0], false)
			if res.Status != larkcli.ProfileReady {
				return r.unavailableSpec(res.SafeReason(), res.SafeReasonZH(), res.Remediation, res.RemediationZH)
			}
			return r.readySpec(probe, res.ProfileName, res.AppID)
		}
		return r.unavailableSpec(
			"target Feishu/Lark bot identity is unknown",
			"无法确定目标飞书/Lark 机器人身份",
			"Run `"+identity.Command()+" lark-cli doctor` to inspect bot bindings.",
			"请运行 `"+identity.Command()+" lark-cli doctor` 检查机器人绑定。",
		)
	}

	appID := ""
	if binding, ok := p.(core.PlatformBinding); ok {
		appID = strings.TrimSpace(binding.RuntimeBindingID())
	}
	if appID == "" {
		return r.unavailableSpec(
			"receiving platform does not expose a verified bot app_id",
			"当前接收消息的平台未提供可核验的机器人 app_id",
			"Run `"+identity.Command()+" lark-cli doctor` and verify this bot binding.",
			"请运行 `"+identity.Command()+" lark-cli doctor` 核对当前机器人绑定。",
		)
	}

	botBinding, ok := r.byAppID[appID]
	if !ok {
		return r.unavailableSpec(
			"receiving bot is not registered in this project",
			"当前接收任务的机器人未在当前项目中登记",
			"Run `"+identity.Command()+" lark-cli doctor` to inspect configured bot bindings.",
			"请运行 `"+identity.Command()+" lark-cli doctor` 检查已配置的机器人绑定。",
		)
	}

	res := r.resolveProfile(ctx, probe.BinaryPath, botBinding, false)
	if res.Status != larkcli.ProfileReady {
		return r.unavailableSpec(res.SafeReason(), res.SafeReasonZH(), res.Remediation, res.RemediationZH)
	}
	return r.readySpec(probe, res.ProfileName, res.AppID)
}

func (r *projectLarkCLIRuntime) readySpec(probe larkcli.ProbeResult, profileName, appID string) core.PlatformToolSessionSpec {
	var pathDirs []string
	if probe.BinDir != "" {
		pathDirs = []string{probe.BinDir}
	}
	ver := probe.Version
	if ver == "" {
		ver = "detected"
	}
	// Single-block brief with no blank lines so Codex session title extraction
	// cleanly strips the entire capability/tool header before the user message.
	brief := strings.Join([]string{
		"[lark-cli bot tools]",
		fmt.Sprintf("Official lark-cli (%s) is ready for this bot: profile=%q, app_id=%q, identity=bot (LARKSUITE_CLI_PROFILE is already set).", ver, profileName, appID),
		fmt.Sprintf("Before Feishu/Lark API operations, confirm `lark-cli --profile \"$LARKSUITE_CLI_PROFILE\" whoami --as bot` matches app_id %q, and always pass `--profile \"$LARKSUITE_CLI_PROFILE\" --as bot`.", appID),
		"For Feishu/Lark domain workflows, discover built-in skills on demand with `lark-cli skills list`, read only the needed skill with `lark-cli skills read <name>` and specific reference files with `lark-cli skills read <name>/<path>` (or `lark-cli <domain> --help` / `lark-cli schema <service.resource.method>`).",
		"Follow the current task, existing bot permissions, and user preferences. Always keep `--as bot` even when a skill mentions `--as user`; do not switch to user identity or personal profiles. Never run `auth login`, `profile use/remove`, `config strict-mode/default-as`, `lark-cli update`, `lark-cli event consume`, or global skill installers (`npx skills add`), and never expose app_secret, tokens, or private personal data.",
	}, "\n")

	env := []string{
		"LARKSUITE_CLI_PROFILE=" + profileName,
		"LARKSUITE_CLI_NO_UPDATE_NOTIFIER=1",
		"LARKSUITE_CLI_NO_SKILLS_NOTIFIER=1",
	}

	avail := core.CapabilityAvailability{
		State:    core.CapabilityAvailable,
		Reason:   "Official lark-cli and the receiving bot’s verified profile are ready.",
		ReasonZH: "官方 lark-cli 与当前接收任务的机器人身份已就绪。",
	}
	skillsAvail := core.CapabilityAvailability{
		State:    core.CapabilityAvailable,
		Reason:   fmt.Sprintf("Official lark-cli %s exposes %d built-in skills via `lark-cli skills list` and `lark-cli skills read <name>[/<path>]` on demand.", ver, probe.SkillCount),
		ReasonZH: fmt.Sprintf("官方 lark-cli %s 内置 %d 个官方 Skills，可通过 `lark-cli skills list` 与 `lark-cli skills read <name>[/<path>]` 按需读取。", ver, probe.SkillCount),
	}

	return core.PlatformToolSessionSpec{
		Env:         env,
		PathDirs:    pathDirs,
		PromptBrief: brief,
		Tools:       buildLarkCLIManifestTools(avail, skillsAvail),
	}
}

func (r *projectLarkCLIRuntime) conditionalMultiBotSpec(probe larkcli.ProbeResult) core.PlatformToolSessionSpec {
	ver := probe.Version
	if ver == "" {
		ver = "detected"
	}
	avail := core.CapabilityAvailability{
		State:    core.CapabilityConditional,
		Reason:   fmt.Sprintf("Official lark-cli %s is installed; this project has %d Feishu/Lark bots and binds LARKSUITE_CLI_PROFILE to the exact receiving bot when a session starts.", ver, len(r.bindings)),
		ReasonZH: fmt.Sprintf("官方 lark-cli %s 已就绪；当前项目配置了 %d 个飞书/Lark 机器人，会话启动时按实际接收任务的机器人绑定独立 LARKSUITE_CLI_PROFILE。", ver, len(r.bindings)),
	}
	skillsAvail := core.CapabilityAvailability{
		State:    core.CapabilityAvailable,
		Reason:   fmt.Sprintf("Official lark-cli %s exposes %d built-in skills via `lark-cli skills list` and `lark-cli skills read <name>[/<path>]` on demand.", ver, probe.SkillCount),
		ReasonZH: fmt.Sprintf("官方 lark-cli %s 内置 %d 个官方 Skills，可通过 `lark-cli skills list` 与 `lark-cli skills read <name>[/<path>]` 按需读取。", ver, probe.SkillCount),
	}
	return core.PlatformToolSessionSpec{
		Env: []string{
			"LARKSUITE_CLI_PROFILE=" + larkcli.UnboundProfileSentinel,
			"LARKSUITE_CLI_NO_UPDATE_NOTIFIER=1",
			"LARKSUITE_CLI_NO_SKILLS_NOTIFIER=1",
		},
		Tools: buildLarkCLIManifestTools(avail, skillsAvail),
	}
}

func (r *projectLarkCLIRuntime) unavailableSpec(reason, reasonZH, remediation, remediationZH string) core.PlatformToolSessionSpec {
	brief := strings.Join([]string{
		"[lark-cli bot tools]",
		fmt.Sprintf("Official lark-cli is UNAVAILABLE for this bot: %s.", reason),
		fmt.Sprintf("Do NOT invoke `lark-cli`, do NOT fall back to any personal or other bot profile, and do NOT claim Feishu/Lark API operations succeeded. Tell the user the exact repair step: %s", remediation),
	}, "\n")

	avail := core.CapabilityAvailability{
		State:    core.CapabilityUnavailable,
		Reason:   strings.TrimSpace(reason + " " + remediation),
		ReasonZH: strings.TrimSpace(reasonZH + " " + remediationZH),
	}

	return core.PlatformToolSessionSpec{
		Env: []string{
			"LARKSUITE_CLI_PROFILE=" + larkcli.UnboundProfileSentinel,
			"LARKSUITE_CLI_NO_UPDATE_NOTIFIER=1",
			"LARKSUITE_CLI_NO_SKILLS_NOTIFIER=1",
		},
		PromptBrief: brief,
		Tools:       buildLarkCLIManifestTools(avail, avail),
	}
}

func buildLarkCLIManifestTools(cliAvail, skillsAvail core.CapabilityAvailability) []core.AgentToolCapability {
	return []core.AgentToolCapability{
		{
			ID:            "lark-cli",
			Invocation:    `lark-cli --profile "$LARKSUITE_CLI_PROFILE" <domain> <command> --as bot`,
			Description:   "Run official Lark/Feishu CLI operations strictly under the receiving bot's verified profile and `--as bot` identity. Verify `whoami --as bot` matches the current app; never switch global profiles, run `auth login`, or start `event consume`.",
			DescriptionZH: "严格使用当前接收任务机器人的已核验 profile 和 `--as bot` 身份调用官方 Lark/飞书 CLI。调用前通过 `whoami --as bot` 核对当前应用；禁止切换全局默认 profile、执行 `auth login` 或启动 `event consume`。",
			Parameters: []core.CapabilityParameter{
				{Name: "profile", Type: "string", Required: true, Description: "Bound bot profile from LARKSUITE_CLI_PROFILE.", DescriptionZH: "来自 LARKSUITE_CLI_PROFILE 的当前机器人绑定 profile。"},
				{Name: "as", Type: "string", Required: true, AllowedValues: []string{"bot"}, Description: "Effective identity; default and required for bot tasks is `bot`.", DescriptionZH: "生效身份；机器人任务默认且要求使用 `bot`。"},
			},
			Permission: core.CapabilityPermissionLocalAgent,
			ReadOnly:   false,
			SideEffects: []core.CapabilitySideEffect{
				{Kind: "external_service", Description: "Calls Feishu/Lark OpenAPI using existing bot permissions.", DescriptionZH: "使用机器人已有权限调用飞书/Lark OpenAPI。"},
				{Kind: "network", Description: "Makes outbound HTTPS requests to Feishu/Lark.", DescriptionZH: "向飞书/Lark 发起出站 HTTPS 请求。"},
			},
			Fallback: core.CapabilityFallback{
				Mode:          "reject",
				Description:   "If lark-cli is missing, outdated, or the bot profile is unbound/mismatched, fail closed and report the exact `" + identity.Command() + " lark-cli setup` repair command without falling back to a personal or another bot's profile.",
				DescriptionZH: "若 lark-cli 缺失、过旧或机器人 profile 未绑定/不匹配，直接失败关闭并给出 `" + identity.Command() + " lark-cli setup` 修复命令，绝不串用个人默认或其他机器人配置。",
			},
			Availability: cliAvail,
		},
		{
			ID:            "lark-cli-skills",
			Invocation:    `lark-cli skills list | lark-cli skills read <name>[/<path>]`,
			Description:   "Discover and read official built-in Lark/Feishu CLI skills and reference docs on demand without installing global skill copies.",
			DescriptionZH: "按需列举并读取官方 lark-cli 内置 Skills 与参考文档，无需安装全局 Skill 副本。",
			Parameters: []core.CapabilityParameter{
				{Name: "action", Type: "string", Required: true, AllowedValues: []string{"list", "read"}, Description: "List built-in skills or read a specific skill/reference file.", DescriptionZH: "列举内置 Skills 或读取具体 Skill/参考文件。"},
				{Name: "name", Type: "string", Required: false, Description: "Skill name or `<name>/<reference-path>` for `read`.", DescriptionZH: "`read` 时指定的 Skill 名或 `<name>/<参考文件路径>`。"},
			},
			Permission: core.CapabilityPermissionLocalAgent,
			ReadOnly:   true,
			Fallback: core.CapabilityFallback{
				Mode:          "reject",
				Description:   "When built-in skills are unavailable, upgrade official lark-cli via `npm install -g @larksuite/cli@latest` instead of guessing commands or installing global skill copies.",
				DescriptionZH: "内置 Skills 不可用时，通过 `npm install -g @larksuite/cli@latest` 升级官方 lark-cli，不猜测命令也不安装全局副本。",
			},
			Availability: skillsAvail,
		},
	}
}

// LocalDoctorChecks returns full read-only diagnostic results for the local
// operator CLI (`codex-on-lark doctor`, `codex-on-lark lark-cli doctor`,
// and local startup logs), including host binary path and all configured bots.
func (r *projectLarkCLIRuntime) LocalDoctorChecks(ctx context.Context) []core.DoctorCheckResult {
	if !r.hasFeishuBindings() {
		return nil
	}
	probe := r.probe(ctx, true)
	if probe.Status != larkcli.StatusReady {
		return []core.DoctorCheckResult{{
			Name:   "Lark CLI",
			Status: core.DoctorFail,
			Detail: fmt.Sprintf("%s\n   %s", probe.Reason, probe.Remediation),
		}}
	}
	results := []core.DoctorCheckResult{{
		Name:   "Lark CLI",
		Status: core.DoctorPass,
		Detail: fmt.Sprintf("%s (v%s, %d built-in skills)", probe.BinaryPath, probe.Version, probe.SkillCount),
	}}
	for _, b := range r.bindings {
		label := fmt.Sprintf("Lark CLI Profile (%s #%d)", b.PlatformType, b.PlatformIndex)
		if b.AppID == "" || b.AppID == ccconfig.PlaceholderFeishuAppID {
			results = append(results, core.DoctorCheckResult{
				Name:   label,
				Status: core.DoctorFail,
				Detail: "bot app_id is not configured yet; run `" + identity.Command() + " feishu setup` first",
			})
			continue
		}
		res := r.resolveProfile(ctx, probe.BinaryPath, b, true)
		if res.Status != larkcli.ProfileReady {
			results = append(results, core.DoctorCheckResult{
				Name:   label,
				Status: core.DoctorFail,
				Detail: fmt.Sprintf("%s\n   %s", res.Reason, res.Remediation),
			})
			continue
		}
		results = append(results, core.DoctorCheckResult{
			Name:   label,
			Status: core.DoctorPass,
			Detail: fmt.Sprintf("profile %q verified for app %s (--as bot)", res.ProfileName, res.AppID),
		})
	}
	return results
}

// DoctorChecksForPlatform returns sanitized, platform-scoped read-only health
// checks for in-chat `/doctor` and `/doctor` cards. It never exposes local
// host paths, raw CLI stderr, or other bots' profile names / app IDs.
func (r *projectLarkCLIRuntime) DoctorChecksForPlatform(ctx context.Context, p core.Platform) []core.DoctorCheckResult {
	if !r.hasFeishuBindings() {
		return nil
	}
	probe := r.probe(ctx, true)
	if probe.Status != larkcli.StatusReady {
		return []core.DoctorCheckResult{{
			Name:   "Lark CLI",
			Status: core.DoctorFail,
			Detail: fmt.Sprintf("%s\n   %s", probe.SafeReason(), probe.Remediation),
		}}
	}
	ver := probe.Version
	if ver == "" {
		ver = "detected"
	}
	results := []core.DoctorCheckResult{{
		Name:   "Lark CLI",
		Status: core.DoctorPass,
		Detail: fmt.Sprintf("v%s (%d built-in skills)", ver, probe.SkillCount),
	}}

	if p != nil {
		appID := ""
		if binding, ok := p.(core.PlatformBinding); ok {
			appID = strings.TrimSpace(binding.RuntimeBindingID())
		}
		b, ok := r.byAppID[appID]
		if appID == "" || !ok {
			return append(results, core.DoctorCheckResult{
				Name:   "Lark CLI Bot Profile",
				Status: core.DoctorFail,
				Detail: "receiving bot binding could not be verified\n   Run `" + identity.Command() + " lark-cli doctor` locally to inspect bot bindings.",
			})
		}
		res := r.resolveProfile(ctx, probe.BinaryPath, b, true)
		if res.Status != larkcli.ProfileReady {
			return append(results, core.DoctorCheckResult{
				Name:   "Lark CLI Bot Profile",
				Status: core.DoctorFail,
				Detail: fmt.Sprintf("%s\n   %s", res.SafeReason(), res.Remediation),
			})
		}
		return append(results, core.DoctorCheckResult{
			Name:   "Lark CLI Bot Profile",
			Status: core.DoctorPass,
			Detail: "verified (--as bot)",
		})
	}

	verified := 0
	for _, b := range r.bindings {
		if b.AppID == "" || b.AppID == ccconfig.PlaceholderFeishuAppID {
			continue
		}
		res := r.resolveProfile(ctx, probe.BinaryPath, b, true)
		if res.Status == larkcli.ProfileReady {
			verified++
		}
	}
	if verified == len(r.bindings) {
		return append(results, core.DoctorCheckResult{
			Name:   "Lark CLI Bot Profiles",
			Status: core.DoctorPass,
			Detail: fmt.Sprintf("%d/%d verified (--as bot)", verified, len(r.bindings)),
		})
	}
	return append(results, core.DoctorCheckResult{
		Name:   "Lark CLI Bot Profiles",
		Status: core.DoctorFail,
		Detail: fmt.Sprintf("%d/%d verified; run `"+identity.Command()+" lark-cli doctor` locally for details", verified, len(r.bindings)),
	})
}

// larkCLIUpdatePreflight verifies official lark-cli + built-in Skills before
// upgrading an existing installation. Read-only: never installs, updates, or
// disrupts running services/config/sessions. Uses sanitized fixed-category
// reasons because errors may be rendered into in-chat /upgrade cards.
func larkCLIUpdatePreflight(proc larkcli.Process) func(context.Context) error {
	if proc == nil {
		proc = larkcli.RealProcess{}
	}
	return func(ctx context.Context) error {
		probe := larkcli.Probe(ctx, proc)
		if probe.Status == larkcli.StatusReady {
			return nil
		}
		return fmt.Errorf(
			"upgrade preflight blocked: Codex on Lark requires official lark-cli with built-in Skills (%s). Existing service, configuration, and sessions were left untouched. %s Then run `"+identity.Command()+" lark-cli doctor` and retry the update",
			probe.SafeReason(), probe.Remediation,
		)
	}
}

// verifyWebSetupLarkCLI performs a strictly read-only verification of official
// lark-cli, built-in Skills, and bot profile identity for the exact previously
// saved (project, platform_type, binding_fingerprint) target. It never writes
// config, never installs/upgrades packages, and never mutates any profile.
func verifyWebSetupLarkCLI(ctx context.Context, configPath string, req core.FeishuSetupVerifyToolsRequest, proc larkcli.Process) (*core.FeishuSetupVerifyToolsResult, error) {
	if proc == nil {
		proc = larkcli.RealProcess{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}

	res := &core.FeishuSetupVerifyToolsResult{
		ProjectName:        req.ProjectName,
		PlatformType:       req.PlatformType,
		BindingFingerprint: req.BindingFingerprint,
	}

	cfg, err := ccconfig.Load(configPath)
	if err != nil {
		res.BindingMatched = false
		res.LarkCLIReady = false
		res.LarkCLIStatus = "config_unavailable"
		res.LarkCLIReason = "could not read saved project configuration"
		res.LarkCLIRemediation = "Check your configuration file and run `" + identity.Command() + " lark-cli doctor` locally."
		return res, nil
	}

	var matchedAppID string
	var configuredProfile string
	platformIndex := 0
	platformCount := 0
	for _, proj := range cfg.Projects {
		if proj.Name != req.ProjectName {
			continue
		}
		family := 0
		for _, plat := range proj.Platforms {
			if plat.Type != "feishu" && plat.Type != "lark" {
				continue
			}
			family++
			appID, _ := plat.Options["app_id"].(string)
			appID = strings.TrimSpace(appID)
			if plat.Type == req.PlatformType && appID != "" && core.BindingFingerprint(appID) == req.BindingFingerprint {
				matchedAppID = appID
				platformIndex = family
				configuredProfile = proj.FeishuToolProfileForApp(appID)
			}
		}
		platformCount = family
		break
	}

	if matchedAppID == "" {
		res.BindingMatched = false
		res.LarkCLIReady = false
		res.LarkCLIStatus = "binding_mismatch"
		res.LarkCLIReason = "configured bot binding changed or is no longer present for this project"
		res.LarkCLIRemediation = "Refresh this project or run `" + identity.Command() + " lark-cli doctor` locally to verify the current bot binding."
		return res, nil
	}

	res.BindingMatched = true
	repairCmd := larkcli.RepairSetupCommand(req.ProjectName, platformIndex, platformCount)

	probe := larkcli.Probe(ctx, proc)
	if probe.Status != larkcli.StatusReady {
		res.LarkCLIReady = false
		res.LarkCLIStatus = string(probe.Status)
		res.LarkCLIReason = probe.SafeReason()
		res.LarkCLIRemediation = fmt.Sprintf("%s Then run `%s`.", probe.Remediation, repairCmd)
		return res, nil
	}

	prof := larkcli.ResolveVerifiedProfile(ctx, proc, probe.BinaryPath, req.ProjectName, platformIndex, platformCount, matchedAppID, configuredProfile)
	if prof.Status != larkcli.ProfileReady {
		res.LarkCLIReady = false
		res.LarkCLIStatus = string(prof.Status)
		res.LarkCLIReason = prof.SafeReason()
		res.LarkCLIRemediation = prof.Remediation
		return res, nil
	}

	res.LarkCLIReady = true
	res.LarkCLIStatus = string(larkcli.StatusReady)
	return res, nil
}

// attachWebSetupLarkCLIStatus inspects local lark-cli readiness (read-only) and,
// when lark-cli is already ready, binds the saved bot into an isolated profile
// without switching global defaults or running npm install/upgrade from HTTP.
func attachWebSetupLarkCLIStatus(res *core.FeishuSetupSaveResult, saved *ccconfig.FeishuCredentialUpdateResult, req core.FeishuSetupSaveRequest, proc larkcli.Process) {
	if res == nil || saved == nil {
		return
	}
	if proc == nil {
		proc = larkcli.RealProcess{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	platformIndex, platformCount := resolveFeishuFamilySlot(ccconfig.ConfigPath, saved.ProjectName, saved.PlatformAbsIndex)
	repairCmd := larkcli.RepairSetupCommand(saved.ProjectName, platformIndex, platformCount)
	probe := larkcli.Probe(ctx, proc)
	if probe.Status != larkcli.StatusReady {
		ready := false
		res.LarkCLIReady = &ready
		res.LarkCLIStatus = string(probe.Status)
		res.LarkCLIReason = probe.SafeReason()
		res.LarkCLIRemediation = fmt.Sprintf("%s Then run `%s`.", probe.Remediation, repairCmd)
		res.Message = fmt.Sprintf(
			"bot configuration saved for project %q, but required official lark-cli is not ready (%s); no need to scan again",
			saved.ProjectName, probe.SafeReason(),
		)
		return
	}

	target := larkCLITarget{
		ProjectName:   saved.ProjectName,
		PlatformType:  saved.PlatformType,
		PlatformIndex: platformIndex,
		AppID:         req.AppID,
		AppSecret:     req.AppSecret,
	}
	_, err := prepareProjectToolsWithResultInConfig(ctx, ccconfig.ConfigPath, target, larkCLISetupOptions{
		InstallIfMissing:  false,
		UpgradeIfOutdated: false,
		PreserveDefaults:  true,
	}, proc)
	if err != nil {
		ready := false
		res.LarkCLIReady = &ready
		res.LarkCLIStatus = string(larkcli.ProfileError)
		res.LarkCLIReason = "bot lark-cli profile could not be bound or verified"
		res.LarkCLIRemediation = fmt.Sprintf("Run `%s` in your terminal to bind and verify this bot's profile.", repairCmd)
		res.Message = fmt.Sprintf(
			"bot configuration saved for project %q, but required lark-cli profile verification failed; no need to scan again",
			saved.ProjectName,
		)
		return
	}
	ready := true
	res.LarkCLIReady = &ready
	res.LarkCLIStatus = string(larkcli.StatusReady)
}

func resolveFeishuFamilySlot(configPath, projectName string, absIndex int) (platformIndex, platformCount int) {
	cfg, err := ccconfig.Load(configPath)
	if err != nil {
		return 1, 1
	}
	for _, proj := range cfg.Projects {
		if proj.Name != projectName {
			continue
		}
		family := 0
		matched := 0
		for i, plat := range proj.Platforms {
			if plat.Type != "feishu" && plat.Type != "lark" {
				continue
			}
			family++
			if i == absIndex {
				matched = family
			}
		}
		if matched > 0 {
			return matched, family
		}
		if family > 0 {
			return 1, family
		}
	}
	return 1, 1
}
