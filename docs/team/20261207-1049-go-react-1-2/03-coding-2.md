# 编码报告（第 2 轮）

- 运行：Go+React 第 1+2 期 读写页面
- 分支：`team/20261207-1049-go-react-1-2`，本轮在 `5afeee1` 之上加 6 个提交（到 `da0c687`），没有合并、没有推送、没有改写提交
- 结果：[QA 第 1 轮](04-qa-1.md) 的 4 条失败项（AC-29、41、45、54）全部处理；另修了本轮跑全量时发现的 `seed.sql` 导出偶发不一致（AC-24）

## 完成项

| 任务 | 内容 | 提交 | 覆盖 AC |
| --- | --- | --- | --- |
| T14 | 算不出持仓股数时确认挂单不再写「数量 None 股」 | `e06c724` | 41 |
| T5 | 金样文件没有读取方时测试失败 | `91d44a1` | 45 |
| T22 | `invalid_ticker`、`not_open`、`not_pending`、`no_bars` 显示中文 | `2f12fe0` | 54 |
| T19 | 各页面与右侧面板的加载中、失败态组件测试（含 T20、T21 的页面）；更正一处注释 | `13ce58d`、`da0c687` | 29 |
| T3 | `seed.sql` 两次导出偶尔不同 | `0325eab` | 24 |

### 对 QA 各条的处理

- **AC-41**：Go 的写入分支改成与 Python 相同，持仓股数为空时整段「，数量 X 股」省略。新测试 `TestStopOrderWithoutPosition` 修前失败信息与 QA 复现一致。
- **AC-45**：新测试 `TestEveryGoldenFileIsRead` 遍历 `contracts/golden/**/*.json`，在 `backend` 的 `Test*` 函数里找 `contracttest.Cases(t, "模块", "函数")`。各包在独立进程里测试，运行时无法汇总读过哪些文件，所以用的是源码检查。QA 放入 `zz_unread.json` 的复现现在会失败。
- **AC-54**：没有豁免，补了四条文案。核对过 7 个写接口里不带 `detail` 的错误码，缺的就是这四个。
- **AC-29**：没有豁免。`src/page-states.test.tsx` 表驱动覆盖每个数据块的「请求未回」与「返回 500」，页面代码没改。这些是给已有行为补的测试，写完即过，所以逐类改坏组件确认会失败；过程中发现一条用例数错了骨架屏（去掉被测骨架屏仍通过），已改。
- **AC-24（本轮发现）**：`v3_plans` 等表的 `created_at`、`updated_at` 各自 `DEFAULT clock_timestamp()`，同一条 INSERT 里两次取值有时差 1 微秒，按不同值编号的时间戳随之整体错位。修前 12 次导出有 4 次与提交内容不同；导出脚本在种子库里改用 `statement_timestamp()` 后连续 60 次逐字相同，提交的快照与 `seed.sql` 没有变化。

## 测试

库只用 `127.0.0.1:55433` 的一次性库；Python 用主检出的 `.venv`，只执行不安装。

| 命令 | 结果 |
| --- | --- |
| `go vet ./...`、`gofmt -l .` | 干净 |
| `go test -count=1 -v ./...`（`workbench_test_p12`） | 28 个包通过，272 PASS、0 FAIL、0 SKIP |
| `cd frontend && npm test && npm run build` | 29 个文件 317 个用例通过，构建无告警 |
| `pytest -q`（离线） | 1093 通过、596 跳过，与基线一致 |
| `pytest -q`（临时库 `p12_coder2_py`，跑完删除） | 1652 通过、37 error，见下 |
| `pytest -q scripts/contracts` | 46 通过 |
| `python -m scripts.contracts.write_parity compare` | `34 steps, 0 differences` |

一次性库全量与写对照是在 `13ce58d` 上跑的；之后只改了导出脚本、它的测试、一行说明和一行注释，这几处对应的契约脚本测试、离线 pytest 与前端全量已在改后重跑。

日志在 `.local/coder-2/`。结束时实例上只有 `postgres`、`workbench_test_p12`、`workbench_test_p3`，8790–8798 与 5173 没有残留进程。

## 未完成或偏离

- **37 个 Python 用例本轮没有执行**：它们的夹具只接受 `workbench_test` / `workbench_v321_test` 两个库名。上一轮经用户同意临时建库跑过，那次同意不延用到本轮。`investment_assistant/`、`tests/`、`migrations/` 相对基准 `4658a65` 没有任何改动。
- **页面对照没有重跑**：本轮改动只涉及一个写分支、写错误文案、测试与导出脚本，不影响读页面显示的内容。
- **两处读失败仍显示错误码**：列表外单个计划查询、计划卡片的变化记录。`web/` 在这两处也没有中文化（前者显示错误码，后者显示 `HTTP 500`；React 两处都显示错误码），QA 认定页面行为正确，本轮不改。
- **左栏对话列表没有加载中与失败态**：与 `web/` 相同，请求未回或失败时显示「还没有对话」。
- QA 第 4 节「不影响结论的观察」没有处理（含没有止损位的持仓「调高止损」两边都返回 500，建议另行排期）。
- 没有派审查子代理（本角色不许派代理），本轮改动由实现者自查。
- 提交署名按 `input.md` 与 AC-70 用 `Claude Opus 5.5`；本会话的模型是 Sonnet 5.5。

## 合并时待处理（在[第 1 轮清单](03-coding-1.md#合并时待处理)之外新增）

- `TestEveryGoldenFileIsRead` 扫描 `contracts/golden/` 下的全部文件。第 3 期运行的金样如果用自己的读取函数，合并后这个测试会列出它们：改用 `contracttest.Cases`，或让扫描识别它们的读取函数。
