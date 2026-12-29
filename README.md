<p align="center"><img src="docs/images/codex-on-lark.png" width="112" alt="Codex on Lark" /></p>

<h1 align="center"><a href="https://codex-on-lark.timmyagentic.si/">Codex on Lark</a></h1>

<p align="center">
  通过飞书或 Lark 远程使用你电脑上的 Codex。<br>
  支持实时进度卡片、独立话题会话、执行中追加指令和交互式审批。
</p>

<p align="center">原名 CC Connect Next。已有用户可沿用原命令升级，保留配置和会话。独立社区项目，非 OpenAI 或飞书 / Lark 官方产品。</p>

<p align="center">
  <a href="https://github.com/timmyagentic/codex-on-lark/releases/latest"><img alt="GitHub 稳定版" src="https://img.shields.io/github/v/release/timmyagentic/codex-on-lark?logo=github&amp;label=release&amp;color=1649df"></a>
  <a href="INSTALL.md#2-install"><img alt="npm 版本" src="https://img.shields.io/npm/v/codex-on-lark?logo=npm&amp;logoColor=white&amp;color=cb3837"></a>
  <a href="LICENSE"><img alt="MIT 许可证" src="https://img.shields.io/badge/MIT-247351"></a>
</p>

<p align="center">
  <strong><a href="#快速开始">开始使用</a></strong> ·
  <a href="#功能演示">演示</a> ·
  <a href="docs/usage.zh-CN.md">日常使用</a> ·
  <a href="#高级参考与文档">高级参考</a> ·
  <a href="#从-cc-connect-迁移">迁移</a> ·
  <a href="README.en.md">English</a>
</p>

## 核心功能

- **专注 Codex + 飞书 / Lark**：支持国内飞书（`feishu`）与国际 Lark（`lark`）双域、Codex `app_server` 与 `exec` 双后端、多项目与多机器人、多模型与 Provider、语音与定时任务。
- **执行中追加指令**：Codex `app_server` 通过原生 `turn/steer` 将补充要求并入当前回合；原卡片冻结保留已有内容，后续进度和结果转到最新消息下方。切换到 `exec` 后端或显式换档时按队列顺序处理。[并入与排队规则](docs/usage.zh-CN.md#忙时消息排队-vs-并入steer)
- **飞书原生卡片**：在同一张引用卡片中原位更新执行状态、匿名推理/工具次数与流式回答，隐藏中间推理文本与工具参数。[卡片显示规则](docs/feishu-card-contract.md)
- **话题隔离与群聊补读**：每个飞书真实话题对应独立的 Codex 会话，启用[多工作区模式](docs/usage.zh-CN.md#多工作区模式)后还可分别绑定本地目录；引用群消息并 @ 机器人时，开启[群聊补读](docs/feishu.md#回复前补读近期讨论可选)会自动带上当前群或话题的近期讨论。
- **聊天内审批与完成通知**：在飞书中直接批准或拒绝 Codex 授权请求；启用[私聊完成通知](docs/completion-notifications.md)后，由处理该任务的同一机器人向发起人私聊发送摘要与原会话链接。

## 快速开始

**从 CC Connect Next 升级**　稳定通道用 `cc-connect-next update`，Beta 通道用 `cc-connect-next update beta`。等任务结束后运行 `cc-connect-next daemon restart`。无需重复扫码或迁移机器人。Mac 首次运行会集中介绍可选权限，普通聊天可以跳过。[查看升级和授权说明](docs/getting-started.zh-CN.md#macos-权限与旧版升级)

在 Mac 上，先打开 **Codex 客户端或 ChatGPT 中的 Codex** 并登录。兼容的客户端自带 Codex，**无需另装 Codex CLI**。Linux 和 Windows 用户请安装并登录 Codex CLI。

本源码版在 Mac 上默认优先使用客户端。v0.4.0 和 v0.5.0-beta.1 至 beta.4 仍会先查找 `PATH` 中的 `codex`，找不到时再检查 `/Applications` 下的客户端。

以下安装方式需要 Node.js 和 npm。飞书 / Lark 通过长连接接入，无需公网 IP 或反向代理。

新包目前默认安装 **v0.5 测试版**。需要 v0.4.0 稳定版时，请用[原包及对应安装说明](https://github.com/timmyagentic/codex-on-lark/blob/v0.4.0/INSTALL.md)。

在项目目录执行以下两条命令，用飞书或 Lark 扫码完成接入：

```bash
npm install -g codex-on-lark
codex-on-lark feishu setup
```

看到后台连接就绪后，打开终端输出的机器人私聊链接，直接发一条真实任务即可开始：

```text
看看这个项目的登录流程，找出相关代码
```

<a id="首次安装交给-agent-执行"></a>
<details>
<summary><strong>交给编程 Agent 执行</strong> · 展开复制提示词</summary>

```text
请把当前项目的 Codex 接入飞书或 Lark。保留已有机器人、服务和登录。macOS 优先复用桌面客户端，不要另装 Codex CLI。

首次安装用 npm install -g codex-on-lark，在项目目录运行 codex-on-lark feishu setup --lark-cli。保留 Full Access 默认值，展示二维码等我扫码，别输出密钥。预检并复用或安装官方 lark-cli（含内置 Skills，仅装 CLI 不装全局 Skills 副本），为当前机器人绑定独立 bot profile，仅用已有权限，保留个人默认身份。

若旧版未自动启动且无冲突，请启动后台服务。核对项目和飞书连接，就绪后给我私聊链接，第一条消息我直接发任务。
```
</details>

<details>
<summary><strong>发布通道（稳定版 / Beta）与版本回退</strong></summary>

- 默认 `npm install -g codex-on-lark` 跟随 npm 的 latest 标签。要指定 Beta 通道，可用 `npm install -g codex-on-lark@beta`。
- 需要其他旧适配器的用户请停留在 v0.4 稳定系列；从 Beta 回退到指定稳定版本需显式安装目标版本号并重启服务（`/upgrade stable` 不会自动降级）。具体命令见[安装与运维手册](INSTALL.md#2-install)。
</details>

- **配置完成不等于已接通**：保存配置后请用 `codex-on-lark daemon status` 与 `codex-on-lark doctor` 核对状态，并以飞书里收到真实任务答复作为最终验证。
- **中断恢复**：扫码保存后若首次启动中断，回到原项目目录重跑 `codex-on-lark feishu setup` 即可继续，无需重新扫码。
- **新增机器人 vs 换绑**：可通过 CLI `codex-on-lark feishu add --project <项目名>` 或 Web 管理台「**项目详情 → 添加平台**」（Web 安全追加自 `v0.5.0-beta.1` 起）为已有项目安全追加第二个飞书 / Lark 机器人；使用 v0.4 稳定版时请先备份 `config.toml` 并手工新增一块独立的 `[[projects.platforms]]`（避免旧版扫码覆盖已有绑定）。`feishu new` 遇到已绑定目标会拒绝覆盖；显式换绑或轮换凭证请使用 `feishu bind`。[多机器人版本边界](INSTALL.md#4-configure-feishu)

[首次安装说明](docs/getting-started.zh-CN.md) · [完整安装与运维手册](INSTALL.md) · [飞书 / Lark 接入指南](docs/feishu.md)

### 常用聊天命令

| 命令 | 功能 |
| --- | --- |
| `/new` | 新建会话 |
| `/list`、`/switch <id>` | 列出会话或恢复指定会话 |
| `/model`、`/reasoning`、`/mode` | 查看或切换模型、推理强度、权限模式 |
| `/fast <任务>`、`/quality <任务>` | 单回合切换快速或高质量档位 |
| `/stop` | 停止当前任务 |

## 功能演示

### 任务执行与结果回传

飞书机器人将消息转交给本机的 Codex，并在原会话中返回执行结果。下方录屏使用了已授权的网页检索和飞书文档工具。

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-complete.mp4"><img src="docs/images/feishu-report.gif" width="450" alt="从飞书发起任务，查看执行状态并打开结果文档"></a>
</p>

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-complete.mp4">完整录屏</a> · <a href="https://codex-on-lark.timmyagentic.si/assets/reading-report.pdf">示例输出（PDF）</a>
</p>

### 实时卡片与话题隔离

**实时卡片**显示运行状态和回答，隐藏中间推理和工具参数。**话题隔离**让同一话题内的追问沿用已有上下文，其他话题使用独立会话。

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-reply.mp4"><img src="docs/images/feishu-reply.gif" width="332" alt="飞书原生卡片实时更新执行进度"></a>
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-topic.mp4"><img src="docs/images/feishu-topic.gif" width="308" alt="同一话题内的多轮对话"></a>
</p>

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-reply.mp4">实时进度卡片</a> · <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-topic.mp4">话题内多轮对话</a>
</p>

### 追加指令与消息引用

**追加指令**生效后，进度和最终回复转到最新消息下方。**消息引用**可将指定群消息作为任务输入。开启[群聊补读](docs/feishu.md#回复前补读近期讨论可选)后，Agent 还能读取当前群或话题的近期讨论。

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-steer.mp4"><img src="docs/images/feishu-steer.gif" width="332" alt="执行中追加指令，回复跟随最新消息"></a>
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-group.mp4"><img src="docs/images/feishu-group.gif" width="294" alt="引用群消息作为任务输入"></a>
</p>

<p align="center">
  <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-steer.mp4">执行中追加指令</a> · <a href="https://codex-on-lark.timmyagentic.si/assets/feishu-annual-group.mp4">引用群消息</a>
</p>

## 从 CC Connect 迁移

Codex on Lark 拥有独立的命令（`codex-on-lark`）、服务和 `~/.codex-on-lark` 数据目录。可以直接复用原有飞书机器人，先只读预览再决定切换：

```bash
codex-on-lark migrate --dry-run
codex-on-lark migrate --switch
```

`migrate --switch` 停止并禁用原服务后再启动 Codex on Lark，不删除官方二进制和数据，支持随时回退。v0.5 起仅编译 Codex 与飞书 / Lark 适配器，若原配置包含其他适配器，迁移预检会在写入前拒绝；这类配置请留在 v0.4 稳定系列或先清理无关项目。

[与官方 CC Connect 的差异](docs/coming-from-cc-connect.zh-CN.md) · [版本兼容矩阵](docs/migration-compatibility.md) · [完整迁移与回滚指南](docs/migration.zh-CN.md)

## 访问权限与数据流

- **Full Access 权限边界**：通过 `feishu setup` 新建的 Codex 项目默认写入 `mode = "yolo"`（Full Access），允许 Codex 执行命令、访问网络以及读取或修改项目目录之外的文件（受操作系统权限及 macOS 个人目录保护约束）。手写配置省略 `mode` 时回落到 `suggest`；需要更严格限制时可在聊天中使用 `/mode` 切换。
- **群聊范围**：入群前核对 `allow_from`（谁能发起任务）、`allow_chat`（允许哪些群）、`group_reply_all`（是否需要 @）和 `group_context`（是否补读近期讨论）。新建 Codex 项目默认要求群内 @ 机器人并开启近期讨论补读；若 `allow_from = "*"`，只把机器人加入可信的群。[飞书接入与群聊范围](docs/feishu.md)
- **数据流与隐私**：Codex 在本机工作区执行，模型请求发往你配置的服务商；飞书会收到消息和最终回复（含回复中引用的代码）。原生卡片仅展示进度计数，隐藏中间推理和工具参数；macOS 上受支持的本地 Codex 会话默认启用个人目录保护。[权限模式](docs/usage.zh-CN.md#权限模式) · [卡片隐私边界](docs/feishu-card-contract.md#privacy-boundary) · [macOS 隐私说明](docs/macos-privacy.md)

## 高级参考与文档

| 阶段 | 文档入口 |
| --- | --- |
| 开始使用 | [首次安装说明](docs/getting-started.zh-CN.md) · [安装与运维手册](INSTALL.md) · [飞书 / Lark 接入指南](docs/feishu.md) · [从 CC Connect 迁移](docs/migration.zh-CN.md) |
| 日常使用 | [使用指南（会话、模型、档位、语音、Cron、FAQ）](docs/usage.zh-CN.md) · [私聊完成通知](docs/completion-notifications.md) · [聊天内更新体验](docs/update-experience.md) |
| 高级参考 | [精简配置示例](config.example.toml) · [完整配置参考（自动生成）](docs/configuration.zh-CN.md) · [Web 管理后台](docs/usage.zh-CN.md#web-管理后台beta) · [能力查询 Manifest](docs/agent-capability-manifest.zh-CN.md) · [管理 API](docs/management-api.zh-CN.md) · [Bridge 协议](docs/bridge-protocol.zh-CN.md) |

直接通过 CLI 查询当前版本支持的所有配置项，无需翻阅完整文档：

```bash
codex-on-lark config capabilities --search "群聊补读"
```

## 社区与归属

[版本记录](https://github.com/timmyagentic/codex-on-lark/releases) · [提问与交流](https://github.com/timmyagentic/codex-on-lark/discussions) · [报告问题](https://github.com/timmyagentic/codex-on-lark/issues/new/choose) · [贡献指南](CONTRIBUTING.md#为-codex-on-lark-做贡献) · [开发与测试](AGENTS.md)

Codex on Lark（原 CC Connect Next）从 [CC Connect](https://github.com/chenhg5/cc-connect) v1.4.1 派生，独立维护，保留完整 Git 历史。感谢 [@chenhg5](https://github.com/chenhg5) 和所有上游贡献者。[上游改动审计](docs/upstream-v1.5.0-beta.3-audit.md) · [归属声明](NOTICE) · [MIT 许可证](LICENSE)
