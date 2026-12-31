# Codex on Lark installation runbook

Formerly CC Connect Next. New installations use `codex-on-lark`. See [upgrading an existing installation](#upgrading-from-cc-connect-next) before installing another package.

First installation without an existing bot/config? Copy the [Agent install prompt](docs/getting-started.md) / [首次安装 Prompt](docs/getting-started.zh-CN.md).

This runbook is intentionally safe for a person or coding agent to follow. codex-on-lark can be installed beside official CC Connect, but the two runtimes must not connect to the same Feishu app at the same time.

Repository: <https://github.com/timmyagentic/codex-on-lark>

## 1. Inspect before changing anything

```bash
uname -s
uname -m
command -v cc-connect || true
command -v cc-connect-next || true
command -v codex-on-lark || true
cc-connect --version 2>/dev/null || true
cc-connect-next --version 2>/dev/null || true
codex-on-lark --version 2>/dev/null || true
```

Do not modify official CC Connect during inspection, installation, or copy-only migration. The explicit `migrate --switch` cutover is the sole exception and preserves official binaries/data.

## Upgrading from CC Connect Next

CC Connect Next ends at 0.4.1. Its update command and update cards cannot switch packages. This also applies to installations of retired 0.5 betas under the old name. Keep the old executable for rollback. The `migrate` command is for the original CC Connect.

1. Check **every** project for Codex and Feishu/Lark compatibility. Stay on 0.4.1 if you need other adapters. Record the exact config file, runtime working directory, environment and service flags from the existing installation. Back up the configuration, state and any external data. If two independent stores exist, reconcile them before switching.
2. Install `npm install -g codex-on-lark@beta` for the preview, or use the matching standalone download. Verify `codex-on-lark --version` and `codex-on-lark lark-cli doctor`. Keep the original service running until ready. Wait for tasks to finish.
3. For a managed service, stop it with `cc-connect-next daemon stop` and verify it has exited. Set `CONFIG` and `WORKDIR` to the original absolute paths. Reapply the same logging and environment options (including `--no-capture-secrets` if previously used).

   ```bash
   codex-on-lark daemon install --force --config "${CONFIG:?}" --work-dir "${WORKDIR:?}"
   codex-on-lark daemon status
   ```

   For a foreground process, quit the original and run `codex-on-lark --config "${CONFIG:?}"` in the same working directory. Never start two instances for the same bots.
4. Check each bot in chat and verify its existing conversations. If you need to roll back, stop the new process first. If the registration was replaced, run `cc-connect-next daemon install --force --config "${CONFIG:?}" --work-dir "${WORKDIR:?}"` with the original options. If unchanged, use `cc-connect-next daemon start`. For foreground use, restart the old executable with the same configuration. Verify the old service and bots before removing anything.

On macOS and Linux, first startup with an existing `~/.cc-connect-next` backs up regular files into a private `~/.cc-connect-next-backup-*` directory, then links `~/.codex-on-lark` to the existing store. Keep both paths. Old absolute paths, configuration, active threads, history, bindings and scheduled tasks continue to reference the same data. Existing service registrations keep their installed name. Windows uses the original directory directly when it exists. Explicit config and data paths remain in effect. Back up external data directories separately. The snapshot skips links, sockets and devices. Protect it like the original configuration.

If both directories already exist independently, startup stops without merging or overwriting files. Stop both services and back up each directory before reconciling. Do not overwrite newer conversations with the initial snapshot. Never reset macOS permissions to recover data.

## 2. Install

### macOS installer (new installations)

For a release that includes `codex-on-lark-<version>-macos-installer.dmg`, download
that exact DMG from [GitHub Releases](https://github.com/timmyagentic/codex-on-lark/releases),
verify `installer-checksum.txt`, and open **Codex on Lark Installer**. The installer
uses the same signed, version-pinned runtime archive as standalone installation.
It guides project selection, dependency checks, QR binding, and optional native
permissions. An existing npm, standalone or legacy installation is detected and
left unchanged; use its existing update or explicit migration guide instead.

Agents can invoke the same bundled coordinator without driving the wizard:

```sh
# From the mounted, verified installer app; use its real mounted path.
helper="/Volumes/Codex on Lark Installer/Codex on Lark Installer.app/Contents/Helpers/col-installer"
"$helper" --action inspect
"$helper" --action install
"$helper" --action connect --project-dir "$PWD" --confirm-full-access --open-qr
```

Confirm the user wants the product's new-project Full Access mode (no per-step
approval; command execution, network and file access subject to macOS permissions)
before passing `--confirm-full-access`. Existing saved bindings are resumed rather
than reconfigured.

The helper emits versioned JSON lines with distinct download, verification,
install and connect states. `service_ready` only means the exact configured bot
is online; `reply_verified` remains false until a real conversation is confirmed.
The QR is a private, short-lived local file, not a credential to post in chat.
If a previous scan is unconfirmed, check whether the bot was created before
explicitly allowing `--confirm-new-scan`; resume with the same project directory.
For a missing or outdated official Lark CLI, authorize its npm install/upgrade
with `--install-lark-cli` only when needed. Although bridge acquisition itself
does not depend on npm, a clean host may still need Node/npm for official Lark CLI.
`--action permissions` invokes the optional permission assistant from the actual
installed runtime, after connection. Chat requires neither Accessibility nor
screen recording. No password, token or QR content is written to Agent stdout.

The signed bundle pins the exact archives' digests; a disconnected download can
be retried or supplied explicitly with `--asset-dir /absolute/archive/directory`.
The latter does not bypass signature or digest verification and does not make
Feishu authentication offline. A DMG is only offered for releases that actually
ship and pass the installer gate. Existing stable and npm instructions below remain valid.


On macOS, sign in to **the Codex app or Codex in ChatGPT**. With a compatible desktop app, **no separate Codex CLI installation is needed**. On Linux and Windows, install and sign in to Codex CLI.

This source version prefers the Mac app. v0.4.0 and v0.5.0-beta.1 through beta.4 check `PATH` first, then look in `/Applications`.

On macOS, leave `cmd` and `CODEX_CLI_PATH` unset for automatic discovery.
Setup, diagnostics and local tasks look for a compatible signed runtime in
`Codex.app` or `ChatGPT.app` in `/Applications`, then `~/Applications`, before
checking `PATH`. A missing `codex` shell command is normal for a desktop-only
install. Open the client and sign in to Codex as the user who runs the service.
If the runtime fails [native privacy checks](docs/macos-privacy.md), update
the app and retry setup. An explicit `cmd` takes priority over `CODEX_CLI_PATH`
and an invalid override stops setup or startup. The separate `lark-cli`
requirement still applies.

### Published release

Choose the channel that matches your environment (see [GitHub Releases](https://github.com/timmyagentic/codex-on-lark/releases) for exact current tags):

- **CC Connect Next v0.4.1** retains legacy adapters. Use the [original package and matching instructions](https://github.com/timmyagentic/codex-on-lark/blob/v0.4.1/INSTALL.md) for `cc-connect-next@0.4.1`.
- **Beta (`@beta`)**: explicit prerelease channel. Starting with v0.5, builds focus exclusively on **Codex** (`app_server` / `exec`) and **Feishu / Lark** (domestic and international), with reduced dependencies and stricter config/multi-bot boundaries.

```bash
# New package (npm latest currently points to the v0.5 beta)
npm install -g codex-on-lark
codex-on-lark --version

# Public beta channel (explicit opt-in; v0.5+ is Codex + Feishu/Lark only)
npm install -g codex-on-lark@beta
```

The npm installer downloads the same-version native asset from the GitHub release. Supported targets are macOS, Linux, and Windows on amd64 or arm64.

If the old command itself is a retired beta, restore it with `npm install -g cc-connect-next@0.4.1` after stopping that service. For standalone installs, use the matching 0.4.1 GitHub archive. Follow the service rollback steps above.

### Update a published installation

```bash
codex-on-lark update
```

`update` defaults to the Stable channel and accepts an explicit Beta opt-in: `codex-on-lark update [stable|beta]` or `--channel`. It detects whether the running binary belongs to a global npm package or is a standalone executable. npm installs are updated in their existing global prefix to the exact selected version; standalone installs verify the same-release archive against `checksums.txt`, stage and probe the binary, lock the target, and retain rollback protection before replacement. Restart a running daemon after the command completes:

```bash
codex-on-lark daemon restart
```

To follow the npm beta tag explicitly, use `npm install -g codex-on-lark@beta`; `codex-on-lark update --pre` and `--beta` are intentionally rejected.

**How you learn about new releases.** A running daemon checks `update_channel` (`stable` by default, or explicit `beta`) shortly after startup and then daily. When exactly one configured platform supports direct-user messaging, it privately notifies all explicitly listed `admin_from` users. Recent groups, topics, and ordinary sessions are never reminder targets; empty, wildcard, or ambiguous targets stay silent because they cannot identify a fixed private recipient safely. A pass records the project/channel/version only after every administrator succeeds; after a partial failure, the next pass sends to the full explicit list again. From chat, `/upgrade [stable|beta]` shows the exact channel, release type, and artifact, and a later `/upgrade confirm` applies that immutable Plan. Set `update_notice = false` to disable reminders. Pull-based checks remain available with `/upgrade [stable|beta]` or `codex-on-lark check-update [stable|beta]`.

### Current source

When testing an unreleased commit, use Go 1.25+, Node.js 20+, and Git:

```bash
git clone https://github.com/timmyagentic/codex-on-lark.git
cd codex-on-lark
make build
./codex-on-lark --version
```

`make build` builds the embedded web UI before compiling the native binary. For a backend-only development build:

```bash
make build-noweb
```

### GitHub release asset

Release archives use these names:

```text
codex-on-lark-v<VERSION>-darwin-amd64.tar.gz
codex-on-lark-v<VERSION>-darwin-arm64.tar.gz
codex-on-lark-v<VERSION>-linux-amd64.tar.gz
codex-on-lark-v<VERSION>-linux-arm64.tar.gz
codex-on-lark-v<VERSION>-windows-amd64.zip
codex-on-lark-v<VERSION>-windows-arm64.zip
```

Download the exact asset shown on the [release page](https://github.com/timmyagentic/codex-on-lark/releases), verify it against `checksums.txt`, extract it, and place the binary on `PATH`.

Homebrew is not currently a supported codex-on-lark installation method.

### macOS permissions after an update

Release builds use a stable Developer ID Application identity for both Mac
architectures. The switch from `com.timmyagentic.cc-connect-next` to
`com.timmyagentic.codex-on-lark` may require fresh approval even when the
filename stays the same. Only grant access for tasks you need. For later
updates under the same identity, builds must satisfy the previous build's
designated requirement; the release gate checks
the extracted binaries as well as archive checksums. npm and the built-in updater
install the same signed release bytes.

macOS may attribute an Agent child process's access to the background
codex-on-lark service. The Agent receives the effective state directory and
instructions to keep searches within relevant locations. Grant only the access
your task needs. Do not reset the TCC database or grant unrelated directory access
to work around an identity mismatch. See the [macOS signing runbook](docs/macos-signing.md)
for release setup and the separate real-device upgrade acceptance check.

Supported local Codex sessions receive native macOS filesystem deny rules:
accidental personal-folder reads are blocked, including in YOLO mode.
Standalone shell jobs, hooks, and external processes are unchanged. See [macOS privacy](docs/macos-privacy.md)
for selected-workspace exceptions, intentional access, external-process limits,
and the clean-account release acceptance checklist. App Data consent can be
process-lifetime even with stable signing; signing alone cannot prevent it.

从旧的 ad hoc 版本首次切换到 Developer ID 签名版本时，可能需要重新授权一次。
后续版本保持相同产品签名身份；Agent 搜索使用实际数据目录，找不到文件时不应自动
扩大到整个用户目录。不要通过清空 TCC 或授予无关目录权限处理签名失配。
受支持的本地 Codex 会话默认应用原生目录访问限制，包括 YOLO 模式。
独立 Shell 任务、Hook 和外部进程保持原行为；正常开发不需要修改本机指令或授予完全磁盘访问。
明确访问个人目录的例外、覆盖范围与验收要求见上面的 macOS privacy 文档。

## 3. Create or migrate configuration

### New installation

Use the [first-install task](docs/getting-started.md) or run the following command in your project directory with Codex signed in.

```bash
codex-on-lark feishu setup
```

For a fresh install or untouched starter, setup checks Codex before showing the QR code. After scanning, it saves the bot and starts a user-level background service. The link appears when the current project and its platform are ready. **Saving configuration alone does not prove the bot is online or replying**: confirm service readiness with `codex-on-lark daemon status` and `codex-on-lark doctor`, then send a real task in Feishu/Lark and verify you receive an actual reply. Keep the configuration private.

If startup is interrupted after saving the bot, rerun `codex-on-lark feishu setup` in the same project directory to resume verification without scanning again. If a service already exists, setup leaves it in place. The Web console runs inside an existing service and retains its restart controls.

New Codex projects preflight the required official `lark-cli` (with built-in
Skills) before QR scanning and bind an isolated bot profile per platform.
See [section 4](#4-configure-feishu) for profile, Skills, and identity handling.

### Migrate official CC Connect

The normal user journey is a direct production cutover. It reuses the existing
platform credentials; you do not need to create a second Feishu app. Start with
a read-only dry run, then authorize the switch explicitly:

```bash
codex-on-lark migrate --dry-run
codex-on-lark migrate --switch
```

Before writing files or stopping existing services, real migration preflights
the required official `lark-cli` (with built-in Skills); after writing the
migrated config, it binds the selected migrated bot into an isolated per-platform
profile (`[projects.platforms.options].lark_cli_profile`, preserving personal
defaults). For unattended migration where `lark-cli` may need to be installed or
upgraded during preflight, pass `--lark-cli`:

```bash
codex-on-lark migrate --switch --lark-cli
# When different bots exist:
codex-on-lark migrate --switch --lark-cli --lark-cli-project my-project
```

`--dry-run` only reports preflight status; it never installs `lark-cli` or
changes a profile.

`--switch` must run outside a connected CC Agent session and rejects an installed
Codex on Lark service before touching official. It stops and disables official CC Connect, performs the
final migration against a quiet source, then installs and starts codex-on-lark
with the migrated config and the detected official runtime work directory. The
cutover waits for the local API and every configured platform to report Ready;
only then does it privately notify one unique or explicit Feishu/Lark operator.
If final sync or activation/readiness fails, official is restored only after
Codex on Lark is unregistered, its runtime socket no longer answers, and the migrated
config lock is free. Otherwise official stays disabled to prevent duplicate
consumers. Official binaries and data are never deleted.

Plain `codex-on-lark migrate` remains a copy-only advanced operation. It does
not switch traffic or start a daemon and is useful for backups or a deliberately
configured parallel trial.

The default `--source-version auto` validates the actual configuration and
persistent layout without executing any binary recorded by the official daemon.
The current compatibility matrix covers official v1.4.1 and v1.5.0-beta.1
through stable v1.5.0. When provenance is known, record it explicitly on both the dry
run and real migration, for example:

```bash
codex-on-lark migrate --source-version v1.5.0 --dry-run
codex-on-lark migrate --source-version v1.5.0 --switch
```

Unknown configuration fields and unavailable Agent/platform implementations
fail before target writes instead of being silently discarded. Starting with v0.5,
only `codex` and `feishu`/`lark` are compiled in; if your official config still
contains other agents or messaging platforms, stay on the v0.4 stable line or remove those
projects before migrating. See the
[migration compatibility matrix](docs/migration-compatibility.md) for the exact
version-specific boundary.

The defaults are:

```text
source: ~/.cc-connect
target: ~/.codex-on-lark
```

The command reads exactly the official `config.toml`, inventories the effective `data_dir` (including a custom location), and inventories project-local `.cc-connect` directories referenced by configured work directories, multi-workspace roots, project state, or workspace bindings. If the config file is separate from the effective data directory, its sibling files and directories are never inventoried. It copies persistent configuration, sessions, project overrides, cron/timer/heartbeat state, bindings, local provider configuration, and project-local images/attachments without copying a surrounding repository, `.env`, backup tree, or service home. Agent-native stores such as Codex and Claude sessions remain in their original locations, so their existing IDs stay valid.

Before activation it hashes every source, builds the complete result in sibling staging directories, verifies the staged files, and checks the sources again. It activates each destination with an atomic rename and rolls back earlier activations if a later one fails, then writes `migration-manifest.json` with source, target, size, and SHA-256 records. Source/target overlap checks use filesystem identity, rejecting symlinked ancestors and case-only aliases on case-insensitive volumes. Global `data_dir` and project-local access modes and ownership are preserved. Missing custom-target ancestors created by migration inherit the corresponding source root's access and owner; existing ancestors are not modified. The rewritten config remains `0600`. Logs, sockets, locks, restart notifications, daemon metadata, and source symlinks are excluded. A non-empty target is rejected unless `--force` is explicit; `--switch` supplies that explicit final merge and preserves the previous target as a timestamped `*.pre-migration-*` backup. Use `--skip-project-data` only to deliberately omit project-local images and attachments. Copy-only migration never stops or modifies official CC Connect; `--switch` changes only its service running/autostart state and keeps its binary and data intact.

For custom locations:

```bash
codex-on-lark migrate \
  --source /absolute/path/to/official-data \
  --target /absolute/path/to/next-data \
  --dry-run
```

Relative `data_dir`, `work_dir`, and `base_dir` values are resolved from the official daemon's recorded working directory when available. That metadata is read from the official `$HOME/.cc-connect/daemon.json` even when `--source` is a separate config directory; a same-named config sibling is not trusted. Malformed metadata, or a recorded working directory that is missing or inaccessible, fails preflight instead of silently changing the base for relative paths. An omitted `data_dir` still means `$HOME/.cc-connect`, and only the custom config root's `config.toml` is copied. A separate custom `data_dir` is accepted only when every regular path matches known CC Connect persistent state; unexpected files or directories fail preflight instead of being copied from a broad service home. If daemon metadata is stale or the official process was launched manually from another directory, add `--runtime-work-dir /absolute/original/cwd`; the explicit override wins.

Configuration paths follow official CC Connect's `${NAME}` placeholder semantics. A configured `data_dir` that does not exist yet is treated as empty, so the valid configuration file still migrates. Unreadable optional project data or malformed project state/binding metadata does not discard the global migration, and the metadata file itself is still copied verbatim; each skipped discovery source is printed and recorded in `migration-manifest.json`. Grant access or repair the metadata, then rerun before treating project-local migration as complete.

## 4. Configure Feishu

If you already have bot credentials, bind them in place of the QR step. Skip this command after a successful scan.

```bash
codex-on-lark feishu setup --project my-project --app cli_xxx:sec_xxx
```

**Adding a second bot vs rebinding an existing bot:**
- **CLI `feishu add --project <name>`** (QR onboarding or `--app cli_xxx:sec_xxx`, supports `--platform-type feishu|lark`): appends an additional Feishu/Lark bot to an existing project without creating a new project or modifying existing bots, `work_dir`, or differing `allow_from` lists. Rejects `--platform-index` and duplicate apps; new bindings verify owner access independently and fail closed when no verified scanner identity is available. Restart the service after saving and verify the new slot with `codex-on-lark feishu setup --project <name> --platform-index <N>`.
- **Web dashboard (`Project Detail → Add platform` / 「项目详情 → 添加平台」)**: safe non-overwriting append and duplicate-project / multi-bot `allow_from` safeguards apply **starting with `v0.5.0-beta.1`** (builds with `create`/`add` separation). On those versions, creating a project refuses to overwrite an existing project name, **Project Detail → Add platform** appends an additional Feishu/Lark bot without modifying existing bots, `work_dir`, or differing `allow_from` lists, and project settings keep differing multi-bot `allow_from` lists read-only.
- **Stable `v0.4` users**: Web QR setup in `v0.4` does not separate create vs add and can update/overwrite an existing first platform binding. Back up `config.toml` first and manually append a separate `[[projects.platforms]]` block instead of using Web QR to add another bot on `v0.4`.
- **CLI `feishu new` vs `feishu bind`**: `feishu new` is for creating a new or unconfigured target via QR onboarding and refuses to overwrite an already-configured binding. Use `feishu bind --project <name> --app cli_xxx:sec_xxx` (adding `--platform-index <N>` for a specific slot) to explicitly rebind or rotate credentials.

New Codex projects use Full Access (`yolo`) and the recommended Feishu profile
even in unattended setup. Full Access allows Codex to run commands, reach the
network, and read or modify files outside `work_dir` (subject to OS permissions
and macOS personal-directory protection); omitting `mode` in a hand-written
config still falls back to `suggest`. Use `--no-recommended` to skip the profile. Existing
projects keep their execution mode. Applying `--recommended` fills missing
settings and preserves explicit values.

### Required official lark-cli and built-in Skills

Codex on Lark requires the official `lark-cli` with built-in Skills support (`lark-cli skills list` and `lark-cli skills read`).

- **Early preflight**: `codex-on-lark feishu setup` checks both Codex and official `lark-cli` (including built-in Skills) before issuing a QR code. If `lark-cli` is missing or outdated, setup offers to install or upgrade only the official npm CLI package (`npm install -g @larksuite/cli@latest`, never running global Skills installers). `--no-lark-cli` is deprecated and rejected.
- **Per-bot identity isolation**: Each Feishu/Lark bot binds its own verified profile (`[projects.platforms.options].lark_cli_profile`) checked via `lark-cli --profile <name> whoami --as bot`. Multi-bot projects inject the exact receiving bot's `LARKSUITE_CLI_PROFILE` per session without mutating your global default profile, personal logins, or custom `agent.options.env` / `append_system_prompt`. Unbound or mismatched bots fail closed instead of falling back to personal or other bot profiles.
- **On-demand official Skills**: New Codex sessions (`app_server` and `exec`) receive concise guidance to discover and read built-in official Skills on demand (`lark-cli skills list` / `lark-cli skills read <name>[/<path>]`) strictly under `--as bot`.
- **Upgrade safety**: Both `codex-on-lark update` and in-chat `/upgrade` preflight `lark-cli` before draining or replacing a running service, preserving existing config, sessions, and running daemons when the dependency is missing or outdated.

Setup passes the App Secret to `lark-cli profile add --app-secret-stdin`, never through child argv, inherited environment values, codex-on-lark output, or temporary files. It never runs `auth login`, grants scopes, installs global Skills copies, or sends a test message.

Use the commands below to diagnose or repair `lark-cli` and bot profile bindings at any time without rescanning your bot:

```bash
codex-on-lark lark-cli doctor
codex-on-lark lark-cli setup --project my-project
```

If several different Feishu/Lark bots are configured, `--project` is required;
use `--platform-index` when that project itself has more than one. Pass
`--set-default` only if you deliberately want to switch the global default
profile (by default, personal defaults are preserved). Do not run
`lark-cli event consume` with this same profile while codex-on-lark is
running: normal HTTP API commands can share the App, but a second event
connection can compete for the bot's events.

### The recommended Feishu configuration

New Codex projects quote the triggering message, show a compact status footer and render file references. A group task requires a mention from an allowed sender. Recent messages from that group or topic are included with the request.

```toml
[projects.display]
card_mode = "rich"               # Feishu Card 2.0 answer card: counts only, never reasoning text
thinking_messages = false        # keep reasoning out of the chat
tool_messages = false            # keep tool calls and their arguments out of the chat
show_context_indicator = false   # deprecated no-op, kept for config compatibility
reply_footer = true              # show the compact "model · effort · elapsed" footer
hide_agent_footer = true         # strip the equivalent lines the agent emits itself

[projects.references]
normalize_agents = ["codex"]     # the project's own agent; "all" when its syntax is not known
render_platforms = ["feishu"]
display_path = "smart"
marker_style = "emoji"
enclosure_style = "code"

[projects.platforms.options]
enable_feishu_card = true        # interactive card client instead of plain messages
reply_to_trigger = true          # reply in a quote of the triggering message
share_session_in_channel = true  # share ordinary group conversations across users
thread_isolation = "topics_only" # isolate real Feishu topics; use topic_per_message to auto-topic every group message
done_emoji = "Done"              # react when a turn finishes, so the chat pushes a notification
group_reply_all = false          # require a mention in groups
group_context = true             # include recent context for Codex (omitted runtime default: false)
```

Most of these already match the built-in defaults. The profile still spells them out, so a configuration you accepted keeps producing the same chat surface when a future release changes what an unset key means.

Two things it deliberately does not touch, because they are specific to your installation rather than to Feishu: credentials, and the `allow_from` / `allow_chat` scope. **Set that scope before relying on `group_reply_all`** — without it the bot answers every message in every group it belongs to:

```toml
[projects.platforms.options]
allow_from = "ou_your_open_id"   # or "*"
allow_chat = "oc_your_chat_id"   # or "*"
```

The card appears immediately, shows only anonymous reasoning/tool counts, streams the answer in the same quoted card, and ends with a localized completion label (`✅ Done` in English, `✅ 已完成` in Chinese) or a localized generic failure label. Reasoning, tool details, token/context metadata, and working directories are omitted; the default footer adds only model, effort, and elapsed time and can be disabled with `reply_footer = false`.

See the [Feishu answer-card contract](docs/feishu-card-contract.md) for the exact lifecycle, privacy boundary, fallback behavior, locale coverage, and executable verification commands.

Set `card_mode = "legacy"` only when intentionally opting back into inherited CC Connect rendering.

## 5. Validate the cutover plan

Validate the source and environment before switching production:

```bash
codex-on-lark --version
codex-on-lark migrate --dry-run
```

The dry run uses the same config, plugin, path, permissions, persistent-state,
source-identity, and target checks as the real switch without changing either
service. Review every skipped discovery and source-reference warning before
continuing.

After a successful `--switch`, run:

```bash
codex-on-lark daemon status
codex-on-lark doctor
```

`--switch` already waits for the service manager to report codex-on-lark as
installed and running. `doctor` checks the migrated configuration, Agent CLI and
login state, every configured platform, local dependencies, network reachability,
and official-service coexistence. It never opens a platform connection, so one
real message remains the final client-visible acceptance.

If a platform cannot connect after startup, the process stays up and retries, and says so 30 seconds in:

```text
level=ERROR msg="platform startup incomplete" detail="my-project/feishu (1000040346: app_id is invalid) cannot deliver messages ..."
```

No separate Feishu app is needed for the normal migration. The official daemon
is stopped and disabled before Codex on Lark starts with the migrated credentials, so
there is never an intentional two-consumer window. A separate app is required
only for an advanced parallel trial using copy-only migration.

Expected isolated identities:

| Boundary | Official CC Connect | codex-on-lark |
|---|---|---|
| Command | `cc-connect` | `codex-on-lark` |
| Data | `~/.cc-connect` | `~/.codex-on-lark` |
| macOS launchd | `com.cc-connect.service` | `com.codex-on-lark.service` |
| Linux systemd | `cc-connect.service` | `codex-on-lark.service` |
| API socket | `~/.cc-connect/run/api.sock` | `~/.codex-on-lark/run/api.sock` |

## 6. Direct production switch

Run the one explicit cutover command after the dry run succeeds. Repeat any
custom `--source`, `--target`, `--source-version`, or `--runtime-work-dir`
options from the dry run:

```bash
codex-on-lark migrate --switch
codex-on-lark daemon status
```

The command requires no installed Codex on Lark service, then stops/disables official,
final-syncs, installs/starts Codex on Lark, waits for the local API plus every configured
platform to report Ready, and directly sends the private completion message.
`daemon status` shows Service separately from Runtime/Platforms. Use
`--notify-project` and `--notify-user` when the operator is not unique.
Notification failure does not roll back a successful cutover.

Rollback leaves official data intact:

```bash
codex-on-lark daemon uninstall
# Re-enable official autostart for your service manager:
# macOS: launchctl enable gui/$(id -u)/com.cc-connect.service
# Linux user: systemctl --user enable cc-connect.service
# Linux system: sudo systemctl enable cc-connect.service
# Windows: Enable-ScheduledTask -TaskName cc-connect
cc-connect daemon start
```

## Agent completion checklist

For a fresh QR setup, give the user the chat link once the connection is ready. For an official CC Connect migration, report these items separately.

- exact codex-on-lark version and installation source;
- target OS and architecture;
- `~/.codex-on-lark` and config permission checks;
- dry-run migration result and whether `--switch` was authorized;
- confirmation that `--switch` ran outside a connected CC Agent session and no Codex on Lark service was already installed;
- migration manifest path and every timestamped pre-migration backup;
- confirmation that the official daemon was stopped and disabled before the final sync, and that Codex on Lark was installed and reported running afterward;
- the reported official runtime work directory when the config contains relative paths;
- confirmation that official binaries/data were preserved and the old service was disabled;
- independent command, data directory, service, and API socket names;
- confirmation that the normal cutover reused the migrated platform credentials without a parallel consumer;
- whether the private completion message was sent or why the target/send was skipped;
- any validation that remains unverified.
