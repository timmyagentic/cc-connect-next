package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
)

type noticeReloadPlatform struct {
	chatConfigCommandPlatform
	id         string
	recipients []string
}

func (p *noticeReloadPlatform) RuntimeBindingID() string { return p.id }
func (p *noticeReloadPlatform) SendDirectUser(_ context.Context, id, _ string) error {
	p.recipients = append(p.recipients, id)
	return nil
}

func TestUpdateNoticeReloadCannotRevertSaveAfterInitialRead(t *testing.T) {
	path, statePath := writeChatModelConfigFixture(t, `[[projects]]
name = "demo"
admin_from = "owner"
[projects.agent]
type = "codex"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "first"
[[projects.platforms]]
type = "feishu"
[projects.platforms.options]
app_id = "second"
`)
	a, b := &noticeReloadPlatform{id: "first"}, &noticeReloadPlatform{id: "second"}
	e := core.NewEngine("demo", &chatConfigCommandAgent{}, []core.Platform{a, b}, "", core.LangEnglish)
	t.Cleanup(func() { _ = e.Stop() })
	e.SetAdminFrom("owner")
	store := core.NewProjectStateStore(statePath)
	loaded, changeAccess := false, false
	// reloadConfig calls this after its initial config read. Place a completed
	// Web edit exactly in that window, without a timing-dependent goroutine.
	if err := store.ConfigureChatModels(func() (map[string]core.ChatModelBinding, error) {
		if changeAccess {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			changed := strings.Replace(string(data), `admin_from = "owner"`, "admin_from = \"other\"\ndisabled_commands = [\"upgrade\"]", 1)
			changed = strings.Replace(changed, `app_id = "second"`, "app_id = \"replacement\"\nallow_from = \"other\"", 1)
			return nil, os.WriteFile(path, []byte(changed), 0600)
		}
		if loaded {
			binding := core.BindingFingerprint(b.id)
			if err := config.SaveUpdateNoticeBinding("demo", "", binding, "owner"); err != nil {
				return nil, err
			}
			e.SetUpdateNoticeBinding(binding)
		}
		loaded = true
		return nil, nil
	}, func(string, core.ChatModelBinding) (map[string]core.ChatModelBinding, error) { return nil, nil }, nil); err != nil {
		t.Fatal(err)
	}
	e.SetProjectStateStore(store)
	if _, err := reloadConfig(path, "demo", e); err != nil {
		t.Fatal(err)
	}
	if !e.NotifyUpdateAvailable(&core.ReleaseInfo{TagName: "v1.1.0"}) || len(a.recipients) != 0 || len(b.recipients) != 1 || b.recipients[0] != "owner" {
		t.Fatalf("reload reverted notification binding: first=%v, second=%v", a.recipients, b.recipients)
	}

	// A subsequent edit between the reads changes both bot and administrator.
	// Neither the new user nor the new command policy may leak into this run.
	before, err := config.ReadUpdateNoticeProject(path, "demo")
	if err != nil {
		t.Fatal(err)
	}
	changeAccess = true
	if _, err := reloadConfig(path, "demo", e); !errors.Is(err, core.ErrAccessRestartRequired) {
		t.Fatalf("policy change bypassed second preflight: %v", err)
	}
	if err := checkAccessReload(*before, e); err != nil {
		t.Fatal("previously active permissions were overwritten")
	}
	if !e.NotifyUpdateAvailable(&core.ReleaseInfo{TagName: "v1.2.0"}) || len(a.recipients) != 0 || len(b.recipients) != 2 || b.recipients[1] != "owner" {
		t.Fatal("an unverified administrator received a reminder")
	}
}
