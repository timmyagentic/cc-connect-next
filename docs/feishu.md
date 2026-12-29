# 飞书 (Feishu/Lark) 接入指南

本文档介绍如何将 **Codex on Lark**（`codex-on-lark`）接入国内飞书（`type = "feishu"`）或国际 Lark（`type = "lark"`），让你可以通过机器人远程使用本机 Codex。

机器人即时私聊完成通知（附原对话链接）：见[完成通知配置](completion-notifications.md)。

## 前置要求

- 飞书或 Lark 账号（个人或企业均可）
- 一台可运行 `codex-on-lark` 的设备（无需公网 IP）
- 在 Mac 上登录 Codex 客户端或 ChatGPT 中的 Codex 即可，无需另装 Codex CLI。Linux 和 Windows 使用已登录的 Codex CLI。
- 首次接入会检查官方 `lark-cli` 和内置 Skills，并在需要时提示安装或升级。

> 💡 **优势**：使用长连接模式，无需公网 IP、无需域名、无需反向代理（ngrok/frp）

---

## 快速配置（推荐）

在已登录 Codex 的项目目录运行以下命令，用飞书或 Lark 扫码。

```bash
codex-on-lark feishu setup
```

首次接入显示后台已连接后，先用 `codex-on-lark daemon status` 与 `codex-on-lark doctor` 核对状态，再打开私聊链接发送第一条真实任务。**保存配置本身不等于机器人已在线或能真实回复**，收到实际答复才算接通完成。[安装提示词与旧版说明](getting-started.zh-CN.md)

### 已有机器人、追加多机器人与 CLI 换绑

| 入口 / 命令 | 作用 | 何时用 |
|------|------|--------|
| `feishu setup` | 首次配置入口：未配置项目无凭证走扫码、带 `--app` 走绑定；已绑定的项目保留原机器人（不静默替换） | **默认就用这个** |
| `feishu add` | 为已有项目安全追加新的飞书 / Lark 机器人（支持扫码或 `--app`，拒绝 `--platform-index` 与重复应用）；不改动原有机器人、工作目录与各自 `allow_from`，新绑定独立核验访问权限，无可靠身份时保守关闭 | **命令行给已有项目新增第二个机器人** |
| Web「项目详情 → 添加平台」（`v0.5.0-beta.1` 起） | 为已有项目安全追加第二个飞书 / Lark 机器人，不改动原有机器人、工作目录与差异化 `allow_from`（详情页对差异化多机器人 `allow_from` 保持只读保护） | **Web 管理台给已有项目新增第二个机器人** |
| 手工新增 `[[projects.platforms]]` | 先备份 `config.toml`，在对应 `[[projects]]` 下新增独立平台块后重启服务 | **v0.4 稳定版新增第二个机器人（或脚本/版本控制管理）** |
| `feishu new` | 仅用于新建或未配置目标的二维码创建（不接受 `--app`；遇到已绑定目标直接拒绝覆盖，并引导改用 `feishu add` 或 `feishu bind`） | 明确为新项目或未配置槽位走二维码新建 |
| `feishu bind` | 显式绑定或**替换**已有凭证（必须 `app_id/app_secret`，默认作用于第 1 个飞书/Lark 槽位，可用 `--platform-index` 指定） | 明确关联、轮换密钥或换绑已有机器人 |

> ⚠️ **注意区分版本、追加与换绑**：CLI 的 `feishu add` 与 Web「项目详情 → 添加平台」均只追加新绑定、不覆盖已有机器人；`feishu new` 遇到已绑定目标会直接拒绝，换绑请显式使用 `feishu bind`（多机器人项目配合 `--platform-index`）。**v0.4 稳定版的旧 Web 扫码不会区分新建与追加，可能覆盖第一个已有绑定**，因此 v0.4 用户请先备份 `config.toml` 再手工新增一块独立的 `[[projects.platforms]]` 后重启。详见[安装手册](../INSTALL.md#4-configure-feishu)。

新建 Codex 项目默认使用 **Full Access**（`yolo`），可直接运行命令、联网，并访问或修改项目目录之外的文件（受操作系统权限与既有的 macOS 个人目录保护约束）。群里需要有使用权限的人 @ 机器人，当前群或话题的近期讨论会随问题发送给模型。已有项目保留原执行模式和显式设置。

- 在目标项目目录直接运行 `codex-on-lark feishu setup` 即可完成首次配置（配置尚不存在或仍是未编辑的 starter 模板时会自动创建项目并写入当前目录为 `work_dir`，不会误写入项目目录里的无关 `config.toml`）。
- 新建 Codex 项目扫码后，会核对一次飞书当前的应用可用范围。仅当完整名单只有扫码人、没有部门或用户组，且该机器人未绑定其他项目时，才写入 `allow_from = "*"`、`group_reply_all = false` 和 `group_context = true`。群成员 @ 机器人即可发起任务，模型会收到当前群或话题的近期讨论。请只把机器人加入可信的群。
- 此时私聊由飞书的应用可用范围控制。**以后如果扩大可用范围，新增用户也能私聊使用。** 本地不会持续查询。管理命令仍受原有 `admin_from` 限制。
- 查询失败、结果不完整或范围更大时，保留扫码人的限制。无法确认人类身份时，CLI 写入拒绝所有真实用户的占位值 `your-feishu-open-id`。`group_only = true` 且没有有效使用者时拒绝保存。手动绑定、换绑和已有项目不会自动放宽范围。
- 首次扫码时若暂时查不到机器人身份，安装程序会自动重查一次。仍未成功时，在原项目目录重跑 `feishu setup` 即可用原扫码记录继续核验。无需再扫码或编辑配置。若原扫码人缺失、与机器人相同或期间配置发生变化，系统不会据此放开访问。
- 扫码保存后若首次启动中断，在原项目目录重跑 `feishu setup` 即可。只有本机记录的未完成安装、项目、工作目录、机器人和使用名单都匹配时才会尝试补启动。登录检查期间改动绑定会中止本次启动。后台已运行但缺少 `daemon.json` 时，会通过配置对应的进程锁和健康检查核对已运行的机器人，不会重装服务。已安装的服务保持原状，包括主动停止的服务。
- 重跑不会重新扫码或覆盖凭证。追加机器人请使用 `feishu add --project <项目名>`（或 Web「项目详情 → 添加平台」）；显式换绑请使用 `feishu bind`，多机器人项目可用 `--platform-index` 指定目标平台。`feishu new` 遇到已绑定目标会拒绝覆盖。
- 未配置项目可通过 `setup --app ...` 绑定已有机器人。手动绑定和换绑不会自动安装或重启服务。已配置项目传入相同 App ID 时只读，替换凭证需要显式执行 `bind`。
- 首次 `setup`（未提供凭证时）或 `new` 会在终端打印二维码和 URL，使用飞书/Lark 手机 App 扫码完成创建。
- 命令行和 Web 管理后台的扫码入口仅用于新建机器人，创建页默认选中 A7 头像，并用扫码人的飞书用户名填入默认名称，例如「小林的 Codex on Lark」。名称和头像都可在提交前修改。绑定已有机器人请使用 `feishu bind`，追加已有机器人使用 `feishu add --app`。这些操作不会更改已有机器人的名称或头像。
- `--project` 不存在时会自动创建该项目；若项目存在但没有 `feishu/lark` 平台，也会自动补一个。
- 写回配置时仅定点更新目标字段（`app_id`、`app_secret`、`allow_from` 等），尽量保留原有注释与排版。
- 首次命令行扫码接入前会检查 Codex 登录状态。扫码成功后自动安装用户级后台服务，确认当前项目和飞书连接就绪后显示机器人私聊链接。第一条消息可以直接交代工作。已有服务不会被强制替换或重启。
- 该流程会回填凭证；通过扫码新建时，飞书通常会同时预配权限与事件订阅。
- 官方 `lark-cli`（需具备内置 Skills 能力，即支持 `lark-cli skills list` 与 `lark-cli skills read`）现为 Codex on Lark 的必需依赖。首次扫码与接入前会先预检 `lark-cli`：已就绪直接复用；缺失或过旧时仅通过官方 npm 包（`npm install -g @larksuite/cli@latest`）协助安装/升级，不安装全局 Skills 副本，也不切换个人默认配置或用户登录。`--no-lark-cli` 已废弃并会被拒绝。
- 每个飞书/Lark 机器人独立绑定并持久化自己的 `lark_cli_profile`（`[projects.platforms.options].lark_cli_profile`），运行时按实际接收任务的机器人注入对应 `LARKSUITE_CLI_PROFILE`，并通过 `whoami --as bot` 核验应用与 `bot` 身份；同时保留用户自定义的 `agent.options.env` 与 `append_system_prompt`。换绑其他应用会自动清理旧槽位的 `lark_cli_profile`；目标不明或不匹配时失败关闭，绝不串用个人默认或其他机器人配置。
- 新建 Codex 会话（同时覆盖 `app_server` 与 `exec`）仅在首轮注入极简按需指引，让模型通过 `lark-cli skills list` 和 `lark-cli skills read <name>[/<path>]` 按需读取官方内置 Skills，不复制官方 Skills、不全量注入、不每条消息重复调用 CLI。
- 仍建议在开放平台核验：应用已发布、权限状态正常、可用范围符合预期。

### 诊断与修复官方 lark-cli 与机器人 profile

随时可运行只读诊断或修复绑定（不会重扫机器人、不改个人默认 profile、不执行 `auth login`、不安装全局 Skills 副本）：

```bash
codex-on-lark lark-cli doctor
codex-on-lark lark-cli setup --project my-project
```

安装/绑定过程只通过 `--app-secret-stdin` 传递 App Secret，不放进子进程 argv、继承环境变量、CLI 输出或临时文件；同 App profile 直接复用，同名但属于其他 App 的 profile 不会被覆盖。
如果有多个不同飞书机器人，必须用 `--project` 选一个；同一项目有多个 Feishu/Lark
平台时再加 `--platform-index`。仅在明确传入 `--set-default` 时才会切换全局默认 profile。普通 `lark-cli` API 命令可以共用机器人，但 Codex on Lark 运行时不要用该 profile
执行 `lark-cli event consume`，否则第二条事件连接会与 Codex on Lark 争抢事件。

---

> **以下八步仅用于手动接入。** 扫码后已显示后台连接就绪的用户可以直接[开始使用](#使用示例)。

## 第一步：创建飞书企业自建应用

### 1.1 进入飞书开放平台

访问 [飞书开放平台](https://open.feishu.cn/) 并登录你的飞书账号。

### 1.2 创建应用

1. 点击右上角「控制台」进入开发者后台
2. 点击「创建企业自建应用」

> 💡 **个人用户也可以创建**：飞书开放平台支持个人开发者创建应用，无需企业认证。

### 1.3 填写应用信息

| 字段 | 填写建议 |
|------|---------|
| 应用名称 | `codex-on-lark` 或你喜欢的名称 |
| 应用描述 | `Codex 远程助手` |
| 应用图标 | 上传一个喜欢的图标 |

---

## 第二步：获取凭证

### 2.1 进入凭据页面

在应用详情页，左侧导航栏点击 **「凭据与基础信息」**。

### 2.2 获取 App ID 和 App Secret

你会看到以下信息：

```
App ID:     cli_axxxxxxxxxxxx
App Secret: QhkMpxxxxxxxxxxxxxxxxxxxx
```

> ⚠️ **重要**：请妥善保存这两个凭证，后续配置 codex-on-lark 时需要用到。App Secret 只会显示一次，如果忘记了需要重置。

### 2.3 配置到 codex-on-lark

将凭证配置到 codex-on-lark 的 `config.toml` 中：

```toml
[display]
mode = "compact"
card_mode = "rich"
thinking_messages = false
tool_messages = false
show_context_indicator = false
reply_footer = true
hide_agent_footer = true

[[projects]]
name = "my-project"

[projects.agent]
type = "codex"

[projects.agent.options]
work_dir = "/path/to/your/project"
mode = "yolo"             # 新装推荐 Full Access；省略该键时回退为 "suggest"
backend = "app_server"    # 默认常驻后端，支持原生 steer；也可显式改为 "exec"
app_server_url = "stdio"

[projects.references]
normalize_agents = ["codex"]
render_platforms = ["feishu"]
display_path = "smart"
marker_style = "emoji"
enclosure_style = "code"

[[projects.platforms]]
type = "feishu"           # 国际版 Lark 改为 "lark"

[projects.platforms.options]
app_id = "cli_axxxxxxxxxxxx"
app_secret = "QhkMpxxxxxxxxxxxxxxxxxxxx"
allow_from = "ou_your_feishu_open_id" # 从 feishu setup 自动写入或飞书开放平台查询当前应用的 open_id；不要为图省事设为 "*"
reply_to_trigger = true
done_emoji = "Done"
# domain = "https://open.feishu.cn" # 可选：覆盖运行时 API/WebSocket 域名（国际版默认 https://open.larksuite.com）
# enable_feishu_card = true  # 可选：关闭后统一回退纯文本回复
share_session_in_channel = true # 全局默认：普通群聊内跨用户共享 Agent 会话
thread_isolation = "topics_only" # 全局默认：仅隔离真实飞书话题
# group_reply_all_chats = "oc_target_chat_id_1,oc_target_chat_id_2" # 可选：仅指定群聊免 @
# progress_style = "legacy"  # 可选：legacy | compact | card
# resolve_mentions = true    # 可选：把 @显示名 解析为飞书原生 at
# mention_map = { Reviewer-Bot = "ou_reviewer_bot_open_id" } # 可选：机器人名称 -> bot open_id
# peer_bots = { cli_peer_app_id = "Reviewer-Bot" } # 可选：peer app_id -> 引用回复归因别名
# image_batch_window_ms = 500  # 可选：连续多图合批窗口（默认 500ms，详见下文）
```

> `card_mode = "rich"` 是 codex-on-lark 的默认飞书回答形态：收到消息后立即引用回复一张非空 Card 2.0 卡片，只展示匿名的推理/工具次数；答案开始后在同一卡片中流式更新正文，结束时显示当前语言对应的完成文案（中文为 `已完成`）。推理文本、工具名称/参数/结果、token、上下文和工作目录不会进入这张回答卡片，也不存在可展开详情；默认 footer 只展示 model、effort 与本轮处理时间，可用 `reply_footer = false` 关闭。`hide_agent_footer = true` 还会过滤 Agent 自己附加的 model/token/context 状态尾巴。需要上游旧展示时显式设置 `card_mode = "legacy"`。精确行为和验收命令见[回答卡片契约](feishu-card-contract.md)。
> 如果应用没有交互卡片权限，或后台未配置卡片回调，可将 `enable_feishu_card = false`，让所有命令统一走纯文本回复，避免卡片发送失败后用户看不到内容。
> `thread_isolation` 使用三个描述隔离范围的模式：`off` 不隔离；`topics_only` 隔离飞书事件明确携带 `thread_id` 的所有真实话题（包括 P2P 私聊话题）；`topic_per_message` 还会让每条群主会话消息成为独立话题/session。新 Starter 和用户接受的推荐飞书 Profile 显式写入 `topics_only`。运行时省略值现在也为 `topics_only`，适用于已有配置；显式 `false` / `"off"` 仍关闭隔离，旧 `true` 仍映射 `topic_per_message`。群话题继续用稳定 root message ID 维持既有 session key；P2P 话题使用稳定 `thread_id` 作为 session identity，并把真实 `message_id` 作为最小持久 reply target 单独保存，因此不会把 `omt_` 错当成 Reply API 的消息 ID。`topics_only` 下，群主会话直接 @ 机器人、非话题引用回复以及普通无话题私聊仍按原用户/频道会话回复。`share_session_in_channel` 默认让普通群聊跨用户共享；显式 `false` 按用户区分普通群会话，但隔离话题仍在各自话题内共享；`group_reply_all` 只控制是否需要 @；`reply_to_trigger` 只控制主会话的引用展示，真实话题回复始终留在话题内。已有群级工作区会作为新话题默认值复制过去，但不会被删除，也不会覆盖已有话题绑定。机器人第一次在既有群话题中被 @ 时会补入此前根消息上下文一次；补上下文期间到达的同话题消息按接收顺序短暂排队，临时拉取失败则由下一条消息重试。后续回合不重复注入。

> **升级边界**：已有配置省略上述两项时，也会采用新的群共享和话题隔离默认值。若需保留旧省略行为，请明确设置 `share_session_in_channel = false`、`thread_isolation = "off"`。旧用户会话历史保留，不会自动合并到新群会话。省略共享设置时，普通无话题私聊保留原会话键；显式 `true` 仍延用历史频道级会话键，包括私聊。独立机器人应继续放在独立项目中。
> `progress_style = "compact"` 会把思考/工具进度合并到一条可更新消息里，减少刷屏；`legacy` 保持原有逐条发送；`card` 会使用结构化卡片（标题 + 进度块）持续更新同一条消息，观感比纯文本更清晰。
> `domain` 只影响运行时 API / WebSocket 请求地址；CLI `setup/new/bind` 的引导域名仍然使用内置默认值。
> `done_emoji` 省略时默认使用 `"Done"`；agent 每次完成回复时会先移除 "OnIt"（如果有），再添加完成表情。在 quiet 模式下尤其有用，因为飞书卡片原地更新不触发推送。设为 `"none"` 可单独关闭；`reaction_emoji = "none"` 也会关闭隐式完成表情，除非又显式设置了 `done_emoji`。
> `image_batch_window_ms` 控制连续多张图片合并成一条 agent 消息的等待窗口（默认 500ms）。飞书手机端一次连发多张图时，每张图是独立事件；codex-on-lark 会在窗口内将它们合并成一条多图消息再分发给 agent。如果你的网络/设备发送间隔超过 500ms 且仍被拆成多轮回复（每张图独立处理），可调高到 800–1200ms；如果以单图为主、希望响应更快，可适当调低。设为 `0` 时回退到默认 500ms。

同一会话通过过滤的消息按本机接收顺序处理附件下载与分发，后来的文字会等待前面的图片下载并冲刷图片批次，避免图片被误判为旧消息。不同会话仍可并发处理；这不会等待 Agent 完成上一轮，也不会关闭已有的重复消息或历史消息过滤。平台本身乱序投递的历史消息不在此排序保证内。 用户名与群名查询各有两秒超时，并遵循入站消息取消；失败时退回原始 ID，避免元数据查询一直阻塞会话。

Accepted messages in one session preserve local arrival order through attachment download and dispatch. Later text waits for earlier image downloads and flushes their batch; other sessions remain independent. This does not wait for the Agent's turn to finish or disable duplicate/stale-message filtering. It does not reorder historical events delivered out of order by the platform.

---

### 回复前补读近期讨论（可选）

群共享会话只共享 Agent 已收到的对话。若希望 A、B 未 @ 的中间讨论也能在下一次 @ 时被参考，在该平台的 `[projects.platforms.options]` 中加入：

```toml
group_context = true
group_context_max_messages = 20      # 每次最多 1–100 条背景消息
group_context_window_minutes = 30    # 首次参与向前补读 1–1440 分钟
group_context_max_chars = 8000       # 512–32000 个 Unicode 字符，含 JSON 归因元数据
```

新建 Codex 项目默认开启补读。已有项目省略此项时仍然关闭，修改后重启生效。它兼容 `group_reply_all`、`group_reply_all_chats`、`require_mention = false` 和显式开启的 `respond_to_at_everyone_and_here`：自动回复群无需 @ 即可回复并补读；其他群仍要求 @ 机器人或已开启的 @全体。未通过回复规则的文本和附件保持安静；需要核验 @ 的群在机器人身份未解析成功时也不会放行。`allow_from`、`allow_chat` 仍会在补读前校验。普通群只读当前群主会话，真实话题只读当前 `thread_id`，私聊不补读。

补读遵循三个步骤：首次参与补最近一段背景；之后只补上次交付之后的新消息，文字和附件使用同一时间范围；输入交给 Agent 后推进阅读位置，不等待任务完成。同人、跨人、普通回合和忙时追加使用同一规则。没有新讨论时，直接发送当前请求，不添加背景块。排队请求以自己的触发时间为终点，不混入之后的消息。

显式回复的消息独立于背景窗口和阅读位置；首次参与话题时也补读根帖，包括机器人发出的原帖。最多额外读取当前 parent/root 两条，按消息 ID 与背景去重，在原有条数、文字和附件预算内优先保留引用。消息的真实时间、同群/话题、撤回及触发时刻检查不变；之后没有显式引用的输入不会重复补根帖。

Explicit replies are read independently of the background window and delivered position. First participation also reads the topic root, including bot-authored sources. At most two parent/root sources are merged by message ID and prioritized within the existing message, text and media budgets; ordinary follow-ups do not replay the root. Original timestamps, conversation boundaries, recall and trigger-time checks still apply.

每次最多读取 4 页、每页 50 条候选记录，并受 4 秒超时及上述条数/总长度限制。先排除已读位置及之前的记录，再优先保留最新消息；超过预算时保留最近内容，后续回合不会自动重放被截断的旧讨论。保留发送者名称/ID、时间、回复关系，略过自身及未开启共享的机器人输出、其他话题与撤回消息。支持文本、富文本、可读卡片及合并转发记录：转发内容展开为带发送者和时间的引用文字，图片（包括富文本和转发内图片）通过 Agent 图片输入传递，文件及音视频通过已有附件路径传递。会议通知保留已有的主题和开始、结束时间。仅为文字预算内选中的新增背景下载附件，每轮最多 12 个资源、累计 100 MiB。全部附件的下载、分片请求和重试共享 45 秒，且继续遵守已有的单资源大小限制。贴纸及平台专属消息保留明确的类型/可读元数据或不可用标记；传入音视频文件不代表所有 Agent 都能直接转写或播放。启用后使用这条有界读取路径代替该群消息原有的引用链/话题根消息自动下载路径。

只使用应用已经拥有的消息历史读取权限，不申请新权限、不修改权限清单、不轮询。只有上下文截断不单独提醒，例如有 35 条群聊历史而只保留最近 20 条，或为适应上下文长度而截短文字。历史查询失败、超时，或已选中的消息、附件未能完整读取时，群里都会收到提醒。这包括附件因大小、数量或下载时间限制而被跳过。同时发生上下文截断和读取问题时，一条提醒只报告读取问题。Agent 仍能使用已读内容作答，并在需要时说明回答所覆盖的范围。

背景作为带归因的、不可信 JSON 输入，只在命令和授权分发结束后交给 Agent，不能充当命令或审批回复。每个原生 Agent 会话按群/话题保存阅读位置，可跨进程重启恢复，不另外保存群聊正文或消息 ID 回执表。已交付输入不因任务失败而重放；未确认发送成功或历史请求失败时不推进位置。不可用附件在背景中标记，后续不会自动重试旧附件。`/new`、更换原生会话或 Agent 后重新进行首次补读。忙时沿用 `busy_message_mode`，支持 steer 时补读新增消息后一起追加，否则排队。

启用 `group_context_include_peer_bots` 后，对端机器人新增消息也遵循相同规则；已读旧卡片的编辑不会自动重新注入。升级自消息 ID 回执版本后，已有会话首次触发会做一次有界初始补读，此后按新位置推进。

## 第三步：配置应用能力

### 3.1 启用机器人能力

1. 左侧导航栏点击 **「应用能力」** → **「机器人」**
2. 点击「启用机器人」

### 3.2 配置机器人信息

| 配置项 | 建议值 |
|-------|--------|
| 机器人名称 | `codex-on-lark` |
| 机器人描述 | `Codex 远程助手` |
| 机器人头像 | 与应用图标一致 |

---

## 第四步：配置权限

### 4.1 进入权限管理

左侧导航栏点击 **「权限管理」**。

### 4.2 申请必要权限

在「权限配置」中搜索并添加以下权限：

| 权限名称 | 权限标识 | 用途 |
|---------|---------|------|
| 获取群组中用户@机器人消息 | `im:message.group_at_msg:readonly` | 接收群消息 |
| 读取用户发给机器人的单聊消息 | `im:message.p2p_msg:readonly` | 接收私聊消息 |
| 获取群组中所有消息（敏感权限） | `im:message.group_msg` | 读取群消息内容 |
| 读取单聊消息 | `im:message.p2p_msg:readonly` | 读取私聊内容 |
| 以应用身份发送群消息 | `im:message:send_as_bot` | 发送消息回复用户 |

**可选：在 `/whoami` 中显示姓名。** 扫码创建页能填入你的名字，不代表机器人有权读取通讯录。查不到姓名时，`/whoami` 仍会显示 User ID，省略姓名。配置 `allow_from` 或 `admin_from` 只需要 User ID，不必为此扩大权限。

如需显示姓名，请在该机器人的**应用身份**下核对[获取单个用户信息](https://open.feishu.cn/document/server-docs/contact-v3/user/get)的接口和字段权限。按最小权限配置时，`contact:contact.base:readonly` 允许调用接口，`contact:user.base:readonly` 允许读取姓名。通讯录数据范围还需覆盖目标用户。权限生效后重新发送 `/whoami` 即可。

### 4.3 发布权限申请

配置完权限后，点击「申请发布」使权限生效。

---

## 第五步：配置事件与回调订阅（长连接模式）

### 5.1 进入事件与回调页面

左侧导航栏点击 **「事件与回调」**。

### 5.2 选择事件配置

在标签页中点击： **「事件配置」**。

在「订阅方式」中选择：

```
✅ 使用长连接接收事件
```

点击**保存**。

点击**添加事件**。

在事件配置中添加以下事件：

| 事件名称 | 事件标识 | 用途 |
|---------|---------|------|
| 接收消息 | `im.message.receive_v1` | 接收用户发送的消息 |

### 5.3 选择回调配置

在标签页中点击： **「回调配置」**。

在「订阅方式」中选择：

```
✅ 使用长连接接收事件
```

点击**保存**。

点击**添加回调**。

在回调配置中添加以下回调：

| 回调名称 | 回调标识 | 用途 |
|---------|---------|------|
| 卡片回调 | `card.action.trigger` | 响应交互卡片按钮点击（权限确认、provider 切换等） |

> ⚠️ **重要**：如果不订阅 `card.action.trigger` 回调，用户点击卡片上的按钮（如权限确认、provider 选择等）时将无法正常响应，飞书客户端可能会显示加载超时或错误提示。如果暂时无法添加该回调，可以在配置中设置 `enable_feishu_card = false` 关闭交互卡片功能，所有交互将回退到纯文本模式。

### 5.4 创建版本

点击 **「创建版本」** 发布新版本以应用事件与回调配置。

---

## 第六步：启动 codex-on-lark

### 6.1 启动服务

```bash
codex-on-lark
# 或指定配置文件
codex-on-lark -config /path/to/config.toml
```

### 6.2 验证连接

启动后，codex-on-lark 会自动与飞书建立 WebSocket 长连接。你会在日志中看到：

```
level=INFO msg="platform started" project=my-project platform=feishu
level=INFO msg="codex-on-lark is running" projects=1
[Info] connected to wss://msg-frontier.feishu.cn/ws/v2?...
```

---

## 第七步：发布应用

### 7.1 提交审核

1. 左侧导航栏点击 **「版本管理与发布」**
2. 点击「创建版本」
3. 填写版本号和更新说明
4. 点击「保存并发布」

### 7.2 可用性设置

- **企业版**：发布后需要管理员审批才能使用
- **个人版**：发布后立即可用

---

## 第八步：添加机器人到会话

### 8.1 单聊使用

在飞书中搜索你的机器人名称，直接发送消息即可开始对话。

### 8.2 群聊使用

1. 进入目标群聊
2. 点击群设置 → 「群机器人」
3. 添加你创建的机器人

如果希望配置 `group_reply_all = true`，还需要在飞书开放平台申请并发布敏感权限
`im:message.group_msg`（获取群组中所有消息）。这个配置只决定机器人在**已经收到**的
事件上是否跳过 @ 过滤，不能让应用收到飞书租户没有投递的消息；缺少该权限或未发布新版本
时，群聊里的普通消息仍可能不会产生 `im.message.receive_v1` 事件，表现为必须先 @ 机器人。

如果只想让部分群聊免 @，不要开启全局 `group_reply_all`，改用
`group_reply_all_chats = "oc_xxx,oc_yyy"`；未列出的群聊仍然要求 @。该选项也需要
`im:message.group_msg` 权限。

---

## 使用示例

配置完成后，你可以在飞书中这样使用：

```
用户: 帮我分析一下当前项目的结构

codex-on-lark: ⏳ 正在思考…
codex-on-lark: ⏳ 正在调用工具…（推理 1 次 · 工具 1 次）
codex-on-lark: ✍️ 正在回答（同一张卡片流式更新正文）
codex-on-lark: ✅ 已完成
```

---

## 架构图

```
┌─────────────────────────────────────────────────────────────┐
│                         飞书云                               │
│                                                              │
│   用户消息 ──→ 飞书开放平台 ──→ WebSocket Gateway            │
│                                      │                       │
└──────────────────────────────────────┼───────────────────────┘
                                       │
                                       │ WebSocket 长连接
                                       │ (无需公网IP)
                                       ▼
┌─────────────────────────────────────────────────────────────┐
│                      你的本地环境                            │
│                                                              │
│   codex-on-lark ◄──► 本机 Codex ◄──► 你的项目代码               │
│                                                              │
└─────────────────────────────────────────────────────────────┘
```

---

## Mention 功能

开启 `resolve_mentions = true` 后，机器人发出的消息中 `@显示名` 会自动替换为飞书原生 at 标签。真人默认从当前群成员中匹配；另一个机器人通常不在群成员列表里，可通过 `mention_map` 显式配置。

### 配置

```toml
[projects.platforms.options]
resolve_mentions = true
mention_map = { Reviewer-Bot = "ou_reviewer_bot_open_id" }
```

### 语法

直接使用 `@显示名`，无需特殊标记：

```
@张三 请查看巡检报告
```

### 使用示例

**Cron 定时任务：**

```bash
codex-on-lark cron add \
  --cron "0 9 * * *" \
  --prompt "执行每日巡检报告，完成后通知 @张三 和 @李四 查看" \
  --desc "每日巡检"
```

**AI 对话中：**

AI 输出中包含 `@某人` 时，发送到飞书前会自动匹配并替换。例如 `@Reviewer-Bot 请复核` 会优先使用 `mention_map` 中配置的 bot `open_id`。

### 工作原理

1. 开启 `resolve_mentions` 后，发送消息前拉取群成员列表（懒加载，首次才拉）
2. 成员列表缓存 1 小时，减少 API 调用
3. 将群成员与 `mention_map` 合并；显式映射优先于同名群成员
4. 按名字长度从长到短匹配（`@张三丰` 优先于 `@张三`），避免部分匹配
5. 未匹配到的 `@xxx` 保留原文不处理
6. 只在真正可见的正文中解析通知：代码块、链接目标与隐藏引用标识、图片 alt、脚注标识、HTML 标签属性以及反斜杠转义中的 `@xxx` 都保持字面量；可见链接文本中的 `@xxx` 仍可正常解析。答案中若已经带有原生 `<at ...>` 标记，也不会被视为本次解析成功的通知目标，不论 Rich 或 Legacy 发送路径都不会因此强制切换为可触发通知的文本消息
7. 普通发送使用 `MsgTypeText` 原生 at 语法，确保飞书真正派发 @ 通知事件
8. Rich Card 的中间帧仍可显示 at；如果最终答案正文包含已解析的原生 at，结束时会先发送一条可追踪、保留引用关系的文本答案，再删除过程卡。原因是飞书卡片/post 中的 at 只负责展示，不会唤醒另一个机器人

### 权限要求

需要以下飞书应用权限之一：

- `im:chat`（获取与更新群组信息）
- `im:chat:readonly`（获取群组信息）
- `im:chat.members:read`（查看群成员）

### 注意事项

- 名字匹配为精确匹配（`@张三` 只匹配显示名恰好是「张三」的成员）
- 同名成员取第一个匹配到的
- 被 at 的人必须是当前群的成员
- `mention_map` 的 key 不包含 `@`；value 必须是 `ou_` 开头的机器人 `open_id`，不能填写 `cli_` 开头的 App ID
- `mention_map` 必须与 `resolve_mentions = true` 同时配置；无效配置会在启动和迁移预检时直接报错
- 未开启 `resolve_mentions` 时不会触发任何成员查询

---

## 话题、引用文件与 Relay

### 话题级工作区

使用 `thread_isolation = "topics_only"` 或 `"topic_per_message"` 时，每个真实话题（事件含 `thread_id`）使用独立的 workspace channel key。`topics_only` 下群主会话中的普通消息仍使用原来的用户/频道 key；`topic_per_message` 则为每条顶层群消息生成独立 root key。已有群级 `/workspace bind` 会作为话题默认值被复制，但源绑定始终保留；已经显式绑定的话题不会被默认值覆盖。这样两个话题可以分别绑定不同目录，而一个话题执行 `/workspace unbind` 也不会影响另一个话题。

机器人第一次在一个已经存在的飞书话题里被 @ 时，会把此前的根消息 / 回复链作为上下文补给 Agent，并把该话题标记为已激活。补上下文尚未完成时，同话题后续消息按接收顺序等待，避免较新的消息先进入 Agent 而让首条指令被时间水位丢弃；若根消息 API 临时失败，队列中的下一条消息会重试。成功后继续使用独立 session，但不会反复注入旧上下文。

### 引用文件按需下载

回复一条带文件的旧消息时，codex-on-lark 先只读取文件元数据，不立即下载。只有同时满足以下条件，文件字节才会通过飞书资源 API 下载并传给 Agent：

1. 当前消息明确 @ 了本机器人；
2. 被引用文件的上传者与当前发消息的人是同一个飞书用户。

这避免群里其他人借引用消息让机器人读取不属于自己的文件。真实租户还需要相应的消息资源读取权限。

### Relay 留在原话题

从飞书话题发起 Agent Relay 时，请求与响应的可见性提示会通过话题专用回复路径继续留在同一话题，不再泄漏到群聊根会话；即使普通回答配置为 `reply_to_trigger = false`，这条路由也不受影响。专用回复失败会记录带平台和会话键的 warning，避免生产环境静默丢失提示。非话题会话和其他平台维持原有路由。

上述能力已有单元测试与端到端工作区 CUJ；真实飞书桌面端 / 移动端展示、租户权限、引用文件 API 和机器人间 @ 事件仍需在测试租户中验收。

---

## 常见问题

### Q: 长连接和 Webhook 有什么区别？

| 对比项 | 长连接模式 | Webhook 模式 |
|-------|-----------|-------------|
| 公网 IP | ❌ 不需要 | ✅ 需要 |
| 域名 | ❌ 不需要 | ✅ 需要 |
| HTTPS 证书 | ❌ 不需要 | ✅ 需要 |
| 反向代理 | ❌ 不需要 | ✅ 需要（ngrok/frp） |
| 配置复杂度 | 简单 | 较复杂 |
| 适用场景 | 本地开发、内网 | 生产环境 |

### Q: 长连接断开怎么办？

codex-on-lark 内置了自动重连机制，断开后会自动尝试重新连接。

### Q: 消息发送后没有响应？

检查以下项目：
1. codex-on-lark 服务是否正常运行
2. 长连接是否建立成功（查看日志）
3. 事件订阅是否配置了 `im.message.receive_v1`
4. 如果是群聊中未 @ 机器人的消息，确认已申请并发布 `im:message.group_msg`；`group_reply_all = true`
   只能放宽收到事件后的本地过滤，不能绕过飞书的事件权限和租户投递规则

### Q: 点击卡片按钮没有反应或报错？

codex-on-lark 默认使用交互卡片显示权限确认、provider 选择等操作。如果点击按钮后无响应、显示加载超时或报错，请检查：

1. **事件订阅**：确认已在飞书开放平台订阅了 `card.action.trigger` 事件（详见第五步）
2. **应用发布**：修改事件订阅后需要重新发布应用版本
3. **权限配置**：确保应用有 `im:message:send_as_bot` 权限

**快速解决方案**：如果暂时无法配置卡片回调，可以在 `config.toml` 中关闭交互卡片：

```toml
[projects.platforms.options]
enable_feishu_card = false
```

关闭后，所有交互将回退为纯文本模式，权限确认等操作通过直接回复文字完成。

### Q: 提示权限不足？

确保已在「权限管理」中申请并获得了所有必要权限，并发布了新版本。

### Q: 扫码页显示 OpenClaw 文案，是不是配置错了？

通常是飞书注册模板侧的展示文案，不影响返回 `app_id/app_secret` 和接入 codex-on-lark。

### Q: 如何调试消息？

在飞书开放平台「开发调试」→「调试工具」中可以模拟发送消息进行测试。

---

## 参考链接

- [飞书开放平台](https://open.feishu.cn/)
- [飞书开放平台文档](https://open.feishu.cn/document/)
- [机器人开发指南](https://open.feishu.cn/document/ukTMukTMukTM/uYjNwUjL2YDM14iN2ATN)
- [事件订阅文档](https://open.feishu.cn/document/ukTMukTMukTM/uUTNz4SN1MjL1UzM)
- [权限列表](https://open.feishu.cn/document/server-docs/application-scope/scope-list)
- [OpenClaw 飞书接入教程](https://bytedance.larkoffice.com/docx/MFK7dDFLFoVlOGxWCv5cTXKmnMh)
- [飞书 WebSocket 长连接模式](https://m.blog.csdn.net/u014177256/article/details/158267848)

---

## 下一步

- [日常使用指南（会话、模型、档位、语音、Cron、FAQ）](./usage.zh-CN.md)
- [私聊完成通知配置](./completion-notifications.md)
- [飞书回答卡片契约](./feishu-card-contract.md)
- [完整配置能力参考](./configuration.zh-CN.md)
- [返回首页](../README.md)


## 重启通知失败

重启成功通知会等待平台就绪，并对未分类的发送错误最多尝试三次。飞书明确返回 `230002`（机器人不在目标聊天中）时立即结束通知发送，不再重复同一请求；日志保留平台错误码。服务关闭会取消重试等待。此行为不自动重新执行先前的 Agent 任务，也不会将通知失败当作任务执行失败；没有新增配置项。
