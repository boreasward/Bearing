# T10 切换与回滚演练记录（AC-42）

演练的是 `docs/operations/go-cutover.md` 里的**手册原文**：驱动脚本用 `python3` 从手册的 `bash` 代码块里按章节取出命令，在 `zsh -f` 里原样执行（手册按 zsh 写）。演练全部在 `.local/rehearsal/` 下，没有碰线上。

## 演练环境

| 项 | 做法 |
| --- | --- |
| `HOME` | `.local/rehearsal/<轮>/<场景>/home`，`AGENTS`、`RUNTIME`、`BACKUP`、`$MAIN`、`$GO`、`$PY` 都落在它下面 |
| `launchctl` | 假的，放在 `PATH` 最前（演练开头打印 `command -v launchctl`，每个场景都指向 `.local/rehearsal/…/bin/launchctl`）。每个标签一个状态文件，`bootout` 延迟 1 秒才让标签消失（`FAKE_GONE_DELAY=1`），`bootstrap` 可按 `FAKE_FAIL_BOOTSTRAP` 指定标签失败；记录每次调用 |
| `$MAIN` | 临时 git 仓库：`main` 上一个「python 版」提交（`investment_assistant/`、`migrations/`、`start.command`），分支 `go-branch` 上一个「go 版」提交（`backend/migrations/`、真实的 `deploy/` 目录拷贝）；`.env`、`config/local.json`、`.venv` 与线上一样不入库 |
| `$GO`、`$PY` | 手册命令用 `git worktree add --detach` 建出来（`$GO` 在 go 版提交上，`$PY` 在 python 版提交上） |
| Python plist | 页面服务（带 `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`，值是假的 `http://127.0.0.1:1082`）与每日任务（取自 `scripts/launchd/local.investment-assistant.daily.plist.example` 替换路径），`plutil -lint` 通过 |
| `go`、`npm` | 垫片：只记录调用，`go build` 造出七个可执行文件的占位，`npm run build` 造出 `dist/index.html`（演练不联网、不编译） |
| `curl` | 垫片：`127.0.0.1` 上任何端口答 200（**8787 是线上端口，演练不去连它**），其余透传 |
| `deploy/render.sh` | 真跑，真的渲染出 15 个文件，真的 `plutil -lint` 通过 |
| `pg_dump`、`scutil` | 手册第 1 步里这两类命令（要连真实库、读系统代理）在演练里略去，其余第 1 步命令真跑 |

## 演练前后的真实 LaunchAgents

演练前后各取一次 `ls -lT ~/Library/LaunchAgents`（28 行，含 `local.investment-assistant.plist`、`local.investment-assistant.daily.plist`，大小与修改时间都在内），`diff` 无输出：**完全相同**。演练期间没有对真实 launchd 做过 `bootstrap`/`bootout`/`load`/`unload`/`kickstart`；只读的 `launchctl list` 看过一次，不属于演练。

## 场景与结果

### A. 走到第 5 步之后，再做「整体回滚（合并前）」

1. 第 1 步（去掉 `pg_dump`）：`$BACKUP` 里有两个 Python plist 的副本与 `pre-merge-sha`；读出的页面服务代理为 `http://127.0.0.1:1082`，每日任务为空；`PROXY_ARGS` 是三对参数。
2. 第 2 步：`worktree add --detach $GO "$ACCEPTED_SHA"`、两个符号链接、`go build`/`npm` 垫片、`render.sh` 带 `"${PROXY_ARGS[@]}"`。核对：`grep -l _PROXY` **只列出** agent 的 plist；渲染出 7 个 plist；`backend/bin` 七个、`frontend/dist/index.html` 在；迁移 `diff --stat` 无输出；`$GO` 的 `HEAD` 等于 `ACCEPTED_SHA`；agent 的 `HTTPS_PROXY` 取值等于第 1 步读出的值。
3. 第 3、4、5 步（略去前台 gateway）：假 launchctl 的调用序列依次是 marketdata、research、portfolio、agent、scheduler 各 `bootstrap`；`daily` 的 Python 版 `bootout`、Go 版 `bootstrap`；页面服务 `bootout`、gateway `bootstrap`；每个端口与接口的 `ia_wait_ready` 都就绪。已加载：七个 Go 标签。
4. **整体回滚（手册原文）**：调用序列 `bootout` 七次（daily、gateway、scheduler、agent、portfolio、research、marketdata，顺序与手册一致），再 `bootstrap` 页面服务、每日任务，`ia_wait_ready http://127.0.0.1:8787/` 就绪。已加载：只剩两个 Python 标签；`AGENTS` 目录里 Go 的 plist 被删光，两个 Python plist 在。

### B1. 第 8 步，`ACCEPTED_SHA` 不符

把 `ACCEPTED_SHA` 设成 python 版提交（`$GO` 的 `HEAD` 是 go 版提交）。输出：`$GO 的 HEAD 是 …，验收的提交是 …：中止，不合并`。假 launchctl **零调用**；`main` 仍在原提交；`$GO` 还在。

### B2. 第 8 步，`main` 在第 1 步之后动过

在 `main` 上多提交一次。输出：`main 在第 1 步之后动过：中止，不合并`。假 launchctl 零调用；没有合并；`$GO` 还在。

### B3. 第 8 步，`bootstrap` 失败时停下、旧 worktree 仍在，修好后重复那一环

`FAKE_FAIL_BOOTSTRAP=local.investment-assistant.go.agent`：

- 链上：`ia_check_accepted`、`main` 核对通过，快进合并成功，构建（垫片）、`render.sh` 成功；`ia_reinstall` 依次处理 daily、gateway、scheduler（各 `bootout` + `bootstrap`），到 agent：`bootout` 后 `bootstrap` 失败，输出 `停在 local.investment-assistant.go.agent：bootstrap 失败`，**后面的 portfolio、research、marketdata 没有被碰**（仍是从 `$GO` 装的），`git worktree remove` 没有执行：旧 worktree 还在，`main` 已是 `ACCEPTED_SHA`。
- 修好（去掉失败设置）后只重复手册里 `ia_reinstall … && git -C $MAIN worktree remove --force $GO` 那一环：agent 因为已经卸掉，只 `bootstrap`；其余各标签 `bootout` + `bootstrap`；七个标签全部已加载；然后 `$GO` 目录被删；`grep -lF "$GO" $AGENTS/*.plist` 无输出（退出码 1）；`git worktree list` 只剩 `$MAIN`。

### C. 第 8 步成功，再做「合并后的回滚」

1. 第 8 步在**新开终端**的前提下执行：只有变量块，先 `PRE_MERGE_SHA=$(cat "$BACKUP/pre-merge-sha")`、`source $GO/deploy/cutover-lib.sh`，再把第 1 步「线上的代理」那一段（`PAGE_PLIST` 到 `PROXY_ARGS+=`）重跑一遍：`PROXY_ARGS` 重建为 `(--http-proxy … --https-proxy … --no-proxy …)`；然后整条链成功：快进合并、构建、渲染、`ia_reinstall` 七个标签、删 `$GO`。核对：`grep -lF "$GO" $AGENTS/*.plist` 无输出，`main` 是 `ACCEPTED_SHA`，`pre-merge-sha` 文件一行。
2. **合并后的回滚（手册原文）**：`git worktree add --detach $PY "$PRE_MERGE_SHA"`；`.env`、`config/local.json`、`.venv` 三个符号链接都指向 `$MAIN` 里的同名文件（没有 `File exists`：`config/local.json` 与 `.env` 不入库，`config/` 目录在 python 版提交里有）；`sed` 把备份 plist 里的 `$MAIN` 换成 `$PY` 写到 `$BACKUP/post-merge/`，两个文件 `plutil -lint` 都是 `OK`；`ia_remove` 七个 Go 标签（调用序列同整体回滚），`ia_install "$BACKUP/post-merge"` 装回两个 Python 标签。核对：`grep -F "$PY" $AGENTS/local.investment-assistant*.plist` 两个文件都列出；`AGENTS` 里的两个 plist `plutil -lint` 为 `OK`；`git worktree list` 里有 `$PY`（分离在 python 版提交）；`ia_wait_ready http://127.0.0.1:8787/` 就绪。

## 演练中发现的手册错误（已当场改）

1. **zsh 不拆 `${变量:+--x "值"}`**：原稿（照计划）写 `render.sh … ${PY_HTTP_PROXY:+--http-proxy "$PY_HTTP_PROXY"} …`，在 zsh 下整串 `--http-proxy http://127.0.0.1:1082` 成了**一个**参数，`render.sh` 报「不认识的参数」，后面的装载全部级联失败。改为第 1 步读出代理后建数组 `PROXY_ARGS`（只放非空的），第 2、8 步用 `"${PROXY_ARGS[@]}"`；一个代理都没有时数组为空，什么都不传。第 8 步的前置条件加一句：新开终端要把第 1 步「线上的代理」那一段（只读 `$BACKUP`）重跑一遍重建 `PROXY_ARGS`（场景 C 演练了这条）。`TestCutoverManualCopiesTheProxy` 随之改成断言数组写法、断言手册里不再有 `:+--http-proxy`。
2. 演练脚本自身的问题（不是手册的）：垫片没加可执行位、`$变量` 后紧跟全角标点被 bash 当成变量名的一部分、演练分成多个 `zsh` 进程时函数库与变量要靠 `source` 与变量文件接续（真实终端是同一个会话）。修的是脚本。

## 没有演练、也无法在本环境演练的

- 真实 `launchd` 的 `bootout` 之后标签消失的时机、`state = running` 的输出格式：假 launchctl 按 T2 测试里已有的约定实现，格式取自 macOS 的 `launchctl print`；到线上执行时第一次 `ia_*` 的输出要看一眼。
- `pg_dump` 与真实库、`scutil --proxy`、浏览器逐页核对、真实 Pi 冒烟（`pi-smoke.sh --live` 的锁检查已由 T3 的测试覆盖）。
