"""What the collection adapters running today make of fixed upstream answers, for the Go adapters' tests.

A case becomes ``contracts/golden/adapters/<family>/<case>.json``. The upstream answers and the stored rows are made up
here; no database, no network.
"""
from __future__ import annotations

import json
import os
import tempfile
from contextlib import contextmanager
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal
from pathlib import Path
from types import SimpleNamespace
from typing import Any
from unittest.mock import patch

import pandas as pd
import requests

from investment_assistant.data import fetch_policy, repo
from investment_assistant.data import http as data_http
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.data.adapters import (bars, earnings, fred, fundamentals, news, sec_listing, sec_text, sector,
                                                universe)
from investment_assistant.data.sec import extraction
from investment_assistant.data.sources import edgar, nasdaq
from scripts.contracts import common

PRICES = ('open', 'high', 'low', 'close', 'adj_close')
NOW = datetime(2026, 11, 20, 23, 30, tzinfo=UTC)


def _case(source, name, given, output):
    return {'source': f'investment_assistant.data.{source}', 'case': name, 'input': given, 'output': output}


def _error(exc: BaseException) -> dict:
    kind, status = fetch_policy.classify_exception(exc)
    return {'error': str(exc), 'kind': kind, 'status': status}


def _text(value: Decimal) -> str:
    return format(value, 'f')


# ------------------------------------------------------------------ bars

def _bar(day: str, price: float, *, volume: int = 1000, adj: float | None = None, split: float = 1) -> dict:
    """One bar as the datasource hands it over: six places, text."""
    six = Decimal('0.000001')
    value = lambda x: _text(Decimal(str(x)).quantize(six))  # noqa: E731
    return {'date': day, 'open': value(price), 'high': value(price + 1), 'low': value(price - 1),
            'close': value(price), 'adj_close': value(price if adj is None else adj), 'volume': volume,
            'split_factor': value(split)}


def _frame(answer: dict) -> pd.DataFrame:
    """The DataFrame yfinance gives for these bars; a skipped date is a row without a close."""
    index, rows = [], []
    for bar in answer.get('bars', []):
        index.append(pd.Timestamp(bar['date']))
        rows.append({'Open': float(bar['open']), 'High': float(bar['high']), 'Low': float(bar['low']),
                     'Close': float(bar['close']), 'Adj Close': float(bar['adj_close']), 'Volume': bar['volume'],
                     'Stock Splits': 0 if Decimal(bar['split_factor']) == 1 else float(bar['split_factor'])})
    for day in answer.get('skipped', []):
        index.append(pd.Timestamp(day))
        rows.append({'Open': 1.0, 'High': 1.0, 'Low': 1.0, 'Close': float('nan'), 'Adj Close': float('nan'),
                     'Volume': 1, 'Stock Splits': 0})
    return pd.DataFrame(rows, index=index).sort_index() if rows else pd.DataFrame()


def _stored(rows: list[dict]) -> list[dict]:
    return [{'price_date': date.fromisoformat(r['date']), **{k: Decimal(r[k]) for k in PRICES},
             'volume': r['volume'], 'split_factor': Decimal(r['split_factor'])} for r in rows]


@contextmanager
def _stored_bars(rows: list[dict]):
    """repo's three reads, answered from ``rows`` (the latest revision of each stored date)."""
    stored = {row['price_date']: row for row in _stored(rows)}

    def before(conn, ticker, day):
        return sorted(d for d in stored if d < day)

    def splits(conn, ticker, *, cutoff_at=None):
        return [(d, stored[d]['split_factor']) for d in sorted(stored) if stored[d]['split_factor'] != 1]

    def oldest(conn, ticker, dates):
        found = sorted(set(dates) & set(stored))
        return stored[found[0]] if found else None

    with patch.object(repo, 'bar_dates_before', before), patch.object(repo, 'split_events', splits), \
            patch.object(repo, 'oldest_stored_bar', oldest):
        yield


def _bars_case(name: str, *, session: str, start: str, answers: list[dict], stored: list[dict] = ()) -> dict:
    asked: dict[tuple[str, str], dict] = {(a['start'], a['end']): a for a in answers}

    def fetcher(ticker, first, end_exclusive):
        key = (first.isoformat(), date.fromordinal(end_exclusive.toordinal() - 1).isoformat())
        if key not in asked:
            raise AssertionError(f'{name}: unexpected window {key}')
        return _frame(asked[key])

    @contextmanager
    def transaction():
        yield SimpleNamespace()

    deps = AdapterDeps(transaction=transaction, bar_fetcher=fetcher)
    given = {'target': 'SNDK', 'session': session, 'start': start, 'answers': answers, 'stored': list(stored)}
    day = date.fromisoformat(session)
    with _stored_bars(list(stored)):
        try:
            rows = bars._fetch('SNDK', session=day, start=date.fromisoformat(start), end=day, deps=deps, now=NOW)
        except Exception as exc:  # noqa: BLE001 - the error is the expected answer
            return _case('adapters.bars._fetch', name, given, _error(exc))
    return _case('adapters.bars._fetch', name, given, {
        'bars': [{'date': r['price_date'], **{k: _text(r[k]) for k in PRICES}, 'volume': r['volume'],
                  'split_factor': _text(r['split_factor'])} for r in rows],
        'skipped': rows.facts['skipped']})


def bars_cases() -> list[dict]:
    start, session = '2026-11-18', '2026-11-20'
    window = {'start': start, 'end': session,
              'bars': [_bar('2026-11-18', 200), _bar('2026-11-19', 202), _bar('2026-11-20', 204)]}
    before = [_bar('2026-11-16', 198), _bar('2026-11-17', 199)]
    same = [*before, _bar('2026-11-18', 200), _bar('2026-11-19', 202)]
    # SNDK 8-for-1: the evening before, Yahoo already gives the whole history in the new basis, without a split row.
    eve = {'start': start, 'end': session, 'bars': [
        _bar('2026-11-18', 25, volume=8000), _bar('2026-11-19', 25.25, volume=8000),
        _bar('2026-11-20', 25.5, volume=8000)]}
    older = {'start': '2026-11-16', 'end': '2026-11-17',
             'bars': [_bar('2026-11-16', 24.75, volume=8000), _bar('2026-11-17', 24.875, volume=8000)]}
    split_row = {'start': start, 'end': session, 'bars': [
        _bar('2026-11-18', 25), _bar('2026-11-19', 25.25), _bar('2026-11-20', 25.5, split=8)]}
    gap = {'start': start, 'end': session, 'bars': window['bars']}
    missing_day = {'start': start, 'end': session, 'bars': window['bars'][:2], 'skipped': [session]}
    return [
        _bars_case('bars.nothing_older_stored', session=session, start=start, answers=[window]),
        _bars_case('bars.same_basis_keeps_the_window', session=session, start=start, answers=[window], stored=same),
        _bars_case('bars.dividend_only_adj_close', session=session, start=start, answers=[window], stored=[
            *before, _bar('2026-11-18', 200, adj=199.1), _bar('2026-11-19', 202, adj=201.1)]),
        _bars_case('bars.session_refetched_alone', session=session, start=start,
                   answers=[missing_day, {'start': session, 'end': session, 'bars': [window['bars'][2]]}]),
        _bars_case('bars.session_still_incomplete', session=session, start=start,
                   answers=[missing_day, {'start': session, 'end': session, 'skipped': [session]}]),
        _bars_case('bars.split_eve_rebases_older_bars', session=session, start=start, answers=[eve, older],
                   stored=same),
        _bars_case('bars.new_split_row', session=session, start=start, answers=[split_row, older], stored=same),
        _bars_case('bars.known_split_row', session=session, start=start, answers=[split_row], stored=[
            *before, _bar('2026-11-18', 25), _bar('2026-11-20', 25.5, split=8)]),
        _bars_case('bars.no_common_date', session=session, start=start,
                   answers=[gap, {'start': '2026-11-02', 'end': '2026-11-17',
                                  'bars': [_bar('2026-11-02', 190)], 'skipped': ['2026-11-03']}],
                   stored=[_bar('2026-11-02', 190)]),
        _bars_case('bars.older_range_incomplete', session=session, start=start, answers=[eve, {
            'start': '2026-11-16', 'end': '2026-11-17', 'bars': [older['bars'][0]]}], stored=same),
        _bars_case('bars.older_range_empty', session=session, start=start, answers=[
            eve, {'start': '2026-11-09', 'end': '2026-11-17'}],
            stored=[*(_bar(f'2026-11-{d:02d}', 190) for d in (9, 10, 11, 12, 13, 16, 17)), _bar('2026-11-18', 200)]),
        _bars_case('bars.no_valid_bars', session=session, start=start, answers=[
            {'start': start, 'end': session, 'skipped': ['2026-11-18', '2026-11-19', session]},
            {'start': session, 'end': session}]),
        _bars_case('bars.empty_answer', session=session, start=start, answers=[{'start': start, 'end': session}]),
    ]


# ------------------------------------------------------------------ news

def _epoch(text: str) -> int:
    return int(datetime.fromisoformat(text).timestamp())


def news_cases() -> list[dict]:
    def item(**over):
        return {'title': 'Headline', 'link': 'https://example.com/a', 'publisher': 'Wire',
                'providerPublishTime': _epoch('2026-11-20T12:00:00+00:00'), 'relatedTickers': ['SNDK'], **over}

    raws = {
        'news.search_shape': [
            item(), item(title='  Padded  ', link='http://example.com/b'),
            item(title='Other company', link='https://example.com/c', relatedTickers=['MU']),
            item(title='No related list', link='https://example.com/d', relatedTickers=None),
            item(title='   ', link='https://example.com/e'), item(title='Bad link', link='ftp://example.com/f'),
            item(title='No time', link='https://example.com/g', providerPublishTime=0),
            item(title='Later than the cutoff', link='https://example.com/h',
                 providerPublishTime=_epoch('2026-11-21T00:00:00+00:00')),
        ],
        'news.nothing_matches': [item(relatedTickers=['MU'])],
    }
    out = []
    for name, raw in raws.items():
        rows, _ = news.normalize_yfinance(raw, ticker='sndk')
        kept = [r for r in rows if r['published_at'] is None or r['published_at'] <= NOW]
        out.append(_case('adapters.news.normalize_yfinance', name, {'ticker': 'SNDK', 'now': NOW, 'raw': raw},
                         {'rows': rows, 'stored': [r['url'] for r in kept],
                          'latest': max((r['published_at'] for r in kept if r['published_at']), default=None)}))
    metas = [
        {'ticker': 'SNDK', 'form': '8-K', 'edgar_url': 'https://www.sec.gov/a', 'items': ['2.02', '9.01'],
         'accepted_at': '2026-11-19T21:05:00+00:00'},
        {'ticker': 'SNDK', 'form': '8-K', 'edgar_url': 'https://www.sec.gov/b', 'items': [], 'accepted_at': None},
        {'ticker': 'SNDK', 'form': '10-Q', 'edgar_url': 'https://www.sec.gov/c'},
        {'ticker': 'SNDK', 'form': '8-K', 'edgar_url': ''},
    ]
    out.append(_case('adapters.news.filing_news', 'filing_news.eight_k_only', {'metas': metas},
                     [{**row, 'tickers': tickers} for row, tickers in news.filing_news(metas)]))
    return out


# ------------------------------------------------------------------ earnings

def earnings_cases() -> list[dict]:
    out = []
    today = date(2026, 11, 1)
    calendars = {
        'calendar.earliest_upcoming': ['2027-02-24', '2026-11-18'], 'calendar.today_counts': ['2026-11-01'],
        'calendar.all_past': ['2026-08-01'], 'calendar.none': [],
    }
    for name, days in calendars.items():
        calendar = {'Earnings Date': [date.fromisoformat(d) for d in days]} if days else {}
        out.append(_case('adapters.earnings.fetch_next', name, {'today': today, 'dates': days},
                         earnings.fetch_next('SNDK', fetcher=lambda t, c=calendar: c, today=today)))

    def payload(announcement, **over):
        return json.dumps({'data': {'announcement': announcement}, 'message': None, 'status': {'rCode': 200}, **over})

    answers = {
        'nasdaq.announced': (200, payload('Earnings announcement* for SNDK: Nov 18, 2026')),
        'nasdaq.earliest_upcoming': (200, payload('Feb 24, 2027 then NOVEMBER 18, 2026 after Oct 30, 2026')),
        'nasdaq.sept': (200, payload('expected Sep 3, 2027')),
        'nasdaq.past_only': (200, payload('Oct 30, 2026')),
        'nasdaq.no_announcement': (200, payload(None)),
        'nasdaq.no_data': (200, json.dumps({'data': None, 'status': {'rCode': 200}})),
        'nasdaq.impossible_date': (200, payload('Feb 30, 2027')),
        'nasdaq.api_error_code': (200, json.dumps({'data': None, 'status': {'rCode': 400}})),
        'nasdaq.http_503': (503, 'down'),
        'nasdaq.redirect': (302, ''),
        'nasdaq.not_json': (200, '<html>'),
        'nasdaq.not_an_object': (200, '[]'),
        'nasdaq.data_not_an_object': (200, json.dumps({'data': 'x'})),
        'nasdaq.announcement_not_text': (200, payload(5)),
    }
    for name, (status, body) in answers.items():
        class Transport:
            def __enter__(self):
                return self

            def __exit__(self, *args):
                return None

            def get(self, url, **kwargs):
                return SimpleNamespace(status_code=status, headers={}, json=lambda: json.loads(body))

        with patch.object(fetch_policy, 'policy_session', lambda *a, **k: Transport()):
            try:
                answer: Any = nasdaq.fetch_earnings_date('sndk', today=today)
            except Exception as exc:  # noqa: BLE001 - the error is the expected answer
                answer = _error(exc)
        out.append(_case('sources.nasdaq.fetch_earnings_date', name,
                         {'today': today, 'status': status, 'body': body}, answer))
    return out


# ------------------------------------------------------------------ SEC

# Passes the "has a contact" check without being anybody's address.
USER_AGENT = 'fixture-agent @'
TICKERS_URL = 'https://www.sec.gov/files/company_tickers.json'


def _submissions(cik: int) -> str:
    return f'https://data.sec.gov/submissions/CIK{cik:010d}.json'


def _answer(body, status: int = 200) -> dict:
    return {'status': status, 'body': body if isinstance(body, str) else json.dumps(body)}


DIRECTORY = _answer({'0': {'cik_str': 2000, 'ticker': 'SNDK', 'title': 'Sandisk'},
                     '1': {'cik_str': 3000, 'ticker': 'TSLA', 'title': 'Tesla'}})


def _sec_error(exc: BaseException) -> dict:
    return {**_error(exc), 'target': getattr(exc, 'target', None),
            'attempts': len(getattr(exc, 'attempts', []) or []) or None}


def _sec_fetch(adapter, responses: dict, *, ticker: str, start: str, end: str, user_agent: bool = True):
    """The adapter's own fetch over canned HTTP answers: (rows or None, error or None, attempts)."""

    class Session:
        def get(self, url, **kwargs):
            found = responses.get(url, {'status': 404, 'body': 'not found'})
            return SimpleNamespace(status_code=found['status'], content=found['body'].encode(), headers={})

    environment = {'SEC_USER_AGENT': USER_AGENT} if user_agent else {'SEC_USER_AGENT': ''}
    with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, environment):
        source = edgar.EdgarSource(Path(directory), session=Session(), sleep=lambda s: None)
        deps = AdapterDeps(transaction=lambda: None, filing_source=source)
        last = date.fromisoformat(end)
        try:
            outcome = adapter.sources[0].fetch(ticker, session=last, start=date.fromisoformat(start), end=last,
                                               deps=deps, now=NOW)
        except Exception as exc:  # noqa: BLE001 - the error is the expected answer
            return None, _sec_error(exc), None
        if isinstance(outcome, fetch_policy.Fetched):
            return outcome.value, None, len(outcome.attempts)
        return outcome, None, None


def _recent(rows: list[dict]) -> dict:
    keys = ('form', 'filingDate', 'accessionNumber', 'primaryDocument', 'acceptanceDateTime', 'items')
    return {key: [row.get(key, '') for row in rows] for key in keys}


def _filing(form, day, number, accepted='', items='', document=None):
    return {'form': form, 'filingDate': day, 'accessionNumber': f'0000002000-26-{number:06d}',
            'primaryDocument': document or f'doc{number}.htm', 'acceptanceDateTime': accepted, 'items': items}


def sec_filings_cases() -> list[dict]:
    listing = {
        'filings': {
            'recent': _recent([
                _filing('8-K', '2026-11-19', 1, '2026-11-19T21:05:09.000Z', '2.02,9.01'),
                _filing('4', '2026-11-18', 2, '2026-11-18T20:00:00.000Z'),
                _filing('10-Q', '2026-11-05', 3, '2026-11-05T21:00:00Z'),
                _filing('10-K', '2026-09-01', 4, 'not a time', None),
                _filing('8-K', '2026-11-20', 5, '2026-11-21T00:30:00.000Z', ' 5.02 , '),
                _filing('8-K', '2025-01-01', 6),
                _filing('10-Q', '2026-11-05', 3, '2026-11-05T21:00:00Z'),
            ]),
            'files': [
                {'name': 'CIK0000002000-submissions-001.json', 'filingFrom': '2024-01-01', 'filingTo': '2025-12-31'},
                {'name': 'CIK0000002000-submissions-002.json', 'filingFrom': '2010-01-01', 'filingTo': '2023-12-31'},
            ],
        }
    }
    archive = _recent([_filing('10-Q', '2025-11-06', 7, '2025-11-06T21:00:00.000Z')])
    good = {TICKERS_URL: DIRECTORY, _submissions(2000): _answer(listing),
            'https://data.sec.gov/submissions/CIK0000002000-submissions-001.json': _answer(archive)}
    tesla = {TICKERS_URL: DIRECTORY, _submissions(3000): _answer({'filings': {'files': [], 'recent': _recent([
        _filing('10-K', '2026-02-01', 8, '2026-02-01T21:00:00Z'),
        _filing('10-Q', '2026-11-02', 9, '2026-11-02T21:00:00Z')])}})}

    def case(name, responses, *, ticker='SNDK', user_agent=True):
        start, end = '2025-09-27', '2026-11-20'
        given = {'ticker': ticker, 'start': start, 'end': end, 'now': NOW, 'user_agent': user_agent,
                 'responses': responses}
        rows, error, attempts = _sec_fetch(sec_listing.ADAPTER, responses, ticker=ticker, start=start, end=end,
                                           user_agent=user_agent)
        if error is None:
            kept, dropped = edgar.drop_after_cutoff(rows, NOW)
            output = {'metas': rows, 'attempts': attempts, 'dropped': dropped,
                      'news': [{**item, 'tickers': tickers} for item, tickers in news.filing_news(kept)],
                      'latest': max((r['filing_date'] for r in kept), default=None)}
        else:
            output = error
        return _case('adapters.sec_listing', name, given, output)

    def with_listing(body, status=200):
        return {TICKERS_URL: DIRECTORY, _submissions(2000): _answer(body, status)}

    bad_name = {'filings': {'recent': _recent([]), 'files': [
        {'name': '../x.json', 'filingFrom': '2026-01-01', 'filingTo': '2026-12-31'}]}}
    bad_accession = {'filings': {'files': [], 'recent': _recent([
        {**_filing('10-Q', '2026-11-05', 3), 'accessionNumber': 'x'}])}}
    return [
        case('sec_filings.recent_and_archive', good),
        case('sec_filings.tsla_without_annual', tesla, ticker='TSLA'),
        case('sec_filings.unknown_ticker', {TICKERS_URL: DIRECTORY}, ticker='NOPE'),
        case('sec_filings.no_user_agent', good, user_agent=False),
        case('sec_filings.directory_503', {TICKERS_URL: _answer('down', 503)}),
        case('sec_filings.directory_not_json', {TICKERS_URL: _answer('<html>')}),
        case('sec_filings.submissions_404', {TICKERS_URL: DIRECTORY}),
        case('sec_filings.submissions_not_json', with_listing('<html>')),
        case('sec_filings.submissions_empty_body', with_listing('')),
        case('sec_filings.no_files_index', with_listing({'filings': {'recent': _recent([])}})),
        case('sec_filings.uneven_arrays', with_listing({'filings': {'files': [], 'recent': {
            'form': ['10-Q'], 'filingDate': [], 'accessionNumber': [], 'primaryDocument': []}}})),
        case('sec_filings.bad_archive_name', with_listing(bad_name)),
        case('sec_filings.bad_accession', with_listing(bad_accession)),
    ]


def _fact(value, end, filed, *, start=None, number=1, form='10-Q', **over):
    row = {'val': value, 'end': end, 'filed': filed, 'accn': f'0000002000-26-{number:06d}', 'form': form,
           'fy': 2026, 'fp': 'Q3', **over}
    if start:
        row['start'] = start
    return row


def fundamentals_cases() -> list[dict]:
    quarter = {'start': '2026-07-01'}
    facts = {'cik': 2000, 'entityName': 'Sandisk', 'facts': {'us-gaap': {
        'Revenues': {'units': {'USD': [
            _fact(1500000000, '2026-09-30', '2026-11-05', frame='CY2026Q3', **quarter),
            _fact(1500000000, '2026-09-30', '2026-11-05', **quarter),
            _fact(1400000000.5, '2026-06-30', '2026-08-05', start='2026-04-01', number=2),
            _fact(1, '2026-06-30', '2026-08-05', start='2026-07-01', number=3),
            _fact(None, '2026-03-31', '2026-05-05', number=4),
            _fact(9, '2026-03-31', '2026-05-05', number=5, form='S-1'),
            _fact(9, 'sometime', '2026-05-05', number=6),
            {**_fact(9, '2026-03-31', '2026-05-05'), 'accn': 'x'},
        ], 'USDm': [_fact(9, '2026-09-30', '2026-11-05')]}},
        'EarningsPerShareDiluted': {'units': {'USD/shares': [
            _fact(1.25, '2026-09-30', '2026-11-05', **quarter),
            _fact(1.3, '2026-09-30', '2026-11-09', **quarter),
        ], 'USD': [_fact(9, '2026-09-30', '2026-11-05')]}},
        'CommonStockSharesOutstanding': {'units': {'shares': [_fact(145000000, '2026-09-30', '2026-11-05')]}},
        'ProfitLoss': {'units': {'USD': [_fact(-25000000.0, '2026-09-30', '2026-11-05', **quarter)]}},
        'NetIncomeLoss': {'units': {'USD': [_fact(1e16, '2026-09-30', '2026-11-05', **quarter)]}},
        'SomethingElse': {'units': {'USD': [_fact(9, '2026-09-30', '2026-11-05')]}},
    }}}
    url = 'https://data.sec.gov/api/xbrl/companyfacts/CIK0000002000.json'

    def case(name, responses, *, ticker='SNDK', user_agent=True):
        given = {'ticker': ticker, 'user_agent': user_agent, 'responses': responses}
        rows, error, attempts = _sec_fetch(fundamentals.ADAPTER, responses, ticker=ticker, start='2025-09-27',
                                           end='2026-11-20', user_agent=user_agent)
        if error is None:
            for row in rows:
                row['payload'].pop('snapshot_path', None)
                for candidate in row['payload'].get('conflicts', []):
                    candidate.pop('snapshot_path', None)
            output = {'attempts': attempts, 'rows': [
                {**{k: row[k] for k in ('natural_key', 'disclosed_at', 'source_url', 'source_hash')},
                 'payload': json.dumps(row['payload'], ensure_ascii=False, sort_keys=True, allow_nan=False)}
                for row in rows]}
        else:
            output = error
        return _case('adapters.fundamentals', name, given, output)

    def answered(body, status=200):
        return {TICKERS_URL: DIRECTORY, url: _answer(body, status)}

    tesla = {**facts, 'cik': 3000}
    good = _fact(2, '2026-09-30', '2026-11-05', **quarter)

    def shaped(name, entry=None, **change):
        """One good quarter of revenue beside a gross profit that is ``entry``, or the good fact with ``change``."""
        gross = entry if change == {} else {'units': {'USD': [{**good, **change}]}}
        return case(f'fundamentals.{name}', answered({**facts, 'facts': {'us-gaap': {
            'Revenues': {'units': {'USD': [good]}}, 'GrossProfit': gross}}}))

    structures = [
        # what Python only skips
        shaped('shape_form_number', form=5), shaped('shape_form_null', form=None),
        shaped('shape_start_zero_is_instant', start=0), shaped('shape_start_empty_list_is_instant', start=[]),
        shaped('shape_records_empty_object', {'units': {'USD': {}}}), shaped('shape_entry_without_units', {}),
        shaped('shape_odd_unit_is_not_read', {'units': {'usd': 3}}),
        # what fails the whole company
        shaped('invalid_form_list', form=['10-Q']), shaped('invalid_form_object', form={}),
        shaped('invalid_accession_null', accn=None), shaped('invalid_accession_number', accn=7),
        shaped('invalid_units_list', {'units': []}), shaped('invalid_units_null', {'units': None}),
        shaped('invalid_records_object', {'units': {'USD': {'a': 1}}}),
        shaped('invalid_records_null', {'units': {'USD': None}}),
        shaped('invalid_records_text', {'units': {'USD': 'ab'}}),
        shaped('invalid_record_is_a_number', {'units': {'USD': [3]}}),
        shaped('invalid_entry_list', []), shaped('invalid_entry_null', None),
    ]
    return [
        case('fundamentals.facts_and_conflicts', answered(facts)),
        case('fundamentals.tsla_without_annual', {TICKERS_URL: DIRECTORY, url.replace('0000002000', '0000003000'): _answer(
            {**tesla, 'facts': {'us-gaap': {'Revenues': {'units': {'USD': [
                _fact(1, '2025-12-31', '2026-02-01', form='10-K'), _fact(2, '2026-09-30', '2026-11-02')]}}}}})},
            ticker='TSLA'),
        case('fundamentals.no_user_agent', answered(facts), user_agent=False),
        case('fundamentals.unknown_ticker', answered(facts), ticker='NOPE'),
        case('fundamentals.empty_directory', {TICKERS_URL: _answer({})}),
        case('fundamentals.identity_mismatch', answered({**facts, 'cik': 1})),
        case('fundamentals.no_us_gaap', answered({'cik': 2000, 'entityName': 'x', 'facts': {}})),
        case('fundamentals.not_json', answered('<html>')),
        case('fundamentals.http_403', answered('no', 403)),
        *structures,
    ]


def sector_cases() -> list[dict]:
    def case(name, body, *, ticker='SNDK', status=200, user_agent=True):
        responses = {TICKERS_URL: DIRECTORY, _submissions(2000): _answer(body, status)}
        given = {'ticker': ticker, 'user_agent': user_agent, 'responses': responses}
        rows, error, attempts = _sec_fetch(sector.ADAPTER, responses, ticker=ticker, start='2025-09-27',
                                           end='2026-11-20', user_agent=user_agent)
        return _case('adapters.sector', name, given,
                     error if error is not None else {'attempts': attempts, 'row': rows[0]})

    return [
        case('sector.semiconductors', {'sic': '3672', 'sicDescription': ' Printed Circuit Boards '}),
        case('sector.number_is_padded', {'sic': 700, 'sicDescription': 'Agriculture'}),
        case('sector.zero_is_unknown', {'sic': '0000', 'sicDescription': ''}),
        case('sector.absent', {}),
        case('sector.unmapped_group', {'sic': '9999'}),
        case('sector.bad_sic', {'sic': 'abcd'}),
        case('sector.bad_description', {'sic': '3672', 'sicDescription': 5}),
        case('sector.unknown_ticker', {}, ticker='NOPE'),
        case('sector.http_500', 'x', status=500),
        case('sector.no_user_agent', {}, user_agent=False),
    ]


# ------------------------------------------------------------------ universe

# ------------------------------------------------------------------ sec_text

SESSION = '2026-11-20'
ARCHIVE = 'https://www.sec.gov/Archives/edgar/data/2000/'


def _document(number: int, name: str) -> str:
    return f'{ARCHIVE}000000200026{number:06d}/{name}'


def _listing(*filings: dict) -> dict:
    return _answer({'filings': {'files': [], 'recent': _recent(list(filings))}})


def _index_page(*rows: tuple[str, str]) -> str:
    cells = ''.join(f'<tr><td>{i}</td><td>x</td><td><a href="{href}">{href}</a></td><td>{kind}</td></tr>'
                    for i, (href, kind) in enumerate(rows, 1))
    return ('<html><body><table class="tableFile" summary="Document Format Files">'
            f'<tr><th>Seq</th><th>Description</th><th>Document</th><th>Type</th></tr>{cells}</table></body></html>')


def _text_outcome(root: Path, rows) -> list[dict]:
    short = lambda path: str(Path(path).relative_to(root))  # noqa: E731
    return [{**{k: row.get(k) for k in ('ticker', 'form', 'filing_date', 'accession_number', 'primary_document',
                                         'edgar_url', 'accepted_at', 'items')},
             'path': short(row['path']), 'attachments': [short(p) for p in row['attachments']],
             'document_urls': {short(p): url for p, url in row['document_urls'].items()},
             'downloaded': row['downloaded'], 'downloaded_documents': row['downloaded_documents']} for row in rows]


def _sec_text_case(name: str, *, responses: dict, ticker: str = 'SNDK', calls: int = 1, user_agent: bool = True,
                   files: dict | None = None, indexed: dict | None = None, prior: dict | None = None,
                   monitor: dict | None = None) -> dict:
    requested: list[str] = []

    class Session:
        def get(self, url, **kwargs):
            requested.append(url)
            found = responses.get(url, {'status': 404, 'body': 'not found'})
            if found.get('timeout'):
                raise requests.exceptions.ReadTimeout('read timed out')
            return SimpleNamespace(status_code=found['status'], content=found['body'].encode(), headers={})

    environment = {'SEC_USER_AGENT': USER_AGENT if user_agent else ''}
    with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, environment):
        base = Path(directory).resolve()
        root, state = base / 'filings', base / 'monitor'
        root.mkdir()
        for relative, content in (files or {}).items():
            (root / relative).parent.mkdir(parents=True, exist_ok=True)
            (root / relative).write_text(content)
        if monitor is not None:
            state.mkdir()
            records = {key: {'meta': {**meta, 'path': str(root / meta['path']),
                                      'attachments': [str(root / p) for p in meta['attachments']],
                                      'document_urls': {str(root / p): u for p, u in meta['document_urls'].items()}}}
                       for key, meta in monitor.items()}
            (state / 'state.json').write_text(json.dumps({'version': 1, 'files': records}))
        known = {accession: str(root / path) for accession, path in (indexed or {}).items()}
        sources = {accession: [{**item, 'path': str(root / item['path'])} for item in items]
                   for accession, items in (prior or {}).items()}

        @contextmanager
        def transaction():
            yield None

        outcomes = []
        with patch.object(repo, 'indexed_filing_paths', lambda conn, target: known), \
                patch.object(repo, 'filing_analysis_sources', lambda conn, target: sources):
            for _ in range(calls):
                source = edgar.EdgarSource(base / 'evidence', session=Session(), sleep=lambda s: None)
                deps = AdapterDeps(transaction=transaction, filing_source=source, sec_text_dir=root,
                                   sec_monitor_state_dir=state if monitor is not None else None)
                last = date.fromisoformat(SESSION)
                before = len(requested)
                try:
                    found = sec_text.ADAPTER.sources[0].fetch(ticker, session=last, start=last - timedelta(days=420),
                                                             end=last, deps=deps, now=NOW)
                except Exception as exc:  # noqa: BLE001 - the error is the expected answer
                    outcome = _sec_error(exc)
                else:
                    rows, attempts = ((found.value, len(found.attempts)) if isinstance(found, fetch_policy.Fetched)
                                      else (found, None))
                    outcome = {'attempts': attempts, 'rows': _text_outcome(root, rows)}
                outcomes.append({**outcome, 'requested': len(requested) - before})
        budget = root / '.budgets' / f'{ticker}-{SESSION}.json'
        saved = sorted(str(p.relative_to(root)) for p in root.rglob('*') if p.is_file() and '.budgets' not in p.parts)
        given = {'ticker': ticker, 'session': SESSION, 'now': NOW.isoformat(), 'user_agent': user_agent,
                 'calls': calls, 'responses': responses, 'files': files or {}, 'indexed': indexed or {},
                 'prior': prior or {}, 'monitor': monitor}
        return _case('adapters.sec_text', name, given, {
            'calls': outcomes, 'saved': saved, 'budget': budget.read_text() if budget.exists() else None})


def sec_text_cases() -> list[dict]:
    page = _answer('<html><body>Item 2.02 results</body></html>')
    release = _filing('8-K', '2026-11-19', 1, '2026-11-19T21:05:09.000Z', '2.02,9.01', document='release.htm')
    quarter = _filing('10-Q', '2026-11-05', 2, '2026-11-05T21:00:00.000Z')
    older = _filing('10-Q', '2026-08-06', 3, '2026-08-06T21:00:00.000Z')
    oldest = _filing('10-Q', '2026-05-07', 4)
    annual = _filing('10-K', '2026-02-20', 5)
    old_annual = _filing('10-K', '2025-10-01', 6)
    other = _filing('8-K', '2026-11-18', 7, '2026-11-18T21:00:00.000Z', '5.02')
    later = _filing('8-K', '2026-11-20', 8, '2026-11-21T02:00:00.000Z', '2.02')
    index = _document(1, '0000002000-26-000001-index.html')
    exhibit = _document(1, 'ex991.htm')
    base = {TICKERS_URL: DIRECTORY}
    full = {**base, _submissions(2000): _listing(later, release, other, quarter, older, oldest, annual, old_annual),
            index: _answer(_index_page(('/ix?doc=/Archives/edgar/data/2000/000000200026000001/release.htm', '8-K'),
                                       ('/ix?doc=/Archives/edgar/data/2000/000000200026000001/ex991.htm', 'EX-99.1'),
                                       ('ex991.htm', 'EX-99.1'))),
            _document(1, 'release.htm'): page, exhibit: _answer('<html><body>exhibit</body></html>'),
            _document(2, 'doc2.htm'): page}
    late = {**base, _submissions(2000): _listing(
                _filing('10-Q', '2026-11-19', 2, '2026-11-19T21:00:00.000Z'),
                _filing('10-Q', '2026-11-10', 3), _filing('10-K', '2026-11-09', 5),
                _filing('8-K', '2026-11-01', 1, '2026-11-01T21:00:00.000Z', '2.02', document='release.htm')),
            _document(2, 'doc2.htm'): page, _document(3, 'doc3.htm'): page, _document(5, 'doc5.htm'): page,
            index: _answer(_index_page(('ex991.htm', 'EX-99.1'))), _document(1, 'release.htm'): page, exhibit: page}
    release_only = {**base, _submissions(2000): _listing(release)}
    tsla = {**base, _submissions(3000): _listing(_filing('10-K', '2026-02-20', 5)),
            'https://www.sec.gov/Archives/edgar/data/3000/000000200026000005/doc5.htm': page}
    stored = 'SNDK/8-K/0000002000-26-000001-release.htm'
    saved_exhibit = 'SNDK/8-K/0000002000-26-000001-ex991.htm'
    accession = '0000002000-26-000001'
    return [
        _sec_text_case('sec_text.selects_downloads_and_reuses', responses=full, calls=2),
        _sec_text_case('sec_text.eight_k_over_budget', responses=late),
        _sec_text_case('sec_text.reuses_indexed_and_prior', responses={
            **release_only, index: _answer(_index_page(('ex991.htm', 'EX-99.1')))},
            files={stored: 'primary', saved_exhibit: 'exhibit'}, indexed={accession: stored},
            prior={accession: [{'path': stored, 'url': _document(1, 'release.htm'), 'sha256': 'x'},
                               {'path': saved_exhibit, 'url': exhibit, 'sha256': 'y'}]}),
        _sec_text_case('sec_text.monitor_attachments', responses={
            **release_only, index: _answer(_index_page()), _document(1, 'release.htm'): page,
            _document(1, 'slides.htm'): page},
            monitor={f'SNDK:{accession}': {'ticker': 'SNDK', 'accession_number': accession, 'form': '8-K',
                                           'path': stored,
                                           'attachments': ['SNDK/8-K/0000002000-26-000001-slides.htm'],
                                           'document_urls': {'SNDK/8-K/0000002000-26-000001-slides.htm':
                                                             _document(1, 'slides.htm')}}}),
        _sec_text_case('sec_text.indexed_path_of_another_company', responses=release_only,
                       indexed={accession: 'AMD/8-K/0000002000-26-000001-release.htm'}),
        _sec_text_case('sec_text.exhibit_outside_the_filing', responses={
            **release_only, index: _answer(_index_page(('/Archives/edgar/data/2000/000000200026000099/x.htm',
                                                        'EX-99.1')))}),
        _sec_text_case('sec_text.exhibit_without_link', responses={
            **release_only, index: _answer('<table summary="Document Format Files"><tr><td>1</td><td></td><td></td>'
                                           '<td> ex-99.1 </td></tr></table>')}),
        _sec_text_case('sec_text.index_without_table', responses={**release_only, index: _answer('<html>no</html>')}),
        _sec_text_case('sec_text.timeout_blocks_the_session', responses={
            **base, _submissions(2000): _listing(quarter), _document(2, 'doc2.htm'): {'timeout': True}}, calls=2),
        _sec_text_case('sec_text.document_404', responses={**base, _submissions(2000): _listing(quarter)}, calls=2),
        _sec_text_case('sec_text.tsla_annual_included', responses=tsla, ticker='TSLA'),
        _sec_text_case('sec_text.no_user_agent', responses=full, user_agent=False),
        _sec_text_case('sec_text.invalid_ticker', responses=full, ticker='bad ticker'),
    ]


# ------------------------------------------------------------------ filing analysis (what sec_text stores)

def _context(key, start='2025-01-01', end='2025-12-31', *, dimension=False):
    segment = ('<xbrli:segment><xbrldi:explicitMember dimension="us-gaap:SegmentsAxis">example:Segment'
               '</xbrldi:explicitMember></xbrli:segment>') if dimension else ''
    return (f'<xbrli:context id="{key}"><xbrli:entity>{segment}</xbrli:entity><xbrli:period><xbrli:startDate>{start}'
            f'</xbrli:startDate><xbrli:endDate>{end}</xbrli:endDate></xbrli:period></xbrli:context>')


def _tag(concept, text, *, ctx='current', unit='usd', scale='6', extra='', key='fact'):
    marker = f' id="{key}"' if key else ''
    return (f'<ix:nonFraction name="us-gaap:{concept}" contextRef="{ctx}" unitRef="{unit}" scale="{scale}"{marker} '
            f'{extra}>{text}</ix:nonFraction>')


def _inline(facts, *, contexts=None, end='December 31, 2025'):
    return f'''<?xml version="1.0" encoding="UTF-8"?><html><head><title>t</title><style>p{{}}</style></head><body><!-- SEC comment -->
    <ix:nonNumeric name="dei:DocumentPeriodEndDate">{end}</ix:nonNumeric>
    <xbrli:unit id="usd"><xbrli:measure>iso4217:USD</xbrli:measure></xbrli:unit>
    <xbrli:unit id="eps"><xbrli:divide><xbrli:unitNumerator><xbrli:measure>iso4217:USD</xbrli:measure></xbrli:unitNumerator><xbrli:unitDenominator><xbrli:measure>xbrli:shares</xbrli:measure></xbrli:unitDenominator></xbrli:divide></xbrli:unit>
    {contexts or _context('current')}{facts}</body></html>'''


EARNINGS_RELEASE = '''<html><body><table>
<tr><td colspan="7">Quarterly Financial Results (in millions, except per share amounts)</td></tr>
<tr><td rowspan="2">Metric</td><td colspan="3">GAAP(1)</td><td colspan="3">Non-GAAP(2)</td></tr>
<tr><td>FQ4-25</td><td>FQ3-25</td><td>FQ4-24</td><td>FQ4-25</td><td>FQ3-25</td><td>FQ4-24</td></tr>
<tr><td>Revenue</td><td>$1,234.5</td><td>$100</td><td>$90</td><td>$120</td><td>$100</td><td>$90</td></tr>
<tr><td>Gross margin</td><td>(48)</td><td>39</td><td>36</td><td>50</td><td>41</td><td>37</td></tr>
<tr><td>Percent of revenue</td><td>40.125%</td><td>39%</td><td>40%</td><td>41.7%</td><td>41%</td><td>41.1%</td></tr>
<tr><td>Operating income</td><td>—</td><td>1</td><td>1</td><td>1</td><td>1</td><td>1</td></tr>
<tr><td>Diluted earnings per share</td><td>2.10</td><td>1.80</td><td>1.50</td><td>2.30</td><td>2.00</td><td>1.60</td></tr></table>
<table><tr><td>FQ1-26</td><td>GAAP Outlook</td><td>Non-GAAP Outlook</td></tr>
<tr><td>Revenue</td><td>$130 million</td><td>$130&nbsp;million</td></tr></table></body></html>'''

PROSE = '''<html><body>
<div><p>Our products are governed by regulations and customer expectations. In 2025 we spent $50 million in capital expenditures.</p>
<p>We may be unable to obtain future incentives for capital expenditures of $20 million, which may adversely impact profitability.</p>
<p>We expect revenue of $150 million for the first quarter of 2026, supported by existing orders.</p></div>
<div style="display: none"><p>The Company expects revenue of $999 million from a hidden paragraph that nobody can see at all.</p></div>
<div>DRAM demand increased during the period and the company began volume production of new parts.</div>
<div>HBM shipments ramp as we anticipate higher deliveries in 2027 to several large data center customers.</div>
<ul><li>The NAND factory launch was announced and production began after the vehicles were delivered.
<li>Short NAND ramp.</ul>
<div>Forward-looking statements: actual results could differ materially and adversely from these expectations.</div>
<div id="risk">A supplier outage could delay shipments and cause a material loss of revenue for the company.</div>
<p>Competition may intensify and could have a material adverse effect on our operating results.<p>Export rules might
change in ways that delay shipments to customers and reduce the revenue we recognize.
<table><tr><td><table><tr><td>Business outlook</td></tr><tr><td>Revenue</td><td></td><td>$1 billion</td></tr></table></td></tr></table>
<script>var revenue = "we expect revenue of $1 billion in this script which is removed";</script></body></html>'''


def _analysis_case(name: str, text: str, *, form: str = '10-K', attachments: list[str] = ()) -> dict:
    meta = {'form': form, 'path': '/filings/main.htm', 'edgar_url': 'https://www.sec.gov/Archives/main.htm'}
    extra = [{'path': f'/filings/ex{i}.htm', 'url': f'https://www.sec.gov/Archives/ex{i}.htm', 'text': content}
             for i, content in enumerate(attachments, 1)]
    given = {'form': form, 'path': meta['path'], 'url': meta['edgar_url'], 'text': text, 'attachments': extra}
    try:
        output: dict = extraction.analyze_filing(meta, text, attachments=extra)
    except Exception as exc:  # noqa: BLE001 - the error is the expected answer
        output = {'error': str(exc)}
    return _case('sec.extraction.analyze_filing', name, given, output)


def filing_analysis_cases() -> list[dict]:
    quarter = (_context('current', '2025-10-01') + _context('ytd') + _context('prior', '2024-10-01', '2024-12-31')
               + _context('segment', '2025-10-01', dimension=True))
    return [
        _analysis_case('analysis.scaled_facts_and_margins', _inline(
            _tag('Revenues', '1,200', key='revenue') + _tag('GrossProfit', '480')
            + _tag('OperatingIncomeLoss', '60', extra='sign="-"', key='')
            + _tag('EarningsPerShareDiluted', '2.15', unit='eps', scale='0'))),
        _analysis_case('analysis.inexact_margins', _inline(
            _tag('Revenues', '7') + _tag('GrossProfit', '3') + _tag('OperatingIncomeLoss', '(2)'))),
        _analysis_case('analysis.quarter_skips_ytd_and_segments', _inline(
            _tag('Revenues', '250') + _tag('Revenues', '900', ctx='ytd') + _tag('Revenues', '200', ctx='prior')
            + _tag('Revenues', '77', ctx='segment'), contexts=quarter), form='10-Q'),
        _analysis_case('analysis.conflicting_values', _inline(_tag('Revenues', '1200') + _tag('Revenues', '1300'))),
        _analysis_case('analysis.nil_and_unknown_transform', _inline(
            _tag('Revenues', '900', extra='xsi:nil="true"') + _tag('GrossProfit', '900', extra='format="ixt:unknown"'))),
        _analysis_case('analysis.comma_transform_and_footnote', _inline(
            _tag('Revenues', '1.200,5<ix:exclude> (1)</ix:exclude> ', extra='format="ixt:num-comma-decimal"')
            + _tag('GrossProfit', '12', scale='-3'))),
        _analysis_case('analysis.self_closing_tag', _inline(
            '<ix:nonFraction name="us-gaap:GrossProfit" contextRef="current" unitRef="usd" xsi:nil="true"/>'
            + _tag('Revenues', '5'))),
        _analysis_case('analysis.no_cover_period', _inline(_tag('Revenues', '1200'), end='unrecognized')),
        _analysis_case('analysis.earnings_release_table', '<html>Item 2.02</html>', form='8-K',
                       attachments=[EARNINGS_RELEASE]),
        _analysis_case('analysis.excerpts', PROSE, form='8-K', attachments=[
            '<div>We anticipate gross margin of 45 percent and revenue growth next year, driven by new SerDes launches.</div>']),
        _analysis_case('analysis.unparsed_annual', '<html>Unsupported annual report layout.</html>'),
        _analysis_case('analysis.fragment', '<div>The Company announced a Neutron development update and now expects '
                                            'the inaugural launch to occur in 2027.</div>', form='8-K'),
        _analysis_case('analysis.empty_document', '   \n ', form='10-Q'),
    ]


# ------------------------------------------------------------------ fred

FRED_KEY = 'fixture-key'


def _fred_case(name: str, *, answers: list[dict], api_key: bool = True, series: str = 'T10Y2Y') -> dict:
    requested: list[dict] = []

    class Session:
        def __init__(self):
            self.left = list(answers)

        def get(self, url, params=None, headers=None, **kwargs):
            requested.append({'url': url, 'params': dict(params or {})})
            found = self.left.pop(0)
            text = found['body']
            return SimpleNamespace(status_code=found['status'], text=text, headers={},
                                   json=lambda: json.loads(text))

    session = Session()

    @contextmanager
    def policy_session(policy):
        yield session

    last = date.fromisoformat(SESSION)
    with patch.object(fetch_policy, 'policy_session', policy_session), patch.object(data_http, 'time', SimpleNamespace(sleep=lambda s: None)), \
            patch.dict(os.environ, {'FRED_API_KEY': FRED_KEY if api_key else ''}):
        deps = AdapterDeps(transaction=lambda: None, fred_api_key=FRED_KEY if api_key else None)
        try:
            found = fred.ADAPTER.sources[0].fetch(series, session=last, start=last, end=last, deps=deps, now=NOW)
        except Exception as exc:  # noqa: BLE001 - the error is the expected answer
            output = _sec_error(exc)
        else:
            rows, attempts = ((found.value, len(found.attempts)) if isinstance(found, fetch_policy.Fetched)
                              else (found, None))
            output = {'attempts': attempts, 'rows': [{'date': r['obs_date'].isoformat(), 'value': str(r['value'])}
                                                     for r in rows]}
    given = {'series': series, 'session': SESSION, 'api_key': api_key, 'answers': answers}
    return _case('adapters.fred', name, given, {**output, 'requests': requested})


def fred_cases() -> list[dict]:
    body = {'observations': [{'date': '2026-11-19', 'value': '0.52'}, {'date': '2026-11-17', 'value': '-0.1000'},
                             {'date': '2026-11-18', 'value': '.'}, {'date': '2026-11-16', 'value': 'n/a'},
                             {'date': '2026-11-13'}]}
    return [
        _fred_case('fred.observations', answers=[_answer(body)]),
        _fred_case('fred.empty', answers=[_answer({'observations': []})]),
        _fred_case('fred.retries_then_answers', answers=[_answer('busy', 503), _answer(body)]),
        _fred_case('fred.bad_key_is_redacted', answers=[_answer(f'api_key {FRED_KEY} is not valid', 400)]),
        _fred_case('fred.no_observations', answers=[_answer({'error': 'x'})]),
        _fred_case('fred.no_key', answers=[], api_key=False),
    ]


def universe_cases() -> list[dict]:
    tickers = [f'T{n:03d}' for n in range(95)]
    good = {'name': 'nasdaq100', 'as_of': '2026-10-22', 'source': 'wiki', 'note': 'x', 'tickers': tickers}
    files = {
        'universe.ok': good,
        'universe.dedup_and_upper': {**good, 'tickers': [' t000 ', *tickers, 'BRK.B']},
        'universe.too_few': {**good, 'tickers': tickers[:80]},
        'universe.too_many': {**good, 'tickers': [f'T{n:03d}' for n in range(106)]},
        'universe.empty_list': {**good, 'tickers': []},
        'universe.not_a_list': {**good, 'tickers': 'AAPL'},
        'universe.missing_as_of': {k: v for k, v in good.items() if k != 'as_of'},
        'universe.bad_ticker': {**good, 'tickers': ['600000.SH', *tickers]},
    }
    out = []
    with tempfile.TemporaryDirectory() as directory:
        for name, content in files.items():
            path = Path(directory) / f'{name}.json'
            path.write_text(json.dumps(content))
            try:
                answer: Any = universe.load(path)
            except universe.UniverseError as exc:
                answer = {'error': str(exc).replace(str(path), '<path>')}
                if name == 'universe.missing_as_of':
                    answer = {'error': 'universe file <path> is malformed'}
            out.append(_case('adapters.universe.load', name, {'file': content}, answer))
    return out


# ------------------------------------------------------------------ one SEC source over several targets and families

def _shared_source_case(name: str, *, responses: dict, steps: list[tuple[str, str]]) -> dict:
    """``steps`` are (family, ticker) fetches over one EdgarSource, as one collection call does them: what each step
    asks shows who keeps the ticker directory for whom."""
    requested: list[str] = []

    class Session:
        def get(self, url, **kwargs):
            requested.append(url)
            found = responses.get(url, {'status': 404, 'body': 'not found'})
            return SimpleNamespace(status_code=found['status'], content=found['body'].encode(), headers={})

    @contextmanager
    def transaction():
        yield None

    adapters = {'sec_filings': sec_listing, 'sec_text': sec_text}
    outcomes = []
    with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {'SEC_USER_AGENT': USER_AGENT}), \
            patch.object(repo, 'indexed_filing_paths', lambda conn, target: {}), \
            patch.object(repo, 'filing_analysis_sources', lambda conn, target: {}):
        base = Path(directory).resolve()
        source = edgar.EdgarSource(base / 'evidence', session=Session(), sleep=lambda s: None)
        deps = AdapterDeps(transaction=transaction, filing_source=source, sec_text_dir=base / 'filings')
        last = date.fromisoformat(SESSION)
        for family, ticker in steps:
            before = len(requested)
            try:
                found = adapters[family].ADAPTER.sources[0].fetch(
                    ticker, session=last, start=last - timedelta(days=420), end=last, deps=deps, now=NOW)
            except Exception as exc:  # noqa: BLE001 - the error is the expected answer
                outcome = _sec_error(exc)
            else:
                outcome = {'attempts': len(found.attempts) if isinstance(found, fetch_policy.Fetched) else None}
            outcomes.append({**outcome, 'requested': requested[before:]})
    given = {'ticker': steps[0][1], 'session': SESSION, 'now': NOW.isoformat(), 'user_agent': True,
             'responses': responses, 'steps': [{'family': f, 'ticker': t} for f, t in steps]}
    return _case('adapters.sec_text', name, given, {'steps': outcomes})


def sec_directory_cases() -> list[dict]:
    page = _answer('<html><body>quarter</body></html>')
    listings = {TICKERS_URL: DIRECTORY, _submissions(2000): _listing(_filing('10-Q', '2026-11-05', 2)),
                _submissions(3000): _listing(), _document(2, 'doc2.htm'): page}
    texts = [('sec_text', 'SNDK'), ('sec_text', 'TSLA')]
    down = {TICKERS_URL: _answer('down', 503)}
    return [
        _shared_source_case('sec_directory.texts_ask_for_themselves', responses=listings, steps=texts),
        _shared_source_case('sec_directory.texts_reuse_the_listing', responses=listings,
                            steps=[('sec_filings', 'SNDK'), *texts, ('sec_filings', 'TSLA')]),
        _shared_source_case('sec_directory.listing_after_texts', responses=listings,
                            steps=[*texts, ('sec_filings', 'SNDK'), ('sec_filings', 'TSLA')]),
        _shared_source_case('sec_directory.directory_down_for_texts', responses=down, steps=texts),
        _shared_source_case('sec_directory.directory_down_for_listing_then_texts', responses=down,
                            steps=[('sec_filings', 'SNDK'), *texts]),
    ]


FAMILIES = {'sec_directory': sec_directory_cases, 'sec_text': sec_text_cases, 'filing_analysis': filing_analysis_cases, 'fred': fred_cases,
            'bars': bars_cases, 'news': news_cases, 'earnings': earnings_cases, 'universe': universe_cases,
            'sec_filings': sec_filings_cases, 'fundamentals': fundamentals_cases, 'sector': sector_cases}


def cases() -> list[dict]:
    """Every family's cases; a family's files live in its own directory below ``adapters/``."""
    produced = []
    with common.deny_external_network():
        for family in sorted(FAMILIES):
            produced += [{**case, 'directory': f'adapters/{family}'} for case in FAMILIES[family]()]
    return produced
