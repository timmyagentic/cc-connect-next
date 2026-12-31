//go:build darwin || linux

package macinstaller

import (
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
)

func lock(root string) (func(), error) {
	fd, err := unix.Open(filepath.Join(root, "install.lock"), unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "install.lock")
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = unix.Flock(fd, unix.LOCK_UN); _ = f.Close() }, nil
}
