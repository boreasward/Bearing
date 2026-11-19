"""Seeding for the v3.5 tool and API tests: a day's run with stored check-ups and recorded signals over the
disposable database. ``seed_day`` stores the synthetic shapes of ``checkup_support`` (a pullback-end signal on the
last day, or the quiet uptrend the day before), builds the check-ups the way the daily job does, stores them and
records the signals."""

from __future__ import annotations

from checkup_support import NOW, SESSION, flat, opening, quiet_shape, signal_shape, store, watch
from seed_support import run_row

from investment_assistant.config import AssistantConfig
from investment_assistant.facts import checkup_repo
from investment_assistant.facts import checkups as facts_checkups
from investment_assistant.facts import repo as facts_repo
from investment_assistant.toolsurface.dispatch import call
from investment_assistant.toolsurface.env import make_env

CFG = AssistantConfig()
RUN_ID = "run-1"


def seed_day(conn, signal=("AAAA",), quiet=(), *, account=True, industry="半导体设备"):
    """The day's data: ``signal`` tickers show a pullback-end signal today, ``quiet`` ones an uptrend without one.
    Every ticker is on the watchlist. Returns the stored check-up bodies."""
    for ticker in signal:
        watch(conn, ticker, industry=industry, chain_note="设备龙头", thesis="设备扩产受益")
        store(conn, ticker, signal_shape())
    for ticker in quiet:
        watch(conn, ticker)
        store(conn, ticker, quiet_shape())
    store(conn, "SPY", flat())
    if account:
        opening(conn)
    facts_repo.insert_run(conn, run_row(RUN_ID, SESSION, factors={"industry": {}}))
    rows = facts_checkups.build(conn, session=SESSION, cutoff_at=NOW, cfg=CFG, industry={})
    checkup_repo.insert_checkups(
        conn,
        RUN_ID,
        [{"ticker": r["ticker"], "role": r["role"], "status": r["status"], "trend": r["trend"], "body": r} for r in rows],
    )
    facts_checkups.record_signals(conn, session=SESSION, cutoff_at=NOW, cfg=CFG, rows=rows)
    conn.commit()
    return rows


def tool_env(mode="brief", agent="t-agent"):
    return make_env(session=SESSION, mode=mode, agent_session=agent, cfg=CFG, now=NOW)


def confirm(env, ticker, verdict="confirm"):
    """Save a verdict after a real read call, so the refs point at it."""
    ref = call(env, "get_market", {})["ref"]
    result = call(
        env,
        "save_verdict",
        {"ticker": ticker, "verdict": verdict, "reasons": "理由充分，形态与行业共振", "refs": [ref]},
    )
    assert "data" in result, result
    return result
