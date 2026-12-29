package transition

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Restore only program files. A copy of the user's data is for manual
// recovery, never a reason to discard messages received since the update.
type Recovery struct {
	Config, Executable, PackageDir, Data string
	Digests                              map[string]string
}

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "cc-connect-next.exe"
	}
	return "cc-connect-next"
}

var npmFiles = []string{"package.json", "run.js", "install.js", "README.md"}

func digest(path string) (sum string, err error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("missing or invalid program file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeReceipt(dir string, in Inputs) error {
	r := Recovery{Config: in.Config, Data: in.Data, Executable: in.Executable, PackageDir: in.PackageDir, Digests: map[string]string{}}
	files := []string{binaryName()}
	if in.PackageDir != "" {
		for _, f := range npmFiles {
			files = append(files, "npm/"+f)
		}
	}
	for _, f := range files {
		sum, err := digest(filepath.Join(dir, f))
		if err != nil {
			return err
		}
		r.Digests[f] = sum
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "recovery.json"), b, 0600)
}

func ReadRecovery(home, exe string) (Recovery, error) {
	dir := filepath.Dir(exe)
	var r Recovery
	if !filepath.IsAbs(home) || filepath.Dir(dir) != filepath.Join(home, RecoveryDir) || filepath.Base(exe) != binaryName() || strings.HasPrefix(filepath.Base(dir), ".") {
		return r, errors.New("run the saved cc-connect-next executable inside the recovery copy")
	}
	for _, p := range []string{dir, filepath.Dir(dir)} {
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
			return r, errors.New("unsafe recovery path")
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "recovery.json"))
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(b, &r); err != nil {
		return r, err
	}
	if !filepath.IsAbs(r.Config) || !filepath.IsAbs(r.Executable) || filepath.Base(r.Executable) != binaryName() || r.Executable == exe {
		return r, errors.New("unexpected recovery destination")
	}
	if r.PackageDir != "" && (filepath.Join(r.PackageDir, "bin", binaryName()) != r.Executable || filepath.Base(r.PackageDir) != "cc-connect-next" || filepath.Base(filepath.Dir(r.PackageDir)) != "node_modules") {
		return r, errors.New("unexpected npm destination")
	}
	return r, nil
}

func (r Recovery) Restore(ctx context.Context, dir string) error {
	files := []string{binaryName()}
	if r.PackageDir != "" {
		for _, f := range npmFiles {
			files = append(files, "npm/"+f)
		}
	}
	for _, f := range files {
		if got, err := digest(filepath.Join(dir, f)); err != nil || r.Digests[f] != got {
			return fmt.Errorf("recovery copy changed: %s", f)
		}
	}
	if info, err := os.Lstat(r.Executable); err == nil && !info.Mode().IsRegular() {
		return errors.New("not a regular installation")
	}
	if r.PackageDir != "" {
		if err := r.restoreNPM(ctx, dir, files); err != nil {
			return err
		}
	} else {
		tmp, err := os.MkdirTemp(filepath.Dir(r.Executable), ".revert-")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(tmp) }()
		staged := filepath.Join(tmp, binaryName())
		if err = copyPath(ctx, filepath.Join(dir, binaryName()), staged, 0755); err != nil {
			return err
		}
		if got, e := digest(staged); e != nil || got != r.Digests[binaryName()] {
			return errors.New("rollback verification failed")
		}
		if err = os.Rename(staged, r.Executable); err != nil {
			return err
		}
	}
	if got, err := digest(r.Executable); err != nil || got != r.Digests[binaryName()] {
		return errors.New("installed file did not match backup")
	}
	return nil
}

// Package the saved wrapper and signed executable together. Offline npm owns
// the prefix and links. No postinstall, network download or registry needed.
func (r Recovery) restoreNPM(ctx context.Context, dir string, files []string) error {
	tmp, err := os.MkdirTemp("", "ccn-revert-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	file := filepath.Join(tmp, "saved.tgz")
	if err = writePackage(dir, file, files); err != nil {
		return err
	}
	prefix := filepath.Dir(filepath.Dir(r.PackageDir))
	if runtime.GOOS != "windows" {
		if filepath.Base(prefix) != "lib" {
			return errors.New("nonstandard npm prefix")
		}
		prefix = filepath.Dir(prefix)
	}
	cmd := exec.CommandContext(ctx, "npm", "install", "--global", "--prefix", prefix, "--offline", "--ignore-scripts", "--no-audit", "--no-fund", file)
	cmd.Dir = tmp
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("npm rollback: %w", err)
	}
	return nil
}

func writePackage(dir, file string, files []string) (err error) {
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	defer func() { err = errors.Join(err, tw.Close(), gz.Close(), f.Close()) }()
	for _, name := range files {
		path := filepath.Join(dir, name)
		src, e := os.Open(path)
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, src.Close()) }()
		info, e := src.Stat()
		if e != nil {
			return e
		}
		h := &tar.Header{Name: "package/" + strings.TrimPrefix(name, "npm/"), Size: info.Size(), Mode: 0644}
		if name == binaryName() {
			h.Name = "package/bin/" + name
			h.Mode = 0755
		}
		if name == "npm/run.js" {
			h.Mode = 0755
		}
		if e = tw.WriteHeader(h); e != nil {
			return e
		}
		if _, e = io.Copy(tw, src); e != nil {
			return e
		}
	}
	return nil
}

// RestoreFailedInstall is only called for a failed verification or failed
// exec, using the private snapshot of this specific update attempt.
func RestoreFailedInstall(dir, target string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	r, err := ReadRecovery(home, filepath.Join(dir, binaryName()))
	if err != nil {
		return err
	}
	if target != r.Executable {
		return errors.New("recovery target changed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return r.Restore(ctx, dir)
}
