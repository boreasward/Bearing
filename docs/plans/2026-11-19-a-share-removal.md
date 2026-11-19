# A 股与市场档案移除（v3.3.2）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把仓库恢复成只有美股、没有市场档案的状态（v3.3.0 的代码 + v3.3.1 修复），加一个撤销 038 并删除 A 股那套表的迁移 039，美股行为逐字节不变。

**Architecture:** 不逐处删改。用 `git restore --source` 一步把工作树恢复到目标树（`web/` 取 `e86ecb9`，其余取 `eee5c8c`，少数文件保留现版本），再新增迁移 039。金样测试 `tests/test_us_golden.py` 证明美股行为不变，守护测试 `tests/test_no_a_share_residue.py` 证明没有残留。

**Tech Stack:** git、PostgreSQL、pytest（离线 + 一次性库 55433）、vitest。不新增依赖，`requirements.txt` 少三个（`baostock`、`xlrd`、`openpyxl`）。

**Spec:** `docs/specs/2026-11-19-a-share-removal-design.md`（下文「spec §x」）。

## Global Constraints

- **主干开发**：直接在 `main` 上提交，不开分支、不开 worktree，不改历史（不 reset、不 force push）。提交前缀 `chore(v3.3.2):` / `feat(v3.3.2):` / `test(v3.3.2):` / `docs(v3.3.2):`，每个提交末尾带 `Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>`。
- **子代理分工**：实现子代理用别名 `sonnet`，审查用 `opus`。每个 Task 派一轮审查，修复后由编排者看 diff 与相关测试确认，不派复审；全量 code review 只在 Task 4 做一次。
- **测试分级**：每个 Task 只跑本 Task 列出的测试文件。离线全量 pytest、一次性库全量 pytest、前端全量三套只在 Task 4 各跑一次。
- **测试命令**：离线 `env -u INVESTMENT_ASSISTANT_DATABASE_URL -u INVESTMENT_ASSISTANT_TEST_DATABASE_URL -u TEST_DATABASE_URL .venv/bin/python -m pytest -q <文件>`；库测试 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test env -u INVESTMENT_ASSISTANT_DATABASE_URL .venv/bin/python -m pytest -q <文件>`，**绝不指向真实库**。
- **一次性库**：`pg_isready -h 127.0.0.1 -p 55433` 没有响应时按 `docs/operations/migrations-and-backup.md` 的「一次性测试库」一节启动（`initdb`、`LC_ALL=C pg_ctl … -o "-p 55433 -k '' -c listen_addresses=127.0.0.1" start`、`createdb … workbench_test`），数据目录放在仓库之外的临时目录。
- **Task 1–4 不碰线上**：不连接真实库、不读 `.env`、不写 `web/dist`、不重载任何 LaunchAgent。真实库与服务的操作只在最后的「上线」一节，由编排者在用户逐步授权后执行。
- **工作树就是线上运行的目录**：每日任务每个交易日北京时间 11:30 从这个目录启动。Task 1 的 Step 3 必须是一条命令做完；北京时间周二至周六 11:15–12:30 之间不做 Task 1 的 Step 3–9。Step 3 之后工作树在任何时刻都是可运行的 v3.3.1 代码。
- **页面服务的过渡期**：从 Task 1 提交到上线第 3 步之间，页面服务进程里还是旧代码、`web/dist` 还是旧构建，而磁盘上的模块已经换掉，个别接口可能报错。这段时间不要在页面上记成交；Task 1–4 与上线第 1–3 步尽量连着做完。
- **三个参照**：`e86ecb9`（v3.3.0）、`eee5c8c`（v3.3.1 修复）、本地标签 `pre-a-share-removal`（Task 1 Step 1 打在移除前的 HEAD 上，不推送）。
- **Task 2–4 不改包代码**：`investment_assistant/` 与 `web/` 下的文件在 Task 1 之后不再修改（验收要求它们与参照提交完全相同）。
- **不写提供方名字**（`tests/test_no_zhipu_residue.py`）：代码、文档、测试里不出现任何模型提供方或模型名。
- **spec 的固定取值（逐字）**：
  - 039 恢复的四条约束：`price_bars.source IN ('yfinance', 'stooq')`；`news_items.source IN ('yfinance', 'sec_8k')`；`earnings_dates.source IN ('yfinance', 'nasdaq')`；`data_fetch_runs.family IN ('bars', 'news', 'sec_filings', 'fred', 'universe', 'earnings', 'fundamentals', 'sec_text', 'sector')`。
  - 039 删除：schema `cn`；表 `announcements`、`suspensions`；列 `price_bars.prev_close`、`price_bars.cash_dividend`、`v3_plans.confirmed_stop_quantity`。
  - 保留现版本的文件见 Task 1 Step 3 的清单，一个不多一个不少。

## Review Focus

1. 039 执行时美股表已经用到 038 才有的东西（公告或停牌表有行、前收盘或现金分红非空、来源或数据族是 038 才允许的值）：整个迁移中止，什么都不改 → Task 2 `tests/test_migration_039.py::test_guard_aborts_when_us_tables_use_038_objects`。
2. 039 被执行第二次（手工跑过、或台账缺记录）：不报错，结构不变 → Task 2 `::test_rerun_changes_nothing`。
3. 带 `confirmed_stop_quantity` 的计划在 039 之后其余列原样保留，尤其是 `confirmed_stop_order` → Task 2 `::test_us_rows_keep_their_other_columns`。
4. 代码已恢复、039 还没在真实库执行的这段时间，v3.3.1 的代码跑在停在 038 的表上 → Task 1 把 038 加进 `WORKBENCH_MIGRATIONS` 后跑金样与库测试（Step 8）。
5. 被删模块的目录只剩 `__pycache__`，仍能当作空包 import；或者某个 A 股文件漏删 → Task 1 `tests/test_no_a_share_residue.py::test_removed_paths_are_gone` 与 `::test_no_a_share_or_market_profile_residue`。
6. 浏览器里留着 v3.4 的市场选择和 `#cn/today` 这类旧链接：v3.3.0 的路由把不认识的路径落到首页，不报错。`web/src` 必须与 `e86ecb9` 完全相同，所以不加前端测试，在上线第 3 步人工核对。

---

## 文件结构

| 文件 | 职责 | Task |
| --- | --- | --- |
| 整个工作树 | 恢复到目标树（spec §5.1） | 1 |
| `tests/test_no_a_share_residue.py`（新） | 守护：源码里没有 A 股与市场档案的字样，被删的路径不存在 | 1 |
| `tests/conftest.py`（改） | `WORKBENCH_MIGRATIONS` 末尾加 038（Task 1）与 039（Task 2） | 1、2 |
| `CHANGELOG.md`、`docs/roadmap.md`（改） | Task 1 只把 6 处失效链接改成文字；内容在 Task 3 写 | 1、3 |
| `migrations/039_drop_a_share.sql`（新） | 删除 `cn`，撤销 038 在美股表上的改动，带保护 | 2 |
| `tests/test_migration_039.py`（新） | 039 的结构、保护、重跑、数据保留 | 2 |
| `docs/README.md`、`docs/operations/migrations-and-backup.md`、`docs/operations/local-service.md`（改） | 索引、迁移清单与 039 的上线步骤、服务状态 | 3 |

## 执行顺序与依赖

- **Task 1 先做，单独做。** 其余 Task 都建立在目标树上。
- **Task 2 与 Task 3 文件不重叠，可以同时做。** Task 2 只动 `migrations/039_drop_a_share.sql`、`tests/test_migration_039.py`、`tests/conftest.py`；Task 3 只动 `docs/`、`CHANGELOG.md`。两者共享的只有迁移文件名 `039_drop_a_share.sql` 和「上线」一节的步骤，都由本 plan 固定，Task 3 照抄。同时做时各自用 `git commit -m … -- <自己的文件>` 提交，不用 `git add -A`。
- **Task 4 最后做**，跑三套全量、做验收核对与全量审查。
- **「上线」不是子代理的任务**，在 Task 4 之后由编排者逐步向用户申请授权。

---

### Task 1: 恢复目标代码树

**Files:**
- 恢复：整个工作树
- Create: `tests/test_no_a_share_residue.py`
- Modify: `tests/conftest.py`（`WORKBENCH_MIGRATIONS`）
- Modify: `CHANGELOG.md`、`docs/roadmap.md`（只改 6 处链接）

**Interfaces:**
- Produces: 目标树；本地标签 `pre-a-share-removal`；`conftest.WORKBENCH_MIGRATIONS` 以 `"037_v3_3_rotation.sql", "038_v3_4_a_share.sql"` 结尾；`conftest._workbench_schema(migrations)` 原样可用。

- [ ] **Step 1: 开工检查并打标签**

```bash
git status --short            # 必须为空
git branch --show-current     # 必须是 main
date '+%a %H:%M'              # 周二至周六 11:15–12:30 之间停下来等
git tag pre-a-share-removal
```

- [ ] **Step 2: 写守护测试**

`tests/test_no_a_share_residue.py`：

```python
"""v3.3.2 removed A-shares and the market profile (spec 2026-11-19 §5.5): no tracked source file may
still name them, and the removed paths must not exist. Offline: reads the files ``git ls-files`` lists."""

import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PATTERN = re.compile(
    r"X-Market|core[./]market|--market\b|/api/markets|baostock|tencent|eastmoney|cninfo|csindex", re.IGNORECASE
)
SCANNED = ("investment_assistant/", "web/src/", "tests/", "scripts/", "config/", "agent/")
SCANNED_FILES = ("requirements.txt", "pyproject.toml")
ALLOWED = ("tests/test_no_a_share_residue.py", "tests/test_migration_039.py")
GONE = (
    "investment_assistant/core/market.py",
    "investment_assistant/data/cn",
    "investment_assistant/data/calendars",
    "web/src/lib/markets.svelte.ts",
    "agent/market-cn.md",
    "config/cn",
    "config/calendars",
    "docs/operations/cn-data-sources.md",
    "docs/knowledge/cn-notes",
)


def _tracked() -> list[str]:
    out = subprocess.run(["git", "ls-files", "-z"], cwd=ROOT, check=True, capture_output=True).stdout
    return [name for name in out.decode().split("\0") if name]


def test_no_a_share_or_market_profile_residue():
    offenders = []
    for name in _tracked():
        if name in ALLOWED or not (name.startswith(SCANNED) or name in SCANNED_FILES):
            continue
        path = ROOT / name
        try:
            text = path.read_text(encoding="utf-8")
        except (UnicodeDecodeError, FileNotFoundError):
            continue
        if PATTERN.search(text):
            offenders.append(name)
    assert offenders == []


def test_removed_paths_are_gone():
    assert [name for name in GONE if (ROOT / name).exists()] == []
```

Run（离线命令）: `… -m pytest -q tests/test_no_a_share_residue.py`
Expected: 2 failed（列出几十个残留文件和 9 个仍存在的路径）。

- [ ] **Step 3: 一条命令恢复到目标树**

```bash
git restore --source=eee5c8c --staged --worktree -- . \
&& git restore --source=e86ecb9 --staged --worktree -- web \
&& git restore --source=pre-a-share-removal --staged --worktree -- \
   migrations/038_v3_4_a_share.sql \
   tests/test_us_golden.py tests/golden_support.py tests/golden \
   docs/specs/2026-11-12-v3.4-multi-market-a-share-design.md \
   docs/plans/2026-11-12-v3.4-phase1-market-profile-and-switch.md \
   docs/plans/2026-11-12-v3.4-phase2-a-share-data-and-rules.md \
   docs/specs/2026-11-19-a-share-removal-design.md \
   docs/plans/2026-11-19-a-share-removal.md \
   CHANGELOG.md docs/roadmap.md
```

`git restore` 缺省不是叠加模式：来源里没有的已跟踪文件会被删除。Step 2 的新测试未被跟踪，不受影响。

- [ ] **Step 4: 清掉只剩缓存的目录**

```bash
find investment_assistant tests scripts config agent -depth -type d -name __pycache__ -exec rm -rf {} +
find investment_assistant tests scripts config agent web/src -depth -type d -empty -delete
```

- [ ] **Step 5: `tests/conftest.py` 的 `WORKBENCH_MIGRATIONS` 末尾加一行**

在 `"037_v3_3_rotation.sql",` 之后加 `"038_v3_4_a_share.sql",`。真实库此刻停在 038，测试用的表要与它一致。

- [ ] **Step 6: 把 6 处失效链接改成文字**

`CHANGELOG.md` 与 `docs/roadmap.md` 里各有 3 处指向 `operations/cn-data-sources.md` 的链接（`grep -n "cn-data-sources.md" CHANGELOG.md docs/roadmap.md`）。把 `[文字](…cn-data-sources.md…)` 改成 `文字（cn-data-sources.md，已随 A 股移除）`，其余内容不动。

冻结的 v3.4 spec 与两份 plan 已核对过（2026-11-19），恢复之后没有失效链接，不用改。

- [ ] **Step 7: 核对树**

```bash
git diff --cached --quiet eee5c8c -- investment_assistant requirements.txt config scripts agent && echo backend-ok
git diff --cached --quiet e86ecb9 -- web && echo web-ok
git status --short | grep '^??'     # 只应有 tests/test_no_a_share_residue.py
```

Expected: 打印 `backend-ok` 与 `web-ok`。

- [ ] **Step 8: 跑本 Task 的测试**

离线：`tests/test_no_a_share_residue.py tests/test_docs_links.py tests/test_no_zhipu_residue.py` → 全部通过。

一次性库：`tests/test_us_golden.py tests/test_migration_033.py tests/test_migration_037.py tests/test_data_adapter_repo.py tests/test_v3_review.py tests/test_v3_tools_chat.py` → 全部通过，其中金样 3 条逐字节通过、不重录。

金样若不通过，不要重录、不要改包代码。停下来把差异报给编排者：这说明 v3.3.1 的代码在 038 的表上行为有变化，要由编排者与用户决定怎么处理。

- [ ] **Step 9: 提交**

```bash
git add -A
git commit -m "chore(v3.3.2): restore the tree to v3.3.0 plus the v3.3.1 fix (remove A-share and the market profile)"
```

提交说明正文写明：`web/` 取自 `e86ecb9`，其余取自 `eee5c8c`，保留的文件清单，以及 `WORKBENCH_MIGRATIONS` 加了 038。

---

### Task 2: 迁移 039

**Files:**
- Create: `migrations/039_drop_a_share.sql`
- Create: `tests/test_migration_039.py`
- Modify: `tests/conftest.py`（`WORKBENCH_MIGRATIONS` 末尾加 `"039_drop_a_share.sql",`）

**Interfaces:**
- Consumes: `conftest.WORKBENCH_MIGRATIONS`（以 038 结尾）、`conftest._workbench_schema(migrations)`（生成器：建一个临时 schema、设 `search_path`、逐个执行迁移并提交，产出连接）。
- Produces: 迁移文件名 `039_drop_a_share.sql`；`WORKBENCH_MIGRATIONS` 以 039 结尾。

- [ ] **Step 1: 写失败的测试**

`tests/test_migration_039.py`：

```python
"""Migration 039 drops the A-share schema and undoes 038 on the US tables; disposable schemas."""

from decimal import Decimal
from pathlib import Path

import conftest
import psycopg
import pytest

MIGRATION_039 = (Path(__file__).resolve().parents[1] / "migrations" / "039_drop_a_share.sql").read_text(
    encoding="utf-8"
)
BEFORE_038 = tuple(name for name in conftest.WORKBENCH_MIGRATIONS if name < "038")
THROUGH_038 = tuple(name for name in conftest.WORKBENCH_MIGRATIONS if name < "039")


@pytest.fixture
def at_037():
    yield from conftest._workbench_schema(BEFORE_038)


@pytest.fixture
def at_038():
    yield from conftest._workbench_schema(THROUGH_038)


def _shape(conn):
    """Columns and check-constraint definitions of the connection's schema; constraint names left out."""
    schema = conn.execute("SELECT current_schema()").fetchone()[0]
    columns = conn.execute(
        "SELECT table_name, column_name, data_type, is_nullable, column_default "
        "FROM information_schema.columns WHERE table_schema = %s ORDER BY table_name, column_name",
        (schema,),
    ).fetchall()
    checks = conn.execute(
        "SELECT conrelid::regclass::text, pg_get_constraintdef(oid) FROM pg_constraint "
        "WHERE connamespace = %s::regnamespace AND contype = 'c' ORDER BY 1, 2",
        (schema,),
    ).fetchall()
    return columns, checks


def test_us_tables_end_up_as_after_037(at_037, at_038):
    at_038.execute(MIGRATION_039)
    assert _shape(at_038) == _shape(at_037)


def test_rerun_changes_nothing(at_038):
    at_038.execute(MIGRATION_039)
    once = _shape(at_038)
    at_038.execute(MIGRATION_039)
    assert _shape(at_038) == once


def test_drops_the_cn_schema(at_038):
    at_038.execute("CREATE SCHEMA IF NOT EXISTS cn")
    at_038.execute("CREATE TABLE IF NOT EXISTS cn.price_bars (id int)")
    at_038.execute(MIGRATION_039)
    assert at_038.execute("SELECT to_regnamespace('cn') IS NULL").fetchone()[0]


GUARD_CASES = {
    "announcements": (
        "INSERT INTO announcements (ticker, ann_key, title, announced_on, source, fetched_at) "
        "VALUES ('600000.SH', 'k1', '公告', '2026-11-12', 'cninfo', now())"
    ),
    "suspensions": (
        "INSERT INTO suspensions (ticker, price_date, source, fetched_at) "
        "VALUES ('600000.SH', '2026-11-12', 'baostock', now())"
    ),
    # 另外六个由实现者补齐，见 Step 1 的说明
}


@pytest.mark.parametrize("case", sorted(GUARD_CASES))
def test_guard_aborts_when_us_tables_use_038_objects(at_038, case):
    at_038.execute(GUARD_CASES[case])
    with pytest.raises(psycopg.errors.RaiseException, match="039 中止"):
        at_038.execute(MIGRATION_039)
    at_038.rollback()
    kept = at_038.execute(
        "SELECT to_regclass('announcements') IS NOT NULL, to_regclass('suspensions') IS NOT NULL"
    ).fetchone()
    assert kept == (True, True)


def test_us_rows_keep_their_other_columns(at_038):
    plan_id = _insert_plan(at_038, confirmed_stop_order="155.85", confirmed_stop_quantity="20")
    at_038.execute(MIGRATION_039)
    row = at_038.execute("SELECT ticker, confirmed_stop_order FROM v3_plans WHERE id = %s", (plan_id,)).fetchone()
    assert row == ("AAA", Decimal("155.85"))
    columns = {
        name
        for (name,) in at_038.execute(
            "SELECT column_name FROM information_schema.columns "
            "WHERE table_schema = current_schema() AND table_name = 'v3_plans'"
        )
    }
    assert "confirmed_stop_quantity" not in columns
    assert "confirmed_stop_order" in columns
```

实现者补两样：

- `_insert_plan(conn, ticker="AAA", **extra)`：照抄 `tests/test_migration_037.py` 里的同名函数。
- `GUARD_CASES` 再加六项，每项是一条在 038 的表上合法、但用到 038 才有的东西的写入：`prev_close`（`price_bars` 一行，`prev_close` 非空）、`cash_dividend`（`cash_dividend` 非空）、`bars_source`（`source = 'tencent'`）、`news_source`（`news_items.source = 'eastmoney'`）、`earnings_source`（`earnings_dates.source = 'cninfo'`）、`fetch_family`（`data_fetch_runs.family = 'macro'`）。必填列以迁移文件为准，其余列填任意合法值。

- [ ] **Step 2: 运行，确认失败**

Run（库测试命令）: `… -m pytest -q tests/test_migration_039.py`
Expected: 收集阶段报 `FileNotFoundError`（`039_drop_a_share.sql` 不存在）。

- [ ] **Step 3: 写 `migrations/039_drop_a_share.sql`**

```sql
-- 039: 撤销 A 股（v3.3.2，docs/specs/2026-11-19-a-share-removal-design.md §5.2）。可重跑。
-- 删除 schema cn；撤掉 038 给美股表加的两张表、三个列，四条约束恢复到 038 之前的定义。
-- 保护：美股表若已经用到 038 才有的东西，报错中止，整个迁移不生效。A 股那套表有数据是预期的，不拦。

DO $$
DECLARE n bigint;
BEGIN
  IF to_regclass('announcements') IS NOT NULL THEN
    EXECUTE 'SELECT count(*) FROM announcements' INTO n;
    IF n > 0 THEN RAISE EXCEPTION '039 中止：announcements 有 % 行', n; END IF;
  END IF;
  IF to_regclass('suspensions') IS NOT NULL THEN
    EXECUTE 'SELECT count(*) FROM suspensions' INTO n;
    IF n > 0 THEN RAISE EXCEPTION '039 中止：suspensions 有 % 行', n; END IF;
  END IF;
  IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema()
             AND table_name = 'price_bars' AND column_name = 'prev_close') THEN
    EXECUTE 'SELECT count(*) FROM price_bars WHERE prev_close IS NOT NULL' INTO n;
    IF n > 0 THEN RAISE EXCEPTION '039 中止：price_bars.prev_close 有 % 行非空', n; END IF;
  END IF;
  IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema()
             AND table_name = 'price_bars' AND column_name = 'cash_dividend') THEN
    EXECUTE 'SELECT count(*) FROM price_bars WHERE cash_dividend IS NOT NULL' INTO n;
    IF n > 0 THEN RAISE EXCEPTION '039 中止：price_bars.cash_dividend 有 % 行非空', n; END IF;
  END IF;
  SELECT count(*) INTO n FROM price_bars WHERE source NOT IN ('yfinance', 'stooq');
  IF n > 0 THEN RAISE EXCEPTION '039 中止：price_bars 有 % 行的来源是 038 才允许的值', n; END IF;
  SELECT count(*) INTO n FROM news_items WHERE source NOT IN ('yfinance', 'sec_8k');
  IF n > 0 THEN RAISE EXCEPTION '039 中止：news_items 有 % 行的来源是 038 才允许的值', n; END IF;
  SELECT count(*) INTO n FROM earnings_dates WHERE source NOT IN ('yfinance', 'nasdaq');
  IF n > 0 THEN RAISE EXCEPTION '039 中止：earnings_dates 有 % 行的来源是 038 才允许的值', n; END IF;
  SELECT count(*) INTO n FROM data_fetch_runs WHERE family NOT IN
    ('bars', 'news', 'sec_filings', 'fred', 'universe', 'earnings', 'fundamentals', 'sec_text', 'sector');
  IF n > 0 THEN RAISE EXCEPTION '039 中止：data_fetch_runs 有 % 行的数据族是 038 才允许的值', n; END IF;
END $$;
```

接着是四段约束恢复。写法逐字沿用 `migrations/038_v3_4_a_share.sql` 开头的四段（先按定义找出旧约束 `DROP`，再 `DROP CONSTRAINT IF EXISTS` 具名约束后 `ADD`），约束名不变，取值换成 Global Constraints 里的四条，顺序不变。最后是删除：

```sql
DROP TABLE IF EXISTS announcements;
DROP TABLE IF EXISTS suspensions;
ALTER TABLE price_bars DROP COLUMN IF EXISTS prev_close, DROP COLUMN IF EXISTS cash_dividend;
ALTER TABLE v3_plans DROP COLUMN IF EXISTS confirmed_stop_quantity;
DROP SCHEMA IF EXISTS cn CASCADE;
```

- [ ] **Step 4: `tests/conftest.py` 的 `WORKBENCH_MIGRATIONS` 末尾加 `"039_drop_a_share.sql",`**

- [ ] **Step 5: 运行，确认通过**

Run（库测试命令）: `… -m pytest -q tests/test_migration_039.py tests/test_us_golden.py tests/test_migration_033.py tests/test_migration_037.py`
Expected: 全部通过（`test_migration_039.py` 共 12 条：结构、重跑、删 `cn`、8 个保护用例、数据保留）；金样不重录。

离线再跑 `tests/test_no_a_share_residue.py`，确认新测试文件在允许清单里、仍然通过。

- [ ] **Step 6: 提交**

```bash
git add migrations/039_drop_a_share.sql tests/test_migration_039.py
git commit -m "feat(v3.3.2): migration 039 drops schema cn and undoes 038 on the US tables" \
  -- migrations/039_drop_a_share.sql tests/test_migration_039.py tests/conftest.py
```

---

### Task 3: 文档

**Files:**
- Modify: `docs/roadmap.md`、`CHANGELOG.md`、`docs/README.md`、`docs/operations/migrations-and-backup.md`、`docs/operations/local-service.md`

**Interfaces:**
- Consumes: 迁移文件名 `039_drop_a_share.sql`；本 plan 的「上线」一节。
- Produces: 无代码接口。

Task 1 之后，`docs/README.md` 与 `docs/operations/` 下各篇已经是 `eee5c8c` 的版本，`CHANGELOG.md` 与 `docs/roadmap.md` 仍是移除前的版本。措辞由实施者定，下面每一条是必须写进去的事实。

- [ ] **Step 1: `docs/roadmap.md`**

- 第 8 步的状态改为「**已撤销（2026-11-19）**」，原因一句：A 股使用频率低，用户决定只做美股，市场档案一并拆掉。原有的内容描述保留。
- 表格加第 9 步：内容「A 股与市场档案移除：代码回到 v3.3.0 + v3.3.1 修复，迁移 039 删除 A 股那套表并撤销 038」，版本 `v3.3.2`，状态「代码与测试已落地；待上线（上线五步，每一步需用户单独授权）」，链接到本 spec 与本 plan。
- 正文加一段「2026-11-19 用户决定……」，写明做法是整体恢复、美股没有非留不可的 v3.4 改动、`confirmed_stop_quantity` 随 039 删除及原因（spec §5.1）。
- 「后续项（v3.4 之后）」标题下加一句：以下五条随 A 股一起撤销（2026-11-19），保留原文备查。

- [ ] **Step 2: `CHANGELOG.md`**

- `## [3.4.0] - 未发布` 改为 `## [3.4.0] - 未发布，已在 3.3.2 撤销`，条目原文不动。
- 在它上面新增 `## [3.3.2] - 未发布`，写明：恢复到 v3.3.0 + v3.3.1 修复（`web/` 取 `e86ecb9`，其余取 `eee5c8c`）；保留的文件（038、金样三样、v3.4 的 spec 与两份 plan）；迁移 039 的内容与保护；`requirements.txt` 去掉三个依赖；新增 `tests/test_no_a_share_residue.py` 与 `tests/test_migration_039.py`；`confirmed_stop_quantity` 删除及原因；上线状态（未执行）。测试结果留给 Task 4 填。

- [ ] **Step 3: `docs/README.md`**

- 「系统现在是什么样」一段补 v3.3.2 一句，并把 v3.4 的描述改成已撤销。
- 文档表里 v3.4 的行标「已撤销」，补上阶段二 plan 的一行（文件保留在 `plans/`）；新增本 spec 与本 plan 两行。
- 运维表里 `migrations-and-backup.md` 一行的范围改到 039。

- [ ] **Step 4: `docs/operations/migrations-and-backup.md`**

- 「迁移清单」加两行：038（v3.4 的 A 股迁移，2026-11-12 已在真实库执行，由 039 撤销）与 039（内容照 spec §5.2）。
- 新增一节「039 与 v3.3.2 上线五步（需用户逐步授权，未执行）」，内容照抄本 plan 的「上线」一节，留出「执行记录」的位置。

- [ ] **Step 5: `docs/operations/local-service.md`**

顶部的状态说明补一句：v3.3.2 的代码已在 `main`，页面服务待重载，步骤见 `migrations-and-backup.md` 的 039 一节。

- [ ] **Step 6: 跑本 Task 的测试**

离线：`tests/test_docs_links.py tests/test_no_zhipu_residue.py tests/test_no_a_share_residue.py` → 全部通过。

- [ ] **Step 7: 提交**

```bash
git commit -m "docs(v3.3.2): roadmap, changelog, index and the go-live steps for migration 039" \
  -- docs/roadmap.md CHANGELOG.md docs/README.md docs/operations/migrations-and-backup.md docs/operations/local-service.md
```

---

### Task 4: 收尾

**Files:**
- Modify: `CHANGELOG.md`（3.3.2 条目填测试结果）

- [ ] **Step 1: 三套全量各跑一次**

```bash
env -u INVESTMENT_ASSISTANT_DATABASE_URL -u INVESTMENT_ASSISTANT_TEST_DATABASE_URL -u TEST_DATABASE_URL .venv/bin/python -m pytest -q
INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test env -u INVESTMENT_ASSISTANT_DATABASE_URL .venv/bin/python -m pytest -q
cd web && npm test && npx svelte-check --tsconfig ./tsconfig.json && npx vite build --outDir "$(mktemp -d)" --emptyOutDir
```

前端的构建写到仓库之外的临时目录，不写 `web/dist`（那是线上页面服务正在用的目录）。
Expected: 三套全部通过，一次性库那套 0 跳过。

- [ ] **Step 2: 验收核对（spec §5.5）**

```bash
git diff --quiet eee5c8c -- investment_assistant && echo package-identical
git diff --quiet e86ecb9 -- web/src && echo web-identical
git status --short        # 为空
```

Expected: 打印 `package-identical` 与 `web-identical`。

- [ ] **Step 3: 全量 code review（一轮，`opus`）**

范围是 `pre-a-share-removal..HEAD`。绝大部分是删除，审查盯三处：

1. `git diff eee5c8c HEAD -- . ':!web' ':!docs' ':!CHANGELOG.md'` 应当只剩 038、039、金样三样、两个新测试和 `conftest.py` 的两行。多出任何文件都要解释。
2. `migrations/039_drop_a_share.sql` 对照 spec §5.2 与 `migrations/038_v3_4_a_share.sql` 逐项核对：038 做的每一件事都被撤销，没有多删。
3. 文档里没有把「待上线」写成「已上线」。

- [ ] **Step 4: 把三套全量的结果写进 `CHANGELOG.md` 的 3.3.2 条目并提交**

```bash
git commit -m "docs(v3.3.2): record the full-suite results" -- CHANGELOG.md
```

---

## 上线（每一步需用户单独授权；子代理不执行）

Task 4 完成后由编排者逐步申请授权。第 1–3 步在同一个时段做完，避开北京时间 11:15–12:30。每做完一步，把结果记进 `docs/operations/migrations-and-backup.md` 的 039 一节。

**第 1 步：整库备份。**

```bash
pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/v3/backup-before-039.dump
ls -l .local/v3/backup-before-039.dump && shasum -a 256 .local/v3/backup-before-039.dump
pg_restore --list .local/v3/backup-before-039.dump > .local/v3/backup-before-039.list
grep -c ' cn ' .local/v3/backup-before-039.list     # 大于 0：备份里有 A 股的表
```

这份备份同时是 A 股数据的存档。

**第 2 步：执行迁移 039。** 执行前后各跑一次下面的查询，两次结果必须相同：

```sql
SELECT (SELECT count(*) FROM price_bars) AS bars, (SELECT count(*) FROM v3_plans) AS plans,
       (SELECT count(*) FROM v3_trades) AS trades, (SELECT count(*) FROM v3_plan_events) AS events,
       (SELECT count(*) FROM v3_candidates) AS candidates, (SELECT count(*) FROM v3_runs) AS runs,
       (SELECT count(*) FROM v3_cash_flows) AS cash_flows;
```

执行：`.venv/bin/python -m investment_assistant.migrate`（环境变量的加载方式同 037 一节）。预期输出里只有 `039_drop_a_share.sql`。执行后再核对：

```sql
SELECT to_regnamespace('cn') IS NULL;                         -- t
SELECT conname, pg_get_constraintdef(oid) FROM pg_constraint  -- 四条的取值与 spec §5.2 一致
 WHERE conname IN ('price_bars_source_check', 'news_items_source_check',
                   'earnings_dates_source_check', 'data_fetch_runs_family_check');
```

**第 3 步：重建前端并重载页面服务。** 操作前先记下今日页与账户页的数字。

```bash
cd web && npm run build
launchctl kickstart -k gui/$(id -u)/local.investment-assistant
launchctl print gui/$(id -u)/local.investment-assistant | grep -E 'state|pid'
```

核对：首页 200；顶栏没有市场开关；今日页与账户页的数字与操作前一致；打开一个旧的 `#cn/today` 链接，落到首页、不报错。

**第 4 步：清理仓库之外的 A 股产物。** 先列出、给用户看过再删：

```bash
ls -la .local/cn-workbench
find "$HOME/Library/Application Support/investment-assistant" -maxdepth 2 -name cn
```

`.venv` 里的 `baostock`、`xlrd`、`openpyxl` 可以卸载，留着也无害。

**第 5 步：观察。** 下一次美股定时简报照常产出，账户数字不变。通过后：`CHANGELOG.md` 的 3.3.2 填日期，roadmap 第 9 步改为已上线，是否打 `v3.3.2` 标签由用户定，删除本地标签 `pre-a-share-removal`。

**回滚。** 数据库：停服务后 `pg_restore --clean --if-exists -d "$INVESTMENT_ASSISTANT_DATABASE_URL" .local/v3/backup-before-039.dump`（会丢掉备份之后的所有写入）。代码：`git restore --source=pre-a-share-removal --staged --worktree -- .` 后作为一个新提交提交，再重建前端、重载服务。
