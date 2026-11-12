"""A-share universe snapshots: one JSON file per as-of date under ``CN_WORKBENCH_DIR/universe``.

The constituent file's date is the day it was fetched, so the snapshot name carries that day; a second fetch on the same
day overwrites it. A snapshot that cannot be read is an error, never an empty universe.
"""
from __future__ import annotations

import json
import os
import re
import tempfile
from dataclasses import dataclass
from datetime import date
from pathlib import Path

from investment_assistant.core import constants

_NAME = re.compile(r'^(\d{4}-\d{2}-\d{2})\.json$')


class UniverseError(ValueError):
    """No usable universe snapshot."""


@dataclass(frozen=True)
class CnUniverse:
    name: str
    as_of: date
    source: str
    tickers: tuple[str, ...]
    names: dict[str, str]
    dropped: dict[str, int]


def default_directory() -> Path:
    return constants.CN_WORKBENCH_DIR / 'universe'


def write_snapshot(universe: CnUniverse, *, directory: Path | None = None) -> Path:
    """Write ``<directory>/YYYY-MM-DD.json`` atomically (same day: replaced) and return its path."""
    target_dir = Path(directory) if directory is not None else default_directory()
    target_dir.mkdir(parents=True, exist_ok=True)
    path = target_dir / f'{universe.as_of.isoformat()}.json'
    body = json.dumps({'name': universe.name, 'as_of': universe.as_of.isoformat(), 'source': universe.source,
                       'tickers': list(universe.tickers), 'names': universe.names, 'dropped': universe.dropped},
                      ensure_ascii=False, indent=1) + '\n'
    fd, tmp = tempfile.mkstemp(prefix='.snapshot-', suffix='.tmp', dir=target_dir)
    try:
        with os.fdopen(fd, 'w', encoding='utf-8') as handle:
            handle.write(body)
        os.replace(tmp, path)
    except BaseException:
        Path(tmp).unlink(missing_ok=True)
        raise
    return path


def _read(path: Path) -> CnUniverse:
    try:
        raw = json.loads(path.read_text(encoding='utf-8'))
        tickers = tuple(str(t) for t in raw['tickers'])
        loaded = CnUniverse(name=str(raw['name']), as_of=date.fromisoformat(str(raw['as_of'])), source=str(raw['source']),
                            tickers=tickers, names={str(k): str(v) for k, v in dict(raw.get('names') or {}).items()},
                            dropped={str(k): int(v) for k, v in dict(raw.get('dropped') or {}).items()})
    except (OSError, ValueError, KeyError, TypeError) as exc:
        raise UniverseError(f'universe snapshot {path.name} is unreadable: {exc}') from exc
    if not loaded.tickers:
        raise UniverseError(f'universe snapshot {path.name} has no tickers')
    return loaded


def load_latest(directory: Path | None = None) -> CnUniverse:
    """The snapshot with the newest date; ``UniverseError`` when there is none or the newest cannot be read."""
    source_dir = Path(directory) if directory is not None else default_directory()
    try:
        dated = sorted(p for p in source_dir.iterdir() if _NAME.match(p.name))
    except OSError:
        dated = []
    if not dated:
        raise UniverseError(f'no universe snapshot in {source_dir}')
    return _read(dated[-1])
