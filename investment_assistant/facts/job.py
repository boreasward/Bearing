"""The facts job (spec §5 步骤 1–4; v3.5 spec §5.8): collect (optional), the market and industry compute, the host
plan review and the check-up of every watchlist stock and holding in one transaction, the draft brief via
facts.view, the persisted run with its check-ups, and the draft file."""

from __future__ import annotations

import os
from datetime import date, datetime
from pathlib import Path
from zoneinfo import ZoneInfo

import investment_assistant.analysis.pool as pool_module
import investment_assistant.analysis.rules as rules_module
import investment_assistant.core.tx as core_tx
from investment_assistant.analysis.rules import BenchmarkMissing
from investment_assistant.analysis.signals import BUY_KINDS
from investment_assistant.config import AssistantConfig, briefs_dir, load_config
from investment_assistant.core.constants import BENCHMARK
from investment_assistant.data import collect as data_collect
from investment_assistant.data import repo as data_repo
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.data.adapters.bars import latest_closed_session
from investment_assistant.data.adapters.universe import load as load_universe
from investment_assistant.data.market_constants import MACRO_SERIES
from investment_assistant.db import list_watchlist_items, migration_recorded
from investment_assistant.execution.positions import PositionError, build
from investment_assistant.facts import collect as facts_collect
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts import checkup_repo
from investment_assistant.facts import checkups as facts_checkups
from investment_assistant.facts import review as facts_review
from investment_assistant.facts.brief import render_brief, render_error_brief
from investment_assistant.facts.coverage import coverage
from investment_assistant.facts.factors import industry_strength
from investment_assistant.facts.market import market_view
from investment_assistant.facts.view import brief_view

_BEIJING = ZoneInfo("Asia/Shanghai")  # 简报页脚的时间口径
REQUIRED_MIGRATION = "040_v3_5_watch_checkup.sql"  # v3.5 的代码依赖它：关注名单、体检与信号表、三个目标位的列
NO_MIGRATION_TEXT = "数据库还没有执行迁移 040，今天不出简报"


def load_inputs(conn, *, session: date, now: datetime, cfg: AssistantConfig) -> dict:
    """Everything compute needs, all cut off at ``now``: bars of the range file and the watchlist (they feed the market
    temperature and the industry strength only), sector groups and macro."""
    try:
        members = load_universe().tickers
    except ValueError:  # 范围文件读不出来：范围退到关注列表
        members = ()
    try:
        watch = pool_module.from_watchlist(list_watchlist_items(conn)).tickers
    except ValueError:
        watch = ()
    stocks = sorted((set(members) | set(watch)) - {BENCHMARK, *cfg.v3.sector_etfs})

    def bars_of(ticker: str) -> list[dict]:
        return data_repo.read_bars(conn, ticker, session, cutoff_at=now, limit=300)

    sectors = data_repo.latest_sectors(conn, stocks, cutoff_at=now)
    etf_bars = {etf: bars_of(etf) for etf in cfg.v3.sector_etfs}
    return {
        "stocks": stocks,
        "bars_by_ticker": {ticker: bars_of(ticker) for ticker in stocks},
        "etf_bars": etf_bars,
        "benchmark_bars": etf_bars.get(rules_module.BENCHMARK, []),
        "spy_bars": bars_of(BENCHMARK),
        "groups": {ticker: (sectors.get(ticker) or {}).get("group") for ticker in stocks},
        "macro_rows": {
            series: data_repo.read_macro(conn, series, end_date=session, cutoff_at=now, limit=60)
            for series in MACRO_SERIES
        },
        "macro_status": {
            series: "ok" if os.environ.get("FRED_API_KEY") else "not_configured" for series in MACRO_SERIES
        },
    }


def compute(inputs: dict, *, session: date, cfg: AssistantConfig) -> dict:
    """The deterministic market chain: SPY and the QQQ benchmark must have the session's bar, then the market view
    and the industry strength. The stocks' own check-ups come later, from their own bars."""
    reason = rules_module.precondition(inputs["spy_bars"], session)
    if reason:
        raise BenchmarkMissing(f"{BENCHMARK}: {reason}")
    reason = rules_module.precondition(inputs["benchmark_bars"], session)
    if reason:
        raise BenchmarkMissing(f"{rules_module.BENCHMARK}: {reason}")
    market = market_view(
        session=session,
        universe_bars=inputs["bars_by_ticker"],
        etf_bars=inputs["etf_bars"],
        spy_bars=inputs["spy_bars"],
        macro_rows=inputs["macro_rows"],
        macro_status=inputs["macro_status"],
    )
    industry = industry_strength(
        inputs["bars_by_ticker"], inputs["spy_bars"], inputs["groups"], session=session, cfg=cfg.v3
    )
    return {"market": market, "industry": industry}


def _has_holdings(conn, *, now: datetime) -> bool:
    """有任一未平仓持仓时，错误简报的第一行要写「今天无法检查止损」（spec §5）。"""
    by_ticker: dict[str, list[dict]] = {}
    for trade in facts_repo.list_trades(conn):
        by_ticker.setdefault(trade["ticker"], []).append(trade)
    for ticker, rows in by_ticker.items():
        try:
            if build(rows, splits=data_repo.split_events(conn, ticker, cutoff_at=now))["position"] is not None:
                return True
        except PositionError:
            continue
    return False


def _write_draft(cfg: AssistantConfig, session: date, draft: str) -> Path:
    path = briefs_dir(cfg) / f"{session}.draft.md"
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(draft, encoding="utf-8")
    return path


def _error_run(
    *, run_id: str, session: date, trigger: str, now: datetime, started_at: datetime, error: str, cfg: AssistantConfig
) -> dict:
    """A run that produced no list: the error run row plus the reason-only brief (spec §5.2)."""
    with core_tx.read_only_tx() as conn:
        has_holdings = _has_holdings(conn, now=now)
    draft = render_error_brief(session=session, as_of=now.astimezone(_BEIJING), error=error, has_holdings=has_holdings)
    with core_tx._tx() as conn:
        facts_repo.insert_run(
            conn,
            {
                "run_id": run_id,
                "session": session,
                "trigger": trigger,
                "status": "error",
                "error": error,
                "market": {},
                "factors": {},
                "coverage": {},
                "holdings": [],
                "dropped": [],
                "draft_md": draft,
                "started_at": started_at,
                "finished_at": data_collect.wall_clock(),
            },
        )
    path = _write_draft(cfg, session, draft)
    return {
        "run_id": run_id,
        "session": session.isoformat(),
        "status": "error",
        "error": error,
        "checkups": 0,
        "signals": 0,
        "review": {"changes": [], "unchecked": [], "errors": []},
        "draft_path": str(path),
    }


def run_facts(
    *,
    now: datetime | None = None,
    trigger: str = "manual_batch",
    collect: bool = True,
    cfg: AssistantConfig | None = None,
    deps: AdapterDeps | None = None,
) -> dict:
    """One facts run: collect (unless off), the market chain, then in one transaction the plan review, the
    check-up of every target, the day's signals and the returns of earlier ones; extra collection for the stocks
    with a buy signal still open; the draft brief and the run row with its check-ups. A missing benchmark, or a
    database that has not run migration 040, writes the error run and brief instead of raising."""
    cfg = cfg if cfg is not None else load_config()
    now = now if now is not None else data_collect.wall_clock()
    session = latest_closed_session(now)
    run_id = facts_collect.new_run_id(now)
    started_at = data_collect.wall_clock()
    with core_tx.read_only_tx() as conn:
        migrated = migration_recorded(conn, REQUIRED_MIGRATION)
    if not migrated:  # 代码先于迁移上线：大声失败（错误简报与推送），不拿旧表硬算，也不白采一遍数据
        return _error_run(
            run_id=run_id,
            session=session,
            trigger=trigger,
            now=now,
            started_at=started_at,
            error=NO_MIGRATION_TEXT,
            cfg=cfg,
        )
    fetch_rows: list[dict] = []
    if collect:
        fetch_rows = facts_collect.collect_daily(
            session=session, now=now, run_id=run_id, trigger=trigger, cfg=cfg, deps=deps
        )
    try:
        with core_tx.read_only_tx() as conn:
            inputs = load_inputs(conn, session=session, now=now, cfg=cfg)
        computed = compute(inputs, session=session, cfg=cfg)
    except BenchmarkMissing as exc:
        return _error_run(
            run_id=run_id,
            session=session,
            trigger=trigger,
            now=now,
            started_at=started_at,
            error=f"基准日线缺失：{exc}",
            cfg=cfg,
        )
    # 步骤 3：计划与持仓复查、每只目标股票的体检与信号、信号的后续涨跌（宿主，同一事务）
    with core_tx._tx() as conn:
        review = facts_review.review_plans(conn, session=session, cutoff_at=now, cfg=cfg)
        checkups = facts_checkups.build(conn, session=session, cutoff_at=now, cfg=cfg, industry=computed["industry"])
        signals = facts_checkups.record_signals(conn, session=session, cutoff_at=now, cfg=cfg, rows=checkups)
        facts_checkups.fill_returns(conn, session=session, cutoff_at=now, cfg=cfg)
    if collect:  # 当天有买入信号、结果还空着的股票：补采新闻、公告与基本面，agent 二次确认要读
        fetch_rows += facts_collect.collect_extra(
            sorted({row["ticker"] for row in signals if row["kind"] in BUY_KINDS and row["outcome"] is None}),
            session=session,
            now=now,
            run_id=run_id,
            trigger=trigger,
            cfg=cfg,
            deps=deps,
        )
    cov = coverage(fetch_rows, session=session)
    # 步骤 4：草稿（宿主部分 + 已保存的结论），再写运行记录与体检
    with core_tx.read_only_tx() as conn:
        view = brief_view(
            conn,
            session=session,
            cutoff_at=now,
            cfg=cfg,
            run={"run_id": run_id, "session": session, "market": computed["market"], "coverage": cov,
                 "checkups": checkups},
        )  # fmt: skip
    draft = render_brief(view, final=False)
    with core_tx._tx() as conn:
        facts_repo.insert_run(
            conn,
            {
                "run_id": run_id,
                "session": session,
                "trigger": trigger,
                "status": "ok",
                "error": None,
                "market": computed["market"],
                "factors": {"industry": computed["industry"]},
                "coverage": cov,
                "holdings": view["holdings"],
                "dropped": [],
                "draft_md": draft,
                "started_at": started_at,
                "finished_at": data_collect.wall_clock(),
            },
        )
        checkup_repo.insert_checkups(
            conn,
            run_id,
            [{"ticker": row["ticker"], "role": row["role"], "status": row["status"], "trend": row["trend"],
              "body": row} for row in checkups],
        )  # fmt: skip
    path = _write_draft(cfg, session, draft)
    return {
        "run_id": run_id,
        "session": session.isoformat(),
        "status": "ok",
        "error": None,
        "checkups": len(checkups),
        "signals": len(signals),
        "review": review,
        "draft_path": str(path),
    }
