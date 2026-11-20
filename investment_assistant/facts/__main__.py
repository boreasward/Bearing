"""python -m investment_assistant.facts — the v3 facts job CLI: run the day, show a draft."""
from __future__ import annotations

import argparse
import json
import sys
from datetime import UTC, date, datetime

from dotenv import load_dotenv

from investment_assistant.core.tx import Unavailable


def _show(args) -> int:
    import investment_assistant.core.tx as core_tx
    from investment_assistant.facts import repo as facts_repo

    session = date.fromisoformat(args.session) if args.session else None
    try:
        with core_tx.read_only_tx() as conn:
            run = facts_repo.latest_run(conn, session)
    except Unavailable as exc:
        print(f'数据库不可用：{exc}', file=sys.stderr)
        return 2
    if run is None:
        print('还没有运行记录。')
        return 1
    print(run['draft_md'], end='')
    return 0


def _run(args) -> int:
    from investment_assistant.facts.job import run_facts

    try:
        result = run_facts(collect=not args.no_collect, trigger=args.trigger)
    except Unavailable as exc:
        print(f'数据库不可用：{exc}', file=sys.stderr)
        return 2
    print(json.dumps(result, ensure_ascii=False))
    return 0 if result['status'] == 'ok' else 1


def _backtest_fetch(args) -> int:
    import investment_assistant.core.tx as core_tx
    from investment_assistant.config import load_config
    from investment_assistant.facts import backtest_data, backtest_repo
    from investment_assistant.facts.backtest import BacktestFailed

    cfg, now = load_config(), datetime.now(UTC)
    try:
        with core_tx.read_only_tx() as conn:
            if not backtest_repo.tables_ready(conn):
                raise BacktestFailed('数据库还没有执行迁移 041')
            info = backtest_data.pool(conn, cfg)
        targets = backtest_data.fetch_targets(info)
    except ValueError as exc:  # an unreadable pool file or Nasdaq 100 file: say why in a line, not a traceback
        raise BacktestFailed(str(exc)) from exc
    print(f'股票池 {len(info["tickers"])} 只（名单日期 {info["as_of"]}）')
    bars = backtest_data.fetch_bars(targets, cfg=cfg, now=now, only_missing=args.only_missing)
    sectors = backtest_data.fill_sectors(backtest_data.sector_targets(info), cfg=cfg, now=now)
    print(json.dumps({'bars': {'fetched': len(bars['fetched']), 'failed': bars['failed']},
                      'sectors': {'added': len(sectors['added']), 'failed': sectors['failed']}}, ensure_ascii=False))
    return 0


def _backtest_run(args) -> int:
    from investment_assistant.config import load_config
    from investment_assistant.facts.backtest import run

    result = run(cfg=load_config(), now=datetime.now(UTC))
    print(json.dumps(result, ensure_ascii=False))
    return 0


def _backtest(args) -> int:
    from investment_assistant.facts.backtest import BacktestFailed

    try:
        return _backtest_fetch(args) if args.command == 'backtest-fetch' else _backtest_run(args)
    except Unavailable as exc:
        print(f'数据库不可用：{exc}', file=sys.stderr)
        return 2
    except BacktestFailed as exc:
        print(f'回测失败：{exc}', file=sys.stderr)
        return 1


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog='python -m investment_assistant.facts',
                                     description='v3 事实任务：跑一天的采集与体检，或查看草稿。')
    commands = parser.add_subparsers(dest='command', required=True)
    run = commands.add_parser('run', help='跑一次事实任务（默认先采集再计算）')
    run.add_argument('--no-collect', action='store_true', help='跳过采集，直接用库里已有的数据')
    run.add_argument('--trigger', choices=['scheduled', 'manual_batch'], default='manual_batch',
                     help='写进运行记录的触发来源')
    show = commands.add_parser('show', help='打印某交易日最新一条运行的草稿')
    show.add_argument('--session', help='交易日 YYYY-MM-DD，缺省为最新一条运行')
    fetch = commands.add_parser('backtest-fetch', help='补回测的日线与行业分类（联网、耗时长；不进每日任务）')
    fetch.add_argument('--only-missing', action='store_true', help='只取库里还没有日线的股票（中断后接着跑）')
    commands.add_parser('backtest-run', help='用已补的日线重放买入信号并汇总，写一条回测运行')
    args = parser.parse_args(argv)
    load_dotenv()
    if args.command.startswith('backtest-'):
        return _backtest(args)
    return _run(args) if args.command == 'run' else _show(args)


if __name__ == '__main__':
    raise SystemExit(main())
