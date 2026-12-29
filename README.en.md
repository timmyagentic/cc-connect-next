<p align="center"><img src="docs/images/codex-on-lark.png" width="112" alt="Codex on Lark" /></p>

<h1 align="center"><a href="https://codex-on-lark.timmyagentic.si/?lang=en">Codex on Lark</a></h1>

<p align="center">
  Control Codex on your computer from Feishu or Lark.<br>
  Use live progress cards, per-thread sessions, mid-task instructions and in-chat approvals.
</p>

<p align="center">Formerly CC Connect Next. Existing installations keep their configuration and history through the <a href="INSTALL.md#upgrading-from-cc-connect-next">compatibility upgrade</a>. An independent community project, not affiliated with or endorsed by OpenAI or Lark / Feishu.</p>

<p align="center">
  <a href="https://github.com/timmyagentic/codex-on-lark/releases/latest"><img alt="Stable release" src="https://img.shields.io/github/v/release/timmyagentic/codex-on-lark?logo=github&amp;label=release&amp;color=1649df"></a>
  <a href="INSTALL.md#2-install"><img alt="npm version" src="https://img.shields.io/npm/v/codex-on-lark?logo=npm&amp;logoColor=white&amp;color=cb3837"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/badge/MIT-247351"></a>
</p>

<p align="center">
  <strong><a href="#quick-start">Start</a></strong> ·
  <a href="#demos">Demos</a> ·
  <a href="docs/usage.md">Daily use</a> ·
  <a href="#advanced-reference-and-docs">Reference</a> ·
  <a href="#migrate-from-cc-connect">Migrate</a> ·
  <a href="README.md">中文</a>
</p>

## Features

- **Focused on Codex + Feishu / Lark**: supports both domestic Feishu (`feishu`) and international Lark (`lark`), both Codex `app_server` and `exec` backends, multiple projects and bots, providers/models, voice, and scheduled jobs.
- **Mid-task steering**: Codex `app_server` merges follow-up instructions into the active turn via native `turn/steer`. The previous card freezes with its content intact while progress and the final reply move under your latest message. Backends without native steering (such as `exec`) and explicit profile switches queue in order. [Steering and queue behavior](docs/usage.md#busy-messages-queue-vs-steer)
- **Native Feishu and Lark cards**: execution status, anonymous reasoning/tool counts, and streaming answers update in one quoted card while intermediate reasoning text and tool arguments stay hidden. [Card behavior](docs/feishu-card-contract.md)
- **Thread isolation and group context**: every real Feishu/Lark topic gets an independent Codex session (and can bind its own directory in [multi-workspace mode](docs/usage.md#multi-workspace-mode)). Quote a group message and mention the bot, or enable [group context](docs/feishu.md#回复前补读近期讨论可选) to include recent discussion from the same group or topic.
- **In-chat approvals and completion notices**: approve or decline Codex requests directly in chat. Optional [completion notifications](docs/completion-notifications.md) send the requester a private summary and a link back to the original conversation from the same bot.

## Quick start

**Upgrading from CC Connect Next?** Update in place with `cc-connect-next update` (stable) or `cc-connect-next update beta` (beta). Wait for tasks to finish before restarting the existing service. No new QR scan is needed. [Upgrade and macOS permissions](docs/getting-started.md#macos-permissions-and-upgrades)

On macOS, sign in to **the Codex app or Codex in ChatGPT**. With a compatible desktop app, **no separate Codex CLI installation is needed**. On Linux and Windows, install and sign in to Codex CLI.

This source version prefers the Mac app. v0.4.0 and v0.5.0-beta.1 through beta.4 check `PATH` first, then look in `/Applications`.

The commands below require Node.js and npm. Feishu and Lark connect over an outbound WebSocket without a public IP or reverse proxy.

The new npm package currently installs the **v0.5 beta** by default. For v0.4.0 stable, use the [original package and matching instructions](https://github.com/timmyagentic/codex-on-lark/blob/v0.4.0/INSTALL.md).

Run these two commands in your project directory and scan the QR code with Feishu or Lark:

```bash
npm install -g codex-on-lark
codex-on-lark feishu setup
```

Once setup reports the background connection is ready, open the printed chat link and send your first real task:

```text
Trace the sign-in flow in this project and show me the relevant code.
```

<a id="first-installation-let-your-agent-do-it"></a>
<details>
<summary><strong>Let a coding agent set it up</strong> · Expand to copy the prompt</summary>

```text
Connect this Codex project to Lark or Feishu. Keep existing bots, services and logins. On macOS, use the desktop app first and skip installing a separate Codex CLI.

For a fresh install, run npm install -g codex-on-lark, then codex-on-lark feishu setup --lark-cli in this project. Keep Full Access, show me the QR code and keep secrets private. Preflight and reuse or install the required official lark-cli (with built-in Skills, CLI only without global Skills installers) and bind an isolated bot profile with existing permissions while preserving personal defaults.

If an older version skips automatic startup and no service conflicts, start the background service. Verify the project and connection, then give me the chat link for my first task.
```
</details>

<details>
<summary><strong>Release channels (stable / beta) and rollback</strong></summary>

- `npm install -g codex-on-lark` follows the npm latest tag. To select the beta tag explicitly, run `npm install -g codex-on-lark@beta`.
- Stay on the v0.4 stable line if you still need legacy adapters outside Codex + Feishu/Lark. Rolling back from a beta build requires installing the pinned stable version explicitly and restarting the daemon (`/upgrade stable` does not downgrade). See [installation and rollback details](INSTALL.md#2-install).
</details>

- **Saved config is not proof of delivery**: verify readiness with `codex-on-lark daemon status` and `codex-on-lark doctor`, and confirm you receive an actual reply to your task in Feishu/Lark.
- **Recovering an interrupted first start**: rerun `codex-on-lark feishu setup` in the same project directory; it resumes without scanning again.
- **Adding a second bot vs rebinding**: use CLI `codex-on-lark feishu add --project <name>` or Web **Project Detail → Add platform** (safe Web append starting with `v0.5.0-beta.1`) to attach another Feishu/Lark bot safely; on the v0.4 stable line, back up `config.toml` first and add a separate `[[projects.platforms]]` block manually instead of using Web QR (older Web QR can overwrite the existing binding). `feishu new` refuses to overwrite an existing binding; use `feishu bind` to explicitly replace or rotate credentials on a targeted slot. [Multi-bot version boundary](INSTALL.md#4-configure-feishu)

[First installation guide](docs/getting-started.md) · [Installation runbook](INSTALL.md) · [Feishu / Lark setup guide](docs/feishu.md)

### Common chat commands

| Command | Action |
| --- | --- |
| `/new` | Start a new session |
| `/list`, `/switch <id>` | List or resume sessions |
| `/model`, `/reasoning`, `/mode` | Inspect or change the model, reasoning effort, and permission mode |
| `/fast <task>`, `/quality <task>` | Run one turn with a fast or high-quality answer profile |
| `/stop` | Stop the current task |

## Demos

### Task execution and results

The bot forwards a message to Codex on the host machine and returns the result in the same conversation. This recording uses separately authorized web search and Feishu Docs tools.

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-complete.mp4"><img src="docs/images/feishu-report.gif" width="450" alt="Submitting a task in Feishu, tracking execution and opening the result"></a>
</p>

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-complete.mp4">Full recording</a> · <a href="https://codex-on-lark.timmyagentic.si/assets/reading-report.pdf">Sample output (PDF)</a>
</p>

### Live cards and thread isolation

**Live cards** display execution status and answers while hiding intermediate reasoning and tool arguments. **Thread isolation** preserves context for follow-ups and keeps separate conversations independent.

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-reply.mp4"><img src="docs/images/feishu-reply.gif" width="332" alt="Live progress in a native Feishu card"></a>
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-topic.mp4"><img src="docs/images/feishu-topic.gif" width="308" alt="Multi-turn conversation in one thread"></a>
</p>

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-reply.mp4">Live progress</a> · <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-topic.mp4">Threaded conversations</a>
</p>

### Mid-task instructions and message quotes

**Steering** moves progress and the final response to the latest message. **Quoting** gives the agent a specific group message as input. Optional [group context](docs/feishu.md#回复前补读近期讨论可选) adds recent discussion from that thread or group.

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-steer.mp4"><img src="docs/images/feishu-steer.gif" width="332" alt="Adding an instruction to an active turn"></a>
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-group.mp4"><img src="docs/images/feishu-group.gif" width="294" alt="Quoting a group message as task input"></a>
</p>

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-steer.mp4">Mid-task instructions</a> · <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-group.mp4">Quoted messages</a>
</p>

## Migrate from CC Connect

Codex on Lark uses its own command (`codex-on-lark`), background service, and `~/.codex-on-lark` data directory. You can reuse an existing Feishu/Lark bot—preview read-only before switching:

```bash
codex-on-lark migrate --dry-run
codex-on-lark migrate --switch
```

`migrate --switch` stops and disables the official service before starting Codex on Lark, keeping the official binary and data intact for rollback. Starting with v0.5, builds compile only Codex and Feishu/Lark; if an official config contains other adapters, migration preflight rejects it before writing—stay on the v0.4 stable line or remove unsupported projects first.

[Compare the projects](docs/coming-from-cc-connect.md) · [Migration compatibility](docs/migration-compatibility.md) · [Migration and rollback guide](docs/migration.md)

## Access and privacy

- **Full Access scope**: new Codex projects created by `feishu setup` write `mode = "yolo"` (Full Access), which allows Codex to run commands, reach the network, and read or modify files outside the project directory (subject to OS permissions and macOS personal-directory protection). Hand-written configs that omit `mode` fall back to `suggest`; switch anytime in chat with `/mode`.
- **Group access**: before adding the bot to a group, check `allow_from`, `allow_chat`, `group_reply_all`, and `group_context`. New Codex projects require group mentions and enable recent group context by default. With `allow_from = "*"`, add the bot to trusted groups only. [Feishu setup and group access](docs/feishu.md)
- **Data flow and privacy**: Codex runs in your local workspace and sends model requests to your configured provider. Feishu/Lark receives messages and final replies, including quoted code. Native cards display progress counts while hiding intermediate reasoning and tool arguments, and macOS enforces native personal-directory deny rules for supported local Codex sessions. [Permission modes](docs/usage.md#permission-modes) · [Card privacy](docs/feishu-card-contract.md#privacy-boundary) · [macOS privacy](docs/macos-privacy.md)

## Advanced reference and docs

| Stage | Resources |
| --- | --- |
| Getting started | [First installation](docs/getting-started.md) · [Installation runbook](INSTALL.md) · [Feishu / Lark setup](docs/feishu.md) · [Migrate from CC Connect](docs/migration.md) |
| Daily use | [Usage guide (sessions, models, profiles, voice, cron, FAQ)](docs/usage.md) · [Completion notifications](docs/completion-notifications.md) · [Chat update experience](docs/update-experience.md) |
| Advanced reference | [Minimal config example](config.example.toml) · [Generated configuration reference](docs/configuration.md) · [Web dashboard](docs/usage.md#web-admin-dashboard-beta) · [Capability Manifest](docs/agent-capability-manifest.md) · [Management API](docs/management-api.md) · [Bridge protocol](docs/bridge-protocol.md) |

Query every supported option in your installed binary directly from the CLI without reading the full catalog:

```bash
codex-on-lark config capabilities --search "group context"
```

## Community and attribution

[Releases](https://github.com/timmyagentic/codex-on-lark/releases) · [Discussions](https://github.com/timmyagentic/codex-on-lark/discussions) · [Report an issue](https://github.com/timmyagentic/codex-on-lark/issues/new/choose) · [Contribute](CONTRIBUTING.md) · [Development and testing](AGENTS.md)

Codex on Lark (formerly CC Connect Next) is an independently maintained fork of [CC Connect](https://github.com/chenhg5/cc-connect) v1.4.1 with full Git history. Thanks to [@chenhg5](https://github.com/chenhg5) and all upstream contributors. [Upstream audit](docs/upstream-v1.5.0-beta.3-audit.md) · [Attribution](NOTICE) · [MIT license](LICENSE)
