"""v3.4 Task 9: the A-share view (``tomorrow_view``, the next-session action table with condition-order wording, the
limit-down / ex-dividend notes, suspension) and the guarantee that the US view is unchanged. Disposable two-schema
database; session 2026-11-12 (Thursday), tomorrow is Friday 2026-11-13."""
from datetime import UTC, date, datetime
from decimal import Decimal as D

import pytest

import investment_assistant.core.market as market
import investment_assistant.core.tx as core_tx
from investment_assistant.config import load_config
from investment_assistant.data import repo as data_repo
from investment_assistant.facts import plan_repo, rotation_repo, view
from investment_assistant.facts import repo as facts_repo

SESSION = date(2026, 11, 12)
NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)  # 北京 19:00
SEEN_AT = datetime(2026, 11, 12, 10, 0, tzinfo=UTC)
D5, D10, D11 = date(2026, 11, 5), date(2026, 11, 10), date(2026, 11, 11)
PENDING_TICKER = "600036.SH"


def _bar(day, close=31.0, **extra):
    return {"price_date": day, "open": close, "high": close, "low": close, "close": close, "adj_close": close,
            "volume": 1_000_000, "split_factor": 1.0, **extra}


def _plan_row(ticker, **over):
    row = {
        "session": D5, "ticker": ticker, "origin": "brief", "entry_type": "zone_limit",
        "entry_low": D("19.5"), "entry_high": D("20.5"), "stop": D("28.00"), "target1": D("40"),
        "initial_stop": D("28.00"), "atr": D("0.5"), "levels_source": "host", "max_hold_sessions": 20,
        "valid_from": D5, "valid_until": D11, "shares": None, "sizing": {}, "warnings": [], "thesis": "论点",
        "invalidation": "作废条件", "counter": "", "refs": [], "agent_session": "seed", "status": "open",
        "kind": "planned", "start_session": D5, "reviewed_through": D11,
    }
    row.update(over)
    return row


def _holding(conn, ticker, *, quantity=1000, bars=None, confirmed=None, confirmed_quantity=None, **plan_over):
    """An open holding: one buy on 11-05, today's bar (or ``bars``), an open plan. Returns the plan row."""
    facts_repo.insert_trade(conn, {"request_id": f"buy-{ticker}", "ticker": ticker, "side": "buy",
                                   "quantity": D(quantity), "price": D("30"), "fee": D(0),
                                   "executed_at": datetime(2026, 11, 5, 7, 0, tzinfo=UTC)})
    data_repo.store_bars(conn, ticker, bars if bars is not None else [_bar(SESSION)], now=SEEN_AT, source="tencent")
    plan = plan_repo.insert_plan(conn, _plan_row(ticker, confirmed_stop_order=confirmed, **plan_over))
    if confirmed_quantity is not None:
        plan_repo.set_confirmed_quantity(conn, plan["id"], D(confirmed_quantity))
    return plan


def _pending(conn, ticker=PENDING_TICKER, *, shares=300, valid_from=date(2026, 11, 12), valid_until=date(2026, 11, 18),
             entry_high=D("23.45")):
    return plan_repo.insert_plan(conn, _plan_row(
        ticker, status="pending", start_session=None, reviewed_through=None, session=D11, valid_from=valid_from,
        valid_until=valid_until, shares=shares, entry_low=D("22.80"), entry_high=entry_high, stop=D("21.00")))


def _tomorrow():
    with market.use("cn"), core_tx.read_only_tx() as conn:
        return view.tomorrow_view(conn, session=SESSION, cutoff_at=NOW, cfg=load_config())


def _actions(code="cn"):
    with market.use(code), core_tx.read_only_tx() as conn:
        return {row["ticker"]: row for row in view.plan_actions(conn, session=SESSION, cutoff_at=NOW, cfg=load_config())}


def _seed_state():
    """One pending plan (300 shares, window 11-12..11-18 = 5 sessions, tomorrow is day 2) and five open holdings:
    600001 no condition order yet, 600002 order at 26.00 against a 28.00 stop, 600003 order right but for 800 of
    1000 shares, 600004 order and quantity both current, 000725 thesis broken (sell tomorrow)."""
    with market.use("cn"), core_tx._tx() as conn:
        pending = _pending(conn)
        _holding(conn, "600001.SH")
        _holding(conn, "600002.SH", confirmed=D("26.00"), confirmed_quantity=1000)
        _holding(conn, "600003.SH", confirmed=D("28.00"), confirmed_quantity=800)
        _holding(conn, "600004.SH", confirmed=D("28.00"), confirmed_quantity=1000)
        _holding(conn, "000725.SZ", stop=D("5.00"), initial_stop=D("5.00"), sell_instruction="thesis_broken",
                 confirmed=D("5.00"), confirmed_quantity=1000)
    return pending["id"]


def test_tomorrow_view_is_none_for_us_and_built_from_state_for_cn(two_markets_db):
    pending_id = _seed_state()
    with market.use("us"), core_tx.read_only_tx() as conn:
        assert view.tomorrow_view(conn, session=SESSION, cutoff_at=NOW, cfg=load_config()) is None
    out = _tomorrow()
    assert [r["kind"] for r in out["rows"]] == ["buy", "sell", "stop_set", "stop_raise", "stop_qty"]
    assert out["unchanged_stops"] == 1
    assert out["rows"][0]["plan_id"] == pending_id and out["rows"][0]["ticker"] == PENDING_TICKER
    assert "000725.SZ" not in [r["ticker"] for r in out["rows"] if r["kind"].startswith("stop")]   # 要卖出的不再列条件单
    assert out["lines"] == [
        "买入 600036.SH 限价 23.45 300 股（计划第 2/5 天）",
        "卖出 000725.SZ 开盘卖出 1000 股（原因：论点失效）",
        "条件单 600001.SH 新设 止损 28.00 1000 股",
        "条件单 600002.SH 上调 止损 26.00 → 28.00",
        "条件单 600003.SH 改数量 800 → 1000 股",
        "没有变化的条件单：1 张",
    ]
    assert all("plan_id" in r for r in out["rows"])


def test_tomorrow_lists_no_zero_share_plan(two_markets_db):                  # M14
    with market.use("cn"), core_tx._tx() as conn:
        _pending(conn, "600036.SH", shares=300)
        _pending(conn, "600519.SH", shares=0)                                # an unaffordable lot is never listed
        _pending(conn, "000001.SZ", shares=None)                             # unsized: nothing to buy
        _pending(conn, "000002.SZ", shares=100, valid_from=date(2026, 11, 3), valid_until=date(2026, 11, 12))  # ends today
    out = _tomorrow()
    assert [row["ticker"] for row in out["rows"]] == ["600036.SH"]
    assert out["lines"] == ["买入 600036.SH 限价 23.45 300 股（计划第 2/5 天）"]
    assert not any("600519.SH" in line or "000001.SZ" in line or "000002.SZ" in line for line in out["lines"])


def test_sell_reasons_limit_down_carry_over_and_stop_hit_unresolved(two_markets_db):
    with market.use("cn"), core_tx._tx() as conn:
        down = _holding(conn, "600001.SH", stop_hit_session=SESSION)
        plain = _holding(conn, "600002.SH", stop_hit_session=D11)
        for plan, after, day in ((down, {"limit_down": True}, SESSION), (plain, {}, D11)):
            plan_repo.insert_event(conn, {"plan_id": plan["id"], "session": day, "event": "stop_hit", "reason": "止损",
                                          "before": {}, "after": after, "source": "host"})
        rotating = _holding(conn, "600003.SH")
        rotation = rotation_repo.insert_rotation(conn, {
            "session": SESSION, "origin": "brief", "candidate": "600036.SH", "verdict": "half",
            "holding_plan_id": rotating["id"], "holding_ticker": "600003.SH", "reasons": "更强", "weakness": "弱",
            "cost_response": "成本已计", "snapshot": {}, "sell_quantity": D(400), "buy_shares": D(300),
            "agent_session": "seed"})
        plan_repo.update_plan(conn, rotating["id"], sell_instruction="rotation", rotation_id=rotation["id"],
                              sell_quantity=D(400))
        _holding(conn, "600004.SH", sell_instruction="max_hold")
    out = _tomorrow()
    sells = [row["text"] for row in out["rows"] if row["kind"] == "sell"]
    assert sells == [          # the rule order (stop hit, sell instruction, rotation); within a kind the newer plan first
        "卖出 600002.SH 开盘卖出 1000 股（原因：止损触及后未卖出）",
        "卖出 600001.SH 开盘卖出 1000 股（原因：跌停顺延）",
        "卖出 600004.SH 开盘卖出 1000 股（原因：持有到期）",
        "卖出 600003.SH 开盘卖出 400 股（原因：换仓）",
    ]
    assert [row["quantity"] for row in out["rows"]] == ["1000", "1000", "1000", "400"]
    assert not [row for row in out["rows"] if row["kind"].startswith("stop")]     # every holding is selling: no condition orders


def test_plan_actions_use_the_condition_order_wording_in_cn_and_stop_order_in_us(two_markets_db):
    for code, ticker in (("cn", "600001.SH"), ("us", "AAPL")):
        with market.use(code), core_tx._tx() as conn:
            _holding(conn, ticker)
            _holding(conn, f"{ticker[:3]}B" if code == "us" else "600002.SH", confirmed=D("26.00"), confirmed_quantity=1000)
    cn, us = _actions("cn"), _actions("us")
    assert (cn["600001.SH"]["kind"], cn["600001.SH"]["text"]) == ("stop_order", "未确认条件单")
    assert cn["600002.SH"]["text"] == "条件单需上调至 28.00（当前挂单 26.00）"
    assert (us["AAPL"]["kind"], us["AAPL"]["text"]) == ("stop_order", "未确认止损单")
    assert us["AAPB"]["text"] == "止损单需上调至 28.00（当前挂单 26.00）"
    # the US row keeps exactly its old keys
    assert set(us["AAPL"]) == {"plan_id", "ticker", "kind", "text", "stop", "quantity", "reason", "sell_quantity",
                               "counterpart", "stale_quantity"}


def test_stop_hit_row_carries_limit_down_and_ex_dividend_notes(two_markets_db):
    with market.use("cn"), core_tx._tx() as conn:
        # stop hit today at the limit-down price; today's bar carries 0.10 yuan of cash dividend per share
        today = _holding(conn, "600001.SH", stop_hit_session=SESSION, bars=[_bar(SESSION, 25.2, cash_dividend=0.10)])
        plan_repo.insert_event(conn, {"plan_id": today["id"], "session": SESSION, "event": "stop_hit", "reason": "止损",
                                      "before": {}, "after": {"limit_down": True}, "source": "host"})
        # stop hit on 11-10 ex-dividend 0.05 (stored in today's basis); a 1-to-2 split on 11-11 doubles it back to 0.10
        earlier = _holding(conn, "600002.SH", stop_hit_session=D10, bars=[
            _bar(D10, 25.0, cash_dividend=0.05), _bar(D11, 12.6, split_factor=2.0), _bar(SESSION, 12.7)])
        plan_repo.insert_event(conn, {"plan_id": earlier["id"], "session": D10, "event": "stop_hit", "reason": "止损",
                                      "before": {}, "after": {}, "source": "host"})
        # no dividend, not limit-down
        _holding(conn, "600003.SH", stop_hit_session=SESSION)
        # an older stop hit with a limit-down that was on a different day does not leak into today's wording
        other = _holding(conn, "600004.SH", stop_hit_session=SESSION)
        plan_repo.insert_event(conn, {"plan_id": other["id"], "session": D11, "event": "stop_hit", "reason": "止损",
                                      "before": {}, "after": {"limit_down": True}, "source": "host"})
    rows = _actions()
    assert rows["600001.SH"]["text"] == "止损已触及，收盘在跌停价（跌停未成交），下一个交易日开盘卖出；当天除息每股 0.10 元"
    assert rows["600002.SH"]["text"] == "止损已触及，未见卖出记录；当天除息每股 0.10 元"
    assert rows["600003.SH"]["text"] == "止损已触及，未见卖出记录"
    assert rows["600004.SH"]["text"] == "止损已触及，未见卖出记录"
    assert {row["kind"] for row in rows.values()} == {"stop_hit_unresolved"}


def test_suspended_holding_gets_the_suspended_action_and_is_not_missing(two_markets_db):
    with market.use("cn"), core_tx._tx() as conn:
        _holding(conn, "000725.SZ", bars=[_bar(D11)], confirmed=D("28.00"), confirmed_quantity=1000)   # no bar today
        _holding(conn, "600001.SH", bars=[_bar(D11)])                                                    # no bar, not suspended
        _pending(conn, "600036.SH")
        _pending(conn, "600519.SH", shares=100)
        for ticker in ("600036.SH",):
            data_repo.store_bars(conn, ticker, [_bar(D11)], now=SEEN_AT, source="tencent")
        data_repo.store_bars(conn, "600519.SH", [_bar(D11)], now=SEEN_AT, source="tencent")
        data_repo.store_suspensions(conn, "000725.SZ", [SESSION], now=SEEN_AT, source="baostock")
        data_repo.store_suspensions(conn, "600036.SH", [SESSION], now=SEEN_AT, source="baostock")
        data_repo.store_suspensions(conn, "600001.SH", [D11], now=SEEN_AT, source="baostock")           # another day: irrelevant
    run = {"market": {}, "dropped": [], "candidates": [], "coverage": {"missing_bars": ["000725.SZ", "600001.SH"]}}
    with market.use("cn"), core_tx.read_only_tx() as conn:
        out = view.brief_view(conn, session=SESSION, cutoff_at=NOW, cfg=load_config(), run=run)
    holdings = {row["ticker"]: row for row in out["holdings"]}
    action = holdings["000725.SZ"]["next_action"]
    assert (action["kind"], action["text"]) == ("suspended", "停牌，复牌当天按正常口径检查止损")
    assert out["unresolved"]["missing_bars"] == ["600001.SH"]               # the suspended ticker is not "缺日线"
    assert "000725.SZ" not in out["unresolved"]["missing_bars"]
    assert (holdings["000725.SZ"]["suspended"], holdings["600001.SH"]["suspended"]) == (True, False)
    assert holdings["600001.SH"]["next_action"]["kind"] == "unchecked"
    pending = {row["ticker"]: row for row in out["pending_plans"]}
    assert (pending["600036.SH"]["missing_bar"], pending["600519.SH"]["missing_bar"]) == (False, True)
    assert out["notices"] == [] and out["tomorrow"] is not None and set(out["tomorrow"]) == {"rows", "lines", "unchanged_stops"}


def test_brief_view_carries_notices_from_the_run_coverage(two_markets_db):
    run = {"market": {}, "dropped": [], "candidates": [], "coverage": {"missing_bars": [], "notices": ["交易日历只到 2026-12-31"]}}
    with market.use("cn"), core_tx.read_only_tx() as conn:
        out = view.brief_view(conn, session=SESSION, cutoff_at=NOW, cfg=load_config(), run=run)
        assert out["notices"] == ["交易日历只到 2026-12-31"]
        assert out["tomorrow"] == {"rows": [], "lines": ["没有需要在开盘前处理的事项。"], "unchanged_stops": 0}
        empty = view.brief_view(conn, session=SESSION, cutoff_at=NOW, cfg=load_config(),
                                run={"market": {}, "dropped": [], "candidates": [], "coverage": {}})
    assert empty["notices"] == []


def test_us_plan_actions_are_unchanged(v3_tx):
    """The US view gains no key and no wording: no tomorrow / notices, no suspended on holdings, 止损单 wording."""
    plan = _holding(v3_tx, "AAPL")
    v3_tx.execute("DELETE FROM price_bars WHERE ticker = 'AAPL'")                      # no bar today: the US says 缺日线 as before
    run = {"market": {}, "dropped": [], "candidates": [], "coverage": {"missing_bars": ["AAPL"]}}
    out = view.brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=load_config(), run=run)
    assert "tomorrow" not in out and "notices" not in out
    assert all("suspended" not in row for row in out["holdings"])
    assert out["holdings"][0]["next_action"]["text"] == "缺日线，无法检查止损" and out["unresolved"]["missing_bars"] == ["AAPL"]
    assert plan["id"] == out["holdings"][0]["plan_id"]
