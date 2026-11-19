"""brief_view / today_actions over the v3_tx database (spec §7.4, §11; v3.5 spec §5.8): action order, the
holding rows with stage and next target, signals, the watchlist rows, the score table and the assembled view."""

from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

from investment_assistant.config import AssistantConfig
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.view import brief_view, today_actions

SESSION = date(2026, 11, 4)  # 周三
PREV = date(2026, 11, 3)
NOW = datetime(2026, 11, 5, 3, 30, tzinfo=UTC)
CFG = AssistantConfig()


def bars(n=1, *, end=SESSION, close=100.0):
    days = [add_trading_days(end, -(n - 1 - i)) for i in range(n)]
    return [
        {
            "price_date": day,
            "open": close,
            "high": close + 1.0,
            "low": close - 1.0,
            "close": close,
            "adj_close": close,
            "volume": 1000,
            "split_factor": 1.0,
        }
        for day in days
    ]


def plan(ticker, **over):
    row = {
        "session": SESSION,
        "ticker": ticker,
        "origin": "brief",
        "entry_type": "zone_limit",
        "entry_low": D(99),
        "entry_high": D(101),
        "stop": D(96),
        "target1": D(108),
        "initial_stop": D(96),
        "atr": D(2),
        "levels_source": "host",
        "max_hold_sessions": 20,
        "valid_from": SESSION,
        "valid_until": date(2026, 11, 10),
        "shares": 10,
        "sizing": {},
        "warnings": [],
        "thesis": "论点",
        "invalidation": "作废条件",
        "counter": "",
        "refs": [],
        "agent_session": "view-test",
        "status": "open",
        "kind": "planned",
        "start_session": PREV,
        "reviewed_through": None,
    }
    row.update(over)
    return row


def buy(conn, ticker, request_id):
    facts_repo.insert_trade(
        conn,
        {
            "request_id": request_id,
            "ticker": ticker,
            "side": "buy",
            "quantity": 10,
            "price": D(100),
            "executed_at": datetime(2026, 11, 3, 15, tzinfo=UTC),
        },
    )


def _run_row(run_id, session=SESSION):
    return {
        "run_id": run_id,
        "session": session,
        "trigger": "scheduled",
        "status": "ok",
        "error": None,
        "market": {"label": "neutral"},
        "factors": {},
        "coverage": {"families": {}, "missing_bars": []},
        "holdings": [],
        "draft_md": "",
        "started_at": NOW - timedelta(minutes=5),
        "finished_at": NOW,
    }


def checkup_body(ticker, *, role="watch", trend="up", status="ok", signals=(), above=None, below=None, close="100.00"):
    """A stored check-up body in the interface-contract shape (only what the brief reads is meaningful)."""
    return {
        "ticker": ticker,
        "role": role,
        "session": SESSION.isoformat(),
        "status": status,
        "close": close if status == "ok" else None,
        "atr": "2.00",
        "trend": trend,
        "trend_text": {"up": "上升", "down": "下降", "flat": "横盘", "insufficient": "数据不足"}[trend],
        "reasons": [],
        "levels": {
            "above": [] if above is None else [{"price": above, "kind": "swing_high", "text": "波段高点", "date": None}],
            "below": [] if below is None else [{"price": below, "kind": "ma20", "text": "20 日线", "date": None}],
        },
        "signals": [{"kind": kind, "text": text, "stop": "96.00", "facts": {}} for kind, text in signals],
        "background": {},
    }


def run_view(checkups=()):
    return {
        "run_id": "run-1",
        "session": SESSION,
        "market": {"label": "neutral"},
        "coverage": {"families": {}, "missing_bars": []},
        "checkups": list(checkups),
    }




def test_today_actions_follow_section_7_4_order(v3_tx):
    """五种操作各一只持仓，顺序：止损已触及 → 下次开盘卖出 → 目标位卖出 → 缺日线 → 未确认止损单。"""
    for ticker in ("AAA", "BBB", "CCC", "EEE"):
        data_repo.store_bars(v3_tx, ticker, bars(), now=NOW)
    data_repo.store_bars(v3_tx, "DDD", bars(end=PREV), now=NOW)  # DDD 没有 SESSION 的日线
    hit = plan_repo.insert_plan(v3_tx, plan("AAA", stop_hit_session=PREV))
    plan_repo.insert_plan(v3_tx, plan("BBB", sell_instruction="trend_broken"))
    target = plan_repo.insert_plan(v3_tx, plan("CCC", stage=1, tranche_shares=4, target2=D(115)))
    plan_repo.update_plan(v3_tx, target["id"], sell_instruction="target", sell_quantity=4)
    plan_repo.insert_plan(v3_tx, plan("DDD"))
    plan_repo.insert_plan(v3_tx, plan("EEE"))  # 未确认止损单
    for ticker in ("AAA", "BBB", "CCC", "DDD", "EEE"):
        buy(v3_tx, ticker, f"{ticker}-buy")
    v3_tx.commit()

    actions = today_actions(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG)

    assert [(row["ticker"], row["kind"]) for row in actions] == [
        ("AAA", "stop_hit_unresolved"),
        ("BBB", "sell_next_open"),
        ("CCC", "target_sell"),
        ("DDD", "unchecked"),
        ("EEE", "stop_order"),
    ]
    assert actions[0]["text"] == "止损已触及，未见卖出记录"
    assert actions[1]["text"] == "下次开盘卖出" and actions[1]["reason"] == "趋势破坏"
    assert actions[2]["text"] == "下次开盘卖出 4 股（第 1 目标位）" and actions[2]["sell_quantity"] == D(4)
    assert actions[3]["text"] == "缺日线，无法检查止损"
    assert actions[4]["text"] == "未确认止损单" and D(str(actions[4]["stop"])) == D(96)
    assert all(row["quantity"] == D(10) and row["plan_id"] for row in actions)
    assert not any("counterpart" in row for row in actions)
    assert hit["id"] == actions[0]["plan_id"]


def test_holding_rows_carry_stage_next_target_trend_and_warning(v3_tx):
    """持仓一行含当前止损、阶段、下一个目标位与距离、趋势、预警：阶段 1 的下一个是第 2 目标位；阶段 3 没有下一个。"""
    data_repo.store_bars(v3_tx, "AAA", bars(close=105.0), now=NOW)
    data_repo.store_bars(v3_tx, "BBB", bars(close=105.0), now=NOW)
    one = plan_repo.insert_plan(v3_tx, plan("AAA", stage=1, stop=D(100), target2=D(115), target3=D(125)))
    plan_repo.insert_plan(v3_tx, plan("BBB", stage=3, stop=D(115), target2=D(115), target3=D(125)))
    for ticker in ("AAA", "BBB"):
        buy(v3_tx, ticker, f"{ticker}-buy")
    plan_repo.insert_event(
        v3_tx,
        {"plan_id": one["id"], "session": SESSION, "event": "weakening", "reason": "形态走弱：x", "source": "host"},
    )
    v3_tx.commit()
    bodies = [checkup_body("AAA", role="holding", trend="flat"), checkup_body("BBB", role="holding", trend="up")]

    view = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run_view(bodies))

    rows = {row["ticker"]: row for row in view["holdings"]}
    assert rows["AAA"]["stage"] == 1 and rows["AAA"]["trend_text"] == "横盘" and rows["AAA"]["warning"] == "形态走弱"
    assert rows["AAA"]["next_target"]["number"] == 2 and rows["AAA"]["next_target"]["price"] == D(115)
    assert abs(rows["AAA"]["next_target"]["pct"] - (115 / 105 - 1)) < 1e-9
    assert rows["BBB"]["stage"] == 3 and rows["BBB"]["next_target"] is None and rows["BBB"]["warning"] is None
    assert rows["BBB"]["trend_text"] == "上升"
    assert "weakening" in {e["event"] for e in plan_repo.events_on(v3_tx, SESSION)}


def test_weakening_warning_stays_for_ten_sessions_after_the_event(v3_tx):
    """形态走弱的事件只写一次，预警在持仓体检里挂 10 个交易日：事件那天起到第 10 个交易日有，之后没有。"""
    data_repo.store_bars(v3_tx, "AAA", bars(), now=NOW)
    held = plan_repo.insert_plan(v3_tx, plan("AAA"))
    buy(v3_tx, "AAA", "AAA-buy")
    first_session = add_trading_days(SESSION, -10)
    plan_repo.insert_event(
        v3_tx, {"plan_id": held["id"], "session": first_session, "event": "weakening", "reason": "x", "source": "host"}
    )
    v3_tx.commit()

    def warning():
        return brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run_view())["holdings"][0]["warning"]

    assert warning() == "形态走弱"  # 事件之后第 10 个交易日：还在
    v3_tx.execute("UPDATE v3_plan_events SET session = %s", (add_trading_days(SESSION, -11),))
    v3_tx.commit()
    assert warning() is None  # 第 11 个：撤掉


def test_signals_watchlist_stats_and_trend_changes_reach_the_view(v3_tx):
    """今天的买入信号、关注名单一行一只（有信号的在前、持仓其次）、计分表（不足 10 次标不充分）、
    和昨天比趋势变了的股票。"""
    facts_repo.insert_run(v3_tx, _run_row("run-0", PREV))
    checkup_repo.insert_checkups(
        v3_tx,
        "run-0",
        [
            {"ticker": "AAAA", "role": "watch", "status": "ok", "trend": "up", "body": checkup_body("AAAA")},
            {"ticker": "BBBB", "role": "watch", "status": "ok", "trend": "flat", "body": checkup_body("BBBB")},
        ],
    )
    from investment_assistant.db import upsert_watchlist_item

    upsert_watchlist_item(v3_tx, ticker="AAAA", industry="半导体")
    upsert_watchlist_item(v3_tx, ticker="BBBB")
    checkup_repo.insert_signals(
        v3_tx,
        [{"ticker": "BBBB", "session": SESSION, "kind": "pullback_end", "close": D("100"), "stop": D("96")}],
    )
    v3_tx.commit()
    bodies = [
        checkup_body("AAAA", trend="flat", above="118.60", below="95.00"),
        checkup_body("BBBB", trend="up", signals=[("pullback_end", "回调结束")], above="150.00"),
        checkup_body("CCCC", role="holding", trend="down", status="no_bar"),
    ]

    view = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run_view(bodies))

    assert view["first_run"] is False
    assert view["changes"]["trends"] == ["AAAA 趋势：上升 → 横盘", "BBBB 趋势：横盘 → 上升"]
    assert [row["ticker"] for row in view["watchlist"]] == ["BBBB", "CCCC", "AAAA"]
    first = view["watchlist"][0]
    assert first["signals"] == ["回调结束"] and first["above"]["price"] == "150.00" and first["industry"] is None
    assert view["watchlist"][2]["industry"] == "半导体" and view["watchlist"][2]["above"]["pct"] == D("0.186")
    assert [(row["ticker"], row["kinds"], row["outcome"]) for row in view["signals"]] == [
        ("BBBB", ["pullback_end"], None)
    ]
    stats = {row["kind"]: row for row in view["stats"]}
    assert set(stats) == {"pullback_end", "range_breakout", "oversold_base"}
    assert stats["pullback_end"]["count"] == 1 and stats["pullback_end"]["sufficient"] is False
    assert list(stats["pullback_end"]["horizons"]) == ["5", "10", "20"]
    assert view["unresolved"]["agenda"] == ["二次确认 BBBB", "一句话总结"]
    assert view["unresolved"]["missing_bars"] == ["CCCC"]  # 体检里当天缺日线的也算


def test_first_run_has_no_trend_changes(v3_tx):
    view = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run_view([checkup_body("AAAA")]))

    assert view["first_run"] is True and view["changes"]["trends"] == []


def test_view_reads_the_stored_checkups_when_the_run_carries_none(v3_tx):
    facts_repo.insert_run(v3_tx, _run_row("run-1"))
    checkup_repo.insert_checkups(
        v3_tx, "run-1", [{"ticker": "AAAA", "role": "watch", "status": "ok", "trend": "up", "body": checkup_body("AAAA")}]
    )
    v3_tx.commit()
    run = facts_repo.latest_run(v3_tx, SESSION)

    view = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run)

    assert [row["ticker"] for row in view["watchlist"]] == ["AAAA"]


def test_view_has_no_traces_of_slots_rotation_or_research(v3_tx):
    view = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run_view())

    assert not {"candidates", "research", "rotations", "dropped", "top_n"} & set(view)
    assert set(view["changes"]) == {"new_plans", "ended_plans", "holding_changes", "trends"}
    assert set(view["unresolved"]) == {"missing_bars", "agenda", "signals"}


def test_view_holds_pending_plans_and_account(v3_tx):
    """待入场计划行（三个目标位、信号类型、钱不够差多少）与账户条来自计划线与账本；一句话与页脚读当天的简报行。"""
    plan_repo.insert_plan(
        v3_tx,
        plan(
            "AAPL",
            status="pending",
            start_session=None,
            target2=D(115),
            target3=D(125),
            signal_kinds=["pullback_end"],
            sizing={"short": True, "short_amount": D("1234.50")},
        ),
    )
    buy(v3_tx, "AAPL", "a-buy")
    data_repo.store_bars(v3_tx, "AAPL", bars(), now=NOW)
    plan_repo.insert_cash_flow(
        v3_tx,
        {
            "request_id": "open-1",
            "kind": "opening",
            "amount": D(10000),
            "effective_at": datetime(2026, 11, 1, tzinfo=UTC),
            "note": "",
        },
    )
    plan_repo.upsert_brief(
        v3_tx,
        {
            "session": SESSION,
            "status": "final",
            "summary": "没有新机会，继续持有。",
            "runtime": "pi",
            "provider": "p1",
            "model": "m1",
            "usage": {"input": 10, "output": 5},
            "elapsed_seconds": 60,
        },
    )
    v3_tx.commit()

    view = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run_view())

    pending = view["pending_plans"][0]
    assert pending["ticker"] == "AAPL" and pending["shares"] == 10
    assert (pending["target2"], pending["target3"]) == (D(115), D(125))
    assert pending["signal_kinds"] == ["回调结束"] and pending["short_amount"] == D("1234.50")
    assert D(str(view["account"]["cash"])) == D(9000)  # 10000 − 10×100
    assert view["account"]["exposure"]["cap"] == D("0.8")
    assert view["summary"] == "没有新机会，继续持有。"
    assert view["footer"]["model"] == "m1" and view["footer"]["usage"]["input"] == 10
    assert view["error"] is None and view["session"] == SESSION
    assert [row["ticker"] for row in view["holdings"]] == ["AAPL"]  # 持仓行来自成交
    assert view["holdings"][0]["kind"] == "planned"  # 计划还是 pending，只是持仓在


def test_hold_position_flows_through_real_brief_path(v3_tx):
    """终审 I1：确认过止损单的持仓走真实 brief_view —— 持仓体检段开头「继续持有」、Discord 推送
    持仓操作一行；「今日操作」（第 0 段）仍只收第 1–4 条，不含第 5 条。"""
    from investment_assistant.facts.brief import discord_lines, render_brief

    data_repo.store_bars(v3_tx, "AAPL", bars(), now=NOW)
    plan_repo.insert_plan(v3_tx, plan("AAPL", confirmed_stop_order=D(96)))  # 挂单=止损 → 第 5 条
    buy(v3_tx, "AAPL", "hold-buy")
    v3_tx.commit()

    view = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run_view())

    assert view["today_actions"] == []  # 第 0 段过滤掉第 5 条（spec §11 第 0 段）
    action = view["holdings"][0]["next_action"]
    assert action["kind"] == "hold" and action["text"] == "继续持有"

    text = render_brief(view, final=True)
    holding_line = next(line for line in text.splitlines() if line.startswith("- AAPL："))
    assert holding_line.startswith("- AAPL：继续持有，")  # 每只持仓先写操作（spec §11）

    lines = discord_lines(view, brief_path="/tmp/briefs/2026-11-04.md")
    assert lines.count("AAPL：继续持有") == 1  # Discord：持仓操作各一行，且只一行
    assert lines[-1] == "简报文件：/tmp/briefs/2026-11-04.md"


def test_pending_missing_bar_flagged_in_the_signals_section(v3_tx):
    """终审 F1：待入场计划缺当日日线 → brief_view 标 missing_bar，计划行尾「缺日线，未复查」
    （spec §6.3 末段）；有当天日线的计划不带。"""
    from investment_assistant.facts.brief import render_brief

    data_repo.store_bars(v3_tx, "MSFT", bars(), now=NOW)  # 当天日线在
    data_repo.store_bars(v3_tx, "BBB", bars(end=PREV), now=NOW)  # 日线停在昨天：同样算缺
    plan_repo.insert_plan(v3_tx, plan("AAPL", status="pending", start_session=None))  # 完全没有日线
    plan_repo.insert_plan(v3_tx, plan("BBB", status="pending", start_session=None))
    plan_repo.insert_plan(v3_tx, plan("MSFT", status="pending", start_session=None))
    v3_tx.commit()

    view = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run_view())
    flags = {row["ticker"]: row["missing_bar"] for row in view["pending_plans"]}
    assert flags == {"AAPL": True, "BBB": True, "MSFT": False}

    text = render_brief(view, final=True)
    lines = {line[2:].split("（")[0]: line for line in text.splitlines() if line.startswith("- ") and "（第" in line}
    assert lines["AAPL"].endswith("，缺日线，未复查")
    assert lines["BBB"].endswith("，缺日线，未复查")
    assert "缺日线，未复查" not in lines["MSFT"]


def test_pending_plan_day_counts_the_saving_session_as_day_one(v3_tx):
    """2026-11-07 上线冒烟：当天保存的计划显示成「第 2 天」。保存当天是第 1 天，下一个交易日第 2 天。"""
    data_repo.store_bars(v3_tx, "AAPL", bars(), now=NOW)
    data_repo.store_bars(v3_tx, "MSFT", bars(), now=NOW)
    plan_repo.insert_plan(v3_tx, plan("AAPL", status="pending", start_session=None))
    plan_repo.insert_plan(v3_tx, plan("MSFT", status="pending", start_session=None, session=PREV))
    v3_tx.commit()

    view = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run_view())

    assert {row["ticker"]: row["day"] for row in view["pending_plans"]} == {"AAPL": 1, "MSFT": 2}
