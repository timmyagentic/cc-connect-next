package pi

import (
	"context"
	"github.com/timmyagentic/codex-on-lark/core"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIssue146_AttachmentStagingFailure(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, kind := range []string{"file", "image"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".codex-on-lark"), []byte("blocked"), 0600); err != nil {
				t.Fatal(err)
			}
			s := &piSession{workDir: dir, ctx: context.Background(), attachDir: filepath.Join(dir, ".codex-on-lark", "attachments"), cmd: "/nonexistent/cc146-fixture"}
			s.alive.Store(true)
			var images []core.ImageAttachment
			var files []core.FileAttachment
			if kind == "file" {
				files = []core.FileAttachment{{FileName: "report.txt", Data: []byte("report")}}
			} else {
				images = []core.ImageAttachment{{MimeType: "image/png", Data: []byte("png")}}
			}
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("staging failure reached transport: %v", r)
				}
			}()
			if err := s.Send("inspect", images, files); err == nil || !strings.Contains(err.Error(), "stag") {
				t.Fatalf("missing staging error: %v", err)
			}
		})
	}
}
