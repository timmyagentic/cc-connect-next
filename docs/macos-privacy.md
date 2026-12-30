# macOS privacy prompts

On macOS, codex-on-lark supplies native filesystem permission profiles to
supported local Codex exec and app-server sessions by default. These deny
unrelated personal-directory access, including in YOLO mode. They apply to new,
resumed, and subsequent turns without relying on the model remembering a prompt.
Ordinary development outside personal folders does not require editing local
AGENTS.md files or granting Full Disk Access.

## Reviewing macOS permissions

The signed CLI launches the same executable as a one-time per-user GUI LaunchAgent for local permission review. This avoids requesting access for npm or the terminal host. Launching the bridge in a terminal or using a separate external tool can give it a different responsible process. The review applies to the installed background executable.

- Chat needs none of these permissions. Choose **Maybe later** or press Esc to skip. Copy the command on the overview to reopen it in Terminal, usually `codex-on-lark permissions setup` or `cc-connect-next permissions setup` for a legacy install.
- `codex-on-lark permissions check` preflights accessibility and screen capture. It leaves folders and other task-specific permissions unknown. It cannot predict whether an individual agent sandbox will permit a task.
- `/permissions` in a verified private administrator chat returns a short status only. It cannot open the panel or request access. The service continues running while the panel is open or when no GUI session exists.
- Local network, App Management, media and other task-specific prompts may appear during real use. Full Disk Access is never requested. The assistant never reads or resets TCC. The receipt means the review was offered, regardless of the user's decisions.

### Accessibility and screen recording

Open the relevant row (⌘1 or ⌘2). A small floating panel shows the installed
executable and the name of the list to use. Look for that executable in
[Accessibility](https://support.apple.com/guide/mac-help/mh43185/mac) or
[Screen & System Audio Recording](https://support.apple.com/guide/mac-help/mchld6aa7d23/mac).
Use the list that includes the screen. **System Audio Recording Only** does
not enable capture of the screen. On macOS 13 and earlier, look for
[Screen Recording](https://support.apple.com/guide/mac-help/mchld6aa7d23/13.0/mac/13.0).

1. If the program is listed, enable it in Settings. The assistant cannot detect whether a disabled entry exists.
2. If missing, drag the icon, filename or any part of the program row directly into the named list in Settings. Enable the matching row there. The drag exports the installed executable’s file URL.
3. Respond to macOS if prompted. Return to the floating panel to check again. Press Return or choose **Check again** when it appears. After cancelling or refusing a request, you can retry in Settings. **Not confirmed** means the current process could not verify access. If macOS asks for a restart, finish running tasks first, restart the service and reopen the assistant.

To add the program without dragging, choose **Copy path** (⌘C). Click **+**
under the list, press ⇧⌘G, paste with ⌘V and select the file. Enable its entry.

Right-click the program row or press ⌘/ to reopen Settings, show the file in
Finder or request a macOS prompt. Use the back arrow or Esc for the overview.
The panel uses window bounds to fit beside Settings where possible. It never
highlights a guessed row or draws over the system permission switches.

### Per-folder and per-app access

Use ⌘3 or ⌘4 on the overview. Open any target apps first. Select only the
folders or apps you need (⌘1 through ⌘4 within the list), then choose
**Request selected** (⌘Return). macOS may prompt separately for each item.
The assistant opens selected directories without enumerating contents and
requests Apple Events permission per running target. **Accessible** records a
successful directory open. Individual tasks can still have tighter sandbox limits.

Checks run one at a time. **Stop after this item** leaves the current prompt
to you. Successful items leave the selection. Others stay selected for retry.
If no prompt appears, review the corresponding switches in Settings (⌘,),
then retry the selected items. Returning to the assistant never resubmits them.
Esc goes back to the overview. **Done** closes the assistant.

## Why native enforcement

A reminder to avoid `find ~` is not a boundary. In the reported incident the
Agent received that reminder and still scanned the home directory to locate
codex-on-lark. The runtime now supplies its exact executable path as well as
the effective data directory. Cron management should use the declared CLI/API.

The privacy rules are enforced by Codex's own sandbox. There is no external
`sandbox-exec` around the Agent: macOS rejects initializing a second Seatbelt
sandbox inside an existing one, even when the outer sandbox allows everything.
Blanket wrapping breaks native Agent sandboxes and is not a compatible fix.
Approval behavior and filesystem access are separate: YOLO still automatically
approves ordinary work, but does not remove these personal-directory rules.

## Protected paths

Rules deny access under these paths in the service user's home:

- Desktop, Documents, Downloads, Pictures, Music, Movies
- Library/Containers and Library/Group Containers
- Library/Mail, Messages, Safari, Calendars, Reminders, HomeKit,
  IdentityServices, PersonalizationPortrait, Metadata/CoreSpotlight
- Library/Mobile Documents and Library/CloudStorage

The runtime does not enumerate these directories. Ordinary code directories,
tool installations, caches, and Library/Keychains remain subject to the selected
Codex mode's existing permissions. This is a finite policy, not a complete list
of every location that macOS may protect.

Protection is at **directory-category granularity**. If a selected `work_dir`
is inside Documents, this session retains the mode's existing access to
Documents, while Desktop, Downloads, app containers, and the other categories
remain denied. This is broader than a single-project exception: Git requires
ancestor metadata that Codex 0.163 cannot separately allow under a denied
parent. Existing mode restrictions still apply; workspace-write does not gain
write access to sibling projects.

Selecting `~` or `/` does not exempt all personal directories beneath it.
For intentional access to an additional category, configure its name:

```toml
[macos_privacy]
enabled = true
allow_directories = ["Documents"]
```

Explicit exceptions apply to supported Codex sessions in this service and
retain the selected execution mode's access level for the **whole category**.
Names are exactly those in the list above, such as `Library/Containers`.
Arbitrary paths and globs are rejected. Home and workspace paths containing
glob/control characters are unsupported because native profile keys interpret
patterns; no directory scanning is performed to expand them.
An exception does not grant TCC access or authorize a new task. A workspace
located in a protected category can still require the relevant macOS consent;
the goal is to prevent unrelated prompt bursts, not suppress legitimate consent.

The setting takes effect after restarting codex-on-lark. Existing Agent
processes retain their previous configuration. `enabled = false` explicitly
restores legacy Codex permission selection without changing OS permissions.
Linux and Windows keep their existing behavior.

On access denial the Agent is instructed to stop that access and report the
missing scope once, rather than retry with another tool or broaden its search.
The deterministic guarantee is the native filesystem policy, not that the
model will always follow the explanation.

## Coverage and compatibility

This change covers filesystem operations enforced by supported local Codex
exec/app-server sessions, including Agent shell descendants and prompt-based
scheduled jobs routed through those sessions. It does not claim to guard:

- Non-Codex external tools or adapters (starting with v0.5, only Codex is compiled in).
- Standalone exec cron/timers, custom shell commands, hooks, or webhook exec.
- Remote app-server, desktop bridges, tmux servers, or external MCP/services.
- Host-native file operations such as attachment and configuration APIs.
- Other users' home directories, pre-opened file descriptors, hard links,
  relocated protected directories, or newly protected macOS locations.
- Apple Events, Accessibility, screen capture, and non-filesystem permissions.

On macOS, sign in to the Codex desktop app or Codex in ChatGPT. First setup
and local sessions prefer a compatible desktop runtime in `/Applications` or
`~/Applications` before looking for `codex` on `PATH`. A desktop installation
does not require a separate CLI. Explicit `cmd` or `CODEX_CLI_PATH` overrides
remain authoritative. A sign-in failure stops setup before registration.

The native desktop executable must pass OpenAI signature verification before
it runs. With privacy protection enabled, stable runtimes require version
0.163.0 or later. Only signed desktop builds can use numbered alpha, beta or
rc previews above that floor. The first check of each preview in a process
uses a temporary Codex home and synthetic files to confirm protected reads and writes
are denied and project writes match each mode. A changed executable requires
fresh verification. An incompatible app can fall back to an existing stable
CLI under the same privacy rules. Update the desktop app if no compatible
runtime is available.

Runtime version checks do not authenticate or request a model response.
Conflicting custom permission, sandbox, approval, or profile flags are rejected.
Use the normal codex-on-lark mode setting to select a policy.

For `auto-edit` / `full-auto`, custom legacy `sandbox_workspace_write` settings
(additional writable roots, network access, or temporary-directory exclusions)
are currently rejected after reading Codex's effective configuration. Inheriting
`:workspace` would otherwise drop those settings and could widen write access.
They are **not migrated or silently replaced** by this change.

YOLO retains ordinary repository and linked-worktree Git writes through narrow
metadata grants. Resolving `.git`, `gitdir`, and `commondir` does not invoke Git
or enumerate personal folders. A pointer into a denied directory receives no
implicit exception. Read-only/workspace modes retain native metadata protection.

Unsupported native configuration must fail explicitly; do not retry using
unrestricted mode. This policy does not isolate hostile workloads from
IPC/network services or replace existing
managed security requirements. The app-server `suggest` mode retains its
interactive approval behavior; an explicitly approved escalation is not a
guarantee of sandboxed execution. Automatic modes continue to use `never`.

“Access data from other apps” is an App Data filesystem prompt, not an Apple
Events prompt. Its consent can expire with the process even with stable signing.
Stable Developer ID signing remains necessary for persistent folder consent
across upgrades, but cannot prevent an unintended access.

## Release acceptance

Tests must use synthetic personal directories, an isolated Codex home, and no
model requests. Verify that the actual native sandbox denies protected reads,
writes, traversal and symlinks while allowing normal work and declared category
exceptions.
Verify native profile selection for exec, resume, app-server thread start/resume,
and every new turn. Test unsupported runtimes without an unrestricted fallback.

Before declaring a released binary free of the reported prompts, use a fresh
macOS VM/account with a signed launchd installation:

1. Ordinary chat, cron management, a long/resumed/compacted session, and a
   deliberately broad search produce no unrelated privacy prompts.
2. Deliberately selected project access requests only relevant consent.
3. Native sandbox behavior, cancellation, keychain use, and normal builds work.
4. Restart and signed A-to-B upgrade preserve intended behavior. Test persistent
   Files & Folders consent separately from process-lifetime App Data consent.

Synthetic denial tests do not establish zero TCC prompts on a clean signed
launchd installation. An already-authorized developer account is not that
acceptance evidence.

References:

- [Codex permission configuration](https://learn.chatgpt.com/docs/config-file/config-reference).
- [Apple WWDC23: What's new in privacy](https://developer.apple.com/videos/play/wwdc2023/10053/).
- [Apple DTS: repeated App Data prompts](https://developer.apple.com/forums/thread/742147).
- [Issue 166](https://github.com/timmyagentic/codex-on-lark/issues/166).
