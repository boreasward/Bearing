from __future__ import annotations

import argparse
import json
import os
import re
import sys
from collections.abc import Sequence
from pathlib import Path

from psycopg import sql

import investment_assistant.core.market as market_profile
from investment_assistant.db import (applied_migrations, apply_pending_migrations, close_pools, connect, market_status,
                                     schema_url)

DEFAULT_MIGRATIONS_DIR = Path(__file__).resolve().parent.parent / "migrations"
DROP_V2_MIGRATION = "033_drop_v2_tables.sql"
ALLOW_DROP_V2_ENV = "INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES"
_DROP_TABLE = re.compile(r"^\s*DROP\s+TABLE\s+IF\s+EXISTS\s+(\w+)\s*;", re.IGNORECASE | re.MULTILINE)


class DropV2NotConfirmed(RuntimeError):
    """Migration 033 is pending, would delete tables that hold rows, and was not explicitly confirmed."""

    def __init__(self, tables: list[str]):
        self.tables = tables
        shown = "、".join(tables[:10]) + (f" 等共 {len(tables)} 张" if len(tables) > 10 else "")
        super().__init__(
            f"迁移 {DROP_V2_MIGRATION} 会删除 v2 的业务表，删除不可恢复；这些表当前有数据：{shown}。"
            f"没有执行任何迁移。请先按 docs/operations/migrations-and-backup.md 做 pg_dump 备份，"
            f"确认后设置 {ALLOW_DROP_V2_ENV}=1 重新执行。")


def _tables_dropped_by(path: Path) -> list[str]:
    text = "\n".join(line for line in path.read_text(encoding="utf-8").splitlines()
                     if not line.lstrip().startswith("--"))
    return _DROP_TABLE.findall(text)


def _tables_with_rows(conn, tables: list[str]) -> list[str]:
    populated = []
    for table in tables:
        if conn.execute("SELECT to_regclass(%s)", (table,)).fetchone()[0] is None:
            continue
        query = sql.SQL("SELECT EXISTS (SELECT 1 FROM {})").format(sql.Identifier(table))
        if conn.execute(query).fetchone()[0]:
            populated.append(table)
    return populated


def _refuse_unconfirmed_drop(conn, target: Path) -> None:
    drop_file = target / DROP_V2_MIGRATION
    if not drop_file.exists() or DROP_V2_MIGRATION in applied_migrations(conn):
        return
    populated = _tables_with_rows(conn, _tables_dropped_by(drop_file))
    conn.rollback()
    if populated:
        raise DropV2NotConfirmed(populated)


def run(database_url: str, migrations_dir: str | Path | None = None, *,
        market: str = "us", allow_drop_v2_tables: bool = False) -> list[str]:
    """Apply every pending migration of one market's table set: the US on the connection's default schema, any other
    market in its own schema (created first)."""
    target = Path(migrations_dir or DEFAULT_MIGRATIONS_DIR)
    profile = market_profile.get(market)
    try:
        schema = profile.db_schema
        if schema is not None:
            with connect(database_url) as conn:
                conn.execute(sql.SQL("CREATE SCHEMA IF NOT EXISTS {}").format(sql.Identifier(schema)))
                conn.commit()
        with connect(schema_url(database_url, profile.db_schema)) as conn:
            if not allow_drop_v2_tables:
                _refuse_unconfirmed_drop(conn, target)
            return apply_pending_migrations(conn, target)
    finally:
        close_pools()


def _applied_readonly(conn) -> set[str]:
    """The ledger of the connection's schema; an absent ledger is an empty set and nothing is created."""
    if conn.execute("SELECT to_regclass('schema_migrations')").fetchone()[0] is None:
        return set()
    return {row[0] for row in conn.execute("SELECT filename FROM schema_migrations").fetchall()}


def status(database_url: str) -> dict[str, dict]:
    """Per market ``{applied, latest, ready, reason}``; read-only, creates no schema and no table."""
    result: dict[str, dict] = {}
    try:
        reference: set[str] = set()
        for code in market_profile.codes():
            profile = market_profile.get(code)
            with connect(schema_url(database_url, profile.db_schema)) as conn:
                applied = _applied_readonly(conn)
                if code == "us":
                    reference = applied
                verdict = market_status(conn, profile, reference=reference)
                conn.rollback()
            result[code] = {"applied": len(applied), "latest": max(applied, default=None), **verdict}
    finally:
        close_pools()
    return result


def main(argv: Sequence[str] = ()) -> None:
    """``argv`` defaults to no arguments (never ``sys.argv``): callers and tests invoke ``main()`` directly."""
    parser = argparse.ArgumentParser(prog="python -m investment_assistant.migrate",
                                     description="执行迁移，或查看各市场的表是否就绪。")
    parser.add_argument("--market", choices=market_profile.codes(), default="us", help="要迁移的市场（缺省 us）")
    parser.add_argument("--status", action="store_true", help="只读：列出各市场已执行的迁移与就绪情况")
    args = parser.parse_args(list(argv))
    url = os.environ.get("INVESTMENT_ASSISTANT_DATABASE_URL")
    if not url:
        raise SystemExit("INVESTMENT_ASSISTANT_DATABASE_URL is required to run migrations")
    if args.status:
        print(json.dumps(status(url), ensure_ascii=False))
        return
    try:
        kwargs = {"allow_drop_v2_tables": os.environ.get(ALLOW_DROP_V2_ENV) == "1"}
        if args.market != "us":
            kwargs["market"] = args.market
        applied = run(url, **kwargs)
    except DropV2NotConfirmed as exc:
        raise SystemExit(str(exc)) from None
    print(json.dumps({"applied": applied, "count": len(applied)}, ensure_ascii=False))


if __name__ == "__main__":
    main(sys.argv[1:])
