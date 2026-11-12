"""v3.4 Task 8: the plan review in the A-share market (suspension, limit-down, ex-rights, confirmed quantity) and the
guard that the US review reads none of the new tables or columns. Disposable two-schema database."""
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

import pytest

import investment_assistant.core.market as market
import investment_assistant.core.tx as core_tx
from investment_assistant.config import AssistantConfig, load_config
from investment_assistant.data import calendar as data_calendar
from investment_assistant.data import repo as data_repo
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts import review as facts_review

SEEN_AT = datetime(2026, 11, 12, 10, 0, tzinfo=UTC)
NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)
TICKER = "600089.SH"
D5, D6, D9, D10, D11, D12 = (date(2026, 11, n) for n in (5, 6, 9, 10, 11, 12))


def _bar(day, close, *, low=None, high=None, prev=None, split=1.0):
    row = {"price_date": day, "open": close, "high": close if high is None else high,
           "low": close if low is None else low, "close": close, "adj_close": close, "volume": 1_000_000,
           "split_factor": split}
    if prev is not None:
        row["prev_close"] = prev
    return row


def _store(conn, rows, ticker=TICKER):
    data_repo.store_bars(conn, ticker, rows, now=SEEN_AT, source="tencent")


def _plan_row(**over):
    row = {
        "session": D5, "ticker": TICKER, "origin": "brief", "entry_type": "zone_limit",
        "entry_low": D("19.5"), "entry_high": D("20.5"), "stop": D("18.20"), "target1": D("25"),
        "initial_stop": D("18.20"), "atr": D("0.5"), "levels_source": "host", "max_hold_sessions": 20,
        "valid_from": D5, "valid_until": D9, "shares": None, "sizing": {}, "warnings": [], "thesis": "论点",
        "invalidation": "作废条件", "counter": "", "refs": [], "agent_session": "seed", "status": "open",
        "kind": "planned", "start_session": D5, "reviewed_through": D9,
    }
    row.update(over)
    return row


def _holding(conn, *, quantity=100, price="20", executed_at=datetime(2026, 11, 5, 7, 0, tzinfo=UTC), **plan_over):
    facts_repo.insert_trade(conn, {"request_id": f"buy-{plan_over.get('ticker', TICKER)}", "ticker": plan_over.get("ticker", TICKER),
                                   "side": "buy", "quantity": D(quantity), "price": D(price), "fee": D(0),
                                   "executed_at": executed_at})
    return plan_repo.insert_plan(conn, _plan_row(**plan_over))


def _setup(bars, **plan_over):
    """A holding plan in the A-share schema with the given bars; returns the plan id."""
    with market.use("cn"), core_tx._tx() as conn:
        _store(conn, bars)
        return _holding(conn, **plan_over)["id"]


def _review(session):
    with market.use("cn"), core_tx._tx() as conn:
        return facts_review.review_plans(conn, session=session, cutoff_at=NOW, cfg=load_config())


def _plan(plan_id):
    with market.use("cn"), core_tx.read_only_tx() as conn:
        return plan_repo.plan(conn, plan_id)


def _events(plan_id, name=None):
    with market.use("cn"), core_tx.read_only_tx() as conn:
        return [e for e in plan_repo.events(conn, plan_id) if name is None or e["event"] == name]


def _suspend(*days):
    with market.use("cn"), core_tx._tx() as conn:
        data_repo.store_suspensions(conn, TICKER, list(days), now=SEEN_AT, source="baostock")


CALM = [_bar(date(2026, 11, 2), 20.0), _bar(date(2026, 11, 3), 20.0), _bar(date(2026, 11, 4), 20.0), _bar(D5, 20.0),
        _bar(D6, 20.0), _bar(D9, 20.0, prev=20.0)]


def test_suspended_day_is_not_unchecked(two_markets_db):                            # Review Focus 4；M13
    plan_id = _setup([*CALM, _bar(D11, 20.1, prev=20.0)])                            # 11-10 停牌：没有日线，有停牌记录
    _suspend(D10)
    out = _review(D10)
    assert out["unchecked"] == [] and out["errors"] == [] and _plan(plan_id)["reviewed_through"] < D10
    assert _plan(plan_id)["reviewed_through"] == D9
    out = _review(D11)
    assert out["unchecked"] == [] and _plan(plan_id)["reviewed_through"] == D11     # 复牌当天正常检查


def test_missing_bar_without_suspension_is_still_unchecked(two_markets_db):
    plan_id = _setup([*CALM, _bar(D11, 20.1)])
    out = _review(D10)
    assert out["unchecked"] == [TICKER] and _plan(plan_id)["reviewed_through"] == D9
    _suspend(date(2026, 11, 6))                                                       # a suspension on another day changes nothing
    assert _review(D10)["unchecked"] == [TICKER]


def test_pending_plan_expiry_runs_through_a_suspension(two_markets_db):             # 有效期按交易日照常流逝
    with market.use("cn"), core_tx._tx() as conn:
        _store(conn, CALM)
        expiring = plan_repo.insert_plan(conn, _plan_row(status="pending", start_session=None, reviewed_through=None,
                                                         valid_from=D9, valid_until=D10))
        _store(conn, CALM, ticker="600519.SH")
        running = plan_repo.insert_plan(conn, _plan_row(ticker="600519.SH", status="pending", start_session=None,
                                                        reviewed_through=None, valid_from=D9, valid_until=D12))
        data_repo.store_suspensions(conn, TICKER, [D10], now=SEEN_AT, source="baostock")
        data_repo.store_suspensions(conn, "600519.SH", [D10], now=SEEN_AT, source="baostock")
    out = _review(D10)
    done = _plan(expiring["id"])
    assert (done["status"], done["end_reason"], done["ended_session"]) == ("expired", "2 个交易日未买入", D10)
    still = _plan(running["id"])
    assert still["status"] == "pending" and still["reviewed_through"] == D9          # no bar that day: not advanced
    assert out["unchecked"] == []                                                     # a pending plan is never "unchecked"


def test_holding_hold_days_keep_counting_through_a_suspension(two_markets_db):
    plan_id = _setup([*CALM, _bar(D11, 20.1, prev=20.0)], max_hold_sessions=4)       # start 11-05: 11-11 is the 4th session after
    _suspend(D10)
    _review(D11)
    plan = _plan(plan_id)
    assert plan["sell_instruction"] == "max_hold" and plan["reviewed_through"] == D11


def test_limit_down_stop_hit_carries_unfilled_note(two_markets_db):                # Review Focus 4；M11
    # 止损 18.20，11-11 收盘 17.10 = 前收盘 19.00 × 0.9（跌停价 17.10），最低 17.10
    plan_id = _setup([*CALM[:-1], _bar(D9, 19.0, prev=20.0), _bar(D10, 19.0, prev=19.0),
                      _bar(D11, 17.10, low=17.10, high=19.0, prev=19.0)], reviewed_through=D10)
    _review(D11)
    hit = _events(plan_id, "stop_hit")[0]
    assert hit["reason"].endswith("跌停未成交），卖出顺延到下一个交易日") and hit["after"] == {"limit_down": True}
    assert _plan(plan_id)["stop_hit_session"] == D11


def test_close_not_at_limit_down_has_no_unfilled_note(two_markets_db):
    plan_id = _setup([*CALM[:-1], _bar(D10, 19.0, prev=19.0), _bar(D11, 17.50, low=17.10, high=19.0, prev=19.0)],
                     reviewed_through=D10)                                            # 17.50 is above the limit price 17.10
    _review(D11)
    hit = _events(plan_id, "stop_hit")[0]
    assert "跌停" not in hit["reason"] and hit["after"] == {}
    assert _plan(plan_id)["stop_hit_session"] == D11


def test_missing_prev_close_means_no_limit_judgement(two_markets_db):               # 没有前收盘：不判断，不带备注
    plan_id = _setup([*CALM[:-1], _bar(D10, 19.0), _bar(D11, 17.10, low=17.10, high=19.0)], reviewed_through=D10)
    _review(D11)
    hit = _events(plan_id, "stop_hit")[0]
    assert "跌停" not in hit["reason"] and hit["after"] == {}


BYD = "002594.SZ"      # 2025-07-29 比亚迪 10 送 8 转 12，比例 3.0


def _ex_rights_setup():
    """200 shares at 360 before the split = 600 at 120 after; entry 360, stop 340 (pre-split basis); the bars are stored in the
    post-split basis (07-28 close 120, 07-29 carries split_factor 3)."""
    d = lambda n: date(2025, 7, n)
    bars = [_bar(d(21), 120.0), _bar(d(22), 120.0), _bar(d(23), 120.0), _bar(d(24), 120.0), _bar(d(25), 120.0),
            _bar(d(28), 120.0, low=119.0, prev=120.0)]
    bars.append(_bar(d(29), 119.0, low=118.0, high=121.0, prev=120.0, split=3.0))
    with market.use("cn"), core_tx._tx() as conn:
        _store(conn, bars, ticker=BYD)
        plan = _holding(conn, ticker=BYD, quantity=200, price="360", executed_at=datetime(2025, 7, 22, 7, 0, tzinfo=UTC),
                        session=d(21), valid_from=d(21), valid_until=d(25), start_session=d(22), reviewed_through=d(28),
                        entry_low=D(355), entry_high=D(365), stop=D(340), initial_stop=D(340), target1=D(420), atr=D(9))
        plan_repo.set_confirmed_quantity(conn, plan["id"], D(200))
    return plan["id"]


def test_ex_rights_day_does_not_fake_stop_hit(two_markets_db):                       # Review Focus 2
    plan_id = _ex_rights_setup()
    _review(date(2025, 7, 29))
    assert _events(plan_id, "stop_hit") == [] and _plan(plan_id)["stop"] == D("113.33")
    assert [e["event"] for e in _events(plan_id, "split_adjusted")] == ["split_adjusted"]
    assert _plan(plan_id)["reviewed_through"] == date(2025, 7, 29) and _plan(plan_id)["status"] == "open"


def test_split_scales_the_confirmed_stop_quantity(two_markets_db):
    plan_id = _ex_rights_setup()
    with market.use("cn"), core_tx.read_only_tx() as conn:
        assert plan_repo.confirmed_quantities(conn, [plan_id]) == {plan_id: D(200)}
    _review(date(2025, 7, 29))
    with market.use("cn"), core_tx.read_only_tx() as conn:
        assert plan_repo.confirmed_quantities(conn, [plan_id]) == {plan_id: D(600)}


def test_buy_day_stop_check_uses_close_only_in_cn_too(two_markets_db):             # M12：与美股同一判断
    # bought on 11-11: the low (17.50) is below the stop 18.20 but the close (19.00) is not: no hit; a close below it is
    plan_id = _setup([*CALM[:-1], _bar(D10, 19.5, prev=20.0), _bar(D11, 19.0, low=17.50, high=19.5, prev=19.5)],
                     start_session=D11, reviewed_through=D10, valid_from=D11, valid_until=D12)
    _review(D11)
    assert _events(plan_id, "stop_hit") == []


def test_buy_day_close_below_the_stop_is_a_hit_in_cn_too(two_markets_db):
    plan_id = _setup([*CALM[:-1], _bar(D10, 19.5, prev=20.0), _bar(D11, 18.0, low=17.9, high=19.5, prev=19.5)],
                     start_session=D11, reviewed_through=D10, valid_from=D11, valid_until=D12)
    _review(D11)
    assert _events(plan_id, "stop_hit")[0]["reason"].startswith("收盘 18")


def test_us_review_never_reads_suspensions_or_extras(v3_db, monkeypatch):           # 美股复查不碰新表与新列
    def boom(*args, **kwargs):
        raise AssertionError("the US review must not read A-share data")

    monkeypatch.setattr(data_repo, "suspended_days", boom)
    monkeypatch.setattr(data_repo, "read_bar_extras", boom)
    from tests._rotation_seed import NOW as US_NOW
    from tests._rotation_seed import SESSION, add_holding, seed_opening

    seed_opening(v3_db)
    plan = add_holding(v3_db, "AAA", 100, "40", 40.0)
    out = facts_review.review_plans(v3_db, session=SESSION, cutoff_at=US_NOW, cfg=AssistantConfig())
    assert out["errors"] == [] and out["unchecked"] == []
    assert plan_repo.plan(v3_db, plan["id"])["reviewed_through"] == SESSION


def test_calendar_not_covered_in_the_review_is_not_swallowed(two_markets_db, monkeypatch):
    _setup(CALM)

    def boom(*args, **kwargs):
        raise data_calendar.CalendarNotCovered("calendar_not_covered: 交易日历未更新到 2027 年")

    monkeypatch.setattr(facts_review, "_review_one", boom)
    with pytest.raises(data_calendar.CalendarNotCovered):
        _review(D10)
