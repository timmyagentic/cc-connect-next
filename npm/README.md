# cc-connect-next

**First time here?** Copy the [Agent install prompt](https://github.com/timmyagentic/cc-connect-next/blob/main/docs/getting-started.md) / [首次安装 Prompt](https://github.com/timmyagentic/cc-connect-next/blob/main/docs/getting-started.zh-CN.md). The agent handles installation, configuration, bot setup, and the background service.

Bridge local AI coding agents (Claude Code, Cursor, Gemini CLI, Codex) to messaging platforms (Feishu/Lark, DingTalk, Slack, Telegram, Discord, LINE, WeChat Work).

Chat with your AI dev assistant from anywhere.

## Install

Install the stable channel:

```bash
npm install -g cc-connect-next
```

Opt into the public beta channel explicitly:

```bash
npm install -g cc-connect-next@beta
```

The installer verifies the matching GitHub Release archive against `checksums.txt` before extraction.

Update an existing npm or standalone installation to the latest stable release:

```bash
cc-connect-next update
```

## Connect Codex to Feishu or Lark

Sign in to Codex locally. From the project directory, run:

```bash
cc-connect-next feishu setup
```

Once the background service connects, follow the bot chat link and send a real task.
If a single-use code appears, put it before your task and a space between them.
Any group member can mention the bot to start a task with recent discussion as context.

## Documentation

See full documentation at: https://github.com/timmyagentic/cc-connect-next
