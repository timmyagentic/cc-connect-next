package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
)

// Only the original QR response can nominate the scanner. The candidate
// stays out of allow_from until the bot's own ID is known and distinct.
type pendingQROwner struct {
	OpenID, ConfigHash     string
	SkipProfile, SkipTools bool
}

func (t feishuSetupTarget) savePendingOwner(path, owner string, skipProfile, skipTools bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	state, err := json.Marshal(pendingQROwner{
		OpenID: owner, ConfigHash: core.BindingFingerprint(string(data)),
		SkipProfile: skipProfile, SkipTools: skipTools,
	})
	if err != nil {
		return err
	}
	if err := t.writePendingStart(path, state); err != nil {
		return fmt.Errorf("save pending owner verification: %w", err)
	}
	return errors.New(core.NewI18n(t.lang).T(core.MsgSetupRetryOwner))
}

func (t feishuSetupTarget) resumeQROwner(deps feishuSetupDeps, out io.Writer, path string, skipProfile, skipTools bool) error {
	i18n := core.NewI18n(t.lang)
	var pending pendingQROwner
	data, err := os.ReadFile(t.pendingStartPath(path))
	if err != nil || json.Unmarshal(data, &pending) != nil || !config.IsFeishuOwner(pending.OpenID) {
		return errors.New(i18n.Tf(core.MsgSetupMissingOwner, path))
	}
	// Do not send changed credentials or apply a stale registration.
	if current, err := os.ReadFile(path); err != nil || core.BindingFingerprint(string(current)) != pending.ConfigHash {
		return errors.New(i18n.Tf(core.MsgSetupMissingOwner, path))
	}
	cfg, err := t.loadBinding(path)
	if err != nil {
		return err
	}
	secret, _ := cfg.Projects[0].Platforms[0].Options["app_secret"].(string)
	bot := deps.botInfo(t.appID, secret, t.platform, !skipProfile && !pending.SkipProfile)
	if !config.IsFeishuOwner(bot.openID) {
		return errors.New(i18n.T(core.MsgSetupRetryOwner))
	}
	owner := verifiedRegistrationOwner(pending.OpenID, bot)
	if owner == "" || !t.hasPendingStart(path) {
		return errors.New(i18n.Tf(core.MsgSetupMissingOwner, path))
	}
	saved, err := config.ConfirmFeishuOwner(config.FeishuCredentialUpdateOptions{
		ProjectName: t.project, PlatformType: t.platform, AppID: t.appID, AppSecret: secret, OwnerOpenID: owner,
	}, bot.soleVisibleUser, pending.ConfigHash)
	if err != nil {
		return err
	}
	t.clearPendingStart(path)
	t.allowFrom = saved.AllowFrom
	t.markPendingStart(path)
	if !skipTools && !pending.SkipTools {
		prepareQRTools(out, i18n, larkCLITarget{
			ProjectName: t.project, PlatformIndex: 1, PlatformType: t.platform, AppID: t.appID, AppSecret: secret,
		}, deps.tools)
	}
	return t.startAndReport(deps, out, path, bot.name)
}

func prepareQRTools(out io.Writer, i18n *core.I18n, target larkCLITarget, proc larkCLIProcess) {
	if prepareProjectTools(target, proc) != nil {
		_, _ = fmt.Fprintln(out, i18n.T(core.MsgSetupToolsUnavailable))
	}
}
