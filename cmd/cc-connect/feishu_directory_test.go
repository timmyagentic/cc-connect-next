//go:build !no_feishu

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFeishuSetup_DoesNotReuseSoleProjectInAnotherDirectory(t *testing.T) {
	path, dir, deps := interruptedQR(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	var out bytes.Buffer
	err = executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader(""), deps)
	if err == nil || !strings.Contains(err.Error(), strconv.Quote(dir)) || !strings.Contains(err.Error(), "shop-web") ||
		!strings.Contains(err.Error(), "--project") || out.Len() != 0 {
		t.Fatalf("expected a directory mismatch before any bot receipt, got %v, %q", err, &out)
	}
	for _, args := range [][]string{{"--project", "shop-web"}, {"--app", "cli_demo:fixture"}} {
		out.Reset()
		if err := executeFeishuSetup(args, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil || !strings.Contains(out.String(), "cli_demo") || strings.Contains(out.String(), "/client/bot/open") {
			t.Fatalf("explicit project selection failed: %v, %q", err, &out)
		}
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("setup modified the original binding")
	}
}

func TestFeishuSetup_ResumeFromDirectoryAlias(t *testing.T) {
	_, dir, deps := interruptedQR(t)
	alias := filepath.Join(filepath.Dir(dir), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Skipf("cannot create directory symlink: %v", err)
	}
	t.Chdir(alias)
	deps.start = func(_ string, target feishuSetupTarget) error {
		if target.workDir != dir {
			t.Fatal("lost the originally verified directory")
		}
		return nil
	}
	var out bytes.Buffer
	if err := executeFeishuSetup(nil, feishuSetupModeAuto, &out, strings.NewReader(""), deps); err != nil || !strings.Contains(out.String(), "后台已连接") {
		t.Fatalf("directory alias did not resume setup: %v, %q", err, &out)
	}
}
