"""Migration 040: v3.5 watchlist and check-up storage, the plan's three targets and the data conversions.

Disposable schemas only."""

from decimal import Decimal
from pathlib import Path

import conftest
import pytest
from psycopg import errors

MIGRATION_040 = (Path(__file__).resolve().parents[1] / "migrations" / "040_v3_5_watch_checkup.sql").read_text(
    encoding="utf-8"
)
THROUGH_039 = tuple(name for name in conftest.WORKBENCH_MIGRATIONS if name < "040")


EVENT_INSERT = (
    "INSERT INTO v3_plan_events (plan_id, session, event, reason, source) "
    "VALUES (%s, '2026-11-12', %s, '理由', 'host')"
)


@pytest.fixture
def at_039():
    yield from conftest._workbench_schema(THROUGH_039)


def _run_040(conn):
    conn.execute(MIGRATION_040)  # pi-lens-ignore: python-sql-injection -- trusted repo migration file
    conn.commit()


def _insert_plan(conn, ticker="AAA", **extra):
    """Raw insert of an open plan with levels; extra columns go in by name and override the defaults."""
    values = {
        "session": "2026-11-09", "ticker": ticker, "origin": "brief", "entry_type": "pullback",
        "levels_source": "host", "max_hold_sessions": 20, "valid_from": "2026-11-09",
        "valid_until": "2026-11-16", "thesis": "论点", "invalidation": "失效", "agent_session": "as-1",
        "status": "open", "entry_low": 99, "entry_high": 100, "stop": 97, "target1": 108,
        "initial_stop": 96, "start_session": "2026-11-10", "reviewed_through": "2026-11-12",
    }  # fmt: skip
    values.update(extra)
    columns = ", ".join(f'"{name}"' for name in values)
    placeholders = ", ".join(["%s"] * len(values))
    sql = f"INSERT INTO v3_plans ({columns}) VALUES ({placeholders}) RETURNING id"
    # pi-lens-ignore: python-sql-injection -- column names are literals in this test, values are %s parameters
    return conn.execute(sql, list(values.values())).fetchone()[0]


def _quoted(names):
    return ", ".join(f'"{name}"' for name in names)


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


def _columns(conn, table):
    return {
        name
        for (name,) in conn.execute(
            "SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() "
            "AND table_name = %s",
            (table,),
        )
    }


def test_new_objects_exist_and_rerun_changes_nothing(at_039):
    conn = at_039
    _run_040(conn)
    once = _shape(conn)
    _run_040(conn)
    assert _shape(conn) == once
    assert _columns(conn, "v3_checkups") == {
        "id", "run_id", "session", "ticker", "role", "status", "trend", "body", "created_at",
    }  # fmt: skip
    assert _columns(conn, "v3_signals") >= {
        "id", "ticker", "session", "kind", "close", "stop", "outcome", "outcome_reason", "plan_id",
        "ret5", "ret10", "ret20", "created_at",
    }  # fmt: skip
    plan_columns = {"target2", "target3", "target_sources", "stage", "tranche_shares", "signal_kinds"}
    assert plan_columns <= _columns(conn, "v3_plans")
    assert {"industry", "chain_note"} <= _columns(conn, "watchlist_items")


def test_sell_instruction_accepts_target_and_trend_broken(at_039):
    conn = at_039
    _run_040(conn)
    plan_id = _insert_plan(conn)
    conn.commit()
    conn.execute("UPDATE v3_plans SET sell_instruction = 'target', sell_quantity = 3 WHERE id = %s", (plan_id,))
    conn.commit()
    with pytest.raises(errors.CheckViolation):
        conn.execute("UPDATE v3_plans SET sell_quantity = NULL WHERE id = %s", (plan_id,))
    conn.rollback()
    conn.execute(
        "UPDATE v3_plans SET sell_instruction = 'trend_broken', sell_quantity = NULL WHERE id = %s", (plan_id,)
    )
    conn.commit()
    row = conn.execute("SELECT sell_instruction FROM v3_plans WHERE id = %s", (plan_id,)).fetchone()
    assert row == ("trend_broken",)
    with pytest.raises(errors.CheckViolation):  # trend_broken 不带数量
        conn.execute("UPDATE v3_plans SET sell_quantity = 3 WHERE id = %s", (plan_id,))
    conn.rollback()


def test_targets_must_be_ordered(at_039):
    conn = at_039
    _run_040(conn)
    with pytest.raises(errors.CheckViolation):
        _insert_plan(conn, target1=110, target2=105)
    conn.rollback()
    with pytest.raises(errors.CheckViolation):  # target3 没有 target2
        _insert_plan(conn, target1=110, target3=120)
    conn.rollback()
    with pytest.raises(errors.CheckViolation):  # 没有目标1 就不能有目标2
        _insert_plan(
            conn, ticker="NOT1", target1=None, stop=None, entry_low=None, entry_high=None, initial_stop=None,
            target2=112,
        )  # fmt: skip
    conn.rollback()
    ok = _insert_plan(conn, ticker="BBB", target1=108)  # target2、target3 为空
    full = _insert_plan(conn, ticker="CCC", target1=108, target2=112, target3=116)
    conn.commit()
    assert conn.execute("SELECT target2, target3 FROM v3_plans WHERE id = %s", (ok,)).fetchone() == (None, None)
    assert conn.execute("SELECT target2, target3 FROM v3_plans WHERE id = %s", (full,)).fetchone() == (112, 116)


def test_events_accept_new_names(at_039):
    conn = at_039
    _run_040(conn)
    plan_id = _insert_plan(conn)
    for event in ("target2_hit", "target3_hit", "weakening"):
        conn.execute(
            EVENT_INSERT,
            (plan_id, event),
        )
    conn.commit()
    assert conn.execute("SELECT count(*) FROM v3_plan_events WHERE plan_id = %s", (plan_id,)).fetchone() == (3,)
    with pytest.raises(errors.CheckViolation):
        conn.execute(
            EVENT_INSERT,
            (plan_id, "nope"),
        )
    conn.rollback()


def test_legacy_open_plan_gets_r_multiple_targets(at_039):
    conn = at_039
    first = _insert_plan(conn, ticker="AAA", initial_stop=96, target1=108, stop=96, **{"trailing": False})
    second = _insert_plan(conn, ticker="BBB", initial_stop=96, target1=108, stop=100, **{"trailing": True})
    ended = _insert_plan(conn, ticker="CCC", status="closed", ended_session="2026-11-13", end_reason="manual")
    conn.commit()
    _run_040(conn)
    rows = {
        row[0]: row[1:]
        for row in conn.execute(
            "SELECT id, stop, target1, target2, target3, stage, target_sources FROM v3_plans WHERE id IN (%s, %s, %s)",
            (first, second, ended),
        )
    }
    sources = ["原目标", "风险的 3 倍", "风险的 4 倍"]
    assert rows[first] == (Decimal("96"), Decimal("108"), Decimal("112"), Decimal("116"), 0, sources)
    assert rows[second] == (Decimal("100"), Decimal("108"), Decimal("112"), Decimal("116"), 1, sources)
    assert rows[ended][2:] == (None, None, 0, None)  # 已结束的计划不动
    before = rows
    _run_040(conn)  # 重跑：不再改写
    again = {
        row[0]: row[1:]
        for row in conn.execute(
            "SELECT id, stop, target1, target2, target3, stage, target_sources FROM v3_plans WHERE id IN (%s, %s, %s)",
            (first, second, ended),
        )
    }
    assert again == before


def test_legacy_targets_are_rounded_to_cents_and_stay_ordered(at_039):
    conn = at_039
    odd = _insert_plan(conn, ticker="ODD", initial_stop="96.5", target1="108.1", stop=97)
    tiny = _insert_plan(conn, ticker="TNY", initial_stop="107.99", target1=108, stop=97)  # 取整后 目标2 不高于 目标1
    conn.commit()
    _run_040(conn)
    rows = {
        row[0]: row[1:]
        for row in conn.execute(
            "SELECT id, target2, target3, target_sources FROM v3_plans WHERE id IN (%s, %s)", (odd, tiny)
        )
    }
    assert rows[odd][:2] == (Decimal("111.97"), Decimal("115.83"))  # 108.1 + 3.8667 / + 7.7333
    assert rows[tiny] == (None, None, None)  # 不满足顺序的不转换，也不让迁移失败


def test_trailing_plan_without_initial_stop_still_gets_stage_one(at_039):
    conn = at_039
    legacy = _insert_plan(conn, ticker="NIS", initial_stop=None, **{"trailing": True})
    fresh = _insert_plan(conn, ticker="FRS", initial_stop=None, **{"trailing": False})
    pending = _insert_plan(conn, ticker="PND", status="pending", **{"trailing": True})
    ended = _insert_plan(conn, ticker="END", status="closed", ended_session="2026-11-13", **{"trailing": True})
    conn.commit()
    _run_040(conn)
    stages = dict(
        conn.execute("SELECT id, stage FROM v3_plans WHERE id IN (%s, %s, %s, %s)", (legacy, fresh, pending, ended))
    )
    assert stages == {legacy: 1, fresh: 0, pending: 1, ended: 0}
    assert conn.execute("SELECT target2 FROM v3_plans WHERE id = %s", (legacy,)).fetchone() == (None,)


def test_outstanding_rotation_instruction_is_withdrawn(at_039):
    conn = at_039
    rotation_id = conn.execute(
        "INSERT INTO v3_rotations (session, origin, candidate, verdict, reasons, snapshot, agent_session) "
        "VALUES ('2026-11-09', 'brief', 'BBB', 'hold', '理由', '{}'::jsonb, 'as-1') RETURNING id"
    ).fetchone()[0]
    plan_id = _insert_plan(conn, sell_instruction="rotation", rotation_id=rotation_id, sell_quantity=11)
    other = _insert_plan(conn, ticker="ZZZ", sell_instruction="max_hold")
    conn.commit()
    cursor = conn.execute("SELECT * FROM v3_plans WHERE id = %s", (plan_id,))
    names = [column.name for column in cursor.description]
    before = cursor.fetchone()
    _run_040(conn)
    # pi-lens-ignore: python-sql-injection -- column names come from the table itself
    after = conn.execute(f"SELECT {_quoted(names)} FROM v3_plans WHERE id = %s", (plan_id,)).fetchone()
    cleared = {"sell_instruction", "rotation_id", "sell_quantity"}
    for name, was, now in zip(names, before, after):
        if name in cleared:
            assert now is None
        else:
            assert now == was, name
    events = conn.execute(
        "SELECT event, source, reason, session FROM v3_plan_events WHERE plan_id = %s AND event = 'rotation_withdrawn'",
        (plan_id,),
    ).fetchall()
    assert len(events) == 1
    assert events[0][:3] == ("rotation_withdrawn", "host", "换仓功能下线（v3.5）")
    assert str(events[0][3]) == "2026-11-12"  # reviewed_through
    assert conn.execute("SELECT sell_instruction FROM v3_plans WHERE id = %s", (other,)).fetchone() == ("max_hold",)
    assert conn.execute("SELECT count(*) FROM v3_rotations").fetchone() == (1,)  # 换仓记录保留
    _run_040(conn)
    assert conn.execute("SELECT count(*) FROM v3_plan_events WHERE event = 'rotation_withdrawn'").fetchone() == (1,)


def test_rotation_is_not_cleared_without_its_event(at_039):
    conn = at_039
    rotation_id = conn.execute(
        "INSERT INTO v3_rotations (session, origin, candidate, verdict, reasons, snapshot, agent_session) "
        "VALUES ('2026-11-09', 'brief', 'BBB', 'hold', '理由', '{}'::jsonb, 'as-1') RETURNING id"
    ).fetchone()[0]
    clash = _insert_plan(conn, ticker="CLS", sell_instruction="rotation", rotation_id=rotation_id, sell_quantity=11)
    clear = _insert_plan(conn, ticker="CLR", sell_instruction="rotation", rotation_id=rotation_id, sell_quantity=5)
    # 同一计划同一交易日已有一条别的宿主 rotation_withdrawn：新事件插不进去
    conn.execute(
        "INSERT INTO v3_plan_events (plan_id, session, event, reason, source) "
        "VALUES (%s, '2026-11-12', 'rotation_withdrawn', '另一个理由', 'host')",
        (clash,),
    )
    conn.commit()
    _run_040(conn)
    rows = dict(
        (row[0], row[1:])
        for row in conn.execute(
            "SELECT id, sell_instruction, rotation_id, sell_quantity FROM v3_plans WHERE id IN (%s, %s)", (clash, clear)
        )
    )
    assert rows[clash] == ("rotation", rotation_id, Decimal("11"))  # 没有审计事件就不清
    assert rows[clear] == (None, None, None)
    assert conn.execute(
        "SELECT reason FROM v3_plan_events WHERE plan_id = %s AND event = 'rotation_withdrawn'", (clash,)
    ).fetchall() == [("另一个理由",)]
    assert conn.execute(
        "SELECT count(*) FROM v3_plan_events WHERE plan_id = %s AND event = 'rotation_withdrawn'", (clear,)
    ).fetchone() == (1,)


def _insert_research(conn, ticker, thesis, status="watching"):
    return conn.execute(
        "INSERT INTO v3_research (ticker, thesis, status, origin, created_session, valid_until) "
        "VALUES (%s, %s, %s, 'chat', '2026-11-05', '2026-12-05') RETURNING id",
        (ticker, thesis, status),
    ).fetchone()[0]


def test_watching_research_moves_into_the_watchlist(at_039):
    conn = at_039
    conn.execute("INSERT INTO watchlist_items (ticker, thesis) VALUES ('MU', '已有理由')")
    conn.execute("INSERT INTO watchlist_items (ticker) VALUES ('AMD')")
    sndk = _insert_research(conn, "SNDK", "论点 X")
    mu = _insert_research(conn, "MU", "研究里的论点")
    amd = _insert_research(conn, "AMD", "补上的论点")
    done = _insert_research(conn, "OLD", "已结束", status="expired")
    conn.commit()
    _run_040(conn)
    items = dict(
        (row[0], row[1:])
        for row in conn.execute("SELECT ticker, status, thesis FROM watchlist_items ORDER BY ticker")
    )
    assert items["SNDK"] == ("active", "论点 X")
    assert items["MU"] == ("active", "已有理由")  # 已有理由的不被覆盖
    assert items["AMD"] == ("active", "补上的论点")  # 理由为空的补上
    assert "OLD" not in items
    statuses = dict(conn.execute("SELECT id, status FROM v3_research"))
    assert statuses == {sndk: "dropped", mu: "dropped", amd: "dropped", done: "expired"}
    events = conn.execute(
        "SELECT research_id, event, source, reason FROM v3_research_events ORDER BY research_id"
    ).fetchall()
    assert events == [(rid, "dropped", "host", "并入关注名单（v3.5）") for rid in (sndk, mu, amd)]
    _run_040(conn)  # 重跑：不再有新事件
    assert conn.execute("SELECT count(*) FROM v3_research_events").fetchone() == (3,)


def test_research_ticker_is_normalized_and_inactive_items_come_back(at_039):
    conn = at_039
    conn.execute("INSERT INTO watchlist_items (ticker, status, thesis) VALUES ('SNDK', 'paused', '名单里的理由')")
    conn.execute("INSERT INTO watchlist_items (ticker, status) VALUES ('MU', 'archived')")
    conn.execute("INSERT INTO watchlist_items (ticker, status, thesis) VALUES ('AMD', 'active', '在列')")
    _insert_research(conn, " sndk ", "研究论点一")
    _insert_research(conn, "mu", "研究论点二")
    _insert_research(conn, "nvda", "研究论点三")
    _insert_research(conn, "NVDA ", "重复的写法", status="expired")  # 已结束的不并入
    _insert_research(conn, "amd", "研究论点四")
    conn.commit()
    _run_040(conn)
    items = dict(
        (row[0], row[1:]) for row in conn.execute("SELECT ticker, status, thesis FROM watchlist_items ORDER BY ticker")
    )
    assert items == {
        "SNDK": ("active", "名单里的理由"),  # 暂停的恢复在列，已有理由不覆盖
        "MU": ("active", "研究论点二"),  # 归档的恢复在列，理由补上
        "NVDA": ("active", "研究论点三"),  # 小写代码按名单的写法加入
        "AMD": ("active", "在列"),
    }
    assert conn.execute("SELECT count(*) FROM watchlist_items").fetchone() == (4,)
    assert conn.execute("SELECT count(*) FROM v3_research WHERE status = 'dropped'").fetchone() == (4,)


def test_two_watching_rows_of_one_ticker_do_not_break_the_move(at_039):
    conn = at_039
    _insert_research(conn, "SNDK", "先写的")
    _insert_research(conn, "sndk", "后写的")  # 部分唯一索引按原样比较，大小写不同的两行都能是观察中
    conn.commit()
    _run_040(conn)
    assert conn.execute("SELECT ticker, thesis FROM watchlist_items").fetchall() == [("SNDK", "先写的")]


def _dump(conn, table, columns, order):
    # pi-lens-ignore: python-sql-injection -- table and column names are literals of this test
    return conn.execute(f"SELECT {_quoted(columns)} FROM {table} ORDER BY {order}").fetchall()


def test_existing_rows_are_untouched(at_039):
    conn = at_039
    ended = _insert_plan(
        conn, ticker="END", status="closed", ended_session="2026-11-13", end_reason="manual", **{"trailing": True}
    )
    open_plan = _insert_plan(conn, ticker="OPN", sell_instruction="max_hold", target1=None, stop=None,
                             entry_low=None, entry_high=None, initial_stop=None)  # fmt: skip
    conn.execute(
        "INSERT INTO v3_trades (request_id, ticker, side, quantity, price, fee, executed_at, plan_id, note) "
        "VALUES ('t-1', 'END', 'buy', 10, 100, 1, '2026-11-10T15:00:00Z', %s, '备注')",
        (ended,),
    )
    conn.execute(
        "INSERT INTO v3_plan_events (plan_id, session, event, reason, source) "
        "VALUES (%s, '2026-11-10', 'created', '理由', 'host')",
        (ended,),
    )
    conn.execute(
        "INSERT INTO watchlist_items (ticker, status, thesis, tags) VALUES ('KEEP', 'paused', '理由', ARRAY['x'])"
    )
    conn.commit()
    tables = {
        "v3_plans": "id",
        "v3_trades": "id",
        "v3_plan_events": "id",
        "watchlist_items": "id",
        "v3_cash_flows": "id",
    }
    columns = {table: sorted(_columns(conn, table)) for table in tables}
    before = {table: _dump(conn, table, columns[table], order) for table, order in tables.items()}
    assert before["v3_trades"] and before["v3_plan_events"] and open_plan
    _run_040(conn)
    for table, order in tables.items():
        assert _dump(conn, table, columns[table], order) == before[table], table
