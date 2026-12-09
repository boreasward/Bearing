# 第 5 期审查遗留台账（AC-18）

R5-D1–D7、R5-S1–S5 每条一行。提交为各任务的短 SHA；T10 的 SHA 在本任务提交之后才有，这里写 `T10`（见 `03-coding-1.md`）。没有「待定」。

| 编号 | 内容 | 状态 | 提交 | 证明 |
| --- | --- | --- | --- | --- |
| R5-D1 | 代理只给 agent（对话），其余服务与每日任务不设 | 已修 | T1 `c705a802`；T10 手册 | `backend/scripts` 的 `TestRenderProxyPerService`（agent 的 plist 含三个变量、其余六个无论给不给代理都不含）；`TestCutoverManual`、`TestCutoverManualCopiesTheProxy`（手册不写 `.env`、第 1 步读两个 plist、渲染传 `PROXY_ARGS`）；演练记录 `cutover-rollback-rehearsal.md` 场景 A 第 2 步 |
| R5-D2 | 手册里 Go worktree 与合并钉在 `ACCEPTED_SHA` | 已修 | T2 `5c1a22ea`；T10 | `TestCutoverAcceptedSha`；`TestCutoverManual`（不再有 `worktree add --detach $GO go-react-migration`、`merge --ff-only go-react-migration`）、`TestCutoverManualRemovesTheOldWorktreeLast`；演练场景 B1（`ACCEPTED_SHA` 不符中止、零 launchctl 调用）、B2（`main` 动过中止） |
| R5-D3 | 重装循环出错即停、等标签消失、核对 running、旧 worktree 最后删 | 已修 | T2 `5c1a22ea`；T10 | `TestCutoverReinstallStopsAtFailure`、`TestCutoverWaitsForGone`、`TestCutoverInstallDailyOnlyLoaded`、`TestCutoverNeedsAgentsDir`；`TestCutoverManualRemovesTheOldWorktreeLast`（`ia_reinstall … && worktree remove` 同一条 `&&` 链）；演练场景 B3（`bootstrap` 失败停下、后面的标签没碰、旧 worktree 仍在，修好后重复那一环收尾） |
| R5-D4 | 页面接口对照先比状态码，两边 200 才 diff | 已修 | T2 `5c1a22ea`；T10 | `TestCutoverCompare`（401/401、200/500、200/200）；手册第 3 步用 `ia_compare`、不再有 `python3 -m json.tool`（`TestCutoverManual`） |
| R5-D5 | 真实 Pi 冒烟用线上运行时目录与同一把 `pi.lock`，被占时不启动 Pi | 已修 | T3 `a016b293`；T10 手册第 6 步 | `TestPiSmokeLiveLock`（不设运行时目录拒绝；锁被外部持有时退出非 0、输出含 `pi.lock` 与持有者、假 `go` 与假 Pi 都没被调用；锁空闲时越过检查进入编译）。**「锁空闲时 Pi 被启动一次」由两类测试共同证明**：① `TestPiSmokeLiveLock` 的「越过锁检查、第一个外部调用是 `go`」；② agent 与 `runlock` 已有的「同一运行时目录被占就拒绝」——`TestAcquireBusy`、`TestPythonStyleHolderBlocksGo`、`TestGoHolderBlocksPythonStyle`（T7 后改用按 `lock.py` 语义持锁的 Go 子进程）。没有真实 Pi 冒烟（本期禁止） |
| R5-D6 | `bootstrap` 之后的检查点带超时重试 | 已修 | T2 `5c1a22ea`；T10 | `TestCutoverWaitReady`（延迟 3 秒才监听时约 3 秒通过；永不监听时到时失败）；手册第 3、5、8 步与回滚都用 `ia_wait_ready`（`TestCutoverManual`） |
| R5-D7 | compose 显式 Pi 路径与 `HOME`（`user: "1000:1001"` 不落到 `/.local/bin/pi`） | 已修 | T1 `c705a802` | `TestComposeFile`；`docker build` 本机验证见 `deploy-verification.md`（只验证镜像能构建，没有 `compose up`） |
| R5-S1 | agent 不可用时 `ia daily run` 不能把没有模型内容的简报定稿并推送 | 已修 | T4 `f7664673` | `TestAgentUnavailableNotPushed`（传输错误、5xx、409、200+`cancelled` 各一例，退出 1、不推送、不写 `pushed_final_at`）、`TestAgentUnavailableThenRerun`（恢复后重跑推送一次，已推送不重推）、`TestNoModelDay`（无模型日不回归）、`TestBriefRunShutdownAnswers503`、`TestTurnsClosed` |
| R5-S2 | 每日任务整次运行有总时限与各调用超时 | 已修 | T5 `1a57749a` | `TestRunDailyTimeout`、`TestTimeoutDuringSession`、`TestTimeoutDuringPushFinishesMessage`（推送不被切成半截）、`TestDefaultTimeout`、`TestTimeoutFromEnv`；agent 侧 `TestAgendaBoundedAfterCancel`；默认值与配置方式见 `go-daily.md`「总时限」 |
| R5-S3 | systemd 的每日任务单元依赖六个服务单元 | 已修 | T1 `c705a802` | `TestSystemdUnits`（六个单元名都在 `After=` 与 `Wants=` 里） |
| R5-S4 | lease 校验失败不自己拿锁；两个服务的运行时目录不一致时拒绝开跑 | 已修 | T4 `f7664673` | `TestBriefRunLeaseInvalid`（409 `lease_invalid`，不加锁）、`TestHealthzRuntimeBase`、`TestHealth`（`internal/clients`）、`TestPreflightRuntimeBase`（不同目录退出 1，信息含两个目录；agent 没报该字段时记 `skipped`） |
| R5-S5 | scheduler 被 `SIGKILL` 后 agent 收尾期间对话仍能起一轮 | **仅文档：选 (b)，登记为已知残余风险，不修** | T5 `1a57749a` | `go-daily.md`「已知残余风险」一节：窗口大小（Pi 最多 5 秒、`agent mcp` 收尾最多 2 分钟）、后果（同一时段多一轮对话，各自事务内的写入仍完整）、不修的理由（`SIGKILL` 只来自人工 `kill -9` 或系统强杀；有了总时限，正常停止都走取消；收尾锁要跨 `runlock`、agent 与第 5 期互斥证明，收益只覆盖这个窗口） |
