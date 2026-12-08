"""The Python side of `ia shadow-run`: facts.job.run_facts without collecting (and backtest.run with --backtest) on a
throwaway database, with the business code untouched. The results go to --out as JSON.

Only run_facts is called, which writes the database and the draft file; nothing is pushed to Discord.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
from datetime import datetime
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from scripts.shadow.guard import require_disposable, require_worktree_package  # noqa: E402


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument('--now', required=True)
    parser.add_argument('--out', required=True)
    parser.add_argument('--backtest', action='store_true')
    args = parser.parse_args()
    require_disposable(os.environ.get('INVESTMENT_ASSISTANT_DATABASE_URL'))
    require_worktree_package()
    for name in ('FRED_API_KEY', 'SEC_USER_AGENT'):
        if not os.environ.get(name):
            os.environ.pop(name, None)

    from investment_assistant.config import load_config
    from investment_assistant.facts import backtest
    from investment_assistant.facts.job import run_facts

    now = datetime.fromisoformat(args.now.replace('Z', '+00:00'))
    cfg = load_config()
    result = run_facts(now=now, trigger='manual_batch', collect=False, cfg=cfg)
    tested = backtest.run(cfg=cfg, now=now, progress=lambda line: None) if args.backtest else None
    # default=str: the review's changes carry dates and times
    Path(args.out).write_text(json.dumps({'result': result, 'backtest': tested}, ensure_ascii=False, default=str),
                              encoding='utf-8')


if __name__ == '__main__':
    main()
