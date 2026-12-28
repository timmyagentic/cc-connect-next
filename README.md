<h1 align="center"><a href="https://codex-on-lark.timmyagentic.si/">Codex on Lark</a></h1>

<p align="center">
  通过飞书远程使用你电脑上的 Codex。<br>
  支持实时进度卡片、独立话题会话、执行中追加指令和交互式审批。
</p>

<p align="center">原名 CC Connect Next。已有用户可沿用原命令升级，保留配置和会话。独立社区项目，非 OpenAI 或飞书 / Lark 官方产品。</p>

<p align="center">
  <a href="https://github.com/timmyagentic/codex-on-lark/releases/latest"><img alt="GitHub 稳定版" src="https://img.shields.io/github/v/release/timmyagentic/codex-on-lark?logo=github&amp;label=release&amp;color=1649df"></a>
  <a href="INSTALL.md#2-install"><img alt="npm 版本" src="https://img.shields.io/npm/v/codex-on-lark?logo=npm&amp;logoColor=white&amp;color=cb3837"></a>
  <a href="LICENSE"><img alt="MIT 许可证" src="https://img.shields.io/badge/MIT-247351"></a>
</p>

<p align="center">
  <strong><a href="#快速开始">快速开始</a></strong> ·
  <a href="#功能演示">演示</a> ·
  <a href="docs/usage.zh-CN.md">文档</a> ·
  <a href="#从-cc-connect-迁移">迁移</a> ·
  <a href="README.en.md">English</a>
</p>

## 核心功能

- **执行中追加指令**时，Codex app-server 通过 `turn/steer` 将补充要求并入当前任务。原卡片保留已有内容，后续进度和结果显示在最新消息下方。[并入与排队规则](docs/usage.zh-CN.md#忙时消息排队-vs-并入steer)
- **飞书原生卡片**实时更新 Codex 的执行状态、工具调用次数和流式回答，隐藏中间推理和工具参数。[卡片显示规则](docs/feishu-card-contract.md)
- **每个飞书话题对应独立的 Codex 会话**，在原话题追问即可延续上下文。启用[多工作区模式](docs/usage.zh-CN.md#多工作区模式)后还可分别绑定本地项目目录。
- **引用群消息**并 @ 机器人，Codex 就能针对原文回答。开启[群聊补读](docs/feishu.md#回复前补读近期讨论可选)后，还会带上当前群或话题的近期讨论。
- **在飞书中审批操作**，直接允许或拒绝 Codex 发起的授权请求。启用[私聊完成通知](docs/completion-notifications.md)后，机器人会向任务发起人发送摘要和原会话链接。

## 快速开始

飞书 / Lark 通过长连接接入，无需公网 IP 或反向代理。先在本机安装并登录 Codex CLI，准备 Node.js 和 npm。支持 macOS、Linux 和 Windows。[其他安装方式](INSTALL.md) · [从 CC Connect 迁移](#从-cc-connect-迁移)

<a id="首次安装交给-agent-执行"></a>
<details>
<summary><strong>通过编程 Agent 安装</strong></summary>

```text
请把当前项目的 Codex 接入飞书或 Lark。保留已有机器人、服务和登录。

首次安装用 npm install -g codex-on-lark@latest，在项目目录运行 codex-on-lark feishu setup。保留 Full Access 默认值，展示二维码等我扫码，别输出密钥。复用或安装 lark-cli，仅用已有权限，保留默认身份。工具不可用时继续接通聊天。

若旧版未自动启动且无冲突，请启动后台服务。核对项目和飞书连接，就绪后给我私聊链接，第一条消息我直接发任务。
```
</details>

### 自己安装

在当前项目目录执行以下命令，用飞书或 Lark 扫码。

```bash
npm install -g codex-on-lark@latest
codex-on-lark feishu setup
```

**从 CC Connect Next 升级**　请用原来的 `cc-connect-next update`，等任务结束后用原命令重启服务。无需重复扫码或迁移机器人。Mac 首次运行会集中介绍可选权限，普通聊天可以跳过。[查看升级和授权说明](docs/getting-started.zh-CN.md#macos-权限与旧版升级)

首次接入会检查 Codex 登录状态并启动后台服务。连接就绪后打开私聊链接，直接发第一条任务，例如「看看这个项目的登录流程，找出相关代码」。

新项目默认使用 **Full Access**。当飞书确认应用仅扫码人可见且机器人未被其他项目复用时，群成员 @ 它也能发起任务，近期讨论会随问题发给模型。只加入可信的群。[首次安装和旧版兼容](docs/getting-started.zh-CN.md) · [飞书接入说明](docs/feishu.md)

### 常用聊天命令

| 命令 | 功能 |
| --- | --- |
| `/new` | 新建会话 |
| `/list`、`/switch <id>` | 列出会话或恢复指定会话 |
| `/model`、`/mode` | 查看或切换模型、权限模式 |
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

<a id="-支持的-agent-与平台"></a>

## 兼容性

- **编程工具**包括 Claude Code、Gemini CLI、Cursor 和 OpenCode 等。[适配器配置](docs/configuration.zh-CN.md)
- **聊天平台**包括 [Telegram](docs/telegram.md)、[Slack](docs/slack.md)、[Discord](docs/discord.md) 和[企业微信](docs/wecom.md)等。[各平台接入指南](docs/)

卡片、审批和中途补充取决于平台与后端。Codex `exec` 等不支持原生并入的后端会把忙时消息放进[队列](docs/usage.zh-CN.md#忙时消息排队-vs-并入steer)。

## 从 CC Connect 迁移

Codex on Lark 有独立的命令、服务和 `~/.codex-on-lark` 数据目录。可以复用原有机器人，先预览迁移计划。

```bash
codex-on-lark migrate --dry-run
```

[对比两个项目](docs/coming-from-cc-connect.zh-CN.md) · [检查版本兼容性](docs/migration-compatibility.md) · [迁移与回滚](docs/migration.zh-CN.md)。只有决定切换时才执行 `migrate --switch`，它会停止并禁用原服务，再启动 Codex on Lark。

## 访问权限与数据流

加入群聊前，核对 `allow_from`（谁能发起任务）、`group_reply_all`（是否需要 @）和 `group_context`（是否补读近期讨论）。新建 Codex 项目默认要求群聊 @ 机器人，并开启近期讨论补读。若 `allow_from = "*"`，不要把机器人加入不受信任的群。[飞书接入与群聊范围](docs/feishu.md)

Codex 在本机工作区执行，模型请求发往你配置的服务商。飞书会收到消息和最终回复，包括回复中引用的代码。原生回答卡片显示进度计数，隐藏中间推理和工具参数。[权限模式](docs/usage.zh-CN.md#权限模式) · [卡片隐私边界](docs/feishu-card-contract.md#privacy-boundary)

## 文档与社区

| 用途 | 从这里开始 |
| --- | --- |
| 日常 | [会话和模型](docs/usage.zh-CN.md) · [定时任务与速度档位](docs/usage.zh-CN.md#定时任务-cron) · [私聊完成通知](docs/completion-notifications.md) |
| 管理 | [配置参考](docs/configuration.zh-CN.md) · [Web 管理后台（Beta）](docs/usage.zh-CN.md#web-管理后台beta) · [版本记录](https://github.com/timmyagentic/codex-on-lark/releases) |
| 集成 | [能力查询](docs/agent-capability-manifest.zh-CN.md) · [管理 API](docs/management-api.zh-CN.md) · [Bridge 协议](docs/bridge-protocol.zh-CN.md) · [反馈与更新](docs/agent-app-features.zh-CN.md) |

[提问与交流](https://github.com/timmyagentic/codex-on-lark/discussions) · [报告问题](https://github.com/timmyagentic/codex-on-lark/issues/new/choose) · [贡献指南](CONTRIBUTING.md#为-codex-on-lark-做贡献) · [开发与测试](AGENTS.md)

Codex on Lark（原 CC Connect Next）从 [CC Connect](https://github.com/chenhg5/cc-connect) v1.4.1 派生，独立维护，保留完整 Git 历史。感谢 [@chenhg5](https://github.com/chenhg5) 和所有上游贡献者。[上游改动审计](docs/upstream-v1.5.0-beta.3-audit.md) · [归属声明](NOTICE) · [MIT 许可证](LICENSE)
