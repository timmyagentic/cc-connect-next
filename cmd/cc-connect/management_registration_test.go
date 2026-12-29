package main

import (
	"testing"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
)

func TestAdminRegistrationSkippedProjectKeepsEngineIdentity(t *testing.T) {
	// The first project could not create its base directory during startup.
	enabled := true
	cfg := []config.ProjectConfig{{Name: "skipped"}, {Name: "online", Heartbeat: config.HeartbeatConfig{Enabled: &enabled, SessionKey: "demo:chat"}}}
	engine := core.NewEngine("online", &capabilityManifestTestAgent{}, nil, "", core.LangEnglish)
	scheduler := core.NewHeartbeatScheduler(t.TempDir())
	registerHeartbeats(scheduler, cfg, []*core.Engine{engine}, []string{t.TempDir()})
	if scheduler.Status("skipped") != nil || scheduler.Status("online") == nil {
		t.Fatal("registration shifted across projects")
	}
}
