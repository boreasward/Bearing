"""Golden cases of the execution-side pure functions of Go's internal/domain/account: hand-written edge cases plus
generated ones from a fixed seed. The account data is made up."""

from __future__ import annotations

import random
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

from investment_assistant.execution import account, positions
from scripts.contracts.golden_cases._execution import SEED, START, case, money, one_file_each, random_book, split_args, trade



def build_want(trades, splits) -> dict:
    return positions.build(trades, splits=splits)


def account_cases() -> dict:
    rng = random.Random(SEED + 2)

    books = [
        ("fifo", [trade("b1", "NVDA", "buy", "10", "100", START), trade("b2", "NVDA", "buy", "10", "110", START + timedelta(1)),
                  trade("s1", "NVDA", "sell", "15", "120", START + timedelta(2))], []),
        ("fees", [trade("b1", "NVDA", "buy", "10.000000", "100.000000", START, fee="5.000000"),
                  trade("s1", "NVDA", "sell", "4.000000", "120.000000", START + timedelta(1), fee="2.000000")], []),
        ("same-time-sorted-by-id-text", [trade("9", "NVDA", "sell", "1", "11", START), trade("10", "NVDA", "buy", "1", "10", START)], []),
        ("split-on-session-day", [trade("b1", "NVDA", "buy", "10", "100", START),
                                  trade("b2", "NVDA", "buy", "1", "30", datetime(2026, 10, 5, 15, tzinfo=UTC))],
         [(date(2026, 10, 5), D("4"))]),
        ("late-utc-is-previous-new-york-day", [trade("b1", "NVDA", "buy", "10", "100", datetime(2026, 10, 5, 2, tzinfo=UTC))],
         [(date(2026, 10, 5), D("4"))]),
        ("oversell", [trade("b1", "NVDA", "buy", "1", "100", START), trade("s1", "NVDA", "sell", "2", "100", START + timedelta(1))], []),
        ("empty", [], []),
        ("all-voided", [trade("b1", "NVDA", "buy", "1", "100", START, voided=True)], []),
        ("thirds", [trade("b1", "NVDA", "buy", "3", "10", START, fee="1"), trade("s1", "NVDA", "sell", "1", "12", START + timedelta(1), fee="1"),
                    trade("s2", "NVDA", "sell", "2", "13", START + timedelta(2), fee="0.000001")], [(date(2026, 10, 30), D("3"))]),
    ]
    for i in range(40):
        trades, splits = random_book(rng, ["NVDA"])
        books.append((f"random-{i}", trades, splits.get("NVDA", [])))
    build = [
        case(name, dict(trades=trades, splits=split_args(splits)), lambda trades=trades, splits=splits: build_want(trades, splits))
        for name, trades, splits in books
    ]

    def flow(fid, kind, amount, at, voided=False):
        return {"id": fid, "kind": kind, "amount": D(amount), "note": "", "effective_at": at,
                "voided_at": START + timedelta(days=40) if voided else None}

    ledgers = [
        ("nothing", [], [], {}, {}),
        ("hand", [flow(1, "opening", "10000", START), flow(2, "deposit", "2000", START + timedelta(4))],
         [trade(3, "AAPL", "buy", "100", "50", START + timedelta(9), fee="1"),
          trade(4, "AAPL", "sell", "40", "60", START + timedelta(14), fee="1")], {"AAPL": D(55)}, {}),
        ("no-opening-no-close", [flow(1, "deposit", "500.000000", START)], [trade(2, "AAPL", "buy", "1", "50", START)], {}, {}),
        ("negative-cash", [flow(1, "opening", "100.000000", START)], [trade(2, "AAPL", "buy", "200", "1", START + timedelta(1))],
         {"AAPL": D("1.000000")}, {}),
        ("two-openings", [flow(1, "opening", "100", START + timedelta(5)), flow(2, "opening", "200", START + timedelta(5)),
                          flow(3, "opening", "999", START)], [], {}, {}),
        ("before-opening", [flow(1, "opening", "10000.000000", START + timedelta(9)), flow(2, "withdrawal", "10", START),
                            flow(3, "adjustment", "-12.500000", START + timedelta(10)), flow(4, "withdrawal", "0.000001", START + timedelta(11)),
                            flow(5, "deposit", "7", START + timedelta(11), voided=True)],
         [trade(6, "AAPL", "buy", "100", "50", START + timedelta(4))], {"AAPL": D("55.000000")}, {}),
    ]
    for i in range(30):
        tickers = rng.sample(["AAPL", "MSFT", "NVDA", "AMD"], rng.randint(1, 4))
        trades, splits = random_book(rng, tickers)
        flows = [flow(1, "opening", str(money(rng, 1000, 500000, 6)), START + timedelta(rng.randint(0, 6)))] if rng.random() < 0.8 else []
        flows += [flow(2 + n, rng.choice(["deposit", "withdrawal", "adjustment"]), str(money(rng, -50, 9000, 6)),
                       START + timedelta(rng.randint(0, 30)), voided=rng.random() < 0.2) for n in range(rng.randint(0, 4))]
        closes = {ticker: money(rng, 2, 700, 6) for ticker in tickers if rng.random() < 0.85}
        ledgers.append((f"random-{i}", flows, trades, closes, splits))
    ledger = [
        case(name, dict(cash_flows=flows, trades=trades, closes=closes,
                    splits={ticker: split_args(value) for ticker, value in splits.items()}),
             lambda flows=flows, trades=trades, closes=closes, splits=splits: account.ledger(
                 cash_flows=flows, trades=trades, closes=closes, splits=splits))
        for name, flows, trades, closes, splits in ledgers
    ]

    latest = {"id": 7, "as_of": date(2026, 10, 30), "equity": D("12345.670000")}
    snapshots = [
        ("ledger", {"opening": {"id": 1}, "equity": D("12698")}, latest),
        ("reconciliation", {"opening": None, "equity": None}, latest),
        ("nothing", {"opening": None, "equity": None}, None),
    ]
    sizing = [
        case(name, {"has_opening": book["opening"] is not None, "equity": book["equity"], "latest": row, "as_of": date(2026, 11, 5)},
             lambda book=book, row=row: account.sizing_snapshot(ledger=book, latest_equity=row, as_of=date(2026, 11, 5)))
        for name, book, row in snapshots
    ]
    reconcile = [
        case(name, {"reported": reported, "computed": computed},
             lambda reported=reported, computed=computed: account.reconcile(reported=reported, computed=computed))
        for name, reported, computed in [("difference", D("10000"), D("9398.000000")), ("no-ledger", D("1.50"), None),
                                         ("equal", D("5.000000"), D("5"))]
    ]
    return {"build": build, "ledger": ledger, "sizing_snapshot": sizing, "reconcile": reconcile}


SOURCES = {
    "build": "investment_assistant.execution.positions.build",
    "ledger": "investment_assistant.execution.account.ledger",
    "sizing_snapshot": "investment_assistant.execution.account.sizing_snapshot",
    "reconcile": "investment_assistant.execution.account.reconcile",
}


def cases() -> list[dict]:
    return one_file_each(SOURCES, account_cases())
