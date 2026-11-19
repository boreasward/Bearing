"""v3 market factors: industry strength and the regime tier."""

import pytest
from test_workbench_rules import T, series

from investment_assistant.config import V3Config
from investment_assistant.facts import factors


def ind_stock(target, *, bars=60):
    """40 flat bars then a linear ramp to ``target`` over the last 20 (rs20 = target/100 - 1)."""
    closes = [100.0] * (bars - 20) + [100.0 + (target - 100.0) * k / 20 for k in range(1, 21)]
    return series(closes)


SPY_FLAT = series([100.0] * 60)


def test_industry_strength_ranks_groups():
    plan = {'g1': [110.0] * 3, 'g2': [108.0] * 3,
            'g3': [106.0, 106.0, 99.0], 'g4': [104.0, 99.0, 99.0],
            'g5': [99.0] * 3, 'g6': [98.0] * 3}
    bars, groups = {}, {}
    for group, targets in plan.items():
        for i, target in enumerate(targets):
            ticker = f'{group}{i}'
            bars[ticker] = ind_stock(target)
            groups[ticker] = group
    out = factors.industry_strength(bars, SPY_FLAT, groups, session=T, cfg=V3Config())
    assert [out[g]['tier'] for g in ('g1', 'g2', 'g3', 'g4', 'g5', 'g6')] == \
        ['favorable', 'favorable', 'neutral', 'neutral', 'unfavorable', 'unfavorable']
    assert [out[g]['rank'] for g in ('g1', 'g2', 'g3', 'g4', 'g5', 'g6')] == [1, 2, 3, 4, 5, 6]
    assert out['g1']['members'] == 3 and out['g1']['eligible'] == 3
    assert out['g1']['pct_above_50'] == 1.0
    assert out['g3']['pct_above_50'] == pytest.approx(2 / 3) and out['g5']['pct_above_50'] == 0.0
    assert out['g1']['median_rs20'] == pytest.approx(0.10) and out['g6']['median_rs20'] == pytest.approx(-0.02)


def test_unclassified_and_small_groups_are_insufficient():
    cfg = V3Config()
    bars = {'a1': ind_stock(110.0), 'a2': ind_stock(109.0),
            'b1': ind_stock(108.0), 'b2': ind_stock(107.0), 'b3': ind_stock(106.0),
            'n1': ind_stock(105.0), 'n2': ind_stock(104.0)}
    groups = {'a1': 'small', 'a2': 'small', 'b1': 'big', 'b2': 'big', 'b3': 'big',
              'n1': None, 'n2': None}
    out = factors.industry_strength(bars, SPY_FLAT, groups, session=T, cfg=cfg)
    assert set(out) == {'small', 'big'}                    # groups 里值为 None 的股票不形成组
    assert out['small']['tier'] == 'insufficient' and out['small']['rank'] is None
    assert (out['small']['members'], out['small']['eligible']) == (2, 2)
    assert out['small']['pct_above_50'] == 1.0             # 不参与排名也给出原始统计
    # 只有 1 个合格组（k < 3）-> 合格组全部中性，名次照排
    assert out['big']['tier'] == 'neutral' and out['big']['rank'] == 1
    # 不足 21 根日线：计入成员、不算 eligible，相对强弱跳过它
    tiny = {'t1': ind_stock(110.0), 't2': ind_stock(109.0), 't3': ind_stock(108.0),
            't4': series([100.0] * 10)}
    out2 = factors.industry_strength(tiny, SPY_FLAT, {t: 'tiny' for t in tiny},
                                     session=T, cfg=cfg)
    assert (out2['tiny']['members'], out2['tiny']['eligible']) == (4, 3)
    assert out2['tiny']['pct_above_50'] == 1.0
    assert out2['tiny']['median_rs20'] == pytest.approx(0.09)


def test_regime_tier():
    assert [factors.regime_tier(x) for x in ('risk_on', 'neutral', 'risk_off', 'insufficient', 'other')] == \
        ['favorable', 'neutral', 'unfavorable', 'insufficient', 'insufficient']
