from datetime import time
from decimal import Decimal

from investment_assistant.analysis import rules
from investment_assistant.core import http as fetch_policy
from investment_assistant.core import locks, market


def test_us_profile_new_fields_equal_hardcoded_values():
    m = market.US
    assert (m.lot_size, m.limit_pct, m.t_plus_1, m.stop_term, m.order_validity) == (1, None, False, "止损单", "gtc")
    assert (m.open_time, m.close_time, m.suspensions, m.fee_by_side) == (time(9, 30), time(16, 0), False, False)


def test_cn_profile_trading_rules():
    m = market.CN
    assert (m.lot_size, m.limit_pct, m.t_plus_1, m.stop_term, m.order_validity) == (100, Decimal("0.10"), True, "条件单", "day")
    assert (m.open_time, m.close_time, m.macro_series, m.suspensions, m.fee_by_side) == (time(9, 30), time(15, 0), ("CN10Y2Y",), True, True)


def test_research_lock_key_us_unchanged_and_cn_prefixed():
    assert locks.research_lock_key("US:stock:AAPL", "financials") == "us-research:US:stock:AAPL:financials"
    with market.use("cn"):
        assert locks.research_lock_key("CN:stock:600089.SH", "financials") == "cn:research:CN:stock:600089.SH:financials"


def test_hard_deadline_thread_sees_the_callers_market(restore_market):
    market.require_explicit()
    with market.use("cn"):
        assert fetch_policy.hard_deadline(lambda: market.current().code, seconds=5) == "cn"


def test_rules_read_close_time_from_the_profile():
    assert rules.market_close() == time(16, 0)
    assert rules.market_open() == time(9, 30)
    with market.use("cn"):
        assert rules.market_close() == time(15, 0)
        assert rules.market_open() == time(9, 30)
