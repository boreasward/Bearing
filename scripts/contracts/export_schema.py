"""Snapshot the schema the Python migrations build, as the answer ``ia migrate`` is compared with.

Run from the repository root:

    INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test \\
        python -m scripts.contracts.export_schema

Writes ``contracts/schema/schema.json``. The Go test ``TestMigrateMatchesPythonSchema`` runs the same three queries.
"""

from __future__ import annotations

import argparse
import json
from pathlib import Path

import psycopg

from investment_assistant.db import apply_pending_migrations
from scripts.contracts import common

TABLES_SQL = """
SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = %s AND c.relkind IN ('r', 'p')
"""
COLUMNS_SQL = """
SELECT c.relname, a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull,
       pg_get_expr(d.adbin, d.adrelid)
FROM pg_attribute a
JOIN pg_class c ON c.oid = a.attrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
WHERE n.nspname = %s AND c.relkind IN ('r', 'p') AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY c.relname, a.attnum
"""
CONSTRAINTS_SQL = """
SELECT c.relname, k.conname, k.contype::text, pg_get_constraintdef(k.oid)
FROM pg_constraint k
JOIN pg_class c ON c.oid = k.conrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = %s
"""
INDEXES_SQL = "SELECT tablename, indexname, indexdef FROM pg_indexes WHERE schemaname = %s"


def snapshot(conn: psycopg.Connection, schema: str) -> dict:
    """``{"tables": {name: {"columns", "constraints", "indexes"}}}`` for one schema, its name written as ``{schema}``."""

    def generic(text: str | None) -> str | None:
        return None if text is None else text.replace(schema, "{schema}")

    tables: dict[str, dict[str, list]] = {
        row[0]: {"columns": [], "constraints": [], "indexes": []} for row in conn.execute(TABLES_SQL, (schema,))
    }
    for table, column, kind, nullable, default in conn.execute(COLUMNS_SQL, (schema,)):
        tables[table]["columns"].append([column, generic(kind), nullable, generic(default)])
    for table, name, kind, definition in conn.execute(CONSTRAINTS_SQL, (schema,)):
        tables[table]["constraints"].append([name, kind, generic(definition)])
    for table, name, definition in conn.execute(INDEXES_SQL, (schema,)):
        tables[table]["indexes"].append([name, generic(definition)])
    for entry in tables.values():
        entry["constraints"].sort()
        entry["indexes"].sort()
    return {"tables": tables}


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=common.CONTRACTS / "schema" / "schema.json")
    args = parser.parse_args(argv)
    url = common.disposable_url()
    with common.deny_external_network(), common.temp_schema(url) as (conn, schema):
        apply_pending_migrations(conn, common.ROOT / "migrations")
        result = snapshot(conn, schema)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(result, ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    print(f"exported {len(result['tables'])} tables to {args.output}")


if __name__ == "__main__":
    main()
