package config

// ReadManagementBotProjects returns a request-local snapshot. Unlike startup,
// an empty project list is allowed: the service may still have live bindings.
// Callers must project only the public fields and never return parse errors.
func ReadManagementBotProjects(path string) ([]ProjectConfig, error) {
	configMu.Lock()
	defer configMu.Unlock()
	cfg, err := load(path)
	if err != nil {
		return nil, err
	}
	return cfg.Projects, nil
}
