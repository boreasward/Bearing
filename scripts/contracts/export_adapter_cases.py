"""Export what the collection adapters running today make of fixed upstream answers, for the Go adapters' tests.

    .venv/bin/python -m scripts.contracts.export_adapter_cases [--family <family>]

A case becomes ``contracts/golden/adapters/<family>/<case>.json``: ``{"source", "case", "input", "output"}``, written
like the golden files. The upstream answers and the stored rows are made up here; no database, no network.
"""
from __future__ import annotations

import argparse
import json
import os
import tempfile
from contextlib import contextmanager
from datetime import UTC, date, datetime
from decimal import Decimal
from pathlib import Path
from types import SimpleNamespace
from typing import Any
from unittest.mock import patch

import pandas as pd

from investment_assistant.data import fetch_policy, repo
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.data.adapters import bars, earnings, fundamentals, news, sec_listing, sector, universe
from investment_assistant.data.sources import edgar, nasdaq
from scripts.contracts import common
from scripts.contracts.export_golden import dumps, normalize

TARGET = common.CONTRACTS / 'golden' / 'adapters'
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


FAMILIES = {'bars': bars_cases, 'news': news_cases, 'earnings': earnings_cases, 'universe': universe_cases,
            'sec_filings': sec_filings_cases, 'fundamentals': fundamentals_cases, 'sector': sector_cases}


def export(target: Path = TARGET, only: list[str] | None = None) -> None:
    with common.deny_external_network():
        for family in only or sorted(FAMILIES):
            directory = target / family
            directory.mkdir(parents=True, exist_ok=True)
            written = set()
            for case in FAMILIES[family]():
                name = f"{case['case']}.json"
                if name in written:
                    raise SystemExit(f'{family}: duplicate case {name}')
                (directory / name).write_text(dumps(normalize(case)), encoding='utf-8')
                written.add(name)
            for stale in directory.glob('*.json'):
                if stale.name not in written:
                    stale.unlink()


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description='Export the adapter cases of the Go collection.')
    parser.add_argument('--family', action='append', choices=sorted(FAMILIES), help='only this family (repeatable)')
    args = parser.parse_args(argv)
    export(only=args.family)
    print(f'exported adapters: {", ".join(args.family or sorted(FAMILIES))}')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
