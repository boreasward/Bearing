"""Seeds of the v3.6 read-side tests: a finished backtest run written through the repository, its summary built by
``summarize`` from hand-made trade rows (Decimal and date values, as the replay produces them)."""

from __future__ import annotations

import dataclasses
from datetime import date, timedelta
from decimal import Decimal

from investment_assistant.analysis.backtest_stats import summarize
from investment_assistant.config import AssistantConfig
from investment_assistant.facts import backtest_repo
from investment_assistant.facts.checkups import signal_params

THROUGH = date(2026, 11, 19)


def run_params(cfg: AssistantConfig | None = None) -> dict:
    """The params a run records (the shape ``facts.backtest`` writes): signal parameters as strings, costs, pool."""
    cfg = cfg or AssistantConfig()
    return {
        "start": "2016-01-04", "fetch_start": cfg.backtest.fetch_start, "pool_as_of": "2026-11-20", "pool_size": 521,
        "min_sample": cfg.backtest.min_sample,
        "signals": {key: str(value) for key, value in dataclasses.asdict(signal_params(cfg)).items()},
        "slippage": "0.0005", "hold_cap": cfg.backtest.hold_cap, "control_per_year": 4, "control_stop_atr": "2.0",
        "control_seed": 20261120, "valid_sessions": cfg.v3.valid_sessions, "window": 320, "zone_fill": True,
    }  # fmt: skip


def trade(i=0, *, kinds=("pullback_end",), regime="risk_on", industry="电子", r="1.00", status="exited", ticker=None,
          control=False, session=None, held=5, exit_reason="trailing_stop", **over) -> dict:  # fmt: skip
    """One trade row. Fills are ten days apart from 2020-01-01; ``r`` is the net R (kept only on exited trades)."""
    fill = date(2020, 1, 1) + timedelta(days=10 * i)
    row = {
        "ticker": ticker or f"T{i % 7}", "session": session or fill, "control": control, "kinds": list(kinds),
        "close": Decimal("100.00"), "atr": Decimal("2.00"), "levels": None, "status": status, "reason": None,
        "fill_session": fill if status in ("exited", "unfinished") else None,
        "fill_price": Decimal("100.00") if status in ("exited", "unfinished") else None, "sells": [],
        "exit_session": fill + timedelta(days=held) if status == "exited" else None,
        "exit_reason": exit_reason if status == "exited" else None,
        "sessions_held": held if status in ("exited", "unfinished") else None, "stage": 1,
        "r_gross": Decimal(r) if status == "exited" else None, "r_net": Decimal(r) if status == "exited" else None,
        "ret5": Decimal("0.010"), "ret10": Decimal("0.020"), "ret20": Decimal("0.030"),
        "regime": regime, "industry": industry, "industry_tier": "favorable",
        "atr_pct": Decimal("0.02"), "off_high": Decimal("-0.05"), "trend": "up",
    }  # fmt: skip
    row.update(over)
    return row


def fills(n, *, start=0, **kw) -> list[dict]:
    """``n`` exited trades: two of every three win 1R, the third loses 1R (average R = 1/3)."""
    return [trade(start + i, r="1.00" if i % 3 else "-1.00", **kw) for i in range(n)]


def control_fills(n, **kw) -> list[dict]:
    """``n`` exited control trades of (risk_on, 电子): every fourth wins 1R, the rest lose half an R, 20-day return 1%."""
    return [
        trade(100 + i, kinds=(), control=True, r="1.00" if i % 4 == 0 else "-0.50", ret20=Decimal("0.010"), **kw)
        for i in range(n)
    ]


def seed_run(conn, cfg: AssistantConfig | None = None, *, trades=None, controls=None, through=THROUGH, params=None,
             report=None) -> int:  # fmt: skip
    """Write a finished run. The default content: 40 pullback_end fills in (risk_on, 电子) and 40 control fills of
    the same cell (``control_fills``), which make the whole fallback chain usable for ``pullback_end``."""
    cfg = cfg or AssistantConfig()
    trades = fills(40) if trades is None else trades
    controls = control_fills(40) if controls is None else controls
    run_id = backtest_repo.start_run(conn, params=params or run_params(cfg))
    backtest_repo.add_trades(conn, run_id, [*trades, *controls])
    backtest_repo.finish_run(
        conn, run_id, status="done", through=through,
        summary=summarize(trades, controls, min_sample=cfg.backtest.min_sample),
        report=report if report is not None else {
            "failed": ["XXXX"], "errors": {}, "tickers": sorted({row["ticker"] for row in [*trades, *controls]}),
            "counts": {"signals": len(trades), "controls": len(controls), "unfinished": 0},
        },
    )  # fmt: skip
    return run_id


def changed_signals_cfg(cfg: AssistantConfig | None = None) -> AssistantConfig:
    """The config with one signal parameter changed (``swing_k`` 3 → 4)."""
    cfg = cfg or AssistantConfig()
    return dataclasses.replace(cfg, v3=dataclasses.replace(cfg.v3, signals={**cfg.v3.signals, "swing_k": 4}))
