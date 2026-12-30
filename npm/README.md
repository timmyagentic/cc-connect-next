# Codex on Lark

Formerly CC Connect Next. The old package ends at 0.4.1. [Switch to codex-on-lark](https://github.com/timmyagentic/codex-on-lark/blob/main/INSTALL.md#upgrading-from-cc-connect-next) to keep your bots, settings and history. This is an independent community project, unaffiliated with OpenAI or Lark / Feishu.

Use local Codex from Feishu or Lark with live progress cards, per-thread sessions, mid-task steering, and interactive approvals.

## Quick start

On macOS, sign in to **the Codex app or Codex in ChatGPT**. With a compatible desktop app, **no separate Codex CLI installation is needed**. On Linux and Windows, install and sign in to Codex CLI.

This source version prefers the Mac app. v0.4.0 and v0.5.0-beta.1 through beta.4 check `PATH` first, then look in `/Applications`.

The new npm package currently installs the **v0.5 beta** by default. For v0.4.0 stable, use the [original package and matching instructions](https://github.com/timmyagentic/codex-on-lark/blob/v0.4.0/INSTALL.md).

```bash
npm install -g codex-on-lark
codex-on-lark feishu setup
```

Scan the QR code, verify readiness (`codex-on-lark daemon status` and `codex-on-lark doctor`), then open the printed chat link and send a real task. Saving configuration alone does not verify that the bot is online or replying.

The installer verifies the matching GitHub Release archive against `checksums.txt` before extraction.

## Channels and updates

- **Default installation**: `npm install -g codex-on-lark` follows npm latest. The separate `codex-on-lark update` command checks the stable channel by default.
- **Beta channel**: `npm install -g codex-on-lark@beta` (or `codex-on-lark update beta`). Starting with v0.5, builds focus exclusively on **Codex + Feishu / Lark**; see [the installation runbook](https://github.com/timmyagentic/codex-on-lark/blob/main/INSTALL.md#2-install) for exact channel selection and rollback steps.

The starter configuration uses Codex `app_server` over stdio with native busy-message steering and Full Access (`yolo`, which can access files outside the project directory and the network). Set `backend = "exec"` explicitly for the per-turn subprocess path (busy messages then queue FIFO).

## Documentation

Full documentation and [first installation guide](https://github.com/timmyagentic/codex-on-lark/blob/main/docs/getting-started.md): <https://github.com/timmyagentic/codex-on-lark>
