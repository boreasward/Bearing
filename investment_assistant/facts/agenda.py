"""The day's agenda (spec §9.3; v3.5 spec §5.4): the holdings still to review, the buy signals still to confirm,
the one-line summary, and whether the day is complete. Reads only; the agent works through it, the host judges
what belongs on it."""

from __future__ import annotations

from datetime import date, datetime

from investment_assistant.config import AssistantConfig
from investment_assistant.facts import checkup_repo, plan_repo

# 结果还空着，或当天已由 agent 给出结论的买入信号才进议程；财报临近、已有计划、未处理的不需要 agent 再做什么
AGENDA_OUTCOMES = (None, "planned", "vetoed", "unknown")


def agenda(conn, *, session: date, cfg: AssistantConfig, cutoff_at: datetime | None = None) -> dict:
    """``{"holdings": [{plan_id, ticker, done}], "signals": [{ticker, kinds, done}], "summary_done", "complete"}``.

    A signal is done once its outcome is set (``planned``, ``vetoed`` or ``unknown``); ``complete`` looks at the
    three kinds of work only. ``cfg`` and ``cutoff_at`` are accepted for the callers' common signature."""
    del cfg, cutoff_at
    reviews = plan_repo.holding_reviews(conn, session)
    holdings = [
        {"plan_id": plan["id"], "ticker": plan["ticker"], "done": plan["id"] in reviews}
        for plan in plan_repo.plans_by_status(conn, ("open",))
    ]
    by_ticker: dict[str, list[dict]] = {}
    for row in checkup_repo.signals_on(conn, session):
        if row["kind"] in checkup_repo.BUY_KINDS:
            by_ticker.setdefault(row["ticker"], []).append(row)
    signals = [
        {
            "ticker": ticker,
            "kinds": [kind for kind in checkup_repo.BUY_KINDS if any(row["kind"] == kind for row in rows)],
            "done": all(row["outcome"] is not None for row in rows),
        }
        for ticker, rows in sorted(by_ticker.items())
        if all(row["outcome"] in AGENDA_OUTCOMES for row in rows)
    ]
    brief_row = plan_repo.brief(conn, session)
    summary_done = brief_row is not None and bool(brief_row["summary"])
    return {
        "holdings": holdings,
        "signals": signals,
        "summary_done": summary_done,
        "complete": all(item["done"] for item in holdings)
        and all(item["done"] for item in signals)
        and summary_done,
    }
