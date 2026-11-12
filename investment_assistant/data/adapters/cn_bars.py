"""A-share daily bars (stocks, ETFs, indices): fetched unadjusted, stored in the current split basis, with halts.

Stocks need two things from baostock before anything is stored: the split / dividend events and the forward-adjusted
closes. Without them the stock fails as a whole (``复权事件取不到``), for the primary and the backup source alike.
Tencent supplies the daily rows; baostock's unadjusted rows add the previous close and the trading status (additional
information: its failure does not fail the fetch). ``rows.facts`` carries ``vendor`` (who supplied the rows, also
``price_bars.source``), ``suspended``, ``suspension_check`` (``ok`` | ``eastmoney`` | ``unavailable``) and ``skipped``.

``repo.read_bar_extras`` reads only the latest revision per date, so every row carries ``prev_close`` /
``cash_dividend`` whenever they are known. A run in which baostock's raw rows are unavailable cannot know the
previous closes of earlier revisions, so a revision it appends has ``prev_close`` NULL.
"""
from __future__ import annotations

import threading
from datetime import date

import investment_assistant.core.market as market
from investment_assistant.data import fetch_policy, repo
from investment_assistant.data.adapter_support import cn_source, make_adapter, receipt
from investment_assistant.data.adapter_types import Rows, Source
from investment_assistant.data.cn.basis import to_split_basis
from investment_assistant.data.fetch_policy import FetchError


def ticker_kind(ticker: str) -> str:
    """``index`` (the profile's benchmark / relative-strength benchmark), ``stock`` (a main-board code) or ``etf``."""
    profile = market.current()
    if ticker in (profile.benchmark, profile.rs_benchmark):
        return "index"
    try:
        market.normalize_ticker(ticker)
    except ValueError:
        return "etf"
    return "stock"


# The stock's adjustments failed during the primary source: the backup needs the same ones, so it re-raises that
# failure instead of asking baostock again (which is down or flaky, and each ask costs the retries of the outer fetch).
# Keyed by (target, session); a success clears the entry, recording a newer session drops the older sessions.
_FAILED_ADJUSTMENTS: dict[tuple[str, date], FetchError] = {}
_FAILED_LOCK = threading.Lock()


def clear_failed_adjustments() -> None:
    with _FAILED_LOCK:
        _FAILED_ADJUSTMENTS.clear()


def _remember_adjustment(target: str, end: date, failure: FetchError | None) -> None:
    with _FAILED_LOCK:
        if failure is None:
            _FAILED_ADJUSTMENTS.pop((target, end), None)
            return
        for key in [k for k in _FAILED_ADJUSTMENTS if k[1] < end]:
            del _FAILED_ADJUSTMENTS[key]
        _FAILED_ADJUSTMENTS[(target, end)] = failure


def _adjustments(deps, target: str, start: date, end: date):
    """(events, forward-adjusted closes) of a stock; either missing fails the stock (and is remembered, see above)."""
    try:
        found = _fetch_adjustments(deps, target, start, end)
    except FetchError as exc:
        _remember_adjustment(target, end, exc)
        raise
    _remember_adjustment(target, end, None)
    return found


def _fetch_adjustments(deps, target: str, start: date, end: date):
    baostock = cn_source(deps, "baostock")
    try:
        events = baostock.fetch_events(target, start=start, end=end)
    except FetchError as exc:
        raise FetchError(f"复权事件取不到：{exc}", kind=exc.kind) from None
    try:
        fore = baostock.fetch_fore_close(target, start=start, end=end)
    except FetchError as exc:
        raise FetchError(f"复权事件取不到（前复权收盘）：{exc}", kind=exc.kind) from None
    if not fore:
        raise FetchError("复权事件取不到：前复权收盘为空", kind="empty")
    return events, fore


def _within(rows: list[dict], start: date, end: date) -> list[dict]:
    return [row for row in rows if start <= row["price_date"] <= end]


def _bars(deps, target: str, kind: str, start: date, end: date) -> tuple[str, list[dict]]:
    """(vendor, rows): an index comes from the index company first and falls back to Tencent, both when the index
    source has nothing and when its last bar is earlier than ``end`` (it may lack today's bar while Tencent has it).
    A fallback that does not reach further than the index source's own rows never replaces them; dates are never
    relabelled — every row keeps the date its vendor gave it."""
    if kind == "index":
        try:
            rows = _within(cn_source(deps, "index").fetch_index_bars(target, start=start, end=end), start, end)
        except Exception:       # noqa: BLE001 - a transport or parsing failure of the index source: Tencent takes over
            rows = []
        if rows and max(row["price_date"] for row in rows) >= end:
            return "csindex", rows
        if rows:
            try:
                later = _within(cn_source(deps, "tencent").fetch_bars(target, start=start, end=end), start, end)
            except Exception:   # noqa: BLE001 - Tencent is only a completion here: the index source's rows stand
                later = []
            if later and max(row["price_date"] for row in later) > max(row["price_date"] for row in rows):
                return "tencent", later
            return "csindex", rows
    return "tencent", _within(cn_source(deps, "tencent").fetch_bars(target, start=start, end=end), start, end)


def _suspensions(deps, target: str, kind: str, meta: dict | None, start: date, end: date) -> tuple[list[date], str]:
    if kind == "index":
        return [], "ok"                                    # an index does not halt
    if meta is not None:
        return sorted(day for day, row in meta.items() if not row["trading"]), "ok"
    try:
        table = cn_source(deps, "eastmoney").fetch_suspended_days(start=start, end=end)
        return sorted(table.get(target, ())), "eastmoney"
    except Exception:       # noqa: BLE001 - the halt table is an extra: without it halts and gaps cannot be told apart
        return [], "unavailable"


def _fetch_tencent(target, *, session, start, end, deps, now):
    kind = ticker_kind(target)
    events, fore = _adjustments(deps, target, start, end) if kind == "stock" else ([], None)
    vendor, raw = _bars(deps, target, kind, start, end)
    if not raw:
        raise FetchError(f"{target} 日线为空", kind="empty")
    meta = None
    if kind != "index":
        try:
            meta = {row["price_date"]: row for row in cn_source(deps, "baostock").fetch_raw(target, start=start, end=end)}
        except FetchError:
            meta = None
    carried = [{**row, "prev_close": (meta or {}).get(row["price_date"], {}).get("prev_close")} for row in raw]
    have = {row["price_date"] for row in raw}
    suspended, check = _suspensions(deps, target, kind, meta, start, end)
    skipped = sorted(day for day, row in (meta or {}).items() if row["trading"] and row["close"] is not None and day not in have)
    return Rows(to_split_basis(carried, events, fore_close=fore), vendor=vendor, suspended=suspended,
                suspension_check=check, skipped=skipped)


def _fetch_baostock(target, *, session, start, end, deps, now):
    kind = ticker_kind(target)
    with _FAILED_LOCK:
        earlier = _FAILED_ADJUSTMENTS.get((target, end))
    if kind == "stock" and earlier is not None:
        # final (attempts set): the enclosing fetch must not retry a failure that is only being repeated
        raise FetchError(str(earlier), kind=earlier.kind,
                         attempts=[{"n": 1, "kind": earlier.kind, "status": None, "elapsed_ms": 0}])
    events, fore = _adjustments(deps, target, start, end) if kind == "stock" else ([], None)
    raw = cn_source(deps, "baostock").fetch_raw(target, start=start, end=end)
    usable, skipped = [], []
    for row in raw:
        if not row["trading"]:
            continue
        if any(row[key] is None for key in ("open", "high", "low", "close", "volume")):
            skipped.append(row["price_date"])
        else:
            usable.append(row)
    if not usable:
        raise FetchError(f"{target} 日线为空", kind="empty")
    suspended = sorted(row["price_date"] for row in raw if not row["trading"])
    return Rows(to_split_basis(usable, events, fore_close=fore), vendor="baostock", suspended=suspended,
                suspension_check="ok", skipped=sorted(skipped))


def _store(conn, rows, *, target, source_id, now):
    counts = repo.store_bars(conn, target, rows, now=now, source=rows.facts.get("vendor", source_id))
    repo.store_suspensions(conn, target, rows.facts["suspended"], now=now,
                           source="eastmoney" if rows.facts.get("suspension_check") == "eastmoney" else "baostock")
    return receipt(counts, rows, "price_date")


ADAPTER = make_adapter(
    "bars", "日线", "日线价格（送转口径）、复权收盘与停牌", "price_bars",
    (Source("tencent", _fetch_tencent, fetch_policy.FetchPolicy(),
            "主源：个股与 ETF 用腾讯日线（手换算成股）；指数先用中证指数公司行情，失败再用腾讯；复权事件与前复权收盘、前收盘与交易状态取自 baostock"),
     Source("baostock", _fetch_baostock, fetch_policy.FetchPolicy(), "备源：baostock 未复权日线，同样需要复权事件与前复权收盘")),
    _store, repo.latest_bar_dates,
    coverage_note="覆盖 = 目标中最新日线等于最近已收盘交易日的数量；停牌的交易日不算缺。")
