// Package macpermissions manages a local, optional setup experience. IM callers
// cannot open the panel or ask macOS for access.
package macpermissions

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"github.com/timmyagentic/codex-on-lark/internal/identity"
)

const ID = "com.timmyagentic.codex-on-lark"
const Worker = "internal-permissions"

func receipt(dir, path string) string {
	return filepath.Join(dir, fmt.Sprintf("%x.offered", sha256.Sum256([]byte(ID+"\x00"+path))))
}

// The receipt records only that the panel was shown. It is deliberately
// independent of app version, project, config, grant state and macOS TCC.
func offerOnce(dir, path string, show func() error) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file := receipt(dir, path)
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = f.Close(); err == nil {
		err = show()
	}
	if err != nil {
		_ = os.Remove(file)
	}
	return err
}

func Mode(args []string) (string, error) {
	if len(args) == 0 {
		return "setup", nil
	}
	if len(args) == 1 && (args[0] == "check" || args[0] == "setup") {
		return args[0], nil
	}
	return "", fmt.Errorf("usage: %s permissions [setup|check]", identity.Command())
}
