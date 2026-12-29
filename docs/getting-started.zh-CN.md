# 首次安装 Codex on Lark（`cc-connect-next`）

[English](getting-started.md) · [README](../README.md) · [安装与运维手册](../INSTALL.md)

面向没有官方 CC Connect、旧配置或机器人的新用户。已有官方 CC Connect 的用户请看[迁移指南](migration.zh-CN.md)。

## 1. 最短安装路径

当前 npm 包名与 CLI 命令仍为 `cc-connect-next`。在目标项目目录直接执行：

```bash
npm install -g cc-connect-next
cc-connect-next feishu setup
```

连接就绪后打开终端输出的机器人私聊链接，直接发一条真实任务，例如：

```text
看看这个项目的登录流程，找出相关代码
```

> 如需体验最新 Beta 通道（`cc-connect-next@beta`）或从 Beta 回退到稳定版本，见[安装与运维手册的通道与回退说明](../INSTALL.md#2-install)。

### 交给 Agent 执行

把下面整段复制给能执行本机命令的编码 Agent。扫码后，等它核对服务并给出机器人私聊链接：

```text
请把当前项目的 Codex 接入飞书或 Lark。保留已有机器人、服务和登录。

首次安装用 npm install -g cc-connect-next，在项目目录运行 cc-connect-next feishu setup --lark-cli。保留 Full Access 默认值，展示二维码等我扫码，别输出密钥。预检并复用或安装官方 lark-cli（含内置 Skills，仅装 CLI 不装全局 Skills 副本），为当前机器人绑定独立 bot profile，仅用已有权限，保留个人默认身份。

若旧版未自动启动且无冲突，请启动后台服务。核对项目和飞书连接，就绪后给我私聊链接，第一条消息我直接发任务。
```

## 2. 安装时会发生什么

1. 在目标项目目录运行 `cc-connect-next feishu setup`。全新安装或未改过的初始模板会先检查本机 Codex 和登录状态；若登录失效，先完成 `codex login` 再扫码。
2. 扫码后先保存机器人配置，再启动用户级后台服务，并保留已有的 `lark-cli` 配置与用户登录。
3. 安装程序核对已保存的配置与后台实际连接的机器人一致后，才输出私聊链接。**配置写完不等于机器人已在线或能真实回复**：请用 `cc-connect-next daemon status` 与 `cc-connect-next doctor` 核对连接，并在飞书私聊里发送第一条真实任务，收到答复才算完成验证。不要让安装 Agent 代发测试消息。

如果当前目录与已保存的项目目录不同，安装会暂停。回到原项目目录重试，或用 `--project` 指定已有或新的项目名。

## 3. 中断恢复、已有安装与多机器人

- **首次启动中断恢复**：扫码保存后若安装中断，在原项目目录重跑 `cc-connect-next feishu setup` 即可继续核验与补启动，无需重新扫码。已有服务（含已主动停止的服务）不会被强制替换或重启。
- **较早版本（如 `v0.3.8`）**：旧版只打印启动指引。确认绑定扫码人且无服务冲突后，可执行 `cc-connect-next daemon install --config <配置路径> --no-capture-secrets` 并用 `cc-connect-next daemon status` 检查。连接未就绪时保留配置并查日志，避免重复扫码或强制重装。
- **新增机器人 vs 换绑**：可通过 CLI `cc-connect-next feishu add --project <项目名>` 或 Web 管理台「**项目详情 → 添加平台**」（Web 安全追加自 `v0.5.0-beta.1` 起）给已有项目安全追加第二个飞书 / Lark 机器人；v0.4 稳定版用户请先备份 `config.toml` 再手工新增一块独立的 `[[projects.platforms]]`（不要在 v0.4 用扫码追加，以免覆写已有绑定）。`feishu new` 遇到已绑定目标会拒绝覆盖；显式换绑或轮换密钥请使用 `feishu bind`。详见[安装手册](../INSTALL.md#4-configure-feishu)。

## 4. 权限与群聊范围

新项目默认启用 **Full Access**（`mode = "yolo"`），允许 Codex 执行命令、访问网络以及访问或修改项目目录之外的文件（受操作系统权限与 macOS 个人目录保护约束）。当飞书确认应用仅扫码人可见且机器人未被其他项目复用时，会写入 `allow_from = "*"`、`group_reply_all = false` 与 `group_context = true`：群成员 @ 机器人即可发起任务，模型会收到当前群或话题的近期讨论。**请只把机器人加入可信的群。** 详见[飞书接入指南](feishu.md)、[配置示例](../config.example.toml)与[后台服务](usage.zh-CN.md#守护进程模式)。
