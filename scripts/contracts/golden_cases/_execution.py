"""What the cases of the execution packages (account, basis, plan, retrospect, targets) share."""

from __future__ import annotations

import random
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

from investment_assistant.data import calendar
from investment_assistant.execution import positions


SEED = 20261207


def case(name: str, args: dict, call) -> dict:
    try:
        return {"name": name, "args": args, "want": call()}
    except (ValueError, ArithmeticError) as exc:  # PositionError is a ValueError
        return {"name": name, "args": args, "error": str(exc)}


def money(rng: random.Random, low: float, high: float, places: int) -> D:
    return D(f"{rng.uniform(low, high):.{places}f}")


def split_args(splits) -> list:
    return [{"day": day, "factor": factor} for day, factor in splits]

START = datetime(2026, 10, 1, 15, tzinfo=UTC)


def trade(tid, ticker, side, qty, price, at, fee="0", voided=False) -> dict:
    return {"id": str(tid), "ticker": ticker, "side": side, "quantity": D(qty), "price": D(price), "fee": D(fee), "executed_at": at,
            "voided_at": START + timedelta(days=40) if voided else None}


def random_book(rng: random.Random, tickers: list[str]) -> tuple[list[dict], dict]:
    """Trades whose sells never exceed what is held, with splits in between."""
    trades: list[dict] = []
    splits: dict = {}
    next_id = 1
    for ticker in tickers:
        ticker_splits = []
        if rng.random() < 0.5:
            ticker_splits.append((date(2026, 10, 1) + timedelta(days=rng.randint(2, 20)),
                                  rng.choice([D("2.000000"), D("3.000000"), D("0.500000"), D("1.500000")])))
            splits[ticker] = ticker_splits
        at = START
        for _ in range(rng.randint(1, 7)):
            at += timedelta(days=rng.randint(0, 5), hours=rng.randint(0, 9), minutes=rng.randint(1, 59))
            side = rng.choice(["buy", "buy", "sell"])
            held = positions.build([t for t in trades if t["ticker"] == ticker], splits=[
                s for s in ticker_splits if s[0] <= at.astimezone(positions.NY).date()])["position"]
            if side == "sell" and held is None:
                side = "buy"
            if side == "buy":
                quantity = money(rng, 1, 300, rng.choice([0, 0, 6]))
            else:
                quantity = held["quantity"] if rng.random() < 0.3 else (held["quantity"] / 3).quantize(D("0.000001"))
                if quantity <= 0:
                    continue
            trades.append(trade(next_id, ticker, side, str(quantity), str(money(rng, 2, 600, rng.choice([2, 6]))), at,
                                fee=str(rng.choice([D("0"), D("0.000000"), money(rng, 0.01, 20, 6)])),
                                voided=side == "buy" and rng.random() < 0.05))
            next_id += 1
        try:
            positions.build([t for t in trades if t["ticker"] == ticker], splits=ticker_splits)
        except positions.PositionError:  # a voided buy left a later sell without shares
            trades = [{**t, "voided_at": None} if t["ticker"] == ticker else t for t in trades]
    rng.shuffle(trades)
    return trades, splits

SESSIONS = calendar.trading_days_between(date(2026, 10, 1), date(2026, 12, 31))

D6 = D("0.000001")


def six(value) -> D:
    """A NUMERIC(18,6) column as the database returns it."""
    return D(str(value)).quantize(D6)


def one_file_each(sources: dict[str, str], built: dict[str, list]) -> list[dict]:
    """``{function: [case]}`` as golden files: one per case, named ``<function>.<case>``, declaring that the account
    data in it is made up."""
    out = []
    for function, found in built.items():
        for item in found:
            row = {"source": sources[function], "case": f"{function}.{item['name']}", "fictional_account": True,
                   "input": item["args"]}
            if "error" in item:
                row["error"] = item["error"]
            else:
                row["output"] = item["want"]
            out.append(row)
    return out
