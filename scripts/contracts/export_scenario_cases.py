"""Export database scenarios for the Go facts job: seed a disposable schema with made-up data, save the seeded rows,
run the Python step and save what it returned. Go loads the same rows into its own schema, runs its step and must
return the same.

    INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/<db> \\
        .venv/bin/python -m scripts.contracts.export_scenario_cases

The files go to ``contracts/scenarios`` (not ``contracts/golden``: they hold a made-up ledger). Only a local
throwaway database on port 55433 is accepted; no network."""

from __future__ import annotations

import inspect
import os
import sys
from collections.abc import Callable
from contextlib import contextmanager
from datetime import date, datetime, timedelta
from decimal import Decimal as D
from pathlib import Path
from urllib.parse import urlsplit

from investment_assistant.analysis.signals import SignalParams, signals_on
from investment_assistant.config import AssistantConfig, WorkbenchConfig
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.data.identity import stock_id
from investment_assistant.facts import checkups as facts_checkups
from investment_assistant.facts import plan_repo
from investment_assistant.facts import review as facts_review
from scripts.contracts import common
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
    'v3_backtest_runs', 'v3_backtest_trades',
)  # fmt: skip
CFG = AssistantConfig(workbench=WorkbenchConfig(total_cap=0.8))
KW = {'session': SESSION, 'cutoff_at': NOW, 'cfg': CFG}


@contextmanager
def disposable_schema():
    """A fresh migrated schema, dropped afterwards."""
    url = os.environ.get('INVESTMENT_ASSISTANT_TEST_DATABASE_URL', '')
    parts = urlsplit(url)
    if parts.hostname not in ('127.0.0.1', 'localhost') or parts.port != 55433:
        raise SystemExit('INVESTMENT_ASSISTANT_TEST_DATABASE_URL must be a throwaway database on 127.0.0.1:55433')
    previous = Path.cwd()
    os.chdir(common.ROOT)  # the migration files are read from here
    schema = _workbench_schema(('014_us_research.sql', *WORKBENCH_MIGRATIONS))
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
    if columns.get('id') == 'uuid':
        fixed.append(f"'id', md5('{table}' || row_number() OVER (ORDER BY {by}))::uuid")
    override = f' || jsonb_build_object({", ".join(fixed)})' if fixed else ''
    query = f'SELECT (to_jsonb(t){override})::text FROM {table} t ORDER BY {by}'  # trusted names from TABLES
    return [row[0] for row in conn.execute(query).fetchall()]


def seeded(conn) -> dict[str, list[str]]:
    return {table: rows for table in TABLES if (rows := dump_table(conn, table))}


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


SCENARIOS: dict[str, tuple[Callable, Callable, dict]] = {
    'checkups.mixed': (seed_checkups, run_checkups, {'industry': {'semis': {'tier': 'favorable'}}}),
}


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
        cases = {**run_scenarios(), **review_scenarios()}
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
