"""The one process-wide baostock connection (anonymous login), serialized by a lock.

baostock keeps its connection in module globals and is not thread-safe, so every call takes ``_LOCK`` in the
the thread that runs the call, inside ``hard_deadline`` (which binds the caller's market into that thread). A call
that times out keeps the lock until its abandoned thread ends, so a later call never shares the connection with it
(it waits for it inside its own deadline). Callers queue on ``_QUEUE`` first, and that wait is outside any deadline. A timeout or a connection error drops the login: the next call logs in again.
"""
from __future__ import annotations

import atexit
import threading
import time

from investment_assistant.data import fetch_policy
from investment_assistant.data.fetch_policy import FetchError

DEADLINE_S = 35
SOCKET_TIMEOUT_S = 25       # shorter than the deadline: a stalled call ends its own thread, so the lock is released
BREAKER_FAILURES = 3        # consecutive network / timeout failures that open the breaker
BREAKER_OPEN_S = 120        # how long an open breaker refuses calls without touching baostock
_clock = time.monotonic     # tests replace it
_BREAKER_LOCK = threading.Lock()
_consecutive_failures = 0
_open_until = 0.0
_LOCK = threading.Lock()
_QUEUE = threading.Lock()   # callers take turns here; waiting for one's turn is not part of a call's deadline
_logged_in = False
_registered = False
_bs = None      # the baostock module, imported on first use; tests replace it


def _hardened_send_msg(msg):
    """baostock's ``socketutil.send_msg`` with the two things it lacks: a socket timeout, and a stop when the server
    closes the connection (its ``while True: recv`` spins forever on the empty bytes of a closed socket, holding the
    lock for good, so every later call times out). Both raise ``OSError``; the decoding is the library's own."""
    from baostock.util import socketutil as lib

    connection = getattr(lib.context, 'default_socket', None)
    if connection is None:
        raise ConnectionError('baostock: not logged in')
    connection.settimeout(SOCKET_TIMEOUT_S)
    connection.sendall(bytes(msg + '\n', encoding='utf-8'))
    received = b''
    while True:
        chunk = connection.recv(8192)
        if not chunk:
            raise ConnectionError('baostock: the server closed the connection')
        received += chunk
        if received[-13:] == b'<![CDATA[]]>\n':
            break
    head = bytes.decode(received[0:lib.cons.MESSAGE_HEADER_LENGTH])
    parts = head.split(lib.cons.MESSAGE_SPLIT)
    if parts[1] in lib.cons.COMPRESSED_MESSAGE_TYPE_TUPLE:
        inner = int(parts[2])
        start = lib.cons.MESSAGE_HEADER_LENGTH
        return head + bytes.decode(lib.zlib.decompress(received[start:start + inner]))
    return bytes.decode(received)


def _harden(module) -> None:
    from baostock.util import socketutil
    socketutil.send_msg = _hardened_send_msg


def _module():
    global _bs
    if _bs is None:
        import baostock
        _harden(baostock)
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


def reset_breaker() -> None:
    global _consecutive_failures, _open_until
    with _BREAKER_LOCK:
        _consecutive_failures, _open_until = 0, 0.0


def _note(outcome: str) -> None:
    """``ok`` resets the failure streak, ``down`` (network / timeout) extends it and may open the breaker; any other
    failure means baostock answered, which also ends the streak."""
    global _consecutive_failures, _open_until
    with _BREAKER_LOCK:
        if outcome != 'down':
            _consecutive_failures, _open_until = 0, 0.0
            return
        _consecutive_failures += 1
        if _consecutive_failures >= BREAKER_FAILURES:
            _open_until = _clock() + BREAKER_OPEN_S       # still failing after the window: it opens again at once


def _check_breaker(name: str) -> None:
    with _BREAKER_LOCK:
        remaining = _open_until - _clock()
    if remaining > 0:
        # attempts are set, so the enclosing fetch treats it as final instead of retrying a call that never went out
        raise FetchError(f'baostock {name}: 连续失败，熔断中（约 {remaining:.0f} 秒后重试）', kind='network',
                         attempts=[{'n': 1, 'kind': 'network', 'status': None, 'elapsed_ms': 0}])


def query(name: str, **kwargs) -> list[dict]:
    """Circuit breaker: after ``BREAKER_FAILURES`` consecutive network / timeout failures every call raises
    ``FetchError(kind='network')`` at once for ``BREAKER_OPEN_S`` seconds without touching baostock; a success resets
    the streak. ``_query`` below is the call itself.
    """
    _check_breaker(name)
    try:
        rows = _query(name, **kwargs)
    except FetchError as exc:
        _note('down' if exc.kind in ('network', 'timeout') else 'other')
        raise
    _note('ok')
    return rows


def _query(name: str, **kwargs) -> list[dict]:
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

    with _QUEUE:        # the real run showed why: with many worker threads the 35 s deadline was spent waiting for
        try:            # the lock, queued calls timed out and three of them opened the breaker for 47 tickers
            return fetch_policy.hard_deadline(locked, seconds=DEADLINE_S)
        except FetchError as exc:
            if exc.kind == 'timeout':
                abandoned.set()
                _logged_in = False
            raise
        except (OSError, EOFError) as exc:          # socket errors, resets, broken pipes
            _logged_in = False
            raise FetchError(f'baostock {name}: {type(exc).__name__}', kind='network') from None
