# Codex on Lark

Formerly CC Connect Next. The npm package and CLI remain `cc-connect-next`. This is an independent community project, not affiliated with or endorsed by OpenAI or Lark / Feishu.

**First time here?** Copy the [Agent install prompt](https://github.com/timmyagentic/cc-connect-next/blob/main/docs/getting-started.md) / [首次安装 Prompt](https://github.com/timmyagentic/cc-connect-next/blob/main/docs/getting-started.zh-CN.md). The agent handles installation, configuration, bot setup, and the background service.

Use local Codex from Feishu or Lark with live progress cards, per-thread sessions, mid-task steering and interactive approvals. Other coding agents and messaging platforms are supported as compatibility options.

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

Scan the QR code and open the chat link once the background connection is ready. Send a task directly. See [the install guide](https://github.com/timmyagentic/cc-connect-next/blob/main/docs/getting-started.md) for older releases and service checks.

The starter config uses Codex app-server over stdio with native busy-message
steering enabled. Set `backend = "exec"` explicitly if you need the legacy
per-turn subprocess path; busy messages then fall back to the FIFO queue.

## Documentation

See full documentation at: https://github.com/timmyagentic/cc-connect-next
