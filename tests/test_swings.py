"""Swing points: three sessions each side, strict on the earlier side, confirmed three sessions late."""

from bars_support import make_bars

from investment_assistant.analysis.swings import swing_points


def test_swing_high_needs_three_days_each_side_and_confirms_late():
    bars = make_bars(highs=[10, 11, 12, 15, 12, 11, 10])
    assert [p["index"] for p in swing_points(bars)["highs"]] == [3]
    assert swing_points(bars[:6])["highs"] == []  # 后面只有 2 天：还没确认


def test_equal_adjacent_highs_count_once_on_the_earlier_day():
    bars = make_bars(highs=[10, 11, 12, 15, 15, 12, 11, 10])
    assert [p["index"] for p in swing_points(bars)["highs"]] == [3]


def test_swing_low_mirrors_the_rule():
    bars = make_bars(
        lows=[10, 9, 8, 5, 8, 9, 10],
        highs=[11, 10, 9, 6, 9, 10, 11],
        closes=[10.5, 9.5, 8.5, 5.5, 8.5, 9.5, 10.5],
    )
    assert [p["index"] for p in swing_points(bars)["lows"]] == [3]


def test_swing_points_carry_index_date_and_decimal_price_in_ascending_order():
    bars = make_bars(highs=[10, 11, 12, 15, 12, 11, 10, 11, 12, 14, 12, 11, 10])
    points = swing_points(bars)["highs"]
    assert [p["index"] for p in points] == [3, 9]
    assert points[0] == {"index": 3, "date": bars[3]["price_date"], "price": bars[3]["high"]}
    assert swing_points(make_bars(highs=[10, 11, 12, 15, 12, 11, 10]), k=2)["highs"][0]["index"] == 3
