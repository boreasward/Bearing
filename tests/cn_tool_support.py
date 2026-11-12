"""Seeds and the call-everything helper for the A-share tool-surface tests.

Everything runs against the ``two_markets_db`` schemas: the A-share one is reached through ``market.use("cn")``. The
rows are the smallest set that lets all 38 chat tools answer: a run with candidates, a held stock with an open plan,
a pending plan, announcements and fundamentals. The data sources are never reached: ``ensure_data`` is given a
collection stub and the fundamentals go in through an injected source."""

from __future__ import annotations

import json
from contextlib import contextmanager
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import investment_assistant.core.market as market
import investment_assistant.core.tx as core_tx
from investment_assistant.config import AssistantConfig
from investment_assistant.data import registry
from investment_assistant.data import repo as data_repo
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.data.adapters import cn_fundamentals
from investment_assistant.facts import collect as facts_collect
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.toolsurface.dispatch import call, tool_defs
from investment_assistant.toolsurface.env import make_env

ROOT = Path(__file__).resolve().parents[1]
SESSION = date(2026, 11, 12)  # 周四
NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)  # 北京 19:00
FAR = datetime(2100, 1, 1, tzinfo=UTC)  # tool cutoff: announcements are indexed by the wall clock, not by ``NOW``
HELD = "600089.SH"
OTHER = "601318.SH"
PENDING = "600036.SH"
BENCH = "000300.SH"

US_RUN_MARKET = {
    "calc_version": "regime-v3",
    "label": "neutral",
    "regime_tier": "neutral",
    "breadth": {"tickers": 100, "pct_50": 0.5},
    "spy_ret20": 0.011,
    "etf_table": [{"etf": "XLK", "ret20": 0.02, "rs20": 0.01, "rs60": None, "state": "mixed"}],
    "macro": {
        "T10Y2Y": {"value": 0.4, "obs_date": "2026-11-11"},
        "BAMLH0A0HYM2": {"value": 3.1, "obs_date": "2026-11-11"},
    },
}
CN_RUN_MARKET = {
    "calc_version": "regime-v3",
    "label": "neutral",
    "regime_tier": "neutral",
    "breadth": {"tickers": 247, "pct_50": 0.55},
    "benchmark_ret20": 0.012,
    "etf_table": [{"etf": "510300.SH", "ret20": 0.012, "rs20": 0.0, "rs60": None, "state": "mixed"}],
    "macro": {"CN10Y2Y": {"value": 0.35, "obs_date": "2026-11-11", "change": 0.02, "change_from": "2026-10-13"}},
}
STATEMENTS = {
    "income": [
        {"report_date": "2026-03-31", "notice_date": "2026-04-28", "report_type": "一季报", "revenue": "100",
         "net_income": "12"},
        {"report_date": "2026-06-30", "notice_date": "2026-08-28", "report_type": "中报", "revenue": "230",
         "net_income": "30"},
        {"report_date": "2026-09-30", "notice_date": "2026-10-29", "report_type": "三季报", "revenue": "390",
         "net_income": "50"},
    ],
    "balance": [{"report_date": "2026-09-30", "notice_date": "2026-10-29", "report_type": "三季报", "assets": "1000"}],
    "cashflow": [],
    "source_url": "https://example.test/stm/600089",
    "source_hash": "a" * 64,
}


def bars(n: int = 30, *, end: date = SESSION, close: float = 28.0) -> list[dict]:
    """n consecutive calendar days of flat bars ending at ``end``; the range is 2 so ATR 14 is 2."""
    days = [end - timedelta(days=i) for i in range(n)][::-1]
    return [{"price_date": d, "open": close, "high": close + 1, "low": close - 1, "close": close, "adj_close": close,
             "volume": 100000, "split_factor": 1.0} for d in days]


def run_row(market_record: dict, *, session: date = SESSION, run_id: str = "run-1") -> dict:
    return {"run_id": run_id, "session": session, "trigger": "scheduled", "status": "ok", "error": None,
            "market": market_record, "factors": {}, "coverage": {}, "holdings": [], "dropped": [], "draft_md": "# 草稿",
            "started_at": NOW - timedelta(minutes=5), "finished_at": NOW}


def candidate(ticker: str, rank: int) -> dict:
    return {"ticker": ticker, "rank": rank, "screen_group": "trigger", "trigger_rules": ["pullback"], "rs": 1.5,
            "atr_pct": 2.0, "setup_tier": "favorable", "industry": "电力设备", "industry_tier": "favorable",
            "reason": f"{ticker} 的理由行"}


def plan_row(ticker: str, **over) -> dict:
    row = {"session": SESSION, "ticker": ticker, "origin": "chat", "entry_type": "zone_limit",
           "entry_low": D("27.00"), "entry_high": D("28.50"), "stop": D("25.00"), "target1": D("33.00"),
           "initial_stop": D("25.00"), "atr": D("2"), "levels_source": "host", "max_hold_sessions": 20,
           "valid_from": SESSION, "valid_until": date(2026, 11, 18), "shares": 1000, "sizing": {}, "warnings": [],
           "thesis": "论点", "invalidation": "作废条件", "counter": "", "refs": [], "agent_session": "seed",
           "status": "pending", "kind": "planned"}
    row.update(over)
    return row


def seed_holding(conn, ticker: str, *, quantity: int, stop: str, close: float = 28.0) -> dict:
    """One held stock: a buy, an open plan whose stop is ``stop``, and bars. Returns the plan row."""
    data_repo.store_bars(conn, ticker, bars(close=close), now=NOW)
    facts_repo.insert_trade(conn, {"request_id": f"t-{ticker}", "ticker": ticker, "side": "buy",
                                   "quantity": D(quantity), "price": D("27.50"),
                                   "executed_at": datetime(2026, 11, 10, 6, tzinfo=UTC)})
    return plan_repo.insert_plan(conn, plan_row(ticker, status="open", stop=D(stop), initial_stop=D(stop),
                                                start_session=date(2026, 11, 10), shares=quantity,
                                                valid_from=date(2026, 11, 10)))


def seed_account(conn, amount: int = 100000) -> None:
    plan_repo.insert_cash_flow(conn, {"request_id": "seed-opening", "kind": "opening", "amount": D(amount),
                                      "effective_at": datetime(2026, 10, 1, 14, tzinfo=UTC), "note": ""})


def seed_run(conn, market_record: dict, tickers: tuple[str, ...] = (HELD, OTHER), benchmark: str = BENCH) -> None:
    facts_repo.insert_run(conn, run_row(market_record))
    facts_repo.insert_candidates(conn, "run-1", [candidate(t, i + 1) for i, t in enumerate(tickers)])
    for ticker in (*tickers, benchmark):
        data_repo.store_bars(conn, ticker, bars(), now=NOW)


def create_observation_tables(conn) -> None:
    """``WORKBENCH_MIGRATIONS`` stops short of 014, which creates the table the fundamentals are read from."""
    conn.execute((ROOT / "migrations" / "014_us_research.sql").read_text(encoding="utf-8"))


def seed_fundamentals(ticker: str = HELD) -> None:
    """Store the statements through the real adapter with an injected source (no network)."""
    source = SimpleNamespace(fetch_statements=lambda t, **kw: STATEMENTS)
    deps = AdapterDeps(transaction=core_tx._tx, sources={"eastmoney": source}, sleep=lambda s: None)
    registry.run_adapter(cn_fundamentals.ADAPTER, [ticker], scope="daily", trigger="test", run_id=None,
                         session=SESSION, now=NOW, deps=deps, features={"backup_sources": True})


def seed_announcement(conn, ticker: str, **over) -> None:
    entry = {"ticker": ticker, "ann_key": "a-1", "title": "2026 年三季度报告", "category": "定期报告",
             "announced_on": date(2026, 10, 30), "url": "https://static.cninfo.com.cn/x.pdf", "source": "cninfo"}
    data_repo.store_announcements(conn, [{**entry, **over}], now=NOW - timedelta(days=1))


def cn_env(*, mode: str = "chat", agent: str = "cn-test", session: date = SESSION):
    return make_env(session=session, now=FAR, cfg=AssistantConfig(), mode=mode, agent_session=agent)


@contextmanager
def no_collection():
    """``ensure_data`` collects through the data adapters (the network); the tests only need its envelope."""
    with patch.object(facts_collect, "collect_extra", lambda *args, **kwargs: []):
        yield


def seed_all() -> dict:
    """Everything ``call_all`` needs, committed in the current market's tables; returns the ids it created."""
    with core_tx._tx() as conn:
        create_observation_tables(conn)
        seed_run(conn, CN_RUN_MARKET)
        seed_account(conn)
        holding = seed_holding(conn, HELD, quantity=1000, stop="25.00")
        data_repo.store_bars(conn, PENDING, bars(), now=NOW)
        pending = plan_repo.insert_plan(conn, plan_row(PENDING, session=SESSION - timedelta(days=1),
                                                       valid_from=SESSION))
        seed_announcement(conn, HELD)
    seed_fundamentals()
    return {"holding": holding["id"], "pending": pending["id"]}


def call_all() -> dict[str, dict]:
    """Each of the 38 chat tools once with the smallest valid arguments (the table follows
    ``scripts/dev/export_tool_fixtures.py``, with A-share codes), in the A-share market. Returns name -> envelope."""
    with market.use("cn"):
        ids = seed_all()
        env = cn_env(agent="cn-all")
        results: dict[str, dict] = {}

        def capture(name: str, **args) -> dict:
            assert name not in results, name
            results[name] = call(env, name, args)
            return results[name]

        ref = capture("get_market")["ref"]
        for name in ("get_candidates", "get_coverage", "get_positions", "get_plans", "get_account", "get_agenda",
                     "get_concept", "get_research"):
            capture(name)
        for name in ("get_price_bars", "get_indicators", "get_news", "get_filings", "get_earnings",
                     "get_fundamentals"):
            capture(name, ticker=HELD)
        capture("compute_plan_levels", ticker=HELD)
        capture("save_verdict", ticker=OTHER, verdict="confirm", reasons="示例形态确认", refs=[ref])
        capture("save_plan", ticker=OTHER, thesis="回调入场", invalidation="跌破止损", refs=[ref])
        capture("continue_plan", plan_id=ids["pending"], refs=[ref])
        capture("revise_plan", plan_id=ids["pending"], reason="更新论点", thesis="修订后的论点", refs=[ref])
        capture("save_holding_review", plan_id=ids["holding"], verdict="holds", reasons="继续持有", refs=[ref])
        capture("save_summary", text="已有持仓与待入场计划，等待规则触发。")
        flow = capture("record_cash_flow", kind="deposit", amount=500, effective_at=NOW.isoformat(),
                       request_id="cn-flow", confirmed=True)
        capture("confirm_stop_order", plan_id=ids["holding"], price=25, request_id="cn-stop", confirmed=True)
        capture("raise_stop", plan_id=ids["holding"], stop=26, request_id="cn-raise", confirmed=True)
        capture("cancel_plan", plan_id=ids["pending"], reason="取消示例", request_id="cn-cancel", confirmed=True)
        capture("void_record", kind="cash_flow", target_id=flow.get("data", {}).get("id", 0), reason="录错入金",
                request_id="cn-void", confirmed=True)
        capture("watchlist_add", ticker="600519", thesis="观察", request_id="cn-watch-add", confirmed=True)
        capture("watchlist_remove", ticker="600519", request_id="cn-watch-remove", confirmed=True)
        capture("record_equity", equity=100000, as_of=SESSION.isoformat(), request_id="cn-equity", confirmed=True)
        capture("record_trade", ticker=HELD, side="buy", quantity=100, price=28, executed_at=NOW.isoformat(),
                plan_id=ids["holding"], request_id="cn-trade", confirmed=True)
        created = capture("start_research", ticker="000001", thesis="等待突破", request_id="cn-research",
                          confirmed=True)
        research_id = created.get("data", {}).get("research", {}).get("id", 0)
        capture("conclude_research", research_id=research_id, verdict="watch", reasons="等待站上关键价位",
                condition={"kind": "close_above", "level": 30}, request_id="cn-conclude", confirmed=True)
        capture("drop_research", research_id=research_id, reason="结束示例", request_id="cn-drop", confirmed=True)
        capture("get_rotation_table", ticker=OTHER)
        capture("save_rotation", ticker=OTHER, verdict="hold", reasons="示例：不换仓", holding_plan_id=ids["holding"],
                request_id="cn-rotation", confirmed=True)
        capture("withdraw_rotation", plan_id=ids["pending"], request_id="cn-withdraw", confirmed=True)
        with no_collection():
            capture("ensure_data", ticker="601899")
        assert {t.name for t in tool_defs("chat")} == set(results)
        return results


def dumps(value) -> str:
    return json.dumps(value, ensure_ascii=False, default=str)
