// Package transition prepares private recovery copies for an in-place upgrade.
// It never restores old user data over conversations created after an update.
package transition

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const RecoveryDir = ".cc-connect-next-recovery"

type Inputs struct {
	ConfigDigest                   [sha256.Size]byte
	LegacySessions                 []string
	Home, Config, Data, Executable string
	PackageDir                     string
}

// Save publishes a complete snapshot with an atomic directory rename. A custom
// data_dir can be a project (or even HOME); never sweep the entire directory.
func Save(ctx context.Context, in Inputs) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root := filepath.Join(in.Home, RecoveryDir)
	if !filepath.IsAbs(in.Home) {
		return "", errors.New("missing recovery home")
	}
	if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	st, err := os.Lstat(root)
	if err != nil || !st.IsDir() || (os.PathSeparator == '/' && st.Mode().Perm()&0077 != 0) {
		return "", errors.New("unsafe recovery directory")
	}
	dir, err := os.MkdirTemp(root, ".partial-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	exe := binaryName()
	for _, f := range []struct {
		path, name string
		mode       os.FileMode
	}{{in.Config, "config.toml", 0600}, {in.Executable, exe, 0700}} {
		if err = copyPath(ctx, f.path, filepath.Join(dir, f.name), f.mode); err != nil {
			return "", err
		}
	}
	if in.PackageDir != "" {
		for _, name := range npmFiles {
			if err = copyPath(ctx, filepath.Join(in.PackageDir, name), filepath.Join(dir, "npm", name), 0600); err != nil {
				return "", err
			}
		}
	}
	if err = copyStore(ctx, in.Data, filepath.Join(dir, "data"), in.LegacySessions); err != nil {
		return "", err
	}
	// Do not switch based on an old decision if config changed during tool
	// checks, task draining or snapshot creation.
	if in.ConfigDigest != ([sha256.Size]byte{}) {
		for _, path := range []string{in.Config, filepath.Join(dir, "config.toml")} {
			raw, readErr := os.ReadFile(path)
			if readErr != nil || sha256.Sum256(raw) != in.ConfigDigest {
				return "", errors.New("configuration changed during transition")
			}
		}
	}
	if err = writeReceipt(dir, in); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	name := time.Now().UTC().Format("20060102T150405Z") + "-" + strings.TrimPrefix(filepath.Base(dir), ".partial-")
	dest := filepath.Join(root, name)
	if err = os.Rename(dir, dest); err != nil {
		return "", err
	}
	return dest, nil
}

func copyStore(ctx context.Context, src, dst string, sessions []string) (err error) {
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) (result error) {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if !strings.Contains(name, "/") {
			switch name {
			case "sessions", "crons", "timers", "projects", "workspace_bindings.json", "relay_bindings.json", "heartbeat_state.json", "daemon.json":
			default:
				if d.IsDir() {
					return fs.SkipDir
				}
				if !slices.Contains(sessions, name) {
					return nil
				}
			}
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unsupported state entry: %s", name)
		}
		path := filepath.FromSlash(name)
		f, err := root.Open(path)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, f.Close()) }()
		return copyFile(ctx, f, filepath.Join(dst, path), 0600)
	})
}

func copyPath(ctx context.Context, src, dst string, mode os.FileMode) (err error) {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return copyFile(ctx, f, dst, mode)
}

type checkedReader struct {
	ctx context.Context
	io.Reader
}

func (r checkedReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}
func copyFile(ctx context.Context, src *os.File, dst string, mode os.FileMode) error {
	st, err := src.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return errors.New("backup source is not a regular file")
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, checkedReader{ctx, src})
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	after, err := src.Stat()
	if err != nil || n != st.Size() || after.Size() != st.Size() || !st.ModTime().Equal(after.ModTime()) {
		return errors.New("backup source changed")
	}
	return nil
}
