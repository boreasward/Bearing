"""Export database scenarios for the Go facts job and collection (``collect_scenarios``): seed a disposable schema with made-up data, save the seeded rows,
run the Python step and save what it returned. Go loads the same rows into its own schema, runs its step and must
return the same.

    INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/<db> \\
        .venv/bin/python -m scripts.contracts.export_scenario_cases

The files go to ``contracts/scenarios`` (not ``contracts/golden``: they hold a made-up ledger). Only a local
throwaway database on port 55433 is accepted; no network."""

from __future__ import annotations

import dataclasses
import inspect
import itertools
import json
import os
import sys
import tempfile
from collections.abc import Callable
from contextlib import contextmanager
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D
from pathlib import Path
from types import SimpleNamespace
from urllib.parse import urlsplit

from psycopg import sql

from investment_assistant.analysis.signals import SignalParams, signals_on
from investment_assistant.config import AssistantConfig, BacktestConfig, WorkbenchConfig
from investment_assistant.core.dbutil import _plan_json
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.data.identity import stock_id
from investment_assistant.facts import checkups as facts_checkups
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts import review as facts_review
from investment_assistant.facts import view as facts_view
from investment_assistant.facts.brief import render_brief
from scripts.contracts import common, export_http
from scripts.contracts.collect_scenarios import collect_scenarios
from scripts.contracts.export_golden import dumps, normalize

sys.path.insert(0, str(common.ROOT / 'tests'))  # the seeding helpers of the daily-flow tests
from bars_support import walk_bars  # noqa: E402
from checkup_support import (  # noqa: E402
    NOW,
    SEEN,
    SESSION,
    flat,
    plan_row,
    quiet_shape,
    signal_shape,
    store,
    watch,
)
from conftest import WORKBENCH_MIGRATIONS, _workbench_schema  # noqa: E402

TARGET = common.CONTRACTS / 'scenarios'
TABLES = (
    'watchlist_items', 'price_bars', 'earnings_dates', 'macro_observations', 'filings', 'sector_classifications',
    'us_research_observations', 'data_fetch_runs', 'v3_runs', 'v3_checkups', 'v3_signals', 'v3_plans',
    'v3_plan_events', 'v3_trades', 'v3_voids', 'v3_cash_flows', 'v3_equity', 'v3_holding_reviews', 'v3_briefs',
    'v3_backtest_bars', 'v3_backtest_runs', 'v3_backtest_trades',
)  # fmt: skip
CFG = AssistantConfig(workbench=WorkbenchConfig(total_cap=0.8))
KW = {'session': SESSION, 'cutoff_at': NOW, 'cfg': CFG}


@contextmanager
def disposable_schema(until: str = '999'):
    """A fresh schema migrated up to (not including) migration ``until``, dropped afterwards."""
    url = os.environ.get('INVESTMENT_ASSISTANT_TEST_DATABASE_URL', '')
    parts = urlsplit(url)
    if parts.hostname not in ('127.0.0.1', 'localhost') or parts.port != 55433:
        raise SystemExit('INVESTMENT_ASSISTANT_TEST_DATABASE_URL must be a throwaway database on 127.0.0.1:55433')
    previous = Path.cwd()
    os.chdir(common.ROOT)  # the migration files are read from here
    schema = _workbench_schema(('014_us_research.sql', *(m for m in WORKBENCH_MIGRATIONS if m < until)))
    try:
        conn = next(schema)
        conn.execute("SET TIME ZONE 'UTC'")
        yield conn
    finally:
        schema.close()
        os.chdir(previous)


def _columns(conn, table: str) -> dict[str, str]:
    rows = conn.execute(
        'SELECT column_name, data_type FROM information_schema.columns '
        'WHERE table_schema = current_schema() AND table_name = %s', (table,),
    ).fetchall()
    return dict(rows)


def dump_table(conn, table: str, *, order: str | None = None) -> list[str]:
    """Every row as the JSON text the database writes (numerics keep their scale). What the database filled in by
    itself — row times and random ids — is replaced so that two exports are equal."""
    columns = _columns(conn, table)
    by = order or ('id' if columns.get('id') in ('bigint', 'integer') else 'ctid')
    fixed = [f"'{name}', '{SEEN.isoformat()}'" for name in ('created_at', 'updated_at') if name in columns]
    if table == 'v3_backtest_runs':  # the database clock fills these in; a running row keeps its empty end
        fixed += [f"'{name}', CASE WHEN t.{name} IS NOT NULL THEN '{SEEN.isoformat()}' END"
                  for name in ('started_at', 'finished_at')]
    if columns.get('id') == 'uuid':
        fixed.append(f"'id', md5('{table}' || row_number() OVER (ORDER BY {by}))::uuid")
    override = f' || jsonb_build_object({", ".join(fixed)})' if fixed else ''
    query = f'SELECT (to_jsonb(t){override})::text FROM {table} t ORDER BY {by}'  # trusted names from TABLES
    return [row[0] for row in conn.execute(query).fetchall()]


def _exists(conn, table: str) -> bool:
    return conn.execute('SELECT to_regclass(%s) IS NOT NULL', (table,)).fetchone()[0]


def seeded(conn) -> dict[str, list[str]]:
    return {table: rows for table in TABLES if _exists(conn, table) and (rows := dump_table(conn, table))}


# --------------------------------------------------------------------------------------------------------- seeding


def window(seed: int, kind: str) -> list[dict]:
    """The latest 320 sessions of a random walk that end on a day with a ``kind`` signal."""
    bars = walk_bars(seed)
    for end in range(len(bars), 319, -1):
        part = bars[end - 320:end]
        if any(s['kind'] == kind for s in signals_on(part, params=SignalParams())):
            return part
    raise ValueError(f'walk {seed} has no {kind} window')


def financials(conn, ticker: str, *, incomes: list[int], revenues: list[int], shares: int = 1000) -> None:
    """Quarterly facts ending 2026-09-30, oldest first."""
    ends = [date(2024, 12, 31), date(2025, 3, 31), date(2025, 6, 30), date(2025, 9, 30), date(2025, 12, 31),
            date(2026, 3, 31), date(2026, 6, 30), date(2026, 9, 30)][-len(incomes):]
    rows = []
    for end, income, revenue in zip(ends, incomes, revenues):
        start = date(end.year, end.month - 2, 1)
        filed = end + timedelta(days=30)
        for metric, value, unit in (('revenue', revenue, 'USD'), ('net_income', income, 'USD'),
                                    ('weighted_shares', shares, 'shares')):
            payload = {'metric': metric, 'value': value, 'unit': unit, 'basis': 'GAAP', 'start': start.isoformat(),
                       'end': end.isoformat(), 'accession': f'a-{end}', 'filed': filed.isoformat(), 'concept': metric}
            rows.append({'natural_key': f'{metric}:{start}:{end}', 'payload': payload,
                         'disclosed_at': filed.isoformat()})
    data_repo.store_observation_rows(conn, stock_id(ticker), 'financials', rows, now=SEEN)


def earnings(conn, ticker: str, day: date, *, now: datetime = SEEN) -> None:
    data_repo.store_earnings(conn, ticker, {'status': 'known', 'earnings_date': day}, now=now)


def sector(conn, ticker: str, group: str | None) -> None:
    conn.execute(
        'INSERT INTO sector_classifications (ticker, sic, sic_description, "group", source, fetched_at) '
        "VALUES (%s, '3674', 'Semiconductors', %s, 'sec', %s)", (ticker, group, SEEN),
    )


def signal(ticker: str, back: int, kind: str = 'pullback_end', close: str = '100', stop: str | None = '98') -> dict:
    return {'ticker': ticker, 'session': add_trading_days(SESSION, -back), 'kind': kind, 'close': D(close),
            'stop': D(stop) if stop else None}


def seed_checkups(conn) -> None:
    from investment_assistant.facts import checkup_repo

    shapes = {
        'AAAA': signal_shape(), 'HASP': signal_shape(), 'ERNG': signal_shape(), 'OPEN': signal_shape(),
        'NEWW': flat(30), 'LOSS': quiet_shape(), 'PULL': window(6, 'pullback_end'),
        'BRKO': window(14, 'range_breakout'), 'OVSD': window(20, 'oversold_base'), 'WALK': walk_bars(3)[-320:],
        'BREK': window(5, 'trend_break'), 'WEAK': window(9, 'weakening'),
    }
    for ticker, shape in shapes.items():
        store(conn, ticker, shape)
    for ticker in ('AAAA', 'HASP', 'ERNG', 'OPEN', 'NEWW', 'LOSS', 'PULL', 'BRKO', 'OVSD', 'WALK', 'BBBB', 'BREK'):
        watch(conn, ticker, industry='芯片' if ticker == 'AAAA' else None)
    watch(conn, 'OLDD', status='archived')
    store(conn, 'BBBB', quiet_shape(), end=add_trading_days(SESSION, -1))  # no bar today
    watch(conn, 'SPLT')
    store(conn, 'SPLT', signal_shape(), scale=2.0, now=SEEN - timedelta(days=3))  # the pre-split basis
    store(conn, 'SPLT', signal_shape(), split_from=60, split_factor=2.0)
    store(conn, 'SPY', walk_bars(11)[-300:])
    plan_repo.insert_plan(conn, plan_row('HASP'))
    for ticker in ('BREK', 'WEAK'):  # holdings: their holding signals are recorded
        plan_repo.insert_plan(conn, plan_row(ticker, status='open', start_session=add_trading_days(SESSION, -3)))
    earnings(conn, 'ERNG', add_trading_days(SESSION, 3))
    earnings(conn, 'AAAA', add_trading_days(SESSION, -4), now=SEEN - timedelta(days=30))
    earnings(conn, 'AAAA', add_trading_days(SESSION, 7))
    earnings(conn, 'OPEN', SESSION)
    financials(conn, 'AAAA', incomes=[900, 1000, 1100, 1200, 1300, 1500, 1700, 2100],
               revenues=[5000, 5200, 5400, 5600, 6000, 6500, 7000, 7800])
    financials(conn, 'LOSS', incomes=[-100, -120, -90, -80], revenues=[500, 600, 700, 800])
    sector(conn, 'AAAA', 'semis')
    sector(conn, 'HASP', None)
    checkup_repo.insert_signals(conn, [
        signal('AAAA', 5), signal('AAAA', 10, 'range_breakout'), signal('AAAA', 20, 'oversold_base'),
        signal('SPLT', 5, close='250'), signal('WALK', 25), signal('GONE', 5),
    ])
    first = add_trading_days(SESSION, -6)  # the fifth session after it has no bar
    rows = [r for i, r in enumerate(store(conn, 'TMPX', flat(7))) if i != 5]
    data_repo.store_bars(conn, 'HOLE', rows, now=SEEN)
    conn.execute("DELETE FROM price_bars WHERE ticker = 'TMPX'")
    checkup_repo.insert_signals(conn, [{'ticker': 'HOLE', 'session': first, 'kind': 'range_breakout',
                                        'close': D('100'), 'stop': D('98')}])


# --------------------------------------------------------------------------------------------------------- scenarios


def run_checkups(conn, args: dict) -> dict:
    industry = args['industry']
    targets = facts_checkups.targets(conn)
    rows = facts_checkups.build(conn, industry=industry, **KW)
    saved = facts_checkups.record_signals(conn, rows=rows, **KW)
    filled = facts_checkups.fill_returns(conn, **KW)
    again = facts_checkups.build(conn, industry=industry, **KW)
    return {
        'targets': targets,
        'rows': rows,
        'saved': [{k: v for k, v in row.items() if k != 'created_at'} for row in saved],
        'filled': filled,
        'again': again,
        'signals': [{k: v for k, v in row.items() if k != 'created_at'} for row in _signals(conn)],
    }


def _signals(conn) -> list[dict]:
    names = ('id', 'ticker', 'session', 'kind', 'close', 'stop', 'outcome', 'outcome_reason', 'plan_id', 'ret5',
             'ret10', 'ret20')
    query = f'SELECT {", ".join(names)} FROM v3_signals ORDER BY id'
    return [dict(zip(names, row)) for row in conn.execute(query).fetchall()]


def _after(conn, table: str, *drop: str) -> list[str]:
    minus = ''.join(f" - '{name}'" for name in drop)
    return [row[0] for row in conn.execute(f'SELECT (to_jsonb(t){minus})::text FROM {table} t ORDER BY id').fetchall()]


def review_scenarios() -> dict[str, dict]:
    """Every database test of the plan review, replayed: each call of ``review_plans`` the test makes is recorded
    with the rows it started from, what it returned and the plans and events it left. The tests' own assertions run
    too, so a recorded answer is one the tests accept."""
    import test_v3_review

    cases = {}
    tests = {name: fn for name, fn in inspect.getmembers(test_v3_review, inspect.isfunction)
             if name.startswith('test_') and list(inspect.signature(fn).parameters) == ['v3_tx']}

    def test_unchecked_keeps_one_entry_per_reason(conn):
        """One holding listed twice: its tranche could not be sized on the target day, and today has no bar."""
        world = test_v3_review
        data_repo.store_bars(conn, 'AAA', world.T1_DAY_BARS, now=world.NOW)
        plan_repo.insert_plan(conn, world.plan_row('AAA', status='open', start_session=world.D0,
                                                   reviewed_through=world.D0))
        world.trade(conn, 'a-early-sell', 'sell', 5, datetime(2026, 10, 29, 15, tzinfo=UTC))
        world.buy(conn, 'AAA', 'a-buy', quantity=30)
        conn.commit()
        assert world.review(conn)['unchecked'] == ['AAA', 'AAA']

    tests[test_unchecked_keeps_one_entry_per_reason.__name__] = test_unchecked_keeps_one_entry_per_reason
    real = facts_review.review_plans
    for name, test in sorted(tests.items()):
        calls: list[tuple[dict, dict]] = []

        def recorded(conn, **kw):
            before = {'session': kw['session'], 'cutoff': kw['cutoff_at'], 'tables': seeded(conn)}
            result = real(conn, **kw)
            changes = [{k: v for k, v in row.items() if k != 'created_at'} for row in result['changes']]
            calls.append((before, {
                'result': {**result, 'changes': changes},
                'plans': _after(conn, 'v3_plans', 'created_at', 'updated_at'),
                'events': _after(conn, 'v3_plan_events', 'created_at'),
            }))
            return result

        with disposable_schema() as conn:
            facts_review.review_plans = recorded
            try:
                test(conn)
            finally:
                facts_review.review_plans = real
        if calls:
            cases[f'review.{name.removeprefix("test_")}'] = {
                'input': {'calls': [before for before, _ in calls]},
                'output': {'calls': [after for _, after in calls]},
            }
    return cases


def _config_file(cfg: AssistantConfig) -> dict:
    """The parts of the config the view reads, in the shape of the config file."""
    v3 = {key: getattr(cfg.v3, key)
          for key in ('signals', 'signal_min_sample', 'signal_horizons', 'valid_sessions', 'min_group')}
    return {'workbench': dataclasses.asdict(cfg.workbench), 'v3': v3, 'backtest': dataclasses.asdict(cfg.backtest)}


def _view_call(conn, **kw) -> tuple[dict, dict]:
    """One ``brief_view`` call: what it started from, and the brief and the holdings it gave."""
    before = {'session': kw['session'], 'cutoff': kw['cutoff_at'], 'config': _config_file(kw['cfg']),
              'run': {k: v for k, v in kw['run'].items() if k in ('market', 'coverage', 'checkups')},
              'tables': seeded(conn)}
    view = facts_view.brief_view(conn, **kw)
    actions = facts_view.actions_by_ticker(conn, session=kw['session'], cutoff_at=kw['cutoff_at'], cfg=kw['cfg'])
    return before, {
        'draft': render_brief(view, final=False),
        'final': render_brief(view, final=True),
        'holdings': json.loads(_plan_json(view['holdings'])),
        'actions': json.loads(_plan_json(actions)),
    }


def view_scenarios() -> dict[str, dict]:
    """Every database test that builds the brief view, replayed, and one day that has everything at once."""
    import test_backtest_view
    import test_v3_brief
    import test_v3_view

    cases = {}
    real = facts_view.brief_view
    for module, prefix in ((test_v3_view, 'view'), (test_v3_brief, 'view.brief'), (test_backtest_view, 'view.backtest')):
        tests = {name: fn for name, fn in inspect.getmembers(module, inspect.isfunction)
                 if name.startswith('test_') and list(inspect.signature(fn).parameters) == ['v3_tx']}
        for name, test in sorted(tests.items()):
            calls: list[tuple[dict, dict]] = []

            def recorded(conn, **kw):
                calls.append(_view_call(conn, **kw))
                return real(conn, **kw)

            with disposable_schema() as conn:
                module.brief_view = recorded
                try:
                    test(conn)
                finally:
                    module.brief_view = real
            if calls:
                cases[f'{prefix}.{name.removeprefix("test_")}'] = {
                    'input': {'calls': [before for before, _ in calls]},
                    'output': {'calls': [after for _, after in calls]},
                }
    with disposable_schema() as conn:
        run = seed_full_day(conn)
        conn.commit()
        before, after = _view_call(conn, run=run, **KW)
    cases['view.full_day'] = {'input': {'calls': [before]}, 'output': {'calls': [after]}}
    return cases


def _plain(value):
    """A returned value as JSON holds it: dates and times in ISO form, Decimals as text."""
    if isinstance(value, dict):
        return {key: _plain(item) for key, item in value.items()}
    if isinstance(value, (list, tuple)):
        return [_plain(item) for item in value]
    if isinstance(value, (date, datetime)):
        return value.isoformat()
    return str(value) if isinstance(value, D) else value


def _job_call(conn, real: Callable, **kw) -> tuple[dict, dict, dict]:
    """One facts run without collection: the rows it started from, what it returned and what it left behind."""
    ledger = ([row[0] for row in conn.execute('SELECT filename FROM schema_migrations').fetchall()]
              if _exists(conn, 'schema_migrations') else None)
    before = {
        'now': kw['now'], 'trigger': kw.get('trigger', 'manual_batch'), 'config': _config_file(kw['cfg']),
        'migrated': ledger is not None and '040_v3_5_watch_checkup.sql' in ledger,
        'ledger': ledger is not None, 'checkup_tables': _exists(conn, 'v3_checkups'), 'tables': seeded(conn),
    }
    conn.commit()  # the job's first statement is SET TRANSACTION READ ONLY
    result = real(**kw)
    returned = {k: v for k, v in result.items() if k not in ('run_id', 'draft_path')}
    returned['review'] = _plain({**result['review'], 'changes': [
        {k: v for k, v in row.items() if k != 'created_at'} for row in result['review']['changes']]})
    where = "WHERE run_id = %s"
    run = conn.execute('SELECT (to_jsonb(t) - \'{id,run_id,started_at,finished_at,created_at}\'::text[])::text '
                       f'FROM v3_runs t {where}', (result['run_id'],)).fetchone()[0]
    after = {'result': returned, 'run': run, 'draft': Path(result['draft_path']).read_text(encoding='utf-8')}
    if before['checkup_tables']:
        after['checkups'] = [row[0] for row in conn.execute(
            "SELECT (to_jsonb(t) - '{id,run_id,created_at}'::text[])::text FROM v3_checkups t "
            f'{where} ORDER BY ticker', (result['run_id'],)).fetchall()]
        after['signals'] = _after(conn, 'v3_signals', 'created_at', 'updated_at')
        after['plans'] = _after(conn, 'v3_plans', 'created_at', 'updated_at')
        after['events'] = _after(conn, 'v3_plan_events', 'created_at')
    conn.commit()
    return before, after, result


def _hold(conn, ticker: str, request_id: str) -> None:
    facts_repo.insert_trade(conn, {'request_id': request_id, 'ticker': ticker, 'side': 'buy', 'quantity': 10,
                                   'price': D(120), 'executed_at': datetime(2026, 11, 2, 15, tzinfo=NOW.tzinfo)})


def job_scenarios() -> dict[str, dict]:
    """The facts job without collection: the three ways it writes an error brief, and a run over the day that has
    everything."""
    import pytest
    import test_v3_job
    from checkup_support import store

    from investment_assistant.data import collect as data_collect
    from investment_assistant.facts import collect as facts_collect
    from investment_assistant.facts.job import run_facts

    cases: dict[str, dict] = {}

    def scenario(name: str, steps: list[Callable], *, until: str = '999', collect: bool = False,
                 trigger: str = 'manual_batch') -> None:
        with disposable_schema(until) as conn, pytest.MonkeyPatch.context() as patch, \
                tempfile.TemporaryDirectory() as briefs:
            _isolate_job(patch, conn, briefs)
            patch.setattr(facts_collect, 'collect_daily', lambda **kw: (_ for _ in ()).throw(AssertionError('collected')))
            ids = itertools.count(1)  # run ids and times would otherwise differ between two exports
            patch.setattr(facts_collect, 'new_run_id', lambda now: f'v3-{now:%Y%m%d%H%M%S}-{next(ids):08d}')
            patch.setattr(data_collect, 'wall_clock', lambda: SEEN)
            cfg = dataclasses.replace(CFG, v3=dataclasses.replace(CFG.v3, briefs_dir=briefs))
            calls = []
            for step in steps:
                step(conn)
                conn.commit()
                calls.append(_job_call(conn, run_facts, now=NOW, trigger=trigger, collect=collect, cfg=cfg)[:2])
        cases[f'job.{name}'] = {'input': {'calls': [{**b, 'collect': collect} for b, _ in calls]},
                                'output': {'calls': [a for _, a in calls]}}

    scenario('no_migration_040', [lambda conn: _hold(conn, 'HELD', 'held-1')], until='040', collect=True,
             trigger='scheduled')
    scenario('no_migration_ledger', [lambda conn: conn.execute('DROP TABLE schema_migrations')])

    def spy_only(conn) -> None:
        _hold(conn, 'HELD', 'held-1')
        test_v3_job.seed_bars(conn, ('SPY',))
        store(conn, 'QQQ', flat(10))

    scenario('benchmark_missing', [lambda conn: None, spy_only])

    def everything(conn) -> None:
        seed_full_day(conn)
        test_v3_job.seed_bars(conn, ('QQQ', 'SMH', 'XLK', *test_v3_job.STOCKS[:3]))
        for ticker in test_v3_job.STOCKS[:3]:
            conn.execute('INSERT INTO sector_classifications (ticker, "group", source, fetched_at) '
                         "VALUES (%s, '半导体', 't', %s)", (ticker, test_v3_job.SEEN_AT))
        for series, value in (('T10Y2Y', '0.42'), ('BAMLH0A0HYM2', '3.15')):
            for back, delta in ((25, D('0.30')), (1, D(0))):
                conn.execute('INSERT INTO macro_observations (series_id, obs_date, value, fetched_at) '
                             'VALUES (%s, %s, %s, %s)',
                             (series, add_trading_days(SESSION, -back), D(value) + delta, test_v3_job.SEEN_AT))
        # a holding whose low goes through its stop today, so the review has something to change
        rows = store(conn, 'HELD', quiet_shape(), now=test_v3_job.SEEN_AT)
        data_repo.store_bars(conn, 'HELD', [{**rows[-1], 'low': 99.0, 'adj_close': rows[-1]['close']}],
                             now=test_v3_job.SEEN_AT + timedelta(minutes=1))
        plan_repo.insert_plan(conn, plan_row('HELD', status='open', stop=D(100), target1=D(300), target2=D(310),
                                             target3=D(320), start_session=add_trading_days(SESSION, -3),
                                             reviewed_through=add_trading_days(SESSION, -1)))
        _hold(conn, 'HELD', 'held-1')

    scenario('full_day', [everything], trigger='scheduled')
    return cases


def backtest_scenarios() -> dict[str, dict]:
    """The stock pool and one backtest run over seeded bars, and the three ways a run fails."""
    import pytest
    from backtest_support import NOW as AFTER_CLOSE
    from backtest_support import bars_of, put_bars, put_sector

    from investment_assistant.facts import backtest, backtest_data, backtest_repo

    pool_file = {'as_of': '2026-11-20', 'tickers': ['TAA', 'TBB', 'TCC', 'TDD', 'SPY', 'QQQ'],
                 'share_classes': [['TBB', 'TBBX'], ['TCC', 'TCCX']]}
    market = ['TAA', 'TBB', 'TCC', 'TDD']
    cfg = AssistantConfig(backtest=BacktestConfig(min_sample=3, max_fetch_failure=0.3),
                          v3=dataclasses.replace(AssistantConfig().v3, min_group=2))

    def call(conn, seed: Callable) -> tuple[dict, dict]:
        seed(conn)
        conn.commit()
        before = {'now': AFTER_CLOSE, 'config': _config_file(cfg), 'pool_file': pool_file, 'market': market,
                  'tables': seeded(conn)}
        info = backtest_data.pool(conn, cfg)
        conn.commit()
        lines: list[str] = []
        after = {'pool': info, 'fetch_targets': backtest_data.fetch_targets(info),
                 'sector_targets': backtest_data.sector_targets(info), 'result': None, 'error': None}
        try:
            after['result'] = backtest.run(cfg=cfg, now=AFTER_CLOSE, progress=lines.append)
        except backtest.BacktestFailed as exc:
            after['error'] = str(exc)
        after['progress'] = lines
        after['runs'] = _after(conn, 'v3_backtest_runs', 'started_at', 'finished_at')
        after['trade_rows'] = _after(conn, 'v3_backtest_trades')
        conn.commit()
        return before, after

    def everything(conn) -> None:
        from checkup_support import watch

        for ticker, seed in (('TAA', 6), ('TBB', 14), ('TCC', 20), ('SPY', 99)):
            put_bars(conn, ticker, bars_of(seed))
        put_bars(conn, 'TDD', bars_of(1)[:-3])  # behind the others
        for ticker, group in (('TAA', '电子'), ('TBB', '电子'), ('TCC', '软件'), ('TDD', None)):
            put_sector(conn, ticker, group)
        watch(conn, 'TCCX')  # the watched class of TCC replaces the one the file lists; it has no bars
        _hold(conn, 'TAA', 'held-1')

    def one_stock(conn) -> None:
        put_bars(conn, 'TAA', bars_of(6))
        put_bars(conn, 'SPY', bars_of(99))

    def no_benchmark(conn) -> None:
        for ticker, seed in (('TAA', 6), ('TBB', 14), ('TCC', 20), ('TDD', 1)):
            put_bars(conn, ticker, bars_of(seed, 330))

    cases: dict[str, dict] = {}
    for name, seed in (('run', everything), ('too_many_missing', one_stock), ('no_benchmark', no_benchmark)):
        with disposable_schema() as conn, pytest.MonkeyPatch.context() as patch, \
                tempfile.TemporaryDirectory() as directory:
            _isolate_job(patch, conn, directory)
            path = Path(directory) / 'backtest.json'
            path.write_text(json.dumps(pool_file), encoding='utf-8')
            patch.setattr(backtest_data, 'POOL_FILE', path)
            patch.setattr(backtest_data, 'load_universe', lambda: SimpleNamespace(tickers=tuple(market)))
            before, after = call(conn, seed)
        cases[f'backtest.{name}'] = {'input': {'calls': [before]}, 'output': {'calls': [after]}}
    return cases


def _isolate_job(patch, conn, briefs: str) -> None:
    """Point the job at this schema and keep it away from the caller's environment."""
    from conftest import _swap_connection

    _swap_connection(conn, patch)
    for name in ('FRED_API_KEY', 'INVESTMENT_ASSISTANT_RUNTIME_BASE', 'INVESTMENT_ASSISTANT_DATABASE_URL'):
        patch.delenv(name, raising=False)
    config = Path(briefs) / 'assistant.json'
    config.write_text(json.dumps({'v3': {'briefs_dir': briefs}}), encoding='utf-8')
    patch.setenv('INVESTMENT_ASSISTANT_CONFIG', str(config))


def seed_full_day(conn) -> dict:
    """The check-up day after the job and the agent have been over it: signals confirmed or left unprocessed, holding
    reviews, the saved brief with its model, an account with a recorded equity, scored signals and a previous day to
    compare trends with. (A ledger that sells more than it holds makes Python's account view raise, so it has none.)"""
    from checkup_support import buy, opening

    from investment_assistant.facts import checkup_repo

    seed_checkups(conn)
    opening(conn, 50000)
    buy(conn, 'BREK', 'brek-1', quantity=120, price=D('45.5'))
    buy(conn, 'WEAK', 'weak-1', quantity=33, price=D('200.25'))
    buy(conn, 'GONE', 'gone-1', quantity=5, price=D(20))
    facts_repo.insert_equity(conn, {'request_id': 'equity-1', 'as_of': add_trading_days(SESSION, -2), 'equity': D('60000'), 'note': ''})
    rows = facts_checkups.build(conn, industry={}, **KW)
    facts_checkups.record_signals(conn, rows=rows, **KW)
    facts_checkups.fill_returns(conn, **KW)
    for day in range(25, 40):  # enough scored pullback signals for a table row
        checkup_repo.insert_signals(conn, [signal(f'S{day:03d}', day)])
    conn.execute('UPDATE v3_signals SET ret5 = (id %% 7 - 3) / 100.0, ret10 = (id %% 5 - 2) / 70.0 WHERE ticker LIKE %s',
                 ('S%',))
    checkup_repo.set_outcome(conn, ticker='AAAA', session=SESSION, outcome='vetoed', reason='量能不够')
    checkup_repo.set_outcome(conn, ticker='PULL', session=SESSION, outcome='unprocessed', reason=None)
    pending = plan_repo.insert_plan(conn, plan_row(
        'OPEN', session=add_trading_days(SESSION, -1), signal_kinds=['pullback_end', 'range_breakout'],
        target2=D(115), target3=D('120.5'), shares=12, sizing={'short_amount': '1234.5'},
    ))
    checkup_repo.set_outcome(conn, ticker='OPEN', session=SESSION, outcome='planned', plan_id=pending['id'])
    held = plan_repo.active_plan(conn, 'WEAK')
    plan_repo.update_plan(conn, held['id'], stage=1, tranche_shares=11, stop=D('201.5'), confirmed_stop_order=D(190),
                          target2=D(300), target3=D(320), sell_instruction='target', sell_quantity=11)
    plan_repo.insert_event(conn, {'plan_id': held['id'], 'session': add_trading_days(SESSION, -3),
                                  'event': 'weakening', 'reason': '形态走弱', 'source': 'host', 'refs': []})
    for event, reason in (('stop_raised', '止损 190.00 → 201.50'), ('target_hit', '最高 260.00 触及第 1 目标位')):
        plan_repo.insert_event(conn, {'plan_id': held['id'], 'session': SESSION, 'event': event, 'reason': reason,
                                      'source': 'host', 'refs': []})
    plan_repo.insert_event(conn, {'plan_id': pending['id'], 'session': SESSION, 'event': 'created',
                                  'reason': '回调结束', 'source': 'agent', 'refs': []})
    earnings(conn, 'BREK', add_trading_days(SESSION, 12))
    plan_repo.upsert_holding_review(conn, {'plan_id': held['id'], 'session': SESSION, 'verdict': 'holds',
                                           'reasons': '订单仍在增长。 ', 'agent_session': 'seed'})
    yesterday = add_trading_days(SESSION, -1)
    facts_repo.insert_run(conn, {
        'run_id': 'previous', 'session': yesterday, 'trigger': 'scheduled', 'status': 'ok', 'error': None,
        'market': {'label': 'risk_on'}, 'factors': {}, 'coverage': {}, 'holdings': [], 'dropped': [], 'draft_md': '',
        'started_at': SEEN, 'finished_at': SEEN,
    })
    checkup_repo.insert_checkups(conn, 'previous', [
        {'session': yesterday, 'ticker': ticker, 'role': 'watch', 'status': 'ok', 'trend': trend, 'body': {}}
        for ticker, trend in (('AAAA', 'flat'), ('WALK', 'up'), ('NEWW', 'down'), ('BRKO', 'insufficient'))
    ])
    plan_repo.upsert_brief(conn, {
        'session': SESSION, 'run_id': 'previous', 'status': 'final', 'summary': '防守为主。', 'agenda': {},
        'runtime': 'pi', 'provider': 'openai', 'model': 'gpt-x', 'usage': {'input': 1200, 'output': 340},
        'elapsed_seconds': 75,
    })
    families = {'bars': {'total': 3, 'ok': 2, 'missing': [{'target': 'BBBB', 'reason': '超时'}], 'skipped': None},
                'fred': {'total': 0, 'ok': 0, 'missing': [], 'skipped': '未配置 FRED_API_KEY'}}
    market = {'label': 'neutral', 'regime_tier': 'neutral', 'spy_ret20': -0.0123,
              'breadth': {'tickers': 10, 'eligible_50': 10, 'above_50': 6, 'eligible_200': 0, 'above_200': 0,
                          'eligible_52w': 8, 'new_highs': 2, 'new_lows': 1, 'pct_50': 0.6, 'pct_200': None},
              'etf_table': [{'etf': 'SMH', 'ret20': 0.05, 'rs20': 0.04, 'rs60': -0.01, 'state': 'mixed'}]}
    return {'run_id': 'today', 'session': SESSION, 'market': market,
            'coverage': {'families': families, 'missing_bars': ['BBBB']},
            'checkups': facts_checkups.build(conn, industry={}, **KW)}


def seed_watch_live(conn) -> None:
    """The check-up stocks on a day whose run stored only AAAA's check-up: the page computes the others."""
    from investment_assistant.facts import checkup_repo

    seed_checkups(conn)
    conn.execute('UPDATE v3_plans SET created_at = %s', (SEEN,))  # the card shows it; the dumped rows carry SEEN
    industry = {'semis': {'tier': 'favorable'}}
    facts_repo.insert_run(conn, {
        'run_id': 'live', 'session': SESSION, 'trigger': 'scheduled', 'status': 'ok', 'error': None,
        'market': {'label': 'neutral'}, 'factors': {'industry': industry}, 'coverage': {}, 'holdings': [],
        'dropped': [], 'draft_md': '', 'started_at': SEEN, 'finished_at': SEEN,
    })
    body = facts_checkups.checkup_for(conn, 'AAAA', 'watch', industry=industry, **KW)
    checkup_repo.insert_checkups(conn, 'live', [
        {'session': SESSION, 'ticker': 'AAAA', 'role': 'watch', 'status': body['status'], 'trend': body['trend'],
         'body': body}
    ])


def run_watch_live(conn, args: dict) -> dict:
    """What GET /api/watchlist and GET /api/watchlist/{ticker} answer."""
    from investment_assistant.api.routes.plans import plan_card
    from investment_assistant.facts import watchlist as watchlist_view

    env = SimpleNamespace(session=SESSION, cutoff_at=NOW, cfg=CFG)
    overview = watchlist_view.overview(conn, **KW)
    details = {}
    for item in overview['items']:
        found = watchlist_view.detail(conn, item['ticker'], **KW)
        plan = found['plan']
        details[item['ticker']] = {**found, 'plan': None if plan is None else plan_card(conn, env, plan)}
    return {'overview': overview, 'details': details}


SCENARIOS: dict[str, tuple[Callable, Callable, dict]] = {
    'checkups.mixed': (seed_checkups, run_checkups, {'industry': {'semis': {'tier': 'favorable'}}}),
    'watchlist.live_checkup': (seed_watch_live, run_watch_live, {}),
}


# the pages whose timestamps are compared raw, on a session that is not in UTC
ZONED_REQUESTS = ('/api/plans/1', '/api/ledger', '/api/account')


def timezone_scenarios() -> dict[str, dict]:
    """``contracts/http/seed.sql`` read by the Python pages on an Asia/Shanghai session, nothing masked: psycopg hands
    out timestamps in the session's zone, so Go has to write them the same way."""
    url = os.environ.get('INVESTMENT_ASSISTANT_TEST_DATABASE_URL', '')
    zone = 'Asia/Shanghai'
    with export_http.isolated_environment(), common.temp_schema(url) as (conn, _schema):
        export_http.migrate_everything(conn)
        conn.execute((common.CONTRACTS / 'http' / 'seed.sql').read_text(encoding='utf-8'))
        conn.execute(sql.SQL('SET TIME ZONE {}').format(sql.Literal(zone)))
        conn.commit()
        found = export_http.collect(conn, [(path, {}, 200, None) for path in ZONED_REQUESTS], mask=False)
    bodies = {snapshot['request']['path']: snapshot['body'] for snapshot in found.values()}
    return {'timezone.shanghai': {'input': {'zone': zone, 'requests': list(ZONED_REQUESTS)}, 'output': bodies}}


def run_scenarios() -> dict[str, dict]:
    cases = {}
    for name, (seed, run, args) in SCENARIOS.items():
        with disposable_schema() as conn:
            seed(conn)
            conn.commit()
            tables = seeded(conn)
            output = run(conn, args)
            conn.rollback()
        cases[name] = {'input': {'session': SESSION, 'cutoff': NOW, 'args': args, 'tables': tables}, 'output': output}
    return cases


def export(target: Path = TARGET) -> int:
    target.mkdir(parents=True, exist_ok=True)
    with common.deny_external_network():
        cases = {**run_scenarios(), **review_scenarios(), **view_scenarios(), **job_scenarios(),
                 **backtest_scenarios(), **collect_scenarios(disposable_schema), **timezone_scenarios()}
    for name, case in cases.items():
        head = {'source': 'scripts/contracts/export_scenario_cases.py', 'case': name}
        (target / f'{name}.json').write_text(dumps(normalize({**head, **case})), encoding='utf-8')
    for stale in target.glob('*.json'):  # a renamed or removed case leaves no file behind
        if stale.stem not in cases:
            stale.unlink()
    return len(cases)


def main() -> int:
    print(f'exported {export()} scenarios')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
