# Complete your first task in Feishu or Lark

[中文](getting-started.zh-CN.md) · [Installation reference](../INSTALL.md) · [Migrate an existing service](migration.md)

### First installation: let your agent do it

Open your project in a signed-in Codex session and send this request.

```text
Connect this project to Feishu or Lark. Preserve existing settings and services. Do not migrate or overwrite them.
For a fresh installation, use npm install -g cc-connect-next@latest and run cc-connect-next feishu setup in this directory.
Stop if an older build still requires manual edits. Wait for me to scan. Do not forward secrets or pairing codes.
Once the service is ready I will DM the bot my first task. Count only the actual project answer as success.
```

### Manual installation

Run these commands in the project directory.

```bash
npm install -g cc-connect-next@latest
cc-connect-next feishu setup
```

Scan and wait for the background connection. DM the bot an actual question such as “How do I run this project locally?” You can add instructions while it works. If the scan did not identify you, prefix the first task with the single-use code displayed locally and a space.

New projects start with private access. Your first mention in each group opens a private confirmation. After approval the bot reads relevant discussion and replies in that conversation.

## What requires your decision

- Sign in to local Codex and open the intended directory. First setup starts a background service for the current user. Codex starts in restricted mode and can request approval in chat.
- If a single-use code appears locally, put it before your first task in a private chat within 15 minutes. Keep the code private. If it expires, repeat setup from the same project.
- Only your direct mentions trigger group tasks. Check the group and what will be shared with the model in the private confirmation. Declining, recalling the request or letting five minutes expire leaves that group disabled. When buttons are unavailable, reply to that exact private message with the button label.

## If the first answer is missing

A ready connection only confirms that the platform is connected. Verify an actual project-specific reply. Repeating `cc-connect-next feishu setup` resumes an interrupted first install without recreating the bot. If another project is busy, wait for it to finish before restarting that service.

When adding a project from an existing Web console, specify the project directory on the host, scan and follow the restart prompt. Other agents and platforms remain available under advanced options. See the [Feishu guide](feishu.md).
