# Bot directory and diagnostics

Both routes use Management API authentication and its normal `{ok:true,data:…}` envelope. Only the three fields below identify a bot. Never match by project, platform, order or display name alone.

## `GET /api/v1/bots`

`data.bots` is an array. Each row has `project`, `platform`, `binding_fingerprint` (lowercase SHA-256 of `app_id`, empty if unknown), `app_id`, `name`, `work_dir`, `configured`, `loaded`, `state`, `tools_state`. `open_url` is optional, generated only for valid IDs on the official domain. A running adapter may supply a name and an unsigned HTTPS `avatar_url` from its already-verified bot-info cache. No extra network lookup is made. The fallback label uses the project and App ID.

- `state`: `ready`, `standby`, `starting`, `unavailable`, `not_loaded`, `unknown`. `reason`, when present, is a category: `standby`, `starting`, `connection_failed`, `identity_unavailable`, `not_loaded`, `ambiguous_binding`, `unknown_binding`. A live connection does not prove message delivery.
- `platform_index` is the CLI's 1-based Feishu/Lark-family slot, never a display index. Only unambiguous configured targets have a slot. `default_config` is true only for a target in the user's default home configuration. Do not suggest a target-specific repair command unless both are available; avoid a working directory containing a different `config.toml`.
- `tools_state`: `ready`, `unavailable` or `unknown`; only unexpired in-process CLI + bot identity evidence counts. GET never invokes a CLI.
- Optional policy: `allow_from`, `allow_chat` (comma-separated, `*` unrestricted, `closed` for a fail-closed placeholder, `restricted` for a non-public ACL), `group_only`, `group_context`, `thread_isolation` (`off`, `topics_only`, `topic_per_message`), `group_reply_all`, `group_reply_all_chat_count` (if positive, only selected chats allow mention-free replies), `group_shared_session`.
- A loaded row describes the effective directory and policy. `settings_pending:true` means the saved directory, policy or tool binding differs. `tools_pending:true` specifically means the saved CLI profile selection differs from the loaded one, including adding or removing a pin. Restart the service to load the change, then recheck. Old cached success is not returned as `tools_state:ready`. Neither profile names nor comparison keys are returned. A newly configured binding has `configured:true, loaded:false`; a runtime-only binding has `configured:false, loaded:true`. Duplicate identities are not merged or diagnosable.

## `POST /api/v1/diagnostics`

JSON body: `{ "project": "demo", "platform": "feishu", "binding_fingerprint": "<fingerprint from GET>" }`. Returns `data.checks: [{id,state,detail?,remediation?}]`. States: `ok`, `warning`, `error`, `unknown`, `skipped`. Error codes: 400 malformed target, 404 not found, 409 ambiguous, 503 configuration unavailable. Routes are read-only. No installs, sign-in, writes to project configuration, new connections, model requests or message delivery.

| Check `id` | Possible non-success `detail` | `remediation` when applicable |
| --- | --- | --- |
| `bot_connection` | directory reason above | `check_connection`, `restart_service`, `check_binding` |
| `codex_runtime` | `runtime_unavailable`, `unsupported`, `timeout` | `check_runtime` |
| `codex_login` | `login_failed`, `unsupported`, `timeout` | `check_login` |
| `work_dir` | `directory_unavailable`, `not_configured` | `check_directory` |
| `mac_accessibility`, `mac_screen_recording` | `not_granted`, `not_probed`, `not_macos` | `check_permissions` |
| `lark_cli` | `missing`, `broken`, `timeout` | `check_tools` |
| `lark_skills` | `outdated`, `broken`, `timeout` | `check_tools` |
| `lark_identity` | `unbound`, `ambiguous`, `mismatch`, `error`, `timeout`, `not_configured`, `profile_pending` | `check_profile`, `restart_service` |

`detail` and `remediation` are stable localization keys, never raw CLI output. A skipped or unknown probe must not be shown as a pass. `work_dir` checks directory read access, not write permission. Mac checks require a native launchd process and never prompt. CLI identity is checked as a bot, never via personal login. For a loaded bot this tests its running profile only. While `tools_pending` is true, an otherwise successful identity probe becomes `warning` with `profile_pending` and `restart_service`; failed, skipped and unknown probes retain their states. A successful setup verification of the saved profile alone does not change this status.
