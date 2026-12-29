# 使用指南

使用 0.4.1 的老用户可先查看[升级准备与离线回退](transition.zh-CN.md)。


cc-connect-next 完整功能使用指南。

## 目录

- [会话管理](#会话管理)
- [账户额度（`/usage`）](#账户额度usage)
- [忙时消息：排队 vs 并入（steer）](#忙时消息排队-vs-并入steer)
- [反馈通道（`/feedback`）](#反馈通道feedback)
- [权限模式](#权限模式)
- [API Provider 管理](#api-provider-管理)
- [模型选择](#模型选择)
- [工作目录切换（`/dir`、`/cd`）](#工作目录切换dircd)
- [引用查看（`/show`）](#引用查看show)
- [飞书配置 CLI](#飞书配置-cli)
- [微信个人号配置 CLI](#微信个人号配置-cli)
- [Claude Code Router 集成](#claude-code-router-集成)
- [Claude Code PermissionRequest Hooks](#claude-code-permissionrequest-hooks)
- [语音消息（语音转文字）](#语音消息语音转文字)
- [语音回复（文字转语音）](#语音回复文字转语音)
- [图片与文件回传](#图片与文件回传)
- [定时任务 (Cron)](#定时任务-cron)
- [Shell 配置](#shell-配置)
- [多机器人中继](#多机器人中继)
- [守护进程模式](#守护进程模式)
- [多工作区模式](#多工作区模式)
- [Web 管理后台（Beta）](#web-管理后台beta)
- [Bridge — 外部适配器接入（Beta）](#bridge--外部适配器接入beta)
- [配置参考](#配置参考)

---

## 会话管理

每个用户拥有独立的会话和完整的对话上下文。通过斜杠命令管理：

| 命令 | 说明 |
|------|------|
| `/new [问题]` | 创建新会话；提供问题时，立即作为首条消息处理 |
| `/list` | 列出当前项目的会话 |
| `/switch <id>` | 切换到指定会话 |
| `/current` | 查看当前会话 |
| `/history [n]` | 查看最近 n 条消息；单条长度受 `[display].history_max_len` 控制，默认 1000 |
| `/usage` | 查看账号/模型限额使用情况 |
| `/provider [...]` | 管理 API Provider |
| `/model [<name\|alias\|number>\|reset]` | 查看/设置本聊天模型，reset 恢复跟随默认 |
| `/model default [<name\|alias\|number>]` | 查看当前机器人/项目的全局默认，修改需要管理员权限 |
| `/dir [路径]` | 查看或切换 Agent 工作目录 |
| `/show <引用>` | 按引用查看文件、目录或代码片段 |
| `/allow <工具名>` | 预授权工具 |
| `/reasoning [<等级>\|chat [<等级>\|reset]]` | 查看推理强度、更改默认值，或设置本聊天强度（别名 `/effort`）|
| `/mode [名称]` | 查看或切换权限模式 |
| `/stop` | 停止当前执行 |
| `/help` | 显示可用命令 |

会话中 Agent 请求工具权限时，回复 **允许** / **拒绝** / **允许所有**。

也可以为项目开启“空闲后自动切换新会话”：

```toml
[[projects]]
name = "demo"
reset_on_idle_mins = 60
```

开启后，如果用户长时间未发消息，下一条普通消息会自动进入一个新的会话；旧会话仍会保留在 `/list` 中，不会被删除。

### 自动恢复加密上下文

本地 Codex app-server 返回 `thinking_signature_invalid` 或
`invalid_encrypted_content` 时，适配器等待当前回合结束、关闭原生进程，清理原历史文件中的
加密状态。普通对话、可读工具结果和原生会话 ID 都会保留。随后重新加载同一会话，
利用已有工具结果续接未完成的请求，每次用户请求最多重试一次。仅密文上下文可能从本次重试丢弃。
改写原文件前，会在旁边持久化唯一的隐藏、非 JSONL 原始备份，权限为 0600。
备份保留供人工恢复，但不会注入本次重试；备份失败则停止恢复，不改写原文件。
不会重放历史工具，但不保证模型后续动作恰好执行一次；同线程 daemon 重启检查点静默保留。

首次签名错误和恢复步骤在内部处理。清理或重试失败时正常显示错误。`/stop` 会取消恢复。
仍有后台命令运行时，会停止清理，避免丢失执行结果。运行态 Manifest 通过
`automatic_session_recovery` 声明本地 app-server 支持情况。

### 切换模型时保留历史

`/model <name>` 保留对话历史，只更改本聊天模型，从下次新请求生效，不打断当前回复。`/model reset` 恢复跟随默认。使用 `/model default <name>` 修改当前机器人/项目的全局默认需要管理员权限，已固定模型的聊天和其他机器人不受影响。作用范围和优先级见[模型选择](#模型选择)。

---

## 账户额度（`/usage`）

`/usage` 按需查询当前 Agent 的供应商账户，显示额度使用百分比和重置时间。
Codex 查询本机登录的 ChatGPT OAuth 账户；Claude Code 调用自身的 `/usage`，
读取当前 5 小时和一周的额度。其他 Agent 会提示不支持该命令。

会话 context 百分比和每轮 token 统计已移除，`/usage` 独立保留。
它不读取 CPA 的用量数据库。使用 CPA 或仅 API Key 的 Codex 配置时，仍需本机
另有 ChatGPT OAuth 登录；结果对应该登录账户，不代表 CPA 当前选择的上游账户。

---

## 忙时消息：排队 vs 并入（steer）

当上一条消息仍在处理中时，新消息背后可能是两种意图：

- **排队（queue）**——"先做完当前任务，再把这条当作独立请求处理。"
- **并入（steer）**——"把这条纠正、约束或新证据并入正在执行的任务。"

```toml
[queue]
max_depth = 5
busy_message_mode = "steer"   # "steer"（默认）或 "queue"

# 每项目覆盖：
[[projects]]
name = "conservative-project"
busy_message_mode = "queue"
```

**`steer`（默认）。** 后端支持原生 steer 时，普通忙时消息并入正在进行的交互回合，沿用该回合的模型、推理强度、速度和单次回答档位。聊天或项目默认值的修改从下一个独立回合生效。显式指定档位、模型或推理强度的消息排队开启独立回合。复用会话的定时任务运行期间，普通聊天消息也会排队。后端不支持原生 steer 时使用 FIFO 队列。Codex 默认通过 stdio 使用支持原生 steer 的 app-server 后端：

```toml
[projects.agent.options]
backend = "app_server"   # 默认；原生 turn/steer
app_server_url = "stdio" # 默认；本地子进程传输
```

如果要为当前 CC Connect 项目覆盖 Codex 上下文窗口，可在同一张表中设置正整数。
CC Connect 会在两种 Codex 后端上都把它作为结构化 `-c` 覆盖下发；省略时继续使用
Codex 模型或自身配置中的默认值：

```toml
[projects.agent.options]
model_context_window = 872000
```

Codex app-server thread 会在 `thread/start` 返回后、首个 turn 开始前立即获得
用户可见标题。所有 Codex App 标题都会带可配置的来源前缀，默认是 `[飞书]`：

```toml
[projects.agent.options]
session_title_prefix = "[飞书]" # 省略或留空时同样使用 [飞书]
session_title_model = ""        # 默认：确定性本地标题
```

设置 `session_title_model = "gpt-5.3-codex-spark"` 后，可选择使用本机 Codex CLI
生成标题。CC Connect 只会通过 stdin 传入已经清洗、最长 48 字的标题候选，并在隔离的
`codex exec --ephemeral` 进程中执行。该调用使用只读沙箱，忽略项目/用户规则和插件，
超时为 10 秒，不会进入用户 thread 历史。它会继承 agent 已配置的 `env`，确保代理、
证书和认证环境与主 Codex 会话一致，但不继承项目 CLI extra args 或项目 cwd。它会增加
Codex 延迟与用量；模型不可用、
超时、非零退出或输出无效时都会回退到确定性标题。该选项默认关闭。

普通消息在回合启动期间到达，可以等回合就绪后并入。Codex 通过 `turn/steer` 发送追加内容，用 `expectedTurnId` 指定目标回合。确认无法追加时，例如目标回合已经结束，消息回退到队列。

**`queue`。** 设置 `busy_message_mode = "queue"` 可始终使用会话级 FIFO：忙时消息在当前回合结束后作为新回合处理（v0.1.3 之前的行为）。若 steer 结果**未知**（RPC 超时），消息刻意**不会**自动重新排队——那可能造成重复投递——你会收到明确的警告提示。

**`/ps <消息>`**（别名 `/btw`）无论配置为何种模式，始终是显式 steer。在支持 steer 的后端上它并入进行中的回合；在显式选择的 Codex `exec` 后端上，它会返回明确报错，而不是对同一线程并发启动第二个 `codex exec` 进程。不支持 steer 能力的 agent 保持原有行为（回合中 stdin 注入）。

**卡片交接。** 在富卡片平台（飞书）上，steer 成功后进行中的进度卡片会交接到最新消息：

1. 被 steer 的消息立刻获得自己的卡片，显示"正在将此消息并入当前任务…"。
2. steer 确认后，旧卡片冻结为中性灰色的**已转到更新的消息**状态，保留已经可见的部分回答。
3. 后续进度与最终回答只渲染在最新卡片中——一个回合只有一张 Done 卡片。连续多次 steer 依次交接，只有最新卡片保持活跃。

---

## 反馈通道（`/feedback`）

遇到问题——回合失败、配置里有当前版本不支持的配置项、或你希望存在的能力还没有——
可以在聊天里直接反馈给项目作者。无需 GitHub 账号：daemon 通过作者侧中继提交，
结果只显示提交成功或提交失败，不回显 Issue 链接。

```text
/feedback <描述>   # 立即提交有界、脱敏的结构化反馈
```

这条明确命令本身就是提交授权：Draft 会在内部加入最近相邻、字段化、有界且脱敏的
用户/Agent 诊断上下文，然后立即发送，不展示预览，也不要求二次确认。飞书卡片动作
同样一次点击直接提交，并只把原卡片更新为【提交成功】或【提交失败】。

daemon 的自动错误和能力缺口提示不会自行上传。卡片平台只显示一个【反馈给作者】
动作；文本平台给出单次提交命令。用户未点击或执行命令时 Relay 请求数始终为零；
点击后提交提示时准备的精确 Draft。回合失败提示按会话节流，不支持的配置键集合跨
重启只提醒一次。凭据、会话/用户 ID、邮箱和文件路径会在 Draft 生成前完成脱敏与
限长。关闭通道可设置 `[feedback] enabled = false`。

Agent 也可以使用同一流程，无需伪造聊天消息，也不依赖飞书
`send_as_user`：

```text
cc-connect-next feedback preview --description "描述问题"
cc-connect-next feedback submit --approval-token "<preview 返回的 token>"
```

两个命令都输出 JSON。preview 返回 `status=approval_required`、完整 Draft、过期时间
和 opaque token，且 Relay 请求数为零。submit 必须来自持有 HMAC 凭证的活动 Agent
回合，token 只能由发起用户在同一会话内使用；成功回执包含 `status`、
`reference_url` 和 `deduplicated`。CLI 不接受调用者指定 project、session、user、
platform 或 endpoint。若用户尚未明确要求提交，Agent 必须先展示预览并等待；同一
用户/会话的后续回合可在十分钟有效期内消费 token。缺失、过期、重放、跨用户/
会话或 schema 不匹配都会在 Relay I/O 前失败关闭。

---

## 权限模式

所有 Agent 支持运行时切换权限模式，通过 `/mode` 命令。

### Claude Code 模式

| 模式 | 配置值 | 行为 |
|------|--------|------|
| 默认 | `default` | 每次工具调用需确认 |
| 接受编辑 | `acceptEdits` / `edit` | 文件编辑自动通过 |
| 自动模式 | `auto` | 由 Claude 自动判断何时需要确认 |
| 计划模式 | `plan` | 只规划不执行 |
| YOLO | `bypassPermissions` / `yolo` | 全部自动通过 |

### Codex 模式

| 模式 | 配置值 | 行为 |
|------|--------|------|
| 建议 | `suggest` | 仅受信命令自动执行 |
| 自动编辑 | `auto-edit` | 模型自行决定 |
| 全自动 | `full-auto` | 自动通过 + 沙箱保护 |
| YOLO | `yolo` | 跳过所有审批 |

### Cursor Agent 模式

| 模式 | 配置值 | 行为 |
|------|--------|------|
| 默认 | `default` | 工具调用前询问 |
| 强制执行 | `force` / `yolo` | 自动批准所有 |
| 规划模式 | `plan` | 只读分析 |
| 问答模式 | `ask` | 问答风格，只读 |

### Gemini CLI 模式

| 模式 | 配置值 | 行为 |
|------|--------|------|
| 默认 | `default` | 每次需确认 |
| 自动编辑 | `auto_edit` / `edit` | 编辑自动通过 |
| 全自动 | `yolo` | 自动批准所有 |
| 规划模式 | `plan` | 只读规划 |

### Qoder CLI / OpenCode / iFlow CLI

| 模式 | 配置值 | 行为 |
|------|--------|------|
| 默认 | `default` | 标准权限 |
| YOLO | `yolo` | 跳过所有检查 |

### 配置示例

```toml
[projects.agent.options]
mode = "default"
# allowed_tools = ["Read", "Grep", "Glob"]
```

运行时切换：
```
/mode          # 查看当前和可用模式
/mode yolo     # 切换到 YOLO 模式
/mode default  # 切回默认
```

cc-connect-next 自身的高风险聊天命令另受 `projects.admin_from` 保护：`/shell`、`/show`、`/dir`、`/diff`、`/web`、`/upgrade`、`/restart` 始终需要管理员；`/commands addexec`、`/cron addexec`、`/timer addexec` 仅在注册 Shell 执行时需要管理员。统一 Manifest 会按当前项目/会话显示这些权限和可用性原因。

---

## 单回合回答档位（Codex）

可以为 Codex 配置 `fast` 和 `quality` 两个可选档位。档位在一个回合内生效，并入该回合的普通消息沿用同一档位。下一个独立回合重新解析设置。

```toml
[projects.agent.options]
model = "your-balanced-model"
reasoning_effort = "medium"
service_tier = "default"

[projects.agent.answer_profiles.fast]
model = "your-fast-model"
reasoning_effort = "low"
service_tier = "fast"

[projects.agent.answer_profiles.quality]
model = "your-quality-model"
reasoning_effort = "max"
service_tier = "default"
```

档位中的空字段会继承 `[projects.agent.options]` 的普通默认值。配置表至少需要覆盖一个字段。

```text
/fast 快速检查这个问题
/quality 深入分析这个问题
用快速模式完成这个检查
用高质量模式来完成这个设计
```

- 普通消息始终使用默认配置；不提供 `/balanced` 或“默认模式”入口。
- 只识别消息开头的明确表达；否定、比较或正文中提及模式不会触发。
- 显式档位消息在 Agent 忙时会排队为下一回合，不会 steer 进当前回合。
- 当前只有 Codex 的 `app_server` 和 `exec` 后端支持；未配置或不支持时会明确报错，不会静默降级。

---

## API Provider 管理

运行时切换 API Provider，无需重启。

### 配置 Provider

```toml
[projects.agent.options]
work_dir = "/path/to/project"
provider = "anthropic"

[[projects.agent.providers]]
name = "anthropic"
api_key = "sk-ant-xxx"

[[projects.agent.providers]]
name = "relay"
api_key = "sk-xxx"
base_url = "https://api.relay-service.com"
model = "claude-sonnet-4-20250514"

[[projects.agent.providers.models]]
model = "claude-sonnet-4-20250514"
alias = "sonnet"

[[projects.agent.providers.models]]
model = "claude-opus-4-20250514"
alias = "opus"

[[projects.agent.providers.models]]
model = "claude-haiku-3-5-20241022"
alias = "haiku"

# MiniMax — 兼容 OpenAI 接口的 Agent provider，1M 超长上下文
[[projects.agent.providers]]
name = "minimax"
api_key = "your-minimax-api-key"
# 中国区账号可使用 https://api.minimaxi.com/v1
base_url = "https://api.minimax.io/v1"
model = "MiniMax-M2.7"

# Bedrock、Vertex 等
[[projects.agent.providers]]
name = "bedrock"
env = { CLAUDE_CODE_USE_BEDROCK = "1", AWS_PROFILE = "bedrock" }
```

### CLI 命令

```bash
cc-connect-next provider add --project my-backend --name relay --api-key sk-xxx --base-url https://api.relay.com
cc-connect-next provider list --project my-backend
cc-connect-next provider remove --project my-backend --name relay
cc-connect-next provider import --project my-backend  # 从 cc-switch 导入
```

### 聊天命令

```
/provider                   查看当前 Provider
/provider list              列出所有
/provider add <名称> <key> [url] [model]
/provider remove <名称>
/provider switch <名称>
/provider <名称>            切换快捷方式
```

### 环境变量映射

| Agent | api_key → | base_url → |
|-------|-----------|------------|
| Claude Code | `ANTHROPIC_API_KEY` | `ANTHROPIC_BASE_URL` |
| Codex | `OPENAI_API_KEY` | `OPENAI_BASE_URL` |
| Gemini CLI | `GEMINI_API_KEY` | 使用 `env` 字段 |
| OpenCode | `ANTHROPIC_API_KEY` | 使用 `env` 字段 |
| iFlow CLI | `IFLOW_API_KEY` | `IFLOW_BASE_URL` |

---

## 模型选择

通过 `[[providers.models]]` 为每个 Provider 预配置可选模型列表。每个条目包含 `model`（模型标识符）和可选的 `alias`（别名，显示在 `/model` 中）。

对于 Codex，当前 Provider 的非空模型列表优先于自动发现，保留配置顺序、别名和自定义模型 ID。未显式配置列表时，才依次回退到 Codex 目录、Provider API 和缓存。本地目录与缓存的读取遵循 Agent 会话相同的 `codex_home` 和环境变量优先级，避免独立的桌面 Codex 配置覆盖机器人的模型菜单。

### 配置模型

```toml
[[projects.agent.providers]]
name = "openai"
api_key = "sk-xxx"

[[projects.agent.providers.models]]
model = "gpt-5.3-codex"
alias = "codex"

[[projects.agent.providers.models]]
model = "gpt-5.4"
alias = "gpt"

[[projects.agent.providers.models]]
model = "gpt-5.3-codex-spark"
alias = "spark"
```

### 聊天命令

```
/model                              查看本聊天实际使用的模型及是否跟随默认
/model <name|alias|number>           按当前列表中的名称、别名或序号固定本聊天模型
/model reset                        恢复跟随默认模型，保留本聊天推理强度
/model default                      查看当前机器人/项目的全局默认模型
/model default <name|alias|number>   修改该全局默认模型（仅管理员）
```

配置了 `models` 时，`/model` 直接显示该列表，不发起 API 请求。未配置时，自动从 Provider API 获取或使用内置备选列表。

### 默认模型与本聊天固定模型

`/model` 打开本聊天卡片，一行显示实际模型和**本聊天固定**或**跟随默认**。唯一的选择框包含可用模型与**跟随默认**，二级按钮**全局默认**打开 `/model default`；默认值卡片单独提供一个选择框，用于当前机器人/项目的全局默认。命令和卡片选择均返回对应卡片及结果提示，不支持卡片的平台接收其文本渲染。

成员可查看两个范围，并设置或重置本聊天模型；只有 `/model default <name|alias|number>` 修改全局默认需要管理员权限。即使在多工作区模式下，全局命令也操作当前机器人/项目的 Agent 默认值，不改变其他机器人或已固定的聊天模型。未绑定模型的聊天跟随该全局默认，本聊天卡片会显示该模型；不再有独立的工作区默认模型层。既有角色和禁用命令策略继续生效。

飞书/Lark 提供已验证的私聊和群聊身份。本聊天模型列表也会包含当前 Provider 显式配置的模型，避免原生模型目录遗漏自定义模型。

`/model <name|alias|number>` 要求已验证的私聊或群聊身份，以及配置的当前后端支持逐回合指定模型（目前为 Codex `exec` 和 `app_server`）。它沿用当前后端和 Provider，不切换 Provider；只能选择当前 `/model` 列表中的模型。未验证的聊天不能建立绑定；若尚未识别本聊天，请先在此发送 `/model`。已核验并绑定私聊用户的卡片回调也可建立私聊身份，无需先发送新的文字消息。具备 `ModelSwitcher` 的后端即使不支持聊天固定，仍可使用 `/model default`。只要身份已验证且存储可用，即使后端不再支持逐回合模型，`/model reset` 仍可清除已有绑定。

绑定在各机器人/项目内隔离：

- **群聊：**使用 `platform:groupID` key，覆盖**本群全部成员和全部新旧话题**。
- **私聊：**使用 `platform:dm:userID` key，其中用户 ID 来自已验证的私聊用户。每位用户的选择与其他用户、群聊、平台和机器人/项目隔离，共用工作区目录也不会共享绑定。

绑定不按话题、会话或工作区目录划分，跨 `/reset`、`/new` 及服务重启保留。`/model reset` 只解除模型绑定并恢复跟随默认模型，本聊天推理强度保持原设置。

`config.toml` 中对应 `[[projects]]` 下的 `[[projects.chat_models]]` 是绑定的唯一配置来源。`/model <name>` 写回的就是可以手工编辑的条目，`/model reset` 只清除模型，保留推理强度；模型和强度都不再固定时才删除条目。`/reasoning chat <level>` 写回同一条目的 `reasoning_effort`。保存失败时保留原运行设置并明确报错；其他机器人/项目、注释及无关设置保持不变。

例如，在一个已配置 `feishu` 平台及名为 `relay` 的 Provider 的 Codex 项目中加入：

```toml
[[projects.chat_models]]
platform = "feishu"
chat_id = "oc_example_group"
agent = "codex"
provider = "relay"
model = "gpt-4.1"
reasoning_effort = "high"

[[projects.chat_models]]
platform = "feishu"
user_id = "ou_example_user"
agent = "codex"
provider = "relay"
model = "o4-mini"
reasoning_effort = "low"
```

`model` 和 `reasoning_effort` 至少指定一项，可单独固定模型或强度；每个字段省略或为空时跟随默认。强度从当前 Agent 的 `/reasoning` 列表选择。

`chat_id`（群/频道 ID）与 `user_id`（私聊用户 ID）必须且只能填写一个。同项目、平台、聊天的重复绑定会被拒绝。`provider` 使用本项目已配置的 Provider 名称，不带 Agent 前缀；省略或留空表示原生 Provider，**不表示继承当前激活的 Provider**。`agent` 可省略，默认使用项目 Agent 类型；聊天命令会明确保存当前类型，防止更换适配器后静默沿用旧绑定。模型和强度共用本条目的 Agent/Provider 身份；保留的另一项属于不同 Provider 时，先重置另一项再重新选择。绑定会核对 Provider 身份，不会切换 Provider。

手工修改或删除条目后，在对应机器人或项目中执行 `/config reload`。删除字段会让该字段恢复默认，删除整个条目会让两项都恢复默认。结果会显示已加载的聊天条目数量。运行中的回合沿用原设置，后续独立回合启动时使用新设置，包括从队列启动的回合。配置无效时会报错，并保留原绑定表。

平台或 Provider 被移除后，绑定仍保留原身份。未启用平台的条目保持休眠；预期 Provider 缺失或与当前值不同，仅对应聊天明确报错，不会自动切换 Provider 或回退默认模型，也不会阻止其他项目启动。

启动时将 `projects/<project>.state.json` 中已有的 `group_model_bindings`（beta.9）、`chat_model_bindings`（beta.10）和 `group_reasoning_bindings` 导入 TOML。同一聊天已有 TOML 条目时保留其模型；未指定 `reasoning_effort` 时导入旧强度，显式空值则保留默认继承。迁移后的模型和强度必须使用同一 Agent/Provider，否则报错并保留原数据。只有 TOML 保存成功后才清理三个旧绑定字段，目录及其他状态继续保留。迁移失败会停止启动并保留可恢复数据，修正后可重试。旧会话中已验证的 `group_model_key` 也会按 `chat_key` 读取。工作区默认模型不会转换为聊天绑定，因为工作区本身不能确定具体聊天。

每个独立回合启动时解析聊天模型。普通消息并入正在运行的回合时沿用原模型，包括修改或重置聊天模型后的追加消息。`/fast`、其他回答档位或任务显式指定的单次模型在该回合优先。后续独立的普通回合恢复使用聊天选择。未显式指定模型的回答档位仍继承聊天模型。模型和推理强度分别解析，覆盖其中一个字段会保留另一字段的聊天设置。

已固定模型的聊天遇到逐回合能力不支持、当前后端/Provider 与绑定不符、模型应用或执行失败时，会明确报错，不能静默回退到默认模型。更换后端/Provider 后，请执行 `/model <name>` 显式重新选择可用模型，或执行 `/model reset`。

如果已有对话仍连接着另一个 Provider，也会拒绝发送。请在该对话通过 `/provider switch <name>` 重新连接，或使用 `/new`，然后重试；Rich Card 失败时会保留这些恢复提示。

### 本聊天推理强度

```
/reasoning chat           查看本聊天 effort
/reasoning chat high      固定本聊天强度，独立于模型
/reasoning chat reset     恢复跟随默认强度，保留聊天模型
/effort chat high         /reasoning chat high 的别名
```

可选等级取自当前 Agent 的 `/reasoning` 列表。聊天 effort 需要已验证的私聊或群聊身份及逐回合强度能力（目前 Codex `exec` 和 `app_server` 支持）。隔离规则与聊天模型相同，按项目、平台和聊天绑定：群内覆盖全部成员及话题，私聊在各机器人/项目内按已验证用户隔离。绑定跨 `/new`、`/reset` 和重启保留。模型和强度统一保存在 `config.toml` 的 `[[projects.chat_models]]`，但独立设置和重置。手工修改 `reasoning_effort` 后执行 `/config reload`；不再向项目 JSON 状态写回聊天强度。

在对应的 `[[projects]]` 下设置 `chat_models_enabled = false` 并执行 `/config reload`，可暂停该项目的聊天模型和推理强度绑定，后续回合跟随项目默认设置。改回 `true` 或删除开关并重新加载后，已保存的绑定恢复生效。默认值为 `true`。

`/effort` 是 `/reasoning` 的别名。旧的 `group` 子命令仍作为 `chat` 的兼容别名，因此 `/reasoning group [<level>|reset]` 和 `/effort group [<level>|reset]` 在已验证的私聊和群聊中都可使用。

任务或回答档位显式指定的推理强度在该回合优先。仅指定模型的档位仍继承聊天推理强度，仅指定推理强度的档位仍继承聊天模型。运行中的回合和并入该回合的普通消息沿用原强度，排队的独立回合启动时读取最新设置。不支持的强度、后端或 Provider 或会话不匹配，以及保存失败均会报错。请执行 `/reasoning chat <level>` 重新选择，或执行 `/reasoning chat reset`。对话的 Provider 连接过期时，重新连接或使用 `/new`。

直接使用 `/reasoning <等级>` 保留原行为：更改项目/工作区 Agent 默认强度并重置当前对话，已固定强度的聊天保持原选择。需要保留历史且不改变其他聊天默认值时，应使用 `chat`。

---

## 工作目录切换（`/dir`、`/cd`）

可直接在聊天中切换 Agent 下一次会话的工作目录。

### 聊天命令

```
/dir                    查看当前工作目录和最近历史
/dir <路径>             切换到指定路径（相对或绝对）
/dir <序号>             按历史序号切换目录
/dir -                  返回上一个目录
/dir help               查看命令用法
/cd <路径>              `/dir <路径>` 的兼容别名
```

### 行为说明

- `/dir` 属于特权命令，使用前需要在 `config.toml` 的 `[[projects]]` 下设置 `admin_from`。
- 不要把 `admin_from` 写到 `[projects.platforms.options]` 里，否则会被忽略。
- 可先发送 `/whoami` 或 `/status` 获取当前 `User ID`，再把这个 ID 填到 `admin_from`。
- 如果是个人单人使用，也可以设置 `admin_from = "*"`，但这会让所有已允许用户都拥有特权命令权限。
- 修改 `config.toml` 后，需要重启 `cc-connect-next`。
- 目录切换会作用于当前项目的下一次会话。
- 相对路径基于当前 Agent 工作目录解析。
- 目录历史按项目隔离，可通过序号快速切换。
- `/cd` 为兼容保留，建议优先使用 `/dir`。

配置示例：

```toml
[[projects]]
name = "my-project"
admin_from = "ou_xxx"
```

示例：

```text
/dir ../another-repo
/dir 2
/dir -
```

---

## 本地引用展示配置（`[projects.references]`）

可选启用对 Agent 输出中的本地文件 / 目录 / 代码位置引用进行标准化与重渲染，提升在 IM 平台中的可读性。

这是一个 **opt-in** 功能：

- 未配置 `[projects.references]` 时，现有行为保持不变
- 只有命中 `normalize_agents` 和 `render_platforms` 时，才会启用

### 推荐配置

```toml
[projects.references]
normalize_agents = ["all"]
render_platforms = ["all"]
display_path = "relative"
marker_style = "emoji"
enclosure_style = "code"
```

### 字段说明

- `normalize_agents`
  - 控制哪些 Agent 输出参与这套引用处理
  - 当前初始支持：`codex`、`claudecode`、`all`

- `render_platforms`
  - 控制在哪些平台发送前应用展示重写
  - 当前初始支持：`feishu`、`weixin`、`all`

- `display_path`
  - 控制路径主体的显示层级
  - 可选值：`absolute`、`relative`、`basename`、`dirname_basename`、`smart`

- `marker_style`
  - 控制前缀标记样式
  - 可选值：`none`、`ascii`、`emoji`

- `enclosure_style`
  - 控制路径主体的包裹样式
  - 可选值：`none`、`bracket`、`angle`、`fullwidth`、`code`

### 支持的引用输入

当前初始支持识别这些常见形式：

- 绝对路径
- 相对路径
- 文件 / 目录引用
- `path:line`
- `path:line:col`
- `path:start-end`
- `path#L42`
- Markdown 本地文件链接
- Claude 风格的反引号绝对路径引用

### 行为说明

- 只处理 Agent 输出：
  - thinking
  - final response
  - stream preview
  - progress / card 中的 Agent 文本

- 不处理：
  - 系统消息
  - `/workspace`、`/dir`、`/status` 等命令回复
  - raw tool result

- 网页链接会保持原样，不会被本地引用重写逻辑污染

### 推荐默认值说明

当前最推荐的组合是：

- `display_path = "relative"`
- `marker_style = "emoji"`
- `enclosure_style = "code"`

这样通常会得到类似：

- `📄 ui/recovery_contact_form.tsx:11`
- `📁 docs/spec.v1/`

如果不希望使用 emoji，更推荐：

- `display_path = "dirname_basename"`
- `marker_style = "ascii"`
- `enclosure_style = "code"`

---

## 引用查看（`/show`）

可直接基于一个文件 / 目录 / 代码位置引用查看内容，而不必手写 `/shell sed ...`。

### 聊天命令

```text
/show <路径>                  查看文件前 80 行
/show <路径:行号>             查看该行附近上下文
/show <路径:起止行>           查看指定 range
/show <目录路径/>             查看一级目录列表
```

支持的输入形式包括：

- 绝对路径
- 相对路径（相对当前 Agent 工作目录）
- `path:line`
- `path:line:col`
- `path:start-end`
- `path#L42`
- Markdown 本地文件链接，如：
  - `[file.ts](/abs/path/file.ts#L42)`

### 行为说明

- 文件，无位置：
  - 默认显示文件前 80 行
- `path:line` / `path#L42`：
  - 默认显示该位置附近上下文
- `path:start-end`：
  - 默认显示该 range
- 目录：
  - 默认显示一级目录内容

说明：

- `/show` 只解析“纯引用文本”，不解析前端展示层包装后的 `📄 ...` / `[FILE] ...` 这类样式
- `/show` 属于本地文件系统查看命令，与 `/shell`、`/dir` 类似，默认受 `admin_from` 权限控制
- 执行 Shell 命令支持 `!` 快捷前缀：`!ls -la` 等同于 `/shell ls -la`，`! --timeout 300 npm install` 可指定超时时间

示例：

```text
/show ui/recovery_contact_form.tsx
/show svc/recovery_session_reconciler.go:12
/show svc/recovery_session_reconciler_test.go:8-17
/show docs/spec.v1/
```

---

## 飞书配置 CLI

可以直接通过 CLI 完成飞书/Lark 机器人创建或关联，并自动写回 `config.toml`：

```bash
# 推荐：统一入口
cc-connect-next feishu setup --project my-project
cc-connect-next feishu setup --project my-project --app cli_xxx:sec_xxx

# 强制模式（一般不需要）
cc-connect-next feishu new --project my-project
cc-connect-next feishu bind --project my-project --app cli_xxx:sec_xxx
```

区别说明：
- `setup`：统一入口。没传凭证时等价 `new`，传了 `--app` 时等价 `bind`。
- `new`：强制二维码新建，不接受 `--app`。
- `bind`：强制关联已有机器人，必须提供凭证。

行为说明（通用）：
- `setup` 默认走二维码新建；传入 `--app` 时自动切换到关联已有机器人。
- `--project` 不存在会自动创建。
- 项目存在但没有 `feishu/lark` 平台时会自动补一个平台配置。
- 命令会回填凭证（`app_id` / `app_secret`）；扫码新建场景下飞书通常会预配权限和事件订阅。
- 建议在飞书开放平台再核验一次发布状态与可用范围。
- 运行时平台配置还支持可选 `domain` 覆盖 Feishu/Lark API 域名；这不会改变 `setup/new/bind` 的引导地址。

---

## 微信个人号配置 CLI

个人微信走 **ilink 机器人网关**（HTTP 长轮询，与 OpenClaw `openclaw-weixin` 同类）。可直接用 CLI 扫码登录或绑定已有 Token，并写回 `config.toml`。

**完整图文流程与配置项说明见：[docs/weixin.md](./weixin.md)。**

```bash
# 推荐：终端展示二维码 + URL，微信扫码确认后自动写配置
cc-connect-next weixin setup --project my-project

# 已有 Bearer Token（例如从 OpenClaw 导出）
cc-connect-next weixin bind --project my-project --token '<token>'
cc-connect-next weixin setup --project my-project --token '<token>'

# 强制只走扫码（不接受 --token）
cc-connect-next weixin new --project my-project
```

区别说明：

- `setup`：未传 `--token` 时走扫码；传了 `--token` 时等同绑定并可选校验。
- `new`：强制扫码。
- `bind`：强制绑定，必须 `--token`。

行为说明：

- `--project` 不存在时会自动创建项目；项目里没有 `weixin` 平台时会自动追加一块 `[[projects.platforms]]`。
- 扫码成功后会写入 `token`，以及网关返回的 `base_url`（若有）、`ilink_bot_id` → `account_id` 等。
- 默认 `--set-allow-from-empty=true`：若 `allow_from` 为空，会用扫码用户的 ilink ID 预填，便于收紧权限。
- 绑定时默认调用 `getUpdates` 校验 Token；可用 `--skip-verify` 跳过。
- 首次使用后请在微信里 **先发一条消息**，以便缓存 `context_token`，否则可能无法回复。

常用参数：`--api-url`、`--cdn-url`、`--timeout`、`--qr-image`、`--route-tag`、`--bot-type`、`--debug`（详见 `cc-connect-next weixin help` 或 [weixin.md](./weixin.md)）。

---

## Claude Code Router 集成

[Claude Code Router](https://github.com/musistudio/claude-code-router) 可将请求路由到不同模型提供商。

### 安装配置

1. 安装：`npm install -g @musistudio/claude-code-router`

2. 配置 `~/.claude-code-router/config.json`：
```json
{
  "APIKEY": "your-secret-key",
  "Providers": [
    {
      "name": "deepseek",
      "api_base_url": "https://api.deepseek.com/chat/completions",
      "api_key": "sk-xxx",
      "models": ["deepseek-chat", "deepseek-reasoner"],
      "transformer": { "use": ["deepseek"] }
    }
  ],
  "Router": {
    "default": "deepseek,deepseek-chat",
    "think": "deepseek,deepseek-reasoner"
  }
}
```

3. 启动：`ccr start`

4. 配置 cc-connect-next：
```toml
[projects.agent.options]
router_url = "http://127.0.0.1:3456"
router_api_key = "your-secret-key"
```

---

## Claude Code PermissionRequest Hooks

如果你在 Claude Code 的 `settings.json` 中配置了 [PermissionRequest hooks](https://docs.anthropic.com/en/docs/claude-code/hooks)，cc-connect-next 会读取并执行它们——匹配的 hook 可以在请求到达消息平台之前自动批准或拒绝。

### 为什么 hook 会被执行两次

cc-connect-next 使用 `--permission-prompt-tool stdio` 模式启动 Claude Code，这意味着 Claude Code 自身执行 hook 的输出会被丢弃（stdout 被协议占用）。为了让你的 hook 真正生效，cc-connect-next 会从 `settings.json` 中读取 hook 定义，然后**独立重新执行一次**。

也就是说，每次权限请求你的 hook 命令会被执行**两次**：

1. Claude Code 执行一次（结果丢弃）
2. cc-connect-next 执行一次（结果生效）

### LLM 类 hook 如何避免重复消耗

如果你的 hook 是规则类的（例如"拒绝 `rm -rf`"），执行两次无所谓。但如果你的 hook 调用了 LLM（如 [ccgate](https://github.com/tak848/ccgate)），第一次执行就是在白白浪费 token。在 hook 开头加上这个判断：

```bash
#!/bin/bash
if [ -n "$CC_CONNECT_PERMISSION_HOOK_SKIP" ]; then
  exit 0  # cc-connect-next 会在不含此变量的环境下重新执行我们
fi
# ... 你的 hook 逻辑 ...
```

cc-connect-next 启动 Claude Code 子进程时会在环境中设置 `CC_CONNECT_PERMISSION_HOOK_SKIP=1`。当你的 hook 检测到这个变量时，说明它运行在 Claude Code 内部（结果会被丢弃）——跳过昂贵的逻辑即可。cc-connect-next 在自己执行 hook 时会剥离这个变量，所以第二次执行会正常运行。

---

## 语音消息（语音转文字）

发送语音消息，自动转文字。

**支持平台：** 飞书、企业微信、Telegram、LINE、Discord、Slack

**前置条件：** OpenAI/Groq API Key，`ffmpeg`

### 配置

```toml
[speech]
enabled = true
provider = "openai"    # 或 "groq"
language = ""          # "zh"、"en" 或留空自动检测

[speech.openai]
api_key = "sk-xxx"

# [speech.groq]
# api_key = "gsk_xxx"
# model = "whisper-large-v3-turbo"
```

### 安装 ffmpeg

```bash
# Ubuntu/Debian
sudo apt install ffmpeg

# macOS
brew install ffmpeg
```

---

## 语音回复（文字转语音）

将 AI 回复合成语音发送。

**支持平台：** 实现音频发送的平台，例如飞书/Lark、钉钉、Telegram、Max、微信。

### 配置

```toml
[tts]
enabled = true
provider = "minimax"     # qwen | openai | minimax | mimo | espeak | pico | edge
voice_id = "Chinese (Mandarin)_Crisp_Girl"
speed = 0.98             # 有效范围取决于 provider；MiniMax 通常支持 0.5-2.0
tts_mode = "voice_only"  # "voice_only" | "always"
max_text_len = 0

[tts.minimax]
api_key = ""             # 可留空，自动回退读取 data_dir/config/minimax.json
base_url = ""            # 可留空，默认 https://api.minimaxi.com
model = "speech-2.8-hd"

[tts.agents.assistant]
voice_id = "Chinese (Mandarin)_Crisp_Girl"
speed = 0.98

[tts.agents.reviewer]
voice_id = "Chinese (Mandarin)_Gentle_Senior"
speed = 0.96
```

### TTS 模式

| 模式 | 行为 |
|------|------|
| `voice_only` | 仅当用户发语音时才语音回复 |
| `always` | 始终语音回复 |

切换：`/tts always` 或 `/tts voice_only`

---

## 图片、文件与语音回传

当 Agent 在本地生成了图片、PDF、日志包、报表等文件，需要把结果直接发回当前聊天时，可以使用 `cc-connect-next send` 的附件模式。用户明确要求“发语音”时，Agent 也可以用同一个 CLI 走 TTS 合成并发送语音。

**当前支持平台：**
- 飞书
- Telegram

### 什么时候需要先执行 setup

如果当前 Agent 不是“原生 system prompt 注入”类型，升级到包含该功能的版本后，建议先在聊天里执行一次：

```text
/bind setup
```

或者：

```text
/cron setup
```

这两个命令写入的是同一份 cc-connect-next 指令。执行任意一个即可。这样 Agent 才会知道：
- 普通文本回复直接正常输出
- 生成附件后用 `cc-connect-next send --image/--file` 回传
- 用户要求语音时用 `cc-connect-next send --tts` 回传

如果你以前已经执行过 setup，也建议升级后重新执行一次，以刷新到最新指令。

### 配置开关

如果你想禁用 agent 主动回传附件，可以在 `config.toml` 里加入：

```toml
attachment_send = "off"
```

默认值是 `on`。这个开关与 agent 的 `/mode` 独立，只影响 `cc-connect-next send --image/--file` 这条图片/文件回传路径。TTS 语音回传走 `[tts]` provider 配置，由 TTS 是否可用决定。

### CLI 用法

```bash
cc-connect-next send --image /absolute/path/to/chart.png
cc-connect-next send --file /absolute/path/to/report.pdf
cc-connect-next send --file /absolute/path/to/report.pdf --image /absolute/path/to/chart.png
cc-connect-next send --tts "你好"
```

说明：
- `--image` 用于图片附件。
- `--file` 用于任意文件附件。
- `--tts` 会合成文本并通过当前 TTS provider 发送语音。
- `--message` 可选，用于先发一段说明文字，再发附件。
- `--image` 和 `--file` 都可以重复多次。
- 建议使用绝对路径，避免 Agent 当前工作目录变化导致找不到文件。
- 如果设置了 `attachment_send = "off"`，图片/文件回传会被拒绝，但普通文本回复仍然正常。
- 每个附件默认上限 **50 MiB**。可在 config.toml 用 `max_attachment_size_mb`（单位 MiB）调整，或用环境变量 `CC_MAX_ATTACHMENT_SIZE_MB` 覆盖该值（同样单位 MiB，设置后优先级更高），例如 `CC_MAX_ATTACHMENT_SIZE_MB=100 cc-connect-next send --file big.bin`。

### 典型场景

1. Agent 生成了截图或图表，需要直接发给用户。
2. Agent 生成了 PDF、Markdown 导出、日志包或补丁文件，需要作为附件交付。
3. Agent 想告诉用户“结果已生成”，同时附上一个或多个文件。
4. 用户自然说“发句 xx 的语音”，不想手输 slash 命令。

### 注意事项

- 这个命令是给“附件和语音回传”用的，不要拿它代替普通文本回复。
- 只能发送本机上 Agent 可访问到的文件。
- 必须存在活跃会话；如果当前项目没有活动聊天上下文，命令会失败。
- 目标平台在投递时还会校验自己的文件大小/类型上限；实际生效的是它与 `max_attachment_size_mb` 中**更小**的那个（通过了 cc-connect-next 的文件仍可能在投递时被平台拒绝）。

---

## 定时任务 (Cron)

Shell 任务失败时，`last_error` 和调度日志会保留退出码及脱敏后的输出尾部（最多 2,048 个 Unicode 字符），静默任务也一样。取消与超时会分别记录。这不会自动重试 Shell 命令或改变现有会话忙时策略；静默任务仍不发送聊天消息。

输出包含凭据命令行参数时，诊断会整体省略该输出，避免 Shell 跟踪中多行或拼接的秘密值残留；退出码或取消原因仍会保留。

创建自动执行的定时任务。

### 聊天命令

```
/cron                                          列出所有任务
/cron add <分> <时> <日> <月> <周> <任务描述>      创建任务
/cron del <id>                                 删除任务
/cron enable <id>                              启用
/cron disable <id>                             禁用
```

示例：
```
/cron add 0 6 * * * 帮我收集 GitHub trending 并总结
```

### CLI 命令

```bash
cc-connect-next cron add --cron "0 6 * * *" --prompt "总结 GitHub trending" --desc "每日趋势"
cc-connect-next cron list
cc-connect-next cron edit <job-id> <field> <value>   # 可改 cron_expr / prompt / model / enabled / mute / timeout_mins 等
cc-connect-next cron exec <job-id>
cc-connect-next cron del <job-id>
```

可选：`--session-mode new-per-run` 每次触发使用新的 agent 会话（默认 `reuse` 与旧行为一致）。`--timeout-mins N` 设置单次调度最长等待分钟数（`0` 表示不限制；省略为 30 分钟）。

Prompt 任务可选 `--model <模型 ID>`，为该任务指定模型：

```bash
cc-connect-next cron add --cron "0 6 * * *" --prompt "总结 GitHub trending" --model "model-id"
cc-connect-next cron edit <job-id> model "model-id"
cc-connect-next cron edit <job-id> model ""  # 恢复继承
```

当前支持 Codex 的 `exec` 和 `app_server` 后端。不填写时保留原来的项目/Agent 模型继承行为；显式模型仅作用于该任务的回合，正常聊天和其他任务的默认模型不变。不会切换 Provider 或修改 Project/Agent 默认设置。`--exec` 与非空 `--model` 互斥；不支持逐回合模型选择的 Agent 会明确拒绝设置和执行，不会静默忽略。模型 ID 必须可由当前 Provider 使用，具体有效性由 Agent/Provider 执行时校验。Web 定时任务编辑器支持同一字段，并在列表显示指定模型或继承状态；清空字段恢复继承。

Prompt 任务也可通过 `--reasoning-effort <value>` 指定推理强度，无需同时设置 `--model`：

```bash
cc-connect-next cron add --cron "0 6 * * *" --prompt "总结 GitHub trending" --reasoning-effort "<supported-value>"
cc-connect-next cron edit <job-id> reasoning_effort "<supported-value>"
cc-connect-next cron edit <job-id> reasoning_effort ""  # 恢复继承
cc-connect-next cron info <job-id> reasoning_effort
```

将 `<supported-value>` 替换为当前 Agent 支持的强度。有效值与 Agent 支持由服务端校验，通用 CLI 不维护特定 Agent 的取值列表。非空推理强度仅适用于 Prompt 任务，与 `--exec` 互斥。省略或清空时继承项目/Agent 默认值，不修改默认设置或其他任务。`cron list` 和单字段查询 `cron info <job-id> reasoning_effort` 显示指定强度或 `inherit project default`，旧任务也可正常显示继承。完整 `cron info <job-id>` 仍返回 JSON，可选字符串字段 `reasoning_effort` 为空或缺失表示继承。

Web 定时任务编辑器提供同一 Prompt 专属强度字段。能力元数据提供有效值时显示包含继承选项的下拉框，否则使用由服务端校验的文本输入；列表显示指定强度或继承状态。将 Prompt 任务切换为 Shell 时，模型、推理强度和任务类型在同一次更新中修改；编辑其他字段时保留未变更的旧覆盖值。

Prompt Cron 任务还可独立于模型、推理强度设置 `--service-tier <目录ID>`：

```bash
cc-connect-next cron add --cron "0 6 * * *" --prompt "总结更新" --service-tier priority
cc-connect-next cron edit <job-id> service_tier priority
cc-connect-next cron edit <job-id> service_tier ""  # 恢复继承
```

必须使用有效模型服务等级目录的**后端 ID**，不能直接用显示名：目录中 Fast 可能对应 `priority`，`fast` 并非通用有效 ID。示例要求模型目录支持 `priority`。CLI/API 持久化可选字符串 `service_tier`，省略或清空后在执行时继承当前聊天/项目/Agent 默认值。非空值仅用于 Prompt，与 `--exec` 互斥。执行要求服务等级目录和逐回合选项支持；目录不可用或模型不支持该等级时拒绝，不静默替换。覆盖仅作用于该定时回合（包括排队执行），不修改聊天默认值、其他任务、模型或 Provider。完整 `cron info <job-id>` 返回保存的 JSON 字段。可查询 `cc-connect-next capabilities --search "cron service tier"`；有效 ID 随模型变化，通用 CLI 元数据不硬编码目录。

Prompt Cron 任务可以单独选择会话后端。Codex 支持 `exec` 和 `app_server`，显式设置后每次使用独立会话：

```bash
cc-connect-next cron add --cron "0 6 * * *" --prompt "调查待处理告警" --session-mode new-per-run --backend exec
cc-connect-next cron edit <job-id> session_mode new_per_run
cc-connect-next cron edit <job-id> backend exec
cc-connect-next cron info <job-id> backend
cc-connect-next cron edit <job-id> backend ""  # 恢复继承项目后端
```

可选字段 `backend` 省略或为空时继承项目后端。显式设置要求有效 Cron 会话模式为 `new_per_run`，可以来自任务配置或全局 Cron 默认值。Agent 在登记任务和执行前均校验后端，无效值、缺少该能力的 Agent 以及 Shell 任务会拒绝覆盖。普通聊天继续使用项目后端，定时会话在执行后关闭。`cron list` 和单字段 `cron info` 显示已选后端或继承状态，完整 `cron info` 保持保存的 JSON 结构。通过 Management PATCH 转换为 Shell 时，需要在同一次更新中清空 `backend`。 Web Cron 编辑器提供继承、`exec` 和 `app_server` 选项；指定后端时同步选择每次运行新建会话，切换为 Shell 时在同一次更新中清空后端。

持久 Cron 和一次性 Timer 必须使用可持久主动投递的消息目标。浏览器连接型
Web/Bridge 聊天会话会被明确拒绝，因为关闭标签页或浏览器后 adapter 即会消失。
在 Web 定时任务编辑器中，请选择飞书、Telegram 或 Discord 等持久平台会话。
已有的不支持任务会保留以供查看，但重新启用或手动触发时会同步返回错误，
不会先显示具有误导性的 `triggered` 状态。

### 自然语言（Claude Code）

> "每天早上6点帮我总结 GitHub trending"

Claude Code 会自动创建定时任务。对依赖记忆文件的其他 Agent，先执行一次 `/cron setup` 或 `/bind setup`，效果相同。

---

## Shell 配置

默认情况下，cc-connect-next 在 Unix 上使用 `sh`，Windows 上使用 `powershell.exe` 来执行所有 shell 命令（`/shell`、cron exec、hooks 和 webhook exec）。你可以配置使用其他 shell。

### 支持的 Shell

| Shell | 配置值 | 参数标志 |
|-------|--------|---------|
| sh（Unix 默认） | `sh` | `-c` |
| bash | `/bin/bash` | `-c` |
| zsh | `/bin/zsh` | `-c` |
| fish | `/bin/fish` | `-c` |
| cmd（Windows） | `cmd` | `/C` |
| PowerShell（Windows 默认） | `powershell.exe` | `-Command` |
| PowerShell Core | `pwsh` | `-Command` |

参数标志会根据 shell 名称自动检测，无需手动配置。

### 全局配置

在 `config.toml` 顶层设置 `shell`，更改所有项目的默认 shell：

```toml
shell = "/bin/zsh"
```

### 项目级覆盖

为特定项目覆盖 shell：

```toml
[[projects]]
name = "my-project"
shell = "/bin/fish"
```

### Shell Profile

使用 `shell_profile` 在每条 shell 命令前添加初始化脚本。适用于加载 shell profile，使自定义函数、别名和环境变量可用：

```toml
shell = "/bin/zsh"
shell_profile = "source ~/.zshrc"
```

shell profile 和用户命令会用换行符拼接后作为一个整体脚本传给 shell，避免引号转义问题。例如 `/shell echo $MY_VAR` 实际执行的是：

```zsh
source ~/.zshrc
echo $MY_VAR
```

`shell_profile` 同样支持项目级覆盖：

```toml
[[projects]]
name = "my-project"
shell = "/bin/fish"
shell_profile = "source ~/.config/fish/config.fish"
```

### 影响范围

Shell 配置适用于 cc-connect-next 中所有命令执行路径：

- **`/shell` 命令** — 聊天中的交互式 shell 命令
- **Cron exec 任务** — `[[cron]]` 中 `exec` 字段的定时任务
- **Hooks** — `[[hooks]]` 中 `type = "command"` 的钩子
- **Webhook exec** — webhook 请求中 `exec` 字段的命令

---

## 多机器人中继

跨平台机器人通信，群聊多机器人协作。

### 群聊绑定

```
/bind              查看绑定
/bind claudecode   添加 claudecode 项目
/bind gemini       添加 gemini 项目
/bind -claudecode  移除 claudecode
```

### 机器人间通信

```bash
cc-connect-next relay send --to gemini "你觉得这个架构怎么样？"
```

---

## 守护进程模式

后台服务运行。

```bash
cc-connect-next daemon install --config ~/.cc-connect-next/config.toml --work-dir /原运行目录的绝对路径
cc-connect-next daemon start
cc-connect-next daemon stop
cc-connect-next daemon restart
cc-connect-next daemon status
cc-connect-next daemon logs [-f]
cc-connect-next daemon uninstall
```

在普通终端中，`daemon restart` 仍会立即使用已安装的服务管理器。若 Agent
在活动聊天回合内调用同一命令，cc-connect-next 会改为登记优雅重启：等待当前回答、
终态卡片、Agent writer 以及已接收的排队消息全部完成后再重启。活动消息用户必须通过
`admin_from` 授权。
运行态会为每个 Agent 回合轮换 nonce，并用 Agent session 私有 secret 签出 HMAC
凭证；客户端只提交派生凭证，不能选择 project、session、user 或 platform。普通终端
即使导出了 `CC_SESSION_KEY` 也不会进入该路径。
若活动回合端点不可用（包括运行中的 daemon 版本过旧），命令会在
不重启的前提下失败，并提示改用聊天 `/restart`；Agent 回合内始终拒绝 `--force`。

### 普通聊天的重启恢复

本地 Codex `app_server` 配合飞书 rich Card 2.0 和持久会话存储时，已接收的普通聊天会保存未完成请求。服务重启、飞书连接恢复后自动接回原 Agent 会话和原回答卡片，无需用户再发“继续”。已完成的原生回合只补交付结果；被进程打断的回合在原历史中继续，并核对未取得回执的外部操作。已完成、主动 `/stop`、`/cancel`、`/new` 或撤回的工作不会自动复活。

恢复依赖原生 `clientUserMessageId` 与完整回合历史，已用 Codex 0.167.0 验证。身份、Provider、工作目录或权限模式不一致，以及原生历史尚不可读取时，会明确失败，不另建会话重做。对尚未开始的持久排队输入保持 FIFO；运行中已接收的直接 steer 保留在原生历史中。Cron、Timer、Heartbeat 和 Shell 命令沿原有流程执行。

未完成输入（包括必要附件）与最小恢复元数据保存在对应 session 文件旁的 `.recovery` 目录，目录权限 `0700`、文件权限 `0600`，完成或取消后清理。恢复元数据不包含平台凭据；排查时仍应把输入文件视为私有聊天数据。持久回答卡片保存消息身份及更新序号，先保存新序号再发更新，避免未知回执后的序号回退。无此能力的 Agent、平台和 legacy 卡片保留原重启行为。

---

## 多工作区模式

一个 bot 服务多个工作区，每个频道一个独立工作目录。

### 配置

```toml
[[projects]]
name = "my-project"
mode = "multi-workspace"
base_dir = "~/workspaces"

[projects.agent]
type = "claudecode"
```

### 命令

```
/workspace                    查看当前绑定
/workspace bind <名称>        绑定本地文件夹
/workspace init <git-url>     克隆仓库并绑定
/workspace unbind             解除绑定
/workspace list               列出所有绑定
```

### 工作原理

- 频道名 `#project-a` → 自动绑定 `base_dir/project-a/`
- 每个频道有独立的会话和 Agent 状态

---

## Web 管理后台（Beta）

> **状态：Beta。** 此功能自 v1.2.2-beta.5 起可用，UI 和 API 在后续版本中可能调整。

内嵌在二进制中的全功能管理界面，支持项目管理、会话管理、定时任务编辑、全局设置、聊天界面、多语言等。

### 快速启用（聊天命令）

最简单的方式，在聊天中发送：

```
/web setup
```

该命令会自动在 `config.toml` 中启用 **Management API** 和 **Bridge**，生成 token，并返回访问地址。首次启用后需要执行 `/restart` 使配置生效。

启用后，打开返回的地址（默认 `http://localhost:9820`），用显示的 token 登录即可。

### 查看状态

```
/web           # 或 /web status — 查看 Web 管理后台的地址和启用状态
```

### 手动配置

在 `config.toml` 中添加：

```toml
[management]
enabled = true
port = 9820                     # 管理后台监听端口
token = "your-secret-token"     # 登录 token；/web setup 会自动生成
cors_origins = ["*"]            # 允许的 CORS 来源；留空则不设置 CORS 头
```

然后重启 cc-connect-next。

### 构建选项

Web 前端资源默认编译进二进制。如果想排除（减小约 1MB）：

```bash
make build-noweb
# 或
go build -tags 'no_web' ./cmd/cc-connect
```

使用 `no_web` 构建时，`/web` 命令会提示 Web 管理后台不可用。

### Management API

API 与 Web UI 共用同一端口。基础 URL：`http://<host>:<port>/api/v1`

所有 API 请求需要 `Authorization: Bearer <token>` 请求头。

主要接口：

| 方法 | 路径 | 说明 |
|------|------|------|
| `GET` | `/api/v1/status` | 系统状态（版本、运行时间、已连接平台） |
| `POST` | `/api/v1/restart` | 重启 cc-connect-next |
| `POST` | `/api/v1/reload` | 重新加载配置 |
| `GET` | `/api/v1/projects` | 项目列表 |
| `GET` | `/api/v1/sessions?project=<name>` | 查询项目的会话列表 |
| `GET` | `/api/v1/cron` | 定时任务列表 |
| `GET` | `/api/v1/settings` | 获取全局设置 |
| `PATCH` | `/api/v1/settings` | 更新全局设置 |

完整 API 参考：[management-api.md](./management-api.md)（[中文版](./management-api.zh-CN.md)）

---

## Bridge — 外部适配器接入（Beta）

> **状态：Beta。** 此功能自 v1.2.2-beta.5 起可用，协议在后续版本中可能调整。

Bridge 提供 WebSocket + REST 服务，让外部适配器（自定义 UI、机器人、脚本等）可以接入 cc-connect-next —— 发送消息、接收 Agent 事件、管理会话。

### 通过聊天启用

`/web setup` 命令会同时启用 Bridge 和管理后台，无需额外操作。

### 手动配置

在 `config.toml` 中添加：

```toml
[bridge]
enabled = true
port = 9810                     # Bridge 监听端口（与管理后台分开）
token = "your-bridge-secret"    # WebSocket 和 REST 的认证 token
path = "/bridge/ws"             # WebSocket 端点路径
cors_origins = ["*"]            # 允许的 CORS 来源；留空则不设置 CORS
```

然后重启 cc-connect-next。

### 认证方式

所有 Bridge 连接需要 token 认证，支持三种方式：

- URL 参数：`?token=<bridge-token>`
- 请求头：`Authorization: Bearer <bridge-token>`
- 请求头：`X-Bridge-Token: <bridge-token>`

### WebSocket 接入

连接地址：

```
ws://<host>:<bridge-port>/bridge/ws?token=<bridge-token>
```

WebSocket 支持双向通信 —— 向 Agent 发送消息，并实时接收 Agent 的文本回复、工具调用、权限请求等事件。

### REST API

与 WebSocket 共用同一端口。

| 方法 | 路径 | 说明 |
|------|------|------|
| `GET` | `/bridge/sessions?session_key=...&project=...` | 查询会话列表 |
| `POST` | `/bridge/sessions` | 创建新会话 |
| `GET` | `/bridge/sessions/{id}?session_key=...&project=...` | 获取会话详情及历史 |
| `DELETE` | `/bridge/sessions/{id}?session_key=...&project=...` | 删除会话 |
| `POST` | `/bridge/sessions/switch` | 切换当前活跃会话 |

完整协议参考：[bridge-protocol.md](./bridge-protocol.md)（[中文版](./bridge-protocol.zh-CN.md)）

### 端口汇总

| 服务 | 默认端口 | 配置块 |
|------|---------|--------|
| 管理后台（Web UI + API） | 9820 | `[management]` |
| Bridge（WebSocket + REST） | 9810 | `[bridge]` |

---

## Agent Capability Manifest

连接中的 Agent 不需要阅读源码或完整文档来猜 cc-connect-next 的能力。每个新会话会收到有界提示，并在回答具体能力问题或调用 cc-connect-next 操作前查询当前版本、项目和会话的统一只读 Manifest：

```bash
cc-connect-next capabilities --search "关键词"
```

Manifest 同时覆盖配置、Agent CLI 工具、聊天命令、自定义命令、Skills，以及活动 Agent/Platform 的运行态接口；每项都说明参数、权限、是否只读、写入/外部副作用、退化行为和可用性原因。查询不会返回当前配置值、凭证、Skill 正文或自定义 Prompt/Exec 正文。

JSON 输出适合 Agent 或其他本机客户端消费：

```bash
cc-connect-next capabilities --search "原生音频" --format json
```

详细契约、安全边界和 API 入口见 [Agent Capability Manifest](agent-capability-manifest.zh-CN.md)。

---

## 配置参考

按用户意图组织的能力概览、每个配置项的作用、默认值、允许值、作用域和
生效方式，见 [配置能力参考](configuration.zh-CN.md)。统一 Manifest 中的 configuration 区段复用同一份契约；只查询配置时也可以直接调用
`cc-connect-next config capabilities --search "关键词"`。可复制的精选部署示例见
[config.example.toml](../config.example.toml)；穷举配置项以生成契约为准。

### 项目结构

```toml
[[projects]]
name = "my-project"

[projects.agent]
type = "claudecode"  # 或 codex, cursor, gemini, qoder, opencode, iflow

[projects.agent.options]
work_dir = "/path/to/project"
mode = "default"
provider = "anthropic"

[[projects.platforms]]
type = "feishu"  # 或 wps-xiezuo, dingtalk, telegram, slack, discord, wecom, weixin, line, qq, qqbot

[projects.platforms.options]
# 平台特定配置
```

---

## 常见问题（FAQ）

下面这些是 issue 区里反复出现、维护者已经回答过的问题。每条都附上了
原始 issue / PR 链接，方便继续深入。

### Codex 提示需要重新登录

如果 Codex 在退出、切换账号或 refresh token 过期/重复使用后提示 access token
无法刷新，请先恢复 CLI 登录，再重试消息。用运行 cc-connect-next 的**同一系统用户**执行
`codex login`，并确保使用该项目相同的 `CODEX_HOME` / `codex_home` 配置目录。
在另一个用户或配置目录下登录，不能修复当前服务的登录状态。参见
[Codex 认证文档](https://developers.openai.com/codex/auth/)。

cc-connect-next 会显示当前语言的重新登录指引，并在认证阻止恢复旧会话时保留会话绑定。
恢复登录后重试消息即可，无需 `/new`。程序不会自动登录、切换账号、清除凭证或重放失败请求。
普通代理 401、API key 错误、临时刷新/网络失败不会一概归为这类登录失效。

登录失效不会自动弹出 bug 反馈建议；如果判断不正确，仍可主动发送
`/feedback <问题描述>`。省略描述时，反馈会把有效近期错误摘要放在有限诊断上下文之前，
让生成的 Issue 标题反映实际问题。

### cc-connect-next 是否支持 OpenClaw？(issue #501)

支持。OpenClaw 通过 [Agent Client Protocol (ACP)](https://agentclientprotocol.com/get-started/agents) 接入。
cc-connect-next 内置了 `acp` agent 类型，可以和任何 ACP 兼容的 CLI 通信，
包括 OpenClaw 的 `openclaw acp` 子命令。

最小配置示例（完整版见 `config.example.toml` 中 `# --- Example:
OpenClaw (Gateway-backed ACP bridge) ---` 段）：

```toml
[[projects]]
name = "openclaw-acp"

[projects.agent]
type = "acp"

[projects.agent.options]
work_dir = "/path/to/project"
command = "openclaw"
args = ["acp"]
display_name = "OpenClaw ACP"
```

**远端 Gateway 必须先完成配对授权。** 如果你把 cc-connect-next 指向
远程 OpenClaw Gateway（`args = ["acp", "--url", "wss://..."]`），
必须先配对，否则所有回复都会是空消息：

1. 启动 Gateway：`openclaw acp --url wss://your-gateway:18789`
2. 另开终端执行：`openclaw pair`
3. 在 OpenClaw UI 里同意配对请求
4. 完成后 cc-connect-next 才能与已授权的 Gateway 通信

OpenClaw 回复空消息几乎都是漏掉了配对步骤（issue #432）。在排查其他
原因之前，先重跑 `openclaw pair` 并在 UI 中重新授权一次。
参考：<https://zhuanlan.zhihu.com/p/2005687480976970296>

### 个人微信群聊 — 如何获取正确的 `chat_id`(issue #805)

个人微信（`weixin` 平台）支持群聊。要把机器人绑定到某个群，需要把
`[[projects.platforms.options]]` 里的 `chat_id` 设置为**群聊 ID**，
而不是个人用户 ID。群聊 ID 一定以 `@chatroom` 结尾，例如：

```toml
[[projects.platforms]]
type = "weixin"

[projects.platforms.options]
token = "ilink_bot_bearer_token"
chat_id = "your_group_chat_id@chatroom"   # 群聊 ID 以 @chatroom 结尾
```

**获取群聊 ID 的方法：**

1. 启动 cc-connect-next，并让机器人加入目标群。
2. 让群里任意已知允许的用户在群里发一条消息。
3. 查看 cc-connect-next 日志，消息到达时会打印带 `@chatroom` 后缀的
   `chat_id`。把那个值原样填到 `chat_id` 即可。

把 `chat_id` 留空（或不写这个键）就表示响应机器人所在的所有聊天。
填具体值则只响应那个群/个人。

常见坑：

- **「怎么把机器人加进群？」** 个人微信机器人没有"邀请机器人入群"
  的 API；只能由已经扫码绑定 ilink 的微信号，在群里发起"添加"或把
  机器人的二维码发到群里、让群里的人扫码添加。和把普通好友拉进群
  一样。
- **群里发消息机器人不响应** — 检查是否把 `chat_id` 绑到了别的用户/
  群，或 `allow_from` 限制了别的用户，把当前用户也加入。
- **私聊能回、群聊不回（或反之）** — 复制一份 `[[projects.platforms]]`
  块，一份 `chat_id` 填群 ID、另一份留空，就能同时覆盖私聊和群聊。

更多关于 `weixin` 平台的内容见 [docs/weixin.md](./weixin.md)。

### Telegram 代理 / 出站限制 (issue #245)

Telegram 平台在 `[projects.platforms.options]` 里直接支持 HTTP 和
SOCKS5 正向代理。不需要配系统级代理或 sidecar，per Telegram 实例
设置即可。

```toml
[[projects.platforms]]
type = "telegram"

[projects.platforms.options]
token = "${TELEGRAM_BOT_TOKEN}"
proxy = "http://127.0.0.1:7890"     # 或 socks5://127.0.0.1:1080
proxy_username = ""                  # 代理无鉴权时留空
proxy_password = ""
```

`proxy` 同时接受 `http://` 和 `socks5://` 两种 URL，鉴权可选。
代理只作用于该 Telegram 实例的 Bot API 请求，不会影响其他平台或
管理后台的出站。

完整说明见 [docs/telegram.md](./telegram.md#21-optional-use-a-proxy)（英文原文，
`docs/telegram.md` 目前只有英文版）。该配置由 PR #389 引入。
