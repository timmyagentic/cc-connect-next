//go:build blackbox

// This file registers all agent factories by importing the agent packages.
// Without these blank imports, core.CreateAgent would return "unknown agent".
// Each import triggers the package's init() function which calls core.RegisterAgent.
package helper

import (
	_ "github.com/timmyagentic/codex-on-lark/agent/claudecode"
	_ "github.com/timmyagentic/codex-on-lark/agent/codex"
	_ "github.com/timmyagentic/codex-on-lark/agent/cursor"
	_ "github.com/timmyagentic/codex-on-lark/agent/gemini"
	_ "github.com/timmyagentic/codex-on-lark/agent/opencode"
	_ "github.com/timmyagentic/codex-on-lark/agent/qoder"
)
