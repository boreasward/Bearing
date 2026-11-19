"""GET /api/watchlist、/api/watchlist/{ticker}、/api/signals/stats：关注名单一览、单只股票的体检页与信号计分
（v3.5 spec §5.9）。三个都只读；名单的增删走对话里的 ``watchlist_add`` / ``watchlist_remove``。"""

from __future__ import annotations

from fastapi import APIRouter

from investment_assistant.api import deps
from investment_assistant.api.routes.plans import plan_card
from investment_assistant.facts import watchlist as watchlist_view

router = APIRouter(prefix="/api")


@router.get("/watchlist")
def list_watchlist():
    def _read(env):
        return env.read(
            lambda conn: watchlist_view.overview(conn, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg)
        )

    return deps.ok_or_error(lambda: _read(deps.web_env()))


@router.get("/watchlist/{ticker}")
def watchlist_detail(ticker: str):
    def _read(env):
        def _work(conn):
            found = watchlist_view.detail(
                conn, ticker.strip().upper(), session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg
            )
            if found is None:
                raise ValueError("unknown_ticker")
            plan = found["plan"]
            return {**found, "plan": None if plan is None else plan_card(conn, env, plan)}

        return env.read(_work)

    return deps.ok_or_error(lambda: _read(deps.web_env()))


@router.get("/signals/stats")
def signal_stats():
    def _read(env):
        return env.read(lambda conn: watchlist_view.signal_stats(conn, env.cfg))

    return deps.ok_or_error(lambda: _read(deps.web_env()))
