//go:build !darwin

package codex

import (
	"context"
	"errors"
)

func verifyDesktopCodex(context.Context, string, bool) error {
	return errors.New("codex: macOS desktop discovery unavailable")
}
