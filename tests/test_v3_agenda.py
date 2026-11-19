"""The day's agenda over the v3_tx database (spec §9.3; v3.5 spec §5.4): the holdings still to review, the buy
signals still to confirm, the one-line summary and the completion test."""

from datetime import date
from decimal import Decimal as D

from checkup_support import plan_row

from investment_assistant.config import AssistantConfig
from investment_assistant.facts import agenda as facts_agenda
from investment_assistant.facts import checkup_repo, plan_repo

SESSION = date(2026, 11, 4)  # 周三
CFG = AssistantConfig()


def agenda(conn, session=SESSION):
    return facts_agenda.agenda(conn, session=session, cfg=CFG)


def signal(ticker, kind="pullback_end", **over):
    return {"ticker": ticker, "session": SESSION, "kind": kind, "close": D("100"), "stop": D("96"), **over}


def review(conn, plan_id):
    plan_repo.upsert_holding_review(
        conn,
        {
            "plan_id": plan_id,
            "session": SESSION,
            "verdict": "holds",
            "reasons": "论点仍成立",
            "counter": "",
            "refs": [],
            "agent_session": "agenda-test",
        },
    )


def test_agenda_lists_holdings_and_open_signals(v3_tx):
    """议程只有三类事：持仓复查、买入信号的二次确认、一句话；不再有再次上榜、确认名单、研究、名额与换仓。
    结果是「已有计划」「财报临近」「未处理」的信号不进议程；已由 agent 给出结论的照列、算完成。"""
    held = plan_repo.insert_plan(v3_tx, plan_row("HOLD", status="open", start_session=SESSION))
    plan_repo.insert_plan(v3_tx, plan_row("PEND"))  # 待入场计划不要复查
    checkup_repo.insert_signals(
        v3_tx,
        [
            signal("OPEN1"),
            signal("OPEN1", "range_breakout"),
            signal("DONE1", outcome="vetoed", outcome_reason="消息面有反证"),
            signal("PLAN1", outcome="planned"),
            signal("HASP1", outcome="active_plan"),
            signal("ERNG1", outcome="earnings"),
            signal("LATE1", outcome="unprocessed"),
            signal("HELD1", "trend_break"),  # 持仓信号不是买入信号
        ],
    )
    v3_tx.commit()

    result = agenda(v3_tx)

    assert set(result) == {"holdings", "signals", "summary_done", "complete"}
    assert result["holdings"] == [{"plan_id": held["id"], "ticker": "HOLD", "done": False}]
    assert result["signals"] == [
        {"ticker": "DONE1", "kinds": ["pullback_end"], "done": True},
        {"ticker": "OPEN1", "kinds": ["pullback_end", "range_breakout"], "done": False},
        {"ticker": "PLAN1", "kinds": ["pullback_end"], "done": True},
    ]
    assert result["summary_done"] is False and result["complete"] is False


def test_complete_looks_at_the_three_kinds_only(v3_tx):
    """持仓复查做完、信号都有结论、有一句话 → complete；缺哪一样都不算。"""
    held = plan_repo.insert_plan(v3_tx, plan_row("HOLD", status="open", start_session=SESSION))
    checkup_repo.insert_signals(v3_tx, [signal("OPEN1")])
    v3_tx.commit()
    assert agenda(v3_tx)["complete"] is False

    review(v3_tx, held["id"])
    plan_repo.upsert_brief(v3_tx, {"session": SESSION, "status": "draft", "summary": "今天没有新机会。"})
    v3_tx.commit()
    result = agenda(v3_tx)
    assert result["holdings"][0]["done"] is True and result["summary_done"] is True
    assert result["complete"] is False  # 信号还空着

    checkup_repo.set_outcome(v3_tx, ticker="OPEN1", session=SESSION, outcome="unknown", reason="数据不足")
    v3_tx.commit()
    result = agenda(v3_tx)
    assert result["signals"] == [{"ticker": "OPEN1", "kinds": ["pullback_end"], "done": True}]
    assert result["complete"] is True


def test_a_day_without_work_is_complete_once_the_summary_is_in(v3_tx):
    assert agenda(v3_tx) == {"holdings": [], "signals": [], "summary_done": False, "complete": False}

    plan_repo.upsert_brief(v3_tx, {"session": SESSION, "status": "draft", "summary": "无事。"})
    v3_tx.commit()

    assert agenda(v3_tx)["complete"] is True


def test_other_sessions_signals_are_not_on_todays_agenda(v3_tx):
    checkup_repo.insert_signals(v3_tx, [signal("OLDD", session=date(2026, 11, 3))])
    v3_tx.commit()

    assert agenda(v3_tx)["signals"] == []
