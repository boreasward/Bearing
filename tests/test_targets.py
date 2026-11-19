from decimal import Decimal as D

from investment_assistant.execution.targets import adopted_targets, signal_levels, tranche_shares

TEXT = {"swing_high": "波段高点", "gap_top": "缺口上沿", "ma20": "20 日线"}


def lv(price, kind):
    return {"price": D(price), "kind": kind}


def test_levels_closer_than_one_r_are_resistance_not_targets():
    out = signal_levels(close=D("100"), atr=D("2"), signal_stop=D("96"),
                        levels=[lv("103", "swing_high"), lv("112", "gap_top"), lv("99", "ma20")], level_text=TEXT)
    assert (out["entry_low"], out["entry_high"], out["stop"], out["risk"]) == (D("99.00"), D("101.00"), D("96.00"), D("4.00"))
    assert [out["target1"], out["target2"], out["target3"]] == [D("112.00"), D("116.00"), D("120.00")]
    assert out["target_sources"] == ["缺口上沿", "风险的 4 倍", "风险的 5 倍"]
    assert out["near_resistance"] == D("103.00")


def test_no_levels_above_fills_two_three_four_r():
    out = signal_levels(close=D("100"), atr=D("2"), signal_stop=D("96"), levels=[], level_text=TEXT)
    assert [out["target1"], out["target2"], out["target3"]] == [D("108.00"), D("112.00"), D("116.00")]


def test_stop_too_close_is_widened_to_half_atr_below_entry_low():
    out = signal_levels(close=D("100"), atr=D("2"), signal_stop=D("98.80"), levels=[], level_text=TEXT)
    assert out["stop"] == D("98.00") and out["risk"] == D("2.00")


def test_far_stop_warns_but_still_plans():
    out = signal_levels(close=D("100"), atr=D("2"), signal_stop=D("93"), levels=[], level_text=TEXT)
    assert "stop_far" in out["warnings"] and out["target1"] == D("114.00")


def test_targets_keep_half_atr_apart():
    out = signal_levels(close=D("100"), atr=D("2"), signal_stop=D("96"),
                        levels=[lv("105", "swing_high"), lv("105.50", "gap_top"), lv("110", "swing_high")], level_text=TEXT)
    assert [out["target1"], out["target2"]] == [D("105.00"), D("110.00")]


def test_tranche_shares():
    assert [tranche_shares(n) for n in (1, 2, 3, 9, 10)] == [0, 1, 1, 3, 3]


def test_adopted_targets_measure_risk_from_cost_to_stop_when_cost_is_not_below_close():
    out = adopted_targets(cost=D("100"), close=D("100"), stop=D("96"), atr=D("2"),
                          levels=[lv("103", "swing_high"), lv("112", "gap_top")], level_text=TEXT)
    assert [out["target1"], out["target2"], out["target3"]] == [D("112.00"), D("116.00"), D("120.00")]
    assert out["target_sources"] == ["缺口上沿", "风险的 4 倍", "风险的 5 倍"]


def test_adopted_targets_cost_at_or_below_stop_falls_back_to_two_atr_risk():
    out = adopted_targets(cost=D("100"), close=D("100"), stop=D("101"), atr=D("2"), levels=[], level_text=TEXT)
    assert [out["target1"], out["target2"], out["target3"]] == [D("108.00"), D("112.00"), D("116.00")]
    assert out["target_sources"] == ["风险的 2 倍", "风险的 3 倍", "风险的 4 倍"]


def test_adopted_targets_with_cost_below_close_sit_above_the_close():
    # 成本 80、收盘 100、自动止损 96：从收盘（较高者）量，风险 4；20 日线 100 不当目标（不到 1 倍风险以上）
    out = adopted_targets(cost=D("80"), close=D("100"), stop=D("96"), atr=D("2"),
                          levels=[lv("100", "ma20"), lv("108", "swing_high")], level_text=TEXT)
    assert [out["target1"], out["target2"], out["target3"]] == [D("108.00"), D("112.00"), D("116.00")]
    assert out["target1"] > D("100") and out["target1"] > D("96")
