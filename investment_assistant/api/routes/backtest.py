"""GET /api/backtest、/api/backtest/reference、/api/backtest/history：回测页、历史参照与单只股票自己的历史
（v3.6 spec §5.8）。三个都只读，数字只来自最近一次成功结束的运行（没有运行或表还不在时是 ``no_run`` 视图，不是错误）。

没有当天运行记录时照 ``/api/retrospect`` 的做法退到日历上最近一个已收盘的交易日，不回 404。"""

from __future__ import annotations

from fastapi import APIRouter

from investment_assistant.api import deps
from investment_assistant.data.calendar import last_completed_trading_day
from investment_assistant.facts import backtest_view, plan_repo
from investment_assistant.toolsurface.env import ToolEnv, make_env
from investment_assistant.toolsurface.validation import normalize_ticker

router = APIRouter(prefix="/api")


def _env() -> ToolEnv:
    try:
        return deps.web_env()
    except ValueError as exc:
        if str(exc).partition(":")[0].strip() != "no_run":
            raise
        # 全新的库（连每日运行记录都没有）：回测视图照样合法，交易日退到最近一个已收盘的交易日
        return make_env(session=last_completed_trading_day(), mode="chat", agent_session="web", origin="web")


@router.get("/backtest")
def get_backtest():
    def _view():
        env = _env()
        return env.read(
            lambda conn: backtest_view.backtest_view(conn, cfg=env.cfg, today=env.cutoff_at.date())
        )

    return deps.ok_or_error(_view)


@router.get("/backtest/reference")
def get_reference(plan_id: int | None = None, kind: str | None = None, ticker: str | None = None):
    def _view():
        if (plan_id is None) == (kind is None):
            raise ValueError("invalid_argument: plan_id 与 kind 必须给且只给一个（kind 可再带 ticker）")
        env = _env()

        def _read(conn):
            if plan_id is not None:
                plan = plan_repo.plan(conn, plan_id)
                if plan is None:
                    raise ValueError("unknown_plan")
                return backtest_view.plan_reference(conn, plan, cutoff_at=env.cutoff_at, cfg=env.cfg)
            return backtest_view.reference_of(
                conn, kind=kind, ticker=None if ticker is None else normalize_ticker(ticker), regime=None,
                industry=None, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg,
            )  # fmt: skip

        return env.read(_read)

    return deps.ok_or_error(_view)


@router.get("/backtest/history")
def get_history(ticker: str):
    def _view():
        symbol = normalize_ticker(ticker)
        env = _env()
        return env.read(
            lambda conn: backtest_view.ticker_history(conn, symbol, cfg=env.cfg, today=env.cutoff_at.date())
        )

    return deps.ok_or_error(_view)
