# 美股金样（v3.4 阶段 1 之前录制）

市场抽象重构（v3.4 Task 2–4）之前录下的美股输出基线，用来证明重构后美股行为逐字节不变。

- `tools/<工具名>.json`：35 个聊天工具的成功返回（`scripts/dev/export_tool_fixtures.export` 产出，三个手写的换仓工具不在内），键排序、`ensure_ascii=False`、缩进 2。
- `draft.md`：同一个一次性 schema 上跑 `run_facts(collect=False, now=export_tool_fixtures.NOW)` 得到的简报草稿。
- 生成与比对：`tests/golden_support.py`（`build` / `normalize` / `dump_tool`）；工具 JSON 按文本逐字节比对（`dump_tool`：`ensure_ascii=False, indent=2, sort_keys=True` 加换行，`--write` 与测试共用，所以 `1` 与 `1.0` 不会混过去），草稿也按文本比对；比对在 `tests/test_us_golden.py`（需要一次性库，没有 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL` 时跳过）。
- 重录（只在有意改变美股行为时手动做，重构不许改金样；改动补日线的参数也算重录，要连同 `draft.md` 一起看 diff，确认 35 个工具 JSON 没有变化）：

  ```bash
  INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test \
    env -u INVESTMENT_ASSISTANT_DATABASE_URL .venv/bin/python -m tests.golden_support --write
  ```

## 归一化

`VOLATILE_KEYS = {created_at, updated_at}`：数据库生成的时间戳，值替换成 `"<volatile>"`。确定办法是在两个不同 schema 上各 build 一次，值不同的键只有这两个。绝对路径与临时目录在读回 JSON 时替换（`<scratch>`），金样里没有机器相关路径。

## 补充日线

种子数据只给 AAPL、MSFT、NVDA、SPY 各 20 根（平盘 close=100）日线，`run_facts` 需要基准至少 200 根，否则写出 `基准日线缺失：SPY: insufficient_history` 的错误运行；区制还要求至少 20 只股票各有 200 根日线，行业强弱要求每组至少 `min_group`（3）个成员。所以 `build` 在导出**之后**、跑事实任务**之前**（35 个工具 JSON 不受影响，种子里的计划、持仓、研究状态也不动）补：

- 14 个 ETF（`SPY`、`QQQ` 与 `V3Config.sector_etfs` 的其余 12 个）：300 根趋势日线，`close = 100 * (1 + k * i / 300)` 再叠一个按 `i % 7` 的确定性小波动；斜率 k 各不相同（SPY 0.10、QQQ 0.20、SMH 0.30，最低 XLE -0.15），日振幅 1%，成交量 1,000,000。这样 RS、20 日涨幅、ETF 排序与「强/弱」截取（前 3 后 3）都有实际数值。
- 24 只股票（`STOCK_GROUPS`：半导体、软件、消费各 8 只，含 AAPL、MSFT、NVDA）：同样的 300 根趋势日线，日振幅 4%、成交量 2,000,000（过流动性与 ATR 带），斜率由下标确定，部分为负，所以广度和区制不是 100%；每只股票还补一条行业分类（`source = "golden"`）。草稿里出现区制「进攻」、广度 88%/83%、行业有利/中性/不利、20 条规则名单（受 `MAX_NEW` 截断）。
- 日期是以 `SESSION` 结尾的连续日历日（与种子里 `_bars` 同一习惯），所以 SPY/AAPL/MSFT/NVDA 的 20 根种子日线被同日期的新修订取代。

数据是造出来的，用于锁定格式、文案与计算路径，不是行情示例。「形态待触发」「样本不足」的形态档位来自没有历史触发记录，金样没有覆盖触发组（`trigger_rules`）这条路径。

## 时区

美东时区只通过 session 日期间接覆盖：`NOW = 2026-11-05 03:30 UTC` 对应的最近收盘是 2026-11-04，草稿里的「数据截至 …（采集于北京时间 …）」与工具 JSON 里的日期都由它推出。金样没有直接断言任何时区换算函数，时区相关改动要靠各自的单元测试。

## 夹具

`tests/test_us_golden.py` 的三个测试都用本文件的 `v3_db_factory`（迁移 `014_us_research.sql` + `WORKBENCH_MIGRATIONS`，与导出脚本一致）。普通 `v3_db` 没有 014，`get_fundamentals` 读不到 `us_research_observations` 表。
