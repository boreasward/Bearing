"""The one process-wide baostock connection (anonymous login), serialized by a lock.

baostock keeps its connection in module globals and is not thread-safe, so every call takes ``_LOCK`` in the
the thread that runs the call, inside ``hard_deadline`` (which binds the caller's market into that thread). A call
that times out keeps the lock until its abandoned thread ends, so a later call never shares the connection with it
(it queues inside its own deadline). A timeout or a connection error drops the login: the next call logs in again.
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


def _failure(what: str, result) -> FetchError:
    """baostock hides most network failures behind error codes ``10002xxx`` (e.g. 10002007): those are retryable."""
    kind = 'network' if str(result.error_code).startswith('10002') else 'other'
    return FetchError(f'baostock {what}: {result.error_code} {result.error_msg}', kind=kind)


def _login() -> None:
    global _logged_in, _registered
    result = _module().login()
    if result.error_code != '0':
        raise _failure('login', result)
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
        raise _failure(name, result)
    rows = []
    while result.next():
        rows.append(dict(zip(result.fields, result.get_row_data())))
    return rows


def query(name: str, **kwargs) -> list[dict]:
    """Call ``baostock.<name>(**kwargs)`` and return its rows as dicts keyed by ``fields`` (possibly empty: whether
    that is a failure is the caller's call). An error code is ``FetchError(kind='other')`` (``10002xxx`` codes, the
    network ones, ``kind='network'``), a connection exception ``kind='network'``, the deadline ``kind='timeout'``."""
    global _logged_in
    abandoned = threading.Event()       # set by the caller when it stops waiting

    def locked() -> list[dict]:
        global _logged_in
        with _LOCK:
            if abandoned.is_set():
                return []               # the caller is gone: do not run a stale query
            try:
                return _run(name, kwargs)
            finally:
                if abandoned.is_set():
                    _logged_in = False  # whatever happened while nobody watched, start from a fresh login

    try:
        return fetch_policy.hard_deadline(locked, seconds=DEADLINE_S)
    except FetchError as exc:
        if exc.kind == 'timeout':
            abandoned.set()
            _logged_in = False
        raise
    except (OSError, EOFError) as exc:          # socket errors, resets, broken pipes
        _logged_in = False
        raise FetchError(f'baostock {name}: {type(exc).__name__}', kind='network') from None
