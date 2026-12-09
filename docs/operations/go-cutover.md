# 切换到 Go 版

把本机线上从 Python 版换到 Go 版的步骤。**本仓库的任何脚本都不会替你执行这些步骤**；标着「需授权」的步骤在执行前要先得到使用者同意。哪些命令在一次性环境里演练过，见各期运行目录里的演练记录。

- 任何一步的核对项不通过：做该步的回滚；拿不准就做[整体回滚](#整体回滚)。
- 切换与回滚都**不改库结构**：本期没有新迁移，Go 版与 Python 版读写同一套表。
- 第 4–6 步要在**没有定时触发的时间窗**里连着做完（例如周六 11:30 的任务跑完之后到周二 11:30 之前），让真实 Pi 冒烟发生在第一次 Go 定时任务之前。

```mermaid
flowchart LR
  S1[1 备份] --> S2[2 构建与渲染] --> S3[3 装领域服务<br/>临时端口冒烟] --> S4[4 定时任务换 Go]
  S4 --> S5[5 gateway 接管 8787] --> S6[6 真实 Pi 冒烟] --> S7[7 观察 3 个交易日] --> S8[8 合并进 main]
  S3 & S4 & S5 & S6 & S7 -.出问题.-> R[整体回滚到 Python]
```

## 服务从哪里运行

切换期间 `main` 检出里还是线上在跑的 Python 版，Go 版**不从那里运行**：从 `go-react-migration` 分支上验收过的提交，单独建一个固定的 worktree（游离 HEAD，不会被别处的开发带着走）。

| 项 | 取值 |
| --- | --- |
| 运行目录 | `~/workspaces/investment-assistant-go`（下文记 `$GO`） |
| 主检出 | `~/workspaces/investment-assistant`（下文记 `$MAIN`） |
| `.env` | `$GO/.env` 是指向 `$MAIN/.env` 的符号链接，**不复制** |
| 配置 | `$GO/config/local.json` 是指向 `$MAIN/config/local.json` 的符号链接 |
| 同一个库 | 全部进程从同一个 `.env` 读库地址；每日任务开跑前比对各服务的 `/internal/dbid` 指纹，不一致就退出、不写不推 |
| 同一个运行时目录 | 全部 plist 写着同一个 `INVESTMENT_ASSISTANT_RUNTIME_BASE`（`~/Library/Application Support/investment-assistant`），与 Python 版相同，所以 `pi.lock` 与简报目录两版共用 |
| 合并进 `main` 之后 | 改从 `$MAIN` 构建与运行（第 8 步），删掉 `$GO` |

下文命令按 zsh 写。先在要用的终端里设好变量：

```bash
setopt interactivecomments       # 让下文命令里的 # 注释可以直接粘贴
MAIN=$HOME/workspaces/investment-assistant
GO=$HOME/workspaces/investment-assistant-go
RUNTIME="$HOME/Library/Application Support/investment-assistant"
AGENTS=$HOME/Library/LaunchAgents
BACKUP="$RUNTIME/launchagents-python"
UID_=$(id -u)
GO_SERVICES=(marketdata research portfolio agent scheduler)   # gateway 在第 5 步、daily 在第 4 步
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
- 每日任务（`ia daily run`）不常驻，到点由 launchd 起一次；它**持锁之后、写任何东西之前**逐个检查服务健康与库指纹。`research`、`portfolio` 不在或连的是别的库：退出 2，不写、不推；`agent`、`marketdata` 不在：记日志继续，当天的会话按失败处理 / 用库里的数据。完整的表见 [go-daily](go-daily.md#开跑前检查)。
- 看某个服务是不是在反复重启（`runs` 一直涨、`last exit code` 非 0 就是）：

  ```bash
  launchctl print gui/$UID_/local.investment-assistant.go.agent | grep -E 'state|pid|runs|last exit code'
  ```

## 第 1 步：备份真实库与现有 LaunchAgent

- **需授权**：是（读真实库）。
- **前置条件**：没有进行中的每日任务、事实任务或对话（`lsof "$RUNTIME/pi.lock"` 没有输出）。
- **命令**：

  ```bash
  mkdir -p $MAIN/.local/cutover "$BACKUP"
  cd $MAIN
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
  python3 -c '
  import json
  for name, section in json.load(open("config/local.json")).items():
      if isinstance(section, dict):
          for key, value in section.items():
              if key.endswith(("_dir", "_path")):
                  print(f"{name}.{key} = {value}")
  '
  scutil --proxy | grep -E 'HTTPSEnable|HTTPSProxy|HTTPSPort'
  ```

- **核对项**：
  - dump 非空，`pg_restore --list` 能读；记下大小与 sha256。
  - 两个 plist 里出现的变量，Go 模板里没有的（常见是代理变量、`INVESTMENT_ASSISTANT_CONFIG`）已经写在 `.env` 里。
  - `v3.briefs_dir` 没设置，或是**绝对路径**。是相对路径的话两版会解析出不同的 `pi.lock`，改成绝对路径并重启 Python 页面服务后再往下做；其他相对的目录项同样处理。
  - `.env` 里没有 `IA_PYTHON_UPSTREAM`、`IA_*_ADDR`；`HERMES_DASHBOARD_PORT` 没设或为 8787。
  - **代理**：推送、Nasdaq、SEC、FRED 两版取法相同（见 [go-daily](go-daily.md)「代理」）：没有任何代理变量时用 macOS 系统代理，`scutil` 开着就不用另配。Yahoo 与 Pi 两版都不读系统代理；Go 的 Yahoo 客户端只认 `HTTPS_PROXY` / `https_proxy`，现在靠 `ALL_PROXY` 等别的变量访问 Yahoo 的话，在 `.env` 里补上 `HTTPS_PROXY`。
- **回滚**：本步只读、只复制，不需要。

## 第 2 步：构建与渲染 plist

- **需授权**：否（只在 `$GO` 里生成文件）。
- **前置条件**：第 1 步通过；装有 Go、Node。
- **命令**：

  ```bash
  git -C $MAIN worktree add --detach $GO go-react-migration
  ln -s $MAIN/.env $GO/.env
  ln -s $MAIN/config/local.json $GO/config/local.json
  cd $GO/backend && go build -o bin/ ./cmd/gateway ./cmd/marketdata ./cmd/research ./cmd/portfolio ./cmd/agent ./cmd/scheduler ./cmd/ia
  cd $GO/frontend && npm ci && npm run build
  cd $GO && deploy/render.sh --repo "$GO" --home "$HOME"
  git -C $GO diff --stat main -- investment_assistant migrations
  ```

  **不要**带 `-tags fakescript` 构建。

- **核对项**：`backend/bin/` 下七个可执行文件；`frontend/dist/index.html` 非空；`.local/deploy/launchd/` 下七个 plist，其中路径都指向 `$GO`；最后一条没有输出（Python 代码与迁移和 `main` 相同，不需要执行迁移）。
- **回滚**：`git -C $MAIN worktree remove --force $GO`。

## 第 3 步：装领域服务，经临时端口冒烟

Python 版照常在 8787 服务、定时任务照常。

- **需授权**：是（加载 LaunchAgent，服务连真实库）。
- **前置条件**：第 2 步通过；8790–8795 空闲。
- **命令**：

  ```bash
  mkdir -p "$RUNTIME/logs"
  for s in $GO_SERVICES; do
    cp $GO/.local/deploy/launchd/local.investment-assistant.go.$s.plist $AGENTS/
    launchctl bootstrap gui/$UID_ $AGENTS/local.investment-assistant.go.$s.plist
  done
  for port in 8791 8792 8793 8794 8795; do curl -fsS --noproxy '*' http://127.0.0.1:$port/internal/healthz; echo " :$port"; done
  for port in 8791 8792 8793 8794; do curl -fsS --noproxy '*' http://127.0.0.1:$port/internal/dbid; echo " :$port"; done

  # 临时 gateway：另开一个终端（同样先设好上面的变量），在前台跑，冒烟完 Ctrl-C
  cd $GO && IA_SERVER_PORT=8790 IA_STATIC_DIR=$GO/frontend/dist HERMES_DASHBOARD_HOST=127.0.0.1 \
    INVESTMENT_ASSISTANT_RUNTIME_BASE="$RUNTIME" backend/bin/gateway

  # 回到原终端：只读接口逐个与 Python 版对比（cutoff_at 是请求时刻，两次必然不同）
  view() { web "$1" | python3 -m json.tool --sort-keys | grep -v '"cutoff_at"'; }
  for p in /api/account /api/today /api/briefs/latest /api/plans /api/watchlist /api/runs /api/ledger \
           /api/retrospect /api/market /api/backtest /api/settings /api/chats; do
    diff <(view http://127.0.0.1:8787$p) <(view http://127.0.0.1:8790$p) >/dev/null && echo "一致 $p" || echo "不一致 $p"
  done
  ```

- **核对项**：
  - 五个健康检查都是 `{"status":"ok"}`，四个指纹相同。
  - 只读接口都一致；不一致的逐个看差别（`diff` 去掉 `>/dev/null`），说得清原因才往下做。
  - 浏览器打开 `http://127.0.0.1:8790`，各页面能渲染。**这一步不要发对话**（会启动真实 Pi，留到第 6 步）。
  - `launchctl print` 里各服务 `state = running`、`runs = 1`。
- **回滚**：停临时 gateway；

  ```bash
  for s in $GO_SERVICES; do
    launchctl bootout gui/$UID_/local.investment-assistant.go.$s
    rm $AGENTS/local.investment-assistant.go.$s.plist
  done
  ```

## 第 4 步：定时任务换成 Go

- **需授权**：是。从这一步起每日任务由 Go 版写真实库、发 Discord。
- **前置条件**：第 3 步通过；处在上文说的时间窗里；`lsof "$RUNTIME/pi.lock"` 没有输出。
- **命令**：

  ```bash
  launchctl bootout gui/$UID_/local.investment-assistant.daily
  rm $AGENTS/local.investment-assistant.daily.plist     # 副本在 $BACKUP；留在原处的话下次登录又会加载
  cp $GO/.local/deploy/launchd/local.investment-assistant.go.daily.plist $AGENTS/
  launchctl bootstrap gui/$UID_ $AGENTS/local.investment-assistant.go.daily.plist
  launchctl print gui/$UID_/local.investment-assistant.go.daily | grep -E 'state|runs'
  launchctl print gui/$UID_/local.investment-assistant.daily    # 应当报找不到
  cd $GO && backend/bin/ia daily settings show                  # 只读：连得上库，设置与页面一致
  ```

- **核对项**：Go 的定时任务已加载、没有立即运行（`runs = 0`）；Python 的定时任务不在；`settings show` 的三项与页面设置面板相同。
- **回滚**：

  ```bash
  launchctl bootout gui/$UID_/local.investment-assistant.go.daily
  rm $AGENTS/local.investment-assistant.go.daily.plist
  cp "$BACKUP"/local.investment-assistant.daily.plist $AGENTS/
  launchctl bootstrap gui/$UID_ $AGENTS/local.investment-assistant.daily.plist
  ```

## 第 5 步：`gateway` 接管 8787

- **需授权**：是。
- **前置条件**：第 4 步通过；第 3 步的临时 gateway 已停；`lsof "$RUNTIME/pi.lock"` 没有输出。
- **命令**：

  ```bash
  launchctl bootout gui/$UID_/local.investment-assistant
  rm $AGENTS/local.investment-assistant.plist           # 副本在 $BACKUP
  lsof -nP -iTCP:8787 -sTCP:LISTEN                      # 应当没有输出
  cp $GO/.local/deploy/launchd/local.investment-assistant.go.gateway.plist $AGENTS/
  launchctl bootstrap gui/$UID_ $AGENTS/local.investment-assistant.go.gateway.plist
  lsof -nP -iTCP:8787 -sTCP:LISTEN                      # 应当是 gateway，只在 127.0.0.1
  web -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8787/
  for p in /api/account /api/today /api/runs /api/settings; do
    web -o /dev/null -w "%{http_code} $p\n" http://127.0.0.1:8787$p
  done
  ```

- **核对项**：首页与四个接口 200；浏览器逐页看今日操作与简报、账户、行情、计划与持仓、关注、复盘、回测、定时任务、对话列表，设置与工具面板能打开，控制台没有错误；账户数字与切换前一致。
- **回滚**：

  ```bash
  launchctl bootout gui/$UID_/local.investment-assistant.go.gateway
  rm $AGENTS/local.investment-assistant.go.gateway.plist
  cp "$BACKUP"/local.investment-assistant.plist $AGENTS/
  launchctl bootstrap gui/$UID_ $AGENTS/local.investment-assistant.plist
  web -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8787/
  ```

## 第 6 步：真实 Pi 冒烟

- **需授权**：是（启动真实 Pi，产生模型费用；第二段在真实库里留下一个对话）。
- **前置条件**：第 5 步通过；没有别的 Pi 任务在跑；本机 55433 上能建一个空库。
- **命令**：先在一次性库上跑一轮简报与一轮对话（脚本见 [go-agent](go-agent.md#真实-pi-冒烟backendscriptspi-smokesh)）。线上服务占着 8791–8795，所以换端口；`marketdata` 指向没人监听的地址，免得冒烟时的取数落到线上服务上。

  ```bash
  createdb -h 127.0.0.1 -p 55433 -U <用户> p5_smoke
  cd $GO && INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://<用户>@127.0.0.1:55433/p5_smoke \
    IA_SERVER_PORT=8890 IA_MARKETDATA_ADDR=127.0.0.1:1 IA_RESEARCH_ADDR=127.0.0.1:8892 \
    IA_PORTFOLIO_ADDR=127.0.0.1:8893 IA_AGENT_ADDR=127.0.0.1:8894 \
    IA_SMOKE_PROVIDER=<提供方> IA_SMOKE_MODEL=<模型> backend/scripts/pi-smoke.sh
  dropdb -h 127.0.0.1 -p 55433 -U <用户> p5_smoke
  # 脚本重新编译了 backend/bin 里的几个程序（同一份源码、不带 fakescript），线上进程不受影响
  ```

  再在线上页面（`http://127.0.0.1:8787`）新开一个对话，问「用工具查一下我现在的持仓」。回答过程中另开终端：

  ```bash
  ps -Ao command | grep -E 'agent (pi-guard|mcp)|investment_assistant.toolsurface' | grep -v grep | cut -c1-80
  ```

- **核对项**：脚本打印「通过」；页面对话有工具卡片、正常结束；进程是 `agent pi-guard` 与 `agent mcp`，没有 `investment_assistant.toolsurface`；对话结束后 `lsof "$RUNTIME/pi.lock"` 没有输出，没有遗留的 `pi` 进程。
- **回滚**：Pi 这一段不通过就做[整体回滚](#整体回滚)；一次性库直接删。

## 第 7 步：观察 3 个定时交易日

- **需授权**：观察本身否；取真实库 dump 做影子对照、手工重跑、回滚需授权。
- **前置条件**：第 6 步通过。
- **命令与核对项**：见下面[观察期](#观察期)。
- **回滚**：见[整体回滚](#整体回滚)。

## 第 8 步：合并进 `main`

- **需授权**：是。推送与打 tag 另行授权。
- **前置条件**：连续 3 个定时交易日观察全部通过；`$MAIN` 工作区干净、在 `main` 上。
- **命令**：

  ```bash
  git -C $MAIN merge --ff-only go-react-migration
  cd $MAIN/backend && go build -o bin/ ./cmd/gateway ./cmd/marketdata ./cmd/research ./cmd/portfolio ./cmd/agent ./cmd/scheduler ./cmd/ia
  cd $MAIN/frontend && npm ci && npm run build
  cd $MAIN && deploy/render.sh --repo "$MAIN" --home "$HOME"
  # 挑没有会话在跑的时候，逐个换成从 $MAIN 运行
  for s in $GO_SERVICES gateway daily; do
    launchctl bootout gui/$UID_/local.investment-assistant.go.$s
    cp $MAIN/.local/deploy/launchd/local.investment-assistant.go.$s.plist $AGENTS/
    launchctl bootstrap gui/$UID_ $AGENTS/local.investment-assistant.go.$s.plist
  done
  git -C $MAIN worktree remove --force $GO
  ```

- **核对项**：`grep -lF "$GO" $AGENTS/*.plist` 没有输出；第 5 步的页面与接口核对再做一遍；下一个定时交易日的任务正常。分支与开发用 worktree 按项目约定清理。
- **回滚**：合并后 Python 代码仍原样在 `main` 里，[整体回滚](#整体回滚)照用。不要改写 `main` 的历史。

## 整体回滚

任何一步出问题、要回到切换前时执行。**不改库**：Go 版写下的行 Python 版照常读。

- **前置条件**：没有每日任务在跑（`launchctl print gui/$UID_/local.investment-assistant.go.daily` 不是 `state = running`；对话在跑可以直接停，回答按取消入库）。
- **命令**：

  ```bash
  for s in daily gateway scheduler agent portfolio research marketdata; do
    launchctl bootout gui/$UID_/local.investment-assistant.go.$s 2>/dev/null
    rm -f $AGENTS/local.investment-assistant.go.$s.plist
  done
  cp "$BACKUP"/local.investment-assistant.plist "$BACKUP"/local.investment-assistant.daily.plist $AGENTS/
  launchctl bootstrap gui/$UID_ $AGENTS/local.investment-assistant.plist
  launchctl bootstrap gui/$UID_ $AGENTS/local.investment-assistant.daily.plist
  ```

  `bootstrap` 报已经加载，说明那一个没有被换掉过，忽略即可。

- **核对项**：

  ```bash
  lsof -nP -iTCP:8787 -sTCP:LISTEN                       # Python 进程
  web -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8787/                            # 200
  web -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8787/api/account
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
| 影子对照 | 任务跑完后取一份 `pg_dump -Fc`（命令同第 1 步），跑 [go-daily 的影子运行](go-daily.md#影子运行) | 零差异 |

**回滚的情形**（出现任一条就做整体回滚，查清后重新从第 1 步走）：

- 定时任务退出非 0，当天手工再跑一次 `cd $GO && INVESTMENT_ASSISTANT_RUNTIME_BASE="$RUNTIME" backend/bin/ia daily run`（第 8 步之后在 `$MAIN`）仍不成功；
- 到当天 13:00 还没有收到简报推送，或收到重复推送；
- 日志出现「数据库不一致」；
- 影子对照在体检、计划、信号、持仓复查或推送内容上出现差异；
- 页面的账户、计划、持仓数字与账本对不上，或记账写入失败；
- 任一常驻服务反复重启，或会话结束后遗留 `pi` 进程、`pi.lock` 一直被占。

观察期里单个交易日出了问题并回滚，3 个交易日从头计。
