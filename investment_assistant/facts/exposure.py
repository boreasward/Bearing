"""Position exposure against the total cap (v3.5 spec §5.4): the share of equity in open positions, the cap and the
room left; the cap is ``cfg.workbench.total_cap``.

``exposure`` is the arithmetic, ``exposure_text`` the one line the brief and the page show, ``over_cap_sentence`` the
deviation line when a buy goes past the cap, ``exposure_row`` the read over the database."""

from __future__ import annotations

from datetime import date, datetime
from decimal import ROUND_HALF_UP, Decimal

from investment_assistant.config import AssistantConfig
from investment_assistant.execution.plan_levels import cent
from investment_assistant.facts.account import account_view

_INCOMPLETE_NOTE = "（有持仓缺日线，占比偏低）"
_FOUR = Decimal("0.0001")


def _dec(value) -> Decimal:
    return value if isinstance(value, Decimal) else Decimal(str(value))


def _percent(value: Decimal) -> str:
    """0.632 -> 「63.2」：一位小数，四舍五入（不用银行家舍入）。"""
    return f"{(_dec(value) * 100).quantize(Decimal('0.1'), rounding=ROUND_HALF_UP):f}"


def _cap_percent(cap: Decimal) -> str:
    """0.8 -> 「80」：上限去掉尾零。"""
    return f"{(_dec(cap) * 100).normalize():f}"


def exposure(*, equity: Decimal | None, market_value: Decimal, cap: Decimal, missing_close: bool = False) -> dict:
    """仓位占比与剩余额度。总资产为空或不为正时占比与额度为空，不除零；有持仓缺最新收盘时 ``incomplete`` 为真
    （市值被低估）。"""
    cap = _dec(cap)
    if equity is None or _dec(equity) <= 0:
        return {"pct": None, "cap": cap, "room": None, "incomplete": missing_close}
    equity, market_value = _dec(equity), _dec(market_value)
    return {
        "pct": (market_value / equity).quantize(_FOUR, rounding=ROUND_HALF_UP),
        "cap": cap,
        "room": cent(max(Decimal(0), equity * cap - market_value)),
        "incomplete": missing_close,
    }


def exposure_text(row: dict) -> str:
    if row["pct"] is None:
        text = "仓位占比 —（未提供账户资金）"
    else:
        text = f"仓位占比 {_percent(row['pct'])}%（上限 {_cap_percent(row['cap'])}%），剩余额度 ${row['room']:f}"
    return text + _INCOMPLETE_NOTE if row.get("incomplete") else text


def over_cap_sentence(pct: Decimal, cap: Decimal) -> str:
    """买入之后仓位占比越过上限时记进偏差记录的那句话。"""
    return f"买入后仓位占比 {_percent(pct)}%，高于上限 {_cap_percent(cap)}%"


def exposure_row(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> dict:
    """仓位占比、上限、剩余额度与是否有持仓缺收盘；总资产取仓位本金快照，市值取账本。"""
    view = account_view(conn, session=session, cutoff_at=cutoff_at)
    snapshot = view["sizing_snapshot"]
    return exposure(
        equity=None if snapshot is None else _dec(snapshot["equity"]),
        market_value=view["ledger"]["market_value"],
        cap=Decimal(str(cfg.workbench.total_cap)),
        missing_close=any(row["market_value"] is None for row in view["ledger"]["positions"]),
    )
