//go:build darwin

package macinstaller

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Opt-in distribution smoke: actual public, signed release bytes, temporary
// installation root only. Does not launch or create a service, request any
// permissions, or write to the real account's configuration.
func TestLiveSignedRuntimeAcquisition(t *testing.T) {
	version := os.Getenv("COL_INSTALLER_LIVE_VERSION")
	if version == "" {
		t.Skip("requires explicit live release version")
	}
	home, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	arch, e := HostArchitecture()
	if e != nil {
		t.Fatal(e)
	}
	i := Installer{Home: home, Arch: arch, Version: version, Verify: VerifyRuntime, Probe: func() ([]string, error) { return nil, nil }}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	s, e := i.Install(ctx, func(s State) { t.Logf("%s %s", s.Stage, s.Status) })
	if e != nil || s.Reason != "runtime_verified" || s.ServiceReady {
		t.Fatalf("%+v %v", s, e)
	}
	s, e = i.Inspect(ctx)
	if e != nil || s.Reason != "runtime_verified" {
		t.Fatalf("%+v %v", s, e)
	}
}
