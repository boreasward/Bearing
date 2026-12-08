"""Golden cases of the execution-side pure functions of Go's internal/domain/basis: hand-written edge cases plus
generated ones from a fixed seed. The account data is made up."""

from __future__ import annotations

import json
import random
from datetime import date
from decimal import Decimal as D

from investment_assistant.core import texts
from investment_assistant.execution import basis
from scripts.contracts.golden_cases._execution import SEED, case, money, one_file_each, split_args


SPLIT_SETS = {
    "none": [],
    "forward": [(date(2026, 11, 3), D(2))],
    "two": [(date(2026, 11, 3), D("2.000000")), (date(2026, 11, 5), D("3.000000"))],
    "reverse": [(date(2026, 11, 3), D("0.100000"))],
    "thirds": [(date(2026, 11, 4), D("0.333333")), (date(2026, 11, 3), D("1.500000"))],
}

DAYS = [date(2026, 11, day) for day in (2, 3, 4, 5, 6)]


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


SOURCES = {
    "arithmetic": "investment_assistant.execution.basis (decimal)",
    "bars_as_of": "investment_assistant.execution.basis.bars_as_of",
    "factor_after": "investment_assistant.execution.basis.factor_after",
    "from_json_number": "investment_assistant.core.texts",
    "price_as_of": "investment_assistant.execution.basis.price_as_of",
    "texts": "investment_assistant.core.texts",
}


def cases() -> list[dict]:
    return one_file_each(SOURCES, basis_cases())
