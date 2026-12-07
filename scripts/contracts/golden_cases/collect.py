"""marketdata/collect: data/tally.py. Each case is a list of bookings and the data_fetch_runs row they freeze into."""
from __future__ import annotations

from datetime import UTC, date, datetime

from investment_assistant.data.fetch_policy import Fetched, FetchError
from investment_assistant.data.tally import Tally

SESSION = date(2026, 12, 4)
STARTED = datetime(2026, 12, 5, 1, 0, tzinfo=UTC)
FINISHED = datetime(2026, 12, 5, 1, 2, 3, 450000, tzinfo=UTC)


def _attempts(*pairs):
    return [{'n': i + 1, 'kind': kind, 'status': status, 'elapsed_ms': 5} for i, (kind, status) in enumerate(pairs)]


def _book(tally, step):
    if step['op'] == 'skip':
        tally.skip(step['reason'])
        return
    extra = {key: step[key] for key in ('rows', 'latest', 'source_used', 'fallback') if key in step}
    if step['op'] == 'ok':
        outcome = Fetched(None, step['attempts'], step['elapsed_ms'])
    elif step['op'] == 'error':
        outcome = FetchError(step['message'], kind=step['kind'], status=step.get('status'),
                             attempts=step['attempts'], total_ms=step['elapsed_ms'])
    else:
        outcome = RuntimeError(step['message'])
    tally.record(step['target'], outcome, **extra)


def _case(name, family, targets, steps, *, detail=None, scope='daily', run_id='v3-20261205010000-0000abcd'):
    tally = Tally(family, 'v3', targets)
    tally.detail.update(detail or {})
    for step in steps:
        _book(tally, step)
    row = tally.row(trigger='scheduled', run_id=run_id, session=SESSION, started_at=STARTED, finished_at=FINISHED,
                    scope=scope)
    given = {'family': family, 'targets': targets, 'detail': detail or {}, 'steps': steps, 'scope': scope,
             'run_id': run_id}
    return {'source': 'investment_assistant.data.tally.Tally.row', 'case': name, 'input': given, 'output': row}


def cases():
    ok = {'op': 'ok', 'attempts': _attempts((None, 200)), 'elapsed_ms': 12, 'rows': 3, 'latest': '2026-12-04',
          'source_used': 'yfinance', 'fallback': {'tried': False, 'reason': None}}
    backup = {'op': 'ok', 'attempts': _attempts(('empty', None), (None, 200)), 'elapsed_ms': 40, 'rows': 0,
              'latest': None, 'source_used': 'nasdaq', 'fallback': {'tried': True, 'reason': 'no answer'}}
    failed = {'op': 'error', 'message': 'HTTP 503 (3 attempts)', 'kind': 'http_5xx', 'status': 503,
              'attempts': _attempts(('http_5xx', 503), ('http_5xx', 503), ('http_5xx', 503)), 'elapsed_ms': 10050,
              'rows': 0, 'source_used': None, 'fallback': {'tried': False, 'reason': None}}
    unconfigured = {'op': 'error', 'message': 'FRED_API_KEY 未配置', 'kind': 'other', 'attempts': [],
                    'elapsed_ms': 0, 'rows': 0}
    return [
        _case('tally.success', 'bars', ['SPY', 'AAPL'],
              [{**ok, 'target': 'SPY'}, {**ok, 'target': 'AAPL'}], detail={'scope': 'daily', 'trigger': 'scheduled'}),
        _case('tally.partial_with_backup', 'earnings', ['MSFT', 'AAPL', 'NVDA'],
              [{**failed, 'target': 'NVDA'}, {**backup, 'target': 'MSFT'}, {**ok, 'target': 'AAPL'}]),
        _case('tally.last_record_wins', 'news', ['AAPL'],
              [{**failed, 'target': 'AAPL'}, {**ok, 'target': 'AAPL', 'latest': '2026-12-04T21:00:00+00:00'}]),
        _case('tally.whole_call_failure', 'sec_filings', ['MSFT', 'AAPL'],
              [{**failed, 'target': '*', 'message': 'x' * 400}]),
        _case('tally.whole_call_without_targets', 'sector', [],
              [{'op': 'exception', 'target': '*', 'message': '目标解析失败'}]),
        _case('tally.skipped', 'fred', ['BAMLH0A0HYM2', 'T10Y2Y'],
              [{**unconfigured, 'target': 'BAMLH0A0HYM2'}, {**unconfigured, 'target': 'T10Y2Y'},
               {'op': 'skip', 'reason': 'FRED_API_KEY 未配置'}]),
        _case('tally.untried_targets_count_against_it', 'bars', ['SPY', 'AAPL', 'MSFT'], [{**ok, 'target': 'SPY'}]),
        _case('tally.nothing_to_do', 'fundamentals', [], [], run_id=None, scope='screen_new_members'),
    ]
