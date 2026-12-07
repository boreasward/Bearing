"""Golden cases of the execution-side pure functions (Go: backend/internal/domain/{basis,targets,account}).

Hand-written edge cases plus generated ones from a fixed seed; every ``want`` is what the Python function returns."""

from __future__ import annotations

import json
import random
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

from investment_assistant.config import WorkbenchConfig
from investment_assistant.core import texts
from investment_assistant.data import calendar
from investment_assistant.execution import account, basis, plan_levels, plan_line, positions, retrospect, targets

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


# --- plan ----------------------------------------------------------------------------------------

SESSIONS = calendar.trading_days_between(date(2026, 10, 1), date(2026, 12, 31))
D6 = D("0.000001")


def six(value) -> D:
    """A NUMERIC(18,6) column as the database returns it."""
    return D(str(value)).quantize(D6)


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
        outcomes.append(case(f"o-{i}", {"plan": row, "closed_lots": closed, "trades": trades, "sessions_since_stop_hit": since},
                             lambda row=row, closed=closed, trades=trades, since=since: plan_line.close_outcome(
                                 plan=row, closed_lots=closed, trades=trades, sessions_since_stop_hit=since)))
    tiny = [{"quantity": D(100), "entry_cost_per_share": D(100), "realized_pnl": D("-0.400000")}]
    row = plan_row(rng, kind="planned", initial_stop=six(95), stop_hit_session=None, sell_instruction=None)
    outcomes.append(case("negative-zero-r", {"plan": row, "closed_lots": tiny, "trades": [], "sessions_since_stop_hit": None},
                         lambda: plan_line.close_outcome(plan=row, closed_lots=tiny, trades=[], sessions_since_stop_hit=None)))

    flat = [{"quantity": D(100), "entry_cost_per_share": D(90), "realized_pnl": D("0.000000")}]
    above = plan_row(rng, kind="planned", initial_stop=six(95), stop_hit_session=None, sell_instruction=None)
    outcomes.append(case("zero-over-negative-risk", {"plan": above, "closed_lots": flat, "trades": [], "sessions_since_stop_hit": None},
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


# --- retrospect ----------------------------------------------------------------------------------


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
        args = {"plan": plan, "events": events, "trades": trades, "bars": bars, "candidate": candidate, "context": table,
                "industry": industry}
        row = case(f"rec-{number}", args, lambda: retrospect.plan_record(
            plan=plan, events=events, trades=trades, bars=bars, candidate=candidate, context=stub_context(table), industry=industry))
        record_cases.append(row)
        records.append(row["want"])
        tag_cases.append(case(f"tags-{number}", {"plan": plan, "events": events, "trades": trades, "bars": bars},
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


def build() -> dict:
    return {
        "basis": basis_cases(), "targets": targets_cases(), "account": account_cases(), "plan": plan_cases(),
        "retrospect": retrospect_cases(),
    }
