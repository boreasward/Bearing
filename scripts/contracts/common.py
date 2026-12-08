"""Guards shared by the contract exporters: only the disposable database, only a throwaway schema, no outbound network.

The exporters never read INVESTMENT_ASSISTANT_DATABASE_URL: it is removed from the process environment before anything
connects, so neither this code nor anything it imports can reach the real database through it.
"""

from __future__ import annotations

import json
import ipaddress
import os
import socket
import uuid
from collections.abc import Iterator
from contextlib import contextmanager
from pathlib import Path
from unittest.mock import patch

import psycopg
from psycopg import sql
from psycopg.conninfo import conninfo_to_dict

ROOT = Path(__file__).resolve().parents[2]
CONTRACTS = ROOT / "contracts"
TEST_URL_ENV = "INVESTMENT_ASSISTANT_TEST_DATABASE_URL"
REAL_URL_ENV = "INVESTMENT_ASSISTANT_DATABASE_URL"
DISPOSABLE_HOSTS = ("127.0.0.1", "localhost")
DISPOSABLE_PORT = "55433"
# libpq reads these even when a connection string is given, and each can point it at another server.
LIBPQ_OVERRIDES = ("PGHOST", "PGHOSTADDR", "PGPORT", "PGDATABASE", "PGUSER", "PGSERVICE", "PGSERVICEFILE", "PGOPTIONS")


def require_disposable(url: str) -> str:
    """``url`` unchanged if it names a database of the disposable cluster (localhost:55433); otherwise exit."""
    refusal = f"explicit disposable database URL on localhost:{DISPOSABLE_PORT} required"
    try:
        options = conninfo_to_dict(url)
    except psycopg.ProgrammingError:
        raise SystemExit(refusal) from None
    if (
        options.get("host") not in DISPOSABLE_HOSTS
        or str(options.get("port")) != DISPOSABLE_PORT
        or not options.get("dbname")
        or set(options) - {"host", "port", "dbname", "user"}
    ):
        raise SystemExit(refusal)
    return url


def _forget_real_database() -> None:
    for name in (REAL_URL_ENV, *LIBPQ_OVERRIDES):
        os.environ.pop(name, None)


def disposable_url() -> str:
    """The test database URL from the environment, refused unless it is the disposable cluster."""
    _forget_real_database()
    return require_disposable(os.environ.get(TEST_URL_ENV, ""))


@contextmanager
def temp_schema(url: str) -> Iterator[tuple[psycopg.Connection, str]]:
    """A connection whose search_path is a fresh ``contract_*`` schema, dropped on exit."""
    require_disposable(url)
    schema = f"contract_{uuid.uuid4().hex[:12]}"
    name = sql.Identifier(schema)
    with psycopg.connect(url) as conn:
        conn.execute(sql.SQL("CREATE SCHEMA {}").format(name))
        conn.execute(sql.SQL("SET search_path TO {}").format(name))
        conn.commit()
        try:
            yield conn, schema
        finally:
            conn.rollback()
            conn.execute(sql.SQL("DROP SCHEMA {} CASCADE").format(name))
            conn.commit()


class ExternalNetworkBlocked(AssertionError):
    """An exporter tried to leave this machine."""


def _is_loopback(address: object) -> bool:
    if not isinstance(address, tuple):  # AF_UNIX paths never leave the machine
        return True
    host = str(address[0])
    if host == "localhost":
        return True
    try:
        return ipaddress.ip_address(host.split("%")[0]).is_loopback
    except ValueError:
        return False


@contextmanager
def deny_external_network() -> Iterator[None]:
    """Make every Python socket connection to a non-loopback address fail."""

    def guard(original):
        def checked(sock, address):
            if not _is_loopback(address):
                raise ExternalNetworkBlocked(f"contract export attempted an outbound connection to {address!r}")
            return original(sock, address)

        return checked

    with (
        patch.object(socket.socket, "connect", guard(socket.socket.connect)),
        patch.object(socket.socket, "connect_ex", guard(socket.socket.connect_ex)),
    ):
        yield


# what only the account's own records carry
ACCOUNT_WORDS = ('"cash_flow', '"equity"', '"positions"', '"executed_at"', '"realized_pnl"', '"account"')


def golden_account_violations(root: Path) -> list[str]:
    """The golden files below ``root`` that hold account data without saying that it is made up."""
    found = []
    for path in sorted(root.rglob('*.json')):
        text = path.read_text(encoding='utf-8')
        if json.loads(text).get('fictional_account') is True:
            continue
        found += [f'{path.relative_to(root)}: {word}' for word in ACCOUNT_WORDS if word in text]
    return found
