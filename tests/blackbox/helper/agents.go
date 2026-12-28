//go:build blackbox

// This file registers the supported Codex agent factory by importing the agent package.
// Without this blank import, core.CreateAgent would return "unknown agent".
// The import triggers the package's init() function which calls core.RegisterAgent.
package helper

import (
	_ "github.com/timmyagentic/cc-connect-next/agent/codex"
)
