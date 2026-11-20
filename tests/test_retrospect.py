"""Retrospect pure functions (spec §5; v3.5 spec §5.5, §5.7): validity window, deviation tags, the hypothetical
simulation through the staged exits, the plan record, week bounds, weekly summary and rule statistics."""

from datetime import date, datetime
from decimal import Decimal as D
from zoneinfo import ZoneInfo

from investment_assistant.execution import retrospect

NY = ZoneInfo("America/New_York")


def _plan(**over):
    row = {
        "id": 21,
        "ticker": "AAPL",
        "status": "expired",
        "kind": "planned",
        "session": date(2026, 11, 2),  # 周一
        "entry_low": D("31.80"),
        "entry_high": D("32.10"),
        "stop": D("31.20"),
        "target1": D("34.00"),
        "target2": None,
        "target3": None,
        "signal_kinds": None,
        "initial_stop": D("31.20"),
        "atr": D("1.00"),
        "trailing": False,
        "valid_from": date(2026, 11, 3),
        "valid_until": date(2026, 11, 9),
        "shares": 100,
        "max_hold_sessions": 10,
        "outcome": {},
        "research_id": None,
        "ended_session": date(2026, 11, 9),
        "end_reason": "5 个交易日未买入",
    }
    row.update(over)
    return row


def no_signals(history, since, start):
    """The check-up readings of a quiet day: no trend break, no swing low after the third target."""
    return {"trend_break": None, "swing_low": None, "atr": D("1.00")}


def _bar(day, *, open_, high, low, close):
    return {"price_date": day, "open": D(str(open_)), "high": D(str(high)), "low": D(str(low)), "close": D(str(close))}


def _event(event, session, reason=""):
    return {
        "plan_id": 21,
        "session": session,
        "event": event,
        "reason": reason,
        "before": {},
        "after": {},
        "source": "host",
        "refs": [],
    }


def _trade(side, day, price, quantity, *, voided=False, tid=1):
    return {
        "id": tid,
        "side": side,
        "quantity": D(str(quantity)),
        "price": D(str(price)),
        "fee": D(0),
        "executed_at": datetime(day.year, day.month, day.day, 15, tzinfo=NY),
        "voided_at": datetime(2026, 11, 10, 10) if voided else None,
    }


def _record(**over):
    row = {
        "plan_id": 1,
        "ticker": "AAPL",
        "status": "closed",
        "kind": "planned",
        "origin_kind": "rule",
        "session": date(2026, 11, 2),
        "ended_session": date(2026, 11, 5),
        "end_reason": "已平仓：用户自行卖出",
        "planned": {},
        "actual": {
            "first_buy": {"price": D("32.00"), "session": date(2026, 11, 3), "quantity": D(100)},
            "last_sell": None,
            "quantity": D(100),
        },
        "outcome": {"exit_reason": "manual"},
        "r_multiple": None,
        "r_text": None,
        "tags": [],
        "followed": True,
        "hypothetical": None,
        "groups": {"signal_kinds": [], "industry": None},
    }
    row.update(over)
    return row


def test_window_spans_from_first_validity_to_last_valid_until():
    """Review Focus 1：延续覆盖 valid_from，窗口起点仍是保存日的下一个交易日，终点是最终 valid_until。"""
    plan = _plan(valid_from=date(2026, 11, 6), valid_until=date(2026, 11, 13))
    assert retrospect.validity_window(plan) == (date(2026, 11, 3), date(2026, 11, 13))
    bars = [
        _bar(date(2026, 11, 2), open_="32.50", high="32.60", low="32.40", close="32.50"),  # 保存日不算
        _bar(date(2026, 11, 3), open_="31.60", high="31.70", low="31.50", close="31.60"),  # 全天低于区间
        _bar(
            date(2026, 11, 4), open_="32.00", high="32.20", low="31.90", close="32.00"
        ),  # 进过区间（在 valid_from 之前）
    ]
    assert retrospect.touched_zone(plan, bars) is True
    assert retrospect.touched_zone(plan, bars[:2]) is False
    # 复盘行的「计划说的」用同一个窗口（§5.1/R2）：延续过的 valid_from 不再露出被覆盖的值
    record = retrospect.plan_record(
        plan=_plan(valid_from=date(2026, 11, 6), valid_until=date(2026, 11, 13)),
        events=[],
        trades=[],
        bars=bars[:1],
        candidate=None,
        context=no_signals,
    )
    assert record["planned"]["valid_from"] == date(2026, 11, 3) and record["planned"]["valid_until"] == date(
        2026, 11, 13
    )


def test_tags_each_code_once():
    assert retrospect.DEVIATIONS == (
        "not_bought_in_zone",
        "entry_out_of_zone",
        "over_bought",
        "stop_order_missing",
        "late_sell_after_stop",
        "late_sell_after_instruction",
        "early_sell",
        "over_cap",
    )
    assert retrospect.NOT_FILLED == "not_filled"
    assert retrospect.FOLLOWED_TEXT == "照做"
    assert retrospect.TAG_TEXT["not_bought_in_zone"] == "未买入：价格进过入场区间"
    assert retrospect.TAG_TEXT["not_filled"] == "未买入：价格未进入场区间"
    assert retrospect.TAG_TEXT["entry_out_of_zone"] == "买价出区间"
    assert retrospect.TAG_TEXT["over_bought"] == "多买"
    assert retrospect.TAG_TEXT["stop_order_missing"] == "止损未挂"
    assert retrospect.TAG_TEXT["late_sell_after_stop"] == "止损触及后晚卖 {n} 个交易日"
    assert retrospect.TAG_TEXT["late_sell_after_instruction"] == "卖出指令后晚卖 {n} 个交易日"
    assert retrospect.TAG_TEXT["early_sell"] == "早卖"
    assert retrospect.TAG_TEXT["over_cap"] == "买入后超出仓位上限"
    touch = [_bar(date(2026, 11, 3), open_="32.00", high="32.20", low="31.90", close="32.00")]
    miss = [_bar(date(2026, 11, 3), open_="31.00", high="31.50", low="30.80", close="31.00")]
    # 未买入：价格进过入场区间（expired 且无成交）
    tags = retrospect.deviation_tags(plan=_plan(status="expired"), events=[], trades=[], bars=touch)
    assert tags == [{"code": "not_bought_in_zone", "text": "未买入：价格进过入场区间", "sessions": None}]
    # not_filled 不算偏差：plan_record 记照做
    record = retrospect.plan_record(
        plan=_plan(status="expired", end_reason="5 个交易日未买入"),
        events=[],
        trades=[],
        bars=miss,
        candidate=None,
        context=no_signals,
    )
    assert record["tags"] == [{"code": "not_filled", "text": "未买入：价格未进入场区间", "sessions": None}]
    assert record["followed"] is True
    # 买价出区间：outcome.entry_in_zone 为假
    out_of_zone = retrospect.deviation_tags(
        plan=_plan(
            status="closed", outcome={"entry_in_zone": False, "exit_reason": "max_hold", "stop_delay_sessions": None}
        ),
        events=[
            _event("stop_order_confirmed", date(2026, 11, 3)),
            _event("sell_instruction", date(2026, 11, 5), "持有到期"),
        ],
        trades=[
            _trade("buy", date(2026, 11, 3), "33.00", 100, tid=1),
            _trade("sell", date(2026, 11, 6), "32.00", 100, tid=2),
        ],
        bars=touch,
    )
    assert [tag["code"] for tag in out_of_zone] == ["entry_out_of_zone"]
    # 买价出区间：买入时的 deviation 事件（reason 逐字沿用 plan_line.deviations）
    by_event = retrospect.deviation_tags(
        plan=_plan(
            status="closed", outcome={"entry_in_zone": True, "exit_reason": "max_hold", "stop_delay_sessions": None}
        ),
        events=[
            _event("deviation", date(2026, 11, 3), "成交价 33.00 不在入场区间 31.80–32.10"),
            _event("stop_order_confirmed", date(2026, 11, 3)),
            _event("sell_instruction", date(2026, 11, 5), "持有到期"),
        ],
        trades=[
            _trade("buy", date(2026, 11, 3), "33.00", 100, tid=1),
            _trade("sell", date(2026, 11, 6), "32.00", 100, tid=2),
        ],
        bars=touch,
    )
    assert [tag["code"] for tag in by_event] == ["entry_out_of_zone"]
    # 多买：买入时的 deviation 事件写了「多于计划的股数」
    over_bought = retrospect.deviation_tags(
        plan=_plan(
            status="closed", outcome={"entry_in_zone": True, "exit_reason": "max_hold", "stop_delay_sessions": None}
        ),
        events=[
            _event("deviation", date(2026, 11, 3), "买入 150 股，多于计划的 100 股"),
            _event("stop_order_confirmed", date(2026, 11, 3)),
            _event("sell_instruction", date(2026, 11, 5), "持有到期"),
        ],
        trades=[
            _trade("buy", date(2026, 11, 3), "32.00", 150, tid=1),
            _trade("sell", date(2026, 11, 6), "32.50", 150, tid=2),
        ],
        bars=touch,
    )
    assert [tag["code"] for tag in over_bought] == ["over_bought"]
    # 止损未挂：买入到结束没有任何 stop_order_confirmed 事件
    missing = retrospect.deviation_tags(
        plan=_plan(
            status="closed", outcome={"entry_in_zone": True, "exit_reason": "max_hold", "stop_delay_sessions": None}
        ),
        events=[],
        trades=[
            _trade("buy", date(2026, 11, 3), "32.00", 100, tid=1),
            _trade("sell", date(2026, 11, 10), "31.50", 100, tid=2),
        ],
        bars=touch,
    )
    assert [tag["code"] for tag in missing] == ["stop_order_missing"]
    # 止损触及后晚卖 N 个交易日（N 取 outcome.stop_delay_sessions）
    late_stop = retrospect.deviation_tags(
        plan=_plan(
            status="closed", outcome={"entry_in_zone": True, "exit_reason": "initial_stop", "stop_delay_sessions": 2}
        ),
        events=[_event("stop_order_confirmed", date(2026, 11, 3))],
        trades=[
            _trade("buy", date(2026, 11, 3), "32.00", 100, tid=1),
            _trade("sell", date(2026, 11, 10), "31.00", 100, tid=2),
        ],
        bars=touch,
    )
    assert late_stop == [{"code": "late_sell_after_stop", "text": "止损触及后晚卖 2 个交易日", "sessions": 2}]
    # 卖出指令后晚卖 N 个交易日：X=11-02（周一），Y=11-06（周五），N = 11-04…11-06 共 3 个交易日
    late_instruction = retrospect.deviation_tags(
        plan=_plan(
            status="closed", outcome={"entry_in_zone": True, "exit_reason": "manual", "stop_delay_sessions": None}
        ),
        events=[
            _event("sell_instruction", date(2026, 11, 2), "持有到期"),
            _event("stop_order_confirmed", date(2026, 11, 3)),
        ],
        trades=[
            _trade("buy", date(2026, 11, 3), "32.00", 100, tid=1),
            _trade("sell", date(2026, 11, 6), "31.00", 100, tid=2),
        ],
        bars=touch,
    )
    assert late_instruction == [
        {"code": "late_sell_after_instruction", "text": "卖出指令后晚卖 3 个交易日", "sessions": 3}
    ]
    # 早卖：离场原因 manual 且没有止损触及、没有卖出指令
    early = retrospect.deviation_tags(
        plan=_plan(
            status="closed", outcome={"entry_in_zone": True, "exit_reason": "manual", "stop_delay_sessions": None}
        ),
        events=[_event("stop_order_confirmed", date(2026, 11, 3))],
        trades=[
            _trade("buy", date(2026, 11, 3), "32.00", 100, tid=1),
            _trade("sell", date(2026, 11, 6), "31.00", 100, tid=2),
        ],
        bars=touch,
    )
    assert early == [{"code": "early_sell", "text": "早卖", "sessions": None}]
    # 补录（adopted）不打任何标签
    assert (
        retrospect.deviation_tags(
            plan=_plan(kind="adopted", status="closed"),
            events=[],
            trades=[_trade("buy", date(2026, 11, 3), "33.00", 100)],
            bars=touch,
        )
        == []
    )


def test_not_bought_in_zone_only_for_expired():
    """spec §5.2 规则：被替换 / 取消 / 作废的计划不打 not_bought_in_zone——结束不是用户的决定。"""
    touch = [_bar(date(2026, 11, 3), open_="32.00", high="32.20", low="31.90", close="32.00")]
    miss = [_bar(date(2026, 11, 3), open_="31.00", high="31.50", low="30.80", close="31.00")]
    for status in ("replaced", "cancelled", "invalidated"):
        tags = retrospect.deviation_tags(plan=_plan(status=status), events=[], trades=[], bars=touch)
        assert tags == [], status  # 价格进过区间但不打 not_bought_in_zone，也不流 not_filled
        # 价格从未进入场区间 → not_filled（照做）
        absent = retrospect.deviation_tags(plan=_plan(status=status), events=[], trades=[], bars=miss)
        assert [tag["code"] for tag in absent] == [retrospect.NOT_FILLED], status
    # 只有 expired 打 not_bought_in_zone
    expired = retrospect.deviation_tags(plan=_plan(status="expired"), events=[], trades=[], bars=touch)
    assert [tag["code"] for tag in expired] == ["not_bought_in_zone"]


def test_hypothetical_fill_then_initial_stop_gap_exit():
    """成交价 min(open, entry_high)；跳空低开按 min(open, 当日生效止损) 离场；R 与手算一致。"""
    plan = _plan(status="expired")
    bars = [
        _bar(date(2026, 11, 3), open_="32.00", high="32.50", low="31.90", close="32.00"),
        _bar(date(2026, 11, 4), open_="31.00", high="31.10", low="30.80", close="30.90"),
    ]
    out = retrospect.hypothetical(plan=plan, bars=bars, context=no_signals)
    assert out == {
        "sells": [{"session": date(2026, 11, 4), "price": D("31.00"), "shares": 100, "reason": "initial_stop"}],
        "stage": 0,
        "status": "exited",
        "reason": None,
        "fill_session": date(2026, 11, 3),
        "fill_price": D("32.00"),  # min(open, entry_high)
        "exit_session": date(2026, 11, 4),
        "exit_price": D("31.00"),  # 跳空低于止损 → 按 open
        "exit_reason": "initial_stop",
        "sessions_held": 1,
        "r_multiple": D("-1.25"),  # (31.00 − 32.00) / (32.00 − 31.20)
        "void_session": None,
    }


def test_hypothetical_default_fills_below_the_zone_at_the_open():
    """没给 zone_fill：跳空低于区间也在 min(open, entry_high) 成交（每周复盘的老读法不变）。"""
    bars = [_bar(date(2026, 11, 3), open_="31.40", high="31.70", low="31.30", close="31.50")]
    out = retrospect.hypothetical(plan=_plan(status="expired"), bars=bars, context=no_signals)
    assert out["fill_session"] == date(2026, 11, 3) and out["fill_price"] == D("31.40")


def test_zone_fill_a_gap_below_the_zone_that_never_comes_back_is_not_filled():
    bars = [
        _bar(date(2026, 11, day), open_="31.40", high="31.70", low="31.30", close="31.50")
        for day in (3, 4, 5, 6)  # entirely under entry_low 31.80, closes above the stop 31.20
    ]
    out = retrospect.hypothetical(plan=_plan(status="expired"), bars=bars, context=no_signals, zone_fill=True)
    assert (out["status"], out["reason"]) == ("not_filled", "never_in_zone")
    assert out["fill_session"] is None and out["void_session"] is None


def test_zone_fill_open_below_the_zone_with_the_high_reaching_in_fills_at_entry_low():
    bars = [_bar(date(2026, 11, 3), open_="31.40", high="31.90", low="31.30", close="31.80")]
    out = retrospect.hypothetical(plan=_plan(status="expired"), bars=bars, context=no_signals, zone_fill=True)
    assert out["fill_session"] == date(2026, 11, 3) and out["fill_price"] == D("31.80")


def test_zone_fill_open_inside_the_zone_fills_at_the_open():
    bars = [_bar(date(2026, 11, 3), open_="31.95", high="32.30", low="31.70", close="32.00")]
    out = retrospect.hypothetical(plan=_plan(status="expired"), bars=bars, context=no_signals, zone_fill=True)
    assert out["fill_price"] == D("31.95")


def test_zone_fill_open_above_the_zone_with_the_low_reaching_in_fills_at_entry_high():
    bars = [_bar(date(2026, 11, 3), open_="32.60", high="32.70", low="32.00", close="32.20")]
    out = retrospect.hypothetical(plan=_plan(status="expired"), bars=bars, context=no_signals, zone_fill=True)
    assert out["fill_price"] == D("32.10")


def test_zone_fill_a_bar_below_the_zone_closing_under_the_stop_voids_the_plan():
    bars = [
        _bar(date(2026, 11, 3), open_="32.50", high="32.80", low="32.30", close="32.60"),
        _bar(date(2026, 11, 4), open_="31.10", high="31.50", low="30.80", close="31.00"),
    ]
    out = retrospect.hypothetical(plan=_plan(status="invalidated"), bars=bars, context=no_signals, zone_fill=True)
    assert (out["status"], out["reason"]) == ("not_filled", "close_below_stop")
    assert out["fill_session"] is None and out["void_session"] == date(2026, 11, 4)


def test_hypothetical_close_below_stop_before_fill():
    bars = [_bar(date(2026, 11, 3), open_="32.50", high="32.60", low="32.40", close="31.00")]
    out = retrospect.hypothetical(plan=_plan(status="invalidated"), bars=bars, context=no_signals)
    assert out["status"] == "not_filled" and out["reason"] == "close_below_stop"
    assert out["fill_session"] is None and out["r_multiple"] is None
    assert out["void_session"] == date(2026, 11, 3)  # the day the close broke the stop: the daily flow voids the plan then


def test_hypothetical_void_session_is_the_first_close_below_the_stop_and_only_before_a_fill():
    bars = [
        _bar(date(2026, 11, 3), open_="32.50", high="32.80", low="32.30", close="32.60"),
        _bar(date(2026, 11, 4), open_="32.50", high="32.60", low="32.40", close="31.05"),  # as the test above: a close under the stop that never traded in the zone
        _bar(date(2026, 11, 5), open_="32.50", high="32.60", low="32.40", close="30.60"),
    ]
    out = retrospect.hypothetical(plan=_plan(status="invalidated"), bars=bars, context=no_signals)
    assert (out["status"], out["reason"], out["void_session"]) == ("not_filled", "close_below_stop", date(2026, 11, 4))
    filled = retrospect.hypothetical(plan=_plan(status="expired"), bars=[
        _bar(date(2026, 11, 3), open_="32.00", high="32.50", low="31.90", close="32.00"),
        _bar(date(2026, 11, 4), open_="32.00", high="32.10", low="31.00", close="31.05"),
    ], context=no_signals)
    assert filled["fill_session"] == date(2026, 11, 3) and filled["void_session"] is None
    never = retrospect.hypothetical(plan=_plan(status="expired"), bars=[
        _bar(date(2026, 11, day), open_="32.50", high="32.80", low="32.30", close="32.60") for day in (3, 4)
    ], context=no_signals)
    assert never["reason"] == "never_in_zone" and never["void_session"] is None


def test_hypothetical_never_in_zone():
    bars = [
        _bar(date(2026, 11, day), open_="32.50", high="32.80", low="32.30", close="32.60")
        for day in (3, 4, 5, 6)  # 窗口到 11-09，走完没成交
    ]
    out = retrospect.hypothetical(plan=_plan(status="expired"), bars=bars, context=no_signals)
    assert out["status"] == "not_filled" and out["reason"] == "never_in_zone"


def _staged_plan(**over):
    return _plan(**{"status": "expired", "target1": D("34.00"), "target2": D("35.00"), "target3": D("36.00"),
                    "shares": 90, **over})  # fmt: skip


def test_hypothetical_staged_exits_sell_a_third_at_the_next_open_then_stop_at_cost():
    """90 股：第一目标位当天最高 34.20 ≥ 34，次日开盘卖 30 股（34.30），止损抬到成本 32.00；再下一天最低
    31.90 ≤ 32.00，剩余 60 股按 min(开盘, 止损) = 32.00 卖出。R = 30 × 2.30 / (90 × 0.80) = 0.96。"""
    bars = [
        _bar(date(2026, 11, 3), open_="32.00", high="32.50", low="31.90", close="32.00"),
        _bar(date(2026, 11, 4), open_="32.50", high="34.20", low="32.40", close="34.00"),
        _bar(date(2026, 11, 5), open_="34.30", high="34.50", low="33.00", close="34.00"),
        _bar(date(2026, 11, 6), open_="33.00", high="33.20", low="31.90", close="32.10"),
    ]
    out = retrospect.hypothetical(plan=_staged_plan(), bars=bars, context=no_signals)
    assert out["status"] == "exited" and out["exit_reason"] == "trailing_stop"
    assert out["exit_session"] == date(2026, 11, 6) and out["exit_price"] == D("32.00")
    assert out["r_multiple"] == D("0.96") and out["sessions_held"] == 3


def test_hypothetical_all_three_targets_then_the_trail_follows_the_swing_low():
    """到第三目标位那天起，止损抬到第二目标位；之后确认的波段低点（context 给）下方 0.25 ATR 再抬。"""
    seen = []

    def context(history, since, start):
        seen.append(since)
        low = D("36.50") if since is not None else None
        return {"trend_break": None, "swing_low": low, "atr": D("1.00")}

    bars = [
        _bar(date(2026, 11, 3), open_="32.00", high="32.50", low="31.90", close="32.00"),
        _bar(date(2026, 11, 4), open_="32.50", high="36.50", low="32.40", close="36.40"),  # 一天跨三个目标位
        _bar(date(2026, 11, 5), open_="36.40", high="36.90", low="36.30", close="36.80"),  # 开盘卖两档；有了新低点
        _bar(date(2026, 11, 6), open_="36.80", high="37.00", low="36.20", close="37.00"),  # 低点 36.20 ≤ 止损 36.25
    ]
    out = retrospect.hypothetical(plan=_staged_plan(), bars=bars, context=context)
    assert seen[:3] == [None, None, date(2026, 11, 4)]  # 第三目标位那天之后才把 since 交给 context
    assert out["status"] == "exited" and out["exit_reason"] == "trailing_stop"
    # 第 2 天开盘卖 30 + 30 股（36.00 目标位当天不再卖）；第 3 天止损 36.25 = 36.50 − 0.25 × 1，按 min(开盘 36.80, 36.25)
    assert out["exit_price"] == D("36.25")
    gained = 60 * (D("36.40") - D("32.00")) + 30 * (D("36.25") - D("32.00"))
    assert out["r_multiple"] == (gained / (90 * D("0.80"))).quantize(D("0.01"))


def test_hypothetical_trend_break_sells_the_rest_at_the_next_open():
    def context(history, since, start):
        broke = history[-1]["price_date"] == date(2026, 11, 4)
        return {"trend_break": "趋势破坏：x" if broke else None, "swing_low": None, "atr": D("1.00")}

    bars = [
        _bar(date(2026, 11, 3), open_="32.00", high="32.50", low="31.90", close="32.00"),
        _bar(date(2026, 11, 4), open_="32.20", high="32.60", low="32.00", close="32.30"),  # 趋势破坏
        _bar(date(2026, 11, 5), open_="32.80", high="33.00", low="32.70", close="32.90"),  # 次日开盘全卖
    ]
    out = retrospect.hypothetical(plan=_staged_plan(), bars=bars, context=context)
    assert out["status"] == "exited" and out["exit_reason"] == "trend_broken"
    assert out["exit_session"] == date(2026, 11, 5) and out["exit_price"] == D("32.80")
    assert out["r_multiple"] == D("1.00")  # (32.80 − 32.00) / 0.80
    # 趋势破坏落在最后一根日线上（没有下一根）→ 进行中
    open_ended = retrospect.hypothetical(plan=_staged_plan(), bars=bars[:2], context=context)
    assert open_ended["status"] == "unfinished" and open_ended["exit_reason"] is None


def test_hypothetical_small_positions_are_not_split_below_one_share():
    """1 股不分批：到第一目标位只抬止损；2 股第一目标位卖 1 股、第二目标位不卖。"""
    bars = [
        _bar(date(2026, 11, 3), open_="32.00", high="32.50", low="31.90", close="32.00"),
        _bar(date(2026, 11, 4), open_="32.50", high="35.20", low="32.40", close="35.00"),  # 第一、第二目标位
        _bar(date(2026, 11, 5), open_="35.10", high="35.30", low="34.90", close="35.20"),
    ]
    one = retrospect.hypothetical(plan=_staged_plan(shares=1), bars=bars, context=no_signals)
    assert one["status"] == "unfinished" and one["r_multiple"] == D("4.00")  # 全部按最后收盘 35.20：3.20 / 0.80
    two = retrospect.hypothetical(plan=_staged_plan(shares=2), bars=bars, context=no_signals)
    # 第一目标位卖 1 股（次日开盘 35.10，赚 3.10），第二目标位不再卖；剩 1 股按最后收盘 35.20 算（赚 3.20）
    assert two["r_multiple"] == D("3.94")  # 6.30 / (2 × 0.80)


def test_hypothetical_unfinished_marks_to_last_close():
    bars = [
        _bar(date(2026, 11, 3), open_="32.00", high="32.50", low="31.90", close="32.00"),
        _bar(date(2026, 11, 4), open_="32.30", high="32.80", low="32.20", close="32.80"),
        _bar(date(2026, 11, 5), open_="32.80", high="33.10", low="32.70", close="33.00"),
    ]
    out = retrospect.hypothetical(plan=_plan(status="expired"), bars=bars, context=no_signals)
    assert out["status"] == "unfinished" and out["reason"] is None
    assert out["exit_session"] == date(2026, 11, 5) and out["exit_price"] == D("33.00")
    assert out["sessions_held"] == 2 and out["r_multiple"] == D("1.25")


def _staged_bars():
    """90 股：第 2 天到第一目标位，第 3 天开盘卖 30 并到第二目标位，第 4 天开盘卖 30，当天最低触及抬高后的止损 34.00。"""
    return [
        _bar(date(2026, 11, 3), open_="32.00", high="32.50", low="31.90", close="32.00"),
        _bar(date(2026, 11, 4), open_="32.50", high="34.20", low="32.40", close="34.00"),  # 第一目标位，止损抬到成本
        _bar(date(2026, 11, 5), open_="34.30", high="35.20", low="33.00", close="35.00"),  # 开盘卖 30；第二目标位，止损抬到 34
        _bar(date(2026, 11, 6), open_="35.10", high="35.30", low="33.90", close="34.50"),  # 开盘卖 30；低点触及止损
    ]


def test_hypothetical_returns_each_sell_and_the_stage():
    out = retrospect.hypothetical(plan=_staged_plan(), bars=_staged_bars(), context=no_signals)
    assert [sell["reason"] for sell in out["sells"]] == ["target1", "target2", "trailing_stop"]
    assert [(sell["session"], sell["price"], sell["shares"]) for sell in out["sells"]] == [
        (date(2026, 11, 5), D("34.30"), 30),
        (date(2026, 11, 6), D("35.10"), 30),
        (date(2026, 11, 6), D("34.00"), 30),  # min(开盘 35.10, 当日生效止损 34.00)
    ]
    assert sum(sell["shares"] for sell in out["sells"]) == 90
    assert out["stage"] == 2 and out["exit_reason"] == "trailing_stop"
    gained = 30 * (D("34.30") - 32) + 30 * (D("35.10") - 32) + 30 * (D("34.00") - 32)
    assert out["r_multiple"] == (gained / (90 * D("0.80"))).quantize(D("0.01"))


def test_hypothetical_passes_the_fill_session_to_context():
    starts = []

    def context(history, since, start):
        starts.append(start)
        return {"trend_break": None, "swing_low": None, "atr": D("1.00")}

    out = retrospect.hypothetical(plan=_staged_plan(), bars=_staged_bars(), context=context)
    assert out["fill_session"] == date(2026, 11, 3)
    assert starts and set(starts) == {out["fill_session"]}


def test_hypothetical_stops_at_max_sessions():
    bars = [
        _bar(date(2026, 11, day), open_="32.00", high="32.30", low="31.80", close="32.00" if day != 10 else "32.05")
        for day in (3, 4, 5, 6, 9, 10, 11, 12)  # 一直横着走，第 5 个持有日是 11-10
    ]
    out = retrospect.hypothetical(plan=_staged_plan(), bars=bars, context=no_signals, max_sessions=5)
    assert out["status"] == "exited" and out["exit_reason"] == "cap"
    assert out["sessions_held"] == 5 and out["exit_session"] == date(2026, 11, 10)
    assert out["exit_price"] == D("32.05")  # 那天的收盘
    assert [(sell["reason"], sell["shares"]) for sell in out["sells"]] == [("cap", 90)]
    uncapped = retrospect.hypothetical(plan=_staged_plan(), bars=bars, context=no_signals)
    assert uncapped["status"] == "unfinished" and uncapped["sessions_held"] == 7


def test_existing_keys_unchanged_when_max_sessions_is_none():
    """同一份输入（与 test_hypothetical_staged_exits… 相同）去掉新键之后，与改动前的固定结果逐键相等。"""
    bars = [
        _bar(date(2026, 11, 3), open_="32.00", high="32.50", low="31.90", close="32.00"),
        _bar(date(2026, 11, 4), open_="32.50", high="34.20", low="32.40", close="34.00"),
        _bar(date(2026, 11, 5), open_="34.30", high="34.50", low="33.00", close="34.00"),
        _bar(date(2026, 11, 6), open_="33.00", high="33.20", low="31.90", close="32.10"),
    ]
    out = retrospect.hypothetical(plan=_staged_plan(), bars=bars, context=no_signals, max_sessions=None)
    assert {key: value for key, value in out.items() if key not in ("sells", "stage")} == {
        "void_session": None,
        "status": "exited",
        "reason": None,
        "fill_session": date(2026, 11, 3),
        "fill_price": D("32.00"),
        "exit_session": date(2026, 11, 6),
        "exit_price": D("32.00"),
        "exit_reason": "trailing_stop",
        "sessions_held": 3,
        "r_multiple": D("0.96"),
    }


def test_a_break_before_the_fill_does_not_swallow_the_first_break_after_it():
    """每日复查里趋势破坏的「10 日内不重复」只往回数到买入当天：买入前 5 个交易日有一次原始破位，买入后第 3 天
    再破位，那天的读数仍给出趋势破坏（假设推演传成交日，与每日复查一致）。"""
    from investment_assistant.analysis.signals import SignalParams
    from investment_assistant.facts.retrospect import _signal_context
    from bars_support import make_bars, uptrend_closes

    # 波段低点在 64（最低 138.5，67 确认）；之后涨到 150 再回落，第 X 天收盘 137 跌破；反弹后第 Y 天再跌到 134
    fill_index = 90
    x, y = fill_index - 5, fill_index + 3
    closes = uptrend_closes((74, 150), (x - 1, 141))
    closes += [D("137")] + [D("140") + k for k in range(1, y - x)] + [D("134")]
    bars = make_bars(closes)
    assert len(bars) == y + 1
    fill_session = bars[fill_index]["price_date"]
    context = _signal_context(SignalParams())
    after_fill = context(bars, None, fill_session)
    assert after_fill["trend_break"] is not None  # 买入后第一次破位
    assert context(bars, None, None)["trend_break"] is None  # 不传成交日：买入前的那次把它吞了
    assert context(bars[:x + 1], None, fill_session)["trend_break"] is not None  # 买入前那次本身是原始破位


def test_plan_record_origin_kinds_and_groups():
    bars = [
        _bar(date(2026, 11, 3), open_="32.00", high="32.20", low="31.90", close="32.00"),
        _bar(date(2026, 11, 6), open_="32.50", high="32.70", low="32.40", close="32.50"),
    ]
    candidate = {"trigger_rules": ["pullback", "trend_reclaim"], "setup_tier": "favorable", "industry": "半导体"}
    record = retrospect.plan_record(
        plan=_plan(
            status="closed",
            ended_session=date(2026, 11, 6),
            end_reason="已平仓：持有到期",
            outcome={
                "entry_in_zone": True,
                "exit_reason": "max_hold",
                "r_multiple": D("0.63"),
                "r_text": None,
                "stop_delay_sessions": None,
            },
        ),
        events=[
            _event("stop_order_confirmed", date(2026, 11, 3)),
            _event("sell_instruction", date(2026, 11, 5), "持有到期"),
        ],
        trades=[
            _trade("buy", date(2026, 11, 3), "32.00", 100, tid=1),
            _trade("sell", date(2026, 11, 6), "32.50", 100, tid=2),
        ],
        bars=bars,
        candidate=candidate,
        context=no_signals,
    )
    assert record == {
        "plan_id": 21,
        "ticker": "AAPL",
        "status": "closed",
        "kind": "planned",
        "origin_kind": "rule",
        "session": date(2026, 11, 2),
        "ended_session": date(2026, 11, 6),
        "end_reason": "已平仓：持有到期",
        "planned": {
            "entry_low": D("31.80"),
            "entry_high": D("32.10"),
            "initial_stop": D("31.20"),
            "target1": D("34.00"),
            "target2": None,
            "target3": None,
            "valid_from": date(2026, 11, 3),
            "valid_until": date(2026, 11, 9),
            "shares": 100,
        },
        "actual": {
            "first_buy": {"price": D("32.00"), "session": date(2026, 11, 3), "quantity": D(100)},
            "last_sell": {"price": D("32.50"), "session": date(2026, 11, 6)},
            "quantity": D(100),
        },
        "outcome": record["outcome"],
        "r_multiple": D("0.63"),
        "r_text": None,
        "tags": [],
        "followed": True,
        "hypothetical": None,  # closed 不算假设结果
        "groups": {"signal_kinds": ["pullback", "trend_reclaim"], "industry": "半导体"},  # 旧计划：沿用旧触发规则标签
    }
    # candidate 缺失 → 空分组
    no_candidate = retrospect.plan_record(
        plan=_plan(status="expired"), events=[], trades=[], bars=bars[:1], candidate=None, context=no_signals
    )
    assert no_candidate["origin_kind"] == "rule"
    assert no_candidate["groups"] == {"signal_kinds": [], "industry": None}
    assert no_candidate["hypothetical"] is not None  # 没买的计划算假设结果
    # 研究转成的计划 → 「用户研究」
    research = retrospect.plan_record(
        plan=_plan(status="expired", research_id=5), events=[], trades=[], bars=bars[:1], candidate=None, context=no_signals
    )
    assert research["origin_kind"] == "research"
    assert research["groups"] == {"signal_kinds": ["用户研究"], "industry": "用户研究"}
    # 补录 → origin_kind adopted、R 倍数「补录，不计」、无标签、无假设结果
    adopted = retrospect.plan_record(
        plan=_plan(kind="adopted", status="closed", outcome={"r_multiple": None, "r_text": "补录，不计"}),
        events=[],
        trades=[_trade("buy", date(2026, 11, 3), "32.00", 100), _trade("sell", date(2026, 11, 6), "32.50", 100)],
        bars=bars,
        candidate=None,
        context=no_signals,
    )
    assert adopted["origin_kind"] == "adopted" and adopted["r_text"] == "补录，不计"
    assert adopted["tags"] == [] and adopted["hypothetical"] is None


def test_new_plans_group_by_signal_kind_old_plans_keep_labels():
    """有 signal_kinds 的新计划按信号类型（中文）分组，行业取传进来的；旧计划（没有 signal_kinds）仍按候选行的
    旧触发规则标签分组，不会被翻成信号类型。"""
    bars = [_bar(date(2026, 11, 3), open_="32.00", high="32.20", low="31.90", close="32.00")]
    new = retrospect.plan_record(
        plan=_plan(status="expired", signal_kinds=["pullback_end", "range_breakout"]),
        events=[],
        trades=[],
        bars=bars,
        candidate={"trigger_rules": ["volume_breakout"], "industry": "不该用"},  # 新计划不看候选行
        context=no_signals,
        industry="半导体",
    )
    assert new["origin_kind"] == "signal"
    assert new["groups"] == {"signal_kinds": ["回调结束", "整理突破"], "industry": "半导体"}
    old = retrospect.plan_record(
        plan=_plan(status="expired"),
        events=[],
        trades=[],
        bars=bars,
        candidate={"trigger_rules": ["volume_breakout"], "industry": "软件"},
        context=no_signals,
        industry="半导体",  # 旧计划取候选行的行业
    )
    assert old["origin_kind"] == "rule"
    assert old["groups"] == {"signal_kinds": ["volume_breakout"], "industry": "软件"}
    stats = retrospect.rule_stats(
        [
            _record(r_multiple=D("1.00"), groups=new["groups"]),
            _record(r_multiple=D("-1.00"), groups=old["groups"]),
        ],
        key="signal_kinds",
        realized=True,
        min_sample=1,
    )
    assert {row["group"] for row in stats} == {"回调结束", "整理突破", "volume_breakout"}


def test_signal_kind_text_matches_the_analysis_table():
    from investment_assistant.analysis.signals import SIGNAL_TEXT

    assert retrospect.SIGNAL_KIND_TEXT == SIGNAL_TEXT


def test_is_week_end_and_bounds():
    assert retrospect.is_week_end(date(2026, 11, 6)) is True  # 周五
    assert retrospect.is_week_end(date(2026, 11, 5)) is False
    assert retrospect.is_week_end(date(2026, 11, 25)) is False  # 周三：26 日感恩节休市，27 日仍是本周交易日
    assert retrospect.is_week_end(date(2026, 11, 27)) is True  # 周五：下一交易日 30 日落下周
    assert retrospect.week_bounds(date(2026, 11, 4)) == (date(2026, 11, 2), date(2026, 11, 4))
    assert retrospect.week_bounds(date(2026, 11, 8)) == (date(2026, 11, 2), date(2026, 11, 8))


def test_weekly_summary_counts_and_lists():
    records = [
        _record(
            ticker="AAPL",
            ended_session=date(2026, 11, 5),
            followed=False,
            tags=[{"code": "early_sell", "text": "早卖", "sessions": None}],
            r_multiple=D("1.25"),
            outcome={"exit_reason": "manual"},
        ),
        _record(
            ticker="MSFT",
            ended_session=date(2026, 11, 4),
            followed=True,
            tags=[],
            r_multiple=D("-0.50"),
            outcome={"exit_reason": "initial_stop"},
        ),
        _record(
            ticker="TSLA",
            status="expired",
            ended_session=date(2026, 11, 6),
            end_reason="5 个交易日未买入",
            followed=True,
            tags=[{"code": "not_filled", "text": "未买入：价格未进入场区间", "sessions": None}],
            r_multiple=None,
            outcome={},
            hypothetical={"status": "not_filled", "reason": "never_in_zone"},
        ),
        _record(
            ticker="NVDA", ended_session=date(2026, 11, 13), r_multiple=D("9.99"), outcome={"exit_reason": "manual"}
        ),  # 下周，不计
    ]
    signals_week = [
        {"ticker": "MSFT", "session": date(2026, 11, 2), "kind": "pullback_end", "outcome": "planned"},
        {"ticker": "NVDA", "session": date(2026, 11, 3), "kind": "pullback_end", "outcome": "vetoed"},
        {"ticker": "ORCL", "session": date(2026, 11, 4), "kind": "range_breakout", "outcome": None},
        {"ticker": "AAPL", "session": date(2026, 11, 5), "kind": "trend_break", "outcome": None},
    ]
    weekly = retrospect.weekly_summary(
        records=records,
        week_start=date(2026, 11, 2),
        week_end=date(2026, 11, 6),
        equity_start=D("12000.00"),
        equity_end=D("12500.50"),
        realized_pnl=D("300.00"),
        signals_week=signals_week,
    )
    assert weekly["ended"] == 3 and weekly["followed"] == 2 and weekly["deviated"] == 1
    assert weekly["tag_counts"] == {"早卖": 1}  # not_filled 不算偏差标签
    assert weekly["closed"] == [
        {"plan_id": 1, "ticker": "AAPL", "r_multiple": D("1.25"), "exit_reason": "manual", "tags": ["早卖"]},
        {"plan_id": 1, "ticker": "MSFT", "r_multiple": D("-0.50"), "exit_reason": "initial_stop", "tags": []},
    ]
    assert weekly["total_r"] == D("0.75")
    assert weekly["not_bought"] == [
        {
            "plan_id": 1,
            "ticker": "TSLA",
            "end_reason": "5 个交易日未买入",
            "hypothetical": {"status": "not_filled", "reason": "never_in_zone"},
        }
    ]
    assert weekly["equity_start"] == D("12000.00") and weekly["equity_end"] == D("12500.50")
    assert weekly["realized_pnl"] == D("300.00")
    assert weekly["signals"] == {
        "total": 4,
        "kinds": [
            {"kind": "pullback_end", "text": "回调结束", "count": 2, "planned": 1},
            {"kind": "range_breakout", "text": "整理突破", "count": 1, "planned": 0},
            {"kind": "trend_break", "text": "趋势破坏", "count": 1, "planned": 0},
        ],
    }
    assert "listing" not in weekly
    assert weekly["week_start"] == date(2026, 11, 2) and weekly["week_end"] == date(2026, 11, 6)


def test_plan_record_normalizes_repo_round_tripped_r_multiple():
    """仓储的 jsonb 编码把 outcome 里的 Decimal 存成字符串（core.dbutil._plan_json），
    回读后的 r_multiple 是 "1.25" 这样的字符串；复盘行归一回 Decimal，聚合不炸。"""
    from json import loads

    from investment_assistant.core.dbutil import _plan_json

    outcome = {
        "entry_in_zone": True,
        "exit_reason": "manual",
        "r_multiple": D("1.25"),
        "r_text": None,
        "stop_delay_sessions": None,
    }
    persisted = loads(_plan_json(outcome))  # 与 v3_plans.outcome 的 jsonb 往返同构
    assert persisted["r_multiple"] == "1.25"  # 存的确实是字符串
    record = retrospect.plan_record(
        plan=_plan(status="closed", outcome=persisted, ended_session=date(2026, 11, 6), end_reason="已平仓"),
        events=[_event("stop_order_confirmed", date(2026, 11, 3))],
        trades=[
            _trade("buy", date(2026, 11, 3), "32.00", 100, tid=1),
            _trade("sell", date(2026, 11, 6), "33.00", 100, tid=2),
        ],
        bars=[],
        candidate={"trigger_rules": ["pullback"], "setup_tier": "favorable", "industry": "半导体"},
        context=no_signals,
    )
    assert isinstance(record["r_multiple"], D) and record["r_multiple"] == D("1.25")
    weekly = retrospect.weekly_summary(
        records=[record],
        week_start=date(2026, 11, 2),
        week_end=date(2026, 11, 6),
        equity_start=None,
        equity_end=None,
        realized_pnl=D(0),
        signals_week=[],
    )
    assert weekly["total_r"] == D("1.25")
    stats = retrospect.rule_stats([record], key="signal_kinds", realized=True, min_sample=1)
    assert stats[0]["total_r"] == D("1.25") and stats[0]["win_rate"] == D(1)


def test_weekly_deviated_counts_only_tagged_plans():
    """§5.4 的「有偏差」只数打了偏差标签的记录：被替换且价格进过区间的未买计划不算偏差。"""
    touch = [_bar(date(2026, 11, 3), open_="32.00", high="32.20", low="31.90", close="32.00")]
    record = retrospect.plan_record(
        plan=_plan(status="replaced", ended_session=date(2026, 11, 5), end_reason="被更好的候选替换"),
        events=[_event("replaced", date(2026, 11, 5), "被更好的候选替换")],
        trades=[],
        bars=touch,
        candidate=None,
        context=no_signals,
    )
    assert record["tags"] == [] and record["followed"] is False  # 没标签、也不算照做
    weekly = retrospect.weekly_summary(
        records=[record],
        week_start=date(2026, 11, 2),
        week_end=date(2026, 11, 6),
        equity_start=None,
        equity_end=None,
        realized_pnl=D(0),
        signals_week=[],
    )
    assert weekly["ended"] == 1 and weekly["followed"] == 0
    assert weekly["deviated"] == 0  # 有偏差 ≠ 不照做：只有打了偏差标签才算


def test_weekly_signals_are_empty_without_signals():
    weekly = retrospect.weekly_summary(
        records=[],
        week_start=date(2026, 11, 2),
        week_end=date(2026, 11, 6),
        equity_start=None,
        equity_end=None,
        realized_pnl=D(0),
        signals_week=[],
    )
    assert weekly["signals"] == {"total": 0, "kinds": []}


def test_rule_stats_threshold_and_separation():
    records = [
        _record(
            ticker="A",
            r_multiple=D("1.50"),
            groups={"signal_kinds": ["pullback"], "industry": None},
        ),
        _record(
            ticker="B",
            r_multiple=D("-0.50"),
            groups={"signal_kinds": ["pullback"], "industry": None},
        ),
        _record(
            ticker="C",
            r_multiple=D("2.00"),
            groups={"signal_kinds": ["trend_reclaim"], "industry": None},
        ),
        # 没买的计划只有假设结果：realized 不计、hypothetical 计
        _record(
            ticker="D",
            status="expired",
            r_multiple=None,
            hypothetical={"status": "exited", "r_multiple": D("3.00")},
            groups={"signal_kinds": ["pullback"], "industry": None},
        ),
        # 假设结果未离场 / 补录已平仓：两边都不计
        _record(
            ticker="E",
            status="expired",
            hypothetical={"status": "unfinished", "r_multiple": D("9.99")},
            groups={"signal_kinds": ["trend_reclaim"], "industry": None},
        ),
        _record(
            ticker="F",
            kind="adopted",
            r_multiple=None,
            groups={"signal_kinds": ["pullback"], "industry": None},
        ),
        # 一份计划进多组（signal_kinds 两条）
        _record(
            ticker="G",
            r_multiple=D("1.00"),
            groups={"signal_kinds": ["a_rule", "b_rule"], "industry": None},
        ),
    ]
    realized = retrospect.rule_stats(records, key="signal_kinds", realized=True, min_sample=2)
    assert realized == [
        {
            "group": "pullback",
            "sample": 2,
            "win_rate": D("0.5"),
            "avg_r": D("0.50"),
            "total_r": D("1.00"),
            "insufficient": False,
        },
        {"group": "a_rule", "sample": 1, "win_rate": None, "avg_r": None, "total_r": None, "insufficient": True},
        {"group": "b_rule", "sample": 1, "win_rate": None, "avg_r": None, "total_r": None, "insufficient": True},
        {"group": "trend_reclaim", "sample": 1, "win_rate": None, "avg_r": None, "total_r": None, "insufficient": True},
    ]
    # 假设结果表与真实表互不相加：pullback 只有 D 一份（不足门槛）
    hypothetical = retrospect.rule_stats(records, key="signal_kinds", realized=False, min_sample=2)
    assert hypothetical == [
        {"group": "pullback", "sample": 1, "win_rate": None, "avg_r": None, "total_r": None, "insufficient": True}
    ]
    # industry 单值分组照常
    tiers = retrospect.rule_stats(
        [_record(r_multiple=D("1.00"), groups={"signal_kinds": [], "industry": "半导体"})],
        key="industry",
        realized=True,
        min_sample=1,
    )
    assert tiers == [
        {
            "group": "半导体",
            "sample": 1,
            "win_rate": D(1),
            "avg_r": D("1.00"),
            "total_r": D("1.00"),
            "insufficient": False,
        }
    ]


def test_over_cap_tag_from_deviation_event():
    """v3.3：买入后仓位占比高于上限的 deviation 事件 → 标签 over_cap（spec §5.3 / §9）。"""
    plan = _plan(
        status="closed", outcome={"entry_in_zone": True, "exit_reason": "max_hold", "stop_delay_sessions": None}
    )
    trades = [
        _trade("buy", date(2026, 11, 3), "32.00", 100, tid=1),
        _trade("sell", date(2026, 11, 6), "32.50", 100, tid=2),
    ]
    events = [
        _event("deviation", date(2026, 11, 3), "买入后仓位占比 63.2%，高于上限 60%"),
        _event("stop_order_confirmed", date(2026, 11, 3)),
        _event("sell_instruction", date(2026, 11, 5), "持有到期"),
    ]
    tags = retrospect.deviation_tags(plan=plan, events=events, trades=trades, bars=[])
    assert tags == [{"code": "over_cap", "text": "买入后超出仓位上限", "sessions": None}]
    assert "over_cap" in retrospect.DEVIATIONS
    # 别的偏差原因不会误打这个标签
    other = [_event("deviation", date(2026, 11, 3), "成交价 33.00 不在入场区间 31.80–32.10"), *events[1:]]
    codes = [tag["code"] for tag in retrospect.deviation_tags(plan=plan, events=other, trades=trades, bars=[])]
    assert "over_cap" not in codes


def test_rotation_instruction_is_not_a_late_sell():
    """换仓指令不是纪律：只有 rotation_instruction 事件、几天后才卖，不打「卖出指令后晚卖」。"""
    plan = _plan(
        status="closed", outcome={"entry_in_zone": True, "exit_reason": "rotation", "stop_delay_sessions": None}
    )
    tags = retrospect.deviation_tags(
        plan=plan,
        events=[
            _event("rotation_instruction", date(2026, 11, 2), "换仓指令：卖出 150 股，换至 BBB"),
            _event("stop_order_confirmed", date(2026, 11, 3)),
        ],
        trades=[
            _trade("buy", date(2026, 11, 3), "32.00", 300, tid=1),
            _trade("sell", date(2026, 11, 10), "31.00", 300, tid=2),
        ],
        bars=[],
    )
    assert "late_sell_after_instruction" not in [tag["code"] for tag in tags]
    assert tags == []
