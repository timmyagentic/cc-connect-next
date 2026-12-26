<div align="center">

# CC Connect Next

**Use your local Codex from Feishu or Lark.**

CC Connect Next is an independently maintained successor to [CC Connect](https://github.com/chenhg5/cc-connect). It runs on your computer and connects private chats, groups and topics to local Codex sessions. Give instructions, refine a request or handle approvals in the topic. Codex works in the bound workspace and replies in the same topic.

[![Release](https://img.shields.io/github/v/release/timmyagentic/cc-connect-next?color=0284c7&label=release)](https://github.com/timmyagentic/cc-connect-next/releases/latest)
[![npm](https://img.shields.io/npm/v/cc-connect-next?color=cb3837&logo=npm&logoColor=white)](https://www.npmjs.com/package/cc-connect-next)
[![License: MIT](https://img.shields.io/github/license/timmyagentic/cc-connect-next?color=blue)](LICENSE)

**[Get started](#first-installation-let-your-agent-do-it)** · [Website](https://cc-connect-next.timmyagentic.si/) · [Feishu setup](docs/feishu.md) · [中文](README.md)

</div>

## ✨ Built for Feishu and Codex

**Pick up where the team left off.** Your team has agreed on a change in the “Orders API” topic. You ask: “@Codex Which endpoint did we decide to change? Check the repository and show me where we need to edit.”

When a group member mentions the bot, Codex receives recent messages from this topic the first time it joins in. Later requests include only messages newer than the last delivery. In the main group conversation, it reads that conversation instead. If another bot proposed the change, you can explicitly allow its public replies in the same topic to be included. Codex can distinguish the proposal's author from the teammate asking for a review, then check the code in the topic's bound workspace. [Group context and peer-bot configuration](docs/feishu.md#回复前补读近期讨论可选)

A native Feishu card shows progress while Codex inspects the code. Send “Check older clients for compatibility too” and the Codex app-server can steer the active turn with that instruction. Further progress and the final answer appear under your follow-up. New configurations use a local app-server over stdio; the Codex `exec` backend queues messages received during a turn.

## 🎬 How a conversation flows

<div align="center">
<img src="docs/images/turn-demo.svg" alt="Feishu and Codex message-flow illustration: start a task, add instructions, receive the result" width="820">
</div>

*Message-flow illustration, not a screen recording.* After a mid-turn supplement, the old card keeps its visible content; progress and the final result continue in the card replying to the newest message.

## 🚀 Quick start

The recommended setup is **an installed, authenticated Codex CLI + a Feishu / Lark bot**. Feishu uses a persistent connection, with no public IP, domain, or certificate required. macOS, Linux, and Windows are supported; npm installation requires Node.js/npm.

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

[First task and retries](docs/getting-started.md) · [Migration](docs/migration.md) · [Other install methods](INSTALL.md)

<a id="-supported-agents--platforms"></a>

## 🧩 Compatibility

Feishu / Lark with Codex is the primary focus. You can also connect agents such as Claude Code, Cursor, Gemini CLI, and OpenCode, and platforms such as Telegram, Slack, and Discord. See the [configuration reference](docs/configuration.md) and [platform guides](docs/) for the full options.

Cards, approvals, and steering support vary by combination. Ordinary busy messages fall back to a queue when native steering is unavailable; see [queue and steering behavior](docs/usage.md#busy-messages-queue-vs-steer).

Scheduled tasks, the web dashboard (beta), voice, feedback, and the official lark-cli integration are covered in the documentation below.

## 🔄 Migrating from official CC Connect

Next has its own command, data directory, and service. Migration can reuse your Feishu bot while preserving the official installation and data. Inspect the plan first:

```bash
cc-connect-next migrate --dry-run
```

To switch services, follow the [migration guide](docs/migration.md) for `migrate --switch`. This stops and disables the official service before starting Next. See [Coming from CC Connect](docs/coming-from-cc-connect.md) and the [migration matrix](docs/migration-compatibility.md) for differences, supported versions, and rollback instructions.

## 🔒 Data and permissions

Codex executes in your local workspace. Messages and final answers pass through Feishu / Lark, and model requests go to your configured provider. Native answer cards hide intermediate reasoning and tool details; code quoted in a final answer is still sent with that reply.

Configuration controls access and Codex's permission mode. See [permission modes](docs/usage.md#permission-modes) and the [card privacy boundary](docs/feishu-card-contract.md#privacy-boundary).

## 📚 Detailed documentation

| Guide | What's inside |
|---|---|
| [First installation](docs/getting-started.md) · [Installation reference](INSTALL.md) | Installation, a real reply, background service, and updates |
| [Feishu setup](docs/feishu.md) | Apps, permissions, topics, groups, and optional lark-cli integration |
| [Usage guide](docs/usage.md) | Sessions, models, permissions, scheduled tasks, voice, and feedback |
| [Configuration reference](docs/configuration.md) | Codex backends, recommended settings, and other adapter options |
| [Capability discovery](docs/agent-capability-manifest.md) | Let your agent query what the current project supports and how to use it |
| [Management API](docs/management-api.md) · [Bridge protocol](docs/bridge-protocol.md) | External control and custom platform adapters |
| [Card contract](docs/feishu-card-contract.md) · [Feedback and update contracts](docs/agent-app-features.md) | Lifecycle, privacy boundaries, and implementation details |
| [Release notes](https://github.com/timmyagentic/cc-connect-next/releases) | Stable and beta features and their requirements |

## 🛠️ Development

See [AGENTS.md](AGENTS.md) and [CONTRIBUTING.md](CONTRIBUTING.md) for architecture, adapter interfaces, and verification requirements. Core does not depend on agent or platform adapters; extensions register through capability interfaces.

```bash
make web
go test ./... -count=1
make build-noweb
```

## 🙏 Attribution & license

cc-connect-next is an independent project derived from [CC Connect](https://github.com/chenhg5/cc-connect) v1.4.1. It preserves the full Git history and adopts upstream changes through [per-change audits](docs/upstream-v1.5.0-beta.3-audit.md). Thanks to [@chenhg5](https://github.com/chenhg5) and every upstream contributor. See [NOTICE](NOTICE) for attribution and [LICENSE](LICENSE) for MIT terms.
