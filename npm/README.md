# Codex on Lark

Formerly CC Connect Next. New installations use `codex-on-lark`. Existing users can run `cc-connect-next update` (stable) or `cc-connect-next update beta` (beta) and keep their bot, settings and history. This is an independent community project, not affiliated with or endorsed by OpenAI or Lark / Feishu.

Use local Codex from Feishu or Lark with live progress cards, per-thread sessions, mid-task steering, and interactive approvals.

## Quick start

```bash
npm install -g codex-on-lark
codex-on-lark feishu setup
```

Scan the QR code, verify readiness (`codex-on-lark daemon status` and `codex-on-lark doctor`), then open the printed chat link and send a real task. Saving configuration alone does not verify that the bot is online or replying.

The installer verifies the matching GitHub Release archive against `checksums.txt` before extraction.

## Channels and updates

- **Stable channel**: `npm install -g codex-on-lark` (or `codex-on-lark update`).
- **Beta channel**: `npm install -g codex-on-lark@beta` (or `codex-on-lark update beta`). Starting with v0.5, builds focus exclusively on **Codex + Feishu / Lark**; see [the installation runbook](https://github.com/timmyagentic/codex-on-lark/blob/main/INSTALL.md#2-install) for exact channel selection and rollback steps.

The starter configuration uses Codex `app_server` over stdio with native busy-message steering and Full Access (`yolo`, which can access files outside the project directory and the network). Set `backend = "exec"` explicitly for the per-turn subprocess path (busy messages then queue FIFO).

## Documentation

Full documentation and [first installation guide](https://github.com/timmyagentic/codex-on-lark/blob/main/docs/getting-started.md): <https://github.com/timmyagentic/codex-on-lark>
