package main

import (
	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/internal/privacyguard"
)

func configureMacOSPrivacy(cfg *config.Config) error {
	return privacyguard.Configure(privacyguard.Settings{
		Enabled:          cfg.MacOSPrivacy.Enabled == nil || *cfg.MacOSPrivacy.Enabled,
		AllowDirectories: cfg.MacOSPrivacy.AllowDirectories,
	})
}
