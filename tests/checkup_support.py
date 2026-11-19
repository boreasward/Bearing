"""Seeding for the v3.5 daily-flow tests over the disposable database: synthetic check-up shapes stored as daily
bars on real trading days, an opening account and a holding, and one plan row."""

from __future__ import annotations

from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

from bars_support import make_bars, pullback_bars

from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo

SESSION = date(2026, 11, 4)  # 周三
NOW = datetime(2026, 11, 5, 3, 30, tzinfo=UTC)  # 北京 11:30
SEEN = NOW - timedelta(hours=2)  # 日线入库时刻（早于 NOW）
OPEN_DAY = date(2026, 10, 28)


def rows_of(shape: list[dict], *, end: date = SESSION, scale: float = 1.0, split_from: int | None = None,
            split_factor: float = 1.0) -> list[dict]:
    """``make_bars`` output re-dated to the real trading days ending at ``end`` and shaped for ``store_bars``.

    ``scale`` multiplies prices (a pre-split basis); ``split_from`` is the index of the split day: its row and
    every later one carry ``split_factor``."""
    n = len(shape)
    out = []
    for i, bar in enumerate(shape):
        price = {key: float(bar[key]) * scale for key in ("open", "high", "low", "close")}
        out.append(
            {
                "price_date": add_trading_days(end, -(n - 1 - i)),
                **price,
                "adj_close": price["close"],
                "volume": int(bar["volume"]),
                "split_factor": split_factor if split_from is not None and i >= split_from else 1.0,
            }
        )
    return out


def store(conn, ticker: str, shape: list[dict], *, end: date = SESSION, now: datetime = SEEN, **kw) -> list[dict]:
    rows = rows_of(shape, end=end, **kw)
    data_repo.store_bars(conn, ticker, rows, now=now)
    return rows


def flat(n: int = 80, price: float = 100.0, volume: int = 1000) -> list[dict]:
    return make_bars([price] * n, volumes=[volume] * n)


def signal_shape() -> list[dict]:
    """80 sessions whose last one is a pullback-end signal day (see ``bars_support.pullback_bars``)."""
    return pullback_bars()


def quiet_shape() -> list[dict]:
    """The same uptrend the day before the signal: trend up, no signal today."""
    return pullback_bars()[:-1]


def watch(conn, ticker: str, **fields) -> None:
    from investment_assistant.db import upsert_watchlist_item

    upsert_watchlist_item(conn, ticker=ticker, **fields)


def opening(conn, amount=100000) -> None:
    plan_repo.insert_cash_flow(
        conn,
        {
            "request_id": "seed-opening",
            "kind": "opening",
            "amount": D(amount),
            "effective_at": datetime(2026, 10, 1, 14, tzinfo=UTC),
            "note": "",
        },
    )


def buy(conn, ticker: str, request_id: str, *, quantity=10, price=D(100), day=datetime(2026, 10, 28, 15, tzinfo=UTC)):
    return facts_repo.insert_trade(
        conn,
        {
            "request_id": request_id,
            "ticker": ticker,
            "side": "buy",
            "quantity": quantity,
            "price": price,
            "executed_at": day,
        },
    )


def plan_row(ticker: str, **over) -> dict:
    """A v3_plans row (migration 034 shape plus the 040 columns); ``over`` overrides any field."""
    row = {
        "session": date(2026, 10, 27),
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
        "valid_from": OPEN_DAY,
        "valid_until": date(2026, 11, 9),
        "shares": None,
        "sizing": {},
        "warnings": [],
        "thesis": "论点",
        "invalidation": "作废条件",
        "counter": "",
        "refs": [],
        "agent_session": "seed",
        "status": "pending",
        "kind": "planned",
    }
    row.update(over)
    return row
