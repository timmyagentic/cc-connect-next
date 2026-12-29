package main

import (
	"sync"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
)

// Serialize access edits with the complete reload, including the separate
// update-notice read. Never take this lock from inside a config write lock.
var managementAccessReloadMu sync.Mutex

func configureManagementAccess(server *core.ManagementServer) {
	server.SetManagementAccess(config.ReadManagementAccess, func(update core.AccessUpdate) (*core.AccessSnapshot, error) {
		managementAccessReloadMu.Lock()
		defer managementAccessReloadMu.Unlock()
		return config.SaveManagementAccess(update)
	})
}

func checkAccessReload(proj config.ProjectConfig, engine *core.Engine) error {
	return engine.CheckAccessReload(config.ManagementAccessProject(proj))
}
