package core

import (
	"sort"
	"strings"
)

type agentToolDefinition struct {
	id          string
	invocation  string
	description string
	zh          string
	parameters  []CapabilityParameter
	permission  CapabilityPermissionLevel
	readOnly    bool
	effects     []string
	fallback    CapabilityFallback
	probe       string
}

var agentToolDefinitions = []agentToolDefinition{
	{
		id: "capability-manifest", invocation: `codex-on-lark capabilities [--search "keywords"] [--format markdown|json]`,
		description: "Query this runtime's unified, read-only Agent Capability Manifest.", zh: "查询当前运行态统一、只读的 Agent Capability Manifest。", readOnly: true,
		parameters: []CapabilityParameter{
			capabilityParam("search", "string", false, "Natural-language keywords used to filter every manifest section.", "用于过滤 Manifest 全部区段的自然语言关键词。"),
			capabilityParam("format", "string", false, "Output format.", "输出格式。", "markdown", "json"),
			capabilityParam("project", "string", false, "Project name; defaults to CC_PROJECT or the only configured project.", "项目名；默认使用 CC_PROJECT 或唯一项目。"),
			capabilityParam("session-key", "string", false, "Session context; defaults to CC_SESSION_KEY or the only active session.", "会话上下文；默认使用 CC_SESSION_KEY 或唯一活动会话。"),
		},
	},
	{
		id: "configuration-catalog", invocation: `codex-on-lark config capabilities [--search "keywords"] [--key path] [--format markdown|json]`,
		description: "Query the compiled configuration contract without reading current configured values.", zh: "查询已编译的配置契约，不读取当前配置值。", readOnly: true,
		parameters: []CapabilityParameter{
			capabilityParam("search", "string", false, "Natural-language configuration keywords.", "自然语言配置关键词。"),
			capabilityParam("key", "string", false, "Exact configuration path or option key.", "精确配置路径或配置键。"),
			capabilityParam("format", "string", false, "Output format.", "输出格式。", "markdown", "json"),
		},
	},
	{
		id: "send", invocation: "codex-on-lark send [options]",
		description: "Send generated attachments, native media, TTS, or an explicit side-channel message to the current chat.", zh: "向当前聊天发送生成附件、原生媒体、TTS 或明确的旁路消息。", probe: "send",
		parameters: []CapabilityParameter{
			capabilityParam("message", "string", false, "Optional visible text; ordinary Agent replies must not use this tool.", "可选可见文本；普通 Agent 回复不得使用此工具。"),
			{Name: "image", Type: "absolute-path", Repeatable: true, Description: "Local image path. Repeat --image in one call for a gallery on platforms with image_batches; otherwise images are sent individually. Local Markdown image paths are not uploads.", DescriptionZH: "本地图片路径。同一次调用重复 --image，支持 image_batches 的平台会发送图集，否则逐张发送。Markdown 本地图片路径不会自动上传。"},
			{Name: "file", Type: "absolute-path", Repeatable: true, Description: "Generated file path.", DescriptionZH: "生成文件路径。"},
			{Name: "audio", Type: "absolute-path", Repeatable: true, Description: "Audio rendered natively when supported.", DescriptionZH: "支持时以原生方式渲染的音频。"},
			{Name: "video", Type: "absolute-path", Repeatable: true, Description: "Video rendered natively when supported.", DescriptionZH: "支持时以原生方式渲染的视频。"},
			capabilityParam("tts", "string", false, "Text to synthesize and send as speech.", "要合成并以语音发送的文本。"),
		},
		effects:  []string{"filesystem_read", "external_message", "network"},
		fallback: CapabilityFallback{Mode: "media-to-file", Description: "Audio/video fall back to file delivery when the active platform lacks a native media interface; unsupported attachment delivery returns an error.", DescriptionZH: "当前平台缺少原生媒体接口时，音频/视频退化为文件投递；不支持的附件投递会返回错误。"},
	},
	{
		id: "cron", invocation: "codex-on-lark cron <add|list|info|edit|exec|del> [options]",
		description: "Create and manage recurring prompt or shell jobs for the current project/session.", zh: "为当前项目/会话创建和管理周期 Prompt 或 Shell 任务。", probe: "cron",
		parameters: []CapabilityParameter{
			capabilityParam("action", "string", true, "Recurring-job operation.", "周期任务操作。", "add", "list", "info", "edit", "exec", "del"),
			capabilityParam("cron", "cron-expression", false, "Five-field schedule for add/edit.", "add/edit 使用的五段 Cron 表达式。"),
			capabilityParam("prompt", "string", false, "Agent request executed on schedule; mutually exclusive with exec.", "按计划执行的 Agent 请求；与 exec 互斥。"),
			capabilityParam("model", "string", false, "Optional model for prompt jobs only. Requires the active Agent's per_turn_model capability. Omit to inherit; edit model to an empty string to restore inheritance. Does not switch provider or change project/Agent defaults.", "仅用于 Prompt 任务的可选模型。要求当前 Agent 具备 per_turn_model 能力。省略时继承；edit model 为空串恢复继承。不切换 Provider，不修改项目/Agent 默认值。"),
			capabilityParam("reasoning_effort", "string", false, "Optional reasoning effort for prompt jobs only: add --reasoning-effort <value> or edit reasoning_effort <value>. Requires per_turn_reasoning_effort. Can be set without model; supported values and Agent support are validated by the server. Omit to inherit; edit reasoning_effort to an empty string to restore inheritance. Does not change project/Agent defaults.", "仅用于 Prompt 任务的可选推理强度：add --reasoning-effort <value> 或 edit reasoning_effort <value>。要求 per_turn_reasoning_effort 能力。可独立于 model 设置；有效值与 Agent 支持由服务端校验。省略时继承；edit reasoning_effort 为空串恢复继承。不修改项目/Agent 默认值。"),
			capabilityParam("service_tier", "string", false, "Optional prompt-only service tier: add --service-tier <catalog-id> or edit service_tier <catalog-id>. Use the effective model catalog's backend Value, not its display name (Fast may be priority). Omit or edit to an empty string to inherit. Requires a service-tier catalog and TurnOptionsSession at execution; no changes to chat/project defaults.", "仅用于 Prompt 任务的可选服务等级：add --service-tier <目录ID> 或 edit service_tier <目录ID>。使用有效模型目录的后端 Value，不使用显示名（Fast 可能对应 priority）。省略或编辑为空串恢复继承；执行时要求服务等级目录及 TurnOptionsSession，不修改聊天/项目默认值。"),
			capabilityParam("backend", "string", false, "Optional prompt-only session backend: add --backend <value> or edit backend <value>. Codex supports exec and app_server. Requires effective new_per_run and SessionBackendProvider support; invalid values and shell jobs are rejected. Omit or edit to an empty string to inherit the project backend. Applies only to that task session.", "仅用于 Prompt 任务的可选会话后端：add --backend <值> 或 edit backend <值>。Codex 支持 exec 和 app_server。要求有效会话模式为 new_per_run 且 Agent 提供 SessionBackendProvider；无效值和 Shell 任务会被拒绝。省略或编辑为空串时继承项目后端，仅作用于该任务会话。"),
			capabilityParam("exec", "string", false, "Shell command executed on schedule; mutually exclusive with prompt.", "按计划执行的 Shell 命令；与 prompt 互斥。"),
			capabilityParam("job-id", "string", false, "Existing job identifier for info/edit/exec/del.", "info/edit/exec/del 使用的现有任务 ID。"),
		},
		effects:  []string{"scheduled_state", "persistent_state", "agent_turn", "shell_execution", "external_message", "network"},
		fallback: CapabilityFallback{Mode: "reject", Description: "Explicit model, reasoning efforts or service tier overrides on shell jobs or unsupported backends are rejected; invalid values are rejected rather than silently substituted. Omitted overrides inherit existing behavior; no automatic provider switch or replacement model or effort is selected.", DescriptionZH: "Shell 任务或不支持的后端设置显式模型、推理强度或服务等级时拒绝；无效值会被拒绝而非静默替换。省略的覆盖值继承现有行为；不会自动切换 Provider 或选择替代模型或推理强度。"},
	},
	{
		id: "timer", invocation: "codex-on-lark timer <add|list|info|del> [options]",
		description: "Create and manage one-shot delayed prompt or shell jobs.", zh: "创建和管理一次性延迟 Prompt 或 Shell 任务。", probe: "timer",
		parameters: []CapabilityParameter{
			capabilityParam("action", "string", true, "One-shot timer operation.", "一次性定时器操作。", "add", "list", "info", "del"),
			capabilityParam("delay-or-at", "duration|timestamp", false, "Relative delay or absolute local/offset timestamp.", "相对延迟或带本地/时区偏移的绝对时间。"),
			capabilityParam("prompt", "string", false, "Agent request; mutually exclusive with exec.", "Agent 请求；与 exec 互斥。"),
			capabilityParam("exec", "string", false, "Shell command; mutually exclusive with prompt.", "Shell 命令；与 prompt 互斥。"),
			capabilityParam("timer-id", "string", false, "Existing timer identifier for info/del.", "info/del 使用的现有定时器 ID。"),
		},
		effects: []string{"scheduled_state", "persistent_state", "agent_turn", "shell_execution", "external_message", "network"}, fallback: defaultRejectFallback(),
	},
	{
		id: "relay", invocation: "codex-on-lark relay send --to <project> <message>",
		description: "Send a request to another configured project Agent and wait for its response.", zh: "向另一个已配置项目的 Agent 发送请求并等待响应。", probe: "relay",
		parameters: []CapabilityParameter{
			capabilityParam("to", "project-name", true, "Exact target project name from the relay binding.", "Relay 绑定中的精确目标项目名。"),
			capabilityParam("message", "string", true, "Request delivered to the target Agent.", "发送给目标 Agent 的请求。"),
		},
		effects: []string{"agent_turn", "relay_state", "external_message"}, fallback: defaultRejectFallback(),
	},
	{
		id: "agent-session-id", invocation: "codex-on-lark agent-sid",
		description: "Read the backing Agent session ID for the current project/session.", zh: "读取当前项目/会话对应的 Agent session ID。", readOnly: true, probe: "active_session",
	},
	{
		id: "doctor", invocation: "codex-on-lark doctor [--project <name>]",
		description: "Run read-only configuration, dependency, Agent CLI, and platform preflight checks. On macOS, report diagnostic process ancestry and explicitly unprobed privacy permissions; this does not verify daemon or Agent TCC access.", zh: "执行只读的配置、依赖、Agent CLI 与平台预检。在 macOS 上展示诊断进程祖先，并明确隐私权限未探测；不能证明 daemon 或 Agent 的 TCC 权限。", readOnly: true,
		parameters: []CapabilityParameter{capabilityParam("project", "string", false, "Optional project filter.", "可选项目过滤。")},
	},
	{
		id: "feedback", invocation: "codex-on-lark feedback <preview|submit> [options]",
		description: "Preview one complete redacted Foundation Draft, then submit that exact Draft once only when the current user explicitly authorized it.", zh: "先预览一份完整脱敏的 Foundation Draft；仅当当前用户明确授权后，才能一次性提交该精确 Draft。",
		permission: CapabilityPermissionLocalAgent, effects: []string{"external_service", "network"}, probe: "agent_feedback",
		parameters: []CapabilityParameter{
			capabilityParam("action", "string", true, "Feedback operation; preview never performs network I/O.", "反馈操作；preview 绝不发出网络请求。", "preview", "submit"),
			capabilityParam("description", "string", false, "Problem or missing capability for preview.", "用于生成预览的问题或缺失能力。"),
			capabilityParam("approval-token", "opaque-token", false, "One-time token returned by preview and accepted only for the initiating user/session from a live Agent turn.", "preview 返回的一次性 token，仅可由发起用户在同一会话的活动 Agent 回合中使用。"),
		},
		fallback: CapabilityFallback{
			Mode:          "chat-command",
			Description:   "The Agent path fails closed without a live turn credential or exact approval token; an explicit /feedback action in chat submits directly without a preview or second confirmation.",
			DescriptionZH: "缺少活动回合凭证或精确 approval token 时 Agent 路径会失败关闭；聊天内明确触发 /feedback 会直接提交，无需预览或二次确认。",
		},
	},
	{
		id: "daemon-restart", invocation: "codex-on-lark daemon restart",
		description: "Use a random turn-bound credential to schedule a graceful daemon restart after the current Agent turn and accepted queued messages finish.", zh: "使用随机回合凭证，在当前 Agent 回合及已接收排队消息完成后安排 daemon 优雅重启。",
		permission: CapabilityPermissionAdmin, effects: []string{"process_control"}, probe: "deferred_restart",
		fallback: CapabilityFallback{
			Mode:          "chat-command",
			Description:   "The Agent path fails closed when the active-turn runtime endpoint or authorization is unavailable; use the chat /restart command instead. It never falls back to an immediate supervisor restart.",
			DescriptionZH: "活动回合运行态端点或授权不可用时，Agent 路径会变更前失败；请改用聊天 /restart。绝不会退化成立即调用 supervisor 重启。",
		},
	},
}

func (e *Engine) agentToolCapabilities(snapshot capabilitySnapshot) []AgentToolCapability {
	result := make([]AgentToolCapability, 0, len(agentToolDefinitions))
	for _, definition := range agentToolDefinitions {
		availability := available("This Agent tool is compiled into the current build.", "该 Agent 工具已编译进当前构建。")
		if definition.probe != "" {
			availability = e.commandCapabilityAvailability(definition.id, definition.probe, snapshot)
		}
		permission := definition.permission
		if permission == "" {
			permission = CapabilityPermissionLocalAgent
		}
		if permission == CapabilityPermissionAdmin {
			_, adminFrom := e.capabilityProjectPolicy()
			if strings.TrimSpace(adminFrom) == "" {
				availability = unavailable("Requires admin permission, but projects.admin_from is not configured.", "需要管理员权限，但 projects.admin_from 尚未配置。")
			} else if availability.State != CapabilityUnavailable {
				availability = conditional("Requires an exact active Agent turn credential and projects.admin_from authorization; routing and caller identity are read from trusted Engine state at invocation time.", "需要精确的活动 Agent 回合凭证及 projects.admin_from 授权；路由与调用者身份在执行时从可信 Engine 状态读取。")
			}
		}
		fallback := definition.fallback
		if fallback.Mode == "" {
			fallback = defaultRejectFallback()
		}
		parameters := append([]CapabilityParameter(nil), definition.parameters...)
		if definition.id == "cron" {
			if supporter, ok := e.agent.(PerTurnReasoningEffortSupporter); ok && supporter.SupportsPerTurnReasoningEffort() {
				if switcher, ok := e.agent.(ReasoningEffortSwitcher); ok {
					for i := range parameters {
						if parameters[i].Name == "reasoning_effort" {
							parameters[i].AllowedValues = append([]string(nil), switcher.AvailableReasoningEfforts()...)
						}
					}
				}
			}
		}
		result = append(result, AgentToolCapability{
			ID: definition.id, Invocation: definition.invocation, Description: definition.description, DescriptionZH: definition.zh,
			Parameters: parameters, Permission: permission,
			ReadOnly: definition.readOnly, SideEffects: expandSideEffects(definition.effects), Fallback: fallback, Availability: availability,
		})
	}
	if e.platformTools != nil {
		targetPlatform := snapshot.platform
		if targetPlatform == nil && len(e.platforms) == 1 {
			targetPlatform = e.platforms[0]
		}
		spec := e.resolvePlatformTools(targetPlatform)
		result = append(result, spec.Tools...)
	}
	return result
}

func (e *Engine) runtimeAdapterCapabilities(snapshot capabilitySnapshot, includeAll bool) []RuntimeAdapterCapabilities {
	result := []RuntimeAdapterCapabilities{e.agentRuntimeCapabilities()}
	if snapshot.session != nil && snapshot.session.Alive() {
		result = append(result, e.sessionRuntimeCapabilities(snapshot.session))
	} else {
		result = append(result, e.unboundSessionRuntimeCapabilities())
	}
	statuses := e.PlatformStatuses()
	statusByName := make(map[string]PlatformStatus, len(statuses))
	for _, status := range statuses {
		statusByName[status.Name] = status
	}
	platforms := append([]Platform(nil), e.platforms...)
	sort.Slice(platforms, func(i, j int) bool { return platforms[i].Name() < platforms[j].Name() })
	for _, platform := range platforms {
		status := statusByName[platform.Name()]
		result = append(result, e.platformRuntimeCapabilities(platform, status, snapshot))
	}
	if includeAll {
		activeAgents := map[string]bool{e.agent.Name(): true}
		for _, name := range e.configCatalog.Agents {
			if activeAgents[name] {
				continue
			}
			result = append(result, inactiveCompiledAdapter("agent", name))
		}
		activePlatforms := make(map[string]bool, len(platforms))
		for _, platform := range platforms {
			activePlatforms[platform.Name()] = true
		}
		for _, name := range e.configCatalog.Platforms {
			if activePlatforms[name] {
				continue
			}
			result = append(result, inactiveCompiledAdapter("platform", name))
		}
	}
	return result
}

func inactiveCompiledAdapter(kind, name string) RuntimeAdapterCapabilities {
	return RuntimeAdapterCapabilities{
		Kind: kind, Name: name, State: CapabilityUnavailable,
		Reason: "compiled into this build but not active in the current project",
		Capabilities: []RuntimeFeatureCapability{feature(
			"activation",
			"Configure this compiled adapter for the project.",
			"为项目配置该已编译适配器。",
			unavailable("The adapter is not configured in the current project.", "该适配器未配置到当前项目。"),
			CapabilityFallback{Mode: "configure-and-restart", Description: "Inspect its configuration with --all, add it to the project, and restart the runtime.", DescriptionZH: "使用 --all 查看其配置，把它加入项目并重启运行态。"},
		)},
	}
}

func feature(id, description, zh string, availability CapabilityAvailability, fallback CapabilityFallback) RuntimeFeatureCapability {
	if fallback.Mode == "" {
		fallback = CapabilityFallback{Mode: "none", Description: "No alternative behavior is declared.", DescriptionZH: "未声明替代行为。"}
	}
	return RuntimeFeatureCapability{ID: id, Description: description, DescriptionZH: zh, Availability: availability, Fallback: fallback}
}

func interfaceAvailability(ok bool, supported, supportedZH, unsupported, unsupportedZH string) CapabilityAvailability {
	if ok {
		return available(supported, supportedZH)
	}
	return unavailable(unsupported, unsupportedZH)
}

func (e *Engine) agentRuntimeCapabilities() RuntimeAdapterCapabilities {
	name := e.agent.Name()
	result := RuntimeAdapterCapabilities{Kind: "agent", Name: name, State: CapabilityAvailable}
	result.Capabilities = append(result.Capabilities,
		feature("persistent_sessions", "Start and resume persistent interactive Agent sessions.", "启动和恢复持久交互式 Agent 会话。", available("Required by the base Agent interface.", "由基础 Agent 接口保证。"), CapabilityFallback{}),
	)
	recoveryAvailability := unavailable("The Agent does not declare interrupted-turn recovery.", "Agent 未声明中断回合恢复能力。")
	if supporter, ok := e.agent.(TurnRecoverySupporter); ok && supporter.SupportsTurnRecovery() {
		recoveryAvailability = conditional("Requires durable session storage, a rich-card platform with persistent previews, and native submission identity. Only previously accepted ordinary chat work resumes; scheduler jobs and explicit stops are excluded.", "需要持久会话存储、可恢复的富卡片及原生提交身份。只继续已接受的普通聊天，排除定时任务和主动停止。")
	}
	recoveryCapability := feature("interrupted_chat_recovery", "Resume accepted ordinary chat work after a process restart; replay completed answers without rerunning tools.", "进程重启后接续已接受的普通聊天；已完成的结果只补交付，不重跑工具。", recoveryAvailability,
		CapabilityFallback{Mode: "no-auto-resume", Description: "Unsupported backends retain their existing restart behavior. Ambiguous native history or changed permissions fail without a new task.", DescriptionZH: "不支持的后端保留原重启行为。原生记录不明确或权限变化时明确失败，不新开任务。"})
	recoveryCapability.Permission = CapabilityPermissionLocalAgent
	recoveryReadOnly := false
	recoveryCapability.ReadOnly = &recoveryReadOnly
	recoveryCapability.SideEffects = expandSideEffects([]string{"agent_turn", "persistent_state", "external_message", "network"})
	result.Capabilities = append(result.Capabilities, recoveryCapability)

	nativePrompt := false
	if supporter, ok := e.agent.(SystemPromptSupporter); ok {
		nativePrompt = supporter.HasSystemPromptSupport()
	}
	promptAvailability := unavailable("The Agent has neither native prompt injection nor a declared memory file.", "Agent 既不支持原生 Prompt 注入，也未声明记忆文件。")
	if nativePrompt {
		promptAvailability = available("The Agent natively injects codex-on-lark instructions.", "Agent 原生注入 codex-on-lark 指令。")
	} else if _, ok := e.agent.(MemoryFileProvider); ok {
		promptAvailability = conditional("Instructions can be installed into the Agent memory file with /cron setup or /bind setup.", "可通过 /cron setup 或 /bind setup 把指令安装到 Agent 记忆文件。")
	}
	result.Capabilities = append(result.Capabilities, feature("cc_connect_instructions", "Receive codex-on-lark tool and delivery instructions.", "接收 codex-on-lark 工具和投递指令。", promptAvailability, defaultRejectFallback()))

	perTurnModel := false
	if supporter, ok := e.agent.(PerTurnModelSupporter); ok {
		perTurnModel = supporter.SupportsPerTurnModel()
	}
	modelAvailability := interfaceAvailability(perTurnModel,
		"The active Agent declares per-turn model selection; the concrete session is checked when a task runs.", "当前 Agent 声明支持逐回合指定模型；执行任务时仍检查具体会话能力。",
		"The active Agent does not declare per-turn model selection; explicit cron models are rejected.", "当前 Agent 未声明支持逐回合指定模型；Cron 显式模型会被拒绝。")
	modelCapability := feature("per_turn_model", "Use a task model without changing provider or project/Agent defaults.", "为任务使用指定模型，不修改 Provider 或项目/Agent 默认值。", modelAvailability,
		CapabilityFallback{Mode: "reject", Description: "Omit the model to inherit. An explicit unsupported model is never silently replaced or used to switch providers.", DescriptionZH: "省略模型时继承；不支持的显式模型绝不静默替换，也不用于切换 Provider。"})
	modelCapability.Permission = CapabilityPermissionLocalAgent
	modelReadOnly := false
	modelCapability.ReadOnly = &modelReadOnly
	modelCapability.SideEffects = expandSideEffects([]string{"agent_turn", "network"})
	result.Capabilities = append(result.Capabilities, modelCapability)

	perTurnReasoning := false
	if supporter, ok := e.agent.(PerTurnReasoningEffortSupporter); ok {
		if switcher, ok := e.agent.(ReasoningEffortSwitcher); ok {
			perTurnReasoning = supporter.SupportsPerTurnReasoningEffort() && len(switcher.AvailableReasoningEfforts()) > 0
		}
	}
	reasoningAvailability := interfaceAvailability(perTurnReasoning,
		"The active Agent declares per-turn reasoning effort selection and a non-empty effort catalog; the concrete session is checked when a task runs.", "当前 Agent 声明支持逐回合指定推理强度并提供非空强度目录；执行任务时仍检查具体会话能力。",
		"The active Agent must declare per-turn reasoning effort support and provide a non-empty catalog through ReasoningEffortSwitcher; explicit cron reasoning efforts are rejected without both.", "当前 Agent 必须声明逐回合推理强度支持并通过 ReasoningEffortSwitcher 提供非空目录；缺少任一条件都会拒绝 Cron 显式推理强度。")
	reasoningCapability := feature("per_turn_reasoning_effort", "Use a task reasoning effort independently of its model without changing project/Agent defaults.", "为任务独立指定推理强度，无需指定模型，不修改项目/Agent 默认值。", reasoningAvailability,
		CapabilityFallback{Mode: "reject", Description: "Omit the reasoning effort to inherit. Unsupported efforts are rejected, never silently replaced; supported values are exposed on the cron tool parameter when the Agent declares them.", DescriptionZH: "省略推理强度时继承；不支持的强度会被拒绝，绝不静默替换。Agent 声明的有效值通过 cron 工具参数提供。"})
	reasoningCapability.Permission = CapabilityPermissionLocalAgent
	reasoningReadOnly := false
	reasoningCapability.ReadOnly = &reasoningReadOnly
	reasoningCapability.SideEffects = expandSideEffects([]string{"agent_turn", "network"})
	result.Capabilities = append(result.Capabilities, reasoningCapability)

	_, hasTierCatalog := e.agent.(ServiceTierCatalog)
	tierAvailability := conditional("The Agent declares a service-tier catalog; the effective model's allowed backend IDs and concrete session TurnOptions support are validated when the task runs.", "Agent 声明服务等级目录；任务执行时验证有效模型允许的后端 ID 及具体会话 TurnOptions 支持。")
	if !hasTierCatalog {
		tierAvailability = conditional("No Agent-level catalog is declared; an active session must provide a service-tier catalog and TurnOptions support or the explicit override is rejected.", "Agent 未声明服务等级目录；活动会话必须提供服务等级目录及 TurnOptions 支持，否则拒绝显式覆盖。")
	}
	tierCapability := feature("per_turn_service_tier", "Override the service tier for a prompt Cron job independently of model and reasoning effort, without changing chat/project defaults. Values are model-specific backend catalog IDs, not display names.", "为 Prompt Cron 任务独立覆盖服务等级，无需设置模型或推理强度，不修改聊天/项目默认值。取值是模型专属后端目录 ID，不是显示名。", tierAvailability,
		CapabilityFallback{Mode: "reject", Description: "Omit or clear service_tier to inherit. Shell jobs, unavailable catalogs, unsupported sessions and invalid model tiers reject explicit values; never silently substitute a tier or provider.", DescriptionZH: "省略或清空 service_tier 时继承。Shell 任务、目录不可用、会话不支持或等级不适用于模型时拒绝显式值；不静默替换等级或 Provider。"})
	tierCapability.Permission = CapabilityPermissionLocalAgent
	tierReadOnly := false
	tierCapability.ReadOnly = &tierReadOnly
	tierCapability.SideEffects = expandSideEffects([]string{"agent_turn", "network"})
	result.Capabilities = append(result.Capabilities, tierCapability)

	_, hasSessionBackend := e.agent.(SessionBackendProvider)
	backendAvailability := interfaceAvailability(hasSessionBackend,
		"The Agent supports a task-scoped backend adapter; valid values are checked before each run.", "Agent 支持任务专属后端适配器；每轮执行前验证有效值。",
		"The Agent does not implement SessionBackendProvider; explicit Cron backends are rejected.", "Agent 未实现 SessionBackendProvider；Cron 显式后端会被拒绝。")
	backendCapability := feature("cron_backend", "Select a backend for a new-per-run prompt Cron session while retaining the project backend for ordinary chat.", "为 new_per_run Prompt Cron 会话选择后端，普通聊天继续使用项目后端。", backendAvailability,
		CapabilityFallback{Mode: "reject", Description: "Omit or clear backend to inherit. Explicit overrides require a new-per-run prompt job and Agent support; unsupported backends reject the task.", DescriptionZH: "省略或清空 backend 时继承。显式覆盖要求 new_per_run Prompt 任务与 Agent 支持；不支持的后端会拒绝任务。"})
	backendCapability.Permission = CapabilityPermissionLocalAgent
	backendReadOnly := false
	backendCapability.ReadOnly = &backendReadOnly
	backendCapability.SideEffects = expandSideEffects([]string{"agent_process", "agent_turn", "network"})
	result.Capabilities = append(result.Capabilities, backendCapability)
	result.Capabilities = append(result.Capabilities, e.scheduledProgressCapability())

	type agentProbe struct {
		id, description, zh, fallback, fallbackZH string
		ok                                        bool
	}
	_, history := e.agent.(HistoryProvider)
	_, authorizer := e.agent.(ToolAuthorizer)
	_, providers := e.agent.(ProviderSwitcher)
	_, memory := e.agent.(MemoryFileProvider)
	_, models := e.agent.(ModelSwitcher)
	_, reasoning := e.agent.(ReasoningEffortSwitcher)
	_, speed := e.agent.(ServiceTierCatalog)
	_, usage := e.agent.(UsageReporter)
	_, compressor := e.agent.(ContextCompressor)
	_, commands := e.agent.(CommandProvider)
	_, skills := e.agent.(SkillProvider)
	_, deleter := e.agent.(SessionDeleter)
	_, titles := e.agent.(SessionTitleProvider)
	_, workdir := e.agent.(WorkDirSwitcher)
	_, modes := e.agent.(ModeSwitcher)
	_, diagnostics := e.agent.(AgentDiagnosticProvider)
	probes := []agentProbe{
		{"feedback_diagnostics", "Read bounded cached facts for user-approved feedback.", "读取用于用户授权反馈的有界缓存诊断。", "Reports mark unsupported backend fields as unavailable.", "报告如实标记后端不支持的诊断字段。", diagnostics},
		{"history", "Read backing Agent conversation history.", "读取 Agent 后端会话历史。", "Engine-local history remains available.", "仍可使用 Engine 本地历史。", history},
		{"tool_authorization", "Dynamically pre-authorize Agent tools.", "动态预授权 Agent 工具。", "Use the Agent's configured permission mode.", "使用 Agent 已配置的权限模式。", authorizer},
		{"provider_switching", "Switch configured API providers.", "切换已配置 API Provider。", "No runtime provider switch is available.", "无法在运行态切换 Provider。", providers},
		{"memory_files", "Read or append project/global Agent memory files.", "读取或追加项目/全局 Agent 记忆文件。", "Memory commands are unavailable.", "记忆命令不可用。", memory},
		{"model_switching", "Switch the Agent model.", "切换 Agent 模型。", "Keep the constructor-configured model.", "保留构造时配置的模型。", models},
		{"reasoning_effort", "Switch reasoning effort.", "切换推理强度。", "Keep the Agent's configured/default effort.", "保留 Agent 已配置/默认的推理强度。", reasoning},
		{"service_tier", "Query model-supported speeds and save the current conversation's speed for subsequent turns.", "查询模型支持的速度，为当前会话保存后续回合的速度。", "Keep the Agent default; unavailable model catalogs or unsupported sessions reject changes.", "保留 Agent 默认值；模型目录不可用或会话不支持时拒绝变更。", speed},
		{"usage_reporting", "Report provider quota usage.", "报告 Provider 配额用量。", "Usage reporting is unavailable.", "用量报告不可用。", usage},
		{"context_compression", "Compress active conversation context.", "压缩活动会话上下文。", "Start a new session when context must be reset.", "需要重置上下文时创建新会话。", compressor},
		{"custom_command_discovery", "Discover Agent-native command files.", "发现 Agent 原生命令文件。", "Only config-defined custom commands are available.", "仅可使用配置定义的自定义命令。", commands},
		{"skill_discovery", "Discover Agent Skills from SKILL.md.", "从 SKILL.md 发现 Agent Skills。", "No Agent Skill directories are declared.", "未声明 Agent Skill 目录。", skills},
		{"session_deletion", "Delete backing Agent sessions.", "删除 Agent 后端会话。", "Only codex-on-lark session metadata can be removed.", "只能移除 codex-on-lark 会话元数据。", deleter},
		{"session_titles", "Read backing Agent session titles.", "读取 Agent 后端会话标题。", "Use codex-on-lark local session names.", "使用 codex-on-lark 本地会话名。", titles},
		{"workdir_switching", "Switch the Agent working directory.", "切换 Agent 工作目录。", "Keep the configured working directory.", "保留已配置工作目录。", workdir},
		{"permission_modes", "Switch Agent permission modes.", "切换 Agent 权限模式。", "Keep the constructor-configured permission behavior.", "保留构造时配置的权限行为。", modes},
	}
	for _, probe := range probes {
		availability := interfaceAvailability(probe.ok,
			"The active Agent implements this capability.", "当前 Agent 实现了该能力。",
			"The active Agent does not implement this capability.", "当前 Agent 未实现该能力。")
		result.Capabilities = append(result.Capabilities, feature(probe.id, probe.description, probe.zh, availability,
			CapabilityFallback{Mode: "degrade", Description: probe.fallback, DescriptionZH: probe.fallbackZH}))
	}

	steerAvailability := unavailable("The active Agent does not declare native steer.", "当前 Agent 未声明原生 steer。")
	steerFallback := CapabilityFallback{Mode: "queue", Description: "Busy messages fall back to the session FIFO.", DescriptionZH: "忙时消息退化到会话 FIFO。"}
	if info, ok := e.agent.(NativeSteerDoctorInfo); ok {
		availableSteer, detail := info.NativeSteerStatus()
		if availableSteer {
			steerAvailability = available(detail, "当前 Agent 后端声明原生 steer 可用。")
		} else {
			steerAvailability = unavailable(detail, "当前 Agent 后端不支持原生 steer；忙时消息退化到 FIFO。")
		}
	}
	result.Capabilities = append(result.Capabilities, feature("native_steer", "Append input to the turn already in flight.", "把输入并入正在执行的回合。", steerAvailability, steerFallback))
	return result
}

type sessionRuntimeCapabilitySpec struct {
	id, description, zh                    string
	unboundDescription, unboundZH          string
	fallback, fallbackZH                   string
	unavailableReason, unavailableReasonZH string
	readOnly                               bool
	fallbackMode                           string
	supported                              func(AgentSession) bool
}

var sessionRuntimeCapabilitySpecs = []sessionRuntimeCapabilitySpec{
	{id: "interrupted_turn_recovery", description: "Reconcile a saved submission identity before continuing an interrupted turn.", zh: "先核对已保存的提交身份，再接续中断回合。", unboundDescription: "Reconcile and continue an interrupted turn.", unboundZH: "核对并接续中断回合。", fallback: "Do not replay unknown submissions or grant pending permissions.", fallbackZH: "不重放身份不明的提交，不代替用户授予权限。", supported: func(session AgentSession) bool { _, ok := session.(TurnRecoverySession); return ok }},
	{id: "model_provider_identity", description: "Inspect the provider identity captured by the backend session without exposing its value.", zh: "检查后端会话创建时记录的 Provider 身份能力，不公开配置值。", unboundDescription: "Inspect the session's captured provider identity.", unboundZH: "检查会话创建时记录的 Provider 身份。", readOnly: true, fallbackMode: "reject", fallback: "Provider-switching Agents require session identity for pinned group turns; reconnect a mismatched session before retrying.", fallbackZH: "可切换 Provider 的 Agent 执行群固定模型请求时必须能确认会话身份；会话不匹配时重新连接后重试。", supported: func(session AgentSession) bool { _, ok := session.(ModelProviderSession); return ok }},
	{id: "feedback_diagnostics", description: "Capture cached turn and transport diagnostics without probing the backend.", zh: "读取缓存的回合和传输诊断，不额外探测后端。", unboundDescription: "Capture cached feedback diagnostics.", unboundZH: "读取缓存的反馈诊断。", fallback: "Reports include host observations and mark unsupported backend fields as unavailable.", fallbackZH: "报告保留宿主观测，并标记后端不支持的字段。", supported: func(session AgentSession) bool { _, ok := session.(AgentDiagnosticProvider); return ok }},
	{id: "turn_options", description: "Apply model, reasoning, service tier, or answer profile to one turn.", zh: "为单个回合应用模型、推理强度、服务等级或回答档位。", unboundDescription: "Apply runtime settings to one turn.", unboundZH: "为单个回合应用运行时设置。", fallback: "Use persistent Agent defaults when no override is requested; explicit unsupported cron models are rejected.", fallbackZH: "未请求覆盖时使用 Agent 持久默认值；不支持的 Cron 显式模型会被拒绝。", supported: func(session AgentSession) bool { _, ok := session.(TurnOptionsSession); return ok }},
	{id: "steer", description: "Append input to the active turn.", zh: "把输入并入当前回合。", unboundDescription: "Append input to the active turn.", unboundZH: "把输入并入当前回合。", fallback: "Use FIFO for ordinary busy messages; /ps rejects when it cannot safely supplement.", fallbackZH: "普通忙时消息使用 FIFO；/ps 无法安全补充时会拒绝。", supported: func(session AgentSession) bool { _, ok := session.(SteerableSession); return ok }},
	{id: "context_usage", description: "Report live context-window usage.", zh: "报告实时上下文窗口用量。", unboundDescription: "Report live context-window usage.", unboundZH: "报告实时上下文窗口用量。", fallback: "No live context percentage is shown.", fallbackZH: "不显示实时上下文百分比。", unavailableReason: "Session context usage is intentionally unavailable because no production tool or API reads a session-level value.", unavailableReasonZH: "会话上下文用量已明确不可用，因为当前没有生产工具或 API 读取会话级数值。"},
	{id: "user_stop_close", description: "Close promptly on user stop while preserving completion-hook grace during normal cleanup.", zh: "用户停止时尽快关闭，正常清理时保留完成 Hook 的等待时间。", unboundDescription: "Use a separate close budget for user stop.", unboundZH: "对用户停止使用独立关闭时限。", fallback: "Use the adapter normal close policy within the host teardown limit.", fallbackZH: "在宿主关闭时限内使用适配器的正常关闭策略。", supported: func(session AgentSession) bool { _, ok := session.(AgentSessionStopCloser); return ok }},
	{id: "cancel_turn", description: "Cancel the current turn without destroying the process.", zh: "取消当前回合而不销毁进程。", unboundDescription: "Cancel the active turn.", unboundZH: "取消活动回合。", fallback: "Close and recreate the Agent session when cancellation is required.", fallbackZH: "需要取消时关闭并重建 Agent 会话。", supported: func(session AgentSession) bool { _, ok := session.(AgentSessionCanceller); return ok }},
	{id: "live_mode", description: "Apply a permission-mode change to the live process.", zh: "把权限模式变更应用到活动进程。", unboundDescription: "Apply a permission-mode change live.", unboundZH: "实时应用权限模式变更。", fallback: "Apply the mode on the next session.", fallbackZH: "在下一个会话中应用模式。", supported: func(session AgentSession) bool { _, ok := session.(LiveModeSwitcher); return ok }},
	{id: "set_session_title", description: "Persist a title in the backing Agent session.", zh: "在 Agent 后端会话中持久化标题。", unboundDescription: "Persist a backing Agent session title.", unboundZH: "持久化 Agent 后端会话标题。", fallback: "Keep the title in codex-on-lark session metadata.", fallbackZH: "仅在 codex-on-lark 会话元数据中保存标题。", supported: func(session AgentSession) bool { _, ok := session.(SessionTitleSetter); return ok }},
	{id: "initial_session_title", description: "Initialize the backing Agent title from the first real request.", zh: "根据首个真实请求初始化 Agent 后端标题。", unboundDescription: "Initialize a fresh backing Agent title.", unboundZH: "初始化新 Agent 后端会话标题。", fallback: "Use the local fallback session title.", fallbackZH: "使用本地回退会话标题。", supported: func(session AgentSession) bool { _, ok := session.(InitialSessionTitleSetter); return ok }},
}

func (e *Engine) sessionRuntimeCapabilities(session AgentSession) RuntimeAdapterCapabilities {
	result := RuntimeAdapterCapabilities{Kind: "session", Name: e.agent.Name() + ":active", State: CapabilityAvailable}
	for _, item := range sessionRuntimeCapabilitySpecs {
		availability := unavailable(item.unavailableReason, item.unavailableReasonZH)
		if item.unavailableReason == "" {
			availability = interfaceAvailability(item.supported(session), "The active session implements this capability.", "当前活动会话实现了该能力。", "The active session does not implement this capability.", "当前活动会话未实现该能力。")
		}
		if item.id == "steer" {
			if info, ok := e.agent.(NativeSteerDoctorInfo); ok {
				native, detail := info.NativeSteerStatus()
				if native {
					availability = available(detail, "当前 Agent 后端声明原生 steer 可用。")
				} else {
					availability = unavailable(detail, "当前 Agent 后端不支持原生 steer。")
				}
			}
		}
		fallbackMode := item.fallbackMode
		if fallbackMode == "" {
			fallbackMode = "degrade"
		}
		capability := feature(item.id, item.description, item.zh, availability, CapabilityFallback{Mode: fallbackMode, Description: item.fallback, DescriptionZH: item.fallbackZH})
		if item.readOnly {
			readOnly := true
			capability.ReadOnly = &readOnly
		}
		result.Capabilities = append(result.Capabilities, capability)
	}
	result.Capabilities = append(result.Capabilities, automaticSessionRecoveryCapability(session))
	return result
}

func (e *Engine) unboundSessionRuntimeCapabilities() RuntimeAdapterCapabilities {
	result := RuntimeAdapterCapabilities{Kind: "session", Name: e.agent.Name() + ":unbound", State: CapabilityConditional, Reason: "No active Agent session is bound to this query."}
	for _, item := range sessionRuntimeCapabilitySpecs {
		availability := conditional("Availability is resolved after an Agent session is active.", "Agent 会话启动后才能判断可用性。")
		fallback := defaultRejectFallback()
		if item.unavailableReason != "" {
			availability = unavailable(item.unavailableReason, item.unavailableReasonZH)
			fallback = CapabilityFallback{Mode: "degrade", Description: item.fallback, DescriptionZH: item.fallbackZH}
		}
		capability := feature(item.id, item.unboundDescription, item.unboundZH, availability, fallback)
		if item.readOnly {
			readOnly := true
			capability.ReadOnly = &readOnly
		}
		result.Capabilities = append(result.Capabilities, capability)
	}
	result.Capabilities = append(result.Capabilities, automaticSessionRecoveryCapability(nil))
	return result
}

func (e *Engine) platformRuntimeCapabilities(platform Platform, status PlatformStatus, snapshot capabilitySnapshot) RuntimeAdapterCapabilities {
	state := CapabilityAvailable
	reason := ""
	if status.Standby() {
		state = CapabilityConditional
		reason = strings.TrimSpace(redactFeedbackText(status.Err.Error()))
	} else if status.Err != nil {
		state = CapabilityUnavailable
		reason = strings.TrimSpace(redactFeedbackText(status.Err.Error()))
	} else if !status.Usable() {
		state = CapabilityConditional
		reason = "waiting for platform readiness"
	}
	result := RuntimeAdapterCapabilities{Kind: "platform", Name: platform.Name(), State: state, Reason: reason}
	platformAvailability := func(ok bool) CapabilityAvailability {
		if state == CapabilityUnavailable {
			return unavailable("The platform transport is unavailable: "+reason, "平台传输当前不可用。")
		}
		if state == CapabilityConditional && ok {
			return conditional("The adapter implements this capability but is still waiting for readiness.", "适配器实现了该能力，但仍在等待 Ready。")
		}
		return interfaceAvailability(ok, "The active platform adapter implements this capability.", "当前平台适配器实现了该能力。", "The active platform adapter does not implement this capability.", "当前平台适配器未实现该能力。")
	}
	result.Capabilities = append(result.Capabilities, feature("text", "Send and reply with text.", "发送和回复文本。", platformAvailability(true), CapabilityFallback{}))

	type platformProbe struct {
		id, description, zh, fallbackMode, fallback, fallbackZH string
		ok                                                      bool
	}
	_, rich := platform.(RichCardSupporter)
	_, cards := platform.(CardSender)
	_, streamingCards := platform.(StreamingCardPlatform)
	_, buttons := platform.(InlineButtonSender)
	_, images := platform.(ImageSender)
	batchSender, hasBatchSender := platform.(ImageBatchSender)
	imageBatches := images && hasBatchSender && batchSender.ImageBatchSize() > 1
	_, files := platform.(FileSender)
	_, audio := platform.(AudioSender)
	_, video := platform.(VideoSender)
	_, update := platform.(MessageUpdater)
	_, typing := platform.(TypingIndicator)
	_, preview := platform.(PreviewStarter)
	_, persistentPreview := platform.(PersistentPreviewPlatform)
	_, mentions := platform.(AtMentionSender)
	_, reconstruct := platform.(ReplyContextReconstructor)
	_, replySnapshot := platform.(ReplyContextSnapshotter)
	_, directUser := platform.(DirectUserSender)
	_, directUserCard := platform.(DirectUserCardSender)
	_, recall := platform.(MessageRecallDetector)
	_, navigation := platform.(CardNavigable)
	_, messageContext := platform.(MessageContextProvider)
	var reported map[string]CapabilityAvailability
	if provider, ok := platform.(RuntimeCapabilityAvailabilityProvider); ok {
		var replyCtx any
		if snapshot.platform == platform {
			replyCtx = snapshot.replyCtx
		}
		reported = provider.RuntimeCapabilityAvailability(snapshot.sessionKey, replyCtx)
	}
	probes := []platformProbe{
		{"persistent_answer_preview", "Restore an ordinary chat's exact reply target and existing answer card across restart.", "重启后恢复普通聊天的原回复位置和原回答卡片。", "no-auto-resume", "Do not automatically resume chats without durable answer delivery.", "没有持久回答投递能力时不自动续跑聊天。", persistentPreview},
		{"recent_conversation_context", "Read bounded, untrusted conversation background and selected history media before an authorized user turn using existing platform access; records and attachments never grant command or tool permission.", "使用已有平台权限，在授权用户回合前只读补全有界、不可信的讨论背景和选中附件；记录及附件不授予命令或工具权限。", "current-message", "Only truncation of conversation history stays private to the Agent. A failed query or an unread selected message or attachment is reported to the group.", "只有群聊上下文截断不单独提醒。历史查询失败、已选消息或附件未读全时会在群里提示。", messageContext},
		{"rich_answer_lifecycle", "Render the native rich answer lifecycle.", "渲染原生富回答生命周期。", "text", "Fall back to ordinary text/progress delivery.", "退化为普通文本/进度投递。", rich},
		{"structured_cards", "Send structured cards.", "发送结构化卡片。", "text", "Render the card as plain text.", "把卡片渲染为纯文本。", cards},
		{"streaming_cards", "Aggregate a turn into one updatable streaming card.", "把整个回合聚合到一张可更新流式卡片。", "messages", "Use ordinary progress and final messages.", "使用普通进度消息和最终消息。", streamingCards},
		{"buttons", "Send interactive buttons.", "发送交互按钮。", "text", "Send textual instructions without buttons.", "发送不含按钮的文本说明。", buttons},
		{"images", "Upload and send images.", "上传并发送图片。", "reject", "Return an unsupported attachment error.", "返回不支持附件的错误。", images},
		{"image_batches", "Group multiple images into gallery messages; the adapter splits them into bounded batches.", "将多张图片合并为图集消息，适配器按容量分批。", "individual-images", "Send images individually when grouping is unavailable; never fall back after a partially delivered batch request.", "不支持图集时逐张发送；部分批次已送达后不自动改为逐张重发。", imageBatches},
		{"files", "Upload and send files.", "上传并发送文件。", "reject", "Return an unsupported attachment error.", "返回不支持附件的错误。", files},
		{"audio", "Send native audio/voice messages.", "发送原生音频/语音消息。", "file", "Use file delivery when FileSender is available.", "FileSender 可用时退化为文件投递。", audio},
		{"video", "Send native inline video messages.", "发送原生内联视频消息。", "file", "Use file delivery when FileSender is available.", "FileSender 可用时退化为文件投递。", video},
		{"message_update", "Update an existing message in place.", "原地更新已有消息。", "new-message", "Send a new/final message instead of patching.", "不原地更新，改为发送新消息/最终消息。", update},
		{"typing", "Show a typing or processing indicator.", "显示输入中或处理中指示。", "silent", "Continue without a typing indicator.", "不显示输入指示但继续处理。", typing},
		{"preview", "Start and update a streaming preview.", "启动并更新流式预览。", "final-only", "Deliver the final answer without a live preview.", "不显示实时预览，仅投递最终回答。", preview},
		{"mentions", "Send native mention notifications.", "发送原生 @ 通知。", "visible-text", "Render mention text without guaranteed notification semantics.", "显示 @ 文本，但不保证通知语义。", mentions},
		{"reply_context_reconstruction", "Reconstruct a proactive reply target from a session key.", "根据 session key 重建主动回复目标。", "reject", "Persistent proactive delivery is unavailable.", "持久主动投递不可用。", reconstruct},
		{"reply_target_snapshot", "Persist and restore a concrete reply target independently from session identity.", "将具体回复目标与 session identity 分离并持久恢复。", "session-key", "Fall back to session-key reconstruction when the target shape permits it.", "目标结构允许时退化为 session-key 重建。", replySnapshot},
		{"direct_user_messages", "Send proactive private messages to an explicit platform user ID without borrowing a recent chat/session.", "按明确的平台 user ID 主动私聊，不借用最近 chat/session。", "reject", "Reject when no explicit direct-user target exists; never fall back to a recent group or topic.", "没有明确私聊目标时拒绝；绝不回退最近群聊或话题。", directUser},
		{"direct_user_cards", "Send actionable structured cards to an explicit private user target.", "向明确的私聊用户目标发送可操作结构化卡片。", "direct-text", "Fall back to a private text message for the same explicit user.", "退化为发送给同一明确用户的私聊文本。", directUserCard},
		{"direct_user_form_receipts", "Replace an owner-bound private card with a receipt for one submitted text field.", "将绑定用户的私聊卡片更新为单个文本字段的提交回执。", "no-form", "Omit the editable form field.", "不展示可编辑的表单字段。", false},
		{"message_recall_detection", "Detect whether the triggering message was recalled.", "检测触发消息是否已撤回。", "best-effort", "Continue without recall detection.", "无法检测撤回时按尽力而为继续。", recall},
		{"card_navigation", "Navigate interactive cards in place.", "原地导航交互卡片。", "new-card", "Send a replacement card or text response.", "发送替换卡片或文本回复。", navigation},
	}
	for _, item := range probes {
		availability := platformAvailability(item.ok)
		if state == CapabilityAvailable {
			if dynamic, ok := reported[item.id]; ok {
				availability = dynamic
			}
		}
		result.Capabilities = append(result.Capabilities, feature(item.id, item.description, item.zh, availability, CapabilityFallback{Mode: item.fallbackMode, Description: item.fallback, DescriptionZH: item.fallbackZH}))
	}

	notifier, canNotify := platform.(TurnCompletionNotifier)
	notificationAvailability := platformAvailability(canNotify)
	if canNotify && state == CapabilityAvailable {
		if !notifier.CompletionNotificationsEnabled() {
			notificationAvailability = unavailable("Private completion notifications are disabled; enable completion_notify and configure explicit completion_notify_users.", "私聊完成通知未启用；需启用 completion_notify 并配置明确的 completion_notify_users。")
		} else {
			notificationAvailability = conditional("Enabled for explicitly configured turn owners after successful visible answers; sends with the same bot identity and requires private-send access.", "已为明确配置的回合发起人启用，成功投递可见答复后由同一机器人立即私聊通知；依赖私聊发送权限。")
		}
	}
	notification := feature("completion_notification",
		"Immediately send the turn owner one private completion notification with a link to the original conversation. No extra topic message, read-status query, waiting period or later reminder. Works independently of the agent backend.",
		"任务答复成功送达后立即私聊发起人一次，附原对话链接；不在原话题追加通知，不查询已读，不等待或延迟提醒，与 Agent 后端无关。",
		notificationAvailability, CapabilityFallback{Mode: "skip", Description: "Keep the delivered answer; use the known conversation link if message lookup fails, and do not replay uncertain private sends.", DescriptionZH: "保留已投递回答；消息查询失败时使用已知对话链接，私聊发送结果不确定时不重发。"})
	readOnly := false
	notification.Permission = CapabilityPermissionConditional
	notification.ReadOnly = &readOnly
	notification.SideEffects = expandSideEffects([]string{"persistent_state", "network", "external_message"})
	result.Capabilities = append(result.Capabilities, notification)

	directAvailability := platformAvailability(directUser && directUserCard)
	if directUser && directUserCard && state == CapabilityAvailable {
		selected, _, unique := e.directUserNoticePlatform()
		disabled, _ := e.capabilityProjectPolicy()
		switch {
		case !unique || selected != platform || len(e.explicitAdminUserIDs()) == 0:
			directAvailability = unavailable("Requires explicit administrators and this bot as the selected or only private sender.", "需要明确指定管理员，且该机器人须为指定或唯一的私聊发送方。")
		case disabled["upgrade"]:
			directAvailability = unavailable("The project disables /upgrade.", "项目已禁用 /upgrade。")
		default:
			directAvailability = conditional("Requires a fresh private reminder, its authorized recipient and a matching release and channel.", "仅限私聊提醒的授权收件人使用，提醒须有效且版本和通道匹配。")
		}
	}
	upgrade, _ := builtinCommandByID("upgrade")
	directUpdate := feature("direct_update", "Install the advertised release from a private reminder after tasks finish, then restart the service.", "从私聊提醒一键升级，等待任务结束后安装所示版本并重启服务。",
		directAvailability, CapabilityFallback{Mode: "review", Description: "Use /upgrade to review and confirm when permitted.", DescriptionZH: "有权限时用 /upgrade 查看并确认更新。"})
	directUpdate.Permission = commandPermission(upgrade)
	directUpdate.ReadOnly = &upgrade.readOnly
	directUpdate.SideEffects = expandSideEffects(upgrade.effects)
	result.Capabilities = append(result.Capabilities, directUpdate)

	_, acceptsCardHooks := platform.(CardActionHookSource)
	cardHookAvailability := platformAvailability(acceptsCardHooks)
	if acceptsCardHooks && state == CapabilityAvailable {
		if !e.hooks.handlesEvent(HookEventCardAction) {
			cardHookAvailability = unavailable("No named card.action hook is configured for this project.", "当前项目未配置命名 card.action Hook。")
		} else {
			cardHookAvailability = conditional("Authenticated card buttons select a configured named handler in this project. Accepted handlers run asynchronously with submitted JSON data.", "通过身份与归属校验的卡片按钮选择当前项目已配置的命名处理器，以 JSON 数据异步执行。")
		}
	}
	cardHook := feature("card_action_hooks",
		"Dispatch explicit hook:<name> card actions with operator, route, opaque data and final form values to a locally configured command or HTTP handler.",
		"将显式 hook:<name> 卡片动作及操作者、路由、业务数据和最终表单值交给本机配置的命令或 HTTP 处理器。",
		cardHookAvailability, CapabilityFallback{Mode: "reject", Description: "Reject unknown or unavailable named handlers. Operation results and idempotency belong to the handler.", DescriptionZH: "拒绝未知或不可用的命名处理器。操作结果与幂等由处理器负责。"})
	cardHook.Permission = CapabilityPermissionConditional
	cardHook.ReadOnly = &readOnly
	cardHook.SideEffects = expandSideEffects([]string{"shell_execution", "network"})
	result.Capabilities = append(result.Capabilities, cardHook)

	_, canObserve := platform.(MessageObservationSource)
	observationAvailability := platformAvailability(canObserve)
	if canObserve && state == CapabilityAvailable {
		if !e.hooks.handlesEvent(HookEventMessageObserved) {
			observationAvailability = unavailable("No message.observed hook is configured.", "未配置 message.observed Hook。")
		} else {
			observationAvailability = conditional("Configured synchronous observation covers only messages delivered by the platform's existing event access and allowed by sender/chat restrictions.", "已配置同步观察，仅覆盖平台已有事件权限实际投递且发送人、群范围允许的消息。")
		}
	}
	observation := feature("message_observation",
		"Pass human mention routing metadata to configured hooks before Agent reply filtering; wait for hook success before transport acknowledgement. Duplicate and restart deliveries can recur.",
		"在 Agent 回复过滤前把真人提及的路由元数据传给已配置 Hook；Hook 成功后才确认传输事件，重复及重启重投可能再次到达。",
		observationAvailability, CapabilityFallback{Mode: "skip", Description: "No observer is installed without a matching hook. Hook failures are returned to the source transport; no polling or Agent turn is started by observation.", DescriptionZH: "没有匹配 Hook 时不安装观察器。Hook 失败返回来源传输；观察本身不启动轮询或 Agent 回合。"})
	observation.Permission = CapabilityPermissionConditional
	observation.ReadOnly = &readOnly
	observation.SideEffects = expandSideEffects([]string{"shell_execution", "network"})
	result.Capabilities = append(result.Capabilities, observation)

	_, routesFinalReply := platform.(FinalReplyHookRouter)
	replyCompletionAvailability := platformAvailability(routesFinalReply && rich)
	if routesFinalReply && rich && state != CapabilityUnavailable {
		display, _ := e.displayRuntimeSnapshot()
		switch {
		case !e.hooks.handlesEvent(HookEventReplyCompleted):
			replyCompletionAvailability = unavailable("No reply.completed hook is configured.", "未配置 reply.completed Hook。")
		case display.CardMode != "rich":
			replyCompletionAvailability = unavailable("reply.completed requires rich card mode.", "reply.completed 需要 rich 卡片模式。")
		case state == CapabilityAvailable:
			replyCompletionAvailability = conditional("A matching hook is configured; emission requires successful non-silent final rich-mode delivery and a platform-approved group route with source, answer, and chat IDs.", "已配置匹配 Hook；仅在非静默的 rich 模式最终答复成功投递，且平台认可的群聊路由提供原消息、答复和群 ID 时触发。")
		}
	}
	replyCompletion := feature("reply_completion_hook",
		"Emit reply.completed routing IDs and completion time after successful group rich-mode reply delivery, including tracked replacement text or cards; no message bodies or display names. Honors hooks.async and existing reply permissions.",
		"群聊 rich 模式答复成功投递后发出 reply.completed 路由 ID 和完成时间，包含可追踪的替换文本或卡片；不传正文或显示名称，遵循 hooks.async 及已有回复权限。",
		replyCompletionAvailability, CapabilityFallback{Mode: "skip", Description: "Skip unsupported, private, silent, failed, or canceled deliveries. Hook failures are logged best-effort; they do not undo the answer, retry delivery, or create a durable receipt.", DescriptionZH: "不支持的路由、私聊、静默、失败或取消投递不触发。Hook 为尽力交付，失败仅记录日志，不撤回答复、不重投，也不生成持久化回执。"})
	replyCompletion.Permission = CapabilityPermissionConditional
	replyCompletion.ReadOnly = &readOnly
	replyCompletion.SideEffects = expandSideEffects([]string{"shell_execution", "network"})
	result.Capabilities = append(result.Capabilities, replyCompletion)

	proactiveAvailability := platformAvailability(reconstruct)
	_, hasValidator := platform.(PersistentProactiveTargetValidator)
	_, requiresSnapshot := platform.(PersistentReplyTargetRequirer)
	if hasValidator || requiresSnapshot {
		if snapshot.sessionKey == "" {
			proactiveAvailability = conditional("A session key is required to validate persistent proactive delivery.", "需要 session key 才能验证持久主动投递。")
		} else if snapshot.platform == platform {
			if err := e.ValidatePersistentProactiveTarget(snapshot.sessionKey); err != nil {
				proactiveAvailability = unavailable(strings.TrimSpace(redactFeedbackText(err.Error())), "当前会话目标不支持持久主动投递。")
			}
		} else {
			proactiveAvailability = conditional("Select an active session on this platform to validate persistent proactive delivery.", "请选择该平台的活动会话以验证持久主动投递。")
		}
	}
	result.Capabilities = append(result.Capabilities, feature("persistent_proactive_delivery", "Persist a Cron/Timer target that remains deliverable after transport reconnection.", "持久化 Cron/Timer 目标，并在传输重连后仍可投递。", proactiveAvailability, CapabilityFallback{Mode: "reject", Description: "Job creation fails before persistence when the target cannot be reconstructed safely.", DescriptionZH: "目标无法安全重建时，在持久化前拒绝创建任务。"}))
	return result
}
