"""Golden cases of the execution-side pure functions (Go: backend/internal/domain/{basis,targets,account}).

Hand-written edge cases plus generated ones from a fixed seed; every ``want`` is what the Python function returns."""

from __future__ import annotations

import json
import random
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

from investment_assistant.core import texts
from investment_assistant.execution import account, basis, positions, targets

SEED = 20261207


def case(name: str, args: dict, call) -> dict:
    try:
        return {"name": name, "args": args, "want": call()}
    except (ValueError, ArithmeticError) as exc:  # PositionError is a ValueError
        return {"name": name, "args": args, "error": str(exc)}


def money(rng: random.Random, low: float, high: float, places: int) -> D:
    return D(f"{rng.uniform(low, high):.{places}f}")


# --- basis ---------------------------------------------------------------------------------------

SPLIT_SETS = {
    "none": [],
    "forward": [(date(2026, 11, 3), D(2))],
    "two": [(date(2026, 11, 3), D("2.000000")), (date(2026, 11, 5), D("3.000000"))],
    "reverse": [(date(2026, 11, 3), D("0.100000"))],
    "thirds": [(date(2026, 11, 4), D("0.333333")), (date(2026, 11, 3), D("1.500000"))],
}
DAYS = [date(2026, 11, day) for day in (2, 3, 4, 5, 6)]


def split_args(splits) -> list:
    return [{"day": day, "factor": factor} for day, factor in splits]


def basis_cases() -> dict:
    rng = random.Random(SEED)
    factor_after = [
        case(f"{name}-{day}", {"splits": split_args(splits), "day": day},
             lambda splits=splits, day=day: basis.factor_after(splits, day))
        for name, splits in SPLIT_SETS.items()
        for day in DAYS
    ]

    price_as_of = []
    for name, splits in SPLIT_SETS.items():
        for index, price in enumerate([D("50"), D("98.000000"), D("0.000001"), D("123456.789012")]):
            price_as_of.append(case(f"{name}-decimal-{index}", {"splits": split_args(splits), "day": DAYS[0], "decimal": price},
                                    lambda price=price, splits=splits: basis.price_as_of(price, splits, DAYS[0])))
        for index, price in enumerate([36.67, 53.5, 0.1, 1234.567891, round(rng.uniform(1, 900), 6)]):
            price_as_of.append(case(f"{name}-float-{index}", {"splits": split_args(splits), "day": DAYS[0], "float": price},
                                    lambda price=price, splits=splits: basis.price_as_of(price, splits, DAYS[0])))

    bars_as_of = []
    for name, splits in SPLIT_SETS.items():
        floats = [
            {"price_date": DAYS[i], "open": o, "high": round(o + 0.37, 6), "low": round(o - 0.41, 6), "close": round(o + 0.11, 6),
             "adj_close": round(o + 0.05, 6), "volume": rng.randint(0, 5_000_000), "split_factor": 1.0}
            for i, o in enumerate(round(rng.uniform(5, 400), 6) for _ in range(3))
        ]
        floats.append({**floats[0], "price_date": DAYS[3], "volume": 5})  # 5 / 2 rounds half to even
        bars_as_of.append(case(f"{name}-float", {"splits": split_args(splits), "day": DAYS[0], "float_bars": floats},
                               lambda floats=floats, splits=splits: basis.bars_as_of(floats, splits, DAYS[0])))
        decimals = [{"price_date": DAYS[0], "open": D("54"), "high": D("54.500000"), "low": D("52.5"), "close": D("54.000000"),
                     "volume": 100},
                    {"price_date": DAYS[1], "open": None, "high": None, "low": None, "close": D("0.000003"), "volume": None}]
        bars_as_of.append(case(f"{name}-decimal", {"splits": split_args(splits), "day": DAYS[0], "decimal_bars": decimals},
                               lambda decimals=decimals, splits=splits: basis.bars_as_of(decimals, splits, DAYS[0])))

    plain = ["0", "0.00", "1", "-1", "2.000000", "98.000000", "0.000001", "0.0000001", "1E+3", "1.5E+3", "-1.23E-9",
             "123456789012345678901234567890", "0.1", "3", "7", "0.333333", "1000.500000", "-2736.000000000000",
             "50.01", "55", "100.005", "100.015", "-100.005", "40.5", "123.4567", "-0.001", "0.004999", "120.000000",
             "0.500000", "9999999999999999999999999999"]
    pairs = [(a, b) for a in ("0", "1", "55", "50.01", "-7", "0.000001", "123456.789012", "1E+3") for b in
             ("1", "3", "7.000000", "0.333333", "-0.1", "1024", "99999999999999999999.999999")]
    pairs += [(str(money(rng, -100000, 100000, 6)), str(money(rng, 0.000001, 5000, rng.randint(0, 6)))) for _ in range(40)]
    pairs += [("9999999999999999999999999999", "1.000000"), ("1234567890123456789.123456", "9876543210987654321.654321")]
    # 第 29 位恰好是一半：上下文按 HALF_EVEN 舍入
    pairs += [("1000000000000000000000000001.5", "1")]
    ops = {"add": lambda a, b: a + b, "sub": lambda a, b: a - b, "mul": lambda a, b: a * b, "div": lambda a, b: a / b}
    arithmetic = [case(f"str-{i}", {"op": "str", "a": text}, lambda text=text: str(D(text))) for i, text in enumerate(plain)]
    arithmetic += [
        case(f"{op}-{i}", {"op": op, "a": a, "b": b}, lambda a=a, b=b, f=f: str(f(D(a), D(b))))
        for i, (a, b) in enumerate(pairs)
        for op, f in ops.items()
        # 负零（0 × 负数）Go 的 decimal 表示不了；业务运算里与零相乘的另一个数恒为正，不会出现
        if not (f(D(a), D(b)).is_zero() and f(D(a), D(b)).is_signed())
    ]

    literals = ["0", "100", "-5", "100.5", "5.0", "1e2", "1E-7", "0.1", "0.0001", "0.00001", "123456789012345678.9",
                "1e16", "1e15", "12345678901234567890", "2.675", "-3.14e-3", "100.50"]
    from_json_number = [
        case(f"n-{i}", {"literal": text}, lambda text=text: str(D(str(json.loads(text))))) for i, text in enumerate(literals)
    ]

    text_cases = [
        case(f"t-{i}", {"value": value},
             lambda value=value: {"money": texts.money_value(D(value)), "price": texts.price_value(D(value)),
                                  "price_text": texts.price_text(D(value)), "quantity": texts.quantity_value(D(value))})
        for i, value in enumerate(v for v in plain if len(v) < 24)  # quantize 超过 28 位会抛错，业务值远小于此
    ]
    return {
        "factor_after": factor_after, "price_as_of": price_as_of, "bars_as_of": bars_as_of, "arithmetic": arithmetic,
        "from_json_number": from_json_number, "texts": text_cases,
    }


# --- targets -------------------------------------------------------------------------------------

LEVEL_TEXT = {"swing_high": "波段高点", "gap_top": "缺口上沿", "ma20": "20 日线"}


def random_levels(rng: random.Random, close: D) -> list:
    return [
        {"price": money(rng, float(close) * 0.9, float(close) * 1.3, rng.choice([2, 4, 6])),
         "kind": rng.choice(["swing_high", "gap_top", "ma20", "ma200"])}
        for _ in range(rng.randint(0, 6))
    ]


def targets_cases() -> dict:
    rng = random.Random(SEED + 1)
    tranche = [case(f"q-{n}", {"quantity": n}, lambda n=n: targets.tranche_shares(n))
               for n in (-1, 0, 1, 2, 3, 4, 5, 9, 10, 100, 101)]

    signal_args = [
        ("near-resistance", "100", "2", "96", [("103", "swing_high"), ("112", "gap_top"), ("99", "ma20")]),
        ("no-levels", "100", "2", "96", []),
        ("widened-stop", "100", "2", "98.80", []),
        ("far-stop", "100", "2", "93", []),
        ("half-atr-apart", "100", "2", "96", [("105", "swing_high"), ("105.50", "gap_top"), ("110", "swing_high")]),
        ("equal-prices", "100", "2", "96", [("110", "gap_top"), ("110", "swing_high"), ("111.005", "unknown_kind")]),
        ("zero-atr-and-stop-at-close", "100", "0", "100", []),
        ("float-like", "187.34", "4.123456", "178.999999", [("199.994999", "ma20")]),
    ]
    signal = [(name, D(c), D(a), D(s), [{"price": D(p), "kind": k} for p, k in levels])
              for name, c, a, s, levels in signal_args]
    for i in range(40):
        close = money(rng, 3, 800, rng.choice([2, 6]))
        atr = money(rng, 0.01, float(close) * 0.08 + 0.02, 6)
        signal.append((f"random-{i}", close, atr, money(rng, float(close) * 0.8, float(close), 4), random_levels(rng, close)))
    signal_levels = [
        case(name, {"close": close, "atr": atr, "signal_stop": stop, "levels": levels, "level_text": LEVEL_TEXT},
             lambda close=close, atr=atr, stop=stop, levels=levels: targets.signal_levels(
                 close=close, atr=atr, signal_stop=stop, levels=levels, level_text=LEVEL_TEXT))
        for name, close, atr, stop, levels in signal
    ]

    adopted = [
        ("cost-at-close", D("100"), D("100"), D("96"), D("2"), [{"price": D("103"), "kind": "swing_high"}]),
        ("cost-below-stop", D("100"), D("100"), D("101"), D("2"), []),
        ("cost-below-close", D("80"), D("100"), D("96"), D("2"), [{"price": D("108"), "kind": "swing_high"}]),
        ("cost-above-close", D("130.000000"), D("100.000000"), D("96.000000"), D("2.000000"), []),
    ]
    for i in range(30):
        close = money(rng, 3, 800, 6)
        adopted.append((f"random-{i}", money(rng, float(close) * 0.7, float(close) * 1.3, 6), close,
                        money(rng, float(close) * 0.85, float(close) * 1.05, 2), money(rng, 0.01, float(close) * 0.08 + 0.02, 6),
                        random_levels(rng, close)))
    adopted_targets = [
        case(name, {"cost": cost, "close": close, "stop": stop, "atr": atr, "levels": levels, "level_text": LEVEL_TEXT},
             lambda cost=cost, close=close, stop=stop, atr=atr, levels=levels: targets.adopted_targets(
                 cost=cost, close=close, stop=stop, atr=atr, levels=levels, level_text=LEVEL_TEXT))
        for name, cost, close, stop, atr, levels in adopted
    ]
    return {"tranche_shares": tranche, "signal_levels": signal_levels, "adopted_targets": adopted_targets}


# --- account -------------------------------------------------------------------------------------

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
        case(name, {"trades": trades, "splits": split_args(splits)}, lambda trades=trades, splits=splits: build_want(trades, splits))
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
        case(name, {"cash_flows": flows, "trades": trades, "closes": closes,
                    "splits": {ticker: split_args(value) for ticker, value in splits.items()}},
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


def build() -> dict:
    return {"basis": basis_cases(), "targets": targets_cases(), "account": account_cases()}
