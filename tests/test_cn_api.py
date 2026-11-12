"""v3.4 Task 9: the page API in the A-share market: ``GET /api/today`` gains ``tomorrow`` (A-share only) and
``GET /api/names`` answers the short-name table (empty for the US). Disposable two-schema database."""
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

import pytest

import investment_assistant.core.market as market
import investment_assistant.core.tx as core_tx
from investment_assistant.core import constants
from investment_assistant.data import repo as data_repo
from investment_assistant.data.cn.names import NamesStore
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo

SESSION = date(2026, 11, 11)  # 周三，明天是 11-12
SEEN_AT = datetime(2026, 11, 11, 12, 0, tzinfo=UTC)  # well before the real clock the page reads
CN = {"X-Market": "cn"}


@pytest.fixture(autouse=True)
def _names_dir(tmp_path, monkeypatch):
    monkeypatch.setattr(constants, "CN_WORKBENCH_DIR", tmp_path / "cn-workbench")


def _run(run_id, session=SESSION):
    return {"run_id": run_id, "session": session, "trigger": "scheduled", "status": "ok", "error": None,
            "market": {}, "factors": {}, "coverage": {}, "holdings": [], "dropped": [], "draft_md": "",
            "started_at": SEEN_AT - timedelta(minutes=5), "finished_at": SEEN_AT}


def _plan(ticker, **over):
    row = {"session": date(2026, 11, 9), "ticker": ticker, "origin": "brief", "entry_type": "zone_limit",
           "entry_low": D("22.80"), "entry_high": D("23.45"), "stop": D("21.00"), "target1": D("30"),
           "initial_stop": D("21.00"), "atr": D("0.5"), "levels_source": "host", "max_hold_sessions": 20,
           "valid_from": date(2026, 11, 12), "valid_until": date(2026, 11, 18), "shares": 300, "sizing": {},
           "warnings": [], "thesis": "论点", "invalidation": "作废", "counter": "", "refs": [], "agent_session": "seed",
           "status": "pending", "kind": "planned"}
    row.update(over)
    return row


def _seed(code, ticker, holding):
    with market.use(code), core_tx._tx() as conn:
        facts_repo.insert_run(conn, _run(f"{code}-run"))
        data_repo.store_bars(conn, holding, [
            {"price_date": SESSION, "open": 31.0, "high": 31.0, "low": 31.0, "close": 31.0, "adj_close": 31.0,
             "volume": 1000, "split_factor": 1.0}], now=SEEN_AT, source="tencent")
        facts_repo.insert_trade(conn, {"request_id": f"buy-{holding}", "ticker": holding, "side": "buy",
                                       "quantity": D(1000), "price": D(30), "fee": D(0),
                                       "executed_at": datetime(2026, 11, 9, 7, 0, tzinfo=UTC)})
        plan_repo.insert_plan(conn, _plan(holding, status="open", start_session=date(2026, 11, 9),
                                          reviewed_through=SESSION, stop=D("28.00"), initial_stop=D("28.00"), target1=D("40"),
                                          entry_low=D("29"), entry_high=D("31"), shares=None,
                                          valid_from=date(2026, 11, 9), valid_until=date(2026, 11, 13)))
        if ticker:
            plan_repo.insert_plan(conn, _plan(ticker))


def test_today_has_tomorrow_only_in_cn(client, two_markets_db):
    _seed("cn", "600036.SH", "600089.SH")
    _seed("us", None, "AAPL")
    cn = client.get("/api/today", headers=CN).json()
    assert cn["tomorrow"] == {
        "lines": ["买入 600036.SH 限价 23.45 300 股（计划第 1/5 天）", "条件单 600089.SH 新设 止损 28.00 1000 股"],
        "rows": [
            {"kind": "buy", "ticker": "600036.SH", "text": "买入 600036.SH 限价 23.45 300 股（计划第 1/5 天）",
             "limit": "23.45", "shares": "300", "plan_id": cn["tomorrow"]["rows"][0]["plan_id"]},
            {"kind": "stop_set", "ticker": "600089.SH", "text": "条件单 600089.SH 新设 止损 28.00 1000 股",
             "stop": "28.00", "quantity": "1000", "plan_id": cn["tomorrow"]["rows"][1]["plan_id"]},
        ],
        "unchanged_stops": 0,
    }
    assert cn["session"] == "2026-11-11" and cn["counts"]["holdings"] == 1 and cn["counts"]["pending"] == 1
    assert [row["text"] for row in cn["actions"]] == ["未确认条件单"]
    us = client.get("/api/today").json()
    assert "tomorrow" not in us and [row["text"] for row in us["actions"]] == ["未确认止损单"]
    assert set(us) == {"session", "cutoff_at", "actions", "counts", "account"}


def test_today_without_a_run_has_an_empty_tomorrow_in_cn_only(client, two_markets_db):
    cn = client.get("/api/today", headers=CN).json()
    assert cn["session"] is None and cn["tomorrow"] == {
        "lines": ["还没有运行记录，没有开盘前清单。"], "rows": [], "unchanged_stops": 0}
    assert "tomorrow" not in client.get("/api/today").json()


def test_today_tomorrow_beyond_the_calendar_is_one_sentence_not_an_error(client, two_markets_db, monkeypatch):
    _seed("cn", None, "600089.SH")
    from investment_assistant.api.routes import today as today_routes
    from investment_assistant.data.calendar import CalendarNotCovered

    def refuse(*args, **kwargs):
        raise CalendarNotCovered("calendar_not_covered: 交易日历未更新到 2027 年")

    monkeypatch.setattr(today_routes, "tomorrow_view", refuse)
    resp = client.get("/api/today", headers=CN)
    assert resp.status_code == 200
    assert resp.json()["tomorrow"]["lines"] == ["明天开盘前的事项没有列出：calendar_not_covered: 交易日历未更新到 2027 年"]


def test_names_endpoint_is_empty_for_us_and_full_for_cn(client, two_markets_db, tmp_path, monkeypatch):
    assert client.get("/api/names", headers=CN).json() == {"names": {}}                 # no file yet: empty, not an error
    NamesStore().update({"600089.SH": "特变电工", "000725.SZ": "京东方Ａ"})
    assert client.get("/api/names", headers=CN).json() == {"names": {"000725.SZ": "京东方Ａ", "600089.SH": "特变电工"}}
    assert client.get("/api/names").json() == {"names": {}}                              # the US has no short names
    assert client.get("/api/names", headers={"X-Market": "us"}).json() == {"names": {}}
    # the route is registered before the catch-all: a POST is a 404, not swallowed as a static file
    assert client.post("/api/names", headers=CN).status_code == 404
