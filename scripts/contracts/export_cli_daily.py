"""Export the output of ``python -m investment_assistant.daily`` for the cases the Go command is compared with.

    python -m scripts.contracts.export_cli_daily --database-url postgresql://…/an_empty_disposable_database

The database is migrated and written to, so it has to be an empty throwaway one. The Pi directory and the Pi binary
are made up in a temporary directory. Writes contracts/cli/daily/<case>.txt."""

from __future__ import annotations

import argparse
import json
import os
import stat
import subprocess
import sys
import tempfile
from pathlib import Path

import psycopg

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / 'contracts' / 'cli' / 'daily'

# the order of the providers in models.json is the order options prints them in
MODELS = {'providers': {'zeta': {'models': [{'id': 'z-1'}, {'id': 7}, {'id': ''}, {}]}, 'alpha': {'models': []},
                        '中文': {'models': [{'id': '<模型>&'}]}}}
AUTH = {'beta': {}, 'alpha': {}}

# name, arguments, what differs from the usual environment
CASES: list[tuple[str, list[str], str]] = [
    ('settings_show_empty', ['settings', 'show'], ''),
    ('settings_options', ['settings', 'options'], ''),
    ('settings_set_pi_not_ready', ['settings', 'set', '--runtime', 'pi', '--provider', 'nope', '--model', 'm'], ''),
    ('settings_set_pi_missing', ['settings', 'set', '--runtime', 'pi', '--provider', 'nope', '--model', 'm'], 'no_pi'),
    ('settings_set_empty_value', ['settings', 'set', '--runtime', 'pi', '--provider', '', '--model', 'm'], ''),
    ('settings_set_missing_arguments', ['settings', 'set', '--runtime', 'fake'], ''),
    ('settings_set_unknown_runtime', ['settings', 'set', '--runtime', 'other', '--provider', 'p', '--model', 'm'], ''),
    ('settings_set_saved', ['settings', 'set', '--runtime', 'fake', '--provider', 'prov-a', '--model', 'model-a1'], ''),
    ('settings_show_saved', ['settings', 'show'], ''),
    ('settings_show_no_database', ['settings', 'show'], 'no_database'),
    ('run_partial_one', ['run', '--runtime', 'fake'], ''),
    ('run_partial_two', ['run', '--provider', 'p', '--model', 'm'], ''),
    ('run_unknown_runtime', ['run', '--runtime', 'other'], ''),
    ('run_no_database', ['run', '--no-collect'], 'no_database'),
]


def migrate(url: str) -> None:
    with psycopg.connect(url, autocommit=True) as conn:
        if conn.execute("SELECT to_regclass('v3_settings')").fetchone()[0] is not None:
            raise SystemExit('the database is not empty')
        for path in sorted((ROOT / 'migrations').glob('*.sql')):
            conn.execute(path.read_text(encoding='utf-8'))


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument('--database-url', required=True)
    args = parser.parse_args()
    migrate(args.database_url)
    OUT.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=ROOT / '.local') as scratch:
        scratch = Path(scratch)
        (scratch / 'models.json').write_text(json.dumps(MODELS, ensure_ascii=False), encoding='utf-8')
        (scratch / 'auth.json').write_text(json.dumps(AUTH), encoding='utf-8')
        pi = scratch / 'pi'
        pi.write_text('#!/bin/sh\necho \'{"status": "missing"}\'\n', encoding='utf-8')
        pi.chmod(pi.stat().st_mode | stat.S_IXUSR)
        usual = {
            'PATH': os.environ['PATH'], 'HOME': str(scratch), 'PYTHONDONTWRITEBYTECODE': '1', 'COLUMNS': '200',
            'INVESTMENT_ASSISTANT_DATABASE_URL': args.database_url, 'INVESTMENT_ASSISTANT_PI_DIR': str(scratch),
            'INVESTMENT_ASSISTANT_PI_BIN': str(pi), 'INVESTMENT_ASSISTANT_RUNTIME_BASE': str(scratch / 'run'),
            'INVESTMENT_ASSISTANT_CONFIG': str(scratch / 'absent.json'),
        }
        for name, arguments, change in CASES:
            env = dict(usual)
            if change == 'no_database':
                env['INVESTMENT_ASSISTANT_DATABASE_URL'] = ''
            if change == 'no_pi':
                env['INVESTMENT_ASSISTANT_PI_BIN'] = '/nonexistent/pi'
            done = subprocess.run([sys.executable, '-m', 'investment_assistant.daily', *arguments], cwd=ROOT, env=env,
                                  capture_output=True, text=True, timeout=120)
            (OUT / f'{name}.txt').write_text(
                f'exit: {done.returncode}\n--- stdout\n{done.stdout}--- stderr\n{done.stderr}', encoding='utf-8')
    print(f'exported {len(CASES)} cases')


if __name__ == '__main__':
    main()
