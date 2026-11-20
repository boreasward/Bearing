"""v3.6 backtest storage (migration 041). Callers own transactions, as every layer repo.

The bars live in their own table and are replaced a ticker at a time; ``price_bars`` is never touched. Only a run
that finished ``done`` is visible (``latest_done_run``). Prices and ratios come back as ``Decimal``, sessions as
``date``; inside the ``levels`` and ``sells`` JSONB they are stored as strings and converted back on read."""

from __future__ import annotations

import json
from datetime import date, datetime
from decimal import Decimal
from typing import Any

from investment_assistant.core.dbutil import _all, _one, _plan_json

_TABLES = ("v3_backtest_bars", "v3_backtest_runs", "v3_backtest_trades")
_BAR_KEYS = ("price_date", "open", "high", "low", "close", "adj_close", "volume")
_TRADE_COLUMNS = (
    "ticker", "session", "control", "kinds", "close", "atr", "levels", "status", "reason", "fill_session",
    "fill_price", "sells", "exit_session", "exit_reason", "sessions_held", "stage", "r_gross", "r_net", "ret5",
    "ret10", "ret20", "regime", "industry", "industry_tier", "atr_pct", "off_high", "trend",
)  # fmt: skip
_RUN_END_STATUSES = ("done", "failed")


def tables_ready(conn) -> bool:
    """True when all three tables exist (migration 041 ran). Never raises on a missing table."""
    row = conn.execute(
        "SELECT to_regclass(%s) IS NOT NULL AND to_regclass(%s) IS NOT NULL AND to_regclass(%s) IS NOT NULL",
        list(_TABLES),
    ).fetchone()
    return bool(row[0])


def replace_bars(conn, ticker: str, rows: list[dict], *, fetched_at: datetime) -> int:
    """Swap one ticker's bars for ``rows`` (each with ``price_date``, ``open``, ``high``, ``low``, ``close``,
    ``adj_close`` and ``volume``) in the caller's transaction; an empty ``rows`` or a row missing a key raises and
    deletes nothing."""
    if not rows:
        raise ValueError(f"no bars to store for {ticker}; the stored bars are kept")
    values = [[ticker, *(row[key] for key in _BAR_KEYS), fetched_at] for row in rows]  # a missing key raises here
    with conn.transaction(), conn.cursor() as cur:  # atomic on its own: a savepoint inside the caller's transaction
        cur.execute("DELETE FROM v3_backtest_bars WHERE ticker = %s", (ticker,))
        cur.executemany(
            "INSERT INTO v3_backtest_bars (ticker, price_date, open, high, low, close, adj_close, volume, fetched_at) "
            "VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s)",
            values,
        )
    return len(rows)


def read_bars(conn, ticker: str) -> list[dict]:
    """One ticker's stored bars, oldest first, in the daily-bar shape (keys ``price_date``, ``open``, ``high``,
    ``low``, ``close``, ``adj_close``, ``volume``; ``adj_close`` is what breadth and industry strength read)."""
    return _all(
        conn,
        "SELECT price_date, open, high, low, close, adj_close, volume FROM v3_backtest_bars WHERE ticker = %s "
        "ORDER BY price_date",
        (ticker,),
    )


def bar_tickers(conn) -> dict[str, datetime]:
    """Every ticker that has bars, with the time its bars were fetched."""
    rows = _all(conn, "SELECT ticker, max(fetched_at) AS fetched_at FROM v3_backtest_bars GROUP BY ticker", ())
    return {row["ticker"]: row["fetched_at"] for row in rows}


def start_run(conn, *, params: dict) -> int:
    row = _one(
        conn, "INSERT INTO v3_backtest_runs (status, params) VALUES ('running', %s::jsonb) RETURNING id",
        (_plan_json(params),),
    )  # fmt: skip
    return row["id"]


def add_trades(conn, run_id: int, rows: list[dict]) -> int:
    """Store trade rows (signals and controls) under a run; returns how many."""
    values = []
    for row in rows:
        stored = {name: row.get(name) for name in _TRADE_COLUMNS}
        stored["levels"] = _json_or_none(_encode_levels(stored["levels"]))
        stored["sells"] = json.dumps(_encode_sells(stored["sells"] or []), ensure_ascii=False)
        stored["kinds"] = list(row.get("kinds") or [])
        stored["control"] = bool(row.get("control"))
        values.append([run_id, *(stored[name] for name in _TRADE_COLUMNS)])
    marks = ", ".join(["%s"] * len(_TRADE_COLUMNS))
    names = ", ".join(f'"{name}"' for name in _TRADE_COLUMNS)
    with conn.cursor() as cur:
        # pi-lens-ignore: python-sql-injection -- column names come from the module constant, values are %s parameters
        cur.executemany(f"INSERT INTO v3_backtest_trades (run_id, {names}) VALUES (%s, {marks})", values)
    return len(values)


def finish_run(
    conn, run_id: int, *, status: str, through: date | None, summary: dict | None, report: dict
) -> None:
    """End a running run as ``done`` or ``failed``; ``summary`` and ``through`` stay empty for a failed one."""
    if status not in _RUN_END_STATUSES:
        raise ValueError(f"a run ends as one of {_RUN_END_STATUSES}, not {status!r}")
    with conn.cursor() as cur:
        cur.execute(
            "UPDATE v3_backtest_runs SET status = %s, through = %s, summary = %s::jsonb, report = %s::jsonb, "
            "finished_at = now() WHERE id = %s AND status = 'running'",
            (status, through, None if summary is None else _plan_json(summary), _plan_json(report), run_id),
        )
        if cur.rowcount != 1:
            raise ValueError(f"backtest run {run_id} is not a running run")


def latest_done_run(conn) -> dict | None:
    """The newest run that finished ``done``; running and failed runs are invisible."""
    return _one(
        conn,
        "SELECT id, through, params, summary, report, finished_at FROM v3_backtest_runs WHERE status = 'done' "
        "ORDER BY id DESC LIMIT 1",
        (),
    )


def ticker_trades(conn, run_id: int, ticker: str, *, limit: int = 10) -> tuple[list[dict], int]:
    """The ticker's signal trades in a run (controls left out), newest signal day first, and how many there are."""
    names = ", ".join(f'"{name}"' for name in _TRADE_COLUMNS)
    # pi-lens-ignore: python-sql-injection -- column names come from the module constant, values are %s parameters
    rows = _all(
        conn,
        f"SELECT {names} FROM v3_backtest_trades WHERE run_id = %s AND ticker = %s AND NOT control "
        "ORDER BY session DESC, id LIMIT %s",
        (run_id, ticker, limit),
    )
    total = _one(
        conn,
        "SELECT count(*) AS n FROM v3_backtest_trades WHERE run_id = %s AND ticker = %s AND NOT control",
        (run_id, ticker),
    )["n"]
    return [_decode_trade(row) for row in rows], total


# -- the JSONB columns: Decimals and dates go in as strings and come back as Decimal and date
def _text(value: Any) -> Any:
    if isinstance(value, Decimal):
        return format(value, "f")
    if isinstance(value, (date, datetime)):
        return value.isoformat()
    return value


def _encode_levels(levels: dict | None) -> dict | None:
    return None if levels is None else {key: _text(value) for key, value in levels.items()}


def _encode_sells(sells: list[dict]) -> list[dict]:
    return [{key: _text(value) for key, value in sell.items()} for sell in sells]


def _json_or_none(value: Any) -> str | None:
    return None if value is None else json.dumps(value, ensure_ascii=False)


def _decode_trade(row: dict) -> dict:
    if row["levels"] is not None:
        row["levels"] = {key: None if value is None else Decimal(value) for key, value in row["levels"].items()}
    row["sells"] = [
        {
            **sell,
            "session": None if sell.get("session") is None else date.fromisoformat(sell["session"]),
            "price": None if sell.get("price") is None else Decimal(sell["price"]),
        }
        for sell in row["sells"]
    ]
    return row
