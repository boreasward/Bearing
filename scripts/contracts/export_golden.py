"""Export the golden files of the Go domain packages from the Python functions that are live today.

    .venv/bin/python -m scripts.contracts.export_golden [--module <go package>]

Without ``--module`` both sides are exported: the analysis packages below, and the execution packages
(``account``, ``basis``, ``plan``, ``retrospect``, ``targets``) through ``export_golden_execution``, which keeps the
one-file-per-function layout of phases 1+2 until the two layouts are unified.

Each ``golden_cases/<package>.py`` returns ``[{"source", "case", "input", "output"}]``; a case becomes
``contracts/golden/<package>/<case>.json``. Decimals are written as strings (compared verbatim in Go), floats as JSON
numbers (compared to a relative 1e-9). Pure functions only: no database, no network, no account data.

Cases named after a key of ``tests/fixtures/numbers_snapshot.json`` are also compared with the frozen value; a
difference is listed on standard output (the snapshot is not changed).
"""
from __future__ import annotations

import argparse
import importlib
import json
import pkgutil
import sys
import uuid
from dataclasses import fields, is_dataclass
from datetime import date, datetime, time
from decimal import Decimal
from pathlib import Path
from typing import Any

from scripts.contracts import export_golden_execution, golden_cases
from scripts.contracts.common import CONTRACTS, ROOT

GOLDEN = CONTRACTS / 'golden'
SNAPSHOT = ROOT / 'tests' / 'fixtures' / 'numbers_snapshot.json'
# the execution packages, exported by export_golden_execution in their own layout
EXECUTION = frozenset(('account', 'basis', 'plan', 'retrospect', 'targets'))
WIDTH = 220  # an object or list that fits in this many characters stays on one line


def normalize(value: Any) -> Any:
    """Decimal -> exact string, dates -> ISO text, dataclasses -> dicts, tuples -> lists, sets -> sorted lists."""
    if isinstance(value, (datetime, date, time)):
        return value.isoformat()
    if isinstance(value, (Decimal, uuid.UUID)):
        return str(value)
    if is_dataclass(value) and not isinstance(value, type):
        return {f.name: normalize(getattr(value, f.name)) for f in fields(value)}
    if isinstance(value, dict):
        return {str(k): normalize(v) for k, v in value.items()}
    if isinstance(value, (list, tuple)):
        return [normalize(v) for v in value]
    if isinstance(value, (set, frozenset)):
        return sorted(normalize(v) for v in value)
    return value


def _render(value: Any, indent: int) -> str:
    flat = json.dumps(value, sort_keys=True, ensure_ascii=False, allow_nan=False)
    if len(flat) <= WIDTH or not value or not isinstance(value, (dict, list)):
        return flat
    pad = ' ' * (indent + 1)
    if isinstance(value, dict):
        body = [f'{pad}{json.dumps(k, ensure_ascii=False)}: {_render(value[k], indent + 1)}' for k in sorted(value)]
        opening, closing = '{', '}'
    else:
        body = [f'{pad}{_render(item, indent + 1)}' for item in value]
        opening, closing = '[', ']'
    return opening + '\n' + ',\n'.join(body) + '\n' + ' ' * indent + closing


def dumps(value: Any) -> str:
    """Deterministic JSON: sorted keys, short objects (one bar) on one line, a trailing newline."""
    return _render(value, 0) + '\n'


def modules() -> list[str]:
    return sorted(m.name for m in pkgutil.iter_modules(golden_cases.__path__))


def cases(module: str) -> list[dict[str, Any]]:
    produced = importlib.import_module(f'scripts.contracts.golden_cases.{module}').cases()
    names = [case['case'] for case in produced]
    if len(names) != len(set(names)):
        raise SystemExit(f'{module}: duplicate case names')
    return [normalize(case) for case in produced]


def export(target: Path = GOLDEN, only: list[str] | None = None) -> list[str]:
    """Write the golden files of ``only`` (default: every module) and return the differences from the snapshot."""
    tests = str(ROOT / 'tests')
    if tests not in sys.path:
        sys.path.insert(0, tests)  # the case builders reuse the constructors of the test modules
    frozen = json.loads(SNAPSHOT.read_text(encoding='utf-8'))
    differences = []
    for module in only or modules():
        directory = target / module
        directory.mkdir(parents=True, exist_ok=True)
        written = set()
        for case in cases(module):
            name = f"{case['case']}.json"
            (directory / name).write_text(dumps(case), encoding='utf-8')
            written.add(name)
            if case['case'] in frozen and frozen[case['case']] != case['output']:
                differences.append(case['case'])
        for stale in directory.glob('*.json'):  # a renamed or removed case leaves no file behind
            if stale.name not in written:
                stale.unlink()
    return differences


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description='Export the golden files of the Go analysis packages.')
    parser.add_argument('--module', action='append', choices=modules(), help='only this Go package (repeatable)')
    args = parser.parse_args(argv)
    differences = export(only=args.module)
    if not args.module:
        export_golden_execution.main(['--output', str(GOLDEN)])
    for key in differences:
        print(f'differs from numbers_snapshot.json: {key}')
    print(f'exported {", ".join(args.module or modules() + sorted(EXECUTION))}; {len(differences)} differences from the snapshot')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
