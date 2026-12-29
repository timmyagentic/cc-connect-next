# Codex on Lark

Formerly CC Connect Next. The npm package and CLI command remain `cc-connect-next`. This is an independent community project, not affiliated with or endorsed by OpenAI or Lark / Feishu.

Use local Codex from Feishu or Lark with live progress cards, per-thread sessions, mid-task steering, and interactive approvals.

## Quick start

```bash
npm install -g cc-connect-next
cc-connect-next feishu setup
```

Scan the QR code, verify readiness (`cc-connect-next daemon status` and `cc-connect-next doctor`), then open the printed chat link and send a real task. Saving configuration alone does not verify that the bot is online or replying.

The installer verifies the matching GitHub Release archive against `checksums.txt` before extraction.

## Channels and updates

- **Stable channel**: `npm install -g cc-connect-next` (or `cc-connect-next update`).
- **Beta channel**: `npm install -g cc-connect-next@beta` (or `cc-connect-next update beta`). Starting with v0.5, builds focus exclusively on **Codex + Feishu / Lark**; see [the installation runbook](https://github.com/timmyagentic/codex-on-lark/blob/main/INSTALL.md#2-install) for exact channel selection and rollback steps.

The starter configuration uses Codex `app_server` over stdio with native busy-message steering and Full Access (`yolo`, which can access files outside the project directory and the network). Set `backend = "exec"` explicitly for the per-turn subprocess path (busy messages then queue FIFO).

## Documentation

Full documentation and [first installation guide](https://github.com/timmyagentic/codex-on-lark/blob/main/docs/getting-started.md): <https://github.com/timmyagentic/codex-on-lark>
