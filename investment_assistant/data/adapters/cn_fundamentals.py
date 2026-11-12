"""A-share fundamentals: Eastmoney's three statements first, baostock's profit indicators as backup.

Both go through ``data.cn.financials.statements_to_rows``, so the rows have the US shape (single quarters, ``CNY``,
instant balance-sheet lines) and ``repo.financial_quarters`` reads them unchanged. The backup covers only revenue and
net profit; every other line of a period it knows is an empty row that says so."""
from __future__ import annotations

import dataclasses
import hashlib
import json
from datetime import date

from investment_assistant.data import repo
from investment_assistant.data.adapter_support import ONCE, cn_source, make_adapter
from investment_assistant.data.adapter_types import DEFAULT_FALLBACK_KINDS, Source
from investment_assistant.data.cn import baostock_client
from investment_assistant.data.cn.financials import statements_to_rows
from investment_assistant.data.fetch_policy import FetchError
from investment_assistant.data.identity import stock_id

BAOSTOCK_MISSING_NOTE = 'baostock 没有这一项'
_QUARTER_ENDS = {1: (3, 31), 2: (6, 30), 3: (9, 30), 4: (12, 31)}
_REPORT_TYPE = {1: '一季报', 2: '中报', 3: '三季报', 4: '年报'}
_PROFIT_COLUMNS = {'MBRevenue': 'revenue', 'netProfit': 'net_income'}      # baostock query_profit_data -> metric key


def _fetch(target, *, session, start, end, deps, now):
    rows = statements_to_rows(cn_source(deps, 'eastmoney').fetch_statements(target), ticker=target)
    if not rows:
        raise FetchError(f'东方财富没有可用的 {target} 财报期', kind='empty', target=target)
    return rows


def baostock_entry(row: dict, quarter: int) -> dict | None:
    """One ``query_profit_data`` row as an income entry of the statements dict (the one place that maps baostock's
    field names; they are unverified, go-live step R3 checks them): ``statDate`` / ``pubDate`` are the report and notice
    dates, ``MBRevenue`` / ``netProfit`` the year-to-date revenue and net profit. ``None`` when a date is missing."""
    report, notice = str(row.get('statDate') or '')[:10], str(row.get('pubDate') or '')[:10]
    if not report or not notice:
        return None
    entry = {'report_date': report, 'notice_date': notice, 'report_type': _REPORT_TYPE[quarter]}
    for column, metric in _PROFIT_COLUMNS.items():
        if str(row.get(column) or '').strip():
            entry[metric] = str(row[column]).strip()
    return entry


def _baostock(target, *, session, start, end, deps, now):
    code, board = target.split('.')
    # The injected baostock source may offer ``query``; the real source module has none, so the shared client is used.
    query = getattr(cn_source(deps, 'baostock'), 'query', None) or baostock_client.query
    income, seen = [], []
    for year in (session.year - 1, session.year):
        for quarter, (month, day) in _QUARTER_ENDS.items():
            if date(year, month, day) > session:
                continue
            found = query('query_profit_data', code=f'{board.lower()}.{code}', year=year, quarter=quarter)
            seen.extend(found)
            entry = baostock_entry(found[0], quarter) if found else None
            if entry is not None:
                income.append(entry)
    if not income:
        raise FetchError(f'baostock 没有 {target} 的财务指标', kind='empty', target=target)
    stubs = [{k: v for k, v in entry.items() if k in ('report_date', 'notice_date', 'report_type')} for entry in income]
    digest = hashlib.sha256(json.dumps(seen, ensure_ascii=False, sort_keys=True).encode()).hexdigest()
    statements = {'income': income, 'balance': stubs, 'cashflow': stubs,
                  'source_url': f'baostock://query_profit_data/{board.lower()}.{code}', 'source_hash': digest}
    return statements_to_rows(statements, ticker=target, missing_note=BAOSTOCK_MISSING_NOTE)


def _store(conn, rows, *, target, source_id, now):
    """The primary stores everything (a changed value appends a revision, the usual append-only rule). The backup only
    adds keys (period and metric) the store has from no source yet: it covers few metrics, so it must never turn a real
    value into an empty row or revise one, nor flip a key back and forth with the primary."""
    sid = stock_id(target)
    skipped = 0
    if source_id != 'eastmoney':
        have = {r['natural_key'] for r in repo.read_rows(conn, sid, 'financials')}
        kept = [r for r in rows if r['natural_key'] not in have]
        skipped, rows = len(rows) - len(kept), kept
    result = repo.store_observation_rows(conn, sid, 'financials', rows, now=now)
    return {**result, 'existing': result['existing'] + skipped}


def _latest(conn, targets, *, cutoff_at):
    return repo.latest_observation_dates(conn, targets, dataset='financials', cutoff_at=cutoff_at)


ADAPTER = dataclasses.replace(make_adapter('fundamentals', '公司财务', 'A 股三大报表的单季科目', 'us_research_observations(financials)',
    (Source('eastmoney', _fetch, ONCE, '东方财富数据中心三大报表；累计值拆成单季'),
     Source('baostock', _baostock, ONCE, 'baostock 盈利指标；只覆盖营业收入与净利润，其余给空值行')),
    _store, _latest, days=120, coverage_note='覆盖 = 最新disclosed_at不早于session前120天。'),
    fallback_kinds=DEFAULT_FALLBACK_KINDS | {'parse'})      # a changed Eastmoney response reads the backup
