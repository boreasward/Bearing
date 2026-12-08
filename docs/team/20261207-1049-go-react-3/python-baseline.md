# Python 通过数基线（T1）

记录时间：2026-12-07，开工时（基线提交 `4658a65`，尚未改任何代码）。收尾时在同一环境重跑，作为 AC-42 的比较对象。

解释器：`/Users/chenjianrui/workspaces/investment-assistant/.venv/bin/python`（只执行、不安装），在本 worktree 根目录运行，导入的是 worktree 里的 `investment_assistant`。

## 离线全量

```bash
env -u INVESTMENT_ASSISTANT_DATABASE_URL -u INVESTMENT_ASSISTANT_TEST_DATABASE_URL \
  /Users/chenjianrui/workspaces/investment-assistant/.venv/bin/python -m pytest -q
```

结果：**1093 passed, 596 skipped**，0 failed，退出码 0。

## 一次性库全量

```bash
env -u INVESTMENT_ASSISTANT_DATABASE_URL \
  INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p3 \
  /Users/chenjianrui/workspaces/investment-assistant/.venv/bin/python -m pytest -q
```

结果：**1652 passed, 37 errors**，0 failed，0 skipped，退出码 1。

37 个 error 全部发生在建夹具阶段，原因相同：这些测试只接受固定的库名
（`postgresql://test@127.0.0.1:55433/workbench_test` 或 `.../workbench_v321_test`），
本运行只允许用 `workbench_test_p3` 与自建的 `p3_*` 库，所以没有另建这两个库，这 37 个用例**本环境没有执行到**。

| 文件 | error 数 |
| --- | --- |
| `tests/test_data_adapter_repo.py` | 21 |
| `tests/test_migration_031.py` | 11 |
| `tests/test_repo_031.py` | 3 |
| `tests/test_feature_flags.py` | 2 |

离线 1093 + 596 = 1689，一次性库 1652 + 37 = 1689，用例总数一致。
