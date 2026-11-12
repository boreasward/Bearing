"""A-share short names: a small JSON store, ``600089.SH`` -> ``特变电工``, and the text helpers that use it."""
from __future__ import annotations

import json
import os
import re
import tempfile
import threading
from collections.abc import Callable, Iterable
from pathlib import Path

from investment_assistant.core import constants

_TICKER = re.compile(r'(?<!\d)(\d{6}\.(?:SH|SZ))(?![A-Za-z0-9])')
_LOCK = threading.Lock()


def default_path() -> Path:
    return constants.CN_WORKBENCH_DIR / 'names.json'


class NamesStore:
    """``get`` / ``update`` over one JSON file; a missing or corrupt file reads as empty, writes are atomic."""

    def __init__(self, path: Path | None = None):
        self._path = Path(path) if path is not None else None

    @property
    def path(self) -> Path:
        return self._path if self._path is not None else default_path()

    def _read(self) -> dict[str, str]:
        try:
            raw = json.loads(self.path.read_text(encoding='utf-8'))
        except (OSError, ValueError):
            return {}
        if not isinstance(raw, dict):
            return {}
        return {str(k): str(v) for k, v in raw.items() if isinstance(v, str) and v.strip()}

    def get(self, ticker: str) -> str | None:
        return self._read().get(ticker)

    def all(self) -> dict[str, str]:
        return self._read()

    def update(self, mapping: dict[str, str]) -> None:
        clean = {str(k): v.strip() for k, v in mapping.items() if isinstance(v, str) and v.strip()}
        if not clean:
            return
        with _LOCK:
            merged = {**self._read(), **clean}
            path = self.path
            path.parent.mkdir(parents=True, exist_ok=True)
            fd, tmp = tempfile.mkstemp(prefix='.names-', suffix='.tmp', dir=path.parent)
            try:
                with os.fdopen(fd, 'w', encoding='utf-8') as handle:
                    json.dump(merged, handle, ensure_ascii=False, indent=1, sort_keys=True)
                    handle.write('\n')
                os.replace(tmp, path)
            except BaseException:
                Path(tmp).unlink(missing_ok=True)
                raise


def ticker_label(ticker: str, *, store: NamesStore | None = None) -> str:
    """``600089.SH 特变电工`` when the short name is known, the ticker unchanged otherwise."""
    name = (store or NamesStore()).get(ticker)
    return f'{ticker} {name}' if name else ticker


def decorate(text: str, *, store: NamesStore | None = None) -> str:
    """Put the short name after every ``NNNNNN.SH`` / ``.SZ`` in ``text`` that has one and does not carry it yet."""
    found = (store or NamesStore()).all()
    if not found or not text:
        return text

    def label(match: re.Match) -> str:
        ticker = match.group(1)
        name = found.get(ticker)
        if name is None or text.startswith(name, match.end()) or text.startswith(f' {name}', match.end()):
            return ticker
        return f'{ticker} {name}'

    return _TICKER.sub(label, text)


def refresh(tickers: Iterable[str], *, fetch: Callable[[list[str]], dict[str, str]] | None = None,
            store: NamesStore | None = None) -> dict:
    """Ask the quote source once for the tickers the store has no name for and store what comes back.

    ``fetch`` raises ``FetchError`` when the source cannot be reached; the caller decides whether to ignore it."""
    store = store or NamesStore()
    known = store.all()
    wanted = [t for t in dict.fromkeys(tickers) if t not in known]
    if not wanted:
        return {'requested': 0, 'found': 0, 'missing': []}
    if fetch is None:
        from investment_assistant.data.sources import cn_quote

        fetch = cn_quote.fetch_names
    answer = fetch(wanted)
    got = {t: n for t, n in answer.items() if t in wanted and isinstance(n, str) and n.strip()}
    store.update(got)
    return {'requested': len(wanted), 'found': len(got), 'missing': [t for t in wanted if t not in got]}
