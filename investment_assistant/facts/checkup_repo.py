"""v3.5 daily check-up and signal SQL (migration 040). Callers own transactions, as every layer repo.

``v3_checkups`` is append-only (a rerun of the same run id and ticker leaves the old row alone); ``v3_signals``
rows are inserted once per (ticker, session, kind), and only their outcome and later returns are filled in."""

from __future__ import annotations

from datetime import date
from decimal import Decimal

from investment_assistant.core.dbutil import _all, _one, _plan_json

_CHECKUP_COLUMNS = "id, run_id, session, ticker, role, status, trend, body, created_at"
_SIGNAL_COLUMNS = (
    "id, ticker, session, kind, close, stop, outcome, outcome_reason, plan_id, ret5, ret10, ret20, created_at"
)
BUY_KINDS = ("pullback_end", "range_breakout", "oversold_base")  # the signals that can become a plan
HORIZON_COLUMNS = {5: "ret5", 10: "ret10", 20: "ret20"}  # the days after the signal that get a scored return


def insert_checkups(conn, run_id: str, rows: list[dict]) -> int:
    """Store one run's check-ups; a (run_id, ticker) already there is left as it was. Returns the rows added.

    Each row needs ``ticker``, ``role``, ``status``, ``trend`` and ``body`` (the check-up JSON); ``session``
    defaults to ``body["session"]``."""
    added = 0
    for row in rows:
        body = row["body"]
        with conn.cursor() as cur:
            cur.execute(
                "INSERT INTO v3_checkups (run_id, session, ticker, role, status, trend, body) "
                "VALUES (%s, %s, %s, %s, %s, %s, %s::jsonb) ON CONFLICT (run_id, ticker) DO NOTHING",
                [
                    run_id,
                    row.get("session") or body["session"],
                    row["ticker"],
                    row["role"],
                    row["status"],
                    row["trend"],
                    _plan_json(body),
                ],
            )
            added += cur.rowcount
    return added


def checkups(conn, run_id: str) -> list[dict]:
    """Every check-up of one run, by ticker."""
    return _all(conn, f"SELECT {_CHECKUP_COLUMNS} FROM v3_checkups WHERE run_id = %s ORDER BY ticker", (run_id,))


def checkup_of(conn, run_id: str, ticker: str) -> dict | None:
    return _one(
        conn,
        f"SELECT {_CHECKUP_COLUMNS} FROM v3_checkups WHERE run_id = %s AND ticker = %s",
        (run_id, ticker),
    )


def insert_signals(conn, rows: list[dict]) -> list[dict]:
    """Record signals; one that is already there for (ticker, session, kind) is not touched.

    Returns every signal row of those tickers on those sessions (old and new), by ticker and kind."""
    for row in rows:
        with conn.cursor() as cur:
            cur.execute(
                "INSERT INTO v3_signals (ticker, session, kind, close, stop, outcome, outcome_reason, plan_id) "
                "VALUES (%s, %s, %s, %s, %s, %s, %s, %s) ON CONFLICT (ticker, session, kind) DO NOTHING",
                [
                    row["ticker"],
                    row["session"],
                    row["kind"],
                    row["close"],
                    row.get("stop"),
                    row.get("outcome"),
                    row.get("outcome_reason"),
                    row.get("plan_id"),
                ],
            )
    keys = sorted({(row["ticker"], row["session"]) for row in rows})
    if not keys:
        return []
    return _all(
        conn,
        f"SELECT {_SIGNAL_COLUMNS} FROM v3_signals WHERE (ticker, session) IN "
        "(SELECT * FROM unnest(%s::text[], %s::date[])) ORDER BY session, ticker, kind",
        ([ticker for ticker, _ in keys], [session for _, session in keys]),
    )


def signals_on(conn, session: date) -> list[dict]:
    return _all(
        conn, f"SELECT {_SIGNAL_COLUMNS} FROM v3_signals WHERE session = %s ORDER BY ticker, kind", (session,)
    )


def has_buy_signal(conn, ticker: str, session: date) -> bool:
    """Whether the daily job recorded a buy signal for ``ticker`` on ``session`` (whatever its outcome)."""
    row = _one(
        conn,
        "SELECT 1 AS found FROM v3_signals WHERE ticker = %s AND session = %s AND kind = ANY(%s) LIMIT 1",
        (ticker, session, list(BUY_KINDS)),
    )
    return row is not None


def set_outcome(conn, *, ticker: str, session: date, outcome: str, reason: str | None = None, plan_id=None) -> int:
    """Settle the day's buy signals of one ticker; only those still open (no outcome, or ``unprocessed``) change.

    A later confirmation in chat can therefore still settle a signal the daily run left ``unprocessed``, while
    an ``active_plan`` or ``earnings`` one, and the holding signals, stay as they are. The one exception: a
    ``planned`` outcome also replaces ``vetoed`` and ``unknown`` (a confirm in chat after the brief's veto wins, so
    the score matches the plan that exists). Returns the rows changed."""
    replaceable = ("vetoed", "unknown") if outcome == "planned" else ()
    with conn.cursor() as cur:
        cur.execute(
            "UPDATE v3_signals SET outcome = %s, outcome_reason = %s, plan_id = %s "
            "WHERE ticker = %s AND session = %s AND kind = ANY(%s) "
            "AND (outcome IS NULL OR outcome = 'unprocessed' OR outcome = ANY(%s))",
            [outcome, reason, plan_id, ticker, session, list(BUY_KINDS), list(replaceable)],
        )
        return cur.rowcount


def close_unprocessed(conn, session: date) -> int:
    """Mark the day's buy signals that nothing settled as ``unprocessed`` (a day without a model). Returns the count."""
    with conn.cursor() as cur:
        cur.execute(
            "UPDATE v3_signals SET outcome = 'unprocessed' "
            "WHERE session = %s AND kind = ANY(%s) AND outcome IS NULL",
            [session, list(BUY_KINDS)],
        )
        return cur.rowcount


def pending_returns(conn) -> list[dict]:
    """Signals that still lack at least one of the 5, 10 or 20 day returns, oldest first."""
    return _all(
        conn,
        f"SELECT {_SIGNAL_COLUMNS} FROM v3_signals "
        "WHERE ret5 IS NULL OR ret10 IS NULL OR ret20 IS NULL ORDER BY session, id",
        [],
    )


def set_return(conn, signal_id: int, horizon: int, value: Decimal) -> None:
    """Fill one return (``horizon`` days after the signal); a return already there is not overwritten."""
    column = HORIZON_COLUMNS.get(horizon)
    if column is None:
        raise ValueError(f"horizon must be one of {sorted(HORIZON_COLUMNS)}, got {horizon!r}")
    with conn.cursor() as cur:
        # pi-lens-ignore: python-sql-injection -- column comes from the fixed HORIZON_COLUMNS map, value is a parameter
        cur.execute(f"UPDATE v3_signals SET {column} = %s WHERE id = %s AND {column} IS NULL", [value, signal_id])


def signal_stats(conn) -> list[dict]:
    """Per signal kind and horizon: ``count`` signals of the kind, ``n`` with a return, ``wins`` (return > 0), ``mean``.

    One row per (kind, horizon) for each kind that has signals; ``mean`` is None while ``n`` is 0."""
    rows: list[dict] = []
    for horizon, column in HORIZON_COLUMNS.items():
        # pi-lens-ignore: python-sql-injection -- column comes from the fixed HORIZON_COLUMNS map
        rows += _all(
            conn,
            f"SELECT kind, %s::int AS horizon, count(*) AS count, count({column}) AS n, "
            f"count(*) FILTER (WHERE {column} > 0) AS wins, avg({column}) AS mean "
            "FROM v3_signals GROUP BY kind",
            (horizon,),
        )
    return sorted(rows, key=lambda row: (row["kind"], row["horizon"]))
