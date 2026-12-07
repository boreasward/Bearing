# 编码报告（第 1 轮）

- 运行：Go+React 第 1+2 期 读写页面
- 分支：`team/20261207-1049-go-react-1-2`，基准提交 `4658a65`，共 32 个提交，没有合并、没有推送、没有改写提交
- 结果：T1–T26 全部完成。只认固定库名的 37 个 Python 用例经用户同意临时建 `workbench_test` 补跑通过。验证数字见 [final-verification.md](final-verification.md)，页面对照见 [page-parity.md](page-parity.md)

```mermaid
flowchart LR
  B[浏览器] --> G["gateway :8790<br/>鉴权 · 静态文件 · 路由表"]
  G -->|"今日 · 计划 · 账户 · 账本 · 复盘 · 7 个写接口"| PF["portfolio :8793"]
  G -->|"关注 · 信号统计 · 行情 · 回测 · 任务记录"| RS["research :8792"]
  G -->|"简报 · 对话 · 设置"| PY[Python]
  PF <-->|内部接口| RS
  RS -->|需现场体检的关注请求| PY
  PF --> DB[(PostgreSQL)]
  RS --> DB
```

## 任务与提交

| 任务 | 内容 | 提交 | 覆盖 AC |
| --- | --- | --- | --- |
| T1 | 第 0 期审查遗留四条 | `ef23d4f` | 1–5 |
| T2 | 网关路由表：精确模式优先、前缀兜底 | `1e62c0f` | 9–14、42 |
| T3 | 接口快照 51 份、`seed.sql`、空库快照 | `9bb0817` | 19、23–26 |
| T4 | `pyapi`、`contracttest`、助手配置读取；审查修复（写接口只收 JSON 类型） | `6c54aa7`、`6df03ce` | 20–22 |
| T5 | `domain/basis`、`targets`、`account` 与金样 | `e3fc1ac` | 20、43–47 |
| T6 | `domain/plan` 与交易日历副本 | `1b34b64` | 44、45、47 |
| T7 | `domain/retrospect` | `6e8d3b5` | 44、45、47 |
| T8 | `portfolio` 骨架、账户与账本读接口 | `1015c7b` | 6、8、17–21 |
| T9 | 计划读接口、内部接口、`clients/portfolio` | `3c6370b` | 7、15、16、21 |
| T10 | `research` 骨架与关注、信号统计、市场、任务记录 | `70f50d1` | 6–8、18、19、21 |
| T11 | 回测三接口 | `957f4dd` | 18、19、21 |
| T12 | 复盘读接口 | `287a681` | 18、19、21、47 |
| T13 | `GET /api/today` | `8d038bf` | 11、18、19、21 |
| T14 | 写接口：出入金、对账、作废、挂单确认、上调止损、取消计划 | `e2ada6d` | 35–37、39–41 |
| T15 | `POST /api/trades` | `c6a9b99` | 35–38 |
| T16 | 写操作 Python/Go 对照 | `8bf4576` | 48–51 |
| T17 | 通用层组件、领域原语、状态词汇、组件画廊 | `4780a3e` | 32、33 |
| T18 | 壳、路由、接口层；右侧四个面板；两处修复 | `dcc5bd2`、`c585bf3`、`642e607`、`8c3ced0` | 27、28、33、34 |
| T19 | 今日、计划、账户页 | `8ef2139` | 29、30、33 |
| T20 | 关注、行情、复盘、回测、任务页；分包与缺值显示修复 | `1a2b623`、`8828464`、`f2ccdc0` | 29、30、33 |
| T21 | 对话历史与设置查看（只读） | `1825af3` | 29、31、33 |
| T22 | 写操作 | `fcf5260` | 52–55、57 |
| T23 | 设置面板 | `979a028` | 56 |
| T24 | `dev.sh` 起四个服务并自检，同步文档 | `1f7c4b2` | 64、65 |
| T25 | 页面对照脚本与对照 | `54a4a72` | 58、59 |
| T26 | 全量验证与代码审查（审查修复记在各任务号下）；导出脚本不再触发已删表名守护 | `5afeee1` | 60–63、66–70 |

AC-51（写操作双跑对照）：`34 steps, 0 differences`；`v3_trades` 11、`v3_cash_flows` 3、`v3_equity` 1、`v3_voids` 4、`v3_plans` 6、`v3_plan_events` 19 行逐表一致，两个对照库结束后已删除。收尾时在最终代码上重跑，结果相同。

## 收尾审查发现并已修复的问题

| 问题 | 影响 | 修复 |
| --- | --- | --- |
| 写接口不看 `Content-Type`，`text/plain` 的请求体照样当 JSON 写库 | 跨站请求伪造：网关默认不设口令时，别的网页能直接往账本写；也与 Python 不一致 | `6df03ce` |
| 右侧面板只有占位文字 | 旧版每页默认带着的仪表数字在新版看不到 | `642e607` |
| 缺值时页面打出 `null`；周选择器显示与旧版不同 | 页面显示错误 | `f2ccdc0` |
| 成交、作废、取消计划后市场数据不重读 | 行情页与面板的持仓、待入场行过期 | `8c3ced0` |
| 新增导出脚本让 Python 的「已删表名」守护测试失败 | Python 全量回归变红 | `5afeee1` |

没有派审查子代理（本角色不许派代理），审查由实现者自己做，独立性有限，建议 QA 阶段重点看写路径。

## 与设计、任务描述的出入

**过程**

- T3 的快照是先探索后补测试；T5 的 `basis` / `targets` / `account` 先实现后写测试（用变异检查过测试能失败）；T9、T10、T11、T14 有少量实现之后补的测试。
- 提交署名按 `input.md` 与 AC-70 用 `Claude Opus 5.5`。运行中途会话模型换成了 Sonnet 5.5，系统提示的署名是 Sonnet 5.5；按用户的要求保持 Opus 5.5。

**后端**

- 助手配置默认路径用 Python 的部署路径 `/opt/hermes-investment-assistant/config/investment-assistant.json`；架构 §3.2 写的是 `<仓库根>/config/investment-assistant.json`。
- Go 不接受 JSON 里的 `NaN` / `Infinity` 和带小数秒的时区偏移。
- 金样不比对负零。
- 文件与 `tasks.json` 略有不同：多了 `service/write.go`、`isoformat.go`，成交处理在 `handler/writes.go`；反向代理移到 `platform/httpserver`，`CloseValue` 移到 `domain/basis`，`retrospect.Bar` 带 `Volume`；`analysis/levels.go` 从 T12 挪到 T15。

**前端**

- 对话只读：没有「新开对话」「带进对话」「就这个继续问」，结果卡里没有写按钮；首页 `#` 显示只读的对话列表（旧版是新对话空白页）；工具结果不做懒加载；`no_chat` 显示中文说明。
- 写操作第一步带 `confirmed: false`。AC-52 写的是「不带 `confirmed`」，但 Python 与 Go 的接口都要求这个键，不带会 400；旧版也是带 `false`。
- 同一份输入提交失败后重试沿用原 `request_id`（旧版每次换新的）。
- 写后失效范围大于 AC-55 列出的。
- 作废入口是新做的（旧版没有），只有成交与出入金可作废（对账记录按规则不可作废）。
- 写操作错误显示中文（旧版显示原始错误码）；调高止损失败显示在对话框内而不是轻提示。
- `RefLink` / `VersionChip` 的属性名是 `reference`；主题切换在左栏底部；Vite 配置拆了 `radix` 与 `vendor` 两个分包。
- 页面对照脚本用 DevTools 协议而不是 `--dump-dom` + jsdom（要点开设置面板）。

**脚本**

- `dev.sh` 在 Python 服务没运行时（`/api/settings` 502）提示后继续，不算失败。

## 合并时待去重

| 本运行的副本 | 合并后归宿 |
| --- | --- |
| `internal/domain/plan/calendar.go`（交易日历） | `domain/calendar` |
| `internal/domain/retrospect` 里的信号类型文字表 | `domain/signals` |
| `internal/portfolio/service/plancard.go` 的 `signalText` | `domain/signals` |
| `internal/portfolio/analysis/{signals,swings,atr,levels}.go` | `domain/signals`、`checkup`、`swings`、`indicators` |
| `internal/research/view/texts.go` | `domain/signals`、`checkup` |
| `internal/research/view/backtest_stats.go`（`pick`、对照、市场环境、信号参数默认值）与 `backtest.go` 里的环境文字 | `domain/backtest`、`signals` |

## 合并时待处理

- 关注页遇到当天没有存好的体检时整个请求转给 Python：改调 `domain/checkup`，删掉 `research` 的转发。
- `internal/platform/config/assistant.go` 可能与第 3 期读配置的代码重叠，合成一份。
- 共享文件的改动点（可能冲突）：
  - `platform/config/config.go`：按架构 §3.2 与 T1 改了第 0 期的加载逻辑（不只是追加）；另有新文件 `assistant.go`、`dotenv.go`。
  - `platform/httpserver/proxy.go` 是新文件。
  - `backend/OWNERSHIP.md`、`backend/README.md`：以追加为主，替换了几句第 0 期的过时表述。
  - `scripts/contracts/export_golden.py`（只做分发）、`contracts/README.md`。
  - `backend/go.mod` 没有变化；`godotenv` 仍列在其中但 `config` 不再导入，合并后 `go mod tidy` 决定去留。

## 已知限制（不是本次引入）

- 写事务与 Python 一样不加行锁：两个 `request_id` 不同的写同时到达时不互斥。单用户页面上很难触发。

## 没有做的

- 没有上线，没有碰 8787 服务与真实库；spec 第 2 期的「用户在 8790 上做一次真实操作」留给合并后。
