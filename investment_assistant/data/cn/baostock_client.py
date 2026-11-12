"""The one process-wide baostock connection (anonymous login), serialized by a lock.

baostock keeps its connection in module globals and is not thread-safe, so every call takes ``_LOCK`` in the
caller's thread and then runs under ``hard_deadline`` (which binds the caller's market into its thread). A timeout
or a connection error drops the login: the next call logs in on a fresh connection.
"""
from __future__ import annotations

import atexit
import threading

from investment_assistant.data import fetch_policy
from investment_assistant.data.fetch_policy import FetchError

DEADLINE_S = 35
_LOCK = threading.Lock()
_logged_in = False
_registered = False
_bs = None      # the baostock module, imported on first use; tests replace it


def _module():
    global _bs
    if _bs is None:
        import baostock
        _bs = baostock
    return _bs


def _login() -> None:
    global _logged_in, _registered
    result = _module().login()
    if result.error_code != '0':
        raise FetchError(f'baostock login: {result.error_code} {result.error_msg}', kind='other')
    _logged_in = True
    if not _registered:
        atexit.register(_logout)
        _registered = True


def _logout() -> None:
    global _logged_in
    if not _logged_in:
        return
    _logged_in = False
    try:
        _module().logout()
    except Exception:       # noqa: BLE001 - exiting: nothing to report to
        pass


def _run(name: str, kwargs: dict) -> list[dict]:
    if not _logged_in:
        _login()
    result = getattr(_module(), name)(**kwargs)
    if result.error_code != '0':
        raise FetchError(f'baostock {name}: {result.error_code} {result.error_msg}', kind='other')
    rows = []
    while result.next():
        rows.append(dict(zip(result.fields, result.get_row_data())))
    return rows


def query(name: str, **kwargs) -> list[dict]:
    """Call ``baostock.<name>(**kwargs)`` and return its rows as dicts keyed by ``fields`` (possibly empty: whether
    that is a failure is the caller's call). ``error_code != '0'`` is ``FetchError(kind='other')``, a connection
    exception ``kind='network'``, the deadline ``kind='timeout'``."""
    global _logged_in
    with _LOCK:
        try:
            return fetch_policy.hard_deadline(lambda: _run(name, kwargs), seconds=DEADLINE_S)
        except FetchError as exc:
            if exc.kind == 'timeout':
                _logged_in = False
            raise
        except (OSError, EOFError) as exc:          # socket errors, resets, broken pipes
            _logged_in = False
            raise FetchError(f'baostock {name}: {type(exc).__name__}', kind='network') from None
