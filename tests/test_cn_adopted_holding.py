"""v3.4 Task 9 (M19): a holding the user already had (补录, adopted) shows up everywhere in the A-share brief. The state is
built with the repositories — cash flow, trade, adopted plan with its stop and the confirmed condition order, today's bar —
and read back through the real view, agenda and render functions. Disposable two-schema database."""
from datetime import UTC, date, datetime
from decimal import Decimal as D

import pytest

import investment_assistant.core.market as market
import investment_assistant.core.tx as core_tx
from investment_assistant.config import load_config
from investment_assistant.core import constants
from investment_assistant.data import repo as data_repo
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.agenda import agenda
from investment_assistant.facts.brief import render_brief
from investment_assistant.facts.view import brief_view

SESSION = date(2026, 11, 12)
NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)
SEEN_AT = datetime(2026, 11, 12, 10, 0, tzinfo=UTC)
TICKER = "600089.SH"


@pytest.fixture(autouse=True)
def _names_dir(tmp_path, monkeypatch):
    monkeypatch.setattr(constants, "CN_WORKBENCH_DIR", tmp_path / "cn-workbench")


def _adopt(*, ticker, quantity, cost, stop, confirm):
    """补录：期初现金 100000、一笔成交、一份 adopted 计划（止损、可选已确认的条件单）、当天一根收盘 31.20 的日线。"""
    with market.use("cn"), core_tx._tx() as conn:
        plan_repo.insert_cash_flow(conn, {"request_id": "opening", "kind": "opening", "amount": D(100000),
                                          "effective_at": datetime(2026, 10, 1, 1, 0, tzinfo=UTC), "note": ""})
        facts_repo.insert_trade(conn, {"request_id": f"adopt-{ticker}", "ticker": ticker, "side": "buy",
                                       "quantity": quantity, "price": cost, "fee": D(0),
                                       "executed_at": datetime(2026, 11, 10, 6, 0, tzinfo=UTC)})
        data_repo.store_bars(conn, ticker, [
            {"price_date": date(2026, 11, 11), "open": 30.8, "high": 31.0, "low": 30.6, "close": 30.9, "adj_close": 30.9,
             "volume": 1_000_000, "split_factor": 1.0},
            {"price_date": SESSION, "open": 31.0, "high": 31.5, "low": 30.9, "close": 31.2, "adj_close": 31.2,
             "volume": 1_200_000, "split_factor": 1.0},
        ], now=SEEN_AT, source="tencent")
        plan = plan_repo.insert_plan(conn, {
            "session": date(2026, 11, 10), "ticker": ticker, "origin": "host", "entry_type": "next_open",
            "entry_low": D("30.50"), "entry_high": D("31.50"), "stop": stop, "target1": D("36.00"), "initial_stop": stop,
            "atr": D("0.8"), "levels_source": "host", "max_hold_sessions": 20,
            "valid_from": date(2026, 11, 10), "valid_until": date(2026, 11, 17), "shares": None, "sizing": {},
            "warnings": [], "thesis": "补录的持仓", "invalidation": "", "counter": "", "refs": [],
            "agent_session": "seed", "status": "open", "kind": "adopted", "start_session": date(2026, 11, 10),
            "reviewed_through": date(2026, 11, 11),
            "confirmed_stop_order": stop if confirm else None,
        })
        if confirm:
            plan_repo.set_confirmed_quantity(conn, plan["id"], quantity)
        plan_repo.insert_event(conn, {"plan_id": plan["id"], "session": date(2026, 11, 10), "event": "adopted",
                                      "reason": "没有有效计划的买入，补录为已买入持仓", "before": {},
                                      "after": {"status": "open"}, "source": "host"})
    return plan["id"]


def _run_row():
    return {"run_id": "run-1", "session": SESSION, "market": {}, "dropped": [], "candidates": [], "coverage": {}}


def test_adopted_holding_is_in_brief_with_value_pnl_stop_check_review_item_and_exposure(two_markets_db):    # M19
    plan_id = _adopt(ticker=TICKER, quantity=D("1000"), cost=D("30.00"), stop=D("28.00"), confirm=True)
    with market.use("cn"), core_tx.read_only_tx() as conn:
        cfg = load_config()
        view = brief_view(conn, session=SESSION, cutoff_at=NOW, cfg=cfg, run=_run_row())
        review = agenda(conn, session=SESSION, cfg=cfg, cutoff_at=NOW)
    holding = next(h for h in view["holdings"] if h["ticker"] == TICKER)
    assert (holding["last_close"], holding["stop"], holding["stop_order_status"]) == (31.2, D("28.00"), "confirmed")
    assert holding["unrealized_pnl"] == pytest.approx(1200.0) and holding["pnl_pct"] == pytest.approx(0.04)
    assert holding["plan_id"] == plan_id and holding["kind"] == "adopted" and holding["suspended"] is False
    assert holding["next_action"]["kind"] == "hold" and holding["held_sessions"] == 2           # 11-11、11-12
    assert any(item["ticker"] == TICKER for item in review["holdings"])                          # 复查项
    assert view["account"]["exposure"]["pct"] == D("0.3083")     # 期初现金 100000、成本 30000：现金 70000 + 市值 31200 = 总资产 101200，31200 ÷ 101200
    assert view["account"]["cash"] == D("70000") and view["account"]["equity"] == D("101200")
    # the condition order is confirmed and matches the position: nothing to set, one unchanged order
    assert view["tomorrow"]["lines"] == ["没有变化的条件单：1 张"] and view["tomorrow"]["unchanged_stops"] == 1
    with market.use("cn"):
        text = render_brief(view, final=True)
    assert "- 600089.SH：继续持有，止损 28.00，浮动盈亏 1200.00（+4.0%），已持有 2 个交易日。" in text
    assert "## 明天开盘前\n- 没有变化的条件单：1 张" in text
    assert "持仓复查 600089.SH" in text                                                           # an open review item of the day


def test_adopted_holding_without_a_condition_order_is_listed_for_tomorrow(two_markets_db):
    _adopt(ticker=TICKER, quantity=D("1000"), cost=D("30.00"), stop=D("28.00"), confirm=False)
    with market.use("cn"), core_tx.read_only_tx() as conn:
        view = brief_view(conn, session=SESSION, cutoff_at=NOW, cfg=load_config(), run=_run_row())
    holding = next(h for h in view["holdings"] if h["ticker"] == TICKER)
    assert holding["stop_order_status"] == "none" and holding["next_action"]["text"] == "未确认条件单"
    assert view["tomorrow"]["lines"] == ["条件单 600089.SH 新设 止损 28.00 1000 股"]
    assert [row["kind"] for row in view["tomorrow"]["rows"]] == ["stop_set"] and view["tomorrow"]["unchanged_stops"] == 0
