//go:build darwin && cgo

package macpermissions

/*
#cgo LDFLAGS: -framework AppKit -framework ApplicationServices -framework CoreGraphics -framework Security
#include <stdlib.h>
const char *panelLanguage(void);
int panel(const char *path, const char *labels, const void *icon, size_t length);
int preflight(void);
int signedProduct(void);
*/
import "C"

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/timmyagentic/codex-on-lark/daemon"
	"github.com/timmyagentic/codex-on-lark/internal/identity"
)

//go:embed a7.png
var iconPNG []byte

func init() {
	// AppKit must start on the original process thread, long before a goroutine
	// can move main to another thread. The actual bridge never needs NSApp.
	if len(os.Args) > 1 && os.Args[1] == Worker {
		runtime.LockOSThread()
	}
}

func Status() (bool, bool, bool) {
	if os.Getppid() != 1 {
		return false, false, false
	}
	mask := int(C.preflight())
	return mask&1 != 0, mask&2 != 0, true
}

// Only official builds offer setup automatically. Never open UI from tests,
// development builds, SSH or unattended installation scripts.
func Offer() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if _, err := os.Lstat(receipt(filepath.Join(home, "Library", "Application Support", ID), exe)); err == nil {
		return
	}
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("CI") != "" || C.signedProduct() == 0 {
		return
	}
	if err := Run("once"); err != nil {
		slog.Info("macOS setup deferred", "retry", identity.Command()+" permissions setup", "reason", err)
	}
}

func plist(label, exe, mode, socket string) string {
	var args strings.Builder
	for _, s := range []string{exe, Worker, mode, socket} {
		fmt.Fprintf(&args, "<string>%s</string>", html.EscapeString(s))
	}
	return fmt.Sprintf(`<plist version="1.0"><dict>
 <key>Label</key><string>%s</string>
 <key>LimitLoadToSessionType</key><string>Aqua</string>
 <key>ProgramArguments</key><array>%s</array>
 <key>RunAtLoad</key><true/>
 </dict></plist>`, label, args.String())
}

// A CLI started by npm or a terminal can have a different responsible process.
// Bootstrap the very same installed executable as a single-run GUI LaunchAgent.
// Use an ephemeral private socket, with no user data or secrets in the plist.
func Run(mode string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if mode != "once" || os.Getppid() != 1 {
		if m, err := daemon.LoadMeta(); err == nil && m.BinaryPath != "" && filepath.Clean(m.BinaryPath) != exe {
			a, e1 := os.Stat(exe)
			b, e2 := os.Stat(m.BinaryPath)
			if e1 != nil || e2 != nil || !os.SameFile(a, b) {
				return fmt.Errorf("the installed service has a different executable; run %q permissions %s with that installation", m.BinaryPath, mode)
			}
		}
	}
	dir, err := os.MkdirTemp("/tmp", "lark-permissions-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	socket := filepath.Join(dir, "reply")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	label := ID + "." + filepath.Base(dir)
	job := filepath.Join(dir, "launch.plist")
	if err := os.WriteFile(job, []byte(plist(label, exe, mode, socket)), 0600); err != nil {
		return err
	}
	if out, err := exec.Command("/bin/launchctl", "bootstrap", domain, job).CombinedOutput(); err != nil {
		return fmt.Errorf("sign in to your Mac and try again: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	defer func() { _ = exec.Command("/bin/launchctl", "bootout", domain+"/"+label).Run() }()
	if err := listener.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		return err
	}
	conn, err := listener.AcceptUnix()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetReadDeadline(time.Now().Add(30 * time.Minute)); err != nil {
		return err
	}
	response, err := io.ReadAll(io.LimitReader(conn, 4096))
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(response), "ok\n") {
		return fmt.Errorf("permission assistant did not finish: %s", response)
	}
	if mode == "check" {
		fmt.Print(string(response[3:]))
	}
	return nil
}

func Serve(args []string, localize func(string) map[string]string) error {
	if len(args) != 2 || os.Getppid() != 1 {
		return fmt.Errorf("use %s permissions setup", identity.Command())
	}
	conn, err := net.Dial("unix", args[1])
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if args[0] == "check" {
		ax, screen, _ := Status()
		_, err = fmt.Fprintf(conn, "ok\n%s · launchd\nAccessibility: %t\nScreen recording: %t\nFolders, automation and other access: not probed. Check individual items in permissions setup.\n", ID, ax, screen)
		return err
	}
	if args[0] != "setup" && args[0] != "once" {
		return errors.New("invalid permission action")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "Library", "Application Support", ID)
	show := func() error {
		messages, err := json.Marshal(localize(C.GoString(C.panelLanguage())))
		if err != nil {
			return err
		}
		path, labels := C.CString(exe), C.CString(string(messages))
		defer C.free(unsafe.Pointer(path))
		defer C.free(unsafe.Pointer(labels))
		if C.panel(path, labels, unsafe.Pointer(&iconPNG[0]), C.size_t(len(iconPNG))) == 0 {
			return errors.New("no active graphical session")
		}
		return nil
	}
	if args[0] == "once" {
		err = offerOnce(dir, exe, show)
	} else if err = show(); err == nil {
		err = offerOnce(dir, exe, func() error { return nil })
	}
	if err != nil {
		_, _ = fmt.Fprint(conn, err)
		return err
	}
	_, err = fmt.Fprint(conn, "ok\n")
	return err
}
