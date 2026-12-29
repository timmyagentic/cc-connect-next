package main

import (
	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
)

func openScheduledHistory(cfg *config.Config) (*core.ScheduledHistory, error) {
	if !cfg.History.Enabled {
		return nil, nil
	}
	return core.NewScheduledHistory(cfg.DataDir)
}
