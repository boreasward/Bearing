"""The watchlist overview and the single-stock page (v3.5 spec §5.1, §5.9): one row per watched stock or holding,
built from the day's stored check-ups, plus the scored signal statistics.

Read-only; the caller owns the transaction. A stock that has no stored check-up for the session (added after the
daily run) gets one computed on the fly and not stored. Prices and ratios are strings in every row."""

from __future__ import annotations

from datetime import date, datetime
from decimal import ROUND_HALF_UP, Decimal

from investment_assistant.analysis.signals import HOLD_KINDS, SIGNAL_TEXT
from investment_assistant.config import AssistantConfig
from investment_assistant.core.texts import price_text
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.checkups import OUTCOME_TEXT, checkup_for, targets, watch_items
from investment_assistant.facts.view import actions_by_ticker

INSTRUCTION_KINDS = ("stop_hit_unresolved", "sell_next_open", "target_sell")  # the next-session actions that sell
_FOUR = Decimal("0.0001")


def _run_checkups(conn, session: date) -> tuple[dict[str, dict], dict]:
    """``({ticker: stored check-up body}, the run's industry table)`` of the session's latest run."""
    run = facts_repo.latest_run(conn, session)
    if run is None:
        return {}, {}
    bodies = {row["ticker"]: row["body"] for row in checkup_repo.checkups(conn, run["run_id"])}
    return bodies, (run.get("factors") or {}).get("industry") or {}


def _nearest(levels: dict, close: Decimal, side: str) -> dict | None:
    found = levels.get(side) or []
    if not found:
        return None
    price = Decimal(found[0]["price"])
    pct = None if not close else ((price - close) / close).quantize(_FOUR, ROUND_HALF_UP)
    return {"price": found[0]["price"], "text": found[0]["text"], "pct": None if pct is None else f"{pct:f}"}


def _today(body: dict, action: dict | None) -> dict:
    """What today asks of the stock: a buy signal, a sell instruction, a warning, or nothing."""
    buy = [signal for signal in body["signals"] if signal["kind"] in checkup_repo.BUY_KINDS]
    if buy:
        return {"kind": "signal", "text": "、".join(signal["text"] for signal in buy)}
    if action is not None and action["kind"] in INSTRUCTION_KINDS:
        text = action["text"]
        if action["kind"] == "sell_next_open" and action.get("reason"):
            text = f"{text}：{action['reason']}"
        return {"kind": "instruction", "text": text}
    if any(signal["kind"] == "weakening" for signal in body["signals"]):
        return {"kind": "warning", "text": SIGNAL_TEXT["weakening"]}
    return {"kind": "none", "text": None}


def _item(body: dict, *, watch: dict | None, plan: dict | None, action: dict | None) -> dict:
    close = Decimal(body["close"]) if body.get("close") else None
    levels = body["levels"]
    thesis = (watch or {}).get("thesis") or (plan or {}).get("thesis")
    return {
        "ticker": body["ticker"],
        "industry": (watch or {}).get("industry"),
        "chain_note": (watch or {}).get("chain_note"),
        "thesis": thesis,
        "role": body["role"],
        "status": body["status"],
        "trend": body["trend"],
        "trend_text": body["trend_text"],
        "today": _today(body, action),
        "nearest": {
            "above": _nearest(levels, close, "above") if close else None,
            "below": _nearest(levels, close, "below") if close else None,
        },
        "plan_id": None if plan is None else plan["id"],
    }


def _gap(item: dict) -> Decimal | None:
    gaps = [abs(Decimal(side["pct"])) for side in item["nearest"].values() if side and side["pct"] is not None]
    return min(gaps) if gaps else None


def _sort_key(item: dict):
    gap = _gap(item)
    return (
        item["today"]["kind"] not in ("signal", "instruction"),
        item["role"] != "holding",
        gap is None,
        gap if gap is not None else Decimal(0),
        item["ticker"],
    )


def _context(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> dict:
    stored, industry = _run_checkups(conn, session)
    return {
        "stored": stored,
        "industry": industry,
        "roles": targets(conn),
        "watch": {row["ticker"].upper(): row for row in watch_items(conn)},
        "plans": {plan["ticker"].upper(): plan for plan in plan_repo.plans_by_status(conn, plan_repo.ACTIVE)},
        "actions": actions_by_ticker(conn, session=session, cutoff_at=cutoff_at, cfg=cfg),
    }


def _body(conn, ctx: dict, ticker: str, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> dict:
    stored = ctx["stored"].get(ticker)
    if stored is not None:
        return stored
    return checkup_for(
        conn, ticker, ctx["roles"][ticker], session=session, cutoff_at=cutoff_at, cfg=cfg, industry=ctx["industry"]
    )


def _row(conn, ctx: dict, ticker: str, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> dict:
    body = _body(conn, ctx, ticker, session=session, cutoff_at=cutoff_at, cfg=cfg)
    return _item(body, watch=ctx["watch"].get(ticker), plan=ctx["plans"].get(ticker), action=ctx["actions"].get(ticker))


def overview(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> dict:
    """The watchlist page: every watched stock and every holding, signals and instructions first, then holdings,
    then by distance to the nearest key level."""
    ctx = _context(conn, session=session, cutoff_at=cutoff_at, cfg=cfg)
    items = [_row(conn, ctx, ticker, session=session, cutoff_at=cutoff_at, cfg=cfg) for ticker in sorted(ctx["roles"])]
    items.sort(key=_sort_key)
    return {"session": session, "cap": cfg.v3.watch_cap, "items": items}


def signal_stats(conn, cfg: AssistantConfig) -> dict:
    """The scored signals: one row per kind (the three buy signals always, a hold signal once it has occurred) with
    its count, whether the sample is big enough, and per horizon ``n`` scored, ``wins`` and ``mean``."""
    found: dict[str, dict] = {}
    for row in checkup_repo.signal_stats(conn):
        item = found.setdefault(row["kind"], {"count": row["count"], "horizons": {}})
        item["horizons"][str(row["horizon"])] = {"n": row["n"], "wins": row["wins"], "mean": row["mean"]}
    kinds = []
    for kind in (*checkup_repo.BUY_KINDS, *(k for k in HOLD_KINDS if k in found)):
        item = found.get(kind, {"count": 0, "horizons": {}})
        kinds.append(
            {
                "kind": kind,
                "text": SIGNAL_TEXT[kind],
                "count": item["count"],
                "sufficient": item["count"] >= cfg.v3.signal_min_sample,
                "horizons": {
                    str(h): item["horizons"].get(str(h), {"n": 0, "wins": 0, "mean": None})
                    for h in cfg.v3.signal_horizons
                },
            }
        )
    return {"kinds": kinds}


def signals_today(conn, session: date) -> list[dict]:
    """The day's buy signals, one row per stock: the kinds, the signal-day close, the stop and the outcome so far
    (``outcome`` is None while the agent has not settled it) with the plan it became."""
    by_ticker: dict[str, list[dict]] = {}
    for row in checkup_repo.signals_on(conn, session):
        if row["kind"] in checkup_repo.BUY_KINDS:
            by_ticker.setdefault(row["ticker"], []).append(row)
    rows = []
    for ticker, found in sorted(by_ticker.items()):
        found.sort(key=lambda row: checkup_repo.BUY_KINDS.index(row["kind"]))
        first = found[0]
        rows.append(
            {
                "ticker": ticker,
                "kinds": [row["kind"] for row in found],
                "kind_texts": [SIGNAL_TEXT[row["kind"]] for row in found],
                "close": price_text(first["close"]),
                "stop": None if first["stop"] is None else price_text(first["stop"]),
                "outcome": first["outcome"],
                "outcome_text": OUTCOME_TEXT.get(first["outcome"]) if first["outcome"] else None,
                "reason": first["outcome_reason"],
                "plan_id": first["plan_id"],
            }
        )
    return rows


def detail(conn, ticker: str, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> dict | None:
    """One stock's page: ``item``, the stored (or on-the-fly) ``checkup``, the active ``plan`` row (or None) and
    ``stats`` of the kinds of signal the stock shows today. None when the stock is neither watched nor held."""
    ticker = ticker.upper()
    ctx = _context(conn, session=session, cutoff_at=cutoff_at, cfg=cfg)
    if ticker not in ctx["roles"]:
        return None
    body = _body(conn, ctx, ticker, session=session, cutoff_at=cutoff_at, cfg=cfg)
    item = _item(body, watch=ctx["watch"].get(ticker), plan=ctx["plans"].get(ticker), action=ctx["actions"].get(ticker))
    shown = {signal["kind"] for signal in body["signals"]}
    stats = [row for row in signal_stats(conn, cfg)["kinds"] if row["kind"] in shown]
    return {"item": item, "checkup": body, "plan": ctx["plans"].get(ticker), "stats": stats}
