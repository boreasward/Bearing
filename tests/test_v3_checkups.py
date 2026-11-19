"""The host's check-up step over the disposable database (v3.5 spec §5.2–§5.4, §5.7): who gets a check-up, the
serialized contract shape, signals and their preset outcomes, the signal-based plan and the scored returns."""

import re
from datetime import timedelta
from decimal import Decimal as D

import pytest
from checkup_support import (
    NOW,
    SEEN,
    SESSION,
    buy,
    flat,
    opening,
    plan_row,
    quiet_shape,
    rows_of,
    signal_shape,
    store,
    watch,
)

from investment_assistant.config import AssistantConfig, V3Config, WorkbenchConfig
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts import checkups as facts_checkups
from investment_assistant.facts.exposure import exposure_row

CFG = AssistantConfig(workbench=WorkbenchConfig(total_cap=0.8))
KW = {"session": SESSION, "cutoff_at": NOW, "cfg": CFG}
CONTRACT_KEYS = {
    "ticker", "role", "session", "status", "close", "atr", "trend", "trend_text", "reasons", "levels", "signals",
    "background",
}  # fmt: skip
PRICE = re.compile(r"-?\d+\.\d{2}")


def build(conn, **over):
    return facts_checkups.build(conn, industry={}, **{**KW, **over})


def by_ticker(rows):
    return {row["ticker"]: row for row in rows}


def open_plan(conn, ticker, **over):
    return plan_repo.insert_plan(
        conn, plan_row(ticker, status="open", start_session=add_trading_days(SESSION, -3), **over)
    )


def test_targets_are_watchlist_plus_holdings(v3_db):
    watch(v3_db, "AAAA")
    watch(v3_db, "BBBB")
    watch(v3_db, "OLDD", status="archived")
    open_plan(v3_db, "HOLD")
    plan_repo.insert_plan(v3_db, plan_row("PEND"))  # 待入场不是持仓，也不在名单：不是目标
    v3_db.commit()

    assert facts_checkups.targets(v3_db) == {"AAAA": "watch", "BBBB": "watch", "HOLD": "holding"}


def test_holding_role_wins_over_watch(v3_db):
    watch(v3_db, "AAAA")
    open_plan(v3_db, "AAAA")
    v3_db.commit()

    assert facts_checkups.targets(v3_db) == {"AAAA": "holding"}


def test_one_stock_without_todays_bar_does_not_block_the_rest(v3_db):
    for ticker in ("AAAA", "BBBB", "CCCC"):
        watch(v3_db, ticker)
    store(v3_db, "AAAA", quiet_shape())
    store(v3_db, "BBBB", quiet_shape(), end=add_trading_days(SESSION, -1))  # 当天缺日线
    store(v3_db, "CCCC", quiet_shape())
    v3_db.commit()

    rows = by_ticker(build(v3_db))

    assert rows["BBBB"]["status"] == "no_bar" and rows["BBBB"]["trend"] == "insufficient"
    assert rows["BBBB"]["signals"] == [] and rows["BBBB"]["close"] is None
    assert rows["AAAA"]["status"] == rows["CCCC"]["status"] == "ok"


def test_short_history_is_marked_insufficient(v3_db):
    watch(v3_db, "NEWW")
    store(v3_db, "NEWW", flat(30))
    v3_db.commit()

    row = by_ticker(build(v3_db))["NEWW"]

    assert row["status"] == "insufficient" and row["trend_text"] == "数据不足" and row["signals"] == []


def test_a_stock_that_raises_is_recorded_and_the_rest_still_run(v3_db, monkeypatch):
    for ticker in ("AAAA", "BBBB"):
        watch(v3_db, ticker)
        store(v3_db, ticker, quiet_shape())
    v3_db.commit()
    real = facts_checkups.checkup

    def broken(bars, **kw):
        if broken.calls == 0:
            broken.calls += 1
            raise RuntimeError("坏数据")
        return real(bars, **kw)

    broken.calls = 0
    monkeypatch.setattr(facts_checkups, "checkup", broken)

    rows = build(v3_db)

    assert [row["ticker"] for row in rows] == ["AAAA", "BBBB"]
    assert rows[0]["status"] == "insufficient" and "坏数据" in rows[0]["reasons"][0]
    assert set(rows[0]["background"]) == {"pe", "earnings", "industry"}  # 出错的行也保持契约的形状
    assert rows[0]["background"]["earnings"]["next_date"] is None and rows[0]["background"]["industry"]["group"] is None
    assert rows[0]["background"]["pe"]["status"] == "no_data"
    assert rows[1]["status"] == "ok"


def test_build_serializes_the_contract_shape(v3_db):
    watch(v3_db, "AAAA")
    store(v3_db, "AAAA", signal_shape())
    store(v3_db, "SPY", flat())
    v3_db.commit()

    row = by_ticker(build(v3_db))["AAAA"]

    assert set(row) == CONTRACT_KEYS
    assert row["role"] == "watch" and row["session"] == SESSION.isoformat() and row["status"] == "ok"
    assert PRICE.fullmatch(row["close"]) and PRICE.fullmatch(row["atr"])
    assert row["trend"] == "up" and row["trend_text"] == "上升" and row["reasons"]
    assert len(row["levels"]["above"]) <= 4 and len(row["levels"]["below"]) <= 4
    for level in [*row["levels"]["above"], *row["levels"]["below"]]:
        assert set(level) == {"price", "kind", "text", "date"} and PRICE.fullmatch(level["price"])
    assert D(row["levels"]["above"][0]["price"]) > D(row["close"]) > D(row["levels"]["below"][0]["price"])
    signal = row["signals"][0]
    assert signal["kind"] == "pullback_end" and signal["text"] == "回调结束" and PRICE.fullmatch(signal["stop"])
    assert isinstance(signal["facts"], dict) and all(isinstance(v, (str, int, float, bool, type(None), list))
                                                      for v in signal["facts"].values())
    assert set(row["background"]) == {"pe", "earnings", "industry"}
    assert row["background"]["pe"]["status"] == "no_data"
    assert set(row["background"]["earnings"]) == {"next_date", "sessions_to", "growth", "last_gap"}
    assert row["background"]["earnings"]["last_gap"] is None
    assert set(row["background"]["industry"]) == {"group", "tier", "rs20", "rs60"}


def test_the_same_bars_give_the_same_checkup(v3_db):
    watch(v3_db, "AAAA")
    store(v3_db, "AAAA", signal_shape())
    v3_db.commit()

    assert build(v3_db) == build(v3_db)


def test_background_carries_earnings_date_and_distance(v3_db):
    watch(v3_db, "AAAA")
    store(v3_db, "AAAA", flat())
    data_repo.store_earnings(
        v3_db, "AAAA", {"status": "known", "earnings_date": add_trading_days(SESSION, 7)}, now=SEEN
    )
    v3_db.commit()

    earnings = by_ticker(build(v3_db))["AAAA"]["background"]["earnings"]

    assert earnings["next_date"] == add_trading_days(SESSION, 7).isoformat() and earnings["sessions_to"] == 7


def test_split_inside_lookback_keeps_levels_on_one_basis(v3_db):
    """首次采集是拆股前的口径（价格翻倍）；拆股后整段历史按新口径重采。读到的关键价位与没拆股的同形状股票一致，
    没有拆股前的原始高点。"""
    shape = signal_shape()
    watch(v3_db, "SPLT")
    watch(v3_db, "PLAN")
    store(v3_db, "SPLT", shape, scale=2.0, now=SEEN - timedelta(days=3))  # 拆股前：旧口径
    store(v3_db, "SPLT", shape, split_from=60, split_factor=2.0)  # 拆股后：整段重采
    store(v3_db, "PLAN", shape)
    v3_db.commit()

    rows = by_ticker(build(v3_db))

    prices = [D(level["price"]) for side in rows["SPLT"]["levels"].values() for level in side]
    assert prices and max(prices) < D("160")  # 旧口径的波段高点约 311
    assert rows["SPLT"]["levels"] == rows["PLAN"]["levels"] and rows["SPLT"]["signals"] == rows["PLAN"]["signals"]


def test_record_signals_presets_outcomes(v3_db):
    for ticker in ("HASP", "ERNG", "OPEN"):
        watch(v3_db, ticker)
        store(v3_db, ticker, signal_shape())
    plan_repo.insert_plan(v3_db, plan_row("HASP"))
    data_repo.store_earnings(
        v3_db, "ERNG", {"status": "known", "earnings_date": add_trading_days(SESSION, 3)}, now=SEEN
    )
    v3_db.commit()
    rows = build(v3_db)

    saved = facts_checkups.record_signals(v3_db, rows=rows, **KW)

    outcome = {row["ticker"]: (row["kind"], row["outcome"]) for row in saved}
    assert outcome == {
        "ERNG": ("pullback_end", "earnings"),
        "HASP": ("pullback_end", "active_plan"),
        "OPEN": ("pullback_end", None),
    }
    assert {row["session"] for row in saved} == {SESSION}
    # 同一天再记一次：不重复、不改结果
    again = facts_checkups.record_signals(v3_db, rows=rows, **KW)
    assert [(r["ticker"], r["outcome"]) for r in again] == [(r["ticker"], r["outcome"]) for r in saved]
    assert len(checkup_repo.signals_on(v3_db, SESSION)) == 3


def test_background_error_keeps_signals(v3_db, monkeypatch):
    """估值、财报、行业任何一块背景出错，都只让这一块退回契约的空形状并在 reasons 里记一句；趋势、关键价位和当天的
    买入信号照常，信号照记（不重复规则下它们不会再来）。"""
    watch(v3_db, "AAAA")
    store(v3_db, "AAAA", signal_shape())
    v3_db.commit()

    def broken(*args, **kwargs):
        raise ArithmeticError("坏的财报数据")

    monkeypatch.setattr(facts_checkups.fiscal, "financial_series", broken)
    monkeypatch.setattr(facts_checkups, "_last_gap", broken)
    rows = build(v3_db)

    row = rows[0]
    assert row["status"] == "ok" and row["trend"] == "up" and row["signals"][0]["kind"] == "pullback_end"
    assert row["background"]["pe"] == {"status": "no_data", "pe": None, "low": None, "high": None, "position": None}
    assert row["background"]["earnings"] == {"next_date": None, "sessions_to": None, "growth": [], "last_gap": None}
    assert row["background"]["industry"]["tier"] == "insufficient"  # 行业这块没坏，照常算
    assert row["reasons"][-1] == "背景数据读取失败（估值、财报），背景从略"
    saved = facts_checkups.record_signals(v3_db, rows=rows, **KW)
    assert [(s["ticker"], s["kind"]) for s in saved] == [("AAAA", "pullback_end")]
    # 数据库层的错误也只回滚这一块：事务照常可用
    real = facts_checkups._industry_json

    def db_error(conn, *args, **kwargs):
        conn.execute("SELECT * FROM a_table_that_is_not_there")

    monkeypatch.setattr(facts_checkups, "_industry_json", db_error)
    again = build(v3_db)[0]
    assert again["signals"] and again["background"]["industry"]["group"] is None
    assert "行业" in again["reasons"][-1]
    monkeypatch.setattr(facts_checkups, "_industry_json", real)
    assert build(v3_db)[0]["status"] == "ok"


def test_no_bar_row_also_notes_a_background_failure(v3_db, monkeypatch):
    watch(v3_db, "AAAA")
    store(v3_db, "AAAA", quiet_shape(), end=add_trading_days(SESSION, -1))
    v3_db.commit()
    monkeypatch.setattr(facts_checkups, "_earnings_json", lambda *a, **k: 1 / 0)

    row = build(v3_db)[0]

    assert row["status"] == "no_bar" and row["reasons"][-1] == "背景数据读取失败（财报），背景从略"


def test_the_no_plan_sentence_follows_the_stored_outcome_not_the_live_plan(v3_db):
    """信号记下以后，体检里「不出计划」那句看当天信号的结果：agent 从信号出了计划，后来的体检不会再写
    「已有计划，不出新计划」。"""
    watch(v3_db, "AAAA")
    store(v3_db, "AAAA", signal_shape())
    v3_db.commit()
    rows = build(v3_db)
    facts_checkups.record_signals(v3_db, rows=rows, **KW)
    assert not {"已有计划，不出新计划", "财报临近，不出计划"} & set(rows[0]["reasons"])

    plan = plan_repo.insert_plan(v3_db, plan_row("AAAA"))  # agent 从信号出了计划
    checkup_repo.set_outcome(v3_db, ticker="AAAA", session=SESSION, outcome="planned", plan_id=plan["id"])
    v3_db.commit()

    assert not {"已有计划，不出新计划", "财报临近，不出计划"} & set(build(v3_db)[0]["reasons"])
    # 信号当天就被拦着的：结果是 active_plan，之后的体检仍写这句
    watch(v3_db, "BBBB")
    store(v3_db, "BBBB", signal_shape())
    plan_repo.insert_plan(v3_db, plan_row("BBBB"))
    v3_db.commit()
    first = by_ticker(build(v3_db))["BBBB"]
    facts_checkups.record_signals(v3_db, rows=[first], **KW)
    assert first["reasons"][-1] == "已有计划，不出新计划"
    assert by_ticker(build(v3_db))["BBBB"]["reasons"][-1] == "已有计划，不出新计划"


def test_one_failing_stock_does_not_stop_the_others_signals_or_returns(v3_db, monkeypatch):
    for ticker in ("BADD", "GOOD"):
        watch(v3_db, ticker)
        store(v3_db, ticker, signal_shape())
    v3_db.commit()
    rows = build(v3_db)
    real = facts_checkups._blocked

    def blocked(conn, ticker, **kw):
        if ticker == "BADD":
            conn.execute("SELECT * FROM a_table_that_is_not_there")  # 库层错误：只回滚这只股票的 SAVEPOINT
        return real(conn, ticker, **kw)

    monkeypatch.setattr(facts_checkups, "_blocked", blocked)

    saved = facts_checkups.record_signals(v3_db, rows=rows, **KW)

    assert [(s["ticker"], s["kind"]) for s in saved] == [("GOOD", "pullback_end")]
    assert [s["ticker"] for s in checkup_repo.signals_on(v3_db, SESSION)] == ["GOOD"]
    # 返回涨跌幅同理：BADD 读日线出错，GOOD 照填
    first = add_trading_days(SESSION, -5)
    from bars_support import make_bars

    store(v3_db, "GOOD", make_bars([100, 101, 102, 103, 104, 105]), end=SESSION)
    checkup_repo.insert_signals(
        v3_db,
        [{"ticker": t, "session": first, "kind": "pullback_end", "close": D("100"), "stop": D("98")}
         for t in ("BADD", "GOOD")],
    )
    real_read = data_repo.read_bars

    def read(conn, ticker, *a, **kw):
        if ticker == "BADD":
            conn.execute("SELECT * FROM a_table_that_is_not_there")
        return real_read(conn, ticker, *a, **kw)

    monkeypatch.setattr(data_repo, "read_bars", read)
    assert facts_checkups.fill_returns(v3_db, **KW) == 1
    rets = {s["ticker"]: s["ret5"] for s in checkup_repo.signals_on(v3_db, first)}
    assert rets == {"BADD": None, "GOOD": D("0.05")}


def test_checkup_says_why_a_signal_gets_no_plan(v3_db):
    """体检上写明：财报临近、已有计划时买入信号不出计划；没有拦着的信号不加这句。"""
    for ticker in ("HASP", "ERNG", "OPEN"):
        watch(v3_db, ticker)
        store(v3_db, ticker, signal_shape())
    plan_repo.insert_plan(v3_db, plan_row("HASP"))
    data_repo.store_earnings(
        v3_db, "ERNG", {"status": "known", "earnings_date": add_trading_days(SESSION, 3)}, now=SEEN
    )
    v3_db.commit()

    rows = by_ticker(build(v3_db))

    assert rows["HASP"]["reasons"][-1] == "已有计划，不出新计划"
    assert rows["ERNG"]["reasons"][-1] == "财报临近，不出计划"
    assert not {"已有计划，不出新计划", "财报临近，不出计划"} & set(rows["OPEN"]["reasons"])


def test_hold_signals_are_recorded_for_holdings_only(v3_db):
    for ticker in ("HELD", "LOOK"):
        store(v3_db, ticker, flat())
    rows = [
        {
            "ticker": ticker, "role": role, "status": "ok", "session": SESSION.isoformat(), "close": "100.00",
            "signals": [{"kind": "trend_break", "text": "趋势破坏", "stop": None, "facts": {}}],
        }
        for ticker, role in (("HELD", "holding"), ("LOOK", "watch"))
    ]  # fmt: skip

    saved = facts_checkups.record_signals(v3_db, rows=rows, **KW)

    assert [(row["ticker"], row["kind"], row["outcome"]) for row in saved] == [("HELD", "trend_break", None)]


def _full_account(conn):
    """equity 100000：现金 30000 + HOLD 700 股 × 100。再买一只会超过 80% 的总仓位上限。"""
    opening(conn)
    store(conn, "HOLD", flat())
    buy(conn, "HOLD", "hold-1", quantity=700, price=D(100))


def test_signal_plan_uses_signal_stop_and_three_targets(v3_db):
    watch(v3_db, "AAAA")
    store(v3_db, "AAAA", signal_shape())
    _full_account(v3_db)
    v3_db.commit()
    row = by_ticker(build(v3_db))["AAAA"]
    signal_stop = D(row["signals"][0]["stop"])

    plan = facts_checkups.signal_plan(v3_db, ticker="AAAA", **KW)

    levels, close, atr = plan["levels"], plan["close"], plan["atr"]
    assert plan["signal_kinds"] == ["pullback_end"] and plan["session"] == SESSION
    assert levels["stop"] == signal_stop or levels["entry_low"] - levels["stop"] == atr / 2
    assert levels["stop"] <= signal_stop
    assert levels["target1"] < levels["target2"] < levels["target3"]
    assert levels["target1"] >= close + (close - levels["stop"])  # 第一目标位至少 1 倍风险
    assert len(plan["target_sources"]) == 3
    assert plan["valid_from"] == add_trading_days(SESSION, 1) and plan["valid_until"] == add_trading_days(SESSION, 5)
    assert plan["sizing"]["short"] is True and plan["sizing"]["short_amount"] > 0
    assert plan["sizing"]["shares"] == plan["shares"] > 0  # 股数不被总仓位压低
    assert plan["invalid"] == []


def test_signal_plan_flags_an_active_plan_and_earnings(v3_db):
    watch(v3_db, "AAAA")
    store(v3_db, "AAAA", signal_shape())
    plan_repo.insert_plan(v3_db, plan_row("AAAA"))
    data_repo.store_earnings(
        v3_db, "AAAA", {"status": "known", "earnings_date": add_trading_days(SESSION, 2)}, now=SEEN
    )
    v3_db.commit()

    plan = facts_checkups.signal_plan(v3_db, ticker="AAAA", **KW)

    assert {"active_plan", "earnings_in_validity"} <= set(plan["invalid"])


def test_signal_plan_picks_the_first_buy_signal_in_order(v3_db, monkeypatch):
    watch(v3_db, "AAAA")
    store(v3_db, "AAAA", signal_shape())
    v3_db.commit()
    real = facts_checkups.checkup

    def two_signals(bars, **kw):
        result = real(bars, **kw)
        first = result["signals"][0]
        extra = {"kind": "oversold_base", "stop": first["stop"] - D(3), "facts": {}}
        return {**result, "signals": [extra, first]}  # 乱序给：取 BUY_KINDS 顺序里第一个

    monkeypatch.setattr(facts_checkups, "checkup", two_signals)

    plan = facts_checkups.signal_plan(v3_db, ticker="AAAA", **KW)

    assert plan["signal_kinds"] == ["pullback_end", "oversold_base"]
    assert plan["signal_stop"] == real(rows_bars(v3_db, "AAAA"))["signals"][0]["stop"]


def rows_bars(conn, ticker):
    return data_repo.read_bars(conn, ticker, SESSION, cutoff_at=NOW, limit=facts_checkups.CHECKUP_BARS)


def test_signal_plan_without_signal_is_refused(v3_db):
    watch(v3_db, "AAAA")
    store(v3_db, "AAAA", quiet_shape())
    v3_db.commit()

    with pytest.raises(ValueError, match="no_signal"):
        facts_checkups.signal_plan(v3_db, ticker="AAAA", **KW)


def test_signal_plan_for_a_stock_with_no_bar_today_is_refused(v3_db):
    store(v3_db, "AAAA", signal_shape(), end=add_trading_days(SESSION, -1))
    v3_db.commit()

    with pytest.raises(ValueError, match="no_signal"):
        facts_checkups.signal_plan(v3_db, ticker="AAAA", **KW)


def test_fill_returns_after_five_sessions(v3_db):
    first = add_trading_days(SESSION, -5)
    closes = [100, 101, 102, 103, 104, 105]
    from bars_support import make_bars

    store(v3_db, "AAAA", make_bars(closes), end=SESSION)
    checkup_repo.insert_signals(
        v3_db, [{"ticker": "AAAA", "session": first, "kind": "pullback_end", "close": D("100"), "stop": D("98")}]
    )
    v3_db.commit()

    filled = facts_checkups.fill_returns(v3_db, **KW)

    row = checkup_repo.signals_on(v3_db, first)[0]
    assert filled == 1 and row["ret5"] == D("0.05") and row["ret10"] is None and row["ret20"] is None
    assert facts_checkups.fill_returns(v3_db, **KW) == 0  # 不重复填


def test_fill_returns_skips_a_horizon_whose_bar_is_missing(v3_db):
    first = add_trading_days(SESSION, -6)
    rows = rows_of(flat(7), end=SESSION)
    data_repo.store_bars(v3_db, "AAAA", [r for i, r in enumerate(rows) if i != 5], now=SEEN)
    checkup_repo.insert_signals(
        v3_db, [{"ticker": "AAAA", "session": first, "kind": "range_breakout", "close": D("100"), "stop": D("98")}]
    )
    v3_db.commit()

    assert facts_checkups.fill_returns(v3_db, **KW) == 0  # 第 5 个交易日那根缺了：不算，等日线补上


def test_signal_params_take_config_overrides():
    cfg = AssistantConfig(v3=V3Config(signals={"swing_k": 4, "breakout_volume_ratio": 2}))

    params = facts_checkups.signal_params(cfg)

    assert params.swing_k == 4 and params.breakout_volume_ratio == D(2) and params.no_repeat_sessions == 10


def test_exposure_row_matches_hand_calculation(v3_db):
    """55000 / 100000 = 0.5500；剩余额度 = 100000 × 0.8 − 55000 = 25000.00。"""
    opening(v3_db)
    store(v3_db, "HOLD", flat(80, 100.0))
    buy(v3_db, "HOLD", "hold-1", quantity=550, price=D(100))
    v3_db.commit()

    row = exposure_row(v3_db, **KW)

    assert row == {"pct": D("0.5500"), "cap": D("0.8"), "room": D("25000.00"), "incomplete": False}
