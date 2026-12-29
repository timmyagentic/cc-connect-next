package macpermissions

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestOfferFirstLaunchUpgradeRetryAndReinstall(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{"/bin/codex-on-lark", "/bin/cc-connect-next"} {
		if err := offerOnce(dir, path, func() error { return errors.New("logged out") }); err == nil {
			t.Fatal("lost GUI failure")
		}
		var calls atomic.Int32
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				if err := offerOnce(dir, path, func() error { calls.Add(1); return nil }); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if calls.Load() != 1 {
			t.Fatal(calls.Load())
		}
	}
}
func TestPermissionCLI(t *testing.T) {
	for _, args := range [][]string{nil, {"setup"}, {"check"}} {
		if _, err := Mode(args); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"allow"}, {"setup", "--all"}, {"reset"}, {"once"}} {
		if _, err := Mode(args); err == nil {
			t.Fatal(args)
		}
	}
}
