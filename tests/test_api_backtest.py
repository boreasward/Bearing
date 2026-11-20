"""GET /api/backtest、/api/backtest/reference、/api/backtest/history：回测页、历史参照与单只股票自己的历史
（v3.6 spec §5.8）。运行经仓储直接写入；没有当天运行记录时也照常回答（退到最近一个已收盘的交易日）。"""

from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

from backtest_view_support import fills, seed_run, trade

import investment_assistant.core.tx as core_tx
from investment_assistant.data import repo as data_repo
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo

SESSION = date(2026, 11, 4)
NOW = datetime(2026, 11, 5, 3, 30, tzinfo=UTC)


def _through():
    return date.today() - timedelta(days=1)  # 页面按真实的今天算「超过 90 天」，种子别过期


def _daily_run(conn, label="risk_on"):
    facts_repo.insert_run(conn, {
        "run_id": "run-1", "session": SESSION, "trigger": "scheduled", "status": "ok", "error": None,
        "market": {"label": label}, "factors": {}, "coverage": {"families": {}, "missing_bars": []},
        "holdings": [], "dropped": [], "draft_md": "", "started_at": NOW - timedelta(minutes=5), "finished_at": NOW,
    })  # fmt: skip


def _plan(conn, ticker="AAAA", **over) -> int:
    row = {
        "session": SESSION, "ticker": ticker, "origin": "brief", "entry_type": "zone_limit", "entry_low": D(99),
        "entry_high": D(101), "stop": D(96), "target1": D(108), "initial_stop": D(96), "atr": D(2),
        "levels_source": "host", "max_hold_sessions": 20, "valid_from": SESSION, "valid_until": date(2026, 11, 10),
        "shares": 10, "sizing": {}, "warnings": [], "thesis": "论点", "invalidation": "作废条件", "counter": "",
        "refs": [], "agent_session": "api-test", "status": "pending", "kind": "planned", "start_session": None,
        "reviewed_through": None, "signal_kinds": ["pullback_end"],
    }  # fmt: skip
    row.update(over)
    return plan_repo.insert_plan(conn, row)["id"]


def _seed(conn) -> dict:
    _daily_run(conn)
    data_repo.insert_sector_classification(
        conn, {"ticker": "AAAA", "sic": "3674", "sic_description": "x", "group": "电子", "source": "test",
               "fetched_at": NOW - timedelta(days=1)},
    )  # fmt: skip
    plan_id = _plan(conn)
    trades = [*fills(40), trade(50, ticker="AAAA", session=date(2025, 6, 3), r="-1.03", held=4,
                                exit_reason="initial_stop", kinds=("range_breakout",))]  # fmt: skip
    run_id = seed_run(conn, trades=trades, through=_through())
    return {"plan_id": plan_id, "run_id": run_id}


def test_three_routes_return_the_contract(client, v3_tx):
    with core_tx._tx() as conn:
        seeded = _seed(conn)
    through = _through().isoformat()
    run = {"id": seeded["run_id"], "through": through, "stale": False}

    page = client.get("/api/backtest")
    assert page.status_code == 200
    body = page.json()
    assert body["status"] == "ok" and body["note"] is None and body["run"]["id"] == seeded["run_id"]
    assert body["run"]["through"] == through and body["run"]["pool_size"] == 521
    assert body["notes"] == ["数字来自今天的成分股，偏乐观", "不含 agent 二次确认和财报回避", "规则未经样本外验证"]
    assert {row["kind"] for row in body["by_kind"]} == {"pullback_end", "range_breakout"}
    assert body["by_kind"][0]["stats"]["avg_r"] == "0.30" and isinstance(body["by_kind"][0]["live"]["count"], int)

    by_plan = client.get(f"/api/backtest/reference?plan_id={seeded['plan_id']}")
    assert by_plan.status_code == 200
    ref = by_plan.json()
    assert (ref["status"], ref["run"], ref["level"], ref["level_text"]) == (
        "ok", run, "kind_regime_industry", "回调结束 × 进攻 × 电子")  # fmt: skip
    assert ref["stats"]["signals"] == 40 and ref["control"]["level_text"] == "进攻 × 电子"
    by_kind = client.get("/api/backtest/reference?kind=pullback_end&ticker=aaaa").json()
    assert by_kind == ref  # a ticker gives its industry and the day's market label, as the plan does
    kind_only = client.get("/api/backtest/reference?kind=pullback_end").json()
    assert (kind_only["level"], kind_only["level_text"]) == ("kind", "回调结束")

    history = client.get("/api/backtest/history?ticker=aaaa")
    assert history.status_code == 200
    assert history.json() == {
        "status": "ok", "note": None, "run": run, "total": 1,
        "rows": [{"session": "2025-06-03", "kinds_text": ["整理突破"], "status": "exited", "status_text": "已结束",
                  "r_net": "-1.03", "sessions_held": 4, "exit_reason_text": "初始止损"}],
    }  # fmt: skip
    unknown = client.get("/api/backtest/history?ticker=ZZZZ").json()
    assert (unknown["status"], unknown["note"]) == ("insufficient", "上次回测不含这只股票，重跑后才有")


def test_reference_needs_plan_id_or_kind(client, v3_tx):
    with core_tx._tx() as conn:
        seeded = _seed(conn)
    for query in ("", "?ticker=AAAA", f"?plan_id={seeded['plan_id']}&kind=pullback_end"):
        res = client.get(f"/api/backtest/reference{query}")
        assert res.status_code == 400 and res.json()["error"] == "invalid_argument", query
    wrong_kind = client.get("/api/backtest/reference?kind=trend_break")
    assert wrong_kind.status_code == 400 and wrong_kind.json()["error"] == "invalid_argument"
    assert client.get("/api/backtest/reference?plan_id=999999").status_code == 404
    assert client.get("/api/backtest/reference?kind=pullback_end&ticker=not%20a%20ticker").status_code == 400
    assert client.get("/api/backtest/history").status_code == 400
    assert client.get("/api/backtest/history?ticker=%21%21").status_code == 400


def test_routes_work_without_a_run_of_the_day(client, v3_tx):
    # 没有任何每日运行记录：不回 404；还没有回测结果就是 no_run 视图
    for url in ("/api/backtest", "/api/backtest/reference?kind=pullback_end&ticker=AAAA",
                "/api/backtest/history?ticker=AAAA"):  # fmt: skip
        res = client.get(url)
        assert res.status_code == 200 and res.json()["status"] == "no_run", url
        assert res.json()["note"] == "还没有回测结果"
    with core_tx._tx() as conn:
        seed_run(conn, through=_through())  # 有回测，仍没有每日运行
    page = client.get("/api/backtest").json()
    assert page["status"] == "ok" and page["by_kind"][0]["live"]["count"] == 0
    ref = client.get("/api/backtest/reference?kind=pullback_end&ticker=T1").json()
    assert ref["status"] == "ok" and ref["level"] == "kind"  # no label of the day, no industry
    assert client.get("/api/backtest/history?ticker=T1").json()["total"] > 0
