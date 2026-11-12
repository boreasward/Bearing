"""Market profiles (US / A-share) and the "current market" every market-dependent module reads.

Imports the standard library only, so any layer (including db and config) may import it.

The current market is resolved in this order: context variable (``use`` / ``bind``), process default
(``set_process_market``, for one-shot commands), then ``us``. The page service calls ``require_explicit`` so that a
thread which was given no market raises ``MarketUnset`` instead of quietly falling back to the US.
"""
from __future__ import annotations

import contextvars
import re
from contextlib import contextmanager
from dataclasses import dataclass
from datetime import time
from typing import Any, Callable, Iterator, TypeVar
from zoneinfo import ZoneInfo

T = TypeVar("T")


@dataclass(frozen=True)
class Market:
    code: str                       # 'us' | 'cn'
    label: str                      # '美股' | 'A 股'
    currency: str                   # 'USD' | 'CNY'
    symbol: str                     # '$' | '¥'
    currency_name: str              # '美元' | '人民币'
    timezone: str                   # 'America/New_York' | 'Asia/Shanghai'
    tz_label: str                   # '美东' | '北京'
    calendar: str                   # 'nyse' | 'sse'
    settled: time                   # daily bars are settled from this local time
    db_schema: str | None           # None (connection default) | 'cn'
    benchmark: str                  # market benchmark
    rs_benchmark: str               # relative-strength benchmark
    benchmark_label: str            # display name of the benchmark
    macro_series: tuple[str, ...]
    universe: str
    up_color: str                   # 'green' | 'red'


class MarketUnset(RuntimeError):
    """Strict mode and no market was set for this thread."""


US = Market(
    code="us", label="美股", currency="USD", symbol="$", currency_name="美元",
    timezone="America/New_York", tz_label="美东", calendar="nyse", settled=time(17, 0), db_schema=None,
    benchmark="SPY", rs_benchmark="QQQ", benchmark_label="SPY", macro_series=("BAMLH0A0HYM2", "T10Y2Y"),
    universe="nasdaq100", up_color="green",
)
CN = Market(
    code="cn", label="A 股", currency="CNY", symbol="¥", currency_name="人民币",
    timezone="Asia/Shanghai", tz_label="北京", calendar="sse", settled=time(16, 0), db_schema="cn",
    benchmark="000300.SH", rs_benchmark="000300.SH", benchmark_label="沪深 300", macro_series=(),
    universe="csi300_main", up_color="red",
)
_MARKETS = {US.code: US, CN.code: CN}

_context: contextvars.ContextVar[str | None] = contextvars.ContextVar("investment_assistant_market", default=None)
_process_market: str | None = None
_strict = False


def codes() -> tuple[str, ...]:
    return tuple(_MARKETS)


def get(code: str) -> Market:
    key = code.strip().lower() if isinstance(code, str) else ""
    if key not in _MARKETS:
        raise ValueError("unknown_market")
    return _MARKETS[key]


def current() -> Market:
    scoped = _context.get()
    if scoped is not None:
        return _MARKETS[scoped]
    if _process_market is not None:
        return _MARKETS[_process_market]
    if _strict:
        raise MarketUnset("market_unset: 当前线程没有指定市场")
    return US


@contextmanager
def use(code: str) -> Iterator[Market]:
    market = get(code)
    token = _context.set(market.code)
    try:
        yield market
    finally:
        _context.reset(token)


def set_process_market(code: str) -> None:
    global _process_market
    _process_market = get(code).code


def require_explicit(enabled: bool = True) -> None:
    global _strict
    _strict = bool(enabled)


def bind(fn: Callable[..., T]) -> Callable[..., T]:
    """Wrap ``fn`` so that, run from another thread, it sees the market that was current when ``bind`` was called."""
    captured = contextvars.copy_context()

    def bound(*args: Any, **kwargs: Any) -> T:
        # A Context can be entered by one thread at a time; a copy per call keeps pool workers independent.
        return captured.copy().run(fn, *args, **kwargs)

    return bound


# Same shape the tool surface has always accepted for US tickers.
US_TICKER_RE = re.compile(r"^[A-Z][A-Z0-9.\-]{0,9}$")
_CN_TICKER = re.compile(r"^([0-9]{6})(?:\.(SH|SZ|BJ))?$")
_CN_SUFFIX = {"600": "SH", "601": "SH", "603": "SH", "605": "SH",
              "000": "SZ", "001": "SZ", "002": "SZ", "003": "SZ"}


def normalize_ticker(raw: str) -> str:
    """Canonical ticker for the current market; a rejection raises ValueError with the user-facing text."""
    text = raw.strip().upper() if isinstance(raw, str) else ""
    if current().code == "cn":
        return _normalize_cn(text)
    if not US_TICKER_RE.match(text):
        raise ValueError("invalid_ticker")
    return text


def _normalize_cn(text: str) -> str:
    found = _CN_TICKER.match(text)
    if found is None:
        raise ValueError("invalid_ticker: 不是 A 股主板代码")
    digits, suffix = found.groups()
    if digits[:3] in ("688", "689"):
        raise ValueError("invalid_ticker: 科创板不在范围内")
    if digits[:3] in ("300", "301"):
        raise ValueError("invalid_ticker: 创业板不在范围内")
    if digits[0] in ("4", "8") or digits[:3] == "920":
        raise ValueError("invalid_ticker: 北交所不在范围内")
    board = _CN_SUFFIX.get(digits[:3])
    if board is None or (suffix is not None and suffix != board):
        raise ValueError("invalid_ticker: 不是 A 股主板代码")
    return f"{digits}.{board}"


def tz() -> ZoneInfo:
    return ZoneInfo(current().timezone)


def _reset() -> None:
    """Tests only: drop the process default and strict mode."""
    global _process_market, _strict
    _process_market = None
    _strict = False
