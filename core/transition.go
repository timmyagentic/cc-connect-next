package core

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// TransitionCheck is installed by the legacy executable only. Results must
// never contain configuration contents, user IDs, paths or tool output.
type TransitionCheck func(ctx context.Context, snapshot bool) (issues []MsgKey, recoveryDir string)

func (e *Engine) SetTransitionCheck(check TransitionCheck) { e.transitionCheck = check }

func IsProductTransition(tag string) bool {
	return semver.IsValid(tag) && semver.Compare(tag, "v0.5.0-0") >= 0
}

func (e *Engine) transitionMarker(kind string) string {
	return filepath.Join(e.dataDir, "run", fmt.Sprintf("transition-%x.%s", sha256.Sum256([]byte(e.name)), kind))
}

func (e *Engine) hasTransitionMarker(kind string) bool {
	if e.dataDir == "" {
		return false
	}
	_, err := os.Lstat(e.transitionMarker(kind))
	return err == nil
}

func (e *Engine) setTransitionMarker(kind string, on bool) error {
	if e.dataDir == "" {
		return os.ErrNotExist
	}
	p := e.transitionMarker(kind)
	if !on {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// The notification uses the existing private delivery rules. It never runs
// diagnostic subprocesses or takes a snapshot in the background.
func (e *Engine) announceTransition() {
	if e.transitionCheck == nil || e.dataDir == "" || e.hasTransitionMarker("seen") || e.hasTransitionMarker("keep") {
		return
	}
	targets := e.updateNoticeTargets()
	if len(targets) == 0 {
		return
	}
	delivered := true
	for _, t := range targets {
		if sender, ok := t.platform.(DirectUserCardSender); ok {
			c := NewCard().Title(e.i18n.T(MsgBridgeTitle), "blue").Markdown(e.i18n.T(MsgBridgeIntro)).
				Buttons(DefaultBtn(e.i18n.T(MsgBridgeCheck), "cmd:/upgrade prepare"), DefaultBtn(e.i18n.T(MsgBridgeKeep), "cmd:/upgrade keep")).Build()
			if sender.SendDirectUserCard(e.ctx, t.userID, e.renderCardForPlatform(t.platform, c)) == nil {
				continue
			}
		}
		if t.sender.SendDirectUser(e.ctx, t.userID, e.i18n.T(MsgBridgeTitle)+"\n"+e.i18n.T(MsgBridgeIntro)) != nil {
			delivered = false
		}
	}
	if delivered {
		_ = e.setTransitionMarker("seen", true)
	}
}

func (e *Engine) transitionReport(keys []MsgKey) string {
	if len(keys) == 0 {
		return e.i18n.T(MsgBridgeReady)
	}
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, e.i18n.T(key))
	}
	return strings.Join(lines, "\n")
}

func (e *Engine) transitionCard(keys []MsgKey) *Card {
	color := "orange"
	if len(keys) == 0 {
		color = "green"
	}
	b := NewCard().Title(e.i18n.T(MsgBridgeTitle), color).Markdown(e.transitionReport(keys)).
		Markdown(e.i18n.T(MsgBridgeHelp))
	if e.hasTransitionMarker("keep") {
		b.Buttons(DefaultBtn(e.i18n.T(MsgBridgeResume), "cmd:/upgrade resume"))
	} else {
		b.Buttons(DefaultBtn(e.i18n.T(MsgBridgeKeep), "cmd:/upgrade keep"))
	}
	return b.Build()
}

func (e *Engine) transitionCommand(p Platform, msg *Message, args []string) bool {
	if e.transitionCheck == nil || len(args) == 0 {
		return false
	}
	action := args[0]
	if action != "prepare" && action != "keep" && action != "resume" {
		return false
	}
	if !msg.IsDirect || len(args) != 1 || !e.isAdmin(msg.UserID) || !e.isExplicitTransitionTarget(p, msg.UserID) {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgBridgePrivate))
		return true
	}
	if action == "prepare" {
		ctx, cancel := context.WithTimeout(e.ctx, 15*time.Second)
		defer cancel()
		issues, _ := e.transitionCheck(ctx, false)
		newUpdateView(e, p, msg).show(e.transitionCard(issues), false)
		return true
	}
	key := MsgBridgeResumed
	if action == "keep" {
		key = MsgBridgeKept
	}
	if err := e.setTransitionMarker("keep", action == "keep"); err != nil {
		key = MsgBridgeStoreError
	}
	e.reply(p, msg.ReplyCtx, e.i18n.T(key))
	return true
}

func (e *Engine) isExplicitTransitionTarget(p Platform, id string) bool {
	for _, target := range e.updateNoticeTargets() {
		if target.platform.Name() == p.Name() && strings.EqualFold(target.userID, id) {
			return true
		}
	}
	return false
}
