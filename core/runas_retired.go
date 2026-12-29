package core

import (
	"fmt"
	"strings"
)

// HasNonEmptyRunAsValue reports whether a retired run_as_user or run_as_env
// configuration value explicitly requests non-empty OS-user isolation.
// Omitted values, empty strings, and empty slices return false so empty legacy
// placeholders remain accepted, while any non-empty request fails closed.
func HasNonEmptyRunAsValue(raw any) bool {
	if raw == nil {
		return false
	}
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v) != ""
	case []string:
		for _, item := range v {
			if strings.TrimSpace(item) != "" {
				return true
			}
		}
		return false
	case []any:
		for _, item := range v {
			if HasNonEmptyRunAsValue(item) {
				return true
			}
		}
		return false
	default:
		return true
	}
}

// RetiredRunAsOptionError returns the fail-closed error for an explicit
// non-empty run_as_user or run_as_env configuration request.
func RetiredRunAsOptionError(path string) error {
	return fmt.Errorf(
		"%s is not supported in Codex on Lark (OS-user switching via run_as_user/run_as_env was removed because Codex adapters do not run under sudo user switching); refusing to continue without isolation — run the codex-on-lark service under a dedicated OS user account instead and remove %s from config.toml",
		path, path,
	)
}

// ValidateRetiredRunAsOptions rejects explicit non-empty run_as_user or
// run_as_env entries inside a dynamic agent options map.
func ValidateRetiredRunAsOptions(prefix string, opts map[string]any) error {
	for _, key := range []string{"run_as_user", "run_as_env"} {
		if raw, exists := opts[key]; exists && HasNonEmptyRunAsValue(raw) {
			return RetiredRunAsOptionError(prefix + "." + key)
		}
	}
	return nil
}
