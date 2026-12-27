# 首次安装 cc-connect-next

[English](getting-started.md) · [README](../README.md) · [安装参考](../INSTALL.md)

面向没有官方 CC Connect、旧配置或机器人的用户。已有官方用户使用[迁移指南](migration.zh-CN.md)。

## 交给 Agent 一键执行

把下面整段复制给能执行本机命令的编码 Agent。扫码后，等它给出机器人私聊链接。

```text
请把当前项目的 Codex 接入飞书或 Lark。保留已有机器人、服务和登录。

首次安装用 npm install -g cc-connect-next@latest，在项目目录运行 cc-connect-next feishu setup。保留 Full Access 默认值，展示二维码等我扫码，别输出密钥。复用或安装 lark-cli，仅用已有权限，保留默认身份。工具不可用时继续接通聊天。

若旧版未自动启动且无冲突，请启动后台服务。核对项目和飞书连接，就绪后给我私聊链接，第一条消息我直接发任务。
```

## 安装时会发生什么

1. 在要接入的项目目录运行 `cc-connect-next feishu setup`。全新安装或未改过的初始模板会先检查本机 Codex 和登录状态。若登录失效，先完成本机登录再扫码。
2. 扫码后先保存机器人，再启动用户级后台服务。保留已有的飞书工具配置。旧版若询问是否切换默认身份，请选否。
3. 安装程序会核对项目配置和后台实际连接的机器人。若中途换绑，安装程序会停止并提示检查，不会给出旧机器人的链接。就绪后直接发任务。实际收到任务答复才算验证了消息往返。不要让安装 Agent 代发测试消息。

**已有安装与旧版**　首次扫码保存后若安装中断，在原项目目录重跑 `cc-connect-next feishu setup` 即可继续，无需再扫码。已有服务不会被替换，已停止的服务不会被重启。较早的版本（如 v0.3.8）只打印启动指引。安装 Agent 应先确认已绑定扫码人、没有服务冲突，然后用 `cc-connect-next daemon install --config <刚保存的配置路径> --no-capture-secrets` 安装并用 `cc-connect-next daemon status` 检查连接。服务未就绪时保留配置，检查日志，避免重复扫码或强制重装。

**使用范围**　新项目默认 Full Access。只把机器人加入可信的群。群成员能否 @ 它发起任务取决于扫码时的可用范围核验。补读仅限当前群或话题。详见[飞书接入指南](feishu.md)和[后台服务](usage.zh-CN.md#守护进程模式)。
