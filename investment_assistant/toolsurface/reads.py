"""Read tools: the day's facts, all cut at the env's session and cutoff (spec §6 读, §10)."""

from __future__ import annotations

from datetime import timedelta
from typing import Any

from investment_assistant.core.constants import BENCHMARK
from investment_assistant.core.knowledge import agent_text, catalog
from investment_assistant.data import repo as data_repo
from investment_assistant.derivation.indicators import price as price_indicators
from investment_assistant.execution.plan_line import ACTIVE, ENDED
from investment_assistant.facts import backtest_view, checkup_repo, plan_repo
from investment_assistant.facts import watchlist as watchlist_view
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.agenda import agenda
from investment_assistant.facts.checkups import checkup_for, targets
from investment_assistant.facts.coverage import coverage_lines
from investment_assistant.facts.holdings import holdings_view
from investment_assistant.facts.view import actions_by_ticker
from investment_assistant.toolsurface.env import ToolEnv
from investment_assistant.toolsurface.validation import normalize_ticker, plan_view

NEWS_LIMIT = 20
FILINGS_LIMIT = 20
FUNDAMENTALS_LIMIT = 40


def _as_int(value: Any) -> int | None:
    """真整数（不含 bool）才返回；其余输入归 None，由调用方走错误信封。"""
    return value if isinstance(value, int) and not isinstance(value, bool) else None


def _int_arg(value: Any, name: str, lo: int, hi: int) -> int:
    number = _as_int(value)
    if number is None or not lo <= number <= hi:
        raise ValueError(f"invalid_argument: {name} 必须是 {lo}–{hi} 之间的整数")
    return number


def latest_run_or_none(conn, env: ToolEnv) -> dict | None:
    return facts_repo.latest_run(conn, env.session)


def need_run(conn, env: ToolEnv) -> dict:
    run = latest_run_or_none(conn, env)
    if run is None:
        raise ValueError("no_run")
    return run


def scope_tickers(conn, env: ToolEnv) -> list[str]:
    """简报模式的范围（v3.5 spec §5.4）：持仓 ∪ 待入场计划 ∪ 当天有买入信号的股票。"""
    scope = [plan["ticker"] for plan in plan_repo.plans_by_status(conn, ("open", "pending"))]
    for row in checkup_repo.signals_on(conn, env.session):
        if row["kind"] in checkup_repo.BUY_KINDS and row["ticker"] not in scope:
            scope.append(row["ticker"])
    return scope


def session_bars(conn, env: ToolEnv, ticker: str) -> list[dict]:
    return data_repo.read_bars(conn, ticker, env.session, cutoff_at=env.cutoff_at)


def holdings_rows(conn, env: ToolEnv) -> list[dict]:
    """该交易日口径下的持仓视图：FIFO 持仓、最新收盘、有效计划的止损与下一交易日操作。"""
    trades = facts_repo.list_trades(conn)
    tickers = sorted({trade["ticker"] for trade in trades})
    closes, splits, plans = {}, {}, {}
    for ticker in tickers:
        bars = session_bars(conn, env, ticker)
        if bars:
            closes[ticker] = bars[-1]["close"]
        splits[ticker] = data_repo.split_events(conn, ticker, cutoff_at=env.cutoff_at)
        plan = plan_repo.active_plan(conn, ticker)
        if plan is not None:
            plans[ticker] = plan
    actions = actions_by_ticker(conn, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg)
    return holdings_view(trades, closes=closes, plans=plans, splits=splits, actions=actions)


def get_market(env: ToolEnv) -> dict:
    def _read(conn):
        run = need_run(conn, env)
        market = run["market"] or {}
        return {
            "session": run["session"],
            "calc_version": market.get("calc_version"),
            "label": market.get("label"),
            "regime_tier": market.get("regime_tier"),
            "breadth": market.get("breadth"),
            "spy_ret20": market.get("spy_ret20"),
            "etf_table": market.get("etf_table"),
            "macro": market.get("macro"),
        }

    return env.read(_read)


def get_watchlist(env: ToolEnv) -> dict:
    """关注名单一览：每只股票的行业、趋势、今天的信号或指令、离最近关键价位的距离与计划编号。"""
    return env.read(
        lambda conn: watchlist_view.overview(conn, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg)
    )


def get_checkup(env: ToolEnv, *, ticker: str) -> dict:
    """某只股票当天的体检：名单或持仓里的读当天运行存下的那一行，其余的按日线现算（不写库）。"""
    ticker = normalize_ticker(ticker)

    def _read(conn):
        run = latest_run_or_none(conn, env)
        if run is not None:
            row = checkup_repo.checkup_of(conn, run["run_id"], ticker)
            if row is not None:
                return row["body"]
        industry = ((run or {}).get("factors") or {}).get("industry") or None
        role = targets(conn).get(ticker, "watch")  # 今天运行之后才买入的持仓也是 holding（与 /api/watchlist 同一口径）
        return checkup_for(
            conn, ticker, role, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg, industry=industry
        )

    return env.read(_read)


def get_signal_stats(env: ToolEnv) -> dict:
    """信号计分：每种信号出现过几次、5 / 10 / 20 个交易日后的上涨次数与平均涨跌；不足 10 次标样本不足。"""
    return env.read(lambda conn: watchlist_view.signal_stats(conn, env.cfg))


def get_backtest_reference(
    env: ToolEnv, *, kind: str, ticker: str | None = None, regime: str | None = None, industry: str | None = None
) -> dict:
    """某种买入信号的历史参照（回测，v3.6）：给了股票就按它的行业与当天的市场环境查，否则按给的 regime 与 industry 查；
    从最细一级回退到有数的那一级并写明层级、样本数与回测截止日。只是历史参照，不是确认或否决的理由。"""
    if not isinstance(kind, str):
        raise ValueError("invalid_argument: kind 必须是字符串")
    for name, value in (("regime", regime), ("industry", industry)):
        if value is not None and not isinstance(value, str):
            raise ValueError(f"invalid_argument: {name} 必须是字符串")
    symbol = None if ticker is None else normalize_ticker(ticker)
    return env.read(
        lambda conn: backtest_view.reference_of(
            conn, kind=kind, ticker=symbol, regime=regime, industry=industry, session=env.session,
            cutoff_at=env.cutoff_at, cfg=env.cfg,
        )
    )  # fmt: skip


def get_coverage(env: ToolEnv) -> dict:
    def _read(conn):
        run = need_run(conn, env)
        cov = run["coverage"] or {}
        families = cov.get("families") or {}
        missing = cov.get("missing_bars") or []
        return {
            "families": families,
            "missing_bars": missing,
            "lines": coverage_lines({"families": families, "missing_bars": missing}),
        }

    return env.read(_read)


def get_price_bars(env: ToolEnv, *, ticker: str, lookback: int = 60) -> list[dict]:
    ticker = normalize_ticker(ticker)
    lookback = _int_arg(lookback, "lookback", 1, 120)

    def _read(conn):
        rows = data_repo.read_bars(conn, ticker, env.session, cutoff_at=env.cutoff_at, limit=lookback)
        return [
            {
                "date": row["price_date"],
                "open": row["open"],
                "high": row["high"],
                "low": row["low"],
                "close": row["close"],
                "volume": row["volume"],
            }
            for row in rows
        ]

    return env.read(_read)


def get_indicators(env: ToolEnv, *, ticker: str) -> dict:
    ticker = normalize_ticker(ticker)

    def _read(conn):
        bars = session_bars(conn, env, ticker)
        if not bars:
            raise ValueError("no_bars")
        spy = session_bars(conn, env, BENCHMARK)
        return price_indicators.indicators(bars, spy or [])

    return env.read(_read)


def get_news(env: ToolEnv, *, ticker: str, days: int = 7) -> list[dict]:
    ticker = normalize_ticker(ticker)
    days = _int_arg(days, "days", 1, 14)

    def _read(conn):
        rows = data_repo.read_news(
            conn, ticker, cutoff_at=env.cutoff_at, since=env.cutoff_at - timedelta(days=days), limit=NEWS_LIMIT
        )
        return [
            {"source": row["source"], "title": row["title"], "url": row["url"], "published_at": row["published_at"]}
            for row in rows
        ]

    return env.read(_read)


def get_filings(env: ToolEnv, *, ticker: str, days: int = 30) -> list[dict]:
    ticker = normalize_ticker(ticker)
    days = _int_arg(days, "days", 1, 90)

    def _read(conn):
        rows = data_repo.read_filings(conn, ticker, since=env.session - timedelta(days=days), cutoff_at=env.cutoff_at)
        return [
            {
                "form": row["form"],
                "filing_date": row["filing_date"],
                "accepted_at": row["accepted_at"],
                "items": row["items"],
                "accession_number": row["accession_number"],
            }
            for row in rows[:FILINGS_LIMIT]
        ]

    return env.read(_read)


def get_earnings(env: ToolEnv, *, ticker: str) -> dict | None:
    ticker = normalize_ticker(ticker)

    def _read(conn):
        row = data_repo.latest_earnings(conn, ticker, cutoff_at=env.cutoff_at)
        return None if row is None else {"earnings_date": row["earnings_date"], "status": row["status"]}

    return env.read(_read)


def get_fundamentals(env: ToolEnv, *, ticker: str) -> dict:
    ticker = normalize_ticker(ticker)
    return env.read(
        lambda conn: {"rows": data_repo.financial_quarters(conn, ticker, cutoff_at=env.cutoff_at)[:FUNDAMENTALS_LIMIT]}
    )


def get_positions(env: ToolEnv) -> list[dict]:
    """持仓行，另带所处阶段（已到第几个目标位）与下一个目标位（第三目标位之后为 None）及离最新收盘的距离。"""

    def _read(conn):
        rows = holdings_rows(conn, env)
        for row in rows:
            plan = plan_repo.plan(conn, row["plan_id"]) if row.get("plan_id") is not None else None
            if plan is None:
                continue
            stage = plan["stage"] or 0
            price = plan.get(f"target{stage + 1}") if stage < 3 else None
            last_close = row.get("last_close")
            row["stage"] = stage
            row["next_target"] = (
                None
                if price is None
                else {"number": stage + 1, "price": price, "pct": float(price) / last_close - 1 if last_close else None}
            )
        return rows

    return env.read(_read)


def get_plans(
    env: ToolEnv, *, status: str | None = None, ticker: str | None = None, plan_id: int | None = None
) -> dict:
    """缺省返回全部有效计划；可按状态、股票或计划编号过滤，每份带它的变化记录。"""
    ticker = normalize_ticker(ticker) if ticker is not None else None
    if status is not None and not isinstance(status, str):
        raise ValueError("invalid_argument: status 必须是字符串")
    if status is not None and status not in (*ACTIVE, *ENDED):
        allowed = "、".join((*ACTIVE, *ENDED))
        raise ValueError(f"invalid_status: 需为 {allowed} 之一")
    if plan_id is not None and (not isinstance(plan_id, int) or isinstance(plan_id, bool)):
        raise ValueError("invalid_argument: plan_id 必须是整数")

    def _read(conn):
        if plan_id is not None:
            found = plan_repo.plan(conn, plan_id)
            plans = [] if found is None else [found]
        elif ticker is not None and status is None:
            found = plan_repo.active_plan(conn, ticker)
            plans = [] if found is None else [found]
        elif ticker is not None:
            plans = [row for row in plan_repo.plans_by_status(conn, (status or "pending",)) if row["ticker"] == ticker]
        else:
            plans = plan_repo.plans_by_status(conn, (status,) if status is not None else ("pending", "open"))
        return {"plans": [{**plan_view(row), "events": plan_repo.events(conn, row["id"])} for row in plans]}

    return env.read(_read)


def get_agenda(env: ToolEnv) -> dict:
    """当天待办：持仓复查与当天买入信号的二次确认（v3.5 spec §5.4）。"""
    return env.read(lambda conn: agenda(conn, session=env.session, cfg=env.cfg, cutoff_at=env.cutoff_at))


def get_concept(env: ToolEnv, *, concept_id: str | None = None) -> dict:
    if concept_id is not None and not isinstance(concept_id, str):
        raise ValueError("invalid_argument: concept_id 必须是字符串")
    return agent_text(catalog(), concept_id or None)
