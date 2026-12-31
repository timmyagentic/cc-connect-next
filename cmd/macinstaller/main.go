// macinstaller is the single machine-readable installer entrypoint. The GUI
// runs this same executable with arguments, never a shell or a second downloader.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/timmyagentic/codex-on-lark/internal/macinstaller"
)

// Set from the exact release tag by the installer build script.
var version = "dev"
var armDigest, intelDigest string

func main() { os.Exit(run()) }
func run() int {
	mode := flag.String("action", "inspect", "inspect, install, connect or permissions")
	project := flag.String("project-dir", "", "absolute project directory for first setup")
	installLark := flag.Bool("install-lark-cli", false, "allow installing or upgrading official Lark CLI through npm")
	fullAccess := flag.Bool("confirm-full-access", false, "confirm new project's Full Access execution mode (no per-step approval)")
	newScan := flag.Bool("confirm-new-scan", false, "explicitly confirm a new scan after an uncertain unsaved scan")
	assetDir := flag.String("asset-dir", "", "optional local release archive directory; checked against embedded digest")
	openQR := flag.Bool("open-qr", false, "open the private QR locally for the user")
	flag.Parse()
	if flag.NArg() != 0 || (*mode != "inspect" && *mode != "install" && *mode != "connect" && *mode != "permissions") {
		fmt.Fprintln(os.Stderr, "usage: macinstaller --action inspect|install|connect|permissions")
		return 2
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	arch, err := macinstaller.HostArchitecture()
	if err != nil {
		fmt.Fprintln(os.Stderr, "unsupported Mac architecture")
		return 1
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot resolve home")
		return 1
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot resolve home directory")
		return 1
	}
	digest := armDigest
	if arch == "amd64" {
		digest = intelDigest
	}
	i := macinstaller.Installer{Home: home, Version: version, Arch: arch, ExpectedDigest: digest, AssetDir: *assetDir, Verify: macinstaller.VerifyRuntime, Probe: func() ([]string, error) { return macinstaller.ProbeExisting(home) }}
	enc := json.NewEncoder(os.Stdout)
	emit := func(s macinstaller.State) { _ = enc.Encode(s) }
	var s macinstaller.State
	switch *mode {
	case "inspect":
		s, err = i.Inspect(ctx)
	case "install":
		s, err = i.Install(ctx, emit)
	case "connect":
		s, err = i.Connect(ctx, macinstaller.ConnectOptions{ProjectDir: *project, InstallLarkCLI: *installLark, ConfirmNewScan: *newScan, ConfirmFullAccess: *fullAccess, OpenQR: *openQR}, emit)
	case "permissions":
		s, err = i.Permissions(ctx)
	}
	emit(s)
	// No raw process output, download URL, environment or credential is emitted.
	if err != nil || s.Status == "blocked" {
		return 1
	}
	return 0
}
