"""GET /api/watchlist、/api/watchlist/{ticker}、/api/signals/stats (v3.5 spec §5.9) and the removed research routes."""

from decimal import Decimal as D

from checkup_support import buy, flat, plan_row, quiet_shape, store, watch
from watch_tool_support import RUN_ID, confirm, seed_day, tool_env

from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.toolsurface.dispatch import call

ITEM_KEYS = {
    "ticker", "industry", "chain_note", "thesis", "role", "status", "trend", "trend_text", "today", "nearest",
    "plan_id",
}  # fmt: skip


def _holding(conn, ticker="HOLD"):
    store(conn, ticker, quiet_shape())
    buy(conn, ticker, f"{ticker}-buy", quantity=10)
    return plan_repo.insert_plan(conn, plan_row(ticker, status="open", start_session=None, confirmed_stop_order=D(96)))


def test_list_is_sorted_signal_first_then_holdings(client, v3_tx):
    _holding(v3_tx)
    seed_day(v3_tx, signal=("AAAA",), quiet=("BBBB",))
    watch(v3_tx, "CCCC")  # 一直横在 100、没有波段点：数据不足，排在最后
    store(v3_tx, "CCCC", flat())
    v3_tx.commit()
    # seed_day 之后才加的 CCCC 没有存下来的体检：列表里现算，不写库
    stored_before = v3_tx.execute("SELECT count(*) FROM v3_checkups").fetchone()[0]

    resp = client.get("/api/watchlist")

    assert resp.status_code == 200
    body = resp.json()
    assert body["session"] == "2026-11-04" and body["cap"] == 30
    assert [item["ticker"] for item in body["items"]] == ["AAAA", "HOLD", "BBBB", "CCCC"]
    first, held, second, third = body["items"]
    assert set(first) == ITEM_KEYS and first["role"] == "watch" and first["today"] == {"kind": "signal", "text": "回调结束"}
    assert first["industry"] == "半导体设备" and first["chain_note"] == "设备龙头" and first["trend"] == "up"
    assert held["role"] == "holding" and held["today"]["kind"] == "none" and held["plan_id"] is not None
    assert second["today"] == {"kind": "none", "text": None} and second["plan_id"] is None
    nearest = second["nearest"]["above"]
    assert set(nearest) == {"price", "text", "pct"} and D(nearest["pct"]) > 0 and nearest["price"].count(".") == 1
    assert third["status"] == "insufficient" and third["trend_text"] == "数据不足"
    assert third["nearest"] == {"above": None, "below": None}
    assert v3_tx.execute("SELECT count(*) FROM v3_checkups").fetchone()[0] == stored_before


def test_a_holding_with_a_sell_instruction_sorts_with_the_signals(client, v3_tx):
    seed_day(v3_tx, signal=(), quiet=("BBBB",))
    held = _holding(v3_tx, "ZZZZ")
    plan_repo.update_plan(v3_tx, held["id"], sell_instruction="trend_broken")
    v3_tx.commit()

    items = client.get("/api/watchlist").json()["items"]

    assert [item["ticker"] for item in items][0] == "ZZZZ"
    assert items[0]["today"]["kind"] == "instruction" and "下次开盘卖出" in items[0]["today"]["text"]


def test_detail_404_for_unknown_ticker(client, v3_tx):
    seed_day(v3_tx)

    resp = client.get("/api/watchlist/NOPE")

    assert resp.status_code == 404 and resp.json()["error"] == "unknown_ticker"
    assert client.get("/api/watchlist/aaaa").status_code == 200  # 大小写不敏感


def test_detail_carries_checkup_plan_and_stats(client, v3_tx):
    seed_day(v3_tx, signal=("AAAA",), quiet=("BBBB",))
    env = tool_env("chat", agent="t-detail")
    confirm(env, "AAAA")
    saved = call(env, "save_plan", {"ticker": "AAAA", "thesis": "回调买入", "invalidation": "跌破止损"})["data"]

    body = client.get("/api/watchlist/AAAA").json()

    assert set(body) == {"item", "checkup", "plan", "stats"}
    assert body["checkup"] == checkup_repo.checkup_of(v3_tx, RUN_ID, "AAAA")["body"]
    assert body["item"]["ticker"] == "AAAA" and body["item"]["plan_id"] == saved["id"]
    plan = body["plan"]
    assert plan["plan_id"] == saved["id"] and plan["status"] == "pending" and plan["signal_kinds"] == ["pullback_end"]
    assert D(plan["levels"]["target1"]) < D(plan["levels"]["target2"]) < D(plan["levels"]["target3"])
    assert plan["stage"] == 0 and len(plan["target_sources"]) == 3
    assert [row["kind"] for row in body["stats"]] == ["pullback_end"]
    assert set(body["stats"][0]) == {"kind", "text", "count", "sufficient", "horizons"}
    quiet = client.get("/api/watchlist/BBBB").json()
    assert quiet["plan"] is None and quiet["stats"] == [] and quiet["checkup"]["signals"] == []


def test_signal_stats_route(client, v3_tx):
    seed_day(v3_tx)

    kinds = client.get("/api/signals/stats").json()["kinds"]

    assert [row["kind"] for row in kinds] == ["pullback_end", "range_breakout", "oversold_base"]
    first = kinds[0]
    assert first["count"] == 1 and first["sufficient"] is False and first["text"] == "回调结束"
    assert first["horizons"] == {
        "5": {"n": 0, "wins": 0, "mean": None},
        "10": {"n": 0, "wins": 0, "mean": None},
        "20": {"n": 0, "wins": 0, "mean": None},
    }
    assert kinds[1]["count"] == 0 and kinds[1]["sufficient"] is False


def test_watchlist_routes_need_a_run_record(client, v3_tx):
    for path in ("/api/watchlist", "/api/watchlist/AAAA", "/api/signals/stats"):
        resp = client.get(path)
        assert resp.status_code == 404 and resp.json()["error"] == "no_run"


def test_research_routes_are_gone(client, v3_tx):
    seed_day(v3_tx)
    for path in ("/api/research", "/api/research?group=watching", "/api/research/1"):
        resp = client.get(path)
        assert resp.status_code == 404 and resp.json() == {"error": "not found"}, path
    assert client.post("/api/research/1/drop", json={}).status_code == 404
