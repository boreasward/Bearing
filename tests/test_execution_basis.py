"""Share-basis conversion (pure): bars read at one cutoff moved to the basis in effect on a day."""

from datetime import date
from decimal import Decimal as D

from investment_assistant.execution import basis

D1 = date(2026, 11, 2)
D2 = date(2026, 11, 3)
D3 = date(2026, 11, 4)
D4 = date(2026, 11, 5)


def _bar(day, close, *, volume=2000):
    return {
        "price_date": day,
        "open": close,
        "high": close + 0.5,
        "low": close - 0.5,
        "close": close,
        "adj_close": close,
        "volume": volume,
        "split_factor": 1.0,
    }


def test_factor_after_counts_only_splits_effective_after_the_day():
    splits = [(D2, D(2)), (D4, D(3))]
    assert basis.factor_after(splits, D1) == D(6)
    assert basis.factor_after(splits, D2) == D(3)  # 拆股日当天已在新口径里
    assert basis.factor_after(splits, D3) == D(3)
    assert basis.factor_after(splits, D4) == D(1)
    assert basis.factor_after([], D1) == D(1)


def test_bars_as_of_is_identity_without_a_later_split():
    bars = [_bar(D1, 50.0), _bar(D2, 52.0)]
    assert basis.bars_as_of(bars, [(D2, D(2))], D2) is bars
    assert basis.bars_as_of(bars, [], D1) is bars


def test_bars_as_of_moves_the_whole_series_by_one_factor():
    bars = [_bar(D1, 53.5), _bar(D2, 52.0, volume=1000)]  # 2 拆 1 之后读到的整段新口径
    moved = basis.bars_as_of(bars, [(D2, D(2))], D1)

    assert [bar["close"] for bar in moved] == [107.0, 104.0]  # 整段同一个比例：序列不断开
    assert moved[0]["high"] == 108.0 and moved[0]["low"] == 106.0 and moved[0]["adj_close"] == 107.0
    assert [bar["volume"] for bar in moved] == [1000, 500]
    assert moved[0]["split_factor"] == 1.0 and moved[0]["price_date"] == D1
    assert bars[0]["close"] == 53.5 and bars[0]["volume"] == 2000  # 入参不被改动


def test_reverse_split_and_decimal_bars():
    bars = [{"price_date": D1, "open": D("54"), "high": D("54.5"), "low": D("52.5"), "close": D("54"), "volume": 100}]
    moved = basis.bars_as_of(bars, [(D2, D("0.100000"))], D1)  # 1 并 10：之前的价格是现在的十分之一

    assert moved[0]["close"] == D("5.4") and moved[0]["low"] == D("5.25")
    assert isinstance(moved[0]["close"], D)
    assert moved[0]["volume"] == 1000


def test_float_prices_come_back_at_stored_precision():
    moved = basis.bars_as_of([_bar(D1, 36.67)], [(D2, D(3))], D1)
    assert moved[0]["close"] == 110.01  # 36.67 × 3.0 的浮点尾差被取掉


def test_price_as_of():
    splits = [(D2, D(2))]
    assert basis.price_as_of(D(50), splits, D1) == D(100)
    assert basis.price_as_of(D(50), splits, D2) == D(50)
    assert basis.price_as_of(53.5, splits, D1) == 107.0
    assert basis.price_as_of(None, splits, D1) is None
