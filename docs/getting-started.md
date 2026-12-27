# First installation of cc-connect-next

[中文](getting-started.zh-CN.md) · [README](../README.en.md) · [Installation reference](../INSTALL.md)

For users without official CC Connect, an old configuration, or a bot. Existing official users should follow the [migration guide](migration.md).

## Agent-readable install task

Paste this into a coding agent with local terminal access. Scan when prompted, then wait for the link to the bot.

```text
Connect Codex in this project to Lark or Feishu. Check local Codex sign-in and reuse existing settings, bots and services. Do not overwrite or migrate them.

For a first install, use npm install -g cc-connect-next@latest. Run cc-connect-next feishu setup from the project directory. Keep the new project’s Full Access default. Show the QR code and wait for me to scan. Keep credentials private.

Reuse or install lark-cli with existing permissions. Preserve existing logins and the default profile. Decline any older prompt to switch the default. Continue basic chat setup if the tool is unavailable.

If an older version skips automatic startup and no service conflicts, install and start the background service with the saved configuration. Check the project, service status and Lark connection. When ready, give me the bot name and chat link for my first task. Mark untested message delivery as unverified.
```

## What to expect

1. Run `cc-connect-next feishu setup` in the project directory. A fresh install or an untouched starter checks the local Codex executable and sign-in before registration.
2. Setup saves the bot before preparing `lark-cli`. It reuses a matching app profile or creates one, installing the CLI if missing. Existing logins, the active profile and default identity stay intact. Chat can work without these tools. Documents and message history remain subject to existing permissions.
3. Setup checks the user service, current project and platform connection. Open the chat and send a task. Only an actual reply verifies message delivery. The installing agent should not send test messages.

**Existing installs and older releases.** Plain setup keeps an existing bot and service unchanged. Older builds such as v0.3.8 only print startup instructions. After verifying the scanner binding and ruling out a conflicting service, the installing agent can run `cc-connect-next daemon install --config <saved-config-path> --no-capture-secrets` and check `cc-connect-next daemon status`. If the connection is not ready, keep the saved configuration and inspect the logs. Avoid another scan or a forced reinstall.

**Access.** New projects use Full Access. Only add the bot to trusted groups. Group mentions depend on the availability check during registration. Context stays in the current group or thread. See [Feishu setup](feishu.md) and [background service](usage.md#daemon-mode).
