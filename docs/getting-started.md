# First installation of Codex on Lark (`codex-on-lark`)

[中文](getting-started.zh-CN.md) · [README](../README.en.md) · [Installation runbook](../INSTALL.md)

For new users without official CC Connect, an existing configuration, or a bot. Existing official CC Connect users should follow the [migration guide](migration.md).

## 1. Shortest install path

New installations use `codex-on-lark` for both the npm package and CLI. Run these two commands inside your project directory:

```bash
npm install -g codex-on-lark
codex-on-lark feishu setup
```

When setup reports the connection is ready, open the printed chat link and send your first real task, for example:

```text
Trace the sign-in flow in this project and show me the relevant code.
```

> For explicit beta installs (`codex-on-lark@beta`) or rolling back from beta to a pinned stable version, see [release channels and rollback in the installation runbook](../INSTALL.md#2-install).

### Let a coding agent set it up

Paste this prompt into a coding agent with local terminal access. Scan when prompted, then wait for the verified bot chat link:

```text
Connect this Codex project to Lark or Feishu. Keep existing bots, services and logins.

For a fresh install, run npm install -g codex-on-lark, then codex-on-lark feishu setup in this project. Keep Full Access, show me the QR code and keep secrets private. Reuse or install lark-cli with existing permissions, without changing the default profile. Continue chat setup if the tool is unavailable.

If an older version skips automatic startup and no service conflicts, start the background service. Verify the project and connection, then give me the chat link for my first task.
```

## 2. What to expect

1. Run `codex-on-lark feishu setup` in the project directory. A fresh install or untouched starter checks the local Codex binary and sign-in before registration; run `codex login` first if sign-in has expired.
2. Setup saves the bot credentials before starting a user-level background service, preserving existing `lark-cli` profiles and logins.
3. Setup verifies that both the saved configuration and the running service match the bot you scanned before printing the chat link. **Saving configuration does not prove the bot is online or replying**: verify with `codex-on-lark daemon status` and `codex-on-lark doctor`, then open the chat link and send your first real task. Only an actual reply verifies end-to-end delivery; do not let an installing agent send test messages on your behalf.

If the saved project points to a different directory, setup pauses. Return to that directory or pass `--project` to select an existing project or create a new one.

## 3. Recovery, existing installs, and adding bots

- **Interrupted first start**: if startup is interrupted after saving the bot, rerun `codex-on-lark feishu setup` in the same project directory to resume verification without scanning again. Existing services (including stopped ones) stay untouched.
- **Older builds (such as `v0.3.8`)**: older versions only print startup instructions. After verifying scanner binding and ruling out conflicting services, run `cc-connect-next daemon install --config <saved-config-path> --no-capture-secrets` and check `cc-connect-next daemon status`. Keep the saved configuration and inspect logs instead of rescanning or force-reinstalling.
- **Adding a second bot vs rebinding**: on versions with safe Web append (`v0.5.0-beta.1`+), use Web **Project Detail → Add platform** to append a second Feishu/Lark bot; on the v0.4 stable line, back up `config.toml` first and add a separate `[[projects.platforms]]` block manually instead of using Web QR (older Web QR can overwrite an existing binding). CLI `feishu bind` / `feishu new` replaces credentials on the targeted platform slot. See [INSTALL.md](../INSTALL.md#4-configure-feishu).

## 4. Permissions and group scope

New projects default to **Full Access** (`mode = "yolo"`), which allows Codex to run commands, reach the network, and read or modify files outside the project directory (subject to OS permissions and macOS personal-directory protection). When Feishu confirms the app is visible only to the scanner and is not bound to another project, setup writes `allow_from = "*"`, `group_reply_all = false`, and `group_context = true`, allowing group members to mention the bot with recent group/topic context. **Only add the bot to trusted groups.** See [Feishu setup](feishu.md), the [minimal config example](../config.example.toml), and [daemon mode](usage.md#daemon-mode).

## macOS permissions and upgrades

The signed release offers an optional local permission review on first setup or service launch. Chat works without these grants. For Accessibility or Screen Recording, choose **Set up**, drag **Codex on Lark** from the floating guide into the list in System Settings, then enable its switch. Return to the guide to confirm access. If the list will not accept a drop, choose **Can’t drag?** to use the system prompt or locate the executable in Finder. For folders and automation, choose the individual items to request. Open target apps first. If you skip the panel, run `codex-on-lark permissions setup` later. Use `codex-on-lark permissions check` for noninteractive checks or send `/permissions` in a private admin chat. [Upgrading from CC Connect Next](../INSTALL.md#upgrading-from-cc-connect-next) keeps the old command and data. Review permissions once for the new signing identity.
