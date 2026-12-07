"""What the Python collection writes, for the Go collection's tests: the same made-up upstream answers (or the same
rows) go into a disposable schema here and into one on the Go side, and the tables must read the same.

``collect.writes``        the nine families through ``collect_daily`` / ``collect_extra``, three passes (the second
                          changes values, the third repeats the second), every written table and data_fetch_runs.
``collect.filing_texts``  ``store_filing_texts`` over rows with fixed paths, three writes: the paths of a downloaded
                          original are part of its content hash, so the hashes can only be compared this way.

Run through ``export_scenario_cases``. No network."""

from __future__ import annotations

import copy
import dataclasses
import json
import tempfile
from datetime import date, datetime, timedelta
from decimal import Decimal as D
from pathlib import Path
from unittest.mock import patch
from zoneinfo import ZoneInfo

import requests

from investment_assistant.config import AssistantConfig
from investment_assistant.data import collect as data_collect
from investment_assistant.data import fetch_policy, repo
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.data.adapters.universe import Universe
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.data.sources import edgar, nasdaq
from investment_assistant.facts import collect as facts_collect
from scripts.contracts import export_adapter_cases as adapters

NY = ZoneInfo('America/New_York')
S1, S2 = date(2026, 12, 1), date(2026, 12, 4)
FINISHED = datetime(2026, 12, 5, tzinfo=ZoneInfo('UTC'))  # data_fetch_runs' wall clock, which is volatile
CIK = {'SNDK': 2000, 'TSLA': 3000, 'NVDA': 4000}
WATCH, MEMBERS, ETFS = ['SNDK', 'TSLA'], ['NVDA'], ['SMH']
EXTRA = ['SNDK', 'TSLA']


def _elapsed_free() -> str:
    """data_fetch_runs without its ids and wall times: elapsed_ms is the one volatile key inside detail."""
    targets = ("(SELECT COALESCE(jsonb_agg(x.target - 'elapsed_ms' ORDER BY x.n), '[]'::jsonb) "
               "FROM jsonb_array_elements(t.detail->'targets') WITH ORDINALITY AS x(target, n))")
    return ("SELECT ((to_jsonb(t) - '{id,created_at,started_at,finished_at}'::text[]) || CASE WHEN jsonb_exists(t.detail, 'targets') "
            f"THEN jsonb_build_object('detail', jsonb_set(t.detail, '{{targets}}', {targets})) "
            "ELSE '{}'::jsonb END)::text FROM data_fetch_runs t ORDER BY t.id")


def _rows(table: str, order: str, drop: str = '{id,created_at}') -> str:
    return f"SELECT (to_jsonb(t) - '{drop}'::text[])::text FROM {table} t ORDER BY {order}"


# Both sides run exactly these.
DUMPS = {
    'data_fetch_runs': _elapsed_free(),
    'price_bars': _rows('price_bars', 'ticker, price_date, revision'),
    'news_items': _rows('news_items', 'source, url'),
    'news_item_tickers': ("SELECT jsonb_build_object('url', n.url, 'source', n.source, 'ticker', k.ticker)::text "
                          'FROM news_item_tickers k JOIN news_items n ON n.id = k.news_item_id '
                          'ORDER BY n.source, n.url, k.ticker'),
    'earnings_dates': _rows('earnings_dates', 'ticker, fetched_at, id'),
    'macro_observations': _rows('macro_observations', 'series_id, obs_date, fetched_at, id'),
    'sector_classifications': _rows('sector_classifications', 'ticker, fetched_at, id'),
    'filings': _rows('filings', 'accession_number, primary_document'),
    # A filing text's hashes cover its local paths: collect.filing_texts compares those exactly.
    'us_research_observations': (
        "SELECT (to_jsonb(t) - 'id' - CASE WHEN t.dataset = 'filings' THEN '{content_hash,revision}'::text[] "
        "ELSE '{}'::text[] END)::text FROM us_research_observations t "
        'ORDER BY t.security_id, t.dataset, t.natural_key, t.id'),
}
TEXT_DUMPS = {
    'filings': DUMPS['filings'],
    'us_research_observations': ("SELECT (to_jsonb(t) - 'id')::text FROM us_research_observations t "
                                 'ORDER BY t.security_id, t.dataset, t.natural_key, t.id'),
}


def _dump(conn, queries: dict[str, str], replace: dict[str, str] | None = None) -> dict[str, list[str]]:
    out = {}
    for table, query in queries.items():
        rows = [row[0] for row in conn.execute(query).fetchall()]
        for found, placeholder in (replace or {}).items():
            rows = [row.replace(found, placeholder) for row in rows]
        out[table] = rows
    return out


# ------------------------------------------------------------------ the upstream world

def _bar(day: date, price: float, *, adj: float | None = None, split: float = 1) -> dict:
    return adapters._bar(day.isoformat(), price, adj=adj, split=split)


DAYS = [add_trading_days(S2, -i) for i in range(7, -1, -1)]
OLDER = [date(2025, 8, 4), date(2025, 8, 5)]


def _document(number: int, name: str) -> str:
    return adapters._document(number, name)


def _quarter_page() -> str:
    facts = adapters._tag('Revenues', '1,500', key='revenue') + adapters._tag('NetIncomeLoss', '300', key='income')
    return adapters._inline(facts)


def _company(cik: int, revenue: int, filed: str) -> dict:
    return adapters._answer({'cik': cik, 'entityName': 'Made Up', 'facts': {'us-gaap': {'Revenues': {'units': {'USD': [
        adapters._fact(revenue, '2026-09-30', filed, start='2026-07-01', number=2),
        adapters._fact(900, '2025-09-30', '2025-11-02', start='2025-07-01', number=9)]}}}}})


def _first_world() -> dict:
    bars = {ticker: [_bar(d, 100 + n + i, adj=99.123456 + n + i) for i, d in enumerate(DAYS)]
            for n, ticker in enumerate(['SPY', 'SMH', 'SNDK', 'TSLA', 'NVDA'])}
    older = {'SNDK': [_bar(d, 200 + i) for i, d in enumerate(OLDER)]}
    news = {
        'SNDK': [{'title': 'a', 'url': 'https://example.com/a', 'publisher': 'P',
                  'published': '2026-11-30T10:00:00+00:00'},
                 {'title': 'shared', 'url': 'https://example.com/s', 'publisher': None, 'published': None},
                 {'title': 'future', 'url': 'https://example.com/f', 'publisher': 'P',
                  'published': '2027-01-01T00:00:00+00:00'}],
        'TSLA': [{'title': 'shared', 'url': 'https://example.com/s', 'publisher': None, 'published': None}],
    }
    release = adapters._filing('8-K', '2026-11-19', 1, '2026-11-19T21:05:09.000Z', '2.02,9.01', document='release.htm')
    quarter = adapters._filing('10-Q', '2026-11-05', 2, '2026-11-05T21:00:00.000Z')
    annual = adapters._filing('10-K', '2026-02-20', 5)

    def listing(filings, sic, description):
        return adapters._answer({'sic': sic, 'sicDescription': description,
                                 'filings': {'files': [], 'recent': adapters._recent(filings)}})

    sec = {
        edgar.COMPANY_TICKERS_URL: adapters._answer(
            {str(i): {'cik_str': cik, 'ticker': t, 'title': t} for i, (t, cik) in enumerate(CIK.items())}),
        adapters._submissions(2000): listing([release, quarter, annual], '3672', ' Boards '),
        adapters._submissions(3000): listing([annual], 3711, 'Motor Vehicles'),
        adapters._submissions(4000): {'status': 404, 'body': 'no'},
        _document(1, '0000002000-26-000001-index.html'): adapters._answer(adapters._index_page(
            ('release.htm', '8-K'), ('ex991.htm', 'EX-99.1'))),
        _document(1, 'release.htm'): {'status': 200, 'body': '<html><body>Item 2.02 results</body></html>'},
        _document(1, 'ex991.htm'): {'status': 200, 'body': '<html><body>exhibit</body></html>'},
        _document(2, 'doc2.htm'): {'status': 200, 'body': _quarter_page()},
        _document(5, 'doc5.htm'): {'status': 200, 'body': '<html><body>annual</body></html>'},
        'https://www.sec.gov/Archives/edgar/data/3000/000000200026000005/doc5.htm':
            {'status': 200, 'body': '<html><body>tsla annual</body></html>'},
        'https://data.sec.gov/api/xbrl/companyfacts/CIK0000002000.json': _company(2000, 1500, '2026-11-05'),
    }
    fred = {series: adapters._answer({'observations': [
        {'date': '2026-11-27', 'value': '3.10'}, {'date': '2026-11-28', 'value': '.'},
        {'date': '2026-11-30', 'value': '-0.05'}]}) for series in ('BAMLH0A0HYM2', 'T10Y2Y')}
    # NVDA's calendar fails and Nasdaq answers; SMH has no answer from either
    return {'bars': bars, 'older': older, 'news': news, 'fred': fred, 'sec': sec,
            'calendar': {'SNDK': '2026-12-15', 'TSLA': None, 'NVDA': 'down', 'SMH': 'down', 'SPY': None},
            'nasdaq': {'NVDA': '2026-12-18', 'SMH': 'down'}}


def _second_world(first: dict) -> dict:
    world = copy.deepcopy(first)

    def scaled(bar, key, factor):
        bar[key] = adapters._text((D(bar[key]) * D(factor)).quantize(D('0.000001')))

    scaled(world['bars']['SPY'][1], 'adj_close', '1.0000005')   # inside Python's own 1e-6: no new revision
    scaled(world['bars']['SPY'][2], 'adj_close', '1.000003')    # outside: a revision
    world['bars']['SPY'][3]['volume'] = 1001
    world['bars']['SNDK'][-2]['split_factor'] = '2.000000'       # a split inside the window rebases what is stored
    for bar in world['bars']['SNDK'][:-2] + world['older']['SNDK']:
        for key in adapters.PRICES:
            scaled(bar, key, '0.5')
    world['news']['SNDK'][0]['title'] = 'a changed'
    world['news']['SNDK'].append({'title': 'new', 'url': 'https://example.com/n', 'publisher': 'Q',
                                  'published': '2026-12-02T10:00:00+00:00'})
    world['calendar'].update({'SNDK': '2026-12-16', 'TSLA': '2027-01-20'})
    world['fred']['T10Y2Y'] = adapters._answer({'observations': [
        {'date': '2026-11-30', 'value': '0.20'}, {'date': '2026-12-02', 'value': '0.10'}]})
    world['fred']['BAMLH0A0HYM2'] = {'status': 400, 'body': 'api_key fixture-key is not valid'}
    submissions = json.loads(world['sec'][adapters._submissions(3000)]['body'])
    submissions['sic'] = '7372'
    world['sec'][adapters._submissions(3000)] = adapters._answer(submissions)
    world['sec']['https://data.sec.gov/api/xbrl/companyfacts/CIK0000002000.json'] = _company(2000, 1600, '2026-12-02')
    return world


class _Answer:
    def __init__(self, status: int, body: str):
        self.status_code, self.content, self.text, self.headers = status, body.encode(), body, {}

    def json(self):
        return json.loads(self.text)


def _deps(world: dict, filings: Path, evidence: Path) -> AdapterDeps:
    from investment_assistant.core import tx as core_tx

    class SecSession:
        def get(self, url, **kwargs):
            found = world['sec'].get(url, {'status': 404, 'body': 'not found'})
            return _Answer(found['status'], found['body'])

    def bars(ticker, first, end_exclusive):
        stored = world['bars'].get(ticker, []) + world['older'].get(ticker, [])
        found = [b for b in stored if first.isoformat() <= b['date'] < end_exclusive.isoformat()]
        return adapters._frame({'bars': sorted(found, key=lambda b: b['date'])})

    def news(ticker):
        out = []
        for item in world['news'].get(ticker, []):
            row = {'title': item['title'], 'link': item['url'], 'relatedTickers': [ticker]}
            if item['publisher']:
                row['publisher'] = item['publisher']
            if item['published']:
                row['providerPublishTime'] = adapters._epoch(item['published'])
            out.append(row)
        return out

    def calendar(ticker):
        value = world['calendar'].get(ticker)
        if value == 'down':
            raise requests.exceptions.ConnectionError('calendar down')
        return {'Earnings Date': [date.fromisoformat(value)] if value else []}

    return AdapterDeps(
        transaction=core_tx._tx, bar_fetcher=bars, news_fetcher=news, earnings_fetcher=calendar,
        universe=Universe('made-up', date(2026, 11, 1), 'fixture', tuple(MEMBERS)), fred_api_key='fixture-key',
        sec_text_dir=filings, sleep=lambda s: None,
        filing_source=edgar.EdgarSource(evidence, session=SecSession(), sleep=lambda s: None))


def _writes_case(disposable_schema) -> dict:
    from conftest import _swap_connection
    import pytest

    first = _first_world()
    second = _second_world(first)
    passes = [(S1, first), (S2, second), (S2, second)]
    cfg = AssistantConfig()
    cfg = dataclasses.replace(cfg, v3=dataclasses.replace(cfg.v3, collect_workers=1, sec_workers=1,
                                                          sector_etfs=tuple(ETFS)))
    given, output = [], []
    with disposable_schema() as conn, pytest.MonkeyPatch.context() as patched, \
            tempfile.TemporaryDirectory() as directory:
        base = Path(directory).resolve()
        filings, evidence = base / 'filings', base / 'evidence'
        _swap_connection(conn, patched)
        (base / 'assistant.json').write_text('{}', encoding='utf-8')
        patched.setenv('INVESTMENT_ASSISTANT_CONFIG', str(base / 'assistant.json'))
        patched.delenv('INVESTMENT_ASSISTANT_DATABASE_URL', raising=False)
        patched.setenv('SEC_USER_AGENT', adapters.USER_AGENT)
        patched.setattr(data_collect, 'wall_clock', lambda: FINISHED)
        for ticker in WATCH:
            conn.execute('INSERT INTO watchlist_items (ticker) VALUES (%s)', (ticker,))
        conn.commit()
        facts = facts_collect.target_facts(conn, cfg)
        conn.commit()
        for number, (session, world) in enumerate(passes, 1):
            now = datetime.combine(session, datetime.min.time().replace(hour=18), tzinfo=NY).astimezone(ZoneInfo('UTC'))
            run_id = f'collect-{number}'

            class FredSession:
                def __enter__(self):
                    return self

                def __exit__(self, *args):
                    return False

                def get(self, url, params=None, headers=None, world=world, **kwargs):
                    found = world['fred'][params['series_id']]
                    return _Answer(found['status'], found['body'])

            def nasdaq_fetch(ticker, *, today, world=world):
                value = world['nasdaq'].get(ticker)
                if value == 'down':
                    raise fetch_policy.http_error(503, 'Nasdaq HTTP 503')
                return ({'status': 'known', 'earnings_date': date.fromisoformat(value)} if value
                        else {'status': 'unknown', 'earnings_date': None})

            common = {'session': session, 'now': now, 'run_id': run_id, 'trigger': 'manual_batch', 'cfg': cfg}
            with patch.object(fetch_policy, 'policy_session', lambda *a, **k: FredSession()), \
                    patch.object(nasdaq, 'fetch_earnings_date', nasdaq_fetch):
                facts_collect.collect_daily(deps=_deps(world, filings, evidence), **common)
                facts_collect.collect_extra(EXTRA, deps=_deps(world, filings, evidence), **common)
                facts_collect.collect_extra(EXTRA, families=('sec_text',), deps=_deps(world, filings, evidence),
                                            **common)
            given.append({'session': session, 'now': now, 'run_id': run_id, 'world': world})
            output.append(_dump(conn, DUMPS, {str(filings): '<filings>', str(evidence): '<evidence>'}))
            conn.commit()
    return {'input': {'passes': given, 'watch': WATCH, 'members': MEMBERS, 'extra': EXTRA,
                      'facts': {'pool': list(facts.pool), 'holdings': list(facts.holdings),
                                'sector_etfs': list(facts.sector_etfs)},
                      'dumps': DUMPS},
            'output': {'passes': output}}


# ------------------------------------------------------------------ filing texts

def _analysis(accession: str, note: str) -> dict:
    sources = [{'url': f'{adapters.ARCHIVE}{accession.replace("-", "")}/doc.htm', 'sha256': 'a' * 64,
                'path': f'/fixture/filings/SNDK/{accession}-doc.htm'}]
    return {'form': '8-K', 'note': note, 'sources': sources, 'facts': []}


def _text_row(number: int, accepted: str | None, note: str, *, downloaded: bool = True) -> dict:
    accession = f'0000002000-26-{number:06d}'
    return {'form': '8-K', 'filing_date': '2026-11-19', 'accession_number': accession, 'primary_document': 'doc.htm',
            'path': f'/fixture/filings/SNDK/{accession}-doc.htm',
            'edgar_url': f'{adapters.ARCHIVE}{accession.replace("-", "")}/doc.htm',
            'accepted_at': accepted, 'items': ['2.02'] if accepted else None, 'downloaded': downloaded,
            'analysis': _analysis(accession, note)}


def _texts_case(disposable_schema) -> dict:
    # edgar_acceptance's form: whole seconds, +00:00
    accepted = edgar.edgar_acceptance('2026-11-19T21:05:09.000Z')
    batch = [_text_row(1, accepted, 'first'), _text_row(2, None, 'first')]
    changed = [_text_row(1, accepted, 'revised', downloaded=False), _text_row(2, None, 'first', downloaded=False)]
    writes = [batch, batch, changed]
    given, output = [], []
    with disposable_schema() as conn, patch.object(repo, 'analyze_files', lambda row: row['analysis']):
        for number, rows in enumerate(writes):
            now = datetime(2026, 11, 20, 23, 30, tzinfo=ZoneInfo('UTC')) + timedelta(days=number)
            counts = repo.store_filing_texts(conn, [dict(row, filing_date=date.fromisoformat(row['filing_date']))
                                                    for row in rows], target='SNDK', now=now)
            conn.commit()
            given.append({'now': now, 'rows': rows})
            output.append({'inserted': counts['inserted'], 'existing': counts['existing'],
                           'downloaded_documents': counts['downloaded_documents'], 'tables': _dump(conn, TEXT_DUMPS)})
    return {'input': {'ticker': 'SNDK', 'writes': given, 'dumps': TEXT_DUMPS}, 'output': {'writes': output}}


def collect_scenarios(disposable_schema) -> dict[str, dict]:
    return {'collect.writes': _writes_case(disposable_schema), 'collect.filing_texts': _texts_case(disposable_schema)}
