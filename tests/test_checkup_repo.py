"""v3.5 check-up and signal storage over the disposable DB; plus the watchlist columns of migration 040."""

from datetime import date
from decimal import Decimal

import pytest

from investment_assistant import db
from investment_assistant.facts import checkup_repo, plan_repo

SESSION = date(2026, 11, 19)


def _body(ticker, session="2026-11-19", **extra):
    return {"ticker": ticker, "role": "watch", "session": session, "status": "ok", "close": "115.00", **extra}


def _checkup(ticker, **extra):
    row = {"ticker": ticker, "role": "watch", "status": "ok", "trend": "up", "body": _body(ticker)}
    row.update(extra)
    return row


def _signal(ticker="AAA", kind="pullback_end", **extra):
    return {"ticker": ticker, "session": SESSION, "kind": kind, "close": Decimal("115.00"), **extra}


def test_insert_and_read_checkups(v3_db):
    conn = v3_db
    added = checkup_repo.insert_checkups(
        conn,
        "run-1",
        [
            _checkup("BBB", body=_body("BBB", levels={"above": [], "below": []})),
            _checkup("AAA", role="holding", status="no_bar", trend="insufficient"),
        ],
    )
    assert added == 2
    rows = checkup_repo.checkups(conn, "run-1")
    assert [row["ticker"] for row in rows] == ["AAA", "BBB"]
    assert rows[0]["role"] == "holding" and rows[0]["status"] == "no_bar" and rows[0]["trend"] == "insufficient"
    assert rows[1]["session"] == SESSION and rows[1]["body"]["levels"] == {"above": [], "below": []}
    assert rows[1]["body"]["close"] == "115.00"
    assert checkup_repo.checkup_of(conn, "run-1", "BBB")["id"] == rows[1]["id"]
    assert checkup_repo.checkup_of(conn, "run-1", "ZZZ") is None
    assert checkup_repo.checkup_of(conn, "run-2", "AAA") is None
    assert checkup_repo.checkups(conn, "run-2") == []
    # a rerun of the same run id leaves the stored rows alone
    again = checkup_repo.insert_checkups(conn, "run-1", [_checkup("AAA", trend="down"), _checkup("CCC")])
    assert again == 1
    assert checkup_repo.checkup_of(conn, "run-1", "AAA")["trend"] == "insufficient"


def test_signals_insert_is_idempotent_per_ticker_session_kind(v3_db):
    conn = v3_db
    first = checkup_repo.insert_signals(
        conn, [_signal("AAA", stop=Decimal("109.60")), _signal("AAA", "weakening"), _signal("BBB", "range_breakout")]
    )
    assert [(r["ticker"], r["kind"]) for r in first] == [
        ("AAA", "pullback_end"),
        ("AAA", "weakening"),
        ("BBB", "range_breakout"),
    ]
    assert first[0]["stop"] == Decimal("109.60") and first[0]["outcome"] is None
    checkup_repo.set_outcome(conn, ticker="AAA", session=SESSION, outcome="planned", reason="出了计划")
    second = checkup_repo.insert_signals(
        conn, [_signal("AAA", stop=Decimal("1")), _signal("AAA", "oversold_base", close=Decimal("90"))]
    )
    assert [(r["kind"], r["stop"], r["outcome"]) for r in second] == [
        ("oversold_base", None, None),
        ("pullback_end", Decimal("109.60"), "planned"),  # the old row is not touched
        ("weakening", None, None),
    ]  # AAA only: BBB was not among the tickers of this call
    assert len(checkup_repo.signals_on(conn, SESSION)) == 4
    assert checkup_repo.signals_on(conn, date(2026, 11, 18)) == []
    assert checkup_repo.insert_signals(conn, []) == []


def test_has_buy_signal_counts_recorded_buy_kinds_of_that_day_only(v3_db):
    conn = v3_db
    checkup_repo.insert_signals(
        conn, [_signal("AAA", outcome="vetoed"), _signal("BBB", "trend_break"), _signal("CCC", session=date(2026, 11, 18))]
    )
    assert checkup_repo.has_buy_signal(conn, "AAA", SESSION) is True  # 结果是什么都算记在案
    assert checkup_repo.has_buy_signal(conn, "BBB", SESSION) is False  # 持仓信号不是买入信号
    assert checkup_repo.has_buy_signal(conn, "CCC", SESSION) is False  # 别的交易日
    assert checkup_repo.has_buy_signal(conn, "ZZZ", SESSION) is False


def test_set_outcome_only_touches_open_buy_signals(v3_db):
    conn = v3_db
    plan = plan_repo.insert_plan(
        conn,
        {
            "session": SESSION, "ticker": "AAA", "origin": "brief", "entry_type": "pullback", "levels_source": "host",
            "max_hold_sessions": 20, "valid_from": SESSION, "valid_until": SESSION, "thesis": "论点",
            "invalidation": "失效", "agent_session": "as-1",
        },
    )  # fmt: skip
    checkup_repo.insert_signals(
        conn,
        [
            _signal("AAA", "pullback_end"),  # still open: no outcome
            _signal("AAA", "range_breakout", outcome="unprocessed"),  # open: left for chat to confirm
            _signal("AAA", "oversold_base", outcome="vetoed", outcome_reason="否决理由"),
            _signal("AAA", "trend_break"),  # holding signal
            _signal("BBB", "pullback_end", outcome="active_plan"),
            _signal("CCC", "pullback_end"),  # another ticker
        ],
    )
    changed = checkup_repo.set_outcome(
        conn, ticker="AAA", session=SESSION, outcome="planned", reason="出了计划", plan_id=plan["id"]
    )
    assert changed == 3  # 空的、未处理的，和被否决的（后来的确认赢，见下一个测试）
    rows = {(r["ticker"], r["kind"]): r for r in checkup_repo.signals_on(conn, SESSION)}
    for kind in ("pullback_end", "range_breakout", "oversold_base"):
        row = rows[("AAA", kind)]
        assert (row["outcome"], row["outcome_reason"], row["plan_id"]) == ("planned", "出了计划", plan["id"])
    assert rows[("AAA", "trend_break")]["outcome"] is None
    assert rows[("BBB", "pullback_end")]["outcome"] == "active_plan"
    assert rows[("CCC", "pullback_end")]["outcome"] is None
    # nothing left to change for the same ticker, and another day is not touched
    assert checkup_repo.set_outcome(conn, ticker="AAA", session=SESSION, outcome="unknown") == 0
    assert checkup_repo.set_outcome(conn, ticker="CCC", session=date(2026, 11, 18), outcome="unknown") == 0


def test_a_later_planned_outcome_overrides_a_veto_or_unknown(v3_db):
    """网页对话里的确认排在简报的否决之后：计划存在，信号结果以出了计划为准；其它结果仍只补空的和未处理的。"""
    conn = v3_db
    checkup_repo.insert_signals(
        conn,
        [
            _signal("AAA", "pullback_end", outcome="vetoed", outcome_reason="否决理由"),
            _signal("AAA", "range_breakout", outcome="unknown"),
            _signal("AAA", "oversold_base", outcome="active_plan"),
        ],
    )
    assert checkup_repo.set_outcome(conn, ticker="AAA", session=SESSION, outcome="vetoed") == 0
    assert checkup_repo.set_outcome(conn, ticker="AAA", session=SESSION, outcome="unknown") == 0
    assert checkup_repo.set_outcome(conn, ticker="AAA", session=SESSION, outcome="planned", reason="确认", plan_id=None) == 2
    rows = {r["kind"]: (r["outcome"], r["outcome_reason"]) for r in checkup_repo.signals_on(conn, SESSION)}
    assert rows == {
        "pullback_end": ("planned", "确认"),
        "range_breakout": ("planned", "确认"),
        "oversold_base": ("active_plan", None),  # 已有计划 / 财报临近的不动
    }
    assert [r["kind"] for r in checkup_repo.signals_on(conn, SESSION) if r["outcome"] == "planned"] == [
        "pullback_end", "range_breakout"
    ]


def test_close_unprocessed(v3_db):
    conn = v3_db
    checkup_repo.insert_signals(
        conn,
        [
            _signal("AAA", "pullback_end"),
            _signal("AAA", "trend_break"),
            _signal("BBB", "range_breakout", outcome="planned"),
            _signal("CCC", "oversold_base", outcome="vetoed"),
        ],
    )
    assert checkup_repo.close_unprocessed(conn, SESSION) == 1
    outcomes = {(r["ticker"], r["kind"]): r["outcome"] for r in checkup_repo.signals_on(conn, SESSION)}
    assert outcomes == {
        ("AAA", "pullback_end"): "unprocessed",
        ("AAA", "trend_break"): None,
        ("BBB", "range_breakout"): "planned",
        ("CCC", "oversold_base"): "vetoed",
    }
    assert checkup_repo.close_unprocessed(conn, SESSION) == 0
    # the day's signal can still be settled afterwards (the user confirms in chat)
    assert checkup_repo.set_outcome(conn, ticker="AAA", session=SESSION, outcome="planned") == 1


def test_returns_and_stats(v3_db):
    conn = v3_db
    saved = checkup_repo.insert_signals(
        conn, [_signal("AAA"), _signal("BBB"), _signal("CCC"), _signal("DDD", "range_breakout")]
    )
    ids = {row["ticker"]: row["id"] for row in saved}
    assert {row["id"] for row in checkup_repo.pending_returns(conn)} == set(ids.values())
    checkup_repo.set_return(conn, ids["AAA"], 5, Decimal("0.05"))
    checkup_repo.set_return(conn, ids["BBB"], 5, Decimal("-0.01"))
    checkup_repo.set_return(conn, ids["AAA"], 5, Decimal("0.99"))  # already scored: not overwritten
    for horizon in (10, 20):
        checkup_repo.set_return(conn, ids["DDD"], horizon, Decimal("0.02"))
    checkup_repo.set_return(conn, ids["DDD"], 5, Decimal("0.01"))
    with pytest.raises(ValueError):
        checkup_repo.set_return(conn, ids["AAA"], 7, Decimal("0.1"))
    pending = {row["ticker"] for row in checkup_repo.pending_returns(conn)}
    assert pending == {"AAA", "BBB", "CCC"}  # DDD has all three
    stats = {(r["kind"], r["horizon"]): r for r in checkup_repo.signal_stats(conn)}
    five = stats[("pullback_end", 5)]
    assert (five["count"], five["n"], five["wins"], five["mean"]) == (3, 2, 1, Decimal("0.02"))
    ten = stats[("pullback_end", 10)]
    assert (ten["n"], ten["wins"], ten["mean"]) == (0, 0, None)
    assert (stats[("range_breakout", 20)]["n"], stats[("range_breakout", 20)]["wins"]) == (1, 1)
    assert set(stats) == {(kind, h) for kind in ("pullback_end", "range_breakout") for h in (5, 10, 20)}


def test_watchlist_industry_chain_note_and_active_count(v3_db):
    conn = v3_db
    assert db.count_watchlist_items(conn) == 0
    db.upsert_watchlist_item(conn, ticker="aaa", thesis="理由")
    db.upsert_watchlist_item(conn, ticker="BBB", industry="半导体设备", chain_note="刻蚀环节")
    db.upsert_watchlist_item(conn, ticker="CCC", status="paused")
    db.upsert_watchlist_item(conn, ticker="DDD", status="archived")
    assert db.count_watchlist_items(conn) == 2  # only active rows count
    db.upsert_watchlist_item(conn, ticker="AAA", industry="软件")  # partial update: thesis stays
    db.upsert_watchlist_item(conn, ticker="BBB", thesis="新理由")  # industry and chain_note stay
    rows = conn.execute(
        "SELECT ticker, thesis, industry, chain_note FROM watchlist_items "
        "WHERE ticker IN ('AAA', 'BBB') ORDER BY ticker"
    ).fetchall()
    assert rows == [("AAA", "理由", "软件", None), ("BBB", "新理由", "半导体设备", "刻蚀环节")]


def test_plan_repo_round_trips_the_v3_5_columns(v3_db):
    conn = v3_db
    base = {
        "session": SESSION, "ticker": "AAA", "origin": "brief", "entry_type": "pullback", "levels_source": "host",
        "max_hold_sessions": 20, "valid_from": SESSION, "valid_until": SESSION, "thesis": "论点",
        "invalidation": "失效", "agent_session": "as-1", "entry_low": Decimal("99"), "entry_high": Decimal("100"),
        "stop": Decimal("96"), "target1": Decimal("108"),
    }  # fmt: skip
    plain = plan_repo.insert_plan(conn, base)
    assert (plain["target2"], plain["target3"], plain["target_sources"], plain["stage"]) == (None, None, None, 0)
    assert (plain["tranche_shares"], plain["signal_kinds"]) == (None, None)
    full = plan_repo.insert_plan(
        conn,
        {
            **base, "ticker": "BBB", "target2": Decimal("112"), "target3": Decimal("116"), "stage": 1,
            "target_sources": ["原目标", "风险的 3 倍", "风险的 4 倍"], "tranche_shares": 12,
            "signal_kinds": ["pullback_end"],
        },
    )  # fmt: skip
    assert (full["target2"], full["target3"], full["stage"], full["tranche_shares"]) == (112, 116, 1, 12)
    assert full["target_sources"] == ["原目标", "风险的 3 倍", "风险的 4 倍"] and full["signal_kinds"] == ["pullback_end"]
    changed = plan_repo.update_plan(
        conn, plain["id"], target2=Decimal("112"), target3=Decimal("116"), stage=2, signal_kinds=["range_breakout"],
        target_sources=["a", "b", "c"], sell_instruction="target", sell_quantity=3,
    )  # fmt: skip
    assert (changed["stage"], changed["signal_kinds"], changed["target_sources"]) == (
        2,
        ["range_breakout"],
        ["a", "b", "c"],
    )
    cleared = plan_repo.update_plan(conn, plain["id"], signal_kinds=None, target_sources=None)
    assert cleared["signal_kinds"] is None and cleared["target_sources"] is None
