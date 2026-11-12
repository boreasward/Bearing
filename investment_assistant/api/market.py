"""The page service's market per request (v3.4 spec §6, §13).

``MarketMiddleware`` is a pure ASGI middleware: for ``/api/`` paths it reads ``X-Market`` (stripped, lower-cased, ``us`` when
absent), refuses an unknown value (400 ``unknown_market``) or a market whose tables are not ready (503
``market_not_ready``), and runs the downstream app inside ``market.use(code)``. Every other path goes as the US without
the header being read. ``GET /api/markets`` ignores the header: the switcher must be able to list markets even when the
current one is unusable.

``readiness`` probes a non-US market read-only (its migration ledger against the US one) and caches the verdict in this
process: 30 seconds when ready, 5 when not. The US is never probed. The probe goes through the regular connection pool and never closes it
(``migrate.status`` would: it is for one-shot commands, not for a serving process).
"""
from __future__ import annotations

import logging
import os
import threading
import time
from typing import Any

import investment_assistant.core.market as market

logger = logging.getLogger(__name__)

HEADER = b"x-market"
CACHE_SECONDS = 30.0           # a ready verdict
NOT_READY_CACHE_SECONDS = 5.0  # a not-ready one: after `migrate --market <code>` the switch opens within seconds
PROBE_TIMEOUT = 3.0            # how long a probe waits for a connection; an unreachable database must not hang a request
_DATABASE_URL_ENV = "INVESTMENT_ASSISTANT_DATABASE_URL"

_cache: dict[tuple[str, str], tuple[float, float, dict]] = {}  # key -> (stored at, ttl, verdict)
_cache_lock = threading.Lock()
_clock = time.monotonic  # tests replace this


def clear_readiness_cache() -> None:
    with _cache_lock:
        _cache.clear()


def _applied(conn) -> set[str]:
    if conn.execute("SELECT to_regclass('schema_migrations')").fetchone()[0] is None:
        return set()
    return {row[0] for row in conn.execute("SELECT filename FROM schema_migrations").fetchall()}


def _probe(code: str) -> dict:
    """Read-only readiness of one non-US market; a database problem is a reason, never an exception."""
    import psycopg

    from investment_assistant.core import tx
    from investment_assistant.core.schema import market_status
    from investment_assistant.db import connect

    url = os.environ.get(_DATABASE_URL_ENV)
    if not url:
        return {"ready": False, "reason": "数据库未配置"}
    profile = market.get(code)
    try:
        with connect(tx.database_url(url, market.US), timeout=PROBE_TIMEOUT) as conn:
            conn.execute("SET TRANSACTION READ ONLY")
            reference = _applied(conn)
            conn.rollback()
        with connect(tx.database_url(url, profile), timeout=PROBE_TIMEOUT) as conn:
            conn.execute("SET TRANSACTION READ ONLY")
            verdict = market_status(conn, profile, reference=reference)
            conn.rollback()
    except psycopg.Error:
        return {"ready": False, "reason": "数据库不可达"}
    return {"ready": bool(verdict["ready"]), "reason": verdict["reason"]}


def _cache_key(code: str) -> tuple[str, str]:
    """The cache is per market and per target schema, so a different database or schema never reads a stale verdict."""
    from investment_assistant.core import tx

    url = os.environ.get(_DATABASE_URL_ENV, "")
    return code, tx.database_url(url, market.get(code)) if url else ""


def readiness(code: str) -> dict:
    """``{"ready": bool, "reason": str | None}`` for a market; non-US verdicts are cached for 30 seconds."""
    profile = market.get(code)
    if profile.code == "us":
        return {"ready": True, "reason": None}
    key = _cache_key(profile.code)
    now = _clock()
    with _cache_lock:
        hit = _cache.get(key)
        if hit is not None and now - hit[0] < hit[1]:
            return dict(hit[2])
    verdict = _probe(profile.code)
    with _cache_lock:
        _cache[key] = (_clock(), CACHE_SECONDS if verdict["ready"] else NOT_READY_CACHE_SECONDS, verdict)
    return dict(verdict)


def startup_report() -> None:
    """One warning line per market that is not ready; probe failures never stop the service from starting."""
    for code in market.codes():
        if code == "us":
            continue
        try:
            verdict = _probe(code)
        except Exception as exc:  # noqa: BLE001 - a report must not prevent the service from starting
            logger.warning("市场 %s 的就绪探测失败：%s", code, exc)
            continue
        if not verdict["ready"]:
            logger.warning("市场 %s 未就绪：%s", code, verdict["reason"])


def _json_response(payload: dict, status: int):
    from investment_assistant.api.app import CompatJSONResponse

    return CompatJSONResponse(payload, status_code=status)


class MarketMiddleware:
    """Pure ASGI: sets the current market around the downstream app for the whole request, streaming included."""

    def __init__(self, app: Any) -> None:
        self.app = app

    async def __call__(self, scope: dict, receive: Any, send: Any) -> None:
        if scope["type"] != "http":
            await self.app(scope, receive, send)
            return
        path = scope.get("path", "")
        if not path.startswith("/api/") or (path == "/api/markets" and scope.get("method") == "GET"):
            with market.use("us"):  # not read from the header: the static shell and the market list are US-scoped
                await self.app(scope, receive, send)
            return
        raw = next((value for name, value in scope.get("headers", []) if name.lower() == HEADER), None)
        text = "us" if raw is None else raw.decode("latin-1").strip().lower()
        try:
            profile = market.get(text)
        except ValueError:
            await _json_response({"error": "unknown_market"}, 400)(scope, receive, send)
            return
        if profile.code != "us":
            from starlette.concurrency import run_in_threadpool

            verdict = await run_in_threadpool(readiness, profile.code)  # a blocking probe stays off the event loop
            if not verdict["ready"]:
                await _json_response({"error": "market_not_ready", "detail": verdict["reason"]}, 503)(
                    scope, receive, send)
                return
        with market.use(profile.code):
            await self.app(scope, receive, send)
