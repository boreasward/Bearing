"""Chat-only tools: confirmed writes of cash flows, equity and trades with plan-line
progression (spec §6.5, §7.2, §8), voids and the watchlist (spec §10)."""

from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

import pytest

from investment_assistant.config import AssistantConfig
from investment_assistant.data import repo as data_repo
from investment_assistant.facts import collect as facts_collect
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.retrospect import records
from investment_assistant.facts.view import today_actions
from investment_assistant.toolsurface.dispatch import call
from investment_assistant.toolsurface.env import make_env

SESSION = date(2026, 11, 4)
NOW = datetime(2026, 11, 5, 3, 30, tzinfo=UTC)
TRADE = {
    "ticker": "AAPL",
    "side": "buy",
    "quantity": 10,
    "price": 100,
    "executed_at": "2026-11-05T14:00:00+00:00",
    "request_id": "t1",
}


def _bars(n=20, *, end=SESSION, close=100.0):
    days = [end - timedelta(days=i) for i in range(n)][::-1]
    return [
        {
            "price_date": d,
            "open": close,
            "high": close + 1,
            "low": close - 1,
            "close": close,
            "adj_close": close,
            "volume": 1000,
            "split_factor": 1.0,
        }
        for d in days
    ]


@pytest.fixture
def chat_env(v3_tx):
    facts_repo.insert_run(
        v3_tx,
        {
            "run_id": "run-1",
            "session": SESSION,
            "trigger": "scheduled",
            "status": "ok",
            "error": None,
            "market": {"label": "neutral"},
            "factors": {},
            "coverage": {},
            "holdings": [],
            "draft_md": "# 草稿",
            "started_at": NOW - timedelta(minutes=5),
            "finished_at": NOW,
        },
    )
    data_repo.store_bars(v3_tx, "AAPL", _bars(), now=NOW)
    v3_tx.commit()  # 事实已入库，写入工具的事务不应带走它
    return make_env(session=SESSION, mode="chat", agent_session="t-chat", cfg=AssistantConfig(), now=NOW)


def test_record_equity_and_trade_need_confirmation(chat_env, v3_tx):
    r = call(chat_env, "record_equity", {"equity": 50000, "request_id": "e1", "confirmed": False})["data"]
    assert r["write"] is False and "50000" in r["preview"]
    assert v3_tx.execute("SELECT count(*) FROM v3_equity").fetchone()[0] == 0  # 表里没有行
    row = call(chat_env, "record_equity", {"equity": 50000, "request_id": "e1", "confirmed": True})["data"]
    assert float(row["equity"]) == 50000.0
    call(chat_env, "record_equity", {"equity": 50000, "request_id": "e1", "confirmed": True})  # 重放仍一行
    assert v3_tx.execute("SELECT count(*) FROM v3_equity").fetchone()[0] == 1

    prev = call(chat_env, "record_trade", {**TRADE, "confirmed": False})["data"]
    assert prev["write"] is False and all(x in prev["preview"] for x in ("AAPL", "买入", "10", "100"))
    assert v3_tx.execute("SELECT count(*) FROM v3_trades").fetchone()[0] == 0
    done = call(chat_env, "record_trade", {**TRADE, "confirmed": True})["data"]
    assert float(done["trade"]["quantity"]) == 10.0 and done["trade"]["side"] == "buy"
    assert done["plan"] is not None and done["plan"]["kind"] == "adopted"  # 无计划买入 → 补录
    assert v3_tx.execute("SELECT count(*) FROM v3_trades").fetchone()[0] == 1
    # 卖出超过持仓 -> 'position_invalid' 且不写入
    assert call(
        chat_env,
        "record_trade",
        {
            "ticker": "AAPL",
            "side": "sell",
            "quantity": 20,
            "price": 100,
            "executed_at": "2026-11-05T15:00:00+00:00",
            "request_id": "t2",
            "confirmed": True,
        },
    )["error"].startswith("position_invalid")
    assert v3_tx.execute("SELECT count(*) FROM v3_trades").fetchone()[0] == 1
    # 全部卖出后原样重发：返回原行，不报 position_invalid，表里不多行
    sell = {
        "ticker": "AAPL",
        "side": "sell",
        "quantity": 10,
        "price": 105,
        "executed_at": "2026-11-05T15:00:00+00:00",
        "request_id": "s1",
        "confirmed": True,
    }
    sold = call(chat_env, "record_trade", sell)["data"]
    again = call(chat_env, "record_trade", sell)
    assert "error" not in again and again["data"]["trade"]["id"] == sold["trade"]["id"]
    assert v3_tx.execute("SELECT count(*) FROM v3_trades").fetchone()[0] == 2
    # equity <= 0、quantity <= 0、side 不是 buy / sell -> 'invalid_argument'
    assert call(chat_env, "record_equity", {"equity": 0, "request_id": "e2", "confirmed": True})["error"].startswith(
        "invalid_argument"
    )
    assert call(chat_env, "record_trade", {**TRADE, "request_id": "t3", "quantity": 0, "confirmed": True})[
        "error"
    ].startswith("invalid_argument")
    assert call(chat_env, "record_trade", {**TRADE, "request_id": "t4", "side": "hold", "confirmed": True})[
        "error"
    ].startswith("invalid_argument")
    # plan_id 指向不存在的计划 -> 'invalid_argument'
    assert call(chat_env, "record_trade", {**TRADE, "request_id": "t5", "plan_id": 999, "confirmed": True})[
        "error"
    ].startswith("invalid_argument")


def _plan(v3_tx, ticker="AAPL", **over):
    """直接插一份计划行，给 record_trade / stop 工具做关联对象。"""
    row = {
        "session": SESSION,
        "ticker": ticker,
        "origin": "chat",
        "entry_type": "zone_limit",
        "entry_low": D(99),
        "entry_high": D(101),
        "stop": D(96),
        "target1": D(108),
        "initial_stop": D(96),
        "atr": D(2),
        "levels_source": "host",
        "max_hold_sessions": 20,
        "valid_from": date(2026, 11, 5),
        "valid_until": date(2026, 11, 11),
        "shares": 10,
        "sizing": {},
        "warnings": [],
        "thesis": "论点",
        "invalidation": "作废条件",
        "counter": "",
        "refs": [],
        "agent_session": "seed",
        "status": "pending",
        "kind": "planned",
    }
    row.update(over)
    return plan_repo.insert_plan(v3_tx, row)


def _actions(chat_env, v3_tx):
    return today_actions(v3_tx, session=SESSION, cutoff_at=NOW, cfg=chat_env.cfg)


def _events(v3_tx, plan_id):
    return [row["event"] for row in plan_repo.events(v3_tx, plan_id)]


def test_record_trade_rejects_cross_ticker_plan_id(chat_env, v3_tx):
    """终审 M2：plan_id 属于别的股票时拒绝（plan_ticker_mismatch），不写成交也不推进计划。"""
    other = _plan(v3_tx, ticker="MSFT")
    v3_tx.commit()
    rejected = call(chat_env, "record_trade", {**TRADE, "plan_id": other["id"], "confirmed": True})
    assert rejected["error"].startswith("plan_ticker_mismatch")
    assert v3_tx.execute("SELECT count(*) FROM v3_trades").fetchone()[0] == 0
    untouched = plan_repo.plan(v3_tx, other["id"])
    assert untouched is not None and untouched["status"] == "pending"  # 计划不动
    # 同标的的计划照常关联
    ok = call(chat_env, "record_trade", {**TRADE, "plan_id": _plan(v3_tx)["id"], "confirmed": True})["data"]
    assert ok["trade"]["plan_id"] is not None and ok["plan"]["status"] == "open"


def test_buy_with_pending_plan_returns_stop_order_and_flow(chat_env, v3_tx):
    """A10：买入返回止损单指令；确认前有「未确认止损单」，确认后消失，上调后出现「需上调」。"""
    plan = _plan(v3_tx)
    v3_tx.commit()
    done = call(chat_env, "record_trade", {**TRADE, "plan_id": plan["id"], "confirmed": True})["data"]
    assert D(done["stop_order"]["price"]) == D(96) and D(done["stop_order"]["quantity"]) == D(10)
    assert done["plan"]["status"] == "open" and done["plan"]["start_session"] == "2026-11-05"
    assert _events(v3_tx, plan["id"]) == ["bought"]  # 价在区间内、10 股不多于计划：无偏离行
    assert any(a["ticker"] == "AAPL" and a["text"] == "未确认止损单" for a in _actions(chat_env, v3_tx))
    confirmed = call(
        chat_env, "confirm_stop_order", {"plan_id": plan["id"], "price": 96, "request_id": "so-1", "confirmed": True}
    )["data"]
    assert D(str(confirmed["plan"]["confirmed_stop_order"])) == D(96)
    assert not any(a["ticker"] == "AAPL" for a in _actions(chat_env, v3_tx))
    assert call(
        chat_env, "confirm_stop_order", {"plan_id": plan["id"], "price": 95, "request_id": "so-2", "confirmed": True}
    )["error"].startswith("stop_mismatch")
    raised = call(chat_env, "raise_stop", {"plan_id": plan["id"], "stop": 98, "request_id": "rs-1", "confirmed": True})[
        "data"
    ]
    assert D(str(raised["plan"]["stop"])) == D(98)
    texts = [a["text"] for a in _actions(chat_env, v3_tx) if a["ticker"] == "AAPL"]
    assert len(texts) == 1 and texts[0].startswith("止损单需上调至 98")
    assert "当前挂单 96" in texts[0]


def test_buy_with_open_plan_records_added_and_deviations(chat_env, v3_tx):
    plan = _plan(v3_tx)  # pending：第一笔买入推进到 open 并记偏离
    v3_tx.commit()
    # 成交价在区间外、股数多于计划 → bought 后各记一条 deviation
    done = call(
        chat_env,
        "record_trade",
        {**TRADE, "plan_id": plan["id"], "quantity": 20, "price": 105, "request_id": "t-dev", "confirmed": True},
    )["data"]
    assert done["plan"]["status"] == "open" and D(done["plan"]["stop"]) == D(96)
    events = _events(v3_tx, plan["id"])
    assert events == ["bought", "deviation", "deviation"]
    reasons = [row["reason"] for row in plan_repo.events(v3_tx, plan["id"]) if row["event"] == "deviation"]
    assert any("不在入场区间" in text for text in reasons)
    assert any("多于计划" in text for text in reasons)
    # 再买一笔：加仓，只记 added
    again = call(chat_env, "record_trade", {**TRADE, "plan_id": plan["id"], "request_id": "t-add", "confirmed": True})[
        "data"
    ]
    assert _events(v3_tx, plan["id"]) == ["bought", "deviation", "deviation", "added"]
    assert D(again["stop_order"]["quantity"]) == D(30)


def test_buy_without_plan_creates_adopted_plan(chat_env, v3_tx):
    """A11：无计划买入补录为 adopted；有日线按规则价位，缺日线四空并提示。"""
    done = call(chat_env, "record_trade", {**TRADE, "confirmed": True})["data"]
    plan = done["plan"]
    assert plan["kind"] == "adopted" and plan["status"] == "open" and plan["origin"] == "host"
    assert D(str(plan["stop"])) == D(96) and D(str(plan["entry_low"])) == D(99)
    assert plan["thesis"] == "补录持仓，没有入场论点" and plan["start_session"] == SESSION.isoformat()
    assert "max_hold_sessions" not in plan
    assert _events(v3_tx, plan["id"]) == ["adopted"]
    assert D(done["stop_order"]["price"]) == D(96)
    bare = call(
        chat_env,
        "record_trade",
        {
            "ticker": "ORCL",
            "side": "buy",
            "quantity": 5,
            "price": 70,
            "executed_at": TRADE["executed_at"],
            "request_id": "t-orcl",
            "confirmed": True,
        },
    )["data"]
    assert bare["plan"]["stop"] is None and bare["stop_order"] is None
    assert _events(v3_tx, bare["plan"]["id"]) == ["adopted"]
    assert any(a["ticker"] == "ORCL" and a["text"] == "缺日线，未能给出止损" for a in _actions(chat_env, v3_tx))


def test_adopted_plan_keeps_opening_buy_in_retrospect(chat_env, v3_tx):
    """F1 后续（回归）：无计划买入自动补录——补录事件带上开仓成交的 request_id，
    卖出平仓后复盘行保留开仓价与股数；修复前 adopted 事件 refs 为空、成交又没有
    plan_id，开仓买入两头都对不上号，复盘行 first_buy 丢成 None。"""
    bought = call(chat_env, "record_trade", {**TRADE, "confirmed": True})["data"]
    assert bought["plan"]["kind"] == "adopted"
    assert plan_repo.events(v3_tx, bought["plan"]["id"])[0]["refs"] == [TRADE["request_id"]]
    sold = call(
        chat_env,
        "record_trade",
        {
            "ticker": "AAPL",
            "side": "sell",
            "quantity": 10,
            "price": 105,
            "executed_at": "2026-11-05T15:00:00+00:00",
            "request_id": "s-adopt",
            "confirmed": True,
        },
    )["data"]
    assert sold["plan"]["status"] == "closed"
    v3_tx.commit()

    row = records(v3_tx, session=SESSION, cutoff_at=NOW, cfg=AssistantConfig())[0]

    assert row["kind"] == "adopted" and row["status"] == "closed"
    assert row["actual"]["first_buy"]["price"] == D(100)
    assert row["actual"]["first_buy"]["quantity"] == D(10)  # 股数去尾零（M2）
    assert row["actual"]["last_sell"]["price"] == D(105)
    assert row["actual"]["quantity"] == D(10)


def test_raise_stop_only_upward_and_below_close(chat_env, v3_tx):
    """A4：对话里把止损调低被拒；高于最新收盘也被拒。"""
    plan = _plan(v3_tx, status="open", start_session=SESSION, confirmed_stop_order=D(96))
    v3_tx.commit()
    assert call(chat_env, "raise_stop", {"plan_id": plan["id"], "stop": 90, "request_id": "rs-lo", "confirmed": True})[
        "error"
    ].startswith("stop_not_higher")
    assert call(chat_env, "raise_stop", {"plan_id": plan["id"], "stop": 96, "request_id": "rs-eq", "confirmed": True})[
        "error"
    ].startswith("stop_not_higher")
    assert call(chat_env, "raise_stop", {"plan_id": plan["id"], "stop": 105, "request_id": "rs-hi", "confirmed": True})[
        "error"
    ].startswith("stop_above_close")


def test_sell_all_closes_plan_and_clears_actions(chat_env, v3_tx):
    """A6 后半：卖完后计划 closed、带平仓结果，今日操作里消失。"""
    plan = _plan(v3_tx)
    v3_tx.commit()
    call(chat_env, "record_trade", {**TRADE, "plan_id": plan["id"], "confirmed": True})
    sold = call(
        chat_env,
        "record_trade",
        {
            "ticker": "AAPL",
            "side": "sell",
            "quantity": 10,
            "price": 105,
            "executed_at": "2026-11-05T15:00:00+00:00",
            "request_id": "s-all",
            "confirmed": True,
        },
    )["data"]
    assert sold["plan"]["status"] == "closed" and sold["plan"]["ended_session"] == SESSION.isoformat()
    assert D(str(sold["outcome"]["realized_pnl"])) == D(50)
    assert sold["outcome"]["exit_reason"] == "manual" and sold["outcome"]["entry_in_zone"] is True
    assert _events(v3_tx, plan["id"]) == ["bought", "sold", "closed"]
    assert not any(a["ticker"] == "AAPL" for a in _actions(chat_env, v3_tx))


def test_chat_writes_preview_before_confirming(chat_env, v3_tx):
    """A19：记出入金、对账、取消计划、作废、关注列表增删都先复述。"""
    plan = _plan(v3_tx)
    trade = facts_repo.insert_trade(
        v3_tx,
        {"request_id": "pv-1", "ticker": "AAPL", "side": "buy", "quantity": 10, "price": D(100), "executed_at": NOW},
    )
    flow = plan_repo.insert_cash_flow(
        v3_tx, {"request_id": "pv-2", "kind": "deposit", "amount": D(500), "effective_at": NOW, "note": ""}
    )
    v3_tx.commit()
    previews = [
        ("record_cash_flow", {"kind": "deposit", "amount": 2000, "request_id": "cf-1", "confirmed": False}),
        ("record_equity", {"equity": 50000, "request_id": "e-1", "confirmed": False}),
        ("cancel_plan", {"plan_id": plan["id"], "request_id": "c-1", "confirmed": False}),
        ("void_record", {"kind": "trade", "target_id": trade["id"], "request_id": "v-1", "confirmed": False}),
        ("watchlist_add", {"ticker": "NFLX", "request_id": "w-1", "confirmed": False, "thesis": "观察"}),
        ("watchlist_remove", {"ticker": "NFLX", "request_id": "w-2", "confirmed": False}),
    ]
    for tool, args in previews:
        result = call(chat_env, tool, args)["data"]
        assert result["write"] is False and result["preview"], (tool, result)
    counts = {
        table: v3_tx.execute(f"SELECT count(*) FROM {table}").fetchone()[0]
        for table in ("v3_cash_flows", "v3_equity", "v3_voids", "watchlist_items")
    }
    assert counts == {"v3_cash_flows": 1, "v3_equity": 0, "v3_voids": 0, "watchlist_items": 0}
    assert flow["id"] == 1
    untouched = plan_repo.plan(v3_tx, plan["id"])
    assert untouched is not None and untouched["status"] == "pending"  # 取消没有发生


def test_void_buy_that_breaks_fifo_is_rejected(chat_env, v3_tx):
    """Review Focus 3：作废买入后剩余卖出超仓 → position_invalid，不写作废行。"""
    first = facts_repo.insert_trade(
        v3_tx,
        {"request_id": "f-1", "ticker": "AAPL", "side": "buy", "quantity": 10, "price": D(100), "executed_at": NOW},
    )
    facts_repo.insert_trade(
        v3_tx,
        {"request_id": "f-2", "ticker": "AAPL", "side": "buy", "quantity": 10, "price": D(100), "executed_at": NOW},
    )
    facts_repo.insert_trade(
        v3_tx,
        {"request_id": "f-3", "ticker": "AAPL", "side": "sell", "quantity": 15, "price": D(100), "executed_at": NOW},
    )
    v3_tx.commit()
    rejected = call(
        chat_env, "void_record", {"kind": "trade", "target_id": first["id"], "request_id": "v-fifo", "confirmed": True}
    )
    assert rejected["error"].startswith("position_invalid")
    assert v3_tx.execute("SELECT count(*) FROM v3_voids").fetchone()[0] == 0
    after = facts_repo.trade(v3_tx, first["id"])
    assert after is not None and after["voided_at"] is None


def test_void_buy_cancels_plan_and_restores_cash(chat_env, v3_tx):
    """A19：作废唯一买入 → 计划 cancelled（成交作废），账本现金复原。"""
    call(chat_env, "record_cash_flow", {"kind": "opening", "amount": 10000, "request_id": "o-1", "confirmed": True})
    plan = _plan(v3_tx)
    v3_tx.commit()
    done = call(chat_env, "record_trade", {**TRADE, "plan_id": plan["id"], "confirmed": True})["data"]
    account = call(chat_env, "get_account", {})["data"]
    assert D(str(account["ledger"]["cash"])) == D(9000)  # 10000 − 10×100
    voided = call(
        chat_env,
        "void_record",
        {"kind": "trade", "target_id": done["trade"]["id"], "request_id": "v-2", "confirmed": True},
    )["data"]
    assert voided["plan"]["status"] == "cancelled" and voided["plan"]["end_reason"] == "成交作废"
    assert _events(v3_tx, plan["id"]) == ["bought", "cancelled"]
    restored = call(chat_env, "get_account", {})["data"]
    assert D(str(restored["ledger"]["cash"])) == D(10000)
    # 同一 request_id 重发：幂等返回原作废行，不再重复处理；换一个 request_id 才报 already_voided
    replay = call(
        chat_env,
        "void_record",
        {"kind": "trade", "target_id": done["trade"]["id"], "request_id": "v-2", "confirmed": True},
    )["data"]
    assert replay["replay"] is True and replay["void"]["id"] == voided["void"]["id"]
    assert v3_tx.execute("SELECT count(*) FROM v3_voids").fetchone()[0] == 1
    assert call(
        chat_env,
        "void_record",
        {"kind": "trade", "target_id": done["trade"]["id"], "request_id": "v-9", "confirmed": True},
    )["error"].startswith("already_voided")


def test_record_cash_flow_kinds_and_opening_once(chat_env, v3_tx):
    assert call(chat_env, "record_cash_flow", {"kind": "bonus", "amount": 1, "request_id": "k-0", "confirmed": True})[
        "error"
    ].startswith("invalid_kind")
    assert call(chat_env, "record_cash_flow", {"kind": "deposit", "amount": 0, "request_id": "k-1", "confirmed": True})[
        "error"
    ].startswith("invalid_argument")
    opening = call(
        chat_env, "record_cash_flow", {"kind": "opening", "amount": 10000, "request_id": "o-1", "confirmed": True}
    )["data"]
    assert opening["kind"] == "opening" and D(str(opening["amount"])) == D(10000)
    assert call(chat_env, "record_cash_flow", {"kind": "opening", "amount": 1, "request_id": "o-2", "confirmed": True})[
        "error"
    ].startswith("opening_exists")
    assert (
        call(chat_env, "record_cash_flow", {"kind": "deposit", "amount": 2000, "request_id": "o-3", "confirmed": True})[
            "data"
        ]["kind"]
        == "deposit"
    )
    voided = call(
        chat_env,
        "void_record",
        {"kind": "cash_flow", "target_id": opening["id"], "request_id": "v-3", "confirmed": True},
    )["data"]
    assert voided["void"]["target_id"] == opening["id"]
    again = call(
        chat_env, "record_cash_flow", {"kind": "opening", "amount": 5000, "request_id": "o-4", "confirmed": True}
    )["data"]
    assert again["kind"] == "opening"  # 作废旧的之后可以重记


def test_record_equity_returns_reconciliation(chat_env, v3_tx):
    empty = call(chat_env, "record_equity", {"equity": 50000, "request_id": "e-1", "confirmed": True})["data"]
    assert empty["reconciliation"]["computed"] is None and empty["reconciliation"]["difference"] is None
    call(chat_env, "record_cash_flow", {"kind": "opening", "amount": 50000, "request_id": "o-1", "confirmed": True})
    again = call(chat_env, "record_equity", {"equity": 50100, "request_id": "e-2", "confirmed": True})["data"]
    assert D(again["reconciliation"]["computed"]) == D(50000)
    assert D(again["reconciliation"]["difference"]) == D(100)


def test_cancel_plan_only_pending_and_idempotent(chat_env, v3_tx):
    pending = _plan(v3_tx)
    opened = _plan(v3_tx, ticker="MSFT", status="open", start_session=SESSION)
    v3_tx.commit()
    assert call(chat_env, "cancel_plan", {"plan_id": opened["id"], "request_id": "c-0", "confirmed": True})[
        "error"
    ].startswith("not_pending")
    cancelled = call(
        chat_env, "cancel_plan", {"plan_id": pending["id"], "request_id": "c-1", "confirmed": True, "reason": "不做了"}
    )["data"]
    assert cancelled["plan"]["status"] == "cancelled" and cancelled["plan"]["end_reason"] == "不做了"
    assert _events(v3_tx, pending["id"]) == ["cancelled"]
    event = plan_repo.events(v3_tx, pending["id"])[0]
    assert event["source"] == "user" and "c-1" in event["refs"]
    replay = call(chat_env, "cancel_plan", {"plan_id": pending["id"], "request_id": "c-1", "confirmed": True})["data"]
    assert replay["replay"] is True and _events(v3_tx, pending["id"]) == ["cancelled"]


def test_watchlist_add_and_remove(chat_env, v3_tx):
    added = call(
        chat_env, "watchlist_add", {"ticker": "NFLX", "request_id": "w-1", "confirmed": True, "thesis": "观察流媒体"}
    )["data"]
    assert added["item"]["ticker"] == "NFLX" and added["item"]["status"] == "active"
    assert v3_tx.execute("SELECT count(*) FROM watchlist_items WHERE ticker = 'NFLX'").fetchone()[0] == 1
    # 重放同一次添加：幂等，返回同样的成功形状，仍只有一行
    again = call(
        chat_env, "watchlist_add", {"ticker": "NFLX", "request_id": "w-1b", "confirmed": True, "thesis": "观察流媒体"}
    )["data"]
    assert again["item"]["ticker"] == "NFLX" and again["item"]["status"] == "active"
    assert v3_tx.execute("SELECT count(*) FROM watchlist_items").fetchone()[0] == 1
    removed = call(chat_env, "watchlist_remove", {"ticker": "nflx", "request_id": "w-2", "confirmed": True})["data"]
    assert removed["ticker"] == "NFLX" and removed["deleted"] is True
    assert v3_tx.execute("SELECT count(*) FROM watchlist_items").fetchone()[0] == 0
    # 再删一次：不再报错，如实返回 deleted: False
    twice = call(chat_env, "watchlist_remove", {"ticker": "NFLX", "request_id": "w-3", "confirmed": True})["data"]
    assert twice["ticker"] == "NFLX" and twice["deleted"] is False


def test_ensure_data_calls_collect_extra(chat_env, monkeypatch):
    seen = []

    def fake_collect_extra(tickers, *, session, now, run_id, trigger, cfg, families, deps=None):
        seen.append({"tickers": tickers, "session": session, "trigger": trigger, "families": families})
        return [{"family": "bars", "status": "ok", "target_count": 1, "ok_count": 1, "failures": [], "detail": {}}]

    monkeypatch.setattr(facts_collect, "collect_extra", fake_collect_extra)
    r = call(chat_env, "ensure_data", {"ticker": "NFLX"})["data"]
    assert len(seen) == 1 and seen[0]["tickers"] == ["NFLX"]
    assert seen[0]["families"] == ("bars", "news", "sec_filings", "earnings", "fundamentals")
    assert seen[0]["trigger"] == "manual_family" and seen[0]["session"] == SESSION
    assert r["families"] == {"bars": {"total": 1, "ok": 1, "missing": [], "skipped": None}}
    assert r["lines"] == ["日线：1/1"]
    # 非美股代码 -> 'invalid_ticker'，collect_extra 不被调用
    assert call(chat_env, "ensure_data", {"ticker": "600519.SH"})["error"].startswith("invalid_ticker")
    assert len(seen) == 1


# ---- v3.5：卖出冲抵目标位指令、补录持仓的三个目标位、部分卖出的止损单数量、买入后超出仓位上限 ----
# 参考场景同 seed_support.seed_c4：AAA 301 股（成本 39.50，收盘 40）、CCC 1000 股（补录），账户 100160.50。


def _seed_env():
    import seed_support as seed

    return make_env(session=seed.SESSION, mode="chat", agent_session="t-seed-chat", cfg=seed.CFG, now=seed.NOW)


def _sell(env, ticker, quantity, request_id, *, price=40, day="2026-11-05"):
    return call(
        env,
        "record_trade",
        {
            "ticker": ticker,
            "side": "sell",
            "quantity": quantity,
            "price": price,
            "executed_at": f"{day}T15:00:00+00:00",
            "request_id": request_id,
            "confirmed": True,
        },
    )


def _target_instructed(v3_tx, quantity=3):
    """10 股的持仓，已过第一目标位，下次开盘卖 ``quantity`` 股。"""
    import seed_support as seed

    seed.seed_run(v3_tx)
    seed.seed_opening(v3_tx)
    held = seed.add_holding(v3_tx, "AAA", 10, "40", 40.0, stage=1)
    plan_repo.update_plan(v3_tx, held["id"], sell_instruction="target", sell_quantity=D(quantity))
    v3_tx.commit()
    return held


def _instruction(conn, plan_id):
    plan = plan_repo.plan(conn, plan_id)
    return plan["sell_instruction"], plan["sell_quantity"]


def test_recorded_sell_offsets_a_target_instruction(v3_tx):
    """指令卖 3 股：记一笔卖 2 股 → 还剩 1 股；再卖 1 股 → 指令清空，计划仍在持有。"""
    held = _target_instructed(v3_tx, 3)
    env = _seed_env()

    first = _sell(env, "AAA", 2, "ts-1")["data"]
    assert first["plan"]["sell_instruction"] == "target" and D(first["plan"]["sell_quantity"]) == D(1)
    assert D(plan_repo.plan(v3_tx, held["id"])["sell_quantity"]) == D(1)

    second = _sell(env, "AAA", 1, "ts-2")["data"]
    assert (second["plan"]["sell_instruction"], second["plan"]["sell_quantity"]) == (None, None)
    assert second["plan"]["status"] == "open" and second["outcome"] is None
    assert _instruction(v3_tx, held["id"]) == (None, None)


def test_selling_more_than_instructed_clears_the_instruction(v3_tx):
    held = _target_instructed(v3_tx, 3)

    done = _sell(_seed_env(), "AAA", 5, "ts-3")["data"]

    assert done["plan"]["status"] == "open" and _instruction(v3_tx, held["id"]) == (None, None)  # 不留负数


def test_selling_everything_closes_the_plan_and_keeps_the_instruction_record(v3_tx):
    held = _target_instructed(v3_tx, 3)

    done = _sell(_seed_env(), "AAA", 10, "ts-4")["data"]

    assert done["plan"]["status"] == "closed" and done["outcome"]["exit_reason"] == "manual"
    assert plan_repo.plan(v3_tx, held["id"])["status"] == "closed"


def test_adopt_sets_stop_and_three_targets(chat_env, v3_tx):
    """补录持仓：止损取收盘下方 2 ATR，三个目标位按同一套规则、「风险」取成交均价到止损的距离。"""
    plan = call(chat_env, "record_trade", {**TRADE, "confirmed": True})["data"]["plan"]

    assert plan["kind"] == "adopted" and D(str(plan["stop"])) == D(96) and D(str(plan["atr"])) == D(2)
    assert [D(str(plan[key])) for key in ("target1", "target2", "target3")] == [D(108), D(112), D(116)]
    assert plan["target_sources"] == ["风险的 2 倍", "风险的 3 倍", "风险的 4 倍"] and plan["stage"] == 0
    assert plan["signal_kinds"] is None and plan["sell_instruction"] is None
    assert D(str(plan["entry_high"])) < D(str(plan["target1"]))


def test_adopt_with_a_cost_far_below_the_close_measures_targets_from_the_close(chat_env, v3_tx):
    """成交价（80）远低于收盘（100）：目标位从收盘量起（风险 = 收盘到自动止损 96 的 4），三个目标位都在现价之上，
    第一目标位也高于止损；入场带原样，库约束成立，买入照常记下。"""
    done = call(chat_env, "record_trade", {**TRADE, "price": 80, "confirmed": True})["data"]

    plan = done["plan"]
    assert D(str(plan["stop"])) == D(96)
    assert [D(str(plan[key])) for key in ("target1", "target2", "target3")] == [D(108), D(112), D(116)]
    assert D(str(plan["target1"])) > D(100) and D(str(plan["target1"])) > D(str(plan["stop"]))
    assert (D(str(plan["entry_low"])), D(str(plan["entry_high"]))) == (D(99), D(101))


def test_partial_sell_marks_stop_quantity_stale(v3_tx):
    """已确认过止损单的持仓部分卖出 → stop_quantity_stale 为真、事件原因逐字、返回 stop_order_quantity；
    再次确认挂单后清除；止损价不变；没确认过止损单则不标。"""
    import seed_support as seed

    seed.seed_c4(v3_tx)
    confirmed = seed.add_holding(v3_tx, "STP", 100, "40", 40.0, confirmed_stop_order=D(36))
    v3_tx.commit()
    env = _seed_env()

    unconfirmed = _sell(env, "AAA", 100, "ps-0")["data"]  # AAA 没确认过止损单
    assert unconfirmed["plan"]["stop_quantity_stale"] is False and unconfirmed["stop_order_quantity"] is None

    sold = _sell(env, "STP", 40, "ps-1")["data"]

    assert sold["plan"]["stop_quantity_stale"] is True and D(sold["stop_order_quantity"]) == D(60)
    event = [e for e in plan_repo.events(v3_tx, confirmed["id"]) if e["event"] == "stop_quantity_stale"][0]
    assert event["reason"] == "止损单数量需改为 60 股" and event["source"] == "user"
    assert event["refs"] == ["ps-1"]
    assert plan_repo.plan(v3_tx, confirmed["id"])["stop"] == confirmed["stop"]  # 止损价不变
    rows = today_actions(v3_tx, session=seed.SESSION, cutoff_at=seed.NOW, cfg=seed.CFG)
    stale = next(row for row in rows if row["ticker"] == "STP")
    assert stale["kind"] == "stop_order" and stale["text"] == "止损单数量需改为 60 股"

    again = call(
        env, "confirm_stop_order", {"plan_id": confirmed["id"], "price": 36, "request_id": "ps-c", "confirmed": True}
    )
    assert again["data"]["plan"]["stop_quantity_stale"] is False
    assert again["data"]["event"]["reason"] == "已确认挂单，价位 36，数量 60 股"
    rows = today_actions(v3_tx, session=seed.SESSION, cutoff_at=seed.NOW, cfg=seed.CFG)
    assert "STP" not in [row["ticker"] for row in rows]


def test_buy_over_cap_records_deviation(v3_tx):
    """买入后仓位占比 85% 高于上限 80% → 成交照记，记一行 deviation（原因逐字、after 带占比与上限），
    返回 over_cap；复盘出现 over_cap 标签；没越线的买入 over_cap 为空。"""
    import seed_support as seed

    seed.seed_run(v3_tx)
    seed.seed_opening(v3_tx)
    for ticker in ("BBB", "EEE"):
        data_repo.store_bars(v3_tx, ticker, seed.bars(close=50.0), now=seed.NOW)
    plan_b = plan_repo.insert_plan(
        v3_tx,
        seed.plan_row("BBB", valid_until=date(2026, 11, 20), entry_low=D(49), entry_high=D(51), stop=D(46),
                      initial_stop=D(46), target1=D(58)),
    )  # fmt: skip
    v3_tx.commit()
    env = _seed_env()

    bought = call(
        env,
        "record_trade",
        {"ticker": "BBB", "side": "buy", "quantity": 1700, "price": 50, "executed_at": "2026-11-04T15:00:00+00:00",
         "request_id": "oc-1", "confirmed": True},
    )["data"]  # fmt: skip

    assert bought["trade"]["quantity"] == "1700.000000" and bought["plan"]["status"] == "open"
    assert D(bought["over_cap"]["pct"]) == D("0.85") and D(bought["over_cap"]["cap"]) == D("0.8")
    deviations = [e for e in plan_repo.events(v3_tx, plan_b["id"]) if e["event"] == "deviation"]
    assert [e["reason"] for e in deviations] == ["买入后仓位占比 85.0%，高于上限 80%"]
    assert D(deviations[0]["after"]["exposure_pct"]) == D("0.85") and D(deviations[0]["after"]["cap"]) == D("0.8")
    assert deviations[0]["source"] == "user" and deviations[0]["refs"] == ["oc-1"]

    sold = _sell(env, "BBB", 1700, "oc-2", price=50, day="2026-11-05")["data"]
    assert sold["plan"]["status"] == "closed"
    record = next(
        row
        for row in records(v3_tx, session=seed.SESSION, cutoff_at=seed.NOW, cfg=seed.CFG)
        if row["plan_id"] == plan_b["id"]
    )
    assert "over_cap" in [tag["code"] for tag in record["tags"]]

    small = call(
        env,
        "record_trade",
        {"ticker": "EEE", "side": "buy", "quantity": 10, "price": 50, "executed_at": "2026-11-05T15:00:00+00:00",
         "request_id": "oc-3", "confirmed": True},
    )["data"]  # fmt: skip
    assert small["over_cap"] is None and small["stop_order_quantity"] is None
