package codex

import "github.com/timmyagentic/cc-connect-next/core"

func init() {
	agent := &Agent{}
	options := core.ConfigurePermissionModeOption(core.DescribeAgentOptions(agent.KnownOptionKeys()), agent.PermissionModes())
	for i := range options {
		if options[i].Key != "mode" {
			continue
		}
		options[i].Default = "suggest"
		options[i].DefaultSource = core.ConfigDefaultAdapter
		options[i].Description = "Choose the Codex approval and sandbox mode. Omitting the key keeps the suggest compatibility fallback. New projects use Full Access (yolo) without per-action approvals. These fresh generated configs retain macOS privacy rules."
		options[i].DescriptionZH = "选择 Codex 审批与沙箱模式。已有配置省略时沿用 suggest。新项目默认使用 Full Access（yolo），无需逐项审批，macOS 隐私规则仍生效。"
		options[i].PresetValues = []core.ConfigPresetValue{{Preset: "starter", Value: "yolo", Description: "Fresh generated configuration.", DescriptionZH: "全新生成配置。"}}
	}
	options = core.RefineConfigOption(options, "backend", func(option *core.ConfigOption) {
		option.PresetValues = []core.ConfigPresetValue{{Preset: "starter", Value: "app_server", Description: "Native steering and approval protocol.", DescriptionZH: "使用原生 steer 与审批协议。"}}
	})
	options = core.RefineConfigOption(options, "app_server_url", func(option *core.ConfigOption) {
		option.PresetValues = []core.ConfigPresetValue{{Preset: "starter", Value: "stdio", Description: "Launch a local app-server subprocess.", DescriptionZH: "启动本地 app-server 子进程。"}}
	})
	options = core.RefineConfigOption(options, "cmd", func(option *core.ConfigOption) {
		option.Default = "CODEX_CLI_PATH, then PATH, then macOS desktop CLI"
		option.DefaultSource = core.ConfigDefaultRuntime
		option.Description = "Select the Codex executable and optional global arguments. Explicit cmd takes precedence over CODEX_CLI_PATH. Omission discovers PATH then the current/legacy macOS ChatGPT or Codex desktop CLI."
		option.DescriptionZH = "选择 Codex 可执行文件及可选全局参数。显式 cmd 优先于 CODEX_CLI_PATH；省略时先搜索 PATH，再搜索 macOS ChatGPT/Codex 当前或旧版内置 CLI。"
	})
	options = core.ConfigureOption(options, "reasoning_effort", "unset / adapter default", "low", "medium", "high", "xhigh", "max")
	options = append(options, core.DescribeAgentOptions([]string{"provider"})...)
	core.RegisterAgentConfigOptions("codex", options)
}

// KnownOptionKeys implements core.AgentOptionSchema: the exhaustive set of
// [projects.agent.options] keys this agent consumes (directly or via the
// shared core.ParseCmdOpts / core.ParseConfigEnv helpers). Keys configured
// but absent from this list are surfaced through the feedback channel's
// capability-gap prompt instead of being silently ignored.
//
// KEEP IN SYNC when adding an option read anywhere in this package.
func (a *Agent) KnownOptionKeys() []string {
	return []string{
		"app_server_url",
		"append_system_prompt",
		"backend",
		"cli_path",
		"cmd",
		"codex_home",
		"command",
		"env",
		"mode",
		"model",
		"model_context_window",
		"reasoning_effort",
		"session_title_model",
		"session_title_prefix",
		"service_tier",
		"system_prompt",
		"work_dir",
	}
}
