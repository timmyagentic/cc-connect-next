# Codex on Lark 运行管理台 / Operations console

## 从问题出发

- **机器人不回复**：在「运行概览」选择异常项，或打开「机器人」，按项目、名称或应用标识找到目标。核对当前运行的目录、域、连接状态和最近接收、提交、回复的时间。这是各阶段最近一次记录，并非一条消息的完整追踪。点「开始诊断」后才检查本机运行时、登录、目录、系统权限和工具身份。未核实不等于失败。可先预览再复制脱敏报告，不会自动上传或发送消息。
- **修复后仍不可用**：区分磁盘配置与运行中的绑定。工具身份变更或应用替换后，等任务结束并重启，再对同一机器人复查。手工验证已保存的身份不能证明旧进程加载了新身份。不要为解决一个机器人的故障放开整个项目的权限。
- **查进度或结果**：进行中的普通任务、需要审批/输入、排队和最近结束的回合分开展示。最近回合仅限本次服务启动后保留的最多 20 条；最近会话是单独的持久历史入口。工作区无法安全定位时回原工作区查看。打开会话默认只读。只有明确点击「切换并继续」才尝试激活；忙碌、工作区改绑、Bridge 未启用或会话失效时不会自动换到别处。
- **更换管理员**：按机器人核对 `open_id`（不同应用不可互换）。先加入继任者、核对名单及角色、保存并完成必要的重启，验证继任者实际能进入，再移除原管理员。不要把清空名单当作拒绝所有人。权限扩大会要求单独确认；间接引用或无法安全改写的配置需在本机处理。更新通知发件人另在「更新与维护」指定。
- **维护服务**：先确认当前任务和要影响的项目。保存、重载、重启是不同动作。目录及平台过滤规则需要重启；仅调整管理员、角色或禁用命令可重载。确认更新前核对安装方式、版本、通道、影响提示。连接中断或回执不明时先复查，不要重复安装。重启后复核新进程和每个目标机器人，不能以 HTTP 恢复代替连接验证。
- **排查定时任务**：在「定时任务 → 运行记录设置」查看是否已配置和实际加载。历史默认关闭；开启会在本机保存包含原始提示词或命令的任务定义，影响所有项目的 Cron 和 Timer，须明确同意并重启。停用不删除既有历史。运行记录分别显示调度、执行和投递证据。旧记录无证据即为未知，结果无法精确匹配时不提供会话入口。只有最新、同一任务版本、明确未开始执行且当前预检允许的失败可确认重试；「立即执行」是独立的新请求。

## Management API additions

All paths are relative to `/api/v1`. Use the management authorization header, not a URL token. Except for the event stream, successful JSON responses use `{ok:true,data:...}`. Read-only operations do not invoke a paid model, send a chat message or install a package.

| Request | Contract |
| --- | --- |
| `GET /activity` | `tasks`, `recent`, `queued_total`, `bots`. Current process, bounded history. No prompt or tool bodies. Approval and user-input waits are not executions. `scoped` means the ID cannot be used as a project-store link. |
| `GET /activity/events` | Authenticated `text/event-stream`, first notice on subscribe, then coalesced `data: changed` invalidations only. Refresh after disconnect. No activity polling. |
| `GET /activity/sessions` | Up to six project/session IDs with platform and timestamp. No transcript, inferred alias or automatic activation. |
| `GET /bots`, `POST /diagnostics` | [Bot identity, readiness and diagnostic contract](management-bots.md). Diagnostics are explicitly requested for one exact binding. |
| `GET /access` | Returns `projects`, built-in `commands`, `revision`, `reload_required` and `restart_required`. Project and bot editability are separate. |
| `PATCH /access` | Send `project`, `revision` and changed fields. `bot` requires `type` and `binding_fingerprint` plus `allow_from` and/or `allow_chat`. Project fields are `admin_from`, `disabled_commands`, `mode`, and `users` (entire role policy). `confirm_risks` names individually reviewed changes. Conflict or ambiguity: 409, do not replay. The server revalidates the change. |
| `GET /settings`, `PATCH /settings` | Global settings use revision-aware patches. To change scheduled history, send only `revision`, `history_enabled` and `confirm_history:true`. Restart explicitly. `history_recording` describes the loaded Cron store, not a delivery guarantee. |
| `GET /maintenance` | [Check, confirm, cancel, restart and choose a notification binding](management-maintenance.md). Acceptance of an operation is not verification. |
| `GET /cron/schedules` | Optional `project` filter. The next run comes from the active scheduler. No raw prompt or shell body. |
| `GET /cron/{job}/runs?project=...` | `available`, `runs`, `has_more`; use `before` with the last run ID to paginate. Missing receipts never imply success. See [storage and retention](scheduled-history.md). |
| `POST /cron/{job}/runs/{run}/retry` | `{project,confirm:true}`. Revalidates the target, configuration, latest eligible preflight failure and absence of active work; reserves a new attempt before dispatch. A conflict is not a successful retry. |

The dashboard uses `GET /config?redacted=1` only when the administrator explicitly expands the settings summary. The legacy raw `/config` response is sensitive and is not a diagnostic export. Do not expose the management listener to an untrusted network.
