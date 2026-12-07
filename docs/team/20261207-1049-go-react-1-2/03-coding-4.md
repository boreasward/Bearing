# 编码报告（第 4 轮）

- 运行：Go+React 第 1+2 期 读写页面
- 分支：`team/20261207-1049-go-react-1-2`，本轮在 `8f41f2a` 之上加 3 个提交（到 `8e54364`），没有合并、没有推送、没有改写提交
- 结果：[QA 第 3 轮](04-qa-3.md) 唯一的失败项 AC-29 已处理，没有豁免。只改了前端测试文件，页面代码、后端、Python 都没动
- [QA 第 1 轮](04-qa-1.md) 的 AC-41、45、54 与[第 2 轮](04-qa-2.md)的 17 条无数据、降级态已在前两轮修好，后续 QA 确认通过

## 完成项

| 任务 | 内容 | 提交 | 覆盖 AC |
| --- | --- | --- | --- |
| T19 | 账户持仓缺日线时浮动盈亏「没算」（QA 第 7 项） | `56eb733` | 29 |
| T20 | 回测、复盘、个股、行情（QA 第 1～6、8～10 项），改两条空转断言 | `953448a` | 29 |
| T21 | 对话列表页的空列表（QA 建议补，不计入 AC-29） | `8e54364` | 29 |

两条空转断言：

- `retrospect.test.tsx`：「样本不足」改为断言「半导体」那一行的整行单元格。
- `market.test.tsx`：改为等数据块进入 `data-state="empty"` 再断言没有 `alert` 和「重试」。

用例参照了 `.local/qa-3/qa-gaps.test.tsx`，分到各页面的 `*.test.tsx`，复用各文件已有的夹具辅助函数。

## 测试

这些是给已有行为补的测试，写完即过，所以用变异检查确认它们能失败：改动前 `ac29-mutate.cjs` 是 `9/9 survived`，提交后是 `0/9 survived`。对话空列表那一条在代码副本里单独改坏，用例变红。

| 命令 | 结果 |
| --- | --- |
| `node .local/qa-3/ac29-mutate.cjs`（QA 指定的复验标准） | `0/9 survived` |
| `bash .local/qa-2/ac29-mutate.sh` | 17 个用例失败，符合预期 |
| `cd frontend && npm test` | 29 个文件、370 个用例通过（上轮 361） |
| `cd frontend && npm run build` | 成功 |
| `go vet ./...`、`gofmt -l .` | 干净 |
| `go test -count=1 -v ./...`（`workbench_test_p12`） | 28 个包通过，272 PASS、0 FAIL、0 SKIP |
| `pytest -q`（离线） | 1093 通过、596 跳过，与基线一致；1 条告警来自依赖 `starlette` |
| `pytest -q scripts/contracts` | 46 通过 |

日志在 `.local/coder-4/`。结束时实例上只有 `postgres`、`workbench_test_p12`、`workbench_test_p3`，8790–8798 与 5173 没有监听进程。

## 未完成或偏离

- **Python 一次性库全量、写对照、页面对照本轮没有跑**：相对 QA 第 2 轮验收过的 `da0c687`，差异只有前端测试文件（`git diff --stat da0c687 HEAD`）。
- QA 第 2、3 轮「不影响结论的观察」没有处理。值得合并前后安排的三条：
  - 没有止损位的持仓点「调高止损」，Python 与 Go 都返回 500（第 1 轮实测，之后没有重测）。
  - 改了 `contracts/` 后 Go 测试要加 `-count=1`，缓存看不到模块外的文件。
  - `TMPDIR` 设到仓库内时 `TestLoadDefaultsNeedRepoRoot` 会失败。
- 没有派审查子代理（本角色不许派代理），本轮改动由实现者自查。
- 提交署名按 `input.md` 与 AC-70 用 `Claude Opus 5.5`；本会话的模型是 Sonnet 5.5。

合并时待处理事项没有新增，仍以[第 1 轮](03-coding-1.md#合并时待处理)与[第 2 轮](03-coding-2.md)的清单为准。
