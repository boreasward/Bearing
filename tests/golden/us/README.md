# 美股金样（v3.4 阶段 1 之前录制）

市场抽象重构（v3.4 Task 2–4）之前录下的美股输出基线，用来证明重构后美股行为逐字节不变。

- `tools/<工具名>.json`：35 个聊天工具的成功返回（`scripts/dev/export_tool_fixtures.export` 产出，三个手写的换仓工具不在内），键排序、`ensure_ascii=False`、缩进 2。
- `draft.md`：同一个一次性 schema 上跑 `run_facts(collect=False, now=export_tool_fixtures.NOW)` 得到的简报草稿。
- 生成与比对：`tests/golden_support.py`（`build` / `normalize`）；比对在 `tests/test_us_golden.py`（需要一次性库，没有 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL` 时跳过）。
- 重录（只在有意改变美股行为时手动做，重构不许改金样）：

  ```bash
  INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test \
    env -u INVESTMENT_ASSISTANT_DATABASE_URL .venv/bin/python -m tests.golden_support --write
  ```

## 归一化

`VOLATILE_KEYS = {created_at, updated_at}`：数据库生成的时间戳，值替换成 `"<volatile>"`。确定办法是在两个不同 schema 上各 build 一次，值不同的键只有这两个。绝对路径与临时目录在读回 JSON 时替换（`<scratch>`），金样里没有机器相关路径。

## 补充日线

种子数据只给 AAPL、MSFT、NVDA、SPY 各 20 根日线，`run_facts` 需要基准至少 200 根，否则写出 `基准日线缺失：SPY: insufficient_history` 的错误运行。`build` 在导出之后、跑事实任务之前，对 `SPY`、`QQQ` 及 `V3Config.sector_etfs` 的其余 12 个行业 ETF（`SMH XLK XLV XLY XLP XLE XLF XLI XLB XLU XLRE XLC`）补 300 根平盘日线（`test_v3_tools_plan._bars(300)`，close = 100，截止 `SESSION`）。所以草稿里的市场环境是平盘样本（区制「样本不足」、各 ETF 涨幅 0），目的是锁定格式与文案，不是行情示例。补日线发生在导出之后，35 个工具 JSON 不受影响。

## 夹具

`tests/test_us_golden.py` 的三个测试都用本文件的 `v3_db_factory`（迁移 `014_us_research.sql` + `WORKBENCH_MIGRATIONS`，与导出脚本一致）。普通 `v3_db` 没有 014，`get_fundamentals` 读不到 `us_research_observations` 表。
