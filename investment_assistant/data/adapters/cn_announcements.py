"""A-share announcement lists (date, title, category, PDF link only): Cninfo first, the Eastmoney list as backup.

A window with no announcement is a success with no rows: it says nothing about missing data."""
from __future__ import annotations

import dataclasses

from datetime import timedelta

from investment_assistant.data import repo
from investment_assistant.data.adapter_support import ONCE, cn_source, make_adapter, receipt
from investment_assistant.data.adapter_types import DEFAULT_FALLBACK_KINDS, Source

WINDOW_DAYS = 120


def _list(source_name):
    def fetch(target, *, session, start, end, deps, now):
        return cn_source(deps, source_name).fetch_announcements(
            target, since=session - timedelta(days=WINDOW_DAYS), until=session)

    return fetch


def _store(conn, rows, *, target, source_id, now):
    return receipt(repo.store_announcements(conn, list(rows), now=now), rows, 'announced_on')


ADAPTER = dataclasses.replace(make_adapter('announcements', '公告', 'A 股公告列表：日期、标题、类别、PDF 链接', 'announcements',
    (Source('cninfo', _list('cninfo'), ONCE, '巨潮资讯公告查询；只取列表'),
     Source('eastmoney', _list('eastmoney'), ONCE, '东方财富公告列表；备源，只取列表')),
    _store, repo.latest_announcement_dates, days=WINDOW_DAYS,
    coverage_note='覆盖 = 近 120 天有公告的标的；无公告不等于缺数据。'),
    fallback_kinds=DEFAULT_FALLBACK_KINDS | {'parse'})      # a changed Cninfo response reads the backup list
