"""Golden cases of the execution-side pure functions of Go's internal/domain/retrospect: hand-written edge cases plus
generated ones from a fixed seed. The account data is made up."""

from __future__ import annotations

import random
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

from investment_assistant.data import calendar
from investment_assistant.execution import retrospect
from scripts.contracts.golden_cases._execution import SEED, SESSIONS, case, one_file_each, six, trade



def stub_context(table: dict):
    """The facts-layer ``context`` replaced by a table of readings per day; it uses both ``since`` and ``start`` so the
    golden file shows what the simulation passed in."""

    def context(history, since, start):
        day = history[-1]["price_date"]
        seen = table.get(day.isoformat(), {})
        return {
            "trend_break": seen.get("trend_break") if day > start else None,
            "swing_low": seen.get("swing_low_after_third" if since is not None else "swing_low"),
            "atr": seen.get("atr"),
        }

    return context


def retro_plan(rng: random.Random, number: int) -> dict:
    session = SESSIONS[rng.randint(0, 5)]
    valid_until = calendar.add_trading_days(session, rng.choice([3, 5]))
    status = rng.choice(["closed", "closed", "expired", "invalidated", "replaced", "cancelled"])
    kind = rng.choice(["planned", "planned", "planned", "adopted"])
    outcome = {}
    if status == "closed":
        outcome = {
            "realized_pnl": "12.500000", "realized_pct": "0.01", "r_text": None,
            "r_multiple": rng.choice([None, "1.50", "-1.00", "0.00", "-0.00", "2.33"]),
            "exit_reason": rng.choice(["manual", "initial_stop", "trailing_stop", "trend_broken"]),
            "stop_delay_sessions": rng.choice([None, 0, 2]), "entry_in_zone": rng.choice([None, True, False]),
        }
        if kind == "adopted":
            outcome.update(r_multiple=None, r_text="补录，不计")
    return {
        "id": number, "ticker": rng.choice(["AAPL", "MSFT"]), "status": status, "kind": kind, "session": session,
        "ended_session": SESSIONS[rng.randint(5, 20)], "end_reason": rng.choice([None, "5 个交易日未买入"]),
        "entry_low": six(rng.choice([96, 99])), "entry_high": six(rng.choice([101, 104])), "stop": six(94),
        "initial_stop": six(rng.choice([92, 95])), "target1": six(rng.choice([106, 109])), "target2": rng.choice([None, six(112)]),
        "target3": rng.choice([None, six(116)]), "valid_from": calendar.add_trading_days(session, 1), "valid_until": valid_until,
        "shares": rng.choice([None, 0, 1, 2, 10, 100]), "outcome": outcome,
        "signal_kinds": rng.choice([None, [], ["pullback_end"], ["range_breakout", "weakening", "new_kind"]]),
        "research_id": rng.choice([None, None, 3]),
    }


def retro_bars(rng: random.Random, session: date) -> list:
    bars, price = [], rng.uniform(97, 108)
    day = calendar.add_trading_days(session, rng.choice([-1, 1]))
    for _ in range(rng.randint(0, 25)):
        price = max(70, price + rng.uniform(-5, 6))
        low = price - rng.uniform(0, 4)
        bars.append({"price_date": day, "open": six(price + rng.uniform(-3, 3)), "high": six(price + rng.uniform(0, 6)),
                     "low": six(low), "close": six(max(low, price + rng.uniform(-2, 2)))})
        day = calendar.add_trading_days(day, 1)
    rng.shuffle(bars)
    return bars


def retro_table(rng: random.Random, bars: list) -> dict:
    table = {}
    for bar in bars:
        entry = {}
        if rng.random() < 0.07:
            entry["trend_break"] = "收盘跌破 50 日线"
        if rng.random() < 0.5:
            entry.update(swing_low=six(rng.uniform(95, 108)), swing_low_after_third=six(rng.uniform(100, 115)), atr=six(2.5))
        if entry:
            table[bar["price_date"].isoformat()] = entry
    return table


def retro_events(rng: random.Random, plan: dict) -> list:
    events = []
    choices = [
        ("deviation", "成交价 120 不在入场区间 99.00–101.00"), ("deviation", "买入 30 股，多于计划的 10 股"),
        ("deviation", "买入后仓位占比 31% 高于上限 25%"), ("stop_order_confirmed", ""), ("stop_hit", "最低触及"),
        ("sell_instruction", "收盘跌破 50 日线"), ("created", ""),
    ]
    for event, reason in rng.sample(choices, rng.randint(0, 3)):
        events.append({"event": event, "reason": reason, "session": SESSIONS[rng.randint(2, 15)]})
    return events


def retro_trades(rng: random.Random) -> list:
    trades = []
    for number in range(rng.choice([0, 0, 1, 2, 4])):
        at = datetime.combine(SESSIONS[rng.randint(1, 22)], datetime.min.time(), UTC) + timedelta(hours=rng.choice([3, 15]))
        trades.append(trade(number + 1, "AAPL", "buy" if number % 2 == 0 else "sell", str(six(rng.choice([10, 0.5, 33.333333]))),
                            str(six(rng.uniform(95, 110))), at, voided=rng.random() < 0.1))
    return trades


def retrospect_cases() -> dict:
    rng = random.Random(SEED + 4)
    records, record_cases, hypotheticals, tag_cases = [], [], [], []
    for number in range(1, 101):
        plan = retro_plan(rng, number)
        bars = retro_bars(rng, plan["session"])
        table = retro_table(rng, bars)
        events, trades = retro_events(rng, plan), retro_trades(rng)
        candidate = rng.choice([None, {"trigger_rules": ["trend_break", "new_filing"], "industry": "半导体"},
                                {"trigger_rules": None, "industry": None}])
        industry = rng.choice([None, "软件", "半导体"])
        args = dict(plan=plan, events=events, trades=trades, bars=bars, candidate=candidate, context=table,
                    industry=industry)
        row = case(f"rec-{number}", args, lambda: retrospect.plan_record(
            plan=plan, events=events, trades=trades, bars=bars, candidate=candidate, context=stub_context(table), industry=industry))
        record_cases.append(row)
        records.append(row["want"])
        tag_cases.append(case(f"tags-{number}", dict(plan=plan, events=events, trades=trades, bars=bars),
                              lambda: retrospect.deviation_tags(plan=plan, events=events, trades=trades, bars=bars)))
        options = rng.choice([{}, {}, {"max_sessions": 3}, {"zone_fill": True}, {"zone_fill": True, "max_sessions": 8}])
        hypotheticals.append(case(f"hyp-{number}", {"plan": plan, "bars": bars, "context": table, **options},
                                  lambda: retrospect.hypothetical(plan=plan, bars=bars, context=stub_context(table), **options)))

    windows = [
        case(f"w-{day}", {"session": day, "valid_until": day + timedelta(9)},
             lambda day=day: list(retrospect.validity_window({"session": day, "valid_until": day + timedelta(9)})))
        for day in [date(2026, 11, 2), date(2026, 11, 25), date(2026, 12, 31)]
    ]
    week_days = [date(2026, 11, 20) + timedelta(n) for n in range(48)]
    week_end = [case(str(day), {"session": day}, lambda day=day: retrospect.is_week_end(day)) for day in week_days]
    week_bounds = [case(str(day), {"session": day}, lambda day=day: list(retrospect.week_bounds(day))) for day in week_days]

    summaries = []
    for i, (start, end) in enumerate([(date(2026, 10, 5), date(2026, 10, 9)), (date(2026, 10, 12), date(2026, 10, 16)),
                                      (date(2026, 10, 19), date(2026, 10, 23)), (date(2027, 1, 4), date(2027, 1, 8))]):
        chosen = [
            {key: record[key] for key in ("plan_id", "ticker", "status", "kind", "ended_session", "end_reason", "tags", "followed",
                                          "r_multiple", "outcome", "hypothetical", "groups")}
            for record in (records if i == 0 else rng.sample(records, 30))
        ]
        signals = [{"kind": rng.choice(["pullback_end", "weakening", "oversold_base", "other"]),
                    "outcome": rng.choice(["planned", "skipped", None])} for _ in range(rng.randint(0, 12) if i != 3 else 0)]
        args = {"records": chosen, "week_start": start, "week_end": end, "equity_start": rng.choice([None, D("100000.000000")]),
                "equity_end": D("100160.500000000000"), "realized_pnl": D("-12.340000"), "signals_week": signals}
        summaries.append(case(f"week-{i}", args, lambda args=args: retrospect.weekly_summary(**args)))

    slim = [
        {"status": record["status"], "kind": record["kind"], "r_multiple": record["r_multiple"], "groups": record["groups"],
         "hypothetical": record["hypothetical"] and {"status": record["hypothetical"]["status"],
                                                     "r_multiple": record["hypothetical"]["r_multiple"]}}
        for record in records
    ]
    stats = [
        case(f"{key}-{realized}-{minimum}", {"records": slim, "key": key, "realized": realized, "min_sample": minimum},
             lambda key=key, realized=realized, minimum=minimum: retrospect.rule_stats(
                 slim, key=key, realized=realized, min_sample=minimum))
        for key in ("signal_kinds", "industry")
        for realized in (True, False)
        for minimum in (1, 10)
    ]
    return {
        "validity_window": windows, "deviation_tags": tag_cases, "hypothetical": hypotheticals, "plan_record": record_cases,
        "is_week_end": week_end, "week_bounds": week_bounds, "weekly_summary": summaries, "rule_stats": stats,
    }


SOURCES = {
    "validity_window": "investment_assistant.execution.retrospect.validity_window",
    "deviation_tags": "investment_assistant.execution.retrospect.deviation_tags",
    "hypothetical": "investment_assistant.execution.retrospect.hypothetical",
    "plan_record": "investment_assistant.execution.retrospect.plan_record",
    "is_week_end": "investment_assistant.execution.retrospect.is_week_end",
    "week_bounds": "investment_assistant.execution.retrospect.week_bounds",
    "weekly_summary": "investment_assistant.execution.retrospect.weekly_summary",
    "rule_stats": "investment_assistant.execution.retrospect.rule_stats",
}


def cases() -> list[dict]:
    return one_file_each(SOURCES, retrospect_cases())
