<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/?lang=en"><img src="docs/images/cc-connect-next.png" width="100%" alt="CC Connect Next"></a>
</p>

<p align="center">
  Control Codex on your computer from Feishu or Lark.<br>
  Use live progress cards, per-thread sessions, mid-task instructions and in-chat approvals.
</p>

<p align="center">
  <a href="https://github.com/timmyagentic/cc-connect-next/releases/latest"><img alt="Stable release" src="https://img.shields.io/github/v/release/timmyagentic/cc-connect-next?logo=github&amp;label=release&amp;color=1649df"></a>
  <a href="INSTALL.md#2-install"><img alt="npm version" src="https://img.shields.io/npm/v/cc-connect-next?logo=npm&amp;logoColor=white&amp;color=cb3837"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/badge/MIT-247351"></a>
</p>

<p align="center">
  <strong><a href="#quick-start">Start</a></strong> ·
  <a href="#demos">Demos</a> ·
  <a href="docs/usage.md">Guide</a> ·
  <a href="#migrate-from-cc-connect">Migrate</a> ·
  <a href="README.md">中文</a>
</p>

## Features

- **Mid-task steering** uses the Codex app-server `turn/steer` method to add instructions to an active task. The original card stays visible while progress and the result move to the latest reply. [Steering and queue behavior](docs/usage.md#busy-messages-queue-vs-steer)
- **Native Feishu and Lark cards** show execution status, tool counts and the streaming answer in a single message. Intermediate reasoning and tool arguments stay hidden. [Card behavior](docs/feishu-card-contract.md)
- **Each thread has its own Codex session.** Follow-ups retain context, and threads can bind to different local project directories in [multi-workspace mode](docs/usage.md#multi-workspace-mode).
- **Quote a group message** and mention the bot to have Codex respond to the original text. Optional [history retrieval](docs/feishu.md#回复前补读近期讨论可选) includes recent messages from the same group or thread.
- **Approve or decline Codex requests** directly in chat. Optional [completion messages](docs/completion-notifications.md) send the requester a private summary and a link to the original conversation.

## Quick start

Feishu and Lark use an outbound connection with no public IP or reverse proxy required. Install Node.js and npm, then install and sign in to Codex CLI on the host machine. Supported systems include macOS, Linux and Windows. [Installation options](INSTALL.md) · [Migrate from CC Connect](#migrate-from-cc-connect)

<a id="first-installation-let-your-agent-do-it"></a>
<details>
<summary><strong>Let a coding agent set it up</strong> · Expand to copy the prompt</summary>

```text
Connect Codex in this project to Lark or Feishu. Check local Codex sign-in and reuse existing settings, bots and services. Do not overwrite or migrate them.

For a first install, use npm install -g cc-connect-next@latest. Run cc-connect-next feishu setup from the project directory. Keep the new project’s Full Access default. Show the QR code and wait for me to scan. Keep credentials private.

Reuse or install lark-cli with existing permissions. Preserve existing logins and the default profile. Decline any older prompt to switch the default. Continue basic chat setup if the tool is unavailable.

If an older version skips automatic startup and no service conflicts, install and start the background service with the saved configuration. Check the project, service status and Lark connection. When ready, give me the bot name and chat link for my first task. Mark untested message delivery as unverified.
```
</details>

### Install from a terminal

Run these commands in the project directory and scan the code with Lark or Feishu.

```bash
npm install -g cc-connect-next@latest
cc-connect-next feishu setup
```

First-time setup checks Codex sign-in, prepares the Lark tools and starts the background service. When the connection is ready, open the chat link and send your first task, such as “Trace the sign-in flow in this project and show me the relevant code.”

New projects use **Full Access**. If the app is visible only to the scanner and is exclusive to this project, any group member can mention the bot to run a task with recent context. Only add it to trusted groups. [First install and older releases](docs/getting-started.md) · [Feishu setup](docs/feishu.md)

### Common chat commands

| Command | Action |
| --- | --- |
| `/new` | Start a session |
| `/list`, `/switch <id>` | List or resume sessions |
| `/model`, `/mode` | Inspect or change the model and permission mode |
| `/stop` | Stop the current task |

## Demos

### Task execution and results

The bot forwards a message to Codex on the host machine and returns the result in the same conversation. This recording uses separately authorized web search and Feishu Docs tools.

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-complete.mp4"><img src="docs/images/feishu-report.gif" width="450" alt="Submitting a task in Feishu, tracking execution and opening the result"></a>
</p>

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-complete.mp4">Full recording</a> · <a href="https://cc-connect-next.timmyagentic.si/assets/reading-report.pdf">Sample output (PDF)</a>
</p>

### Live cards and thread isolation

**Live cards** display execution status and answers while hiding intermediate reasoning and tool arguments. **Thread isolation** preserves context for follow-ups and keeps separate conversations independent.

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-reply.mp4"><img src="docs/images/feishu-reply.gif" width="332" alt="Live progress in a native Feishu card"></a>
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-topic.mp4"><img src="docs/images/feishu-topic.gif" width="308" alt="Multi-turn conversation in one thread"></a>
</p>

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-reply.mp4">Live progress</a> · <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-topic.mp4">Threaded conversations</a>
</p>

### Mid-task instructions and message quotes

**Steering** moves progress and the final response to the latest message. **Quoting** gives the agent a specific group message as input. Optional [group context](docs/feishu.md#回复前补读近期讨论可选) adds recent discussion from that thread or group.

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-steer.mp4"><img src="docs/images/feishu-steer.gif" width="332" alt="Adding an instruction to an active turn"></a>
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-group.mp4"><img src="docs/images/feishu-group.gif" width="294" alt="Quoting a group message as task input"></a>
</p>

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-steer.mp4">Mid-task instructions</a> · <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-group.mp4">Quoted messages</a>
</p>

<a id="-supported-agents--platforms"></a>

## Other agents and chat platforms

- **Coding agents** include Claude Code, Gemini CLI, Cursor and OpenCode. [Adapter configuration](docs/configuration.md)
- **Chat platforms** include [Telegram](docs/telegram.md), [Slack](docs/slack.md), [Discord](docs/discord.md) and [WeCom](docs/wecom.md). [Platform guides](docs/)

Card support, approvals and mid-task steering depend on the combination. Backends without native steering, including Codex `exec`, [queue new messages](docs/usage.md#busy-messages-queue-vs-steer) during a turn.

## Migrate from CC Connect

Next has its own command, service and `~/.cc-connect-next` directory. You can reuse an existing bot. Preview the plan first.

```bash
cc-connect-next migrate --dry-run
```

[Compare the projects](docs/coming-from-cc-connect.md) · [Check compatibility](docs/migration-compatibility.md) · [Migration and rollback](docs/migration.md). Run `migrate --switch` only when ready to stop and disable the original service and start Next.

## Access and privacy

Before adding the bot to a group, check who can send tasks (`allow_from`), whether a mention is required (`group_reply_all`) and whether recent messages go to the model (`group_context`). New Codex projects require group mentions and include recent context by default. With `allow_from = "*"`, keep the bot in trusted groups only. [Feishu setup and group access](docs/feishu.md)

Codex runs in your local workspace. Model requests go to your configured provider. Lark or Feishu receives messages and final replies, including quoted code. Native answer cards show progress counts and hide intermediate reasoning and tool arguments. [Permission modes](docs/usage.md#permission-modes) · [Card privacy](docs/feishu-card-contract.md#privacy-boundary)

## Documentation and community

| Goal | Resources |
| --- | --- |
| Daily use | [Sessions and models](docs/usage.md) · [Scheduled tasks and speed tiers](docs/usage.md#scheduled-tasks-cron) · [Completion notifications](docs/completion-notifications.md) |
| Setup | [Configuration](docs/configuration.md) · [Web dashboard (beta)](docs/usage.md#web-admin-dashboard-beta) · [Releases](https://github.com/timmyagentic/cc-connect-next/releases) |
| Extend | [Capabilities](docs/agent-capability-manifest.md) · [Management API](docs/management-api.md) · [Bridge protocol](docs/bridge-protocol.md) · [Feedback and updates](docs/agent-app-features.md) |

[Discussions](https://github.com/timmyagentic/cc-connect-next/discussions) · [Report an issue](https://github.com/timmyagentic/cc-connect-next/issues/new/choose) · [Contribute](CONTRIBUTING.md) · [Development and testing](AGENTS.md)

CC Connect Next is an independently maintained fork of [CC Connect](https://github.com/chenhg5/cc-connect) v1.4.1 with full Git history. Thanks to [@chenhg5](https://github.com/chenhg5) and all upstream contributors. [Upstream audit](docs/upstream-v1.5.0-beta.3-audit.md) · [Attribution](NOTICE) · [MIT license](LICENSE)
