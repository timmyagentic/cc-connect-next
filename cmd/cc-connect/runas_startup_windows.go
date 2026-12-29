//go:build windows

package main

import (
	"context"

	"github.com/timmyagentic/codex-on-lark/config"
)

func runRunAsUserStartupChecks(_ context.Context, _ *config.Config) error {
	return nil
}
