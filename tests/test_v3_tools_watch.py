"""The watchlist and check-up tools (v3.5 spec §5.1, §5.9): the cap, industry and chain note, removal with a pending
plan or a holding, the stored and the on-the-fly check-up, the scored signals."""

from checkup_support import SESSION, buy, flat, plan_row, quiet_shape, store, watch
from watch_tool_support import CFG, RUN_ID, seed_day, tool_env

from investment_assistant import db
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.toolsurface.dispatch import call


def _add(env, ticker, **over):
    return call(env, "watchlist_add", {"ticker": ticker, "request_id": f"add-{ticker}", "confirmed": True, **over})


def _remove(env, ticker, confirmed=True):
    return call(env, "watchlist_remove", {"ticker": ticker, "request_id": f"rm-{ticker}", "confirmed": confirmed})


def test_watchlist_add_refuses_the_31st(v3_tx):
    for number in range(30):
        watch(v3_tx, f"A{number:02d}")
    v3_tx.commit()
    env = tool_env("chat")

    refused = _add(env, "ZZZZ")

    assert refused["error"] == "watch_cap: 关注名单已满（30 只）"
    assert db.count_watchlist_items(v3_tx) == 30
    assert v3_tx.execute("SELECT count(*) FROM watchlist_items WHERE ticker = 'ZZZZ'").fetchone()[0] == 0
    assert "data" in _add(env, "A00", industry="半导体")  # 已在名单上的补记行业不算新增


def test_watchlist_add_stores_industry_and_chain_note(v3_tx):
    env = tool_env("chat")
    args = {"ticker": "AMAT", "request_id": "add-1", "thesis": "扩产受益", "industry": "半导体设备", "chain_note": "刻蚀"}

    preview = call(env, "watchlist_add", {**args, "confirmed": False})["data"]

    assert preview["write"] is False and "半导体设备" in preview["preview"] and "刻蚀" in preview["preview"]
    assert v3_tx.execute("SELECT count(*) FROM watchlist_items").fetchone()[0] == 0
    item = call(env, "watchlist_add", {**args, "confirmed": True})["data"]["item"]
    assert (item["industry"], item["chain_note"], item["thesis"]) == ("半导体设备", "刻蚀", "扩产受益")
    row = v3_tx.execute("SELECT industry, chain_note, thesis, status FROM watchlist_items WHERE ticker = 'AMAT'")
    assert row.fetchone() == ("半导体设备", "刻蚀", "扩产受益", "active")


def test_watchlist_remove_cancels_pending_plan_and_refuses_holdings(v3_tx):
    watch(v3_tx, "PEND")
    watch(v3_tx, "HOLD")
    watch(v3_tx, "PLAIN")
    pending = plan_repo.insert_plan(v3_tx, plan_row("PEND"))
    plan_repo.insert_plan(v3_tx, plan_row("HOLD", status="open", start_session=SESSION))
    store(v3_tx, "HOLD", flat())
    buy(v3_tx, "HOLD", "hold-1")
    v3_tx.commit()
    env = tool_env("chat")

    assert _remove(env, "HOLD")["error"].startswith("holding_exists")
    assert v3_tx.execute("SELECT count(*) FROM watchlist_items WHERE ticker = 'HOLD'").fetchone()[0] == 1
    assert "待入场计划" in _remove(env, "PEND", confirmed=False)["data"]["preview"]
    assert v3_tx.execute("SELECT count(*) FROM watchlist_items WHERE ticker = 'PEND'").fetchone()[0] == 1

    removed = _remove(env, "PEND")["data"]

    assert removed["deleted"] is True and removed["plan_voided"] == pending["id"]
    saved = plan_repo.plan(v3_tx, pending["id"])
    assert saved["status"] == "invalidated" and saved["end_reason"] == "移出关注名单"
    (event,) = plan_repo.events(v3_tx, pending["id"])
    assert (event["event"], event["reason"], event["source"]) == ("invalidated", "移出关注名单", "user")
    assert _remove(env, "PLAIN")["data"]["plan_voided"] is None


def test_get_checkup_for_a_listed_stock_reads_the_stored_row(v3_tx):
    seed_day(v3_tx)
    env = tool_env("brief")

    body = call(env, "get_checkup", {"ticker": "aaaa"})["data"]

    stored = checkup_repo.checkup_of(v3_tx, RUN_ID, "AAAA")["body"]
    assert body == stored and body["role"] == "watch" and body["signals"][0]["kind"] == "pullback_end"


def test_get_checkup_for_an_unlisted_stock_computes_on_the_fly(v3_tx):
    seed_day(v3_tx)
    store(v3_tx, "BBBB", quiet_shape())  # 有日线，不在名单上
    v3_tx.commit()
    before = v3_tx.execute("SELECT count(*) FROM v3_checkups").fetchone()[0]

    body = call(tool_env("chat"), "get_checkup", {"ticker": "BBBB"})["data"]

    assert body["ticker"] == "BBBB" and body["role"] == "watch" and body["status"] == "ok"
    assert body["trend"] == "up" and set(body) >= {"levels", "signals", "background", "reasons"}
    assert v3_tx.execute("SELECT count(*) FROM v3_checkups").fetchone()[0] == before


def test_get_checkup_without_bars_says_so(v3_tx):
    seed_day(v3_tx)

    body = call(tool_env("chat"), "get_checkup", {"ticker": "NOBAR"})["data"]

    assert body["status"] == "no_bar" and body["signals"] == []


def test_get_signal_stats_marks_small_samples(v3_tx):
    rows = [
        {"ticker": f"S{number:02d}", "session": SESSION, "kind": "pullback_end", "close": 100}
        for number in range(3)
    ]
    rows += [
        {"ticker": f"R{number:02d}", "session": SESSION, "kind": "range_breakout", "close": 100}
        for number in range(CFG.v3.signal_min_sample)
    ]
    checkup_repo.insert_signals(v3_tx, rows)
    for signal in checkup_repo.signals_on(v3_tx, SESSION)[:2]:
        checkup_repo.set_return(v3_tx, signal["id"], 5, 0.04)
    v3_tx.commit()

    kinds = {row["kind"]: row for row in call(tool_env("brief"), "get_signal_stats", {})["data"]["kinds"]}

    assert list(kinds)[:3] == ["pullback_end", "range_breakout", "oversold_base"]
    assert kinds["pullback_end"]["count"] == 3 and kinds["pullback_end"]["sufficient"] is False
    assert kinds["range_breakout"]["sufficient"] is True and kinds["oversold_base"]["count"] == 0
    assert kinds["pullback_end"]["text"] == "回调结束" and set(kinds["pullback_end"]["horizons"]) == {"5", "10", "20"}
    scored = sum(row["horizons"]["5"]["n"] for row in kinds.values())
    assert scored == 2


def test_get_watchlist_puts_the_signal_first(v3_tx):
    seed_day(v3_tx, signal=("AAAA",), quiet=("BBBB",))
    data = call(tool_env("brief"), "get_watchlist", {})["data"]

    assert data["cap"] == 30 and [item["ticker"] for item in data["items"]] == ["AAAA", "BBBB"]
    first = data["items"][0]
    assert first["today"] == {"kind": "signal", "text": "回调结束"}
    assert first["industry"] == "半导体设备" and first["chain_note"] == "设备龙头" and first["role"] == "watch"
    assert data["items"][1]["today"]["kind"] == "none"
