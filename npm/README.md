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

## Usage

```bash
# Run from your project directory with Codex signed in
cc-connect-next feishu setup
```

Scan the QR code and open the chat link once the background connection is ready. Send a task directly. First-time setup prepares the official lark-cli with existing permissions, preserving your current profile and login. See [the install guide](https://github.com/timmyagentic/cc-connect-next/blob/main/docs/getting-started.md) for older releases and service checks.

The starter config uses Codex app-server over stdio with native busy-message
steering enabled. Set `backend = "exec"` explicitly if you need the legacy
per-turn subprocess path; busy messages then fall back to the FIFO queue.

## Documentation

See full documentation at: https://github.com/timmyagentic/cc-connect-next
