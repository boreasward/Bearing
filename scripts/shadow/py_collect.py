"""The Python side of `ia collect-parity`: facts.collect.collect_daily on a throwaway database, for a small sample.

Only the stock range (the sample instead of the whole Nasdaq 100) and the list of families (what the credentials
allow) are set from outside; the collection code is untouched.
"""

from __future__ import annotations

import argparse
import dataclasses
import json
import os
import sys
from datetime import date, datetime
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from scripts.shadow.guard import require_disposable, require_worktree_package  # noqa: E402


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument('--session', required=True)
    parser.add_argument('--now', required=True)
    parser.add_argument('--tickers', required=True)
    parser.add_argument('--families', required=True)
    parser.add_argument('--texts', default='false')
    parser.add_argument('--out', required=True)
    args = parser.parse_args()
    require_disposable(os.environ.get('INVESTMENT_ASSISTANT_DATABASE_URL'))
    require_worktree_package()
    for name in ('FRED_API_KEY', 'SEC_USER_AGENT'):
        if not os.environ.get(name):
            os.environ.pop(name, None)

    from investment_assistant.config import load_config
    from investment_assistant.data.adapters.universe import Universe, load
    from investment_assistant.data.fetch_policy import sanitize_reason
    from investment_assistant.data.sources import nasdaq
    from investment_assistant.facts import collect

    session = date.fromisoformat(args.session)
    now = datetime.fromisoformat(args.now.replace('Z', '+00:00'))
    tickers = args.tickers.split(',')
    families = args.families.split(',')
    cfg = load_config()
    sample = Universe('parity-sample', session, 'collect-parity', tuple(tickers))
    deps = dataclasses.replace(collect._default_deps(cfg), universe=sample)
    common = {'session': session, 'now': now, 'run_id': 'parity-py', 'trigger': 'manual_batch', 'cfg': cfg,
              'deps': deps}
    collect.DAILY_FAMILIES = tuple(f for f in collect.DAILY_FAMILIES if f in families)
    collect.collect_daily(**common)
    if args.texts == 'true':
        collect.collect_extra(tickers, families=('sec_text',), **common)

    loaded = load()
    answers = {}
    if 'earnings' in families:
        for ticker in tickers:
            try:
                found = nasdaq.fetch_earnings_date(ticker, today=session)['earnings_date']
                answers[ticker] = {'earnings_date': found.isoformat() if found else None, 'error': None}
            except Exception as exc:  # noqa: BLE001 - the report shows it
                answers[ticker] = {'earnings_date': None, 'error': sanitize_reason(exc)}
    Path(args.out).write_text(json.dumps({
        'universe_file': {'name': loaded.name, 'as_of': loaded.as_of.isoformat(), 'source': loaded.source,
                          'tickers': list(loaded.tickers)},
        'nasdaq': answers,
    }, ensure_ascii=False), encoding='utf-8')


if __name__ == '__main__':
    main()
