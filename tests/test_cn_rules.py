"""v3.4 phase 2 / Task 3: A-share trading-rule pure functions (price limits, lots, fees, T+1 wording,
suspension, ex-dividend) and the US-default equivalence of every new parameter."""

from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

import pytest

from investment_assistant.analysis import screen_rules as screen
from investment_assistant.config import WorkbenchConfig
from investment_assistant.execution.limits import limit_band, limit_state
from investment_assistant.execution.plan_levels import size
from investment_assistant.execution.plan_line import holding_check, next_action
from investment_assistant.execution.rotation import (
    FeeRates,
    default_fee,
    fee_estimate,
    fee_estimate_by_side,
    sale,
    sell_quantity,
)

NOW = datetime(2026, 11, 12, 12, 0, tzinfo=UTC)


# ---- limits ---------------------------------------------------------------------------------


def test_limit_band_rounds_half_up_to_the_cent():
    assert limit_band(D("10.00"), D("0.10")) == (D("11.00"), D("9.00"))
    assert limit_band(D("10.05"), D("0.10")) == (D("11.06"), D("9.05"))  # 11.055 → 11.06；9.045 → 9.05
    assert limit_band(D("9.99"), D("0.10")) == (D("10.99"), D("8.99"))


def test_limit_state():
    assert limit_state(D("11.00"), D("10.00"), D("0.10")) == "up"
    assert limit_state(D("9.00"), D("10.00"), D("0.10")) == "down"
    assert limit_state(D("10.50"), D("10.00"), D("0.10")) == "none"
    assert limit_state(D("11.00"), None, D("0.10")) == "unknown"
    assert limit_state(D("11.00"), D("10.00"), None) == "none"
    assert limit_state(D("11.00"), None, None) == "none"  # pct 为 None 优先于 prev_close 缺失


# ---- size with lot --------------------------------------------------------------------------


def test_size_with_lot_floors_every_cap_to_whole_lots():
    snap = {"id": 1, "equity": D("100000"), "as_of": NOW}
    out, invalid = size(
        snapshot=snap,
        ref_price=D("23.40"),
        stop=D("21.60"),
        entry_high=D("23.45"),
        ticker_value=D(0),
        total_value=D(0),
        params=WorkbenchConfig(),
        lot=100,
    )
    assert (out["shares"], out["applied_cap"], out["status"], out["uncapped_shares"], invalid) == (
        500,
        "risk",
        "sized",
        500,
        [],
    )
    assert (out["lot_size"], out["lot_note"]) == (100, None)  # 风险 1000/1.80=555→500；单只 1066→1000；总仓位 2558→2500


def test_size_one_lot_unaffordable_says_so_and_keeps_zero_shares():
    snap = {"id": 1, "equity": D("2000"), "as_of": NOW}
    out, invalid = size(
        snapshot=snap,
        ref_price=D("23.40"),
        stop=D("21.60"),
        entry_high=D("23.45"),
        ticker_value=D(0),
        total_value=D(0),
        params=WorkbenchConfig(),
        lot=100,
    )
    assert (out["shares"], out["status"], invalid) == (0, "no_room", ["no_room"])
    assert out["lot_note"] == "一手都买不起（按当前上限最多 11 股，不足 100 股一手）"


def test_size_with_lot_and_no_equity_adds_no_lot_keys_that_could_mislead():
    out, invalid = size(
        snapshot=None,
        ref_price=D("23.40"),
        stop=D("21.60"),
        entry_high=D("23.45"),
        ticker_value=D(0),
        total_value=D(0),
        params=WorkbenchConfig(),
        lot=100,
    )
    assert (out["status"], out["shares"], invalid) == ("no_equity", None, [])


def test_size_default_lot_equals_the_old_result_and_adds_no_keys():
    out, _ = size(
        snapshot={"id": 1, "equity": D("100000"), "as_of": NOW},
        ref_price=D("23.40"),
        stop=D("21.60"),
        entry_high=D("23.45"),
        ticker_value=D(0),
        total_value=D(0),
        params=WorkbenchConfig(),
    )
    assert out["shares"] == 555 and "lot_size" not in out and "lot_note" not in out


# ---- sell quantity / sale -------------------------------------------------------------------


@pytest.mark.parametrize(
    "quantity, lot, expected",
    [(D("250"), 100, D("100")), (D("1000"), 100, D("500")), (D("3"), 1, D("1")), (D("10"), 1, D("5"))],
)
def test_half_sale_floors_to_lots(quantity, lot, expected):
    assert sell_quantity("half", quantity, lot) == expected


@pytest.mark.parametrize("quantity", [D("100"), D("150"), D("199")])
def test_half_sale_refused_below_two_lots(quantity):
    with pytest.raises(ValueError, match="half_needs_two_lots"):
        sell_quantity("half", quantity, 100)


def test_full_sale_keeps_odd_lots_and_us_message_is_unchanged():
    assert sell_quantity("full", D("150"), 100) == D("150")
    with pytest.raises(ValueError, match="half_needs_two_shares"):
        sell_quantity("half", D("1"))


def test_sale_passes_the_lot_through():
    out = sale(quantity=D("450"), avg_cost=D("10.00"), last_close=D("11.00"), verdict="half", lot=100)
    assert out == {"sell_quantity": D("200"), "proceeds": D("2200.00"), "realized_pnl": D("200.00")}
    assert sale(quantity=D("150"), avg_cost=D("10.00"), last_close=D("11.00"), verdict="half", lot=100) is None
    full = sale(quantity=D("150"), avg_cost=D("10.00"), last_close=D("11.00"), verdict="full", lot=100)
    assert full["sell_quantity"] == D("150")
    # 默认 lot=1 与旧行为一致
    assert sale(quantity=D("3"), avg_cost=D("10"), last_close=D("11"), verdict="half")["sell_quantity"] == D("1")


# ---- fees -----------------------------------------------------------------------------------

RATES = FeeRates(D("0.00025"), D("5"), D("0.0005"), D("0.00001"))


def _t(side, fee, *, voided=False, n=[0]):
    n[0] += 1
    return {
        "side": side,
        "fee": D(fee),
        "executed_at": NOW + timedelta(minutes=n[0]),
        "voided_at": NOW if voided else None,
    }


def test_default_fee_per_side():
    assert default_fee("buy", D("23000"), RATES) == D("5.98")  # 佣金 5.75 + 过户费 0.23
    assert default_fee("sell", D("20000"), RATES) == D("15.20")  # 佣金 5.00（正好等于最低）+ 印花税 10.00 + 过户费 0.20


def test_default_fee_minimum_commission_applies_below_the_floor():
    # 佣金 2.50 < 最低 5 → 5.00；过户费 0.10 → 5.10
    assert default_fee("buy", D("10000"), RATES) == D("5.10")


def test_fee_estimate_uses_default_rates_when_there_are_no_trades():
    out = fee_estimate_by_side([], lookback=20, notional=D("20000"), rates=RATES)
    assert (out["buy"], out["sell"], out["total"], out["per_trade"], out["sample"]) == (
        D("5.20"),
        D("15.20"),
        D("20.40"),
        D("10.20"),
        0,
    )
    assert "默认费率" in out["note"]


def test_fee_estimate_takes_buy_and_sell_medians_separately():
    trades = [_t("buy", "5.00"), _t("buy", "6.00"), _t("buy", "7.00"), _t("sell", "12.00"), _t("sell", "14.00")]
    out = fee_estimate_by_side(trades, lookback=20, notional=D("20000"), rates=RATES)
    assert (out["buy"], out["sell"], out["total"], out["per_trade"], out["sample"], out["note"]) == (
        D("6.00"),
        D("13.00"),
        D("19.00"),
        D("9.50"),
        5,
        None,
    )


def test_fee_estimate_one_side_missing_falls_back_for_that_side_only():
    out = fee_estimate_by_side(
        [_t("buy", "5.00"), _t("buy", "7.00"), _t("buy", "6.00")], lookback=20, notional=D("20000"), rates=RATES
    )
    assert (out["buy"], out["sell"], out["total"], out["sample"]) == (D("6.00"), D("15.20"), D("21.20"), 3)
    assert "卖出" in out["note"]


def test_voided_trades_are_ignored_by_the_fee_estimate():
    trades = [_t("buy", "5.00"), _t("buy", "7.00"), _t("buy", "900.00", voided=True), _t("sell", "999.00", voided=True)]
    out = fee_estimate_by_side(trades, lookback=20, notional=D("20000"), rates=RATES)
    assert (out["buy"], out["sell"], out["sample"]) == (D("6.00"), D("15.20"), 2)  # 作废的卖出不算，卖出一侧回退默认
    assert "卖出" in out["note"]


def test_fee_estimate_lookback_takes_the_latest_trades_per_side():
    trades = [_t("buy", "100.00"), _t("buy", "5.00"), _t("buy", "7.00"), _t("sell", "10.00")]
    out = fee_estimate_by_side(trades, lookback=2, notional=D("20000"), rates=RATES)
    assert (out["buy"], out["sell"], out["sample"], out["note"]) == (D("6.00"), D("10.00"), 3, None)


def test_us_fee_estimate_is_unchanged():
    out = fee_estimate([_t("buy", "1.00"), _t("sell", "3.00")], lookback=20)
    assert out == {"per_trade": D("2.00"), "total": D("4.00"), "sample": 2, "note": None}


# ---- screen ---------------------------------------------------------------------------------

SESSION = date(2026, 10, 21)


def _flat_bars(n, *, close, volume):
    pad = 0.04 * close / 2
    return [
        {
            "id": f"b{i}",
            "price_date": SESSION - timedelta(days=n - 1 - i),
            "open": close,
            "high": close + pad,
            "low": close - pad,
            "close": close,
            "adj_close": close,
            "volume": volume,
            "split_factor": 1.0,
        }
        for i in range(n)
    ]


def _evaluate(bars, **kwargs):
    benchmark = _flat_bars(300, close=100.0, volume=1_000_000)
    return screen.evaluate(
        session=SESSION,
        bars_by_ticker={"X": bars},
        benchmark_bars=benchmark,
        earnings_by_ticker={"X": None},
        **kwargs,
    )


def _liquidity(out):
    return out["results"][0]["filters"]["liquidity"]


def test_screen_liquidity_threshold_is_a_parameter_and_us_default_is_unchanged():
    bars = _flat_bars(220, close=10.0, volume=1_000_000)  # 20 日均成交额 1000 万
    assert _liquidity(_evaluate(bars)) == "illiquid"  # 默认 5000 万
    assert _liquidity(_evaluate(bars, min_turnover=D("5000000"))) == "ok"
    assert _liquidity(_evaluate(bars, min_turnover=D("10000001"))) == "illiquid"


def test_screen_marks_limit_state_only_when_limit_pct_is_given():
    bars = _flat_bars(220, close=10.0, volume=1_000_000)
    bars[-1] = {**bars[-1], "close": 11.0, "prev_close": 10.0}
    assert "limit" not in _evaluate(bars)["results"][0]
    assert _evaluate(bars, limit_pct=D("0.10"))["results"][0]["limit"] == "up"
    bars[-1] = {**bars[-1], "close": 9.0}
    assert _evaluate(bars, limit_pct=D("0.10"))["results"][0]["limit"] == "down"
    bars[-1] = {**bars[-1], "close": 10.5}
    assert _evaluate(bars, limit_pct=D("0.10"))["results"][0]["limit"] == "none"
    bars[-1] = {k: v for k, v in bars[-1].items() if k != "prev_close"}
    assert _evaluate(bars, limit_pct=D("0.10"))["results"][0]["limit"] == "unknown"


# ---- plan line: T+1, limit-down, suspension, term, ex-dividend ------------------------------

START = date(2026, 11, 9)
PLAN = {
    "id": 8,
    "ticker": "002594.SZ",
    "status": "open",
    "kind": "planned",
    "entry_low": D("19.00"),
    "entry_high": D("20.00"),
    "stop": D("18.20"),
    "target1": D("24.00"),
    "initial_stop": D("18.20"),
    "atr": D("0.60"),
    "trailing": False,
    "confirmed_stop_order": None,
    "sell_instruction": None,
    "start_session": START,
    "max_hold_sessions": 20,
    "stop_hit_session": None,
}
POS = {"quantity": D("400")}


def test_buy_day_close_below_stop_says_sell_next_open():  # M12，与美股现有判断相同
    # 起算日：最低价低于止损而收盘不低于止损 → 没有 stop_hit；收盘低于止损 → stop_hit；第二个交易日起按最低价
    common = {"highest_close": D("19.00"), "avg_cost": D("19.50"), "held_sessions": 0, "trail_atr": D(3)}
    low_only = holding_check(
        plan=PLAN, bar={"close": D("18.30"), "low": D("18.00"), "high": D("19.00")}, session=START, **common
    )
    assert low_only["events"] == []
    closed_below = holding_check(
        plan=PLAN, bar={"close": D("18.10"), "low": D("18.00"), "high": D("19.00")}, session=START, **common
    )
    assert [e["event"] for e in closed_below["events"]] == ["stop_hit"]
    next_day = holding_check(
        plan=PLAN,
        bar={"close": D("18.30"), "low": D("18.20"), "high": D("19.00")},
        session=START + timedelta(days=1),
        **{**common, "held_sessions": 1},
    )
    assert [e["event"] for e in next_day["events"]] == ["stop_hit"]

    plan = {**PLAN, "stop_hit_session": START}
    assert (
        next_action(plan=plan, position=POS, unchecked=False, t_plus_1=True)["text"]
        == "止损已触及（买入当天收盘跌破止损价），下一个交易日开盘卖出"
    )
    later = {**plan, "start_session": START - timedelta(days=3)}
    assert (
        next_action(plan=later, position=POS, unchecked=False, t_plus_1=True)["text"] == "止损已触及，未见卖出记录"
    )
    assert (
        next_action(plan=later, position=POS, unchecked=False, t_plus_1=True, limit_down=True)["text"]
        == "止损已触及，收盘在跌停价（跌停未成交），下一个交易日开盘卖出"
    )
    assert (
        next_action(plan=later, position=POS, unchecked=False, ex_dividend=D("0.10"))["text"]
        == "止损已触及，未见卖出记录；当天除息每股 0.10 元"
    )
    # 美股默认（t_plus_1 假）：买入当天触及也走原文案
    assert next_action(plan=plan, position=POS, unchecked=False)["text"] == "止损已触及，未见卖出记录"


def test_suspended_position_says_so_before_the_unchecked_wording():
    plan = {**PLAN, "stop_hit_session": None, "sell_instruction": None, "confirmed_stop_order": D("31.00"), "stop": D("31.00")}
    out = next_action(plan=plan, position=POS, unchecked=True, suspended=True)
    assert out == {"kind": "suspended", "text": "停牌，复牌当天按正常口径检查止损", "stop": D("31.00"), "reason": None}
    assert next_action(plan=plan, position=POS, unchecked=True)["kind"] == "unchecked"


def test_suspension_does_not_hide_a_stop_hit_or_a_sell_instruction():
    hit = {**PLAN, "stop_hit_session": START - timedelta(days=3), "start_session": START - timedelta(days=9)}
    assert next_action(plan=hit, position=POS, unchecked=True, suspended=True)["kind"] == "stop_hit_unresolved"
    sell = {**PLAN, "sell_instruction": "max_hold"}
    assert next_action(plan=sell, position=POS, unchecked=True, suspended=True)["kind"] == "sell_next_open"


def test_next_action_term_replaces_the_stop_order_wording_only_when_asked():
    plan = {**PLAN, "confirmed_stop_order": D("31.00"), "stop": D("32.50")}
    assert next_action(plan=plan, position=POS, unchecked=False)["text"] == "止损单需上调至 32.50（当前挂单 31.00）"
    assert (
        next_action(plan=plan, position=POS, unchecked=False, term="条件单")["text"]
        == "条件单需上调至 32.50（当前挂单 31.00）"
    )
    unconfirmed = {**PLAN, "confirmed_stop_order": None}
    assert next_action(plan=unconfirmed, position=POS, unchecked=False, term="条件单")["text"] == "未确认条件单"
    stale = {**PLAN, "confirmed_stop_order": D("18.20"), "stop_quantity_stale": True}
    assert (
        next_action(plan=stale, position=POS, unchecked=False, term="条件单")["text"] == "条件单数量需改为 400 股"
    )


def test_next_action_ex_dividend_suffix_goes_on_any_text():
    plan = {**PLAN, "confirmed_stop_order": D("18.20"), "stop": D("18.20")}
    assert next_action(plan=plan, position=POS, unchecked=False)["text"] == "继续持有"
    assert (
        next_action(plan=plan, position=POS, unchecked=False, ex_dividend=D("0.1"))["text"]
        == "继续持有；当天除息每股 0.10 元"
    )


def test_holding_check_marks_limit_down_on_a_stop_hit_and_changes_nothing_otherwise():
    session = START + timedelta(days=1)
    common = {"highest_close": D("19.00"), "avg_cost": D("19.50"), "held_sessions": 1, "trail_atr": D(3)}
    bar = {"close": D("17.00"), "low": D("17.00"), "high": D("17.50")}
    hit = holding_check(plan=PLAN, bar=bar, session=session, limit="down", **common)
    event = hit["events"][0]
    assert event["event"] == "stop_hit"
    assert event["reason"].endswith("跌停未成交），卖出顺延到下一个交易日") and event["after"] == {"limit_down": True}
    assert event["reason"] == "最低 17.00 触及止损 18.20；收盘在跌停价（跌停未成交），卖出顺延到下一个交易日"
    plain = holding_check(plan=PLAN, bar=bar, session=session, **common)
    assert plain["events"][0]["after"] == {} and "跌停" not in plain["events"][0]["reason"]
    assert plain["events"][0]["reason"] == "最低 17.00 触及止损 18.20"
    # 没触及止损时 limit 不留痕
    calm = holding_check(
        plan=PLAN,
        bar={"close": D("19.00"), "low": D("18.50"), "high": D("19.20")},
        session=session,
        limit="down",
        **common,
    )
    assert calm["events"] == []
