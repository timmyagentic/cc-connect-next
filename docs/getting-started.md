# Complete your first task in Feishu or Lark

[中文](getting-started.zh-CN.md) · [Installation reference](../INSTALL.md) · [Migrate an existing service](migration.md)

### First installation: let your agent do it

Open your project in a signed-in Codex session and send this request.

```text
Connect this project to Feishu or Lark. Preserve existing settings and services. Do not migrate or overwrite them.
For a fresh installation, use npm install -g cc-connect-next@latest and run cc-connect-next feishu setup in this directory.
Stop if an older build still requires manual edits. Wait for me to scan. Return the bot name and chat link. Do not forward secrets or pairing codes.
Once the service is ready I will DM the bot my first task. Count only the actual project answer as success.
```

### Manual installation

Run these commands in the project directory.

```bash
npm install -g cc-connect-next@latest
cc-connect-next feishu setup
```

After scanning, follow the bot chat link when the background connection is ready. You can also search for the displayed bot name. Send an actual question such as “How do I run this project locally?” You can add instructions while it works. If the scan did not identify you, prefix the first task with the single-use code displayed locally and a space.

New projects use **Full Access** (`yolo`). Codex can run commands, edit files outside the project and use the network without individual approvals. macOS privacy rules still apply. Add the bot only to trusted groups.

Private chats remain limited to the paired user. Once the bot joins a group, any member can @ it to start a task. Recent discussion goes to the model, limited to the current thread when applicable. Replies stay in the original conversation.

## What requires your decision

- Sign in to local Codex and open the intended directory. If no CLI is on PATH, setup checks for a [compatible bundled Mac CLI](macos-privacy.md) before registration. First setup starts a background service for the current user.
- If a single-use code appears locally, put it before your first task in a private chat within 15 minutes. Keep the code private. Sending just the code confirms pairing. Missing or invalid codes receive private guidance. Rerun `cc-connect-next feishu setup` locally in the same project (or pass `--project` / `--platform-index` when needed) to view or renew the code. Viewing an active code preserves its original expiry. Expired codes are replaced. Private pairing cannot be combined with `group_only = true`.
- Ordinary group messages do not trigger tasks. Add the bot only to trusted groups because their members can request work against your local project.

## If the first answer is missing

A ready connection only confirms that the platform is connected. Verify an actual project-specific reply. Even if background startup fails, setup still prints the saved bot link and any pairing code so you can start the service manually. If a background service is already running, setup leaves it untouched rather than claiming it loaded new credentials; wait for active tasks to finish, then run `cc-connect-next daemon restart` and check `cc-connect-next daemon status`.

When adding a project from an existing Web console, specify the project directory on the host, scan and follow the restart prompt. Other agents and platforms remain available under advanced options. See the [Feishu guide](feishu.md).
