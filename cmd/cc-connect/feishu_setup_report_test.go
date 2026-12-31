package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestFeishuSetupReportPrivateAndNoReplyClaim(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ready.json")
	w := setupReportWriter{Writer: io.Discard, path: path}
	target := feishuSetupTarget{project: "test", platform: "feishu", appID: "cli_abc123"}
	if err := w.ready(target, "test bot"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r map[string]any
	if err = json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if r["service_ready"] != true || r["reply_verified"] != false || r["project"] != "test" || r["chat_url"] != botAppLink(target.appID, target.platform) {
		t.Fatalf("%s", data)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0600 {
		t.Fatal(st.Mode())
	}
	if err = w.ready(target, "another"); err == nil {
		t.Fatal("overwrote report")
	}
}
