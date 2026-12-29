package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/timmyagentic/codex-on-lark/config"
	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/identity"
	"github.com/timmyagentic/codex-on-lark/internal/larkcli"
)

// Only the original QR response can nominate the scanner. The candidate
// stays out of allow_from until the bot's own ID is known and distinct.
// SkipTools is kept only so legacy pending-owner files decode cleanly; it is
// intentionally ignored because official lark-cli is now a required dependency.
type pendingQROwner struct {
	OpenID, ConfigHash     string
	SkipProfile, SkipTools bool
}

func (t feishuSetupTarget) savePendingOwner(path, owner string, skipProfile bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	state, err := json.Marshal(pendingQROwner{
		OpenID: owner, ConfigHash: core.BindingFingerprint(string(data)),
		SkipProfile: skipProfile, SkipTools: false,
	})
	if err != nil {
		return err
	}
	if err := t.writePendingStart(path, state); err != nil {
		return fmt.Errorf("save pending owner verification: %w", err)
	}
	return errors.New(core.NewI18n(t.lang).T(core.MsgSetupRetryOwner))
}

func (t feishuSetupTarget) resumeQROwner(deps feishuSetupDeps, out io.Writer, path string, skipProfile bool) error {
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
	if err := prepareQRTools(out, i18n, path, larkCLITarget{
		ProjectName: t.project, PlatformIndex: 1, PlatformType: t.platform, AppID: t.appID, AppSecret: secret,
	}, deps.tools); err != nil {
		return err
	}
	return t.startAndReport(deps, out, path, bot.name)
}

func (t feishuSetupTarget) prepareSavedBotTools(out io.Writer, i18n *core.I18n, configPath string, platformIndex int, proc larkCLIProcess) error {
	if platformIndex <= 0 {
		platformIndex = 1
	}
	larkTarget, err := resolveLarkCLITarget(configPath, t.project, platformIndex)
	if err != nil {
		return err
	}
	return prepareQRTools(out, i18n, configPath, larkTarget, proc)
}

func verifyConfiguredTargetLarkCLI(ctx context.Context, configPath string, target feishuSetupTarget, platformIndex int, proc larkCLIProcess) error {
	if proc == nil {
		return errors.New("lark-cli process runner is unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	probe := larkcli.Probe(ctx, proc)
	if probe.Status != larkcli.StatusReady {
		return fmt.Errorf("%s (%s)", probe.Reason, probe.Remediation)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("load config %s: %w", configPath, err)
	}
	if platformIndex <= 0 {
		platformIndex = 1
	}
	for _, proj := range cfg.Projects {
		if proj.Name != target.project {
			continue
		}
		platformCount := countProjectFeishuPlatforms(proj)
		configuredProfile := proj.FeishuToolProfileForApp(target.appID)
		res := larkcli.ResolveVerifiedProfile(ctx, proc, probe.BinaryPath, target.project, platformIndex, platformCount, target.appID, configuredProfile)
		if res.Status != larkcli.ProfileReady {
			return fmt.Errorf("%s (%s)", res.Reason, res.Remediation)
		}
		return nil
	}
	return fmt.Errorf("project %q not found in %s", target.project, configPath)
}

func countProjectFeishuPlatforms(proj config.ProjectConfig) int {
	count := 0
	for _, plat := range proj.Platforms {
		if plat.Type == "feishu" || plat.Type == "lark" {
			count++
		}
	}
	return count
}

func prepareQRTools(out io.Writer, i18n *core.I18n, configPath string, target larkCLITarget, proc larkCLIProcess) error {
	if err := prepareProjectToolsInConfig(configPath, target, proc); err != nil {
		_, _ = fmt.Fprintln(out, i18n.T(core.MsgSetupToolsUnavailable))
		platformCount := 1
		if cfg, loadErr := config.Load(configPath); loadErr == nil {
			for _, proj := range cfg.Projects {
				if proj.Name == target.ProjectName {
					if c := countProjectFeishuPlatforms(proj); c > 0 {
						platformCount = c
					}
					break
				}
			}
		}
		repairCmd := larkcli.RepairSetupCommand(target.ProjectName, target.PlatformIndex, platformCount)
		if strings.TrimSpace(configPath) != "" {
			repairCmd += " --config " + configPath
		}
		return fmt.Errorf(
			"%s (%w). Repair with `%s` and then rerun `"+identity.Command()+" feishu setup` to continue without re-scanning",
			i18n.T(core.MsgSetupToolsUnavailable), err, repairCmd,
		)
	}
	return nil
}
