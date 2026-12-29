// Package identity keeps upgrades on a single writable store. The legacy
// directory remains in place so old LaunchAgents, absolute paths and rollbacks
// continue to use exactly the same files and instance lock.
package identity

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const Name = "codex-on-lark"
const Legacy = "cc-connect-next"

// Command returns a known CLI name for copyable instructions, never a raw argv value.
func Command() string { return VersionName(os.Args[0]) }

func VersionName(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), ".exe")
	if base == Legacy || strings.HasPrefix(base, "."+Legacy+"-") || strings.HasPrefix(base, Legacy+"-v") || strings.HasPrefix(base, "."+Legacy+".staged-") {
		return Legacy
	}
	return Name
}

// Home also works before the first write (doctor, inspection and dry runs).
func Home(home string) string {
	current, old := filepath.Join(home, "."+Name), filepath.Join(home, "."+Legacy)
	if _, err := os.Lstat(current); os.IsNotExist(err) {
		if info, err := os.Stat(old); err == nil && info.IsDir() {
			return old
		}
	}
	return current
}

func Prepare(home string) error {
	old, current := filepath.Join(home, "."+Legacy), filepath.Join(home, "."+Name)
	src, err := os.Stat(old)
	if errors.Is(err, fs.ErrNotExist) {
		// A dangling symlink may point at an offline disk. Do not initialize an empty store.
		if _, linkErr := os.Lstat(old); errors.Is(linkErr, fs.ErrNotExist) {
			return nil
		}
	}
	if err != nil {
		return err
	}
	if !src.IsDir() {
		return fmt.Errorf("%s is not a directory", old)
	}
	same := func() bool { dst, err := os.Stat(current); return err == nil && os.SameFile(src, dst) }
	if same() {
		return nil
	}
	if runtime.GOOS == "windows" && Home(home) == old {
		return nil
	} // Home selects the existing store without requiring Windows symlink privileges.
	if _, err := os.Lstat(current); !os.IsNotExist(err) {
		return fmt.Errorf("separate stores at %s and %s; no files changed. Back up and reconcile them before continuing", old, current)
	}
	// Snapshot regular files before creating the alias. Never traverse nested
	// symlinks or copy live sockets, FIFOs or devices. Do not modify the source.
	backup, err := os.MkdirTemp(home, ".cc-connect-next-backup-")
	if err != nil {
		return err
	}
	if err = backupStore(old, backup); err != nil {
		_ = os.RemoveAll(backup)
		return fmt.Errorf("back up existing data: %w", err)
	}
	if err = os.Symlink("."+Legacy, current); err != nil {
		if same() {
			_ = os.RemoveAll(backup)
			return nil
		}
		// Windows may not allow symlink creation. Home still resolves the original store.
		return fmt.Errorf("link %s to existing store (backup %s): %w", current, backup, err)
	}
	return nil
}

func backupStore(old, backup string) error {
	root, err := os.OpenRoot(old)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dest := filepath.Join(backup, filepath.FromSlash(name))
		if d.IsDir() {
			return os.MkdirAll(dest, 0700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := root.Open(name)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		return errors.Join(err, out.Close())
	})
}
