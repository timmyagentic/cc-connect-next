# First installation of codex-on-lark

[中文](getting-started.zh-CN.md) · [README](../README.en.md) · [Installation reference](../INSTALL.md)

For users without official CC Connect, an old configuration, or a bot. Existing official users should follow the [migration guide](migration.md).

## Agent-readable install task

Paste this into a coding agent with local terminal access. Scan when prompted, then wait for the link to the bot.

```text
Connect this Codex project to Lark or Feishu. Keep existing bots, services and logins.

For a fresh install, run npm install -g codex-on-lark@latest, then codex-on-lark feishu setup in this project. Keep Full Access, show me the QR code and keep secrets private. Reuse or install lark-cli with existing permissions, without changing the default profile. Continue chat setup if the tool is unavailable.

If an older version skips automatic startup and no service conflicts, start the background service. Verify the project and connection, then give me the chat link for my first task.
```

## What to expect

1. Run `codex-on-lark feishu setup` in the project directory. A fresh install or an untouched starter checks the local Codex executable and sign-in before registration.
2. Setup saves the bot before starting a user service. Preserve existing Lark tool settings. Decline any older prompt to switch the default profile.
3. Setup checks that the saved configuration and the running service both use the bot you scanned. If the binding changes during setup, it withholds the chat link. Open the chat and send a task. Only an actual reply verifies message delivery. The installing agent should not send test messages.

If the saved project uses a different directory, setup pauses before opening its chat. Return to that directory or use `--project` to choose an existing project or name a new one.

**Existing installs and older releases.** If the first start was interrupted after saving the bot, rerun `codex-on-lark feishu setup` in the same project directory. Setup rechecks the saved directory, bot and allowed senders. If daemon metadata is missing, it checks the config lock and the running service before returning the link. Existing services stay intact, including stopped ones. Older builds such as v0.3.8 only print startup instructions. After verifying the scanner binding and ruling out a conflicting service, the installing agent can run `codex-on-lark daemon install --config <saved-config-path> --no-capture-secrets` and check `codex-on-lark daemon status`. If the connection is not ready, keep the saved configuration and inspect the logs. Avoid another scan or a forced reinstall.

**Access.** New projects use Full Access. Only add the bot to trusted groups. Group mentions depend on the availability check during registration. Context stays in the current group or thread. See [Feishu setup](feishu.md) and [background service](usage.md#daemon-mode).

## macOS permissions and upgrades

The signed release offers an optional local permission review on first setup or service launch. Chat works without these grants. For Accessibility or Screen Recording, choose **Set up**, drag **Codex on Lark** from the floating guide into the list in System Settings, then enable its switch. Return to the guide to confirm access. If the list will not accept a drop, choose **Can’t drag?** to use the system prompt or locate the executable in Finder. For folders and automation, choose the individual items to request. Open target apps first. If you skip the panel, run `codex-on-lark permissions setup` later. Use `codex-on-lark permissions check` for noninteractive checks or send `/permissions` in a private admin chat. [Upgrading from CC Connect Next](../INSTALL.md#upgrading-from-cc-connect-next) keeps the old command and data. Review permissions once for the new signing identity.
