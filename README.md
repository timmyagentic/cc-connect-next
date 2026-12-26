<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/"><img src="docs/images/cc-connect-next.png" width="100%" alt="CC Connect Next"></a>
</p>

<h1 align="center">在飞书里用 Codex</h1>

<p align="center">
  群里 @ 它，或者直接私聊。电脑上的 Codex 接手任务，进度和结果发回飞书或 Lark。
</p>

<p align="center">
  <a href="https://github.com/timmyagentic/cc-connect-next/releases/latest"><img alt="GitHub 稳定版" src="https://img.shields.io/github/v/release/timmyagentic/cc-connect-next?logo=github&amp;label=release&amp;color=1649df"></a>
  <a href="INSTALL.md#2-install"><img alt="npm 版本" src="https://img.shields.io/npm/v/cc-connect-next?logo=npm&amp;logoColor=white&amp;color=cb3837"></a>
  <a href="LICENSE"><img alt="MIT 许可证" src="https://img.shields.io/badge/MIT-247351"></a>
</p>

<p align="center">
  <strong><a href="#快速开始">快速开始</a></strong> ·
  <a href="https://cc-connect-next.timmyagentic.si/">官网</a> ·
  <a href="docs/usage.zh-CN.md">文档</a> ·
  <a href="#从-cc-connect-迁移">迁移</a> ·
  <a href="README.en.md">English</a>
</p>

## 读书年报的分享图，别家怎么做的？

> 下午要跟设计过方案。能帮我找几张去年的分享图，看看哪些地方值得借鉴吗？

同事在飞书里问你。你把这件事交给电脑上的 Codex，再加一句「带上截图和原文链接，整理成飞书文档，只发我」。

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-complete.mp4"><img src="docs/images/feishu-report.gif" width="450" alt="飞书私聊里发起调研，查看进度，再点开返回的飞书文档"></a>
</p>

[打开 Codex 发回的调研文档 ↗](https://cc-connect-next.timmyagentic.si/assets/reading-report.pdf) · [看完整录屏](https://cc-connect-next.timmyagentic.si/assets/feishu-annual-complete.mp4)

四张分享图，来自 Goodreads、豆瓣和微信读书。翻到豆瓣的书封墙，你有了新的问题。

### 一张图里，放几本书才不挤？

这次调研调用了 101 次工具，进度一直在同一张飞书卡片上更新。文档发回来后，在原话题里接着问「那放几本才不挤？」Codex 建议最多三本。

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-reply.mp4"><img src="docs/images/feishu-reply.gif" width="332" alt="同一张卡片更新进度，最终附上文档"></a>
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-topic.mp4"><img src="docs/images/feishu-topic.gif" width="332" alt="在原话题追问，Codex 建议最多放三本"></a>
</p>

<p align="center"><a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-reply.mp4">看卡片更新</a> · <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-topic.mp4">看话题追问</a></p>

### “也带上只读了一本的情况。”

Codex 正在算三本书横排的尺寸。你想起有些人只读了一本，就在飞书里补了上面这句。[这条消息并入了当前任务](docs/usage.zh-CN.md#忙时消息排队-vs-并入steer)。同一份答复里，三本横排，一本居中。

尺寸定了，群里又有人提了个标题「这一年，为玫瑰停留」。引用那条消息，@ Codex 改成第一人称。它回了「这一年，**我**为玫瑰停留」。

<p align="center">
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-steer.mp4"><img src="docs/images/feishu-steer.gif" width="332" alt="任务进行中补充单本需求，Codex 给出两种尺寸"></a>
  <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-group.mp4"><img src="docs/images/feishu-group.gif" width="332" alt="引用群里的标题，改为这一年，我为玫瑰停留"></a>
</p>

<p align="center"><a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-steer.mp4">看中途补充</a> · <a href="https://cc-connect-next.timmyagentic.si/assets/feishu-annual-group.mp4">看群聊引用</a> · <a href="docs/feishu.md#回复前补读近期讨论可选">配置群聊补读</a></p>

这次录屏用到了已授权的网页检索和飞书文档工具。只想先聊几句，接通本机 Codex 和机器人就行。飞书长连接无需公网 IP。

## 快速开始

先在电脑上登录 Codex CLI。以下用 Node.js 和 npm 安装稳定版，命令使用 macOS / Linux 路径。Windows 请用配置文件的绝对路径。[其他安装方式](INSTALL.md) · [已有 CC Connect](#从-cc-connect-迁移)

<a id="首次安装交给-agent-执行"></a>
<details>
<summary><strong>让编程 Agent 帮我安装</strong> · 展开复制提示词</summary>

```text
在当前项目安装 cc-connect-next 稳定版，让我能从飞书或 Lark 私聊本机 Codex。
先读 https://github.com/timmyagentic/cc-connect-next/blob/main/docs/getting-started.zh-CN.md
检查现有安装、配置和服务，保留已有内容，不迁移或换绑。由我登录和扫码。
用当前项目的绝对路径，采用 Codex app_server、stdio 和 suggest。只做基本聊天，
跳过 lark-cli。启动前确认机器人只对我开放，核对 allow_from，未确认就停在这一步。
引导我私聊测试 /version、/whoami 和一次项目提问，再问我是否装后台服务。
报告版本、配置路径和验证结果，未收到真实回复的环节标为 UNVERIFIED。
```

</details>

### 1. 安装并生成配置

```bash
npm install -g cc-connect-next@latest
cc-connect-next --config ~/.cc-connect-next/config.toml
```

首次运行会生成 `~/.cc-connect-next/config.toml`。打开文件，在 `[projects.agent.options]` 下把 `work_dir` 换成项目的绝对路径。第一次试用建议设 `mode = "suggest"`，保留 `app_server` 和 `stdio`。如果模板里是 `yolo`，它会跳过审批和沙箱限制。

### 2. 扫码创建机器人

```bash
cc-connect-next feishu setup --config ~/.cc-connect-next/config.toml --recommended --no-lark-cli --set-allow-from-empty
```

用飞书或 Lark 扫码。**启动前**检查应用可用范围和 `[projects.platforms.options]` 下的 `allow_from`，只允许自己在这个应用里的 `open_id`。如未自动填入，先按[飞书指南](docs/feishu.md)核对身份和权限。首次测试先用私聊。

### 3. 验证第一条回复

```bash
cc-connect-next doctor --config ~/.cc-connect-next/config.toml
cc-connect-next --config ~/.cc-connect-next/config.toml
```

保持终端运行，在机器人私聊里分别发 `/version` 和 `/whoami`，然后问它一句。

> 读一下这个项目的 README，告诉我在本地怎么跑测试。先别改文件。

前两条命令能查版本和身份。收到符合这个仓库的回答，才说明消息已到达本地 Codex。想让它常驻运行，先按 Ctrl+C 停止前台进程，再[安装后台服务](docs/usage.zh-CN.md#守护进程模式)并复测。

<a id="-支持的-agent-与平台"></a>

## 换一个 Agent 或聊天平台

CC Connect Next 也能连接 Claude Code、Gemini CLI、Cursor 和 OpenCode 等本机 Agent。平台接入见 [飞书 / Lark](docs/feishu.md)、[Telegram](docs/telegram.md)、[Slack](docs/slack.md)、[Discord](docs/discord.md)、[企业微信](docs/wecom.md) 和[更多指南](docs/)。

卡片、审批和中途补充取决于平台与后端。Codex `exec` 等不支持原生并入的后端会把忙时消息放进[队列](docs/usage.zh-CN.md#忙时消息排队-vs-并入steer)。

## 从 CC Connect 迁移

Next 有独立的命令、服务和 `~/.cc-connect-next` 数据目录。可以复用原有机器人，先预览迁移计划。

```bash
cc-connect-next migrate --dry-run
```

[对比两个项目](docs/coming-from-cc-connect.zh-CN.md) · [检查版本兼容性](docs/migration-compatibility.md) · [迁移与回滚](docs/migration.zh-CN.md)。只有决定切换时才执行 `migrate --switch`，它会停止并禁用原服务，再启动 Next。

## 谁能发起任务，谁能看到结果

加入群聊前，核对 `allow_from`（谁能发起任务）、`group_reply_all`（是否需要 @）和 `group_context`（是否补读近期讨论）。各版本的预设不同。若 `allow_from = "*"`，不要把机器人加入不受信任的群。[飞书接入与群聊范围](docs/feishu.md)

Codex 在本机工作区执行，模型请求发往你配置的服务商。飞书会收到消息和最终回复，包括回复中引用的代码。原生回答卡片显示进度计数，隐藏中间推理和工具参数。[权限模式](docs/usage.zh-CN.md#权限模式) · [卡片隐私边界](docs/feishu-card-contract.md#privacy-boundary)

## 文档与社区

| 用途 | 从这里开始 |
| --- | --- |
| 日常 | [会话和模型](docs/usage.zh-CN.md) · [定时任务与速度档位](docs/usage.zh-CN.md#定时任务-cron) · [私聊完成通知](docs/completion-notifications.md) |
| 管理 | [配置参考](docs/configuration.zh-CN.md) · [Web 管理后台（Beta）](docs/usage.zh-CN.md#web-管理后台beta) · [版本记录](https://github.com/timmyagentic/cc-connect-next/releases) |
| 集成 | [能力查询](docs/agent-capability-manifest.zh-CN.md) · [管理 API](docs/management-api.zh-CN.md) · [Bridge 协议](docs/bridge-protocol.zh-CN.md) · [反馈与更新](docs/agent-app-features.zh-CN.md) |

[提问与交流](https://github.com/timmyagentic/cc-connect-next/discussions) · [报告问题](https://github.com/timmyagentic/cc-connect-next/issues/new/choose) · [贡献指南](CONTRIBUTING.md#为-cc-connect-next-做贡献) · [开发与测试](AGENTS.md)

CC Connect Next 从 [CC Connect](https://github.com/chenhg5/cc-connect) v1.4.1 派生，独立维护，保留完整 Git 历史。感谢 [@chenhg5](https://github.com/chenhg5) 和所有上游贡献者。[上游改动审计](docs/upstream-v1.5.0-beta.3-audit.md) · [归属声明](NOTICE) · [MIT 许可证](LICENSE)
