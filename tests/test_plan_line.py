"""Plan-line pure functions: pending review, staged-exit holding checks, next action, outcomes."""

from datetime import date, datetime, timedelta
from decimal import Decimal as D
from zoneinfo import ZoneInfo

from investment_assistant.execution import plan_line, positions

NY = ZoneInfo("America/New_York")


def _pending_plan(**over):
    row = {
        "id": 7,
        "ticker": "AAPL",
        "status": "pending",
        "kind": "planned",
        "entry_low": D("31.80"),
        "entry_high": D("32.10"),
        "stop": D("31.20"),
        "target1": D("34.00"),
        "initial_stop": D("31.20"),
        "atr": D("1.00"),
        "trailing": False,
        "valid_from": date(2026, 11, 3),
        "valid_until": date(2026, 11, 9),
        "session": date(2026, 11, 2),
    }
    row.update(over)
    return row


def _open_plan(**over):
    row = {
        "id": 8,
        "ticker": "AAPL",
        "status": "open",
        "kind": "planned",
        "entry_low": D(96),
        "entry_high": D(104),
        "stop": D(100),
        "target1": D(130),
        "initial_stop": D(100),
        "atr": D(2),
        "trailing": False,
        "confirmed_stop_order": None,
        "sell_instruction": None,
        "start_session": date(2026, 11, 2),
        "max_hold_sessions": 20,
        "stop_hit_session": None,
    }
    row.update(over)
    return row


def _bar(close, low=None, high=None):
    return {
        "close": D(str(close)),
        "low": D(str(close if low is None else low)),
        "high": D(str(close if high is None else high)),
    }


def test_pending_invalidated_on_close_below_stop():
    result = plan_line.pending_check(
        plan=_pending_plan(), bar=_bar("30.95", low="30.80", high="31.50"), earnings=None, session=date(2026, 11, 3)
    )
    assert result is not None
    assert result["event"] == "invalidated"
    assert "30.95" in result["reason"] and "31.20" in result["reason"]
    assert result["reason"] == "收盘 30.95 跌破止损 31.20，未买入"


def test_pending_expired_on_valid_until():
    result = plan_line.pending_check(plan=_pending_plan(), bar=_bar("32.00"), earnings=None, session=date(2026, 11, 9))
    assert result == {"event": "expired", "reason": "5 个交易日未买入"}


def test_pending_earnings_in_validity_invalidates():
    earnings = {"status": "known", "earnings_date": date(2026, 11, 5)}
    result = plan_line.pending_check(
        plan=_pending_plan(), bar=_bar("32.00"), earnings=earnings, session=date(2026, 11, 3)
    )
    assert result == {"event": "invalidated", "reason": "财报进入有效期"}
    # 顺序：收盘跌破止损优先于财报（spec §6.3）
    both = plan_line.pending_check(
        plan=_pending_plan(), bar=_bar("30.95"), earnings=earnings, session=date(2026, 11, 3)
    )
    assert both is not None
    assert both["reason"] == "收盘 30.95 跌破止损 31.20，未买入"
    # 缺日线时跳过第 1 条，财报照查
    no_bar = plan_line.pending_check(plan=_pending_plan(), bar=None, earnings=earnings, session=date(2026, 11, 3))
    assert no_bar == {"event": "invalidated", "reason": "财报进入有效期"}


def test_pending_missing_bar_only_checks_expiry():
    result = plan_line.pending_check(plan=_pending_plan(), bar=None, earnings=None, session=date(2026, 11, 3))
    assert result is None


def test_split_adjust():
    plan = {
        "entry_low": D("31.80"),
        "entry_high": D("32.10"),
        "stop": D("30.00"),
        "target1": D("36.00"),
        "initial_stop": D("30.00"),
        "confirmed_stop_order": D("30.00"),
        "atr": D("2.00"),
        "shares": 100,
    }
    before, after = plan_line.split_adjust(plan, D(2))
    assert before["stop"] == D("30.00") and before["shares"] == 100
    assert after["entry_low"] == D("15.90") and after["entry_high"] == D("16.05")
    assert after["stop"] == D("15.00") and after["target1"] == D("18.00")
    assert after["initial_stop"] == D("15.00") and after["confirmed_stop_order"] == D("15.00")
    assert after["atr"] == D("1.00") and after["shares"] == 200
    # 原字典不被改动
    assert plan["stop"] == D("30.00") and plan["shares"] == 100


def test_held_sessions():
    assert plan_line.held_sessions(date(2026, 11, 6), date(2026, 11, 9)) == 1  # 周五 → 下周一
    assert plan_line.held_sessions(date(2026, 11, 2), date(2026, 11, 6)) == 4


def test_deviations():
    plan = _pending_plan(shares=100)
    assert plan_line.deviations(plan=plan, price=D("32.00"), quantity=D(100)) == []
    price_out = plan_line.deviations(plan=plan, price=D("33.00"), quantity=D(100))
    assert len(price_out) == 1 and "33.00" in price_out[0]
    both = plan_line.deviations(plan=plan, price=D("33.00"), quantity=D(150))
    assert len(both) == 2 and "150" in both[1]


def test_stop_order_raise_text_trims_storage_zeros():
    position = {"quantity": D(10), "avg_cost": D(95), "opened_at": None}
    plan = {**_open_plan(), "stop": D("100.500000"), "confirmed_stop_order": D("95.000000")}
    action = plan_line.next_action(plan=plan, position=position, unchecked=False)
    assert action["text"] == "止损单需上调至 100.50（当前挂单 95.00）"


# ---- 止损单数量待改与平仓结果 ----


def test_next_action_stale_stop_quantity():
    position = {"quantity": D(151)}
    plan = _open_plan(confirmed_stop_order=D(100), stop_quantity_stale=True)
    action = plan_line.next_action(plan=plan, position=position, unchecked=False)
    assert action == {"kind": "stop_order", "text": "止损单数量需改为 151 股", "stop": D(100), "reason": None}
    # 价位同时需要上调：仍是原来的「止损单需上调至 …」文案
    raise_first = plan_line.next_action(
        plan={**plan, "stop": D(104), "confirmed_stop_order": D(100)}, position=position, unchecked=False
    )
    assert raise_first["text"] == "止损单需上调至 104.00（当前挂单 100.00）"
    # 数量没有待改标记时照旧继续持有
    fresh = plan_line.next_action(plan=_open_plan(confirmed_stop_order=D(100)), position=position, unchecked=False)
    assert fresh["kind"] == "hold"


def test_close_outcome_trend_broken_exit_reason():
    lots = [{"quantity": D(100), "entry_cost_per_share": D(50), "realized_pnl": D(800)}]
    plan = {"kind": "planned", "initial_stop": D(46), "sell_instruction": "trend_broken", "stop_hit_session": None}
    outcome = plan_line.close_outcome(plan=plan, closed_lots=lots, trades=[], sessions_since_stop_hit=None)
    assert outcome["exit_reason"] == "trend_broken"
    hit = plan_line.close_outcome(
        plan={**plan, "stop_hit_session": date(2026, 11, 5), "trailing": False},
        closed_lots=lots,
        trades=[],
        sessions_since_stop_hit=0,
    )
    assert hit["exit_reason"] == "initial_stop"


def test_split_adjust_scales_target_sell_quantity():
    plan = {"stop": D("30.00"), "shares": 100, "sell_quantity": D(150)}
    before, after = plan_line.split_adjust(plan, D(2))
    assert before["sell_quantity"] == D(150) and after["sell_quantity"] == D(300)
    assert after["shares"] == 200
    none_before, none_after = plan_line.split_adjust({"stop": D("30.00"), "sell_quantity": None}, D(2))
    assert "sell_quantity" not in none_before and "sell_quantity" not in none_after


# ---- v3.5：三个目标位的分批出场与止损（spec §5.5） ----

YESTERDAY = date(2026, 11, 9)
TODAY = date(2026, 11, 10)


def plan(**kw):
    row = {
        "stop": D(95),
        "stage": 0,
        "target1": D(110),
        "target2": D(120),
        "target3": D(130),
        "tranche_shares": None,
        "sell_instruction": None,
        "sell_quantity": None,
        "start_session": YESTERDAY,
    }
    row.update(kw)
    return row


def bar(low, high, close):
    return {"low": D(str(low)), "high": D(str(high)), "close": D(str(close))}


def check(
    *, plan, bar, quantity=9, avg_cost=D(100), session=TODAY, trend_break=None, swing_low=None, atr=None, **extra
):
    return plan_line.holding_check(
        plan=plan,
        bar=bar,
        session=session,
        avg_cost=avg_cost,
        quantity=quantity,
        trend_break=trend_break,
        swing_low=swing_low,
        atr=atr,
        **extra,
    )


def names(result):
    return [e["event"] for e in result["events"]]


def carry(base, result):
    """The plan as the host stores it after a check."""
    return {
        **base,
        "stop": result["stop"],
        "stage": result["stage"],
        "tranche_shares": result["tranche_shares"],
        "sell_instruction": result["sell_instruction"],
        "sell_quantity": result["sell_quantity"],
    }


def test_stop_and_target_same_bar_is_a_stop_out():
    result = check(plan=plan(), bar=bar(94, 111, 100))
    assert names(result) == ["stop_hit"]
    assert result["stage"] == 0
    assert result["sell_instruction"] is None and result["sell_quantity"] is None
    assert result["stop"] == D(95) and result["unchecked"] is False


def test_t1_sells_a_third_and_moves_stop_to_cost():
    result = check(plan=plan(), bar=bar(99, 111, 108), quantity=9, avg_cost=D(100))
    assert "target_hit" in names(result)
    assert names(result).count("stop_raised") == 1
    assert "sell_instruction" not in names(result)
    assert result["stage"] == 1
    assert result["tranche_shares"] == 3
    assert result["sell_instruction"] == "target" and result["sell_quantity"] == 3
    assert result["stop"] == D(100)


def test_stop_waits_when_cost_is_not_below_close():
    base = plan()
    first = check(plan=base, bar=bar(99, 111, "99.5"), quantity=9, avg_cost=D(100))
    assert first["stage"] == 1 and first["stop"] == D(95)
    assert "stop_raised" not in names(first)
    second = check(
        plan=carry(base, first),
        bar=bar(100, 104, 103),
        quantity=9,
        avg_cost=D(100),
        session=date(2026, 11, 11),
    )
    assert second["stop"] == D(100)
    assert "target_hit" not in names(second) and names(second) == ["stop_raised"]


def test_gap_through_two_targets_in_one_day():
    result = check(plan=plan(), bar=bar(109, 121, 120), quantity=9)
    assert "target_hit" in names(result) and "target2_hit" in names(result)
    assert names(result).count("stop_raised") == 1
    assert result["stage"] == 2
    assert result["sell_quantity"] == 6
    assert result["stop"] == D(110)


def test_t3_does_not_sell_and_then_trails_swing_lows():
    base = plan(stage=2, stop=D(110), tranche_shares=3, sell_instruction=None)
    first = check(plan=base, bar=bar(121, 131, 129), quantity=3)
    assert names(first) == ["target3_hit", "stop_raised"]
    assert first["stage"] == 3 and first["stop"] == D(120)
    assert first["sell_instruction"] is None and first["sell_quantity"] is None
    second = check(
        plan=carry(base, first),
        bar=bar(127, 130, 129),
        quantity=3,
        swing_low=D(125),
        atr=D(2),
        session=date(2026, 11, 11),
    )
    assert second["stop"] == D("124.50")
    assert names(second) == ["stop_raised"]


def test_one_share_never_gets_a_target_sell():
    result = check(plan=plan(), bar=bar(99, 121, 119), quantity=1)
    assert result["stage"] == 2
    assert result["sell_instruction"] is None and result["sell_quantity"] is None
    assert result["stop"] == D(110)


def test_two_shares_sell_one_at_t1_only():
    base = plan()
    first = check(plan=base, bar=bar(99, 111, 108), quantity=2)
    assert first["sell_quantity"] == 1 and first["stage"] == 1
    second = check(plan=carry(base, first), bar=bar(108, 121, 120), quantity=2, session=date(2026, 11, 11))
    assert second["stage"] == 2 and second["sell_quantity"] == 1
    # both targets on one bar: still one share
    same_day = check(plan=base, bar=bar(99, 121, 120), quantity=2)
    assert same_day["stage"] == 2 and same_day["sell_quantity"] == 1


def test_trend_break_sells_everything_and_skips_targets():
    result = check(plan=plan(), bar=bar(99, 111, 100), trend_break="收盘跌破波段低点 101.20")
    assert result["sell_instruction"] == "trend_broken" and result["sell_quantity"] is None
    assert result["stage"] == 0
    assert names(result) == ["sell_instruction"]
    assert result["events"][0]["reason"] == "收盘跌破波段低点 101.20"
    assert "target_hit" not in names(result)


def test_entry_day_ignores_targets_and_checks_stop_on_close():
    result = check(plan=plan(start_session=TODAY), bar=bar(94, 111, 96), session=TODAY)
    assert result["events"] == []
    assert result["stage"] == 0 and result["stop"] == D(95)
    # on the entry day the stop is judged on the close only
    out = check(plan=plan(start_session=TODAY), bar=bar(94, 111, 94), session=TODAY)
    assert names(out) == ["stop_hit"]


def test_stop_never_moves_down():
    result = check(plan=plan(stage=1, stop=D(105)), bar=bar("105.5", 108, 107), quantity=9, avg_cost=D(100))
    assert result["stop"] == D(105) and result["events"] == []


def test_missing_bar_is_unchecked():
    base = plan(stage=1, stop=D(100), tranche_shares=3, sell_instruction="target", sell_quantity=3)
    result = check(plan=base, bar=None)
    assert result == {
        "events": [],
        "stop": D(100),
        "stage": 1,
        "tranche_shares": 3,
        "sell_instruction": "target",
        "sell_quantity": 3,
        "unchecked": True,
    }


def test_thesis_broken_is_not_overwritten_by_a_target():
    result = check(plan=plan(sell_instruction="thesis_broken"), bar=bar(99, 111, 108), quantity=9)
    assert result["sell_instruction"] == "thesis_broken" and result["sell_quantity"] is None
    assert result["stage"] == 1
    assert "target_hit" in names(result)


def test_trend_break_does_not_overwrite_thesis_broken():
    result = check(plan=plan(sell_instruction="thesis_broken"), bar=bar(99, 100, 100), trend_break="趋势破坏")
    assert result["sell_instruction"] == "thesis_broken" and names(result) == []


def test_target_sell_adds_to_a_pending_target_instruction():
    base = plan(stage=1, stop=D(100), tranche_shares=3, sell_instruction="target", sell_quantity=3)
    result = check(plan=base, bar=bar(110, 121, 120), quantity=9)
    assert result["stage"] == 2 and result["sell_quantity"] == 6
    # never more than is held (and never the last share)
    capped = check(plan=base, bar=bar(110, 121, 120), quantity=4)
    assert capped["sell_quantity"] == 3


def test_stops_are_monotone_over_a_run():
    base = plan()
    stop = base["stop"]
    days = [
        (bar(99, 111, 108), None),
        (bar(106, 121, 120), None),
        (bar(115, 131, 129), None),
        (bar(122, 130, 126), D(121)),
        (bar(121, 130, 127), D(110)),  # 较低的波段低点不拉低止损
    ]
    session = TODAY
    for day, swing in days:
        result = check(plan=base, bar=day, quantity=9, swing_low=swing, atr=D(2), session=session)
        assert result["stop"] >= stop
        stop = result["stop"]
        base = carry(base, result)
        session = date(2026, 11, 11) if session == TODAY else session + timedelta(days=1)
    assert base["stage"] == 3 and stop == D("120.50")


def test_gap_through_t1_t2_closing_between_cost_and_t1_raises_to_cost():
    result = check(plan=plan(), bar=bar(99, 121, 105), quantity=9, avg_cost=D(100))
    assert result["stage"] == 2
    assert result["stop"] == D(100)
    assert names(result).count("stop_raised") == 1


def test_t3_day_with_trail_above_close_raises_to_t2():
    base = plan(stage=2, stop=D(110), tranche_shares=3)
    result = check(plan=base, bar=bar(121, 131, 129), quantity=3, swing_low=D(130), atr=D(2))
    assert result["stage"] == 3
    assert result["stop"] == D(120)
    assert names(result) == ["target3_hit", "stop_raised"]


def test_trend_break_again_on_a_trend_broken_plan_emits_nothing():
    base = plan(sell_instruction="trend_broken")
    result = check(plan=base, bar=bar(99, 100, 100), trend_break="仍在趋势破坏中")
    assert result["sell_instruction"] == "trend_broken" and result["sell_quantity"] is None
    assert result["events"] == []


def test_next_action_text_names_the_target_that_sold_not_t3():
    plan_row = _open_plan(sell_instruction="target", sell_quantity=6, stage=3)
    action = plan_line.next_action(plan=plan_row, position={"quantity": D(9)}, unchecked=False)
    assert action["text"] == "下次开盘卖出 6 股（第 2 目标位）"


def test_next_action_target_sell_text():
    action = plan_line.next_action(
        plan=_open_plan(sell_instruction="target", sell_quantity=3, stage=1),
        position={"quantity": D(9)},
        unchecked=False,
    )
    assert action["kind"] == "target_sell"
    assert action["text"] == "下次开盘卖出 3 股（第 1 目标位）"
    assert action["sell_quantity"] == 3 and action["stop"] is None


def test_next_action_sell_reasons_and_priority():
    position = {"quantity": D(10), "avg_cost": D(95), "opened_at": None}
    base = _open_plan()
    hit = plan_line.next_action(
        plan={**base, "stop_hit_session": date(2026, 11, 2), "sell_instruction": "thesis_broken"},
        position=position,
        unchecked=True,
    )
    assert hit == {"kind": "stop_hit_unresolved", "text": "止损已触及，未见卖出记录", "stop": D(100), "reason": None}
    assert (
        plan_line.next_action(plan={**base, "stop_hit_session": date(2026, 11, 2)}, position=None, unchecked=False)[
            "kind"
        ]
        == "stop_order"
    )
    thesis = plan_line.next_action(
        plan={**base, "sell_instruction": "thesis_broken"}, position=position, unchecked=True
    )
    assert thesis == {"kind": "sell_next_open", "text": "下次开盘卖出", "stop": None, "reason": "论点失效"}
    trend = plan_line.next_action(
        plan={**base, "sell_instruction": "trend_broken"}, position=position, unchecked=False
    )
    assert trend["kind"] == "sell_next_open" and trend["reason"] == "趋势破坏"
    # a full-sale instruction outranks a target tranche, and a target tranche outranks 缺日线
    both = plan_line.next_action(
        plan={**base, "sell_instruction": "thesis_broken", "sell_quantity": 3, "stage": 1},
        position=position,
        unchecked=False,
    )
    assert both["kind"] == "sell_next_open"
    target = plan_line.next_action(
        plan={**base, "sell_instruction": "target", "sell_quantity": 3, "stage": 1}, position=position, unchecked=True
    )
    assert target["kind"] == "target_sell"
    assert plan_line.next_action(plan=base, position=position, unchecked=True) == {
        "kind": "unchecked",
        "text": "缺日线，无法检查止损",
        "stop": None,
        "reason": None,
    }
    assert plan_line.next_action(plan=base, position=position, unchecked=False)["text"] == "未确认止损单"
    raise_needed = plan_line.next_action(
        plan={**base, "confirmed_stop_order": D(95)}, position=position, unchecked=False
    )
    assert raise_needed["text"] == "止损单需上调至 100.00（当前挂单 95.00）"
    assert plan_line.next_action(plan={**base, "confirmed_stop_order": D(100)}, position=position, unchecked=False) == {
        "kind": "hold",
        "text": "继续持有",
        "stop": D(100),
        "reason": None,
    }
    assert plan_line.ACTIVE == ("pending", "open")
    assert plan_line.ENDED == ("closed", "expired", "invalidated", "replaced", "cancelled")


def test_close_outcome():
    trades = [
        {
            "id": 1,
            "ticker": "AAPL",
            "side": "buy",
            "quantity": D(100),
            "price": D(50),
            "fee": D(0),
            "executed_at": datetime(2026, 11, 2, 15, tzinfo=NY),
            "voided_at": None,
        },
        {
            "id": 2,
            "ticker": "AAPL",
            "side": "sell",
            "quantity": D(100),
            "price": D(58),
            "fee": D(0),
            "executed_at": datetime(2026, 11, 16, 15, tzinfo=NY),
            "voided_at": None,
        },
    ]
    closed = positions.build(trades)["closed"]
    base = {
        "kind": "planned",
        "initial_stop": D(46),
        "stop_hit_session": None,
        "stage": 0,
        "sell_instruction": None,
        "entry_low": D(48),
        "entry_high": D(52),
    }
    out = plan_line.close_outcome(plan=base, closed_lots=closed, trades=trades, sessions_since_stop_hit=None)
    assert out["realized_pnl"] == D(800)
    assert out["realized_pct"] == D("0.16")
    assert out["r_multiple"] == D(2)
    assert out["r_text"] is None
    assert out["exit_reason"] == "manual"
    assert out["stop_delay_sessions"] is None
    assert out["entry_in_zone"] is True
    adopted = plan_line.close_outcome(
        plan={**base, "kind": "adopted"}, closed_lots=closed, trades=trades, sessions_since_stop_hit=None
    )
    assert adopted["r_multiple"] is None and adopted["r_text"] == "补录，不计"
    # 离场原因：阶段 0 的止损是初始止损，之后是移动止损
    hit = {**base, "stop_hit_session": date(2026, 11, 10)}
    assert (
        plan_line.close_outcome(plan=hit, closed_lots=closed, trades=trades, sessions_since_stop_hit=2)["exit_reason"]
        == "initial_stop"
    )
    assert (
        plan_line.close_outcome(
            plan={**hit, "stage": 1}, closed_lots=closed, trades=trades, sessions_since_stop_hit=2
        )["exit_reason"]
        == "trailing_stop"
    )
    for instruction in ("thesis_broken", "trend_broken"):
        assert (
            plan_line.close_outcome(
                plan={**base, "sell_instruction": instruction},
                closed_lots=closed,
                trades=trades,
                sessions_since_stop_hit=None,
            )["exit_reason"]
            == instruction
        )
    delayed = plan_line.close_outcome(
        plan={**base, "stop_hit_session": date(2026, 11, 12)},
        closed_lots=closed,
        trades=trades,
        sessions_since_stop_hit=2,
    )
    assert delayed["stop_delay_sessions"] == 2
    outside = plan_line.close_outcome(
        plan={**base, "entry_low": D(53)}, closed_lots=closed, trades=trades, sessions_since_stop_hit=None
    )
    assert outside["entry_in_zone"] is False


def test_split_adjust_covers_all_three_targets_and_the_tranche():
    before, after = plan_line.split_adjust(
        {"stop": D("30.00"), "target1": D("36.00"), "target2": D("40.00"), "target3": D("44.00"), "tranche_shares": 3},
        D(2),
    )
    assert after["target1"] == D("18.00") and after["target2"] == D("20.00") and after["target3"] == D("22.00")
    assert before["target3"] == D("44.00") and after["tranche_shares"] == 6


# ---- 最终复查修复：事先挂好的限价卖单、持仓算不出来、趋势破坏顶掉目标位指令 ----


def test_t1_tranche_base_is_the_holding_at_the_open_not_the_close():
    """第一目标位那天开盘持有 9 股、限价单当天卖掉 3 股（收盘持有 6）：每档仍是 9 的三分之一，不是 6 的三分之一；
    当天已卖的 3 股冲抵这一档，不再给卖出指令。"""
    result = check(plan=plan(), bar=bar(99, 111, 108), quantity=6, base_quantity=9, sold_since=3)
    assert result["tranche_shares"] == 3 and result["stage"] == 1
    assert result["sell_instruction"] is None and result["sell_quantity"] is None
    hit = next(e for e in result["events"] if e["event"] == "target_hit")
    assert hit["after"] == {"stage": 1, "sell_shares": 0}


def test_t1_partial_offset_leaves_the_rest_of_the_tranche():
    result = check(plan=plan(), bar=bar(99, 111, 108), quantity=8, base_quantity=9, sold_since=1)
    assert result["tranche_shares"] == 3
    assert (result["sell_instruction"], result["sell_quantity"]) == ("target", 2)
    hit = next(e for e in result["events"] if e["event"] == "target_hit")
    assert hit["after"]["sell_shares"] == 2


def test_sells_beyond_the_tranche_do_not_go_negative():
    result = check(plan=plan(), bar=bar(99, 111, 108), quantity=4, base_quantity=9, sold_since=5)
    assert result["sell_instruction"] is None and result["sell_quantity"] is None


def test_t2_adds_a_new_instruction_less_the_sells_since_that_day():
    base = plan(stage=1, stop=D(100), tranche_shares=3)
    fresh = check(plan=base, bar=bar(110, 121, 120), quantity=6, base_quantity=6, sold_since=0)
    assert (fresh["sell_instruction"], fresh["sell_quantity"]) == ("target", 3)
    offset = check(plan=base, bar=bar(110, 121, 120), quantity=5, base_quantity=6, sold_since=1)
    assert (offset["sell_instruction"], offset["sell_quantity"]) == ("target", 2)


def test_two_targets_on_one_day_share_one_pool_of_prior_sells():
    """同一天两档：已卖的 4 股先冲第一档的 3 股，剩下的 1 股冲第二档，只剩第二档的 2 股。"""
    result = check(plan=plan(), bar=bar(99, 121, 120), quantity=5, base_quantity=9, sold_since=4)
    assert result["stage"] == 2
    assert (result["sell_instruction"], result["sell_quantity"]) == ("target", 2)


def test_unknown_base_leaves_the_tranche_empty_for_a_later_day():
    """持仓算不出来（记录对不上）：不写 0 股，留空，之后哪天能算了再定；目标位照样到，不给卖出指令，结果里标出来。"""
    result = check(plan=plan(), bar=bar(99, 111, 108), quantity=0, base_quantity=None)
    assert result["stage"] == 1 and result["tranche_shares"] is None
    assert result["sell_instruction"] is None and result["sell_quantity"] is None
    assert result["tranche_unknown"] is True
    later = check(plan=carry(plan(), result), bar=bar(108, 121, 120), quantity=9, base_quantity=9)
    assert later["tranche_shares"] == 3 and later["tranche_unknown"] is False
    assert (later["sell_instruction"], later["sell_quantity"]) == ("target", 3)


def test_trend_break_records_the_target_instruction_it_replaces():
    base = plan(stage=1, stop=D(100), tranche_shares=3, sell_instruction="target", sell_quantity=3)
    result = check(plan=base, bar=bar(101, 105, 101), trend_break="趋势破坏")
    assert result["sell_instruction"] == "trend_broken" and result["sell_quantity"] is None
    event = result["events"][0]
    assert event["event"] == "sell_instruction"
    assert event["before"] == {"sell_instruction": "target", "sell_quantity": 3}
    plain = check(plan=plan(), bar=bar(99, 100, 100), trend_break="趋势破坏")
    assert plain["events"][0]["before"] == {}
