# 切换手册演练记录

日期：2026-12-09。对象：`docs/operations/go-cutover.md`。

**环境**（都在 worktree 的 `.local/rehearsal/` 下，脚本 `drive.py`，输出 `run.log`）：`$GO` 是用 `git ls-files` 导出的一份干净的树；`$MAIN`、用户目录、LaunchAgents 目录、两个「Python 版 plist」都是假的；库是本运行自建的 `p5_cutover`（迁移后灌离线种子），用完删除；端口 `gateway` 8790（代替 8787）、领域服务 8791–8795、Python 页面服务 8798（代替线上 8787）、假 Discord 8799；Go 进程按渲染出的 plist 里的命令行、工作目录与环境直接启动。

**没有做的事**：没有执行任何 `launchctl`；没有监听 8787；没有往 `~/Library/LaunchAgents/` 写文件（该目录修改时间演练前后相同）；没有连接真实库、没有读主检出的 `.env` 与配置；没有启动真实 Pi（Pi 路径指向只留记号的脚本，记号没有出现）；没有发真实推送。

## 逐条

| 步 | 手册命令 | 结果 | 说明 |
| --- | --- | --- | --- |
| 变量 | `web` 函数（带密码访问页面端口） | 已执行 | 开了密码的 8790：正确密码 200，不给或给错 401 |
| 1 | 取库地址、`pg_dump -Fc`、`shasum`、`pg_restore --list` | 已执行 | 对一次性库 |
| 1 | `cp` 两个 plist 到备份目录；`plutil -extract` 看变量名 | 已执行 | 假 plist |
| 1 | `grep` `.env` 的路径类变量；打印配置里的目录项 | 已执行 | 假 `.env` 与假配置 |
| 1 | `scutil --proxy` | 已执行 | 只读 |
| 2 | `git worktree add --detach` | 未执行 | 会写主检出的 `.git`；用导出的干净树代替 |
| 2 | 链接 `.env` 与配置 | 已执行 | 链接到假 `$MAIN` |
| 2 | `go build` 七个可执行文件 | 已执行 | 不带 `fakescript` |
| 2 | `npm ci` | 未执行 | 要联网安装；用本 worktree 已装好的依赖 |
| 2 | `npm run build`、`deploy/render.sh`、`git diff --stat main` | 已执行 | 七个 plist 指向 `$GO`；Python 代码与迁移无差别 |
| 3 | 复制 plist、`launchctl bootstrap` | 未执行 | 禁止 `launchctl`；改为按 plist 直接起进程 |
| 3 | 健康检查、库指纹 | 已执行 | 5 个 `ok`；4 个指纹相同 |
| 3 | 临时 `gateway`（8790）、12 个只读接口对比、首页 | 已执行 | 12 个一致，首页 200 |
| 3 | 浏览器逐页查看 | 未执行 | 本次没有开浏览器；接口与首页已核对 |
| 3 | 回滚的 `launchctl bootout` | 未执行 | 同上；进程用 `SIGTERM` 停 |
| 4 | `launchctl bootout` / `bootstrap` / `print` | 未执行 | 禁止 |
| 4 | `ia daily settings show` | 已执行 | 种子里没有设置，输出 `null` |
| 5 | `launchctl` | 未执行 | 禁止 |
| 5 | `lsof` 看监听、首页与四个接口 | 已执行 | 用 8790；只监听 `127.0.0.1` |
| 5 | 浏览器逐页查看 | 未执行 | 同第 3 步 |
| 6 | `createdb`、`pi-smoke.sh`（换端口）、`dropdb` | 部分执行 | 只跑 `--dry-run`；真实 Pi 冒烟禁止执行 |
| 6 | 线上页面发对话、`ps` 看进程 | 部分执行 | `ps` 命令已执行（无匹配）；对话要真实 Pi，未执行 |
| 7 | 结果行与步骤日志、简报行、简报文件、锁与遗留进程、日志错误行 | 已执行 | 在演练的运行目录上 |
| 7 | `launchctl print`、看 Discord | 未执行 | 禁止 / 用假 Discord 代替 |
| 7 | 影子对照 | 已执行 | 见 T12、T13（`shadow-daily.md`） |
| 8 | `git merge --ff-only`、在 `$MAIN` 构建与换 plist、`git worktree remove` | 未执行 | 禁止合并；构建与渲染命令同第 2 步 |
| 整体回滚 | 删 Go plist、从备份恢复两个 Python plist | 已执行 | 假 LaunchAgents 目录 |
| 整体回滚 | `launchctl bootout` / `bootstrap` | 未执行 | 禁止 |
| 整体回滚 | 重起 Python 页面服务后的核对：监听、`/api/account`、领域端口、进程、锁 | 已执行 | 8798 代替 8787；回滚后 Python 能读 Go 写的简报 |

## 每日任务（`--no-collect`、`fake`）

命令行与环境取自渲染出的 `daily` plist。

| 次 | 可执行文件 | 结果 | 假 Discord |
| --- | --- | --- | --- |
| 固定时刻到种子交易日 | `fakescript` 构建的 `ia`（只为固定时刻） | 退出 0，`final`，周报已推 | 2 条 |
| 今天 | plist 原样的 `backend/bin/ia` | 退出 1，`error`（种子没有当天日线） | 1 条错误通知 |

## 演练中发现并处理的问题

| 问题 | 处理 |
| --- | --- |
| 手册里手工补跑每日任务的命令没带运行时目录，会用到另一把 `pi.lock` | 命令前加 `INVESTMENT_ASSISTANT_RUNTIME_BASE`（演练里的每日任务本来就按 plist 的环境执行） |
| `gateway` 的 LaunchAgent 模板没有固定绑定地址，会跟着 `.env` 的 `HERMES_DASHBOARD_HOST`；它接替的 `start.command` 是强制本机 | 模板固定 `127.0.0.1`，加了测试 |
| `/api/today` 两版只有 `cutoff_at`（请求时刻）不同 | 手册的对比命令滤掉这一行 |
| 默认构建的 `fake` 运行时什么都不做，会话按退避重试到预算用完（Python 版同样） | 不是缺陷；演练配置把 `v3.brief_budget_minutes` 设为 1 |
| 手册命令带 `#` 注释，交互式 zsh 默认不认 | 手册开头加 `setopt interactivecomments` |

## 仍未验证

`launchctl` 的全部行为（加载、`KeepAlive` 重启、定时触发、`AbandonProcessGroup`）、真实库上的接口对比、真实 Pi、真实 Discord 与代理链路。这些只能在切换时验证，手册对应步骤都有核对项与回滚。
