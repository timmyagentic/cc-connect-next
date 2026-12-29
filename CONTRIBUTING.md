# Contributing to cc-connect-next

[中文](#为-cc-connect-next-做贡献) · [English](#contributing-to-cc-connect-next)

cc-connect-next is an independent successor derived from [CC Connect](https://github.com/chenhg5/cc-connect). Please report successor-specific bugs and proposals in this repository. For behavior inherited unchanged from upstream, include the upstream issue or pull request when one exists.

## Before opening an issue

- Search [issues](https://github.com/timmyagentic/codex-on-lark/issues) and [pull requests](https://github.com/timmyagentic/codex-on-lark/pulls).
- Reproduce on the latest available cc-connect-next build.
- Include `cc-connect-next --version`, OS and architecture, installation method, Codex backend (`app_server` or `exec`), Feishu/Lark domain, minimal reproduction steps, and expected versus actual behavior.
- Redact app secrets, tokens, cookies, local usernames, private paths, and message contents that are not needed for the report.
- For Feishu card bugs, say whether `card_mode = "rich"` and `reply_to_trigger = true` are enabled. A redacted screenshot is useful.

## Pull requests

Keep changes narrow and preserve the independent runtime boundaries: the `cc-connect-next` command, `~/.cc-connect-next` data directory, daemon/service names, API socket, release assets, and npm package must not collide with official CC Connect.

Every change to the default branch (currently `main`) must go through a PR from a separate branch. Direct pushes, force pushes and deletion of the default branch are prohibited. The rules apply to administrators as well, with no bypass actors. Resolve all review conversations and address substantive findings before merging. Zero mandatory approvals supports the single-maintainer workflow; it does not remove the review and verification responsibilities. Only squash merging is allowed, so each PR becomes one commit on the default branch; merge commits and rebase merging are disabled in both repository settings and the ruleset.

The desired protection is recorded in [.github/rulesets/default-branch.json](.github/rulesets/default-branch.json) and applied through the [GitHub ruleset](https://github.com/timmyagentic/codex-on-lark/rules/20888449). The JSON is a declaration, not an automatic deployment. It targets the current default branch rather than a fixed branch name. Never disable protection or use an administrator bypass to merge.

Keep automatic deletion of remote PR branches enabled (`delete_branch_on_merge = true`) and verify deletion after merging when eligible. Under Tingjun Workspace, local branches and worktrees stay available for its existing archive workflow; completion releases the writer claim without deleting them. Avoid `gh pr merge --delete-branch`, which also deletes the local branch.

CI is intentionally triggered only by pushing a version tag matching `v*`. Pull requests and ordinary branch pushes do not start the CI workflow, so run the local checks below before opening a PR. The release workflow runs its own complete validation for the same tag.

Required PR CI checks are deferred. No required-status-check rule is configured yet; an empty checks list does not mean local verification passed. Record the commands and results in the PR.

Before submitting, run at least:

```bash
make web
go test ./... -count=1
make build-noweb
```

Changes to native Feishu rich cards should also run:

```bash
go test ./platform/feishu -count=1
go test ./core -run TestProcessInteractiveEvents_RichCard -count=1
```

Document behavior and migration changes. Do not include real credentials or generated runtime state. Attribution for inherited work must remain intact under [LICENSE](LICENSE) and [NOTICE](NOTICE).

---

# 为 cc-connect-next 做贡献

cc-connect-next 是从 [CC Connect](https://github.com/chenhg5/cc-connect) 派生的独立后继项目。新项目特有的问题和建议请提交到本仓库；如果问题来自未修改的上游能力，请附上已有的上游 Issue 或 PR。

## 提交 Issue 前

- 先搜索本仓库的 [Issues](https://github.com/timmyagentic/codex-on-lark/issues) 和 [Pull Requests](https://github.com/timmyagentic/codex-on-lark/pulls)。
- 在最新可用的 cc-connect-next 构建上复现。
- 提供 `cc-connect-next --version`、系统与架构、安装方式、Codex 后端（`app_server` 或 `exec`）、飞书/Lark 域名、最小复现步骤，以及预期和实际结果。
- 隐去应用密钥、Token、Cookie、本地用户名、私有路径和无关聊天内容。
- 飞书卡片问题请注明是否启用了 `card_mode = "rich"` 与 `reply_to_trigger = true`，并尽量附上打码截图。

## Pull Request

改动应保持聚焦，并保护独立运行边界：`cc-connect-next` 命令、`~/.cc-connect-next` 数据目录、daemon/service、API socket、Release 产物和 npm 包均不能与官方 CC Connect 冲突。

默认分支（当前为 `main`）的所有变更必须从独立分支通过 PR 合并。禁止直接推送、强推和删除默认分支，管理员同样受保护规则约束，不设置任何 bypass。合并前解决全部 review 讨论并处理实质问题。零强制审批人数用于支持单维护者工作流，不免除审查和验证责任。只允许 squash 合并，每个 PR 在默认分支生成一个提交；仓库设置和 ruleset 均禁用 merge commit 与 rebase 合并。

预期保护配置记录在 [.github/rulesets/default-branch.json](.github/rulesets/default-branch.json)，并通过 [GitHub ruleset](https://github.com/timmyagentic/codex-on-lark/rules/20888449) 生效。JSON 只是声明，提交文件不会自动修改远程设置。规则匹配当前默认分支，不写死分支名；禁止为合并而关闭保护或使用管理员绕过。

保留合并后自动删除远程 PR 分支的设置（`delete_branch_on_merge = true`），并核对符合条件的远程分支确已删除。受 Tingjun Workspace 管理时，本地分支和 worktree 留给现有归档流程处理；任务完成只释放 writer claim，不直接删除它们。不要使用 `gh pr merge --delete-branch`，因为该选项也会删除本地分支。

CI 现在只在推送匹配 `v*` 的版本 tag 时触发；Pull Request 和普通分支 push 不会启动 CI。因此提交 PR 前请先在本地执行下面的检查；同一个 tag 的 Release workflow 还会执行完整发布验证。

PR 必过 CI 检查留待后续配置，目前不设置 required-status-check 规则。检查列表为空不代表本地验证通过，PR 中必须记录实际执行的命令和结果。

提交前至少执行：

```bash
make web
go test ./... -count=1
make build-noweb
```

修改飞书原生 Rich Card 时还应执行：

```bash
go test ./platform/feishu -count=1
go test ./core -run TestProcessInteractiveEvents_RichCard -count=1
```

行为与迁移变化需要同步更新文档。不要提交真实凭证或运行态文件，并按 [LICENSE](LICENSE) 与 [NOTICE](NOTICE) 保留上游归属。
