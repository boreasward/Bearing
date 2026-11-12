"""A-share industry: the Shenwan level-1 name (primary) or the CSRC industry from baostock (backup).

The group of a baostock answer is a CSRC industry name and never hits the tech-growth list; that is expected (spec §7.1).
"""
from __future__ import annotations

import dataclasses
import re

import investment_assistant.core.market as market
from investment_assistant.data.adapter_support import ONCE, cn_source, make_adapter
from investment_assistant.data.adapter_types import DEFAULT_FALLBACK_KINDS, Source
from investment_assistant.data.adapters import sector as us_sector
from investment_assistant.data.cn import baostock_client
from investment_assistant.data.fetch_policy import FetchError

_CSRC = re.compile(r'^([A-Z]\d{2})(.+)$')


def _fetch_sw(target, *, session, start, end, deps, now):
    table = cn_source(deps, 'sw').fetch_sw_table(today=now.astimezone(market.tz()).date())
    entry = table.get(target)
    if entry is None:
        raise FetchError(f'{target} is not in the Shenwan classification file', kind='empty')
    code, name = entry
    return [{'sic': code, 'sic_description': name, 'group': name, 'source': 'sw'}]


def _baostock_code(ticker: str) -> str:
    digits, _, board = ticker.partition('.')
    return f'{board.lower()}.{digits}'


def _baostock_query(deps):
    injected = (deps.sources or {}).get('baostock')
    return injected.query if injected is not None and hasattr(injected, 'query') else baostock_client.query


def _fetch_baostock(target, *, session, start, end, deps, now):
    rows = _baostock_query(deps)('query_stock_industry', code=_baostock_code(target))
    industry = str(rows[0].get('industry') or '').strip() if rows else ''
    if not industry:
        raise FetchError(f'baostock has no industry for {target}', kind='empty')
    found = _CSRC.match(industry)
    code, name = (found.group(1), found.group(2).strip()) if found else (None, industry)
    return [{'sic': code, 'sic_description': name, 'group': name, 'source': 'baostock'}]


def _store(conn, rows, *, target, source_id, now):
    return us_sector._store(conn, rows, target=target, source_id=source_id, now=now)    # appends only when the answer changed


ADAPTER = dataclasses.replace(make_adapter('sector', '行业分类', '申万一级行业；备源为证监会行业', 'sector_classifications',
    (Source('sw', _fetch_sw, ONCE, '申万行业分类文件（按日缓存），一级行业由行业代码前缀得到'),
     Source('baostock', _fetch_baostock, ONCE, 'baostock 证监会行业，不会命中科技成长清单')),
    _store, us_sector._latest, days=90,
    coverage_note='覆盖 = 最新行业答案在 session 前 90 天内采集；缺分类保留 None。'),
    fallback_kinds=DEFAULT_FALLBACK_KINDS | {'parse'})      # an unreadable or unmappable Shenwan table reads the backup
