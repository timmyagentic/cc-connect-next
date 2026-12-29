# 使用指南

Codex on Lark（`codex-on-lark`）功能使用与排查指南。v0.5 起专注 **Codex**（`app_server` / `exec`）与 **飞书 / Lark**（国内与国际双域）；如需旧多适配器兼容，请留在 v0.4 稳定系列（详见[安装与通道说明](../INSTALL.md#2-install)）。

## 目录

**开始使用**
- [首次安装说明](getting-started.zh-CN.md) · [安装与运维手册](../INSTALL.md) · [飞书 / Lark 接入指南](feishu.md)
- [飞书配置 CLI](#飞书配置-cli)
- [守护进程模式](#守护进程模式)

**日常使用**
- [会话管理](#会话管理)
- [账户额度（`/usage`）](#账户额度usage)
- [忙时消息：排队 vs 并入（steer）](#忙时消息排队-vs-并入steer)
- [权限模式](#权限模式)
- [单回合回答档位（Codex）](#单回合回答档位codex)
- [API Provider 管理](#api-provider-管理)
- [模型选择](#模型选择)
- [工作目录切换（`/dir`、`/cd`）](#工作目录切换dircd)
- [本地引用展示配置（`[projects.references]`）](#本地引用展示配置projectsreferences)
- [引用查看（`/show`）](#引用查看show)
- [语音消息（语音转文字）](#语音消息语音转文字)
- [语音回复（文字转语音）](#语音回复文字转语音)
- [图片、文件与语音回传](#图片文件与语音回传)
- [定时任务 (Cron)](#定时任务-cron)
- [反馈通道（`/feedback`）](#反馈通道feedback)

**高级与管理参考**
- [Shell 配置](#shell-配置)
- [多机器人中继](#多机器人中继)
- [多工作区模式](#多工作区模式)
- [Web 管理后台（Beta）](#web-管理后台beta)
- [Bridge — 外部适配器接入（Beta）](#bridge--外部适配器接入beta)
- [Agent Capability Manifest](#agent-capability-manifest)
- [配置参考](#配置参考)
- [常见问题（FAQ）](#常见问题faq)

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

`/usage` 按需查询本机登录的 ChatGPT OAuth 账户，显示 Codex 5 小时和一周的额度使用百分比和重置时间。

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

如果要为当前 Codex on Lark 项目覆盖 Codex 上下文窗口，可在同一张表中设置正整数。
Codex on Lark 会在两种 Codex 后端上都把它作为结构化 `-c` 覆盖下发；省略时继续使用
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
生成标题。Codex on Lark 只会通过 stdin 传入已经清洗、最长 48 字的标题候选，并在隔离的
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
codex-on-lark feedback preview --description "描述问题"
codex-on-lark feedback submit --approval-token "<preview 返回的 token>"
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

Codex 支持通过配置或聊天命令 `/mode` 切换审批与沙箱模式。

### Codex 模式

| 模式 | 配置值 | 行为 |
|------|--------|------|
| 建议 | `suggest` | 仅受信命令自动执行（手写配置省略 `mode` 时的运行时回退默认值） |
| 自动编辑 | `auto-edit` | 模型自行决定何时询问 |
| 全自动 | `full-auto` | 自动通过 + 工作区沙箱保护 |
| YOLO（Full Access） | `yolo` | 跳过所有审批与沙箱，允许访问项目外文件与网络（通过 `feishu setup` 新建项目的默认推荐值；受操作系统权限与 macOS 个人目录保护约束） |

### 配置示例

```toml
[projects.agent.options]
mode = "yolo"   # 或 "suggest" | "auto-edit" | "full-auto"
```

运行时切换：
```
/mode          # 查看当前和可用模式
/mode yolo     # 切换到 Full Access (YOLO) 模式
/mode suggest  # 切回需确认模式
```

codex-on-lark 自身的高风险聊天命令另受 `projects.admin_from` 保护：`/shell`、`/show`、`/dir`、`/diff`、`/web`、`/upgrade`、`/restart` 始终需要管理员；`/commands addexec`、`/cron addexec`、`/timer addexec` 仅在注册 Shell 执行时需要管理员。统一 Manifest 会按当前项目/会话显示这些权限和可用性原因。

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
provider = "openai"

[[projects.agent.providers]]
name = "openai"
api_key = "${OPENAI_API_KEY}"

[[projects.agent.providers]]
name = "relay"
api_key = "${RELAY_API_KEY}"
base_url = "https://api.relay-service.com/v1"
model = "gpt-5.3-codex"

[[projects.agent.providers.models]]
model = "gpt-5.3-codex"
alias = "codex"

[[projects.agent.providers.models]]
model = "gpt-5.4"
alias = "gpt"

# MiniMax — 兼容 OpenAI 接口的 Codex provider
[[projects.agent.providers]]
name = "minimax"
api_key = "${MINIMAX_API_KEY}"
# 中国区账号可使用 https://api.minimaxi.com/v1
base_url = "https://api.minimax.io/v1"
model = "MiniMax-M2.7"
```

### CLI 命令

```bash
codex-on-lark provider add --project my-backend --name relay --api-key sk-xxx --base-url https://api.relay.com/v1
codex-on-lark provider list --project my-backend
codex-on-lark provider remove --project my-backend --name relay
codex-on-lark provider import --project my-backend  # 从 cc-switch 导入 Codex Provider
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
| Codex | `OPENAI_API_KEY` | `OPENAI_BASE_URL` |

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
- 修改 `config.toml` 后，需要重启 `codex-on-lark`。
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
  - 当前支持：`codex`、`all`

- `render_platforms`
  - 控制在哪些平台发送前应用展示重写
  - 当前支持：`feishu`、`all`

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
- 反引号绝对路径引用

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

可以直接通过 CLI 完成飞书 / Lark 机器人创建或关联，并自动写回 `config.toml`：

```bash
# 推荐：统一入口
codex-on-lark feishu setup --project my-project
codex-on-lark feishu setup --project my-project --app cli_xxx:sec_xxx

# 为已有项目显式追加第二个机器人（扫码或 --app，支持飞书 / Lark）
codex-on-lark feishu add --project my-project
codex-on-lark feishu add --project my-project --platform-type lark --app cli_yyy:sec_yyy

# 仅新建或补全未配置目标（拒绝覆盖已绑定机器人）
codex-on-lark feishu new --project new-project

# 显式绑定或替换已有槽位凭证（多机器人配合 --platform-index）
codex-on-lark feishu bind --project my-project --app cli_xxx:sec_xxx
```

区别说明：
- `setup`：统一入口。未配置项目没传凭证时走扫码，传 `--app` 时走绑定；已配置项目保留原机器人，不会静默替换。
- `add`：为已有项目显式追加新机器人（支持扫码或 `--app`、飞书或 Lark）。拒绝 `--platform-index`、不存在/歧义项目和重复应用，不会创建新项目或改动已有绑定；新绑定独立核验访问权限，无可靠身份时保守关闭（`your-feishu-open-id`）。
- `new`：二维码新建，不接受 `--app`；**遇到已绑定目标会直接拒绝，不会覆盖旧绑定**。
- `bind`：显式绑定、轮换密钥或**替换**已有凭证，必须提供凭证（多机器人可用 `--platform-index` 指定槽位）。

> **新增第二个机器人请按版本区分**：可通过 CLI `codex-on-lark feishu add --project <项目名>` 或 Web 管理台「**项目详情 → 添加平台**」（Web 安全追加自 `v0.5.0-beta.1` 起）安全追加第二个飞书 / Lark 机器人（保留原有机器人、工作目录与差异化 `allow_from`）；v0.4 稳定版用户请先备份 `config.toml` 再手工追加一块独立的 `[[projects.platforms]]`（避免旧版 Web 扫码覆盖已有绑定）。换绑已有槽位请显式使用 `feishu bind`。详见[安装手册](../INSTALL.md#4-configure-feishu)。

行为说明（通用）：
- `setup` / `new` / `bind` 在 `--project` 不存在时会自动创建该项目；`add` 仅作用于已存在项目，不创建新项目。
- 命令会回填凭证（`app_id` / `app_secret`）；扫码新建场景下飞书通常会预配权限和事件订阅。
- **保存配置不等于机器人已在线或能真实回复**：请运行 `codex-on-lark daemon status` 与 `codex-on-lark doctor`，再在飞书发一条真实任务确认回复。
- 运行时平台配置支持 `type = "lark"`（国际版）及可选 `domain` 覆盖 Feishu/Lark API 域名；这不会改变 `setup/new/bind` 的引导地址。

---

## 语音消息（语音转文字）

发送语音消息，自动转文字。

**支持平台：** 飞书 / Lark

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

**支持平台：** 飞书 / Lark。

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

当 Agent 在本地生成了图片、PDF、日志包、报表等文件，需要把结果直接发回当前聊天时，可以使用 `codex-on-lark send` 的附件模式。用户明确要求“发语音”时，Agent 也可以用同一个 CLI 走 TTS 合成并发送语音。

**当前支持平台：**
- 飞书 / Lark

### 什么时候需要先执行 setup

如果当前 Agent 不是“原生 system prompt 注入”类型，升级到包含该功能的版本后，建议先在聊天里执行一次：

```text
/bind setup
```

或者：

```text
/cron setup
```

这两个命令写入的是同一份 codex-on-lark 指令。执行任意一个即可。这样 Agent 才会知道：
- 普通文本回复直接正常输出
- 生成附件后用 `codex-on-lark send --image/--file` 回传
- 用户要求语音时用 `codex-on-lark send --tts` 回传

如果你以前已经执行过 setup，也建议升级后重新执行一次，以刷新到最新指令。

### 配置开关

如果你想禁用 agent 主动回传附件，可以在 `config.toml` 里加入：

```toml
attachment_send = "off"
```

默认值是 `on`。这个开关与 agent 的 `/mode` 独立，只影响 `codex-on-lark send --image/--file` 这条图片/文件回传路径。TTS 语音回传走 `[tts]` provider 配置，由 TTS 是否可用决定。

### CLI 用法

```bash
codex-on-lark send --image /absolute/path/to/chart.png
codex-on-lark send --file /absolute/path/to/report.pdf
codex-on-lark send --file /absolute/path/to/report.pdf --image /absolute/path/to/chart.png
codex-on-lark send --tts "你好"
```

说明：
- `--image` 用于图片附件。
- `--file` 用于任意文件附件。
- `--tts` 会合成文本并通过当前 TTS provider 发送语音。
- `--message` 可选，用于先发一段说明文字，再发附件。
- `--image` 和 `--file` 都可以重复多次。
- 建议使用绝对路径，避免 Agent 当前工作目录变化导致找不到文件。
- 如果设置了 `attachment_send = "off"`，图片/文件回传会被拒绝，但普通文本回复仍然正常。
- 每个附件默认上限 **50 MiB**。可在 config.toml 用 `max_attachment_size_mb`（单位 MiB）调整，或用环境变量 `CC_MAX_ATTACHMENT_SIZE_MB` 覆盖该值（同样单位 MiB，设置后优先级更高），例如 `CC_MAX_ATTACHMENT_SIZE_MB=100 codex-on-lark send --file big.bin`。

### 典型场景

1. Agent 生成了截图或图表，需要直接发给用户。
2. Agent 生成了 PDF、Markdown 导出、日志包或补丁文件，需要作为附件交付。
3. Agent 想告诉用户“结果已生成”，同时附上一个或多个文件。
4. 用户自然说“发句 xx 的语音”，不想手输 slash 命令。

### 注意事项

- 这个命令是给“附件和语音回传”用的，不要拿它代替普通文本回复。
- 只能发送本机上 Agent 可访问到的文件。
- 必须存在活跃会话；如果当前项目没有活动聊天上下文，命令会失败。
- 目标平台在投递时还会校验自己的文件大小/类型上限；实际生效的是它与 `max_attachment_size_mb` 中**更小**的那个（通过了 codex-on-lark 的文件仍可能在投递时被平台拒绝）。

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
codex-on-lark cron add --cron "0 6 * * *" --prompt "总结 GitHub trending" --desc "每日趋势"
codex-on-lark cron list
codex-on-lark cron edit <job-id> <field> <value>   # 可改 cron_expr / prompt / model / enabled / mute / timeout_mins 等
codex-on-lark cron exec <job-id>
codex-on-lark cron del <job-id>
```

可选：`--session-mode new-per-run` 每次触发使用新的 agent 会话（默认 `reuse` 与旧行为一致）。`--timeout-mins N` 设置单次调度最长等待分钟数（`0` 表示不限制；省略为 30 分钟）。

Prompt 任务可选 `--model <模型 ID>`，为该任务指定模型：

```bash
codex-on-lark cron add --cron "0 6 * * *" --prompt "总结 GitHub trending" --model "model-id"
codex-on-lark cron edit <job-id> model "model-id"
codex-on-lark cron edit <job-id> model ""  # 恢复继承
```

当前支持 Codex 的 `exec` 和 `app_server` 后端。不填写时保留原来的项目/Agent 模型继承行为；显式模型仅作用于该任务的回合，正常聊天和其他任务的默认模型不变。不会切换 Provider 或修改 Project/Agent 默认设置。`--exec` 与非空 `--model` 互斥；不支持逐回合模型选择的 Agent 会明确拒绝设置和执行，不会静默忽略。模型 ID 必须可由当前 Provider 使用，具体有效性由 Agent/Provider 执行时校验。Web 定时任务编辑器支持同一字段，并在列表显示指定模型或继承状态；清空字段恢复继承。

Prompt 任务也可通过 `--reasoning-effort <value>` 指定推理强度，无需同时设置 `--model`：

```bash
codex-on-lark cron add --cron "0 6 * * *" --prompt "总结 GitHub trending" --reasoning-effort "<supported-value>"
codex-on-lark cron edit <job-id> reasoning_effort "<supported-value>"
codex-on-lark cron edit <job-id> reasoning_effort ""  # 恢复继承
codex-on-lark cron info <job-id> reasoning_effort
```

将 `<supported-value>` 替换为当前 Agent 支持的强度。有效值与 Agent 支持由服务端校验，通用 CLI 不维护特定 Agent 的取值列表。非空推理强度仅适用于 Prompt 任务，与 `--exec` 互斥。省略或清空时继承项目/Agent 默认值，不修改默认设置或其他任务。`cron list` 和单字段查询 `cron info <job-id> reasoning_effort` 显示指定强度或 `inherit project default`，旧任务也可正常显示继承。完整 `cron info <job-id>` 仍返回 JSON，可选字符串字段 `reasoning_effort` 为空或缺失表示继承。

Web 定时任务编辑器提供同一 Prompt 专属强度字段。能力元数据提供有效值时显示包含继承选项的下拉框，否则使用由服务端校验的文本输入；列表显示指定强度或继承状态。将 Prompt 任务切换为 Shell 时，模型、推理强度和任务类型在同一次更新中修改；编辑其他字段时保留未变更的旧覆盖值。

Prompt Cron 任务还可独立于模型、推理强度设置 `--service-tier <目录ID>`：

```bash
codex-on-lark cron add --cron "0 6 * * *" --prompt "总结更新" --service-tier priority
codex-on-lark cron edit <job-id> service_tier priority
codex-on-lark cron edit <job-id> service_tier ""  # 恢复继承
```

必须使用有效模型服务等级目录的**后端 ID**，不能直接用显示名：目录中 Fast 可能对应 `priority`，`fast` 并非通用有效 ID。示例要求模型目录支持 `priority`。CLI/API 持久化可选字符串 `service_tier`，省略或清空后在执行时继承当前聊天/项目/Agent 默认值。非空值仅用于 Prompt，与 `--exec` 互斥。执行要求服务等级目录和逐回合选项支持；目录不可用或模型不支持该等级时拒绝，不静默替换。覆盖仅作用于该定时回合（包括排队执行），不修改聊天默认值、其他任务、模型或 Provider。完整 `cron info <job-id>` 返回保存的 JSON 字段。可查询 `codex-on-lark capabilities --search "cron service tier"`；有效 ID 随模型变化，通用 CLI 元数据不硬编码目录。

Prompt Cron 任务可以单独选择会话后端。Codex 支持 `exec` 和 `app_server`，显式设置后每次使用独立会话：

```bash
codex-on-lark cron add --cron "0 6 * * *" --prompt "调查待处理告警" --session-mode new-per-run --backend exec
codex-on-lark cron edit <job-id> session_mode new_per_run
codex-on-lark cron edit <job-id> backend exec
codex-on-lark cron info <job-id> backend
codex-on-lark cron edit <job-id> backend ""  # 恢复继承项目后端
```

可选字段 `backend` 省略或为空时继承项目后端。显式设置要求有效 Cron 会话模式为 `new_per_run`，可以来自任务配置或全局 Cron 默认值。Agent 在登记任务和执行前均校验后端，无效值、缺少该能力的 Agent 以及 Shell 任务会拒绝覆盖。普通聊天继续使用项目后端，定时会话在执行后关闭。`cron list` 和单字段 `cron info` 显示已选后端或继承状态，完整 `cron info` 保持保存的 JSON 结构。通过 Management PATCH 转换为 Shell 时，需要在同一次更新中清空 `backend`。 Web Cron 编辑器提供继承、`exec` 和 `app_server` 选项；指定后端时同步选择每次运行新建会话，切换为 Shell 时在同一次更新中清空后端。

持久 Cron 和一次性 Timer 必须使用可持久主动投递的消息目标。浏览器连接型
Web/Bridge 聊天会话会被明确拒绝，因为关闭标签页或浏览器后 adapter 即会消失。
在 Web 定时任务编辑器中，请选择飞书或 Lark 持久平台会话。
已有的不支持任务会保留以供查看，但重新启用或手动触发时会同步返回错误，
不会先显示具有误导性的 `triggered` 状态。

### 自然语言创建定时任务

> "每天早上6点帮我总结 GitHub trending"

若希望 Codex 通过记忆文件熟悉定时任务与多机器人中继指令，先执行一次 `/cron setup` 或 `/bind setup`，两者写入同一份指令。

---

## Shell 配置

默认情况下，codex-on-lark 在 Unix 上使用 `sh`，Windows 上使用 `powershell.exe` 来执行所有 shell 命令（`/shell`、cron exec、hooks 和 webhook exec）。你可以配置使用其他 shell。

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

Shell 配置适用于 codex-on-lark 中所有命令执行路径：

- **`/shell` 命令** — 聊天中的交互式 shell 命令
- **Cron exec 任务** — `[[cron]]` 中 `exec` 字段的定时任务
- **Hooks** — `[[hooks]]` 中 `type = "command"` 的钩子
- **Webhook exec** — webhook 请求中 `exec` 字段的命令

---

## 多机器人中继

多个 Codex 项目 / 机器人在同一群聊内协作通信。

### 群聊绑定

```
/bind               查看绑定
/bind backend       添加 backend 项目
/bind reviewer      添加 reviewer 项目
/bind -backend      移除 backend
```

### 机器人间通信

```bash
codex-on-lark relay send --to reviewer "你觉得这个架构怎么样？"
```

---

## 守护进程模式

后台服务运行。

```bash
codex-on-lark daemon install --config ~/.codex-on-lark/config.toml --work-dir /原运行目录的绝对路径
codex-on-lark daemon start
codex-on-lark daemon stop
codex-on-lark daemon restart
codex-on-lark daemon status
codex-on-lark daemon logs [-f]
codex-on-lark daemon uninstall
```

在普通终端中，`daemon restart` 仍会立即使用已安装的服务管理器。若 Agent
在活动聊天回合内调用同一命令，codex-on-lark 会改为登记优雅重启：等待当前回答、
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
type = "codex"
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

内嵌在二进制中的全功能管理界面，支持项目管理、飞书 / Lark 扫码接入、会话管理、定时任务编辑、全局设置、聊天界面、多语言等。

> **[管理台使用指南](management-center.md)**：运行概览展示任务和待处理事项；进入「机器人」核对目标身份，按需开始诊断。已有项目追加机器人仍在「项目详情 → 添加平台」。逐机器人名单与项目级管理员、角色、模式统一在「访问与权限」修改，保存前核对目标与影响。「更新与维护」负责检查更新、选通知机器人和验证重启。定时记录默认关闭，在「定时任务 → 运行记录设置」确认后启用；不会追补历史。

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

然后重启 codex-on-lark。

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
| `POST` | `/api/v1/restart` | 重启 codex-on-lark |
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

Bridge 提供 WebSocket + REST 服务，让外部适配器（自定义 UI、机器人、脚本等）可以接入 codex-on-lark —— 发送消息、接收 Agent 事件、管理会话。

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

然后重启 codex-on-lark。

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

连接中的 Agent 不需要阅读源码或完整文档来猜 codex-on-lark 的能力。每个新会话会收到有界提示，并在回答具体能力问题或调用 codex-on-lark 操作前查询当前版本、项目和会话的统一只读 Manifest：

```bash
codex-on-lark capabilities --search "关键词"
```

Manifest 同时覆盖配置、Agent CLI 工具、聊天命令、自定义命令、Skills，以及活动 Agent/Platform 的运行态接口；每项都说明参数、权限、是否只读、写入/外部副作用、退化行为和可用性原因。查询不会返回当前配置值、凭证、Skill 正文或自定义 Prompt/Exec 正文。

JSON 输出适合 Agent 或其他本机客户端消费：

```bash
codex-on-lark capabilities --search "原生音频" --format json
```

详细契约、安全边界和 API 入口见 [Agent Capability Manifest](agent-capability-manifest.zh-CN.md)。

---

## 配置参考

按用户意图组织的能力概览、每个配置项的作用、默认值、允许值、作用域和
生效方式，见 [配置能力参考](configuration.zh-CN.md)。统一 Manifest 中的 configuration 区段复用同一份契约；只查询配置时也可以直接调用
`codex-on-lark config capabilities --search "关键词"`。可复制的精选部署示例见
[config.example.toml](../config.example.toml)；穷举配置项以生成契约为准。

### 项目结构

```toml
[[projects]]
name = "my-project"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "/path/to/project"
mode = "yolo"             # 新装推荐；省略该键回落到 "suggest"
backend = "app_server"    # 或 "exec"
app_server_url = "stdio"

[[projects.platforms]]
type = "feishu"           # 国际版 Lark 设为 "lark"

[projects.platforms.options]
app_id = "your-feishu-app-id"
app_secret = "your-feishu-app-secret"
allow_from = "your-feishu-open-id"
```

---

## 常见问题（FAQ）

### Codex 提示需要重新登录

如果 Codex 在退出、切换账号或 refresh token 过期/重复使用后提示 access token
无法刷新，请用运行 codex-on-lark 的**同一系统用户**在 Mac 客户端重新登录 Codex，
再重试消息。使用独立 CLI 时运行 `codex login`。请确保使用该项目相同的 `CODEX_HOME` / `codex_home` 配置目录。
在另一个用户或配置目录下登录，不能修复当前服务的登录状态。参见
[Codex 认证文档](https://developers.openai.com/codex/auth/)。

codex-on-lark 会显示当前语言的重新登录指引，并在认证阻止恢复旧会话时保留会话绑定。
恢复登录后重试消息即可，无需 `/new`。程序不会自动登录、切换账号、清除凭证或重放失败请求。
普通代理 401、API key 错误、临时刷新/网络失败不会一概归为这类登录失效。

登录失效不会自动弹出 bug 反馈建议；如果判断不正确，仍可主动发送
`/feedback <问题描述>`。省略描述时，反馈会把有效近期错误摘要放在有限诊断上下文之前，
让生成的 Issue 标题反映实际问题。

### 配置文件已保存，为什么机器人还是不回复？

保存配置或完成 `feishu setup` 本身不等于机器人已在线或消息链路已通。按顺序核对：

1. 运行 `codex-on-lark daemon status` 与 `codex-on-lark doctor`，确认后台服务和对应飞书 / Lark 平台都处于 Ready 状态。
2. 查看 `codex-on-lark daemon logs -f`，确认没有 `app_id` 错误、凭证冲突（例如与官方 `cc-connect` 共用同一应用）或缺少事件权限的日志。
3. 核对 `allow_from` / `allow_chat` 和群聊 `@` 规则（默认 `group_reply_all = false` 需要先 `@机器人`）。
4. 若首次启动中途中断，在原项目目录重跑 `codex-on-lark feishu setup` 即可继续，无需重新扫码。

### 给已有项目加第二个飞书/Lark 机器人，用 Web 还是 CLI？

- **追加第二个机器人**：使用 CLI `codex-on-lark feishu add --project <name>`（扫码或 `--app`，拒绝 `--platform-index`）或 Web 管理台「**项目详情 → 添加平台**」（自 `v0.5.0-beta.1` 起），也可以在 `config.toml` 里新增一块独立的 `[[projects.platforms]]`；它们都不会改动原有机器人、工作目录或差异化 `allow_from`。
- **v0.4 稳定版追加第二个机器人**：先备份 `config.toml`，再手工新增一块独立的 `[[projects.platforms]]` 并重启服务；不要在 v0.4 上用旧版 Web 扫码追加，以免覆写已有绑定。
- **替换已有机器人凭证**：使用 CLI `codex-on-lark feishu bind --project <name> --app cli_xxx:sec_xxx`，多机器人项目配合 `--platform-index <N>` 指定要替换的槽位（`feishu new` 会拒绝覆盖已绑定目标）。详见[安装手册](../INSTALL.md#4-configure-feishu)。

### 哪个机器人发送更新提醒？

启用 `update_notice` 后，项目里唯一支持私聊的机器人会私聊该项目 `admin_from` 明确列出的管理员。一个项目有多个机器人时，在管理后台「更新与维护」中指定一个。保存后，后台把完整绑定指纹写入 `[[projects]]` 的 `update_notice_binding`，立即生效，不发送测试消息。手动编辑后请重新加载配置。清除选择后，仅在有唯一私聊机器人时自动选择。

管理员为空、含通配符、机器人不唯一或原绑定失效时不发送。更换机器人不会转移已指定的绑定，请核对管理员的应用内用户 ID 是否属于所选机器人。投递失败不会改用其他机器人或最近群聊。私聊卡片中的「直接更新」仅限原收件人 48 小时内在原机器人使用一次，只能更新所示通道和版本。「查看更新」保留单独确认步骤。

### `app_server` 和 `exec` 后端怎么选？

- 默认 `backend = "app_server"`（`app_server_url = "stdio"`）：常驻进程，支持原生 `turn/steer` 执行中追加指令、聊天审批与重启恢复。
- 显式 `backend = "exec"`：每回合启动独立 `codex exec --json` 子进程，适合需要逐回合独立进程或兼容旧路径的场景；忙时消息自动按 FIFO 队列处理。

### 从 v0.5 Beta 回退到 v0.4 稳定系列

v0.5 起仅编译 Codex + 飞书 / Lark。`/upgrade stable` 不会从更高版本的 Beta 自动降级到旧稳定版。如需回退，等待当前任务结束，按[安装与运维手册中的回退步骤](../INSTALL.md#2-install)显式安装目标 v0.4 稳定版本（独立二进制请替换对应 Release 压缩包）后再重启服务。
