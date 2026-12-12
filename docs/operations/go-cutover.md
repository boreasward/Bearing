# 切换到 Go 版

> **生产上线状态（2026-12-12）**：v4（Go + React）已合并入 `main` 并**在 Google Cloud VM 上以原生二进制 + PM2 正式切换上线**（前端由 PM2 下的 `ia-gateway` 直接托管，每日任务由宿主机系统级 `systemd` 定时器运行，对外经 Tailscale 内网由 `personal-vps` Nginx 提供 HTTPS/SSE 反代，美西节点直连外网无本地代理）。生产配置、开机自启、日志轮转与回滚命令见 [deploy/pm2/README.md](../../deploy/pm2/README.md)，日常发版见项目内 skill `.agents/skills/push-ia-prod/SKILL.md`。
>
> 下文保留原「本机 macOS 从 Python 版切换到 Go 版」的八步手册与回滚流程作为参考（由 `backend/scripts/cutover_manual_test.go` 守护）。

把本机线上从 Python 版换到 Go 版的步骤。**本仓库的任何脚本都不会替你执行这些步骤**；标着「需授权」的步骤在执行前要先得到使用者同意。哪些命令在一次性环境里演练过，见各期运行目录里的演练记录。

- **执行时 `main` 仍是 Python 版**：Go 服务从钉在 `ACCEPTED_SHA`（你验收的那个提交）的 worktree 运行；`main` 要到第 8 步才快进到这个提交。
- 任何一步的核对项不通过：做该步的回滚；拿不准就做[整体回滚](#整体回滚合并前)。
- 切换与回滚都**不改库结构**：没有新迁移，Go 版与 Python 版读写同一套表（第 2 步核对迁移文件相同）。
- 第 4–6 步要在**没有定时触发的时间窗**里连着做完（例如周六 11:30 的任务跑完之后到周二 11:30 之前），让真实 Pi 冒烟发生在第一次 Go 定时任务之前。
- 出错即停：手册里的 `ia_*` 函数（`deploy/cutover-lib.sh`）失败时打印一行原因并返回 1，不关终端；链上的后一条命令不会执行。看到原因就做该步回滚，不要往下继续。

```mermaid
flowchart LR
  S1[1 备份] --> S2[2 构建与渲染] --> S3[3 装领域服务<br/>临时端口冒烟] --> S4[4 定时任务换 Go]
  S4 --> S5[5 gateway 接管 8787] --> S6[6 真实 Pi 冒烟] --> S7[7 观察 3 个交易日] --> S8[8 合并进 main]
  S3 & S4 & S5 & S6 & S7 -.出问题.-> R[整体回滚到 Python]
  S8 -.出问题.-> R2[合并后的回滚]
```

## 服务从哪里运行

切换期间 `main` 检出里还是线上在跑的 Python 版，Go 版**不从那里运行**：从你验收过的提交 `ACCEPTED_SHA`，单独建一个固定的 worktree（游离 HEAD，不会被别处的开发带着走）。分支上 `ACCEPTED_SHA` 之后的提交另行处理，不随这次合并。

| 项 | 取值 |
| --- | --- |
| 运行目录 | `~/workspaces/investment-assistant-go`（下文记 `$GO`） |
| 主检出 | `~/workspaces/investment-assistant`（下文记 `$MAIN`） |
| 验收的提交 | `ACCEPTED_SHA`：用户验收的提交，完整的 40 位 SHA |
| `.env` | `$GO/.env` 是指向 `$MAIN/.env` 的符号链接，**不复制、不改** |
| 配置 | `$GO/config/local.json` 是指向 `$MAIN/config/local.json` 的符号链接 |
| 同一个库 | 全部进程从同一个 `.env` 读库地址；每日任务开跑前比对各服务的 `/internal/dbid` 指纹，不一致就退出、不写不推 |
| 同一个运行时目录 | 全部 plist 写着同一个 `INVESTMENT_ASSISTANT_RUNTIME_BASE`（`~/Library/Application Support/investment-assistant`），与 Python 版相同，所以 `pi.lock` 与简报目录两版共用；开跑前检查与 `healthz` 还会核对 agent 用的是不是这一个目录，见 [go-daily](go-daily.md#开跑前检查) |
| 合并进 `main` 之后 | 改从 `$MAIN` 构建与运行（第 8 步），删掉 `$GO` |

下文命令按 zsh 写。先在要用的终端里设好变量（新开终端要重来一遍；`$GO` 建好之后还要 `source`，见第 2 步）：

```bash
setopt interactivecomments       # 让下文命令里的 # 注释可以直接粘贴
MAIN=$HOME/workspaces/investment-assistant
GO=$HOME/workspaces/investment-assistant-go
ACCEPTED_SHA=<用户验收的提交，完整 SHA>
git -C $MAIN cat-file -e "$ACCEPTED_SHA^{commit}" && echo "验收的提交存在"
RUNTIME="$HOME/Library/Application Support/investment-assistant"
AGENTS=$HOME/Library/LaunchAgents
BACKUP="$RUNTIME/launchagents-python"
UID_=$(id -u)
GO_SERVICES=(marketdata research portfolio agent scheduler)   # gateway 在第 5 步、daily 在第 4 步
GO_LABELS=(); for s in $GO_SERVICES; do GO_LABELS+=(local.investment-assistant.go.$s); done
ALL_GO_LABELS=(local.investment-assistant.go.{daily,gateway,scheduler,agent,portfolio,research,marketdata})
PAGE_USER=jianjustin             # 页面的用户名（.env 的 HERMES_DASHBOARD_USER）
read -s "PAGE_PWD?页面密码（没设密码就直接回车）："; echo
# 访问页面端口（8787 / 8790）用它：密码经标准输入交给 curl，不进进程列表
web() {
  if [[ -n $PAGE_PWD ]]; then
    print -r -- "user = \"$PAGE_USER:$PAGE_PWD\"" | curl -sS --noproxy '*' -K - "$@"
  else
    curl -sS --noproxy '*' "$@"
  fi
}
```

**手工执行每日任务时一定带上运行时目录**（手工执行拿不到 plist 里的环境变量，少了它会用到另一把 `pi.lock`）。

## 服务不在时会怎样

- 常驻的六个服务都是 `RunAtLoad` + `KeepAlive`：登录后自动起，崩溃或被杀后 launchd 过几秒重新拉起。
- 每日任务（`ia daily run`）不常驻，到点由 launchd 起一次；它**持锁之后、写任何东西之前**逐个检查服务健康与库指纹。`research`、`portfolio` 不在或连的是别的库：退出 2，不写、不推；`marketdata` 不在：记日志继续，用库里的数据；`agent` 不在、或它用的运行时目录与 scheduler 不同：退出 1，当天不定稿也不推，修好后重跑补推。完整的表见 [go-daily](go-daily.md#开跑前检查)。
- 看某个服务是不是在反复重启（`runs` 一直涨、`last exit code` 非 0 就是）：

  ```bash
  launchctl print gui/$UID_/local.investment-assistant.go.agent | grep -E 'state|pid|runs|last exit code'
  ```

## 第 1 步：备份真实库与现有 LaunchAgent，读出线上的代理

- **需授权**：是（读真实库）。
- **前置条件**：没有进行中的每日任务、事实任务或对话（`lsof "$RUNTIME/pi.lock"` 没有输出）。
- **命令**：

  ```bash
  mkdir -p $MAIN/.local/cutover "$BACKUP"
  cd $MAIN
  # 合并前 main 在哪：第 8 步合并前核对它没动过，合并后的回滚也靠它找回 Python 代码
  PRE_MERGE_SHA=$(git -C $MAIN rev-parse main)
  print -r -- "$PRE_MERGE_SHA" > "$BACKUP/pre-merge-sha"
  # 只把库地址取进当前 shell，不打印
  URL=$(.venv/bin/python -c 'from dotenv import dotenv_values; print(dotenv_values(".env")["INVESTMENT_ASSISTANT_DATABASE_URL"])')
  DUMP=.local/cutover/before-cutover-$(date +%Y%m%d-%H%M%S).dump
  pg_dump -Fc "$URL" -f "$DUMP"
  unset URL
  ls -l "$DUMP"; shasum -a 256 "$DUMP"; pg_restore --list "$DUMP" | head -5

  cp $AGENTS/local.investment-assistant.plist $AGENTS/local.investment-assistant.daily.plist "$BACKUP"/
  # Python 版靠哪些进程环境变量跑（只看变量名与路径类取值）
  for f in "$BACKUP"/*.plist; do echo "== $f"; plutil -extract EnvironmentVariables xml1 -o - "$f" | grep '<key>'; done
  grep -E '^(INVESTMENT_ASSISTANT_CONFIG|INVESTMENT_ASSISTANT_RUNTIME_BASE|HERMES_DASHBOARD_HOST|HERMES_DASHBOARD_PORT|IA_)' .env
  # 配置里的目录项：相对路径是按仓库根算的
  jq -r 'to_entries[] | select(.value | type == "object") | .key as $n | .value | to_entries[]
         | select(.key | test("_(dir|path)$")) | "\($n).\(.key) = \(.value)"' config/local.json

  # 线上的代理：只从两个 plist 里读（不存在的变量得到空）。agent 要的代理取自线上页面服务的 plist
  PAGE_PLIST="$BACKUP/local.investment-assistant.plist"
  DAILY_PLIST="$BACKUP/local.investment-assistant.daily.plist"
  PY_HTTP_PROXY=$(plutil -extract EnvironmentVariables.HTTP_PROXY raw -o - "$PAGE_PLIST" 2>/dev/null || true)
  PY_HTTPS_PROXY=$(plutil -extract EnvironmentVariables.HTTPS_PROXY raw -o - "$PAGE_PLIST" 2>/dev/null || true)
  PY_NO_PROXY=$(plutil -extract EnvironmentVariables.NO_PROXY raw -o - "$PAGE_PLIST" 2>/dev/null || true)
  echo "页面服务：HTTP_PROXY=${PY_HTTP_PROXY:-（空）} HTTPS_PROXY=${PY_HTTPS_PROXY:-（空）} NO_PROXY=${PY_NO_PROXY:-（空）}"
  # 传给渲染脚本的参数：数组，只放非空的（zsh 不会把 ${变量:+--x "值"} 拆成两个词，所以不用那种写法）
  PROXY_ARGS=()
  [[ -n $PY_HTTP_PROXY ]] && PROXY_ARGS+=(--http-proxy "$PY_HTTP_PROXY")
  [[ -n $PY_HTTPS_PROXY ]] && PROXY_ARGS+=(--https-proxy "$PY_HTTPS_PROXY")
  [[ -n $PY_NO_PROXY ]] && PROXY_ARGS+=(--no-proxy "$PY_NO_PROXY")
  echo "每日任务：HTTP_PROXY=$(plutil -extract EnvironmentVariables.HTTP_PROXY raw -o - "$DAILY_PLIST" 2>/dev/null) HTTPS_PROXY=$(plutil -extract EnvironmentVariables.HTTPS_PROXY raw -o - "$DAILY_PLIST" 2>/dev/null)（应当都是空）"
  scutil --proxy | grep -E 'HTTPSEnable|HTTPSProxy|HTTPSPort'
  grep -c _PROXY $MAIN/.env       # .env 里名字含 _PROXY 的行数，只看个数、不打印值；marketdata 会用上它们，见下面「代理」
  ```

- **核对项**：
  - dump 非空，`pg_restore --list` 能读；记下大小与 sha256。`"$BACKUP/pre-merge-sha"` 是 40 位 SHA，等于 `git -C $MAIN rev-parse main`。
  - 两个 plist 里出现的变量，Go 模板里没有的（常见是 `INVESTMENT_ASSISTANT_CONFIG`）已经在 `.env` 里；**`.env` 不改**。
  - `v3.briefs_dir` 没设置，或是**绝对路径**。是相对路径的话两版会解析出不同的 `pi.lock`，改成绝对路径并重启 Python 页面服务后再往下做；其他相对的目录项同样处理。
  - `.env` 里没有 `IA_PYTHON_UPSTREAM`、`IA_*_ADDR`；`HERMES_DASHBOARD_PORT` 没设或为 8787。
  - **代理**：Go 版只给 **agent**（它起 Pi）配代理，值取自上面读出的页面服务 plist（`PY_HTTP_PROXY`、`PY_HTTPS_PROXY`、`PY_NO_PROXY`，第 2 步传给渲染脚本）；其余服务的 plist 与线上每日任务一样**不设代理**（线上每日任务的 plist 里本来就没有）。**例外**：marketdata 启动时会从仓库根的 `.env` 读取名字含 proxy 的变量（与 Python 采集器读 `.env` 的做法相同），所以 `.env` 里有代理变量时 marketdata 会用上；第 1 步用 `grep -c _PROXY $MAIN/.env` 看一眼（只看个数，不打印值）。线上页面服务的 plist 带代理、手动采集走代理；Go 版页面上的手动采集由 marketdata 发起，`.env` 里没有代理变量时就是直连（与线上每日任务的采集相同），第 5 步 gateway 接管 8787 之后在页面点一次手动采集确认能通（写入的是当天事实，与在 Python 版页面上点一次效果相同；第 3 步的临时端口上不要点）。推送、Nasdaq、SEC、FRED 两版取法相同（见 [go-daily](go-daily.md)「代理」）：没有任何代理变量时用 macOS 系统代理，`scutil` 开着就不用另配。Yahoo 两版都不读系统代理，Go 的 Yahoo 客户端只认进程环境里的 `HTTPS_PROXY` / `https_proxy`：现在靠别的变量访问 Yahoo 的话，把它加在 `$BACKUP` 对应的 plist 里重新读，不要写进 `.env`。
- **回滚**：本步只读、只复制，不需要。

## 第 2 步：构建与渲染 plist

- **需授权**：否（只在 `$GO` 里生成文件）。
- **前置条件**：第 1 步通过；装有 Go、Node；变量块里的 `ACCEPTED_SHA` 已设。
- **命令**：

  ```bash
  git -C $MAIN worktree add --detach $GO "$ACCEPTED_SHA"
  source $GO/deploy/cutover-lib.sh            # 之后的 ia_* 函数都来自它
  ln -s $MAIN/.env $GO/.env
  ln -s $MAIN/config/local.json $GO/config/local.json
  cd $GO/backend && go build -o bin/ ./cmd/gateway ./cmd/marketdata ./cmd/research ./cmd/portfolio ./cmd/agent ./cmd/scheduler ./cmd/ia
  cd $GO/frontend && npm ci && npm run build
  cd $GO && deploy/render.sh --repo "$GO" --home "$HOME" "${PROXY_ARGS[@]}"
  git -C $MAIN diff --stat main:migrations "$ACCEPTED_SHA":backend/migrations
  git -C $GO rev-parse HEAD
  ```

  **不要**带 `-tags fakescript` 构建。渲染时只传非空的代理参数（`PROXY_ARGS` 数组，第 1 步建好；一个都没有就是空数组、什么都不传）。

- **核对项**：`$GO/backend/bin/` 下七个可执行文件；`$GO/frontend/dist/index.html` 非空；`.local/deploy/launchd/` 下七个 plist，其中路径都指向 `$GO`；agent 的 plist 里的 `HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY` 与第 1 步读出的相同，其余六个 plist 里没有代理变量（`grep -l _PROXY .local/deploy/launchd/*.plist` 只列出 agent 的）；迁移那一条没有输出（`main` 的 `migrations/` 与验收提交的 `backend/migrations/` 内容相同，不需要执行迁移）；最后一条是 `ACCEPTED_SHA`。
- **回滚**：`git -C $MAIN worktree remove --force $GO`。

## 第 3 步：装领域服务，经临时端口冒烟

Python 版照常在 8787 服务、定时任务照常。

- **需授权**：是（加载 LaunchAgent，服务连真实库）。
- **前置条件**：第 2 步通过；8790–8795 空闲。
- **命令**：

  ```bash
  mkdir -p "$RUNTIME/logs"
  # 复制、bootstrap、等到 running，再逐个等健康检查就绪；任一环失败即停
  ia_install $GO/.local/deploy/launchd $GO_LABELS && \
  for port in 8791 8792 8793 8794 8795; do ia_wait_ready http://127.0.0.1:$port/internal/healthz || break; done
  for port in 8791 8792 8793 8794; do curl -fsS --noproxy '*' http://127.0.0.1:$port/internal/dbid; echo " :$port"; done

  # 临时 gateway：另开一个终端（同样先设好上面的变量），在前台跑，冒烟完 Ctrl-C
  cd $GO && IA_SERVER_PORT=8790 IA_STATIC_DIR=$GO/frontend/dist HERMES_DASHBOARD_HOST=127.0.0.1 \
    INVESTMENT_ASSISTANT_RUNTIME_BASE="$RUNTIME" backend/bin/gateway

  # 回到原终端：等 8790 就绪，只读接口逐个与 Python 版对比（先比状态码，两边都是 200 才比内容；cutoff_at 不比）
  ia_wait_ready http://127.0.0.1:8790/ && \
  for p in /api/account /api/today /api/briefs/latest /api/plans /api/watchlist /api/runs /api/ledger \
           /api/retrospect /api/market /api/backtest /api/settings /api/chats; do
    ia_compare $p http://127.0.0.1:8787 http://127.0.0.1:8790
  done
  ```

- **核对项**：
  - 五个健康检查都是就绪，四个指纹相同。
  - 十二个接口都是「一致」；「失败」是某一边不是 200（先看哪边、什么码）；「不一致」的逐个看差别（`IA_VERBOSE=1 ia_compare …` 附上 diff），说得清原因才往下做。
  - 浏览器打开 `http://127.0.0.1:8790`，各页面能渲染。**这一步不要发对话**（会启动真实 Pi，留到第 6 步）。
  - `launchctl print` 里各服务 `state = running`、`runs = 1`。
- **回滚**：停临时 gateway；`ia_remove $GO_LABELS`。

## 第 4 步：定时任务换成 Go

- **需授权**：是。从这一步起每日任务由 Go 版写真实库、发 Discord。
- **前置条件**：第 3 步通过；处在上文说的时间窗里；`lsof "$RUNTIME/pi.lock"` 没有输出。
- **命令**：

  ```bash
  # 卸载并删掉 Python 的定时任务（副本在 $BACKUP；留在原处的话下次登录又会加载），再装 Go 的
  ia_remove local.investment-assistant.daily && ia_install $GO/.local/deploy/launchd local.investment-assistant.go.daily
  launchctl print gui/$UID_/local.investment-assistant.go.daily | grep -E 'state|runs'
  ia_loaded local.investment-assistant.daily && echo "Python 的定时任务还在" || echo "Python 的定时任务已卸载"
  cd $GO && backend/bin/ia daily settings show                  # 只读：连得上库，设置与页面一致
  ```

- **核对项**：Go 的定时任务已加载、没有立即运行（`runs = 0`）；Python 的定时任务不在；`settings show` 的三项与页面设置面板相同。
- **回滚**：

  ```bash
  ia_remove local.investment-assistant.go.daily && ia_install "$BACKUP" local.investment-assistant.daily
  ```

## 第 5 步：`gateway` 接管 8787

- **需授权**：是。
- **前置条件**：第 4 步通过；第 3 步的临时 gateway 已停；`lsof "$RUNTIME/pi.lock"` 没有输出。
- **命令**：

  ```bash
  # 卸掉 Python 页面服务（副本在 $BACKUP），装 gateway，逐个等页面与接口就绪；任一环失败即停
  ia_remove local.investment-assistant && \
  ia_install $GO/.local/deploy/launchd local.investment-assistant.go.gateway && \
  for p in / /api/account /api/today /api/runs /api/settings; do ia_wait_ready http://127.0.0.1:8787$p || break; done
  lsof -nP -iTCP:8787 -sTCP:LISTEN                      # 应当是 gateway，只在 127.0.0.1
  ```

- **核对项**：首页与四个接口都就绪（200）；浏览器逐页看今日操作与简报、账户、行情、计划与持仓、关注、复盘、回测、定时任务、对话列表，设置与工具面板能打开，控制台没有错误；账户数字与切换前一致；在数据页点一次手动采集，能完成（失败而错误是连接类的，看「第 1 步」里的「代理」说明，`.env` 不改，回滚后再议）。
- **回滚**：

  ```bash
  ia_remove local.investment-assistant.go.gateway && ia_install "$BACKUP" local.investment-assistant && ia_wait_ready http://127.0.0.1:8787/
  ```

## 第 6 步：真实 Pi 冒烟

- **需授权**：是（启动真实 Pi，产生模型费用；第二段在真实库里留下一个对话）。
- **前置条件**：第 5 步通过；没有别的 Pi 任务在跑；本机 55433 上能建一个空库。
- **命令**：先在一次性库上跑一轮简报与一轮对话（脚本见 [go-agent](go-agent.md#线上模式---live)）。线上服务占着 8791–8795，所以换端口；`marketdata` 指向没人监听的地址，免得冒烟时的取数落到线上服务上。加 `--live` 并把运行时目录设成线上的：冒烟起的 agent 与线上服务用同一把 `$RUNTIME/pi.lock`，**脚本在编译和连库之前先探这把锁，线上有对话或每日任务在用时直接拒绝（退出 1）、不启动 Pi**；冒烟期间线上对话会拿到 409。

  ```bash
  createdb -h 127.0.0.1 -p 55433 -U <用户> cutover_smoke
  cd $GO && INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://<用户>@127.0.0.1:55433/cutover_smoke \
    INVESTMENT_ASSISTANT_RUNTIME_BASE="$RUNTIME" \
    IA_SERVER_PORT=8890 IA_MARKETDATA_ADDR=127.0.0.1:1 IA_RESEARCH_ADDR=127.0.0.1:8892 \
    IA_PORTFOLIO_ADDR=127.0.0.1:8893 IA_AGENT_ADDR=127.0.0.1:8894 \
    IA_SMOKE_PROVIDER=<提供方> IA_SMOKE_MODEL=<模型> backend/scripts/pi-smoke.sh --live
  dropdb -h 127.0.0.1 -p 55433 -U <用户> cutover_smoke
  # 脚本重新编译了 backend/bin 里的几个程序（同一份源码、不带 fakescript），线上进程不受影响
  # 线上模式下简报的工作目录写在线上的 briefs/<种子交易日>/attempt-N，冒烟完可以留着
  ```

  再在线上页面（`http://127.0.0.1:8787`）新开一个对话，问「用工具查一下我现在的持仓」。回答过程中另开终端：

  ```bash
  ps -Ao command | grep -E 'agent (pi-guard|mcp)|investment_assistant.toolsurface' | grep -v grep | cut -c1-80
  ```

- **核对项**：脚本打印「通过」（或因锁被占用拒绝：等线上任务结束再来，这不是失败）；页面对话有工具卡片、正常结束；进程是 `agent pi-guard` 与 `agent mcp`，没有 `investment_assistant.toolsurface`；对话结束后 `lsof "$RUNTIME/pi.lock"` 没有输出，没有遗留的 `pi` 进程。
- **回滚**：Pi 这一段不通过就做[整体回滚](#整体回滚合并前)；一次性库直接删。

## 第 7 步：观察 3 个定时交易日

- **需授权**：观察本身否；取真实库 dump 做影子对照、手工重跑、回滚需授权。
- **前置条件**：第 6 步通过。
- **命令与核对项**：见下面[观察期](#观察期)。
- **回滚**：见[整体回滚](#整体回滚合并前)。

## 第 8 步：合并进 `main`

- **需授权**：是。推送与打 tag 另行授权。
- **前置条件**：连续 3 个定时交易日观察全部通过；`$MAIN` 工作区干净、在 `main` 上；新开终端的话先设好变量、`source $GO/deploy/cutover-lib.sh`，并 `PRE_MERGE_SHA=$(cat "$BACKUP/pre-merge-sha")`；`PROXY_ARGS` 也要重建：把第 1 步「线上的代理」那一段（`PAGE_PLIST` 到 `PROXY_ARGS+=`，只读 `$BACKUP`）再跑一遍。
- **命令**：整段是**一条** `&&` 链，一次粘贴；任何一环失败，后面的都不执行。前两环先核对：`$GO` 正好在验收的提交上，`main` 自第 1 步之后没动过，不过就不合并。换成从 `$MAIN` 运行要挑没有会话在跑的时候；全部换成功才删旧 worktree，删它是最后一步。

  ```bash
  ia_check_accepted $GO "$ACCEPTED_SHA" && \
  { [ "$(git -C $MAIN rev-parse main)" = "$PRE_MERGE_SHA" ] || { echo "main 在第 1 步之后动过：中止，不合并"; false; }; } && \
  git -C $MAIN merge --ff-only "$ACCEPTED_SHA" && \
  cd $MAIN/backend && go build -o bin/ ./cmd/gateway ./cmd/marketdata ./cmd/research ./cmd/portfolio ./cmd/agent ./cmd/scheduler ./cmd/ia && \
  cd $MAIN/frontend && npm ci && npm run build && \
  cd $MAIN && deploy/render.sh --repo "$MAIN" --home "$HOME" "${PROXY_ARGS[@]}" && \
  ia_reinstall "$MAIN/.local/deploy/launchd" $ALL_GO_LABELS && git -C $MAIN worktree remove --force $GO
  ```

  链停在 `merge` 之前：什么都没改，查清原因再来。停在 `merge` 之后：`main` 已经前进，构建或渲染失败修好后接着做后面几环（不用回滚）；`ia_reinstall` 失败时它会说停在哪个标签、哪一步。**出错的那个标签此时已经卸载、`$AGENTS` 里它的 plist 也删了**（出错的是 gateway 时 8787 没人监听）；它之前的标签已换成 `$MAIN`，之后的仍由 `$GO` 提供，旧 worktree 还在。先把出错的那个装回旧位置：`ia_install $GO/.local/deploy/launchd <出错的标签>`，确认服务恢复，查清原因后再重复 `ia_reinstall …` 那一环。

- **核对项**：`grep -lF "$GO" $AGENTS/*.plist` 没有输出；`git -C $MAIN rev-parse main` 是 `ACCEPTED_SHA`；第 5 步的页面与接口核对再做一遍；下一个定时交易日的任务正常。分支上 `ACCEPTED_SHA` 之后的提交另行处理，分支与开发用 worktree 按项目约定清理。
- **回滚**：合并后 Python 代码已从 `main` 消失，见[合并后的回滚](#合并后的回滚)。不要改写 `main` 的历史。

## 合并后的回滚

第 8 步之后 Python 代码不在 `main` 里了。用第 1 步记下的 `PRE_MERGE_SHA`（合并前的 `main`）单独建一个 Python 检出，让两个 Python LaunchAgent 回到它，不动 `main`、不改库。

- **前置条件**：没有每日任务在跑；新开终端的话先设好变量、`PRE_MERGE_SHA=$(cat "$BACKUP/pre-merge-sha")`、`source $MAIN/deploy/cutover-lib.sh`（`$GO` 已删，用 `$MAIN` 里的）。
- **命令**：

  ```bash
  PY=$HOME/workspaces/investment-assistant-py
  # 整段是一条 && 链，一次粘贴；任何一环失败，后面的都不执行（Go 服务不会被卸载）。
  test -x $MAIN/.venv/bin/python || { echo "$MAIN/.venv 不在：先重建 venv 再回滚，Go 服务保持不动"; false; } && \
  { [ -d $PY ] || git -C $MAIN worktree add --detach $PY "$PRE_MERGE_SHA"; } && \
  ( for f in .env config/local.json .venv; do [ -e $PY/$f ] || ln -s $MAIN/$f $PY/$f || exit 1; done ) && \
  mkdir -p "$BACKUP/post-merge" && \
  ( for l in local.investment-assistant local.investment-assistant.daily; do      # 备份的 plist 里 $MAIN 换成 $PY
      sed "s#$MAIN#$PY#g" "$BACKUP/$l.plist" > "$BACKUP/post-merge/$l.plist" && plutil -lint "$BACKUP/post-merge/$l.plist" || exit 1
    done ) && \
  ia_remove $ALL_GO_LABELS && ia_install "$BACKUP/post-merge" local.investment-assistant local.investment-assistant.daily && \
  ia_wait_ready http://127.0.0.1:8787/
  ```

- **核对项**：同[整体回滚](#整体回滚合并前)的核对项，另加：`launchctl print gui/$UID_/local.investment-assistant | grep -E 'state|pid'` 的程序在 `$PY` 下（`grep -F "$PY" $AGENTS/local.investment-assistant*.plist` 两个文件都列出）。
- **事后**：Python 恢复运行后，`$PY` 保留到你决定再次切换为止；再次切换要从第 1 步重做（`main` 此时已经是 Go 版，所以要先决定怎么处理 `main`——那是另一次决定，不在本手册里）。

## 整体回滚（合并前）

任何一步出问题、要回到切换前时执行（第 8 步之前）。**不改库**：Go 版写下的行 Python 版照常读。

- **前置条件**：没有每日任务在跑（`launchctl print gui/$UID_/local.investment-assistant.go.daily` 不是 `state = running`；对话在跑可以直接停，回答按取消入库）。
- **命令**：

  ```bash
  # 一条 && 链，一次粘贴：卸 Go 没成功就不装 Python（免得两边抢 8787、两个每日任务同时在册）
  ia_remove $ALL_GO_LABELS && \
  ia_install "$BACKUP" local.investment-assistant local.investment-assistant.daily && \
  ia_wait_ready http://127.0.0.1:8787/
  ```

  `ia_remove` 的顺序是 daily、gateway、scheduler、agent、portfolio、research、marketdata，对没装过的标签只是跳过；任何一步失败函数会说停在哪个标签、哪一步，链就停在那里，修好再重复整段（已经处理过的标签不会重复动）。

- **核对项**：

  ```bash
  lsof -nP -iTCP:8787 -sTCP:LISTEN                       # Python 进程
  web -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8787/api/account                # 200
  launchctl print gui/$UID_/local.investment-assistant | grep -E 'state|pid'
  launchctl print gui/$UID_/local.investment-assistant.daily | grep -E 'state|runs'
  lsof -nP -iTCP:8791-8795 -sTCP:LISTEN                  # 没有输出
  pgrep -fl 'backend/bin/'                               # 没有输出（在收尾的工具进程最多留 2 分钟）
  lsof "$RUNTIME/pi.lock"                                # 没有输出
  ```

  当天的定时任务如果已经错过或失败，手工补一次：`cd $MAIN && INVESTMENT_ASSISTANT_RUNTIME_BASE="$RUNTIME" .venv/bin/python -m investment_assistant.daily run`（需授权；已经推送过的内容不会再推）。

## 观察期

每个定时交易日（周二至周六 11:30 之后）逐项核对：

| 项 | 怎么看 | 正常 |
| --- | --- | --- |
| 退出码 | `launchctl print gui/$UID_/local.investment-assistant.go.daily \| grep -E 'runs\|last exit code'` | `runs` 比昨天多 1，`last exit code = 0` |
| 结果行与步骤 | `tail -1 "$RUNTIME/logs/go-daily.stdout.log"`；`grep 'daily: step=' "$RUNTIME/logs/go-daily.stderr.log" \| tail -12` | `status` 为 `final`（没选模型为 `draft`），`pushed` 为真；没有 `status=failed` |
| 简报行 | 页面「定时任务」，或查 `v3_briefs` 当天一行 | 状态 `final`，推送时间非空，没有错误 |
| 简报文件 | `ls -l "$RUNTIME/briefs/"` | 当天的 `.draft.md` 与 `.md`（配置了 `v3.briefs_dir` 时看那里） |
| 推送 | 看 Discord | 简报一条（超长分段），周末日另有周报一条；没有重复 |
| 锁 | `lsof "$RUNTIME/pi.lock"`、`pgrep -fl 'pi-guard\|agent mcp'` | 任务结束后都没有输出 |
| 日志 | `grep -iE 'panic\|error\|失败' "$RUNTIME"/logs/go-*.stderr.log \| tail` | 没有新的、说不清原因的行 |
| 服务存活 | 六个常驻服务的 `launchctl print`，加第 3 步的健康检查 | `state = running`，`runs` 不涨 |
| 影子对照 | 任务跑完后取一份 `pg_dump -Fc`（命令同第 1 步），跑 [go-daily 的影子运行](go-daily.md#影子运行)（Python 一侧要保留 Python 的检出，见 [go-shadow-run](go-shadow-run.md#前提)） | 零差异 |

**回滚的情形**（出现任一条就做整体回滚，查清后重新从第 1 步走）：

- 定时任务退出非 0，当天手工再跑一次 `cd $GO && INVESTMENT_ASSISTANT_RUNTIME_BASE="$RUNTIME" backend/bin/ia daily run`（第 8 步之后在 `$MAIN`）仍不成功；
- 到当天 13:00 还没有收到简报推送，或收到重复推送；
- 日志出现「数据库不一致」或「运行时目录不一致」；
- 影子对照在体检、计划、信号、持仓复查或推送内容上出现差异；
- 页面的账户、计划、持仓数字与账本对不上，或记账写入失败；
- 任一常驻服务反复重启，或会话结束后遗留 `pi` 进程、`pi.lock` 一直被占。

观察期里单个交易日出了问题并回滚，3 个交易日从头计。

## 附录 A：Python 版的两个 LaunchAgent

合并后仓库里不再有 Python 版的 plist 模板，这里写下它们是什么样的，以便回滚、重新加载与手工补跑。**取值以第 1 步备份在 `$BACKUP` 的两个文件为准**；这里不写任何 webhook 或密钥的值（它们在 `.env` 里，不在 plist 里）。

| | 页面服务 | 每日任务 |
| --- | --- | --- |
| 标签 | `local.investment-assistant` | `local.investment-assistant.daily` |
| 程序与参数 | `./start.command`（经 `scripts/start_local.py` 起 `investment_assistant.api.server`，读仓库根的 `.env`，强制监听 127.0.0.1，端口 `HERMES_DASHBOARD_PORT`，默认 8787） | `仓库根/.venv/bin/python -m investment_assistant.daily run --env-file 仓库根/.env` |
| 工作目录 | 仓库根（`$MAIN`；合并后的回滚是 `$PY`） | 仓库根（同上；包没装进 venv，必须设工作目录才找得到模块） |
| 环境变量（只列变量名） | 以备份为准：`plutil -extract EnvironmentVariables xml1 -o - "$BACKUP/local.investment-assistant.plist" \| grep '<key>'`；常见的有 `INVESTMENT_ASSISTANT_RUNTIME_BASE`、`PI_CODING_AGENT_DIR`、`PATH`，以及代理变量 | `INVESTMENT_ASSISTANT_RUNTIME_BASE`（必须与页面服务的取值相同，两边共用其下的 `pi.lock` 与简报目录）、`PI_CODING_AGENT_DIR`、`PATH`；没有代理变量 |
| 保活 | `RunAtLoad` + `KeepAlive` | 不常驻 |
| 触发 | 登录后常驻 | `StartCalendarInterval`：周二至周六（`Weekday` 2–6）北京时间 11:30，美股收盘后的早晨各一次 |
| 日志 | `$RUNTIME/logs/service.stdout.log`、`service.stderr.log` | `$RUNTIME/logs/daily.stdout.log`、`daily.stderr.log` |

**重新加载的正确写法**（不用 `launchctl load/unload`）：

```bash
launchctl bootout gui/$UID_/<标签>                      # 卸载；plist 留在 $AGENTS 里的话下次登录仍会加载
launchctl bootstrap gui/$UID_ $AGENTS/<标签>.plist       # 加载
launchctl kickstart -k gui/$UID_/<标签>                  # 已加载时重启（杀掉现有进程再起）
```

**手工补跑 Python 每日任务**（需授权；在 Python 检出里执行：合并前是 `$MAIN`，合并后的回滚之后是 `$PY`；一定带上运行时目录）：

```bash
cd $MAIN && INVESTMENT_ASSISTANT_RUNTIME_BASE="$RUNTIME" .venv/bin/python -m investment_assistant.daily run --env-file $MAIN/.env
```

## 附录 B：合并后清理清单

合并并观察结束后，另行决定（本手册不替你做）：

- **gateway 的 Python 上游代理**：`PythonUpstream` 配置、环境变量 `IA_PYTHON_UPSTREAM`、日志里的「python → …」行。第 6 期**保留不改**；Python 页面服务不再运行之后，该代理没有上游，到时再决定是否删。
- **`$PY` worktree**（合并后的回滚才会建）：Python 恢复运行期间保留；确认不再需要回到 Python 版后 `git -C $MAIN worktree remove --force $PY`。
- **`$BACKUP`**（`$RUNTIME/launchagents-python/`，含两个 Python plist、`pre-merge-sha`、`post-merge/`）：观察期结束后至少再保留一个月，之后可以删；删之前确认已不需要回滚。
- **`$MAIN/.local/cutover/` 里的 dump**：同样按保留期限处理；dump 里有账户数据，只放在 `.local/`。
