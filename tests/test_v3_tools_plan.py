"""Plan tools (v3.5 spec §5.4): the plan a buy signal gets, the verdicts that settle signals, the host-only prices and
shares, plus the plan-line writes (holding review, summary)."""

from datetime import UTC, datetime
from decimal import Decimal as D

import pytest
from checkup_support import SESSION, buy, flat, opening, plan_row, quiet_shape, signal_shape, store, watch
from watch_tool_support import CFG, NOW, confirm, seed_day, tool_env

from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.view import today_actions
from investment_assistant.toolsurface.dispatch import call

TEXTS = {"thesis": "回调到支撑附近买入", "invalidation": "收盘跌破止损"}


def _outcomes(conn, ticker):
    return [
        (row["kind"], row["outcome"], row["plan_id"])
        for row in checkup_repo.signals_on(conn, SESSION)
        if row["ticker"] == ticker
    ]


def _plan_count(conn):
    return conn.execute("SELECT count(*) FROM v3_plans").fetchone()[0]


def test_compute_plan_levels_needs_a_signal_today(v3_tx):
    seed_day(v3_tx, signal=("AAAA",), quiet=("BBBB",))
    env = tool_env()

    assert call(env, "compute_plan_levels", {"ticker": "BBBB"})["error"].startswith("no_signal")

    data = call(env, "compute_plan_levels", {"ticker": "AAAA"})["data"]
    levels = data["levels"]
    assert data["signal_kinds"] == ["pullback_end"] and data["session"] == SESSION.isoformat()
    assert D(levels["target1"]) < D(levels["target2"]) < D(levels["target3"])
    assert D(levels["stop"]) < D(levels["entry_low"]) <= D(levels["entry_high"]) < D(levels["target1"])
    assert len(data["target_sources"]) == 3 and data["short"] is False and data["sizing"]["short"] is False
    assert data["shares"] > 0 and data["invalid"] == [] and "zone_limit" in data["entry_types"]
    assert data["valid_from"] == add_trading_days(SESSION, 1).isoformat()


def test_save_plan_rejects_any_price_or_share_argument(v3_tx):
    seed_day(v3_tx)
    env = tool_env()
    confirm(env, "AAAA")
    forbidden = {
        "levels": {"entry_low": 99, "entry_high": 101, "stop": 96, "target1": 108},
        "stop": 96,
        "target1": 108,
        "target2": 112,
        "target3": 118,
        "shares": 100,
        "quantity": 100,
        "max_hold_sessions": 20,
    }
    for key, value in forbidden.items():
        result = call(env, "save_plan", {"ticker": "AAAA", **TEXTS, key: value})
        assert result["error"].startswith("invalid_argument"), (key, result)
    assert call(env, "save_plan", {"ticker": "AAAA", **TEXTS, "colour": "red"})["error"].startswith("unknown_argument")
    assert _plan_count(v3_tx) == 0


def test_save_plan_after_confirm_writes_plan_and_marks_signal_planned(v3_tx):
    seed_day(v3_tx)
    env = tool_env()
    confirm(env, "AAAA")
    computed = call(env, "compute_plan_levels", {"ticker": "AAAA"})["data"]

    saved = call(env, "save_plan", {"ticker": "AAAA", **TEXTS})["data"]

    for key in ("entry_low", "entry_high", "stop", "target1", "target2", "target3"):
        assert D(str(saved[key])) == D(computed["levels"][key]), key
    assert saved["initial_stop"] == saved["stop"] and saved["levels_source"] == "host" and saved["origin"] == "brief"
    assert saved["signal_kinds"] == computed["signal_kinds"] == ["pullback_end"]
    assert saved["target_sources"] == computed["target_sources"] and saved["stage"] == 0
    assert saved["shares"] == computed["shares"] and saved["status"] == "pending"
    assert saved["valid_until"] == computed["valid_until"]
    assert _outcomes(v3_tx, "AAAA") == [("pullback_end", "planned", saved["id"])]
    assert [row["event"] for row in plan_repo.events(v3_tx, saved["id"])] == ["created"]
    # 已有有效计划：再保存被拒，并带上那份计划
    again = call(env, "save_plan", {"ticker": "AAAA", **TEXTS})
    assert again["error"].startswith("active_plan_exists") and again["detail"]["id"] == saved["id"]


def test_save_plan_when_short_still_saves_with_warning(v3_tx):
    seed_day(v3_tx)
    store(v3_tx, "HOLD", flat())  # 700 股 × 100 = 70000，已占 70%；再买就超过 80%
    buy(v3_tx, "HOLD", "hold-1", quantity=700, price=D(100))
    v3_tx.commit()
    env = tool_env()
    confirm(env, "AAAA")

    computed = call(env, "compute_plan_levels", {"ticker": "AAAA"})["data"]
    saved = call(env, "save_plan", {"ticker": "AAAA", **TEXTS})["data"]

    assert computed["short"] is True and D(str(computed["short_amount"])) > 0
    assert saved["shares"] == computed["shares"] > 0  # 股数不被总仓位压低
    short = [text for text in saved["warnings"] if "钱不够" in text]
    assert len(short) == 1 and f"{D(str(computed['short_amount'])):.2f}" in short[0]
    assert saved["sizing"]["short"] is True and D(str(saved["sizing"]["short_amount"])) > 0
    assert _outcomes(v3_tx, "AAAA")[0][1] == "planned"


def test_veto_and_unknown_mark_the_signal(v3_tx):
    seed_day(v3_tx, signal=("AAAA", "BBBB", "CCCC"))
    env = tool_env()
    ref = call(env, "get_market", {})["ref"]

    call(env, "save_verdict", {"ticker": "AAAA", "verdict": "veto", "reasons": "财报前后风险大", "refs": [ref]})
    call(env, "save_verdict", {"ticker": "BBBB", "verdict": "unknown", "reasons": "消息面互相矛盾"})
    confirm(env, "CCCC")

    assert _outcomes(v3_tx, "AAAA")[0][1] == "vetoed"
    assert _outcomes(v3_tx, "BBBB")[0][1] == "unknown"
    assert _outcomes(v3_tx, "CCCC")[0][1] is None  # 确认之后出了计划才记「已出计划」
    rows = {row["ticker"]: row for row in checkup_repo.signals_on(v3_tx, SESSION)}
    assert rows["AAAA"]["outcome_reason"] == "财报前后风险大"
    assert call(env, "save_plan", {"ticker": "AAAA", **TEXTS})["error"].startswith("no_confirm_verdict")
    assert _plan_count(v3_tx) == 0


def test_brief_scope_is_holdings_pending_and_signal_stocks(v3_tx):
    seed_day(v3_tx, signal=("AAAA",), quiet=("QUIE",))
    store(v3_tx, "HOLD", flat())
    buy(v3_tx, "HOLD", "hold-1")
    plan_repo.insert_plan(v3_tx, plan_row("HOLD", status="open", start_session=SESSION))
    plan_repo.insert_plan(v3_tx, plan_row("PEND"))
    v3_tx.commit()
    env = tool_env("brief")
    verdict = {"verdict": "unknown", "reasons": "没有结论"}

    for outside in ("QUIE", "ZZZZ"):  # 名单内但没有信号 / 名单外
        assert call(env, "save_verdict", {"ticker": outside, **verdict})["error"].startswith("out_of_scope")
        assert call(env, "save_plan", {"ticker": outside, **TEXTS})["error"].startswith("out_of_scope")
    for inside in ("AAAA", "HOLD", "PEND"):
        assert "data" in call(env, "save_verdict", {"ticker": inside, **verdict})
    # 对话模式可以点名任何股票
    assert "data" in call(tool_env("chat"), "save_verdict", {"ticker": "ZZZZ", **verdict})


def test_save_plan_check_order(v3_tx):
    """范围 → 确认结论 → 入场类型 → 当天有买入信号 → 已有计划 → 财报 → 买得起。"""
    seed_day(v3_tx, signal=("AAAA",), quiet=("QUIE",))
    env = tool_env("chat")
    assert call(env, "save_plan", {"ticker": "AAAA", **TEXTS, "entry_type": "market"})["error"].startswith(
        "no_confirm_verdict"
    )
    confirm(env, "AAAA")
    assert call(env, "save_plan", {"ticker": "AAAA", **TEXTS, "entry_type": "market"})["error"].startswith(
        "invalid_entry_type"
    )
    confirm(env, "QUIE")
    assert call(env, "save_plan", {"ticker": "QUIE", **TEXTS})["error"].startswith("no_signal")
    assert _plan_count(v3_tx) == 0


def test_save_plan_refuses_earnings_in_validity(v3_tx):
    seed_day(v3_tx)
    data_repo.store_earnings(
        v3_tx, "AAAA", {"status": "known", "earnings_date": add_trading_days(SESSION, 2)}, now=NOW
    )
    v3_tx.commit()
    env = tool_env()
    confirm(env, "AAAA")

    assert call(env, "compute_plan_levels", {"ticker": "AAAA"})["data"]["invalid"] == ["earnings_in_validity"]
    assert call(env, "save_plan", {"ticker": "AAAA", **TEXTS})["error"].startswith("earnings_in_validity")
    assert _plan_count(v3_tx) == 0


def test_save_plan_refuses_when_one_share_is_out_of_reach(v3_tx):
    seed_day(v3_tx, account=False)
    opening(v3_tx, 100)  # 风险预算 1 美元，不够买 1 股
    v3_tx.commit()
    env = tool_env()
    confirm(env, "AAAA")

    result = call(env, "save_plan", {"ticker": "AAAA", **TEXTS})

    assert result["error"].startswith("no_room") and _plan_count(v3_tx) == 0
    assert _outcomes(v3_tx, "AAAA")[0][1] == "unknown"  # 被拒的确认也要有结果，议程才不会一直留着它


def test_save_plan_without_equity_still_saves(v3_tx):
    seed_day(v3_tx, account=False)
    env = tool_env()
    confirm(env, "AAAA")

    saved = call(env, "save_plan", {"ticker": "AAAA", **TEXTS})["data"]

    assert saved["shares"] is None and "未提供账户资金，未算股数" in saved["warnings"]


def test_chat_mode_cannot_plan_a_stock_without_a_recorded_signal(v3_tx):
    """名单外的股票，哪怕今天的日线是信号形状，也没有每日任务记下的信号：算价位与存计划都报 no_signal，
    不留计划（计划只来自名单与持仓上记在案的信号，信号也才有计分）。"""
    seed_day(v3_tx)
    store(v3_tx, "CCCC", signal_shape())  # 名单外，但今天的日线是信号形状
    v3_tx.commit()
    env = tool_env("chat", agent="t-chat")
    confirm(env, "CCCC")

    levels = call(env, "compute_plan_levels", {"ticker": "CCCC"})
    saved = call(env, "save_plan", {"ticker": "CCCC", **TEXTS})

    for result in (levels, saved):
        assert result["error"].startswith("no_signal") and "记录在案的买入信号" in result["error"], result
    assert _plan_count(v3_tx) == 0 and _outcomes(v3_tx, "CCCC") == []


def test_chat_mode_plans_a_listed_stock_with_a_recorded_signal(v3_tx):
    seed_day(v3_tx)
    env = tool_env("chat", agent="t-chat")
    confirm(env, "AAAA")

    saved = call(env, "save_plan", {"ticker": "AAAA", **TEXTS})["data"]

    assert saved["origin"] == "chat" and saved["signal_kinds"] == ["pullback_end"]


def test_signal_recorded_on_another_day_does_not_count(v3_tx):
    seed_day(v3_tx)
    v3_tx.execute("UPDATE v3_signals SET session = %s", (add_trading_days(SESSION, -1),))
    v3_tx.commit()
    env = tool_env("chat")
    confirm(env, "AAAA")

    assert call(env, "compute_plan_levels", {"ticker": "AAAA"})["error"].startswith("no_signal")
    assert call(env, "save_plan", {"ticker": "AAAA", **TEXTS})["error"].startswith("no_signal")


def test_refused_save_plan_settles_the_signal_as_unknown_and_completes_the_agenda(v3_tx):
    """确认之后存计划被拒（这里是买不起 1 股）：信号结果记 unknown，原因是拒绝的代码与说明，议程里这条算做完；
    之后哪天再存成功仍记 planned。"""
    from investment_assistant.facts import agenda as facts_agenda

    seed_day(v3_tx, account=False)
    opening(v3_tx, 100)  # 风险预算 1 美元，不够买 1 股
    store(v3_tx, "HOLD", flat())
    plan_repo.insert_plan(v3_tx, plan_row("HOLD", status="open", start_session=SESSION))
    plan_repo.upsert_brief(v3_tx, {"session": SESSION, "status": "draft", "summary": "今天没有新机会。"})
    plan_repo.upsert_holding_review(
        v3_tx,
        {"plan_id": plan_repo.active_plan(v3_tx, "HOLD")["id"], "session": SESSION, "verdict": "holds",
         "reasons": "论点仍成立", "counter": "", "refs": [], "agent_session": "t-agent"},
    )  # fmt: skip
    v3_tx.commit()
    env = tool_env()
    confirm(env, "AAAA")
    before = facts_agenda.agenda(v3_tx, session=SESSION, cfg=CFG)
    assert before["signals"] == [{"ticker": "AAAA", "kinds": ["pullback_end"], "done": False}]
    assert before["complete"] is False

    result = call(env, "save_plan", {"ticker": "AAAA", **TEXTS})

    assert result["error"].startswith("no_room")
    row = next(r for r in checkup_repo.signals_on(v3_tx, SESSION) if r["ticker"] == "AAAA")
    assert row["outcome"] == "unknown" and row["outcome_reason"].startswith("no_room: ") and len(row["outcome_reason"]) > 12
    after = facts_agenda.agenda(v3_tx, session=SESSION, cfg=CFG)
    assert after["signals"] == [{"ticker": "AAAA", "kinds": ["pullback_end"], "done": True}]
    assert after["complete"] is True
    assert _plan_count(v3_tx) == 1  # 只有 HOLD 那份


def test_refused_save_plan_for_earnings_and_existing_plan_settles_too(v3_tx):
    seed_day(v3_tx, signal=("AAAA", "BBBB"))
    data_repo.store_earnings(
        v3_tx, "AAAA", {"status": "known", "earnings_date": add_trading_days(SESSION, 2)}, now=NOW
    )
    v3_tx.commit()
    env = tool_env()
    confirm(env, "AAAA")
    confirm(env, "BBBB")
    assert "data" in call(env, "save_plan", {"ticker": "BBBB", **TEXTS})
    # 已出计划的 BBBB 再存一次：被拒，但结果仍是 planned，不被 unknown 盖掉
    assert call(env, "save_plan", {"ticker": "BBBB", **TEXTS})["error"].startswith("active_plan_exists")
    assert _outcomes(v3_tx, "BBBB")[0][1] == "planned"

    assert call(env, "save_plan", {"ticker": "AAAA", **TEXTS})["error"].startswith("earnings_in_validity")

    rows = {r["ticker"]: r for r in checkup_repo.signals_on(v3_tx, SESSION)}
    assert rows["AAAA"]["outcome"] == "unknown" and rows["AAAA"]["outcome_reason"].startswith("earnings_in_validity")


def test_a_later_successful_save_plan_overrides_the_refusal(v3_tx):
    seed_day(v3_tx, account=False)
    opening(v3_tx, 100)
    v3_tx.commit()
    env = tool_env()
    confirm(env, "AAAA")
    assert call(env, "save_plan", {"ticker": "AAAA", **TEXTS})["error"].startswith("no_room")
    assert _outcomes(v3_tx, "AAAA")[0][1] == "unknown"
    plan_repo.insert_cash_flow(
        v3_tx,
        {"request_id": "late-deposit", "kind": "deposit", "amount": D(100000),
         "effective_at": datetime(2026, 10, 2, 14, tzinfo=UTC), "note": ""},
    )  # fmt: skip  补记一笔大额入金后，买得起了
    v3_tx.commit()

    saved = call(env, "save_plan", {"ticker": "AAAA", **TEXTS})

    assert "data" in saved, saved
    assert _outcomes(v3_tx, "AAAA") == [("pullback_end", "planned", saved["data"]["id"])]


def test_verdict_rules(v3_tx):
    seed_day(v3_tx)
    env = tool_env(agent="t-verdict")
    base = {"ticker": "AAAA", "reasons": "理由"}
    assert call(env, "save_verdict", {**base, "verdict": "maybe", "refs": []})["error"].startswith("invalid_verdict")
    for reasons in ("", "x" * 2001):
        result = call(env, "save_verdict", {"ticker": "AAAA", "verdict": "unknown", "reasons": reasons})
        assert result["error"].startswith("invalid_argument")
    ref = call(env, "get_market", {})["ref"]
    assert call(env, "save_verdict", {**base, "verdict": "confirm", "refs": ["call:99"]})["error"].startswith(
        "invalid_refs"
    )
    assert call(env, "save_verdict", {**base, "verdict": "confirm", "refs": []})["error"].startswith("invalid_refs")
    assert "data" in call(env, "save_verdict", {**base, "verdict": "unknown"})  # unknown 可以没有 ref
    second = call(env, "save_verdict", {**base, "verdict": "veto", "reasons": "第二次的理由", "refs": [ref]})["data"]
    assert v3_tx.execute("SELECT count(*) FROM v3_verdicts").fetchone()[0] == 1  # 同一标的一行
    assert second["verdict"] == "veto" and second["reasons"] == "第二次的理由"


def test_save_verdict_veto_invalidates_pending_plan(v3_tx):
    seed_day(v3_tx, signal=(), quiet=("AAAA",))
    pending = plan_repo.insert_plan(v3_tx, plan_row("AAAA"))
    v3_tx.commit()
    env = tool_env()
    ref = call(env, "get_market", {})["ref"]

    call(env, "save_verdict", {"ticker": "AAAA", "verdict": "veto", "reasons": "行业转弱", "refs": [ref]})

    saved = plan_repo.plan(v3_tx, pending["id"])
    assert saved["status"] == "invalidated" and saved["end_reason"] == "行业转弱" and saved["ended_session"] == SESSION
    events = plan_repo.events(v3_tx, pending["id"])
    assert [row["event"] for row in events] == ["invalidated"]
    assert events[0]["source"] == "agent" and events[0]["reason"] == "行业转弱"


def _holding(conn, ticker="HOLD", **over):
    store(conn, ticker, quiet_shape())
    buy(conn, ticker, f"{ticker}-buy", quantity=10, price=D(100))
    plan = plan_repo.insert_plan(conn, plan_row(ticker, status="open", start_session=SESSION, **over))
    conn.commit()
    return plan


def test_save_holding_review_broken_sets_sell_instruction(v3_tx):
    """论点失效由宿主转成下次开盘卖出，事件 source=agent。"""
    seed_day(v3_tx, signal=(), quiet=("AAAA",))
    held = _holding(v3_tx)
    pending = plan_repo.insert_plan(v3_tx, plan_row("AAAA"))
    v3_tx.commit()
    env = tool_env(agent="t-hold")
    assert call(env, "save_holding_review", {"plan_id": pending["id"], "verdict": "holds", "reasons": "成立"})[
        "error"
    ].startswith("not_open")
    assert call(env, "save_holding_review", {"plan_id": held["id"], "verdict": "maybe", "reasons": "x"})[
        "error"
    ].startswith("invalid_verdict")
    ref = call(env, "get_market", {})["ref"]

    result = call(
        env,
        "save_holding_review",
        {"plan_id": held["id"], "verdict": "broken", "reasons": "放量跌穿均线，论点失效", "refs": [ref]},
    )["data"]

    assert plan_repo.plan(v3_tx, held["id"])["sell_instruction"] == "thesis_broken"
    events = plan_repo.events(v3_tx, held["id"])
    assert events[-1]["event"] == "sell_instruction" and events[-1]["source"] == "agent"
    assert events[-1]["reason"] == "论点失效" and result["review"]["verdict"] == "broken"
    rows = [row for row in today_actions(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG) if row["ticker"] == "HOLD"]
    assert rows and rows[0]["text"] == "下次开盘卖出" and rows[0]["reason"] == "论点失效"


def test_a_broken_review_replaces_a_target_instruction(v3_tx):
    seed_day(v3_tx, signal=(), quiet=("AAAA",))
    held = _holding(v3_tx, stage=1)
    plan_repo.update_plan(v3_tx, held["id"], sell_instruction="target", sell_quantity=D(3))
    v3_tx.commit()
    env = tool_env()
    ref = call(env, "get_market", {})["ref"]

    call(env, "save_holding_review", {"plan_id": held["id"], "verdict": "broken", "reasons": "论点失效", "refs": [ref]})

    saved = plan_repo.plan(v3_tx, held["id"])
    assert saved["sell_instruction"] == "thesis_broken" and saved["sell_quantity"] is None
    event = plan_repo.events(v3_tx, held["id"])[-1]
    assert event["before"]["sell_instruction"] == "target"


def test_save_summary_writes_the_days_brief_row(v3_tx):
    seed_day(v3_tx)
    env = tool_env()
    assert call(env, "save_summary", {"text": ""})["error"].startswith("invalid_argument")
    assert call(env, "save_summary", {"text": "长" * 301})["error"].startswith("invalid_argument")
    row = call(env, "save_summary", {"text": "名单无变化，持仓照旧。"})["data"]
    assert row["summary"] == "名单无变化，持仓照旧。" and row["status"] == "draft"
    assert call(env, "save_summary", {"text": "第二次的一句话。"})["data"]["summary"] == "第二次的一句话。"


@pytest.mark.parametrize("mode", ["brief", "chat"])
def test_plan_tools_are_in_both_modes(mode):
    from investment_assistant.toolsurface.dispatch import tool_defs

    names = {tool.name for tool in tool_defs(mode)}
    assert {"compute_plan_levels", "save_verdict", "save_plan", "get_checkup", "get_watchlist"} <= names
    assert not {"continue_plan", "revise_plan", "get_candidates"} & names


RETIRED = {"rotation_id", "funded_by_rotation_id", "research_id", "max_hold_sessions"}


def test_tool_results_do_not_hand_the_agent_retired_plan_fields(v3_tx):
    """换仓与研究的关联、持有天数占位是库里的旧列：get_plans、save_plan、record_trade、cancel_plan 等的结果都不带。"""
    seed_day(v3_tx, signal=("AAAA",), quiet=("BBBB",))
    store(v3_tx, "ZZZZ", quiet_shape())
    plan_repo.insert_plan(v3_tx, plan_row("BBBB"))
    v3_tx.commit()
    env = tool_env("chat", agent="t-retired")
    confirm(env, "AAAA")

    saved = call(env, "save_plan", {"ticker": "AAAA", **TEXTS})["data"]
    refused = call(env, "save_plan", {"ticker": "AAAA", **TEXTS})
    plans = call(env, "get_plans", {"status": "pending"})["data"]["plans"]
    cancelled = call(env, "cancel_plan", {"plan_id": plans[0]["id"], "request_id": "c-1", "confirmed": True})["data"]
    trade = call(
        env,
        "record_trade",
        {"ticker": "ZZZZ", "side": "buy", "quantity": 3, "price": 100, "executed_at": "2026-11-05T14:00:00+00:00",
         "request_id": "rt-1", "confirmed": True},
    )["data"]  # fmt: skip

    assert trade["plan"]["kind"] == "adopted"
    for name, row in (
        ("save_plan", saved),
        ("active_plan_exists detail", refused["detail"]),
        ("get_plans", plans[0]),
        ("cancel_plan", cancelled["plan"]),
        ("record_trade", trade["plan"]),
    ):
        assert not RETIRED & set(row), (name, RETIRED & set(row))
    assert len(plans) == 2 and not any(RETIRED & set(plan) for plan in plans)
    assert v3_tx.execute("SELECT max_hold_sessions FROM v3_plans WHERE id = %s", (saved["id"],)).fetchone()[0] == 20


def test_get_checkup_role_follows_a_holding_bought_after_the_run(v3_tx):
    seed_day(v3_tx, signal=(), quiet=("BBBB",))
    _holding(v3_tx, "HOLD")  # 今天运行之后才买入：没有存下来的体检行
    env = tool_env("chat", agent="t-role")

    assert call(env, "get_checkup", {"ticker": "HOLD"})["data"]["role"] == "holding"
    assert call(env, "get_checkup", {"ticker": "BBBB"})["data"]["role"] == "watch"  # 存下来的行
    store(v3_tx, "OTHR", quiet_shape())
    v3_tx.commit()
    assert call(env, "get_checkup", {"ticker": "OTHR"})["data"]["role"] == "watch"  # 名单与持仓之外


def test_get_positions_carries_stage_and_next_target(v3_tx):
    seed_day(v3_tx, signal=(), quiet=("BBBB",))
    held = _holding(v3_tx, "HOLD", target2=D(112), target3=D(118), stage=0)
    v3_tx.commit()
    env = tool_env("chat", agent="t-pos")

    row = call(env, "get_positions", {})["data"][0]
    assert row["stage"] == 0 and row["next_target"]["number"] == 1 and D(str(row["next_target"]["price"])) == D(108)
    plan_repo.update_plan(v3_tx, held["id"], stage=3)
    v3_tx.commit()
    row = call(env, "get_positions", {})["data"][0]
    assert row["stage"] == 3 and row["next_target"] is None
