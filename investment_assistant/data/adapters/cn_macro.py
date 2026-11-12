"""The A-share term spread (10-year minus 2-year treasury yield, percentage points) from Eastmoney, stored as ``CN10Y2Y``.

No API key and no backup source; a window without any observation is a failure."""
from __future__ import annotations

from datetime import timedelta

import investment_assistant.core.market as market
from investment_assistant.data import repo
from investment_assistant.data.adapter_support import ONCE, cn_source, make_adapter, receipt
from investment_assistant.data.adapter_types import Source
from investment_assistant.data.fetch_policy import FetchError
from investment_assistant.data.market_constants import MACRO_LOOKBACK_DAYS


def _fetch(target, *, session, start, end, deps, now):
    if target not in market.current().macro_series:
        raise FetchError(f'未知宏观序列：{target}', kind='other', target=target)
    rows = cn_source(deps, 'eastmoney').fetch_term_spread(start=session - timedelta(days=MACRO_LOOKBACK_DAYS), end=end)
    if not rows:
        raise FetchError('东方财富国债收益率表在窗口内没有可用的 10 年与 2 年同日数据', kind='empty', target=target)
    return rows


def _store(conn, rows, *, target, source_id, now):
    return receipt(repo.store_macro(conn, target, rows, now=now), rows, 'obs_date')


ADAPTER = make_adapter('macro', '国债期限利差', '10 年减 2 年国债收益率（百分点）', 'macro_observations',
    (Source('eastmoney', _fetch, ONCE, '东方财富数据中心国债收益率；无备源'),), _store, repo.latest_macro_dates,
    days=7, per_ticker=False,
    coverage_note='覆盖 = 有观测值的序列数；最新观测早于 session 前7天独立标滞后。')
