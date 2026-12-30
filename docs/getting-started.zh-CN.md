# 首次安装 Codex on Lark（`codex-on-lark`）

[English](getting-started.md) · [README](../README.md) · [安装与运维手册](../INSTALL.md)

面向没有官方 CC Connect、旧配置或机器人的新用户。已有官方 CC Connect 的用户请看[迁移指南](migration.zh-CN.md)。

## 1. 最短安装路径

在 Mac 上，先打开 **Codex 客户端或 ChatGPT 中的 Codex** 并登录。兼容的客户端自带 Codex，**无需另装 Codex CLI**。Linux 和 Windows 用户请安装并登录 Codex CLI。

本源码版在 Mac 上默认优先使用客户端。v0.4.0 和 v0.5.0-beta.1 至 beta.4 仍会先查找 `PATH` 中的 `codex`，找不到时再检查 `/Applications` 下的客户端。

新包目前默认安装 **v0.5 测试版**。需要 v0.4.0 稳定版时，请用[原包及对应安装说明](https://github.com/timmyagentic/codex-on-lark/blob/v0.4.0/INSTALL.md)。

准备好 Node.js 和 npm 后，在目标项目目录运行以下命令。首次接入会单独检查飞书工具 `lark-cli`，如需安装或升级会先提示你。

```bash
npm install -g codex-on-lark
codex-on-lark feishu setup
```

连接就绪后打开终端输出的机器人私聊链接，直接发一条真实任务，例如：

```text
看看这个项目的登录流程，找出相关代码
```

> 如需体验最新 Beta 通道（`codex-on-lark@beta`）或从 Beta 回退到稳定版本，见[安装与运维手册的通道与回退说明](../INSTALL.md#2-install)。

### 交给 Agent 执行

把下面整段复制给能执行本机命令的编码 Agent。扫码后，等它核对服务并给出机器人私聊链接：

```text
请把当前项目的 Codex 接入飞书或 Lark。保留已有机器人、服务和登录。macOS 优先复用桌面客户端，不要另装 Codex CLI。

首次安装用 npm install -g codex-on-lark，在项目目录运行 codex-on-lark feishu setup --lark-cli。保留 Full Access 默认值，展示二维码等我扫码，别输出密钥。预检并复用或安装官方 lark-cli（含内置 Skills，仅装 CLI 不装全局 Skills 副本），为当前机器人绑定独立 bot profile，仅用已有权限，保留个人默认身份。

若旧版未自动启动且无冲突，请启动后台服务。核对项目和飞书连接，就绪后给我私聊链接，第一条消息我直接发任务。
```

## 2. 安装时会发生什么

1. 在目标项目目录运行 `codex-on-lark feishu setup`。扫码前会检查本机 Codex 和登录状态。在 Mac 上，如果未检测到登录，请用同一系统用户打开客户端，确认已登录 Codex，再回到项目目录重试。使用独立 CLI 时可运行 `codex login`。
2. 扫码后先保存机器人配置，再启动用户级后台服务，并保留已有的 `lark-cli` 配置与用户登录。
3. 安装程序核对已保存的配置与后台实际连接的机器人一致后，才输出私聊链接。**配置写完不等于机器人已在线或能真实回复**：请用 `codex-on-lark daemon status` 与 `codex-on-lark doctor` 核对连接，并在飞书私聊里发送第一条真实任务，收到答复才算完成验证。不要让安装 Agent 代发测试消息。

如果当前目录与已保存的项目目录不同，安装会暂停。回到原项目目录重试，或用 `--project` 指定已有或新的项目名。

## 3. 中断恢复、已有安装与多机器人

- **首次启动中断恢复**：扫码保存后若安装中断，在原项目目录重跑 `codex-on-lark feishu setup` 即可继续核验与补启动，无需重新扫码。已有服务（含已主动停止的服务）不会被强制替换或重启。
- **较早版本（如 `v0.3.8`）**：旧版只打印启动指引。确认绑定扫码人且无服务冲突后，可执行 `cc-connect-next daemon install --config <配置路径> --no-capture-secrets` 并用 `cc-connect-next daemon status` 检查。连接未就绪时保留配置并查日志，避免重复扫码或强制重装。
- **新增机器人 vs 换绑**：可通过 CLI `codex-on-lark feishu add --project <项目名>` 或 Web 管理台「**项目详情 → 添加平台**」（Web 安全追加自 `v0.5.0-beta.1` 起）给已有项目安全追加第二个飞书 / Lark 机器人；v0.4 稳定版用户请先备份 `config.toml` 再手工新增一块独立的 `[[projects.platforms]]`（不要在 v0.4 用扫码追加，以免覆写已有绑定）。`feishu new` 遇到已绑定目标会拒绝覆盖；显式换绑或轮换密钥请使用 `feishu bind`。详见[安装手册](../INSTALL.md#4-configure-feishu)。

## 4. 权限与群聊范围

新项目默认启用 **Full Access**（`mode = "yolo"`），允许 Codex 执行命令、访问网络以及访问或修改项目目录之外的文件（受操作系统权限与 macOS 个人目录保护约束）。当飞书确认应用仅扫码人可见且机器人未被其他项目复用时，会写入 `allow_from = "*"`、`group_reply_all = false` 与 `group_context = true`：群成员 @ 机器人即可发起任务，模型会收到当前群或话题的近期讨论。**请只把机器人加入可信的群。** 详见[飞书接入指南](feishu.md)、[配置示例](../config.example.toml)与[后台服务](usage.zh-CN.md#守护进程模式)。

## macOS 权限与旧版升级

**全新安装**　首次绑定机器人或启动正式签名版后台时，Mac 会打开权限窗口。只聊天可以选「稍后再说」。

- **辅助功能和屏幕录制**　点对应的「设置」，把悬浮窗里的程序条拖入系统设置的权限列表。程序条会显示实际文件名，新安装是 `codex-on-lark`，旧安装通常是 `cc-connect-next`。如果列表中已有对应程序，直接打开它旁边的开关即可。否则，拖入后还要打开开关。回到向导查看结果，也可以点「重新检查」。确认授权后，点「完成」关闭窗口，或点「返回」设置其他项目。如果系统不接受拖放，点「无法拖入？」可请求系统授权或在访达中定位实际程序。
- **文件与文件夹、自动化**　点「选择」，勾选任务需要的目录或应用，再点「申请所选权限」。先打开要控制的应用。macOS 可能会逐项询问。
- 局域网、App 管理和媒体库等权限由实际任务触发。点「隐私与安全性」可以打开系统设置。无需默认开启完全磁盘访问。

**从 CC Connect Next 升级**　旧包止于 0.4.1。旧版更新按钮和命令不能跨包升级。所有项目均使用 Codex 和飞书或 Lark 时，才适合切换。独立安装新包，保留旧程序和配置，无需重新扫码。原版 CC Connect 的 `migrate --switch` 不适用于这里。

1. 备份配置和数据，记录旧服务的配置路径、工作目录、环境变量设置和安装参数。运行 `npm install -g codex-on-lark@beta` 安装测试版，检查 `codex-on-lark --version` 和 `codex-on-lark lark-cli doctor`。如发现两份独立数据目录，先停下核对。
2. 等任务结束。后台服务用户运行 `cc-connect-next daemon stop`，确认旧进程退出后，执行 `codex-on-lark daemon install --force --config "原配置文件绝对路径" --work-dir "原工作目录绝对路径"`，沿用原日志和环境选项。前台用户退出旧程序后，在原工作目录用新命令和原配置启动。
3. 检查 `codex-on-lark daemon status` 并给每个机器人发消息验证。若切换失败，确认新进程已停止，用原命令和原参数重新安装服务或启动前台进程。[回退步骤](../INSTALL.md#upgrading-from-cc-connect-next)。保留两处目录入口，别用旧备份覆盖新增会话。

**稍后补授权**　可以从窗口底部复制命令。在 Mac 上运行 `codex-on-lark permissions setup`，旧安装用 `cc-connect-next permissions setup`。运行 `permissions check` 或由管理员私聊发送 `/permissions` 可以只读查看辅助功能和录屏状态。未知不代表拒绝。系统要求重启时，先等现有任务结束。系统授权和 [Codex 文件访问规则](macos-privacy.md) 分别生效。仍受限时先检查工作目录和允许的范围。
