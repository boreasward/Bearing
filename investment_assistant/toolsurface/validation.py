"""Ticker normalization, brief/chat scope and the argument checks every tool shares (pure)."""

from __future__ import annotations

import re
from datetime import date, datetime
from decimal import Decimal, InvalidOperation
from typing import Any

TICKER_RE = re.compile(r"^[A-Z][A-Z0-9.\-]{0,9}$")


def normalize_ticker(value: Any) -> str:
    """小写、首尾空格都归一成大写；任何不合法形状（含非字符串）都是 ValueError('invalid_ticker')。"""
    text = value.strip().upper() if isinstance(value, str) else ""
    if not TICKER_RE.match(text):
        raise ValueError("invalid_ticker")
    return text


def in_scope(mode: str, ticker: str, scope: list[str]) -> bool:
    """brief：只认持仓、待入场计划与当天有买入信号的股票；chat：恒真（用户可以点名任何标的）。"""
    return True if mode == "chat" else ticker in scope


# 退役的计划列：换仓与研究的关联、持有天数占位（v3_plans.max_hold_sessions 仍是 NOT NULL）。库里还在，agent 看不到。
RETIRED_PLAN_KEYS = ("rotation_id", "funded_by_rotation_id", "research_id", "max_hold_sessions")


def plan_view(row: dict | None) -> dict | None:
    """The plan row as the agent and the page forms see it: without the retired columns."""
    if row is None:
        return None
    return {key: value for key, value in row.items() if key not in RETIRED_PLAN_KEYS}


class ToolError(ValueError):
    """A coded rejection whose envelope carries `detail` (e.g. the plan that blocks a save)."""

    def __init__(self, message: str, detail: Any = None):
        super().__init__(message)
        self.detail = detail


def text_arg(value: Any, name: str) -> str:
    """非空字符串；其余输入 ValueError('invalid_argument: …')。"""
    if not isinstance(value, str) or not value:
        raise ValueError(f"invalid_argument: {name} 必须是非空字符串")
    return value


def number_arg(value: Any, name: str, *, allow_zero: bool = False) -> Decimal:
    """JSON 数值转 Decimal；bool 不是数，零只在允许时有效。"""
    number = value if isinstance(value, (int, float)) and not isinstance(value, bool) else None
    if number is None:
        raise ValueError(f"invalid_argument: {name} 必须是数字")
    try:
        converted = Decimal(str(number))
    except InvalidOperation:
        raise ValueError(f"invalid_argument: {name} 必须是数字") from None
    if converted < 0 or (converted == 0 and not allow_zero):
        raise ValueError(f"invalid_argument: {name} 必须大于零")
    return converted


def signed_number_arg(value: Any, name: str, *, allow_zero: bool = False) -> Decimal:
    """同 number_arg 但允许负数（调整类出入金）。"""
    number = value if isinstance(value, (int, float)) and not isinstance(value, bool) else None
    if number is None:
        raise ValueError(f"invalid_argument: {name} 必须是数字")
    try:
        converted = Decimal(str(number))
    except InvalidOperation:
        raise ValueError(f"invalid_argument: {name} 必须是数字") from None
    if converted == 0 and not allow_zero:
        raise ValueError(f"invalid_argument: {name} 不能为零")
    return converted


def confirmed_flag(value: Any) -> bool:
    """非布尔输入按 invalid_argument 错误信封拒绝（工具面错误码约定用 ValueError）。"""
    if not isinstance(value, bool):
        raise ValueError("invalid_argument: confirmed 必须是布尔值")
    return value


def note_text(value: Any) -> str:
    if not isinstance(value, str):
        raise ValueError("invalid_argument: note 必须是字符串")
    return value


def datetime_arg(value: Any, name: str) -> datetime:
    text = value if isinstance(value, str) else ""
    try:
        parsed = datetime.fromisoformat(text)
    except ValueError:
        raise ValueError(f"invalid_argument: {name} 必须是 ISO 时间") from None
    if parsed.tzinfo is None:
        raise ValueError(f"invalid_argument: {name} 需带时区")
    return parsed


def date_arg(value: Any, name: str) -> date:
    text = value if isinstance(value, str) else ""
    try:
        return date.fromisoformat(text)
    except ValueError:
        raise ValueError(f"invalid_argument: {name} 必须是 YYYY-MM-DD") from None
