"""v3.4 phase 2 / Task 3: the "tomorrow before the open" builder (A-share calendar)."""

from datetime import date
from decimal import Decimal as D

import investment_assistant.core.market as market
from investment_assistant.facts import tomorrow

FROM, UNTIL = date(2026, 11, 12), date(2026, 11, 18)  # 周四到下周三：12、13、16、17、18 共 5 个交易日


def _pending(ticker, entry_high, shares, **over):
    return {"ticker": ticker, "entry_high": D(entry_high), "shares": shares, "valid_from": FROM, "valid_until": UNTIL, **over}


def test_tomorrow_lines_match_hand_computation():
    with market.use("cn"):
        out = tomorrow.build(
            session=date(2026, 11, 12),
            pending=[
                _pending("600036.SH", "23.45", 300),
                _pending("000001.SZ", "10.00", 0),
                _pending("601318.SH", "40.00", None),
            ],
            sells=[{"ticker": "000725.SZ", "quantity": D("200"), "reason": "论点失效"}],
            stops=[
                {"ticker": "002594.SZ", "stop": D("18.20"), "quantity": D("400"), "confirmed_stop_order": None, "confirmed_stop_quantity": None},
                {"ticker": "600089.SH", "stop": D("32.50"), "quantity": D("1000"), "confirmed_stop_order": D("31.00"), "confirmed_stop_quantity": D("1000")},
                {"ticker": "600028.SH", "stop": D("40.00"), "quantity": D("300"), "confirmed_stop_order": D("40.00"), "confirmed_stop_quantity": D("600")},
                {"ticker": "601166.SH", "stop": D("20.00"), "quantity": D("100"), "confirmed_stop_order": D("20.00"), "confirmed_stop_quantity": D("100")},
                {"ticker": "601398.SH", "stop": D("5.00"), "quantity": D("500"), "confirmed_stop_order": D("5.00"), "confirmed_stop_quantity": D("500")},
            ],
        )
    assert out["lines"] == [
        "买入 600036.SH 限价 23.45 300 股（计划第 2/5 天）",
        "卖出 000725.SZ 开盘卖出 200 股（原因：论点失效）",
        "条件单 002594.SZ 新设 止损 18.20 400 股",
        "条件单 600089.SH 上调 止损 31.00 → 32.50",
        "条件单 600028.SH 改数量 600 → 300 股",
        "没有变化的条件单：2 张",
    ]
    assert [r["kind"] for r in out["rows"]] == ["buy", "sell", "stop_set", "stop_raise", "stop_qty"]
    assert out["unchanged_stops"] == 2
    buy, sell, stop_set, stop_raise, stop_qty = out["rows"]
    assert buy == {"kind": "buy", "ticker": "600036.SH", "text": out["lines"][0], "limit": "23.45", "shares": "300"}
    assert sell == {"kind": "sell", "ticker": "000725.SZ", "text": out["lines"][1], "quantity": "200"}
    assert stop_set == {"kind": "stop_set", "ticker": "002594.SZ", "text": out["lines"][2], "stop": "18.20", "quantity": "400"}
    assert stop_raise == {"kind": "stop_raise", "ticker": "600089.SH", "text": out["lines"][3], "stop": "32.50", "quantity": "1000"}
    assert stop_qty == {"kind": "stop_qty", "ticker": "600028.SH", "text": out["lines"][4], "stop": "40.00", "quantity": "300"}


def test_a_raised_stop_with_a_stale_quantity_gives_two_rows():
    with market.use("cn"):
        out = tomorrow.build(
            session=date(2026, 11, 12),
            pending=[],
            sells=[],
            stops=[{"ticker": "600089.SH", "stop": D("32.50"), "quantity": D("300"), "confirmed_stop_order": D("31.00"), "confirmed_stop_quantity": D("1000")}],
        )
    assert out["lines"] == ["条件单 600089.SH 上调 止损 31.00 → 32.50", "条件单 600089.SH 改数量 1000 → 300 股"]
    assert [r["kind"] for r in out["rows"]] == ["stop_raise", "stop_qty"] and out["unchanged_stops"] == 0


def test_plan_whose_window_ends_today_is_not_listed():  # valid_until == session：明天已不在有效期
    with market.use("cn"):
        out = tomorrow.build(
            session=date(2026, 11, 18),
            pending=[_pending("600036.SH", "23.45", 300), _pending("601318.SH", "40.00", 100, valid_until=date(2026, 11, 19))],
            sells=[],
            stops=[],
        )
    # 窗口 11-12..11-18 的计划明天（11-19）不在有效期；窗口到 11-19 的计划明天是第 6/6 天
    assert out["lines"] == ["买入 601318.SH 限价 40.00 100 股（计划第 6/6 天）"]


def test_window_across_the_weekend_counts_trading_days_only():
    with market.use("cn"):
        out = tomorrow.build(
            session=date(2026, 11, 13),  # 周五，下一个交易日是 11-16 周一
            pending=[_pending("600036.SH", "23.45", 300)],
            sells=[],
            stops=[],
        )
    assert out["lines"] == ["买入 600036.SH 限价 23.45 300 股（计划第 3/5 天）"]


def test_plan_id_is_carried_into_rows_only_when_given():
    with market.use("cn"):
        out = tomorrow.build(
            session=date(2026, 11, 12),
            pending=[_pending("600036.SH", "23.45", 300, plan_id=11)],
            sells=[{"ticker": "000725.SZ", "quantity": D("200"), "reason": "换仓", "plan_id": 12}],
            stops=[{"ticker": "002594.SZ", "stop": D("18.20"), "quantity": D("400"), "confirmed_stop_order": None, "confirmed_stop_quantity": None, "plan_id": 13}],
        )
    assert [r.get("plan_id") for r in out["rows"]] == [11, 12, 13]
    bare = _pending("600036.SH", "23.45", 300)
    with market.use("cn"):
        again = tomorrow.build(session=date(2026, 11, 12), pending=[bare], sells=[], stops=[])
    assert "plan_id" not in again["rows"][0]


def test_empty_day_has_a_single_sentence_and_no_unchanged_line():
    with market.use("cn"):
        out = tomorrow.build(session=date(2026, 11, 12), pending=[], sells=[], stops=[])
    assert out["lines"] == ["没有需要在开盘前处理的事项。"]
    assert out["rows"] == [] and out["unchanged_stops"] == 0


def test_only_unchanged_stops_still_report_the_count():
    with market.use("cn"):
        out = tomorrow.build(
            session=date(2026, 11, 12),
            pending=[],
            sells=[],
            stops=[{"ticker": "601166.SH", "stop": D("20.00"), "quantity": D("100"), "confirmed_stop_order": D("20.00"), "confirmed_stop_quantity": D("100")}],
        )
    assert out["lines"] == ["没有变化的条件单：1 张"] and out["rows"] == []


def test_confirmed_quantity_none_with_a_confirmed_order_is_unchanged():
    with market.use("cn"):
        out = tomorrow.build(
            session=date(2026, 11, 12),
            pending=[],
            sells=[],
            stops=[{"ticker": "601166.SH", "stop": D("20.00"), "quantity": D("100"), "confirmed_stop_order": D("20.00"), "confirmed_stop_quantity": None}],
        )
    assert out["unchanged_stops"] == 1 and out["rows"] == []
