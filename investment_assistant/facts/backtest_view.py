"""What the plans, the brief, the chat tool and the backtest page read of the v3.6 backtest (v3.6 spec §5.6–§5.8).

Everything here reads only the last run that finished ``done`` and degrades quietly: before migration 041 has run, or
before any run exists, every view answers ``no_run`` and raises nothing (the daily job calls this while it renders
the brief). A run whose recorded parameters differ from the current configuration is not shown (``stale_params``):
the numbers would belong to rules that are no longer the rules. That includes a run made before the zone fill (no
``zone_fill`` in its parameters).

All four views are plain JSON-ready dicts: ratios, prices and R are strings, counts are integers, a missing value is
None, dates are ISO strings. The shapes are the plan's interface contract."""

from __future__ import annotations

import dataclasses
from datetime import date, datetime, timedelta
from decimal import ROUND_HALF_UP, Decimal, InvalidOperation

from investment_assistant.analysis.backtest_stats import pick
from investment_assistant.analysis.signals import BUY_KINDS, SIGNAL_TEXT
from investment_assistant.config import AssistantConfig
from investment_assistant.core.texts import CONTROL_ALL_TEXT, REGIME_LABEL_TEXT
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import is_trading_day
from investment_assistant.facts import backtest_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.checkups import signal_params

STATUS_NOTE = {
    "no_run": "还没有回测结果",
    "stale_params": "信号参数已变，需要重跑回测",
    "insufficient": "样本不足",
}
NOT_FROM_SIGNAL_NOTE = "这份计划不是由买入信号生成的"
NOT_IN_RUN_NOTE = "上次回测不含这只股票，重跑后才有"
PAGE_NOTES = ["数字来自今天的成分股，偏乐观", "不含 agent 二次确认和财报回避", "规则未经样本外验证"]
STATUS_TEXT = {"exited": "已结束", "unfinished": "进行中", "not_filled": "未成交", "skipped": "已有计划"}
EXIT_REASON_TEXT = {
    "initial_stop": "初始止损",
    "trailing_stop": "移动止损",
    "trend_broken": "趋势破坏",
    "cap": "到上限",
}
OPTIMISTIC_KIND = "oversold_base"
HISTORY_LIMIT = 10
_HORIZONS = ("5", "10", "20")


# ---------------------------------------------------------------- the visible run

def _same(stored, current) -> bool:
    """Two recorded parameter values are the same: numerically when both read as numbers (0.5 and "0.50"), by their
    text otherwise."""
    try:
        return Decimal(str(stored)) == Decimal(str(current))
    except InvalidOperation:
        return str(stored) == str(current)


def first_session(day: date) -> date:
    """The first trading day on or after ``day``: where a run's signals start, and what its params record."""
    while not is_trading_day(day):
        day += timedelta(days=1)
    return day


def _params_match(params: dict, cfg: AssistantConfig) -> bool:
    current = {key: str(value) for key, value in dataclasses.asdict(signal_params(cfg)).items()}
    stored = params.get("signals")
    if not isinstance(stored, dict) or set(stored) != set(current):
        return False
    if not all(_same(stored[key], value) for key, value in current.items()):
        return False
    scalars = {
        "slippage": cfg.backtest.slippage,
        "hold_cap": cfg.backtest.hold_cap,
        "valid_sessions": cfg.v3.valid_sessions,
        "control_stop_atr": cfg.backtest.control_stop_atr,
        "min_sample": cfg.backtest.min_sample,
        "control_per_year": cfg.backtest.control_per_year,
        "control_seed": cfg.backtest.control_seed,
        "start": first_session(date.fromisoformat(cfg.backtest.start)).isoformat(),
    }
    if params.get("zone_fill") is not True:  # a run made with the old fill rule (below the zone) is not shown
        return False
    return all(key in params and _same(params[key], value) for key, value in scalars.items())


def visible_run(conn, cfg: AssistantConfig, *, today: date) -> tuple[dict | None, str]:
    """``(run, status)``: the newest finished run and ``ok`` / ``stale_params`` for it, or ``(None, "no_run")`` when
    the tables are not there or no run has finished. ``today`` is unused here; the callers compare it with the run's
    ``through`` day (``_run_info``)."""
    del today
    if not backtest_repo.tables_ready(conn):
        return None, "no_run"
    run = backtest_repo.latest_done_run(conn)
    if run is None:
        return None, "no_run"
    return run, "ok" if _params_match(run["params"] or {}, cfg) else "stale_params"


def _run_info(run: dict, cfg: AssistantConfig, today: date) -> dict:
    through = run["through"]
    return {
        "id": run["id"],
        "through": through.isoformat(),
        "stale": (today - through).days > cfg.backtest.stale_days,
    }


# ---------------------------------------------------------------- texts and numbers

def _kind_text(kind: str) -> str:
    return SIGNAL_TEXT.get(kind, kind)


def _level_text(kind: str, regime: str | None, industry: str | None) -> str:
    parts = [_kind_text(kind)]
    if regime is not None:
        parts.append(REGIME_LABEL_TEXT.get(regime, regime))
    if industry is not None:
        parts.append(industry)
    return " × ".join(parts)


def _control_text(control: dict | None) -> dict | None:
    """The stored control (which regime and industry it used) in the contract's shape."""
    if control is None:
        return None
    parts = [REGIME_LABEL_TEXT.get(control["regime"], control["regime"])] if control["regime"] else []
    if control["industry"]:
        parts.append(control["industry"])
    return {
        "level_text": " × ".join(parts) or CONTROL_ALL_TEXT,
        "filled": control["filled"],
        "avg_r": control["avg_r"],
        "ret20": control["ret20"],
        "edge_r": control["edge_r"],
        "edge_ret20": control["edge_ret20"],
    }


def _two_places(value) -> str | None:
    if value is None:
        return None
    quantized = Decimal(str(value)).quantize(Decimal("0.01"), ROUND_HALF_UP)
    return f"{(quantized if quantized else abs(quantized)):f}"


def _three_places(value) -> str | None:
    if value is None:
        return None
    quantized = Decimal(str(value)).quantize(Decimal("0.001"), ROUND_HALF_UP)
    return f"{(quantized if quantized else abs(quantized)):f}"


# ---------------------------------------------------------------- the reference of a plan

def _reference(status: str, *, kind: str | None = None, run: dict | None = None, note: str | None = None) -> dict:
    return {
        "status": status,
        "note": STATUS_NOTE.get(status) if note is None else note,
        "run": run,
        "kind": kind,
        "kind_text": _kind_text(kind) if kind else None,
        "level": None,
        "level_text": None,
        "optimistic": kind == OPTIMISTIC_KIND,
        "stats": None,
        "control": None,
        "others": [],
    }


def no_run_reference(kind: str | None = None) -> dict:
    """The reference of a plan while there is nothing to show (also what the brief falls back to on any failure)."""
    return _reference("no_run", kind=kind)


def reference_for(
    conn, *, kinds: list[str], regime: str | None, industry: str | None, cfg: AssistantConfig, today: date,
    run_state: tuple[dict | None, str] | None = None,
) -> dict:  # fmt: skip
    """The historical reference for a plan's signal ``kinds`` under ``regime`` and ``industry`` (the finest level that
    has numbers, with the level named). ``kinds[0]`` is the main reference, the others go to ``others``, each at the
    level it can use and naming it. A kind that is not a buy signal is an ``invalid_argument``. ``run_state`` is a
    ``visible_run`` answer the caller already has (a brief with several plans reads the run once)."""
    if not kinds or any(kind not in BUY_KINDS for kind in kinds):
        raise ValueError(f"invalid_argument: kind 必须是 {'、'.join(BUY_KINDS)} 之一")
    main = kinds[0]
    run, state = run_state if run_state is not None else visible_run(conn, cfg, today=today)
    if run is None:
        return _reference("no_run", kind=main)
    info = _run_info(run, cfg, today)
    if state != "ok":
        return _reference(state, kind=main, run=info)
    summary = run["summary"]
    found = pick(summary, kind=main, regime=regime, industry=industry)
    out = _reference("ok", kind=main, run=info)
    signals = {row["kind"]: row["signals"] for row in summary["tables"]["by_kind"]}
    for kind in kinds[1:]:
        other = pick(summary, kind=kind, regime=regime, industry=industry)
        out["others"].append(
            {
                "kind": kind,
                "kind_text": _kind_text(kind),
                "level": other["level"] if other else None,
                "level_text": _level_text(kind, other["regime"], other["industry"]) if other else None,
                "signals": other["stats"]["signals"] if other else signals.get(kind, 0),
                "avg_r": other["stats"]["avg_r"] if other else None,
            }
        )
    if found is None:
        out["status"], out["note"] = "insufficient", STATUS_NOTE["insufficient"]
        return out
    out["level"] = found["level"]
    out["level_text"] = _level_text(main, found["regime"], found["industry"])
    out["stats"] = found["stats"]
    out["control"] = _control_text(found["control"])
    return out


def industry_of(conn, ticker: str, *, cutoff_at: datetime) -> str | None:
    """The ticker's industry group, None when it has no classification."""
    sector = data_repo.latest_sectors(conn, [ticker], cutoff_at=cutoff_at).get(ticker.upper()) or {}
    return sector.get("group") or None


def plan_reference(
    conn, plan: dict, *, cutoff_at: datetime, cfg: AssistantConfig,
    run_state: tuple[dict | None, str] | None = None,
) -> dict:  # fmt: skip
    """The reference shown on a plan card or a brief line: the plan's signal kinds, the market label of the day it
    was saved and the ticker's industry. A plan that did not come from a buy signal has no cell to look up
    (``kind`` is None; the brief prints nothing for it). ``run_state`` is a ``visible_run`` answer the caller already
    has, so the run (and its summary) is read once for all the plans of a brief."""
    today = cutoff_at.date()
    kinds = [kind for kind in plan.get("signal_kinds") or [] if kind in BUY_KINDS]
    run_state = run_state if run_state is not None else visible_run(conn, cfg, today=today)
    run, _ = run_state
    if run is None:
        return _reference("no_run", kind=kinds[0] if kinds else None)
    if not kinds:
        return _reference("insufficient", run=_run_info(run, cfg, today), note=NOT_FROM_SIGNAL_NOTE)
    return reference_for(
        conn,
        kinds=kinds,
        regime=market_label(conn, plan["session"]),
        industry=industry_of(conn, plan["ticker"], cutoff_at=cutoff_at),
        cfg=cfg,
        today=today,
        run_state=run_state,
    )


def market_label(conn, session: date) -> str | None:
    """The market label of the session's latest daily run, None when it has none."""
    run = facts_repo.latest_run(conn, session)
    return ((run or {}).get("market") or {}).get("label") or None


def reference_of(
    conn, *, kind: str, ticker: str | None, regime: str | None, industry: str | None, session: date,
    cutoff_at: datetime, cfg: AssistantConfig,
) -> dict:  # fmt: skip
    """The reference the chat tool and ``GET /api/backtest/reference?kind=`` give for one signal kind: with a ticker
    its industry and the session's market label, otherwise the regime and industry as asked. A regime that is not one
    of the market labels is an ``invalid_argument``."""
    if regime is not None and regime not in REGIME_LABEL_TEXT:
        raise ValueError(f"invalid_argument: regime 必须是 {'、'.join(REGIME_LABEL_TEXT)} 之一")
    if ticker is not None:
        regime, industry = market_label(conn, session), industry_of(conn, ticker, cutoff_at=cutoff_at)
    return reference_for(
        conn, kinds=[kind], regime=regime, industry=industry or None, cfg=cfg, today=cutoff_at.date()
    )


# ---------------------------------------------------------------- one ticker's own history

def ticker_history(conn, ticker: str, *, cfg: AssistantConfig, today: date) -> dict:
    """The ticker's latest ten signal trades in the visible run and how many there are; only stated, no rates. A
    stock the run replayed (``report["tickers"]``) that never fired is ``ok`` with no rows; one it did not replay is
    ``insufficient``."""
    out = {"status": "no_run", "note": STATUS_NOTE["no_run"], "run": None, "total": 0, "rows": []}
    run, state = visible_run(conn, cfg, today=today)
    if run is None:
        return out
    out["run"] = _run_info(run, cfg, today)
    if state != "ok":
        return {**out, "status": state, "note": STATUS_NOTE[state]}
    rows, total = backtest_repo.ticker_trades(conn, run["id"], ticker.upper(), limit=HISTORY_LIMIT)
    if total == 0:
        replayed = (run["report"] or {}).get("tickers")  # the stocks the run replayed; a run without the list: unknown
        if replayed is not None and ticker.upper() in replayed:
            return {**out, "status": "ok", "note": None}  # in the run, it just never fired
        return {**out, "status": "insufficient", "note": NOT_IN_RUN_NOTE}
    return {
        **out,
        "status": "ok",
        "note": None,
        "total": total,
        "rows": [
            {
                "session": row["session"].isoformat(),
                "kinds_text": [_kind_text(kind) for kind in row["kinds"]],
                "status": row["status"],
                "status_text": STATUS_TEXT.get(row["status"], row["status"]),
                "r_net": _two_places(row["r_net"]),
                "sessions_held": row["sessions_held"],
                "exit_reason_text": EXIT_REASON_TEXT.get(row["exit_reason"]) if row["exit_reason"] else None,
            }
            for row in rows
        ],
    }


# ---------------------------------------------------------------- the backtest page

def _live(conn, cfg: AssistantConfig) -> dict[str, dict]:
    """The signal score of the live system (``get_signal_stats``) by kind: its count, and per horizon the mean return,
    the number of signals scored and whether that is enough to show. The rule is the live score's own
    (``signal_min_sample``): the kind has to be ``sufficient`` there, and the horizon must have that many scored
    signals itself, since the mean is taken over those."""
    from investment_assistant.facts import watchlist as watchlist_view  # lazy: facts.watchlist imports facts.view

    live = {}
    for row in watchlist_view.signal_stats(conn, cfg)["kinds"]:
        horizons = {h: row["horizons"].get(h) or {} for h in _HORIZONS}
        scored = {h: horizons[h].get("n") or 0 for h in _HORIZONS}
        live[row["kind"]] = {
            "count": row["count"],
            "ret": {h: _three_places(horizons[h].get("mean")) for h in _HORIZONS},
            "n": scored,
            "sufficient": {h: row["sufficient"] and scored[h] >= cfg.v3.signal_min_sample for h in _HORIZONS},
        }
    return live


def _empty_live() -> dict:
    return {
        "count": 0, "ret": dict.fromkeys(_HORIZONS), "n": dict.fromkeys(_HORIZONS, 0),
        "sufficient": dict.fromkeys(_HORIZONS, False),
    }


def _page_run(run: dict, info: dict) -> dict:
    params, report = run["params"] or {}, run["report"] or {}
    return {
        **info,
        "start": params.get("start"),
        "pool_as_of": params.get("pool_as_of"),
        "pool_size": params.get("pool_size"),
        "failed": list(report.get("failed") or []),
        "errors": sorted(report.get("errors") or []),  # the tickers whose replay failed (the reasons stay in the report)
        "market_missing": sorted(report.get("market_missing") or []),
        "behind": sorted(report.get("behind") or []),
        "finished_at": run["finished_at"].isoformat() if run["finished_at"] else None,
        "counts": {"signals": 0, "controls": 0, "unfinished": 0, **(report.get("counts") or {})},
        "params": params,
    }


def backtest_view(conn, *, cfg: AssistantConfig, today: date) -> dict:
    """The backtest page: run information, the fixed notes, the four group tables and the by-kind table with the
    live system's own signal score beside it. Without a visible run (or with changed parameters) the run line
    says why and the tables are empty."""
    out = {
        "status": "no_run", "note": STATUS_NOTE["no_run"], "run": None, "notes": list(PAGE_NOTES),
        "by_kind": [], "by_kind_regime": [], "by_kind_industry": [], "by_year": [],
    }  # fmt: skip
    run, state = visible_run(conn, cfg, today=today)
    if run is None:
        return out
    out["run"] = _page_run(run, _run_info(run, cfg, today))
    if state != "ok":
        return {**out, "status": state, "note": STATUS_NOTE[state]}
    tables = run["summary"]["tables"]
    live = _live(conn, cfg)
    return {
        **out,
        "status": "ok",
        "note": None,
        "by_kind": [
            {
                "kind": row["kind"],
                "kind_text": _kind_text(row["kind"]),
                "optimistic": row["kind"] == OPTIMISTIC_KIND,
                "stats": row["stats"],
                "control": _control_text(row["control"]),
                "live": live.get(row["kind"], _empty_live()),
            }
            for row in tables["by_kind"]
        ],
        "by_kind_regime": [
            {**row, "level_text": _level_text(row["kind"], row["regime"], None)} for row in tables["by_kind_regime"]
        ],
        "by_kind_industry": [
            {**row, "level_text": _level_text(row["kind"], None, row["industry"])}
            for row in tables["by_kind_industry"]
        ],
        "by_year": list(tables["by_year"]),
    }
