"""A-share news metadata from the Eastmoney search endpoint (titles, media and times only; no body, no backup source)."""
from __future__ import annotations

from investment_assistant.data import repo
from investment_assistant.data.adapter_support import ONCE, cn_source, make_adapter, receipt
from investment_assistant.data.adapter_types import Rows, Source

NEWS_COUNT = 20


def _fetch(target, *, session, start, end, deps, now):
    rows = cn_source(deps, 'eastmoney').fetch_news(target, count=NEWS_COUNT)
    return rows if isinstance(rows, Rows) else Rows(rows, fetched=len(rows), skipped=0)


def _store(conn, rows, *, target, source_id, now):
    kept = [row for row in rows if row['published_at'] is None or row['published_at'] <= now]
    return {**receipt(repo.store_news(conn, [(r, [target]) for r in kept], now=now), kept, 'published_at'),
            'after_cutoff_dropped': len(rows) - len(kept)}


ADAPTER = make_adapter('news', '资讯', '资讯标题供研究读取', 'news_items',
    (Source('eastmoney', _fetch, ONCE, '东方财富搜索；发布时间按北京时间读、存为UTC；无备源'),),
    _store, repo.latest_news_at, days=7,
    coverage_note='覆盖 = 近 7 天有资讯标题的标的数（按 UTC 零点计窗口）。')
