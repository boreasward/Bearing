"""Build one day's input for `ia shadow-run` and dump it: real daily bars, earnings dates and headlines from Yahoo
(through the existing Python collection), plus a made-up account, plans, signals and sector labels.

    createdb -h 127.0.0.1 -p 55433 -U test p3_shadow_seed
    INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p3_shadow_seed go -C backend run ./cmd/ia migrate
    python scripts/shadow/build_input.py --database-url postgresql://test@127.0.0.1:55433/p3_shadow_seed \\
        --out .local/shadow/seed.dump

It writes <out> (pg_dump -Fc) and <out>.config.json (the settings to pass to shadow-run). The database must be a
freshly migrated throwaway one. Nothing here is real account data.

With --collect-only the database is instead a restored copy of a real dump taken before that day's job: only that
session is collected into it (every daily family, as the job would) and it is dumped again, so that the shadow run
still has the day's signals to write and plans to review. Pass --config with the settings the real job uses.

Both kinds also hold what the day's real run would have left of its brief session: brief-mode tool calls and the brief
row, from which `shadow-run --daily` makes its script.

With --offline nothing is fetched: the rows of contracts/mcp/seed.sql with the bars carried on to the Friday, so the
weekly report is part of the day (`shadow-run --daily --seed` calls it this way, without --session meaning both days).

With --backtest the backtest bars of a handful of real stocks are copied under the other names of the pool, so that
`shadow-run --with-backtest` replays enough stocks without hundreds of requests.
"""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
from datetime import date, datetime, time
from decimal import Decimal as D
from pathlib import Path
from zoneinfo import ZoneInfo

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from scripts.shadow.guard import ROOT, require_disposable, require_worktree_package  # noqa: E402

NY = ZoneInfo('America/New_York')
WATCH = ('NVDA', 'AAPL', 'KO', 'ARM', 'MSFT', 'AMD', 'JPM', 'XOM')
FAMILIES = ('universe', 'bars', 'earnings', 'fred', 'news')
SETTINGS = {'v3': {'collect_workers': 2},
            'backtest': {'fetch_start': '2022-01-01', 'start': '2023-06-01', 'max_fetch_failure': 0.5}}


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument('--database-url', required=True)
    parser.add_argument('--out', required=True)
    parser.add_argument('--session', help='trading day, default the latest closed one')
    parser.add_argument('--backtest', action='store_true')
    parser.add_argument('--collect-only', action='store_true')
    parser.add_argument('--config', help='with --collect-only: the assistant.json of the real job')
    parser.add_argument('--offline', action='store_true')
    args = parser.parse_args()
    url = require_disposable(args.database_url)
    require_worktree_package()
    out = Path(args.out).resolve()
    out.parent.mkdir(parents=True, exist_ok=True)
    if args.offline:
        seed_offline(url)
        subprocess.run(['pg_dump', '-Fc', '--no-owner', '--file', str(out), url], check=True)
        print(f'dump {out}')
        return
    if args.collect_only and args.config:
        config = Path(args.config).resolve()
    else:
        config = Path(f'{out}.config.json')
        config.write_text(json.dumps({'v3': SETTINGS['v3']} if args.collect_only else SETTINGS), encoding='utf-8')
    os.environ['INVESTMENT_ASSISTANT_DATABASE_URL'] = url
    os.environ['INVESTMENT_ASSISTANT_CONFIG'] = str(config)

    from investment_assistant.config import load_config
    from investment_assistant.core import tx as core_tx
    from investment_assistant.data.adapters.bars import latest_closed_session
    from investment_assistant.facts import collect

    session = date.fromisoformat(args.session) if args.session else latest_closed_session(datetime.now(NY))
    # collected "right after that close", so the shadow run's cutoff sees it
    seen = datetime.combine(session, time(17, 30), tzinfo=NY)
    cfg = load_config()
    if not args.collect_only:
        with core_tx._tx() as conn:
            if conn.execute('SELECT count(*) FROM price_bars').fetchone()[0]:
                sys.exit('这个库里已经有日线了：请给一个新建并迁移过的一次性库')
            for ticker in WATCH:
                conn.execute('INSERT INTO watchlist_items (ticker) VALUES (%s)', (ticker,))
        collect.DAILY_FAMILIES = FAMILIES

    rows = collect.collect_daily(session=session, now=seen, run_id='seed', trigger='manual_batch', cfg=cfg)
    for row in rows:
        print(f'{row["family"]}: {row["status"]} {row["ok_count"]}/{row["target_count"]}')
    bars = next(row for row in rows if row['family'] == 'bars')
    if bars['target_count'] - bars['ok_count'] > 5:
        sys.exit('日线缺得太多（先查代理与限流），不生成 dump')
    if not args.collect_only:
        with core_tx._tx() as conn:
            seed_sectors(conn, seen)
            seed_macro(conn, session, seen)
            seed_account(conn, session)
            held = conn.execute("SELECT id FROM v3_plans WHERE ticker = 'NVDA' AND status = 'open'").fetchone()[0]
            seed_brief(conn, session, stock='AMD', plan_id=held)
        if args.backtest:
            seed_backtest(cfg, seen)
    subprocess.run(['pg_dump', '-Fc', '--no-owner', '--file', str(out), url], check=True)
    print(f'交易日 {session}\ndump {out}\n配置 {config}')


def seed_offline(url: str) -> None:
    """The tool surface's seed (a Wednesday), its bars carried back to a year's history and on to the Friday, and both
    days' brief sessions."""
    import psycopg

    from investment_assistant.data.calendar import add_trading_days

    with psycopg.connect(url) as conn:
        if conn.execute('SELECT count(*) FROM price_bars').fetchone()[0]:
            sys.exit('这个库里已经有日线了：请给一个新建并迁移过的一次性库')
        conn.execute((ROOT / 'contracts' / 'mcp' / 'seed.sql').read_text(encoding='utf-8'))
        conn.execute("SELECT setval(pg_get_serial_sequence('price_bars', 'id'), (SELECT max(id) FROM price_bars))")
        # the facts job wants a year of history: each stock's first bar repeated on the trading days before it
        for ticker in ('SPY', 'AAPL', 'MSFT'):
            first = conn.execute('SELECT min(price_date) FROM price_bars WHERE ticker = %s', (ticker,)).fetchone()[0]
            for back in range(1, 301):
                conn.execute(
                    'INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, '
                    'split_factor, source, revision, fetched_at) SELECT ticker, %s, open, high, low, close, volume, '
                    'adj_close, split_factor, source, revision, fetched_at FROM price_bars '
                    'WHERE ticker = %s AND price_date = %s',
                    (add_trading_days(first, -back), ticker, first))
        # the other benchmark of the rules
        conn.execute(
            'INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, split_factor, '
            "source, revision, fetched_at) SELECT 'QQQ', price_date, open, high, low, close, volume, adj_close, "
            "split_factor, source, revision, fetched_at FROM price_bars WHERE ticker = 'SPY'")
        # seen on the evening of the day itself, so a Wednesday run does not see them
        conn.execute(
            'INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, split_factor, '
            'source, revision, fetched_at) SELECT ticker, d, open, high, low, close, volume, adj_close, split_factor, '
            "source, revision, (d + 1) + time '01:30' AT TIME ZONE 'UTC' FROM price_bars, "
            "(VALUES (DATE '2026-11-05'), (DATE '2026-11-06')) AS later(d) WHERE price_date = DATE '2026-11-04'")
        conn.execute("INSERT INTO v3_signals (ticker, session, kind, close, stop) VALUES "
                     "('MSFT', '2026-11-06', 'pullback_end', 150.50, 145.91)")
        for session in (date(2026, 11, 4), date(2026, 11, 6)):
            seed_brief(conn, session, stock='MSFT', plan_id=1)
        conn.commit()


def seed_brief(conn, session: date, *, stock: str, plan_id: int) -> None:
    """What the day's run left of its brief session: the tool calls in the order they were made, one of them refused,
    and the results the shadow run has to undo before both sides run the day again."""
    agent_session = f'brief-{session}-1'
    made = datetime.combine(session, time(23, 40), tzinfo=NY)
    calls = (
        ('get_agenda', {}),
        ('get_checkup', {'ticker': stock}),
        ('get_checkup', {'ticker': 'ZZZZ'}),
        ('save_verdict', {'ticker': stock, 'verdict': 'confirm', 'reasons': '虚构：形态成立', 'refs': ['call:2']}),
        ('save_plan', {'ticker': stock, 'thesis': '虚构论点', 'invalidation': '虚构作废条件', 'refs': ['call:2']}),
        ('save_holding_review', {'plan_id': plan_id, 'verdict': 'broken', 'reasons': '虚构：论点失效',
                                 'refs': ['call:1']}),
        ('save_summary', {'text': f'虚构：{stock} 出了计划。'}),
    )
    for seq, (tool, args) in enumerate(calls, 1):
        conn.execute(
            'INSERT INTO v3_tool_calls (agent_session, mode, session, seq, tool, args, called_at) '
            "VALUES (%s, 'brief', %s, %s, %s, %s::jsonb, %s)",
            (agent_session, session, seq, tool, json.dumps(args, ensure_ascii=False), made))
    conn.execute(
        'INSERT INTO v3_briefs (session, status, draft_md, final_md, summary, runtime, provider, model, '
        "pushed_final_at) VALUES (%s, 'final', '虚构草稿', '虚构终稿', %s, 'pi', 'p', 'm', %s)",
        (session, f'虚构：{stock} 出了计划。', made))
    conn.execute(
        'INSERT INTO v3_verdicts (session, ticker, verdict, reasons, counter, refs, origin, agent_session) '
        "VALUES (%s, %s, 'confirm', '虚构：形态成立', '', '[\"call:2\"]'::jsonb, 'brief', %s)",
        (session, stock, agent_session))
    conn.execute("UPDATE v3_signals SET outcome = 'unprocessed' WHERE session = %s AND outcome IS NULL", (session,))


def universe_tickers() -> list[str]:
    from investment_assistant.data.adapters.universe import load

    return sorted(set(load().tickers) | set(WATCH))


def seed_sectors(conn, seen: datetime) -> None:
    from investment_assistant.data import repo

    groups = ('半导体', '软件与互联网', '消费', '其他')
    for i, ticker in enumerate(universe_tickers()):
        repo.insert_sector_classification(conn, {'ticker': ticker, 'sic': None, 'sic_description': None,
                                                 'group': groups[i % len(groups)], 'source': 'sec', 'fetched_at': seen})


def seed_macro(conn, session: date, seen: datetime) -> None:
    from investment_assistant.data import repo
    from investment_assistant.data.calendar import add_trading_days

    for series, start, step in (('T10Y2Y', D('0.20'), D('0.01')), ('BAMLH0A0HYM2', D('3.50'), D('-0.02'))):
        observed = [{'obs_date': add_trading_days(session, i - 60), 'value': start + step * (i % 9)}
                    for i in range(61)]
        repo.store_macro(conn, series, observed, now=seen)


def seed_account(conn, session: date) -> None:
    """A made-up ledger priced from the collected bars, with plans that the review has something to say about."""
    from investment_assistant.data.calendar import add_trading_days
    from investment_assistant.facts import checkup_repo, plan_repo
    from investment_assistant.facts import repo as facts_repo

    def back(sessions: int) -> date:
        return add_trading_days(session, -sessions)

    def close(ticker: str, day: date) -> D:
        row = conn.execute('SELECT close FROM price_bars WHERE ticker = %s AND price_date <= %s '
                           'ORDER BY price_date DESC, revision DESC LIMIT 1', (ticker, day)).fetchone()
        return row[0].quantize(D('0.01'))

    def at(day: date) -> datetime:
        return datetime.combine(day, time(11, 0), tzinfo=NY)

    def level(price: D, factor: str) -> D:
        return (price * D(factor)).quantize(D('0.01'))

    def plan(ticker: str, day: date, status: str, *, tightness: str = '0.85', **over) -> dict:
        price = close(ticker, day)
        row = {'session': day, 'ticker': ticker, 'origin': 'brief', 'entry_type': 'zone_limit',
               'entry_low': level(price, '0.98'), 'entry_high': level(price, '1.01'), 'stop': level(price, tightness),
               'initial_stop': level(price, tightness), 'target1': level(price, '1.05'), 'target2': level(price, '1.10'),
               'target3': level(price, '1.20'), 'atr': level(price, '0.03'), 'levels_source': 'host',
               'max_hold_sessions': 20, 'valid_from': add_trading_days(day, 1),
               'valid_until': add_trading_days(day, 5), 'thesis': '虚构论点', 'invalidation': '虚构作废条件',
               'agent_session': 'seed', 'status': status, 'signal_kinds': ['pullback_end']}
        row.update(over)
        return plan_repo.insert_plan(conn, row)

    def buy(ticker: str, day: date, quantity: int, plan_id: int | None) -> None:
        facts_repo.insert_trade(conn, {'request_id': f'seed-{ticker}', 'ticker': ticker, 'side': 'buy',
                                       'quantity': quantity, 'price': close(ticker, day), 'executed_at': at(day),
                                       'plan_id': plan_id})

    plan_repo.insert_cash_flow(conn, {'request_id': 'seed-opening', 'kind': 'opening', 'amount': D(100000),
                                      'effective_at': at(back(60)), 'note': ''})
    # held with a plan: a loose stop (targets, trailing), and a tight one (likely stopped out)
    for ticker, quantity, stop in (('NVDA', 30, '0.85'), ('KO', 80, '0.995')):
        held = plan(ticker, back(30), 'open', tightness=stop, shares=quantity, start_session=back(29))
        buy(ticker, back(29), quantity, held['id'])
    # held without levels: the review fills them in
    adopted = plan('AAPL', back(20), 'open', kind='adopted', origin='host', entry_low=None, entry_high=None,
                   stop=None, initial_stop=None, target1=None, target2=None, target3=None, atr=None,
                   signal_kinds=None, start_session=back(19))
    buy('AAPL', back(19), 25, adopted['id'])
    plan('MSFT', back(20), 'pending')  # past its validity
    plan('AMD', back(2), 'pending')
    facts_repo.insert_equity(conn, {'request_id': 'seed-equity', 'as_of': back(5), 'equity': D(104000), 'note': ''})
    for ticker in WATCH:
        for sessions in (25, 12, 6):
            price = close(ticker, back(sessions))
            checkup_repo.insert_signals(conn, [{'ticker': ticker, 'session': back(sessions), 'kind': 'pullback_end',
                                                'close': price, 'stop': level(price, '0.95')}])
    yesterday = back(1)
    facts_repo.insert_run(conn, {
        'run_id': 'seed-previous', 'session': yesterday, 'trigger': 'scheduled', 'status': 'ok', 'error': None,
        'market': {'label': 'neutral'}, 'factors': {}, 'coverage': {}, 'holdings': [], 'dropped': [], 'draft_md': '',
        'started_at': at(yesterday), 'finished_at': at(yesterday),
    })
    checkup_repo.insert_checkups(conn, 'seed-previous', [
        {'session': yesterday, 'ticker': ticker, 'role': 'watch', 'status': 'ok', 'trend': trend, 'body': {}}
        for ticker, trend in zip(WATCH, ('up', 'down', 'flat', 'insufficient') * 2, strict=True)
    ])


def seed_backtest(cfg, seen: datetime) -> None:
    from investment_assistant.core import tx as core_tx
    from investment_assistant.facts import backtest_data

    real = ['SPY', *WATCH]
    answer = backtest_data.fetch_bars(real, cfg=cfg, now=seen, progress=print)
    if answer['failed']:
        sys.exit(f'回测日线没取全：{answer["failed"]}')
    with core_tx.read_only_tx() as conn:
        pool = backtest_data.pool(conn, cfg)['tickers']
    copies = [t for t in pool if t not in real][:len(pool) * 6 // 10]
    with core_tx._tx() as conn:
        for i, ticker in enumerate(copies):
            conn.execute(
                'INSERT INTO v3_backtest_bars (ticker, price_date, open, high, low, close, adj_close, volume, '
                'fetched_at) SELECT %s, price_date, open, high, low, close, adj_close, volume, fetched_at '
                'FROM v3_backtest_bars WHERE ticker = %s', (ticker, real[1 + i % len(WATCH)]))
    print(f'回测日线：{len(real)} 只真实序列，另复制出 {len(copies)} 只')


if __name__ == '__main__':
    main()
