"""A-share statements (income and cash flow cumulative within the year, balance sheet at a point in time) as
observation rows shaped like the US ``research_rows.financial_rows`` output (pure: no market, calendar or I/O).

A statements dict is ``{"income": [...], "balance": [...], "cashflow": [...], "source_url", "source_hash"}`` where each
element is ``{"report_date", "notice_date", "report_type", <metric>: "<number>", ...}`` with ISO date strings and
the metric keys of ``INCOME`` / ``CASHFLOW`` / ``BALANCE`` (a metric the source does not have is simply absent).
Income and cash-flow values are year-to-date; this module turns them into single quarters and never invents one: a
quarter that needs a missing earlier cumulative figure has no row. If a report date appears more than once, the entry
with the latest notice date is the one used (see ``_periods``).
"""
from __future__ import annotations

import json
from datetime import date
from decimal import Decimal, InvalidOperation

CURRENCY = "CNY"
CONSOLIDATED, PARENT = "cn:consolidated", "cn:parent"

# metric -> (label, basis)
INCOME = {"revenue": ("营业收入", CONSOLIDATED), "operating_income": ("营业利润", CONSOLIDATED),
          "net_income": ("净利润", CONSOLIDATED), "net_income_parent": ("归母净利润", PARENT)}
CASHFLOW = {"operating_cash_flow": ("经营活动现金流净额", CONSOLIDATED),
            "investing_cash_flow": ("投资活动现金流净额", CONSOLIDATED),
            "financing_cash_flow": ("筹资活动现金流净额", CONSOLIDATED)}
BALANCE = {"assets": ("资产总计", CONSOLIDATED), "liabilities": ("负债合计", CONSOLIDATED),
           "equity_parent": ("归属于母公司股东权益", PARENT), "cash": ("货币资金", CONSOLIDATED),
           "long_term_debt": ("长期借款", CONSOLIDATED), "bonds_payable": ("应付债券", CONSOLIDATED)}
DEBT_LINES = ("long_term_debt", "bonds_payable")           # the sheets the source gives often lack these two
NO_DEBT_LINE_NOTE = "数据源的资产负债表没有这一项"

_FORM = {(3, 31): "一季报", (6, 30): "半年报", (9, 30): "三季报", (12, 31): "年报"}
_QUARTER_START = {(3, 31): (1, 1), (6, 30): (4, 1), (9, 30): (7, 1), (12, 31): (10, 1)}
_PRIOR = {(6, 30): (3, 31), (9, 30): (6, 30), (12, 31): (9, 30)}      # the cumulative a quarter subtracts


def _number(value) -> Decimal | None:
    if value is None or isinstance(value, bool):
        return None
    try:
        number = value if isinstance(value, Decimal) else Decimal(str(value).strip())
    except (InvalidOperation, ValueError):
        return None
    return number if number.is_finite() else None


def _json_number(value: Decimal | None):
    """int when whole, else float: the shape the US rows carry (``json.dumps`` cannot take a Decimal)."""
    if value is None:
        return None
    return int(value) if value == value.to_integral_value() else float(value)


def _period(entry: dict) -> date | None:
    try:
        day = date.fromisoformat(str(entry.get("report_date"))[:10])
    except ValueError:
        return None
    return day if (day.month, day.day) in _FORM else None


def _payload(metric, label, basis, value, *, start, end, kind, form, filed, note=None) -> dict:
    return {"metric": metric, "value": _json_number(value), "unit": CURRENCY, "basis": basis, "start": start,
            "end": end, "period_kind": kind, "form": form, "accession": None, "filed": filed, "concept": None,
            "label": label, "note": note}


def _row(payload: dict, *, source_url, source_hash) -> dict:
    key = json.dumps([payload.get(k) for k in ("metric", "unit", "basis", "start", "end", "accession", "concept")],
                     separators=(",", ":"))
    return {"natural_key": key, "payload": payload, "disclosed_at": payload["filed"],
            "source_url": source_url, "source_hash": source_hash}


def _periods(entries: list[dict]) -> dict[date, dict]:
    """Entries by report date (a period with no readable date, or no notice date, is dropped: it cannot be
    placed in time, and a fact is only visible from the day it was announced).

    When one report date has several entries (a restated report), the one with the latest notice date wins; of two
    with the same notice date, the one later in the list."""
    out: dict[date, dict] = {}
    for entry in entries or []:
        day = _period(entry)
        notice = str(entry.get("notice_date") or "").strip()[:10]
        if day is None or not notice:
            continue
        kept = out.get(day)
        if kept is None or notice >= str(kept["notice_date"])[:10]:
            out[day] = entry
    return out


def _flow_rows(entries, metrics, *, missing_note):
    by_date = _periods(entries)
    for day, entry in sorted(by_date.items()):
        key = (day.month, day.day)
        start = date(day.year, *_QUARTER_START[key]).isoformat()
        filed = str(entry["notice_date"])[:10]
        for metric, (label, basis) in metrics.items():
            cumulative = _number(entry.get(metric))
            note, value = None, None
            if cumulative is None:
                if missing_note is None:
                    continue
                note = missing_note
            elif key in _PRIOR:
                prior = by_date.get(date(day.year, *_PRIOR[key]))
                earlier = _number(prior.get(metric)) if prior is not None else None
                if earlier is None:
                    continue                             # not enough to subtract: no quarter, nothing invented
                value = cumulative - earlier
            else:
                value = cumulative
            yield _payload(metric, label, basis, value, start=start, end=day.isoformat(), kind="duration",
                           form=_FORM[key], filed=filed, note=note)


def _balance_rows(entries, *, missing_note):
    for day, entry in sorted(_periods(entries).items()):
        form, filed = _FORM[(day.month, day.day)], str(entry["notice_date"])[:10]
        for metric, (label, basis) in BALANCE.items():
            value = _number(entry.get(metric))
            note = None
            if value is None:
                if metric in DEBT_LINES:
                    note = missing_note or NO_DEBT_LINE_NOTE
                elif missing_note is not None:
                    note = missing_note
                else:
                    continue
            yield _payload(metric, label, basis, value, start=None, end=day.isoformat(), kind="instant",
                           form=form, filed=filed, note=note)


def statements_to_rows(statements: dict, *, ticker: str, missing_note: str | None = None) -> list[dict]:
    """Observation rows ``{natural_key, payload, disclosed_at, source_url, source_hash}`` for one stock.

    ``missing_note`` is for a backup source that covers few metrics: every metric a period lacks then gets a row with
    ``value=None`` and that note (instead of only the two debt lines of the balance sheet)."""
    payloads = [*_flow_rows(statements.get("income"), INCOME, missing_note=missing_note),
                *_flow_rows(statements.get("cashflow"), CASHFLOW, missing_note=missing_note),
                *_balance_rows(statements.get("balance"), missing_note=missing_note)]
    url, digest = statements.get("source_url"), statements.get("source_hash")
    rows = {}
    for payload in payloads:
        row = _row(payload, source_url=url, source_hash=digest)
        rows[row["natural_key"]] = row
    return sorted(rows.values(), key=lambda r: (r["payload"]["end"], r["payload"]["metric"]))
