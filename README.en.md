<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/?lang=en"><img src="docs/images/cc-connect-next.png" width="100%" alt="CC Connect Next"></a>
</p>

<h1 align="center">Use Codex in Lark</h1>

<p align="center">
  Follow progress and steer Codex in a Lark or Feishu thread while it works on your computer.
</p>

<p align="center">
  <a href="https://github.com/timmyagentic/cc-connect-next/releases/latest"><img alt="Stable release" src="https://img.shields.io/github/v/release/timmyagentic/cc-connect-next?logo=github&amp;label=release&amp;color=1649df"></a>
  <a href="INSTALL.md#2-install"><img alt="npm version" src="https://img.shields.io/npm/v/cc-connect-next?logo=npm&amp;logoColor=white&amp;color=cb3837"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/badge/MIT-247351"></a>
</p>

<p align="center">
  <strong><a href="#quick-start">Start</a></strong> ·
  <a href="https://cc-connect-next.timmyagentic.si/?lang=en">Site</a> ·
  <a href="docs/usage.md">Guide</a> ·
  <a href="#migrate-from-cc-connect">Migrate</a> ·
  <a href="README.md">中文</a>
</p>

## From a chat message to a research brief

How do other reading apps lay out a year in books? Ask Codex before the design meeting. A live card tracks the research. Open the reply for screenshots from WeRead, Douban and Goodreads, plus sources and layout ideas.

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-complete.mp4"><img src="docs/images/feishu-report.gif" width="460" alt="Feishu recording in Chinese. A research request gets a live progress card and a link to the finished document."></a>
</p>

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-complete.mp4">Watch in HD</a> ·
  <a href="https://cc-connect-next.timmyagentic.si/assets/reading-report.pdf">Read the brief (PDF, Chinese) ↗</a>
</p>

- **[Follow up in a thread](https://cc-connect-next.timmyagentic.si/assets/feishu-annual-topic.mp4)** Replies share a session. A separate thread keeps its own context.
- **[Add a detail mid-task](https://cc-connect-next.timmyagentic.si/assets/feishu-annual-steer.mp4)** “Include readers who finished just one book.” Codex app-server can incorporate the request immediately. Progress and the result move to the latest reply.
- **[Quote a teammate](https://cc-connect-next.timmyagentic.si/assets/feishu-annual-group.mp4)** Quote a suggestion and ask Codex to revise the title. Optional [group context](docs/feishu.md#回复前补读近期讨论可选) includes recent messages from the same thread.

The agent in the recording has tools and permission to search the web and write Feishu Docs. Basic chat only needs a local agent and a bot. The outbound connection works without a public IP.

## Quick start

Sign in to the Codex CLI on the computer that holds your project. These commands use Node.js, npm and macOS/Linux paths. On Windows, use an absolute config path. [More installation options](INSTALL.md) · [Already using CC Connect?](#migrate-from-cc-connect)

<a id="first-installation-let-your-agent-do-it"></a>
<details>
<summary><strong>Let a coding agent set it up</strong> · Expand to copy the prompt</summary>

```text
Install stable cc-connect-next for this project so I can chat with local Codex from Lark or Feishu.
First read https://github.com/timmyagentic/cc-connect-next/blob/main/docs/getting-started.md
Inspect existing installations, configs and services. Preserve them. Do not migrate or rebind bots.
I will sign in and scan the QR code. Use the absolute project path, Codex app_server, stdio and
suggest mode. Skip lark-cli for basic chat. Before startup, verify the app audience and allow_from
restrict access to me. Stop if you cannot confirm this.
Help me test /version, /whoami and a project question in a DM. Ask before installing a daemon.
Report the version, config path and test results. Mark any unconfirmed replies UNVERIFIED.
```

</details>

### 1. Install and create a configuration

```bash
npm install -g cc-connect-next@latest
cc-connect-next --config ~/.cc-connect-next/config.toml
```

The first run creates `~/.cc-connect-next/config.toml`. Under `[projects.agent.options]`, set `work_dir` to your project's absolute path. Start with `mode = "suggest"` and keep `app_server` and `stdio`. If the template uses `yolo`, that mode skips approvals and sandbox restrictions.

### 2. Scan the QR code to create a bot

```bash
cc-connect-next feishu setup --config ~/.cc-connect-next/config.toml --recommended --no-lark-cli --set-allow-from-empty
```

Scan with Lark or Feishu. **Before starting**, check who can use the app. Under `[projects.platforms.options]`, restrict `allow_from` to your own `open_id` for this app. If missing, check your identity and permissions in the [Feishu guide](docs/feishu.md). Test in a private chat first.

### 3. Verify a real reply

```bash
cc-connect-next doctor --config ~/.cc-connect-next/config.toml
cc-connect-next --config ~/.cc-connect-next/config.toml
```

Keep the terminal open. Send `/version` and `/whoami` separately to the bot, then ask a question.

> Read this project's README and tell me how to run the tests locally. Leave the files unchanged.

The commands check the version and your identity. A project-specific answer confirms that the request reached Codex. To keep it running, press Ctrl+C, [install the background service](docs/usage.md#daemon-mode) and try again.

<a id="-supported-agents--platforms"></a>

## Other agents and chat platforms

Connect local agents such as Claude Code, Gemini CLI, Cursor or OpenCode. See the guides for [Feishu / Lark](docs/feishu.md), [Telegram](docs/telegram.md), [Slack](docs/slack.md), [Discord](docs/discord.md), [WeCom](docs/wecom.md) and [other platforms](docs/).

Card support, approvals and mid-task steering depend on the combination. Backends without native steering, including Codex `exec`, [queue new messages](docs/usage.md#busy-messages-queue-vs-steer) during a turn.

## Migrate from CC Connect

Next has its own command, service and `~/.cc-connect-next` directory. You can reuse an existing bot. Preview the plan first.

```bash
cc-connect-next migrate --dry-run
```

[Compare the projects](docs/coming-from-cc-connect.md) · [Check compatibility](docs/migration-compatibility.md) · [Migration and rollback](docs/migration.md). Run `migrate --switch` only when ready to stop and disable the original service and start Next.

## Access and privacy

Before adding the bot to a group, check who can send tasks (`allow_from`), whether a mention is required (`group_reply_all`) and whether recent messages go to the model (`group_context`). Defaults vary by version. With `allow_from = "*"`, keep the bot in trusted groups only. [Feishu setup and group access](docs/feishu.md)

Codex runs in your local workspace. Model requests go to your configured provider. Lark or Feishu receives messages and final replies, including quoted code. Native answer cards show progress counts and hide intermediate reasoning and tool arguments. [Permission modes](docs/usage.md#permission-modes) · [Card privacy](docs/feishu-card-contract.md#privacy-boundary)

## Documentation and community

| Goal | Resources |
| --- | --- |
| Daily use | [Sessions and models](docs/usage.md) · [Scheduled tasks and speed tiers](docs/usage.md#scheduled-tasks-cron) · [Completion notifications](docs/completion-notifications.md) |
| Setup | [Configuration](docs/configuration.md) · [Web dashboard (beta)](docs/usage.md#web-admin-dashboard-beta) · [Releases](https://github.com/timmyagentic/cc-connect-next/releases) |
| Extend | [Capabilities](docs/agent-capability-manifest.md) · [Management API](docs/management-api.md) · [Bridge protocol](docs/bridge-protocol.md) · [Feedback and updates](docs/agent-app-features.md) |

[Discussions](https://github.com/timmyagentic/cc-connect-next/discussions) · [Report an issue](https://github.com/timmyagentic/cc-connect-next/issues/new/choose) · [Contribute](CONTRIBUTING.md) · [Development and testing](AGENTS.md)

CC Connect Next is an independently maintained fork of [CC Connect](https://github.com/chenhg5/cc-connect) v1.4.1 with full Git history. Thanks to [@chenhg5](https://github.com/chenhg5) and all upstream contributors. [Upstream audit](docs/upstream-v1.5.0-beta.3-audit.md) · [Attribution](NOTICE) · [MIT license](LICENSE)
