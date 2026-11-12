"""HTTP for the A-share sources under the fetch-1 policy, with a minimum gap between requests to one host."""
from __future__ import annotations

import threading
import time
from collections.abc import Callable
from urllib.parse import urlsplit

from investment_assistant.data import fetch_policy
from investment_assistant.data.fetch_policy import FetchError, FetchPolicy, Fetched

_LAST: dict[str, float] = {}        # host -> the monotonic time of its latest reserved request slot
_LOCK = threading.Lock()
_monotonic = time.monotonic         # tests replace it with a fake clock


def _reserve(host: str, min_interval: float) -> float:
    """Book the next request slot of ``host`` and return how long the caller must wait for it (thread-safe)."""
    with _LOCK:
        now = _monotonic()
        last = _LAST.get(host)
        slot = now if last is None else max(now, last + min_interval)
        _LAST[host] = slot
        return slot - now


def get_bytes(url: str, *, params: dict | None = None, headers: dict | None = None, target: str,
              policy: FetchPolicy = FetchPolicy(), min_interval: float = 0.0,
              session_factory: Callable | None = None, sleep: Callable | None = None) -> Fetched[bytes]:
    """GET ``url`` and return the body, under ``policy``: a 4xx fails at once, 429 / 5xx / timeouts / connection
    errors are retried. Two requests to one host are at least ``min_interval`` seconds apart (retries included)."""
    wait = sleep if sleep is not None else time.sleep
    host = urlsplit(url).netloc
    make_session = session_factory if session_factory is not None else fetch_policy.policy_session

    def once() -> bytes:
        delay = _reserve(host, min_interval) if min_interval > 0 else 0.0
        if delay > 0:
            wait(delay)
        session = make_session(policy)
        try:
            response = session.get(url, params=params, headers=headers)
            if response.status_code >= 400:
                raise fetch_policy.http_error(response.status_code, f'HTTP {response.status_code}',
                                              retry_after=response.headers.get('Retry-After'))
            return response.content
        finally:
            close = getattr(session, 'close', None)
            if close is not None:
                close()

    return fetch_policy.fetch(target, once, policy=policy, sleep=wait)


def decode(content: bytes, encoding: str = 'utf-8') -> str:
    try:
        return content.decode(encoding)
    except (UnicodeDecodeError, LookupError) as exc:
        raise FetchError(f'cannot decode the response as {encoding}: {type(exc).__name__}', kind='parse') from None
