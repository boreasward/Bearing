"""Golden cases of the execution-side pure functions of Go's internal/domain/plan: hand-written edge cases plus
generated ones from a fixed seed. The account data is made up."""

from __future__ import annotations

import random
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

from investment_assistant.config import WorkbenchConfig
from investment_assistant.data import calendar
from investment_assistant.execution import plan_levels, plan_line, positions
from scripts.contracts.golden_cases._execution import SEED, SESSIONS, case, money, one_file_each, random_book, six



def plan_row(rng: random.Random, **over) -> dict:
    """The columns of v3_plans the pure functions read, around a price of 100."""
    row = {
        "kind": rng.choice(["planned", "planned", "adopted"]),
        "entry_low": six(rng.choice([96, 98.5])),
        "entry_high": six(rng.choice([102, 104.25])),
        "stop": six(rng.choice([92, 95.123456, 100])),
        "initial_stop": six(rng.choice([92, 95.123456])),
        "target1": six(rng.choice([108, 110.5])),
        "target2": rng.choice([None, six(115), six(112.345678)]),
        "target3": rng.choice([None, six(121)]),
        "atr": six(rng.choice([2, 3.333333])),
        "confirmed_stop_order": rng.choice([None, six(92), six(130)]),
        "shares": rng.choice([None, 1, 2, 3, 10, 100]),
        "stage": rng.choice([0, 0, 1, 2, 3]),
        "tranche_shares": rng.choice([None, None, 0, 1, 3, 33]),
        "sell_instruction": rng.choice([None, None, "target", "trend_broken", "thesis_broken", "max_hold"]),
        "sell_quantity": rng.choice([None, six(1), six(3), six(40)]),
        "start_session": SESSIONS[rng.randint(0, 3)],
        "stop_hit_session": rng.choice([None, None, None, SESSIONS[6]]),
        "stop_quantity_stale": rng.choice([False, True]),
        "valid_from": SESSIONS[2],
        "valid_until": SESSIONS[6],
    }
    row.update(over)
    return row


def random_bar(rng: random.Random) -> dict:
    low = rng.uniform(85, 118)
    close = low + rng.uniform(0, 6)
    return {"open": six(low + rng.uniform(0, 3)), "high": six(close + rng.uniform(0, 9)), "low": six(low), "close": six(close)}


def plan_cases() -> dict:
    rng = random.Random(SEED + 3)

    rule_levels = [
        case(f"r-{i}", {"ref_price": ref, "atr": atr}, lambda ref=ref, atr=atr: plan_levels.rule_levels(ref, atr))
        for i, (ref, atr) in enumerate(
            [(D("100"), D("2")), (D("37.125000"), D("1.115000")), *[(money(rng, 3, 900, 6), money(rng, 0.01, 20, 6)) for _ in range(8)]]
        )
    ]

    validity = [
        case(f"v-{day}-{sessions}", {"signal_date": day, "sessions": sessions},
             lambda day=day, sessions=sessions: list(plan_levels.validity(day, sessions)))
        for day in [date(2026, 11, 2), date(2026, 11, 25), date(2026, 12, 23), date(2026, 12, 31), date(2027, 3, 25)]
        for sessions in (1, 3, 5, 20)
    ]

    signal, start, end = date(2026, 11, 2), date(2026, 11, 3), date(2026, 11, 9)
    rows = [("none", None), ("unknown", {"status": "unknown", "earnings_date": date(2026, 11, 4)}),
            ("no-date", {"status": "known", "earnings_date": None})]
    rows += [(str(day), {"status": "known", "earnings_date": day}) for day in
             [date(2026, 10, 30), signal, start, date(2026, 11, 9), date(2026, 11, 10), date(2026, 11, 16), date(2026, 11, 17)]]
    earnings_flags = [
        case(name, {"row": row, "signal_date": signal, "valid_from": start, "valid_until": end},
             lambda row=row: dict(zip(("invalid", "warnings"), plan_levels.earnings_flags(
                 row, signal_date=signal, valid_from=start, valid_until=end))))
        for name, row in rows
    ]

    sizes = []
    for i in range(40):
        params = WorkbenchConfig(rng.choice([0.01, 0.005, 0.02]), rng.choice([0.25, 0.1, 1.0]), rng.choice([0.8, 0.5]))
        snapshot = None if i % 9 == 0 else {"id": rng.choice([None, 4]), "as_of": date(2026, 11, 2),
                                            "equity": six(rng.choice([0, 5000, 100000, 1234567.891011]))}
        ref = money(rng, 5, 400, 2)
        args = {"snapshot": snapshot, "ref_price": ref, "stop": ref - money(rng, 0.01, 30, 2), "entry_high": ref + money(rng, 0, 5, 2),
                "ticker_value": rng.choice([D(0), six(rng.uniform(0, 30000))]), "total_value": six(rng.uniform(0, 90000)),
                "cash": rng.choice([None, six(rng.uniform(-100, 40000))])}
        sizes.append(case(f"s-{i}", {**args, "params": {"risk_pct": params.risk_pct, "single_cap": params.single_cap,
                                                         "total_cap": params.total_cap}},
                          lambda args=args, params=params: dict(zip(("sizing", "invalid"), plan_levels.size(**args, params=params)))))

    pending = []
    for i in range(40):
        row = plan_row(rng, stop=rng.choice([None, six(95), six(110)]))
        bar = rng.choice([None, random_bar(rng)])
        session = SESSIONS[rng.randint(2, 8)]
        earnings = rng.choice([None, {"status": "known", "earnings_date": SESSIONS[rng.randint(0, 12)]}])
        pending.append(case(f"p-{i}", {"plan": row, "bar": bar, "earnings": earnings, "session": session},
                            lambda row=row, bar=bar, earnings=earnings, session=session: plan_line.pending_check(
                                plan=row, bar=bar, earnings=earnings, session=session)))

    holding = []

    def hold(name, **args):
        def call():
            out = plan_line.holding_check(**args)
            if out["sell_quantity"] is not None and not isinstance(out["sell_quantity"], D):
                out["sell_quantity"] = int(out["sell_quantity"])
            return out

        holding.append(case(name, args, call))

    for i in range(400):
        row = plan_row(rng)
        quantity = rng.choice([1, 2, 3, 7, 30, 100])
        args = {
            "plan": row,
            "bar": None if i % 29 == 0 else random_bar(rng),
            "session": row["start_session"] if i % 7 == 0 else SESSIONS[rng.randint(4, 9)],
            "avg_cost": six(rng.choice([99, 101.5, 107])),
            "quantity": quantity,
            "trend_break": rng.choice([None, None, None, "收盘跌破 50 日线"]),
            "swing_low": rng.choice([None, six(104), six(110.5)]),
            "atr": rng.choice([None, six(2)]),
            "sold_since": rng.choice([0, 0, 1, 5, -3]),
        }
        base = rng.choice(["held", "held", "unknown", "number"])
        if base == "unknown":
            args["base_quantity"] = None
        elif base == "number":
            args["base_quantity"] = rng.choice([2, 9, 100])
        hold(f"h-{i}", **args)

    actions = []
    for i in range(200):
        row = plan_row(rng, stage=rng.choice([1, 2, 3]))
        if row["sell_instruction"] == "max_hold":
            row["sell_instruction"] = None
        if row["sell_instruction"] == "target" and row["sell_quantity"] is None:
            row["sell_quantity"] = six(2)
        if i % 3 == 0:
            row["sell_instruction"], row["stop_hit_session"] = None, None
        position = rng.choice([None, {"quantity": six(0)}, {"quantity": six(12)}, {"quantity": six(0.5)}])
        unchecked = rng.random() < 0.15
        actions.append(case(f"a-{i}", {"plan": row, "position": position, "unchecked": unchecked},
                            lambda row=row, position=position, unchecked=unchecked: plan_line.next_action(
                                plan=row, position=position, unchecked=unchecked)))

    outcomes = []
    for i in range(80):
        row = plan_row(rng, initial_stop=rng.choice([None, six(92), six(100)]), entry_low=rng.choice([None, six(96)]))
        if i % 11 == 0:
            trades, closed = [], []
        else:
            trades, splits = random_book(rng, ["NVDA"])
            closed = positions.build(trades, splits=splits.get("NVDA"))["closed"]
            lots = rng.choice([1, 2])
            if i % 2:  # 价格贴着 100，让入场区间两种结果都出现
                trades = [{**t, "price": six(rng.choice([97, 105]))} for t in trades][:lots * 3]
        since = rng.choice([None, 0, 3])
        outcomes.append(case(f"o-{i}", dict(plan=row, closed_lots=closed, trades=trades, sessions_since_stop_hit=since),
                             lambda row=row, closed=closed, trades=trades, since=since: plan_line.close_outcome(
                                 plan=row, closed_lots=closed, trades=trades, sessions_since_stop_hit=since)))
    tiny = [{"quantity": D(100), "entry_cost_per_share": D(100), "realized_pnl": D("-0.400000")}]
    row = plan_row(rng, kind="planned", initial_stop=six(95), stop_hit_session=None, sell_instruction=None)
    outcomes.append(case("negative-zero-r", dict(plan=row, closed_lots=tiny, trades=[], sessions_since_stop_hit=None),
                         lambda: plan_line.close_outcome(plan=row, closed_lots=tiny, trades=[], sessions_since_stop_hit=None)))

    flat = [{"quantity": D(100), "entry_cost_per_share": D(90), "realized_pnl": D("0.000000")}]
    above = plan_row(rng, kind="planned", initial_stop=six(95), stop_hit_session=None, sell_instruction=None)
    outcomes.append(case("zero-over-negative-risk", dict(plan=above, closed_lots=flat, trades=[], sessions_since_stop_hit=None),
                         lambda: plan_line.close_outcome(plan=above, closed_lots=flat, trades=[], sessions_since_stop_hit=None)))

    splits_ = []
    for i in range(20):
        row = plan_row(rng)
        factor = rng.choice([D("2.000000"), D("3.000000"), D("0.100000"), D("1.500000")])
        splits_.append(case(f"x-{i}", {"plan": row, "factor": factor},
                            lambda row=row, factor=factor: dict(zip(("before", "after"), plan_line.split_adjust(row, factor)))))

    sold = []
    for i in range(30):
        row = plan_row(rng, entry_low=rng.choice([None, six(96)]))
        price, quantity = rng.choice([D("97"), D("120.5"), six(96)]), rng.choice([D(1), D("50.000000"), six(500)])
        sold.append(case(f"d-{i}", {"plan": row, "price": price, "quantity": quantity},
                         lambda row=row, price=price, quantity=quantity: plan_line.deviations(plan=row, price=price, quantity=quantity)))

    held = [
        case(f"hs-{i}", {"start_session": a, "session": b}, lambda a=a, b=b: plan_line.held_sessions(a, b))
        for i, (a, b) in enumerate((date(2026, 11, 2) + timedelta(rng.randint(-5, 40)), date(2026, 11, 20) + timedelta(rng.randint(-5, 60)))
                                   for _ in range(20))
    ]

    holidays = [case(str(year), {"year": year}, lambda year=year: sorted(calendar.nyse_holidays(year)))
                for year in [*range(1996, 2036), 2001, 2012][:40]]
    shifts = [
        case(f"add-{i}", {"day": day, "n": n}, lambda day=day, n=n: calendar.add_trading_days(day, n))
        for i, (day, n) in enumerate((date(2018, 11, 20) + timedelta(rng.randint(0, 3000)), rng.randint(-30, 30)) for _ in range(80))
    ]
    nows = [datetime(2026, 11, 5, 3, 30, tzinfo=UTC), datetime(2026, 11, 7, 12, tzinfo=UTC), datetime(2026, 11, 9, 4, 59, tzinfo=UTC),
            datetime(2026, 11, 9, 5, 0, tzinfo=UTC), datetime(2026, 3, 9, 3, 59, tzinfo=UTC), datetime(2027, 1, 2, 0, tzinfo=UTC)]
    completed = [case(f"now-{i}", {"now": now}, lambda now=now: calendar.last_completed_trading_day(now))
                 for i, now in enumerate(nows)]

    return {
        "rule_levels": rule_levels, "validity": validity, "earnings_flags": earnings_flags, "size": sizes,
        "pending_check": pending, "holding_check": holding, "next_action": actions, "close_outcome": outcomes,
        "split_adjust": splits_, "deviations": sold, "held_sessions": held, "nyse_holidays": holidays,
        "add_trading_days": shifts, "last_completed_trading_day": completed,
    }


SOURCES = {
    "rule_levels": "investment_assistant.execution.plan_levels.rule_levels",
    "validity": "investment_assistant.execution.plan_levels.validity",
    "earnings_flags": "investment_assistant.execution.plan_levels.earnings_flags",
    "size": "investment_assistant.execution.plan_levels.size",
    "pending_check": "investment_assistant.execution.plan_line.pending_check",
    "holding_check": "investment_assistant.execution.plan_line.holding_check",
    "next_action": "investment_assistant.execution.plan_line.next_action",
    "close_outcome": "investment_assistant.execution.plan_line.close_outcome",
    "split_adjust": "investment_assistant.execution.plan_line.split_adjust",
    "deviations": "investment_assistant.execution.plan_line.deviations",
    "held_sessions": "investment_assistant.execution.plan_line.held_sessions",
    "nyse_holidays": "investment_assistant.data.calendar.nyse_holidays",
    "add_trading_days": "investment_assistant.data.calendar.add_trading_days",
    "last_completed_trading_day": "investment_assistant.data.calendar.last_completed_trading_day",
}


def cases() -> list[dict]:
    return one_file_each(SOURCES, plan_cases())
