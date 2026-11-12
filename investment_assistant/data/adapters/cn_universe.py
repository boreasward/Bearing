"""The A-share screening universe: CSI 300 main-board constituents, kept as dated snapshot files.

Primary the index company's constituent workbook, backup baostock's CSI 300 list; the filter (main board only) and the
sanity bounds are the same for both. The file's own date is the fetch day, so ``as_of`` is today in Beijing.
"""
from __future__ import annotations

import dataclasses
from datetime import date, datetime

import investment_assistant.core.market as market
from investment_assistant.data import universes
from investment_assistant.data.adapter_support import ONCE, cn_source, make_adapter
from investment_assistant.data.adapter_types import DEFAULT_FALLBACK_KINDS, Source
from investment_assistant.data.cn import baostock_client, names, universe_snapshots
from investment_assistant.data.cn.universe_snapshots import CnUniverse, UniverseError
from investment_assistant.data.fetch_policy import FetchError
from investment_assistant.data.sources import cn_csindex

MIN_MEMBERS = 200
MAX_MEMBERS = 300


def _today(now: datetime) -> date:
    return now.astimezone(market.tz()).date()


def _snapshot_row(target: str, source_id: str, raw_rows: list[dict], now: datetime) -> list[dict]:
    members, info = cn_csindex.parse_constituents(raw_rows)
    if not MIN_MEMBERS <= len(members) <= MAX_MEMBERS:
        raise FetchError(f'{source_id}: {len(members)} main-board constituents of {len(raw_rows)} rows, '
                         f'expected {MIN_MEMBERS}..{MAX_MEMBERS}', kind='parse')
    return [{'name': target, 'as_of': _today(now), 'source': source_id,
             'tickers': tuple(ticker for ticker, _ in members),
             'names': {ticker: name for ticker, name in members if name}, 'dropped': info['dropped']}]


def _fetch_csindex(target, *, session, start, end, deps, now):
    rows = cn_source(deps, 'csindex').fetch_constituents()
    return _snapshot_row(target, 'csindex', rows, now)


def _baostock_query(deps):
    """An injected baostock stand-in that can ``query``, else the shared client."""
    injected = (deps.sources or {}).get('baostock')
    return injected.query if injected is not None and hasattr(injected, 'query') else baostock_client.query


def _fetch_baostock(target, *, session, start, end, deps, now):
    rows = _baostock_query(deps)('query_hs300_stocks')
    if not rows:
        raise FetchError('baostock: query_hs300_stocks returned no rows', kind='empty')
    return _snapshot_row(target, 'baostock', cn_csindex.baostock_rows(rows), now)


def _store(conn, rows, *, target, source_id, now):
    loaded = rows[0]
    universe_snapshots.write_snapshot(CnUniverse(name=loaded['name'], as_of=loaded['as_of'], source=loaded['source'],
                                                 tickers=tuple(loaded['tickers']), names=dict(loaded['names']),
                                                 dropped=dict(loaded['dropped'])))
    names.NamesStore().update(loaded['names'])
    # Reading a file creates no database rows, like the US range file.
    return {'inserted': 0, 'existing': len(loaded['tickers']), 'latest': loaded['as_of']}


def _latest(conn, targets, *, cutoff_at):
    key = market.current().universe
    if key not in targets:
        return {}
    try:
        snapshot = universe_snapshots.load_latest()
    except UniverseError:
        return {}
    cutoff = cutoff_at.astimezone(market.tz()).date() if cutoff_at.tzinfo else cutoff_at.date()
    return {key: snapshot.as_of} if snapshot.as_of <= cutoff else {}


def _lagging(latest, session):
    if latest is None:
        return True
    return universes.cn_is_stale(latest.as_of if isinstance(latest, CnUniverse) else latest, session)


ADAPTER = dataclasses.replace(
    make_adapter('universe', '沪深 300 主板范围', '中证指数公司沪深 300 成分里的主板代码，按日期存快照', '.local/cn-workbench/universe/',
        (Source('csindex', _fetch_csindex, ONCE, '中证指数公司 000300cons.xls，只留主板'),
         Source('baostock', _fetch_baostock, ONCE, 'baostock 沪深 300 成分，同样只留主板')),
        _store, _latest, per_ticker=False, kind='manual', lock=False, lagging=_lagging,
        coverage_note='覆盖 = 快照里的主板成员数（200–300）；超过 10 个自然日未更新标过期。'),
    fallback_kinds=DEFAULT_FALLBACK_KINDS | {'parse'})      # a garbage file is a reason to read the backup
