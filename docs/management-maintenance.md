# 管理 API：更新与维护

所有路径的前缀为 `/api/v1/maintenance`。需配置管理令牌并用 `Authorization: Bearer …` 认证。写请求使用 JSON 对象。成功均返回 `{ "ok": true, "data": … }` 中的完整状态，失败为 `{ "ok": false, "error": "…" }`，客户端遇到冲突或连接中断应重新读取状态，不自动重试安装。

| 方法 | 路径（相对前缀） | JSON 请求 | 行为 |
| --- | --- | --- | --- |
| GET | 空 | 无 | 只读本机状态；不联网、不推送、不安装。 |
| POST | `/check` | `{}` | 只在当前通道准备服务端计划，最多 45 秒；重新检查替换旧计划。 |
| POST | `/confirm` | `{ "id": "…", "target_version": "v1.2.3", "channel": "stable" }` | 确认本次计划，202 表示已受理而非成功。确认前展示目标、资产、等待任务与重启的影响。 |
| POST | `/cancel` | `{ "id": "…" }` | 取消当前 Web 检查、待确认计划或等待；不能打断安装、重启或聊天发起的操作。 |
| PATCH | `/notice` | `{ "project": "demo", "binding": "…", "previous": "" }` | 三项必填；`previous` 必须是页面上次读取的 `binding`（自动选择为空串），已被修改则返回 409，需重新读取。`binding` 传空串恢复自动选择。不会发测试消息，不会改变权限或全局通知开关。 |

```ts
type Maintenance = {
  current_version: string
  installation: 'standalone' | 'npm' | 'unknown'
  channel: 'stable' | 'beta'
  active_tasks: number
  notice_enabled: boolean
  can_check: boolean
  reason?: 'dev_build' | 'unavailable' | 'busy' | 'channel_mismatch'
  update: {
    stage: 'idle' | 'checking' | 'up_to_date' | 'available' | 'expired' | 'waiting'
      | 'downloading' | 'verifying-package' | 'installing' | 'verifying'
      | 'restarting' | 'completed' | 'failed' | 'cancelled'
    id?: string
    target_version?: string
    archive_asset?: string
    notes?: string // 发布者文本，只按纯文本显示
    expires_at?: string // RFC 3339；待确认计划 10 分钟后过期
    can_confirm: boolean
    can_cancel: boolean
    reason?: 'check_failed' | 'plan_mismatch' | 'plan_expired' | 'preflight_failed'
      | 'wait_timeout' | 'install_failed' | 'verification_failed' | 'restart_failed'
      | 'version_mismatch' | 'interrupted' | 'npm_scripts_blocked' | 'persistence_failed' | 'timeout'
    recovery?: 'check_again' | 'check_installation' | 'restore_backup' | 'restart_manually'
    connections_pending?: boolean
  }
  notices: Array<{
    project: string
    binding: string // 保存的完整指纹，空串为自动
    selected: string // 实际解析出的唯一指纹，空串表示未找到唯一绑定
    admin_count: number
    admin_hints: string[] // 只展示脱敏后的明确管理员，不是可写目标
    can_save: boolean
    reason?: 'disabled' | 'no_admin' | 'missing_binding' | 'ambiguous' | 'unsupported' | 'offline'
    bots: Array<{binding: string; platform: string; hint: string; ready: boolean}>
  }>
}
```

`id` 仅用于该次 Web 操作。浏览器不能指定源、命令、路径、安装器或其他版本。确认被受理时立即暂停新任务准入，预检后等待所有项目已受理任务结束，最长 30 分钟；失败或取消后恢复准入，安装超时 10 分钟。重启导致 HTTP 中断不代表完成，重新连接后以实际运行版本核验结果；`connections_pending` 表示并非所有机器人已就绪。`restore_backup` 仅提示人工检查保留的备份，不执行回退。`check_installation` 表示需先人工核对当前安装和运行版本。

`projects.update_notice_binding` 使用平台绑定的完整 SHA-256 小写十六进制指纹。仅允许同一项目中能私聊且指纹唯一的机器人；多机器人未指定、指纹失配、管理员为空或含通配符均不借用其他机器人或最近会话。开启全局通知后按已有周期私聊该项目明确列出的 `admin_from`，不会因保存而立即投递。无法确认旧配置或磁盘绑定时拒绝保存。聊天更新回执绑定原始项目、平台及应用指纹，重启后原应用未就绪、丢失或有歧义时不会切换到其他同名机器人。
