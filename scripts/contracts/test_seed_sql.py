"""The seed script writer. Not part of the default test paths (see test_common.py)."""

from __future__ import annotations

from datetime import UTC, datetime, timedelta

import psycopg
import pytest

from scripts.contracts import common, seed_sql
from scripts.contracts.test_common import db_url  # noqa: F401 - fixture

MOMENT = datetime(2026, 11, 5, 3, 30, tzinfo=UTC)
SCHEMA = """
CREATE TABLE schema_migrations (filename TEXT PRIMARY KEY);
INSERT INTO schema_migrations VALUES ('001.sql');
CREATE TABLE parent (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL, price NUMERIC(18,6), tags TEXT[], body JSONB,
                     made_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp());
CREATE TABLE child (id BIGSERIAL PRIMARY KEY, parent_id BIGINT NOT NULL REFERENCES parent(id), day DATE,
                    made_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp());
CREATE TABLE aaa_after_in_fk_order (id INT PRIMARY KEY, parent_id BIGINT REFERENCES child(id));
CREATE TABLE no_key (a TEXT, b INT);
CREATE TABLE empty_one (id INT PRIMARY KEY);
"""


def populate(conn: psycopg.Connection) -> None:
    conn.execute(SCHEMA)
    conn.execute(
        "INSERT INTO parent (name, price, tags, body, made_at) VALUES "
        "(E'back\\\\slash', NULL, NULL, NULL, %s)",
        (MOMENT,),
    )
    conn.execute(
        "INSERT INTO parent (name, price, tags, body, made_at) VALUES "
        "('it''s', 98.000000, ARRAY['a','b c'], '{\"z\": 1, \"a\": [1.50]}', %s)",
        (MOMENT - timedelta(days=3),),
    )
    conn.execute("INSERT INTO child (parent_id, day) VALUES (1, '2026-11-04'), (2, NULL)")  # clock values: later
    conn.execute("INSERT INTO aaa_after_in_fk_order VALUES (1, 2)")
    conn.execute("INSERT INTO no_key VALUES ('x', 2), ('x', 1), (NULL, 3)")
    conn.commit()


def rows(conn: psycopg.Connection, table: str) -> list[tuple]:
    return conn.execute(f"SELECT * FROM {table} ORDER BY 1, 2").fetchall()


def test_dump_orders_rows_maps_clock_values_and_restores_the_database(db_url):  # noqa: F811
    with common.temp_schema(db_url) as (conn, _):
        populate(conn)
        text = seed_sql.dump(conn, MOMENT)
        again = seed_sql.dump(conn, MOMENT)
        want = {name: rows(conn, name) for name in ("parent", "child", "aaa_after_in_fk_order", "no_key")}

    assert text == again
    statements = [line for line in text.splitlines() if line.startswith("INSERT")]
    tables = [line.split('"')[1] for line in statements]
    # tables with no pending parent come first (by name), then the ones that reference them
    assert tables == ["no_key"] * 3 + ["parent"] * 2 + ["child"] * 2 + ["aaa_after_in_fk_order"]
    assert "schema_migrations" not in text and "empty_one" not in text
    assert "VALUES ('1'::bigint, " in statements[3] and "slash" in statements[3]  # rows in primary key order, ids first
    assert [line.split("VALUES ")[1] for line in statements[:3]] == [  # no key: ordered by every column
        "('x'::text, '1'::integer);", "('x'::text, '2'::integer);", "(NULL, '3'::integer);"]
    assert "'98.000000'::numeric(18,6)" in text  # trailing zeros survive
    assert "'2026-11-05T03:30:01+00:00'::timestamptz" in text  # the clock values became moment + 1s, + 2s
    assert "'2026-11-05T03:30:02+00:00'::timestamptz" in text
    assert "'2026-11-02T03:30:00+00:00'::timestamptz" in text  # an explicit earlier value is copied as it is
    assert "setval(pg_get_serial_sequence('\"parent\"', 'id')" in text

    with common.temp_schema(db_url) as (conn, _):
        conn.execute(SCHEMA)
        conn.execute(text)
        conn.commit()
        got = {name: rows(conn, name) for name in want}
        # the serial columns continue where the original stood
        assert conn.execute("INSERT INTO parent (name) VALUES ('next') RETURNING id").fetchone()[0] == 3
        assert conn.execute("INSERT INTO child (parent_id) VALUES (1) RETURNING id").fetchone()[0] == 3

    def stable(table_rows):  # the clock columns differ by design: compare the rest
        return [tuple(v for v in row if not isinstance(v, datetime)) for row in table_rows]

    assert {name: stable(value) for name, value in got.items()} == {name: stable(value) for name, value in want.items()}
    later = [row[-1] for row in got["child"]]
    assert later == [MOMENT + timedelta(seconds=1), MOMENT + timedelta(seconds=2)]  # order and distinctness kept


def test_dump_refuses_a_foreign_key_cycle(db_url):  # noqa: F811
    with common.temp_schema(db_url) as (conn, _):
        conn.execute("CREATE TABLE a (id INT PRIMARY KEY, b INT)")
        conn.execute("CREATE TABLE b (id INT PRIMARY KEY, a INT REFERENCES a(id))")
        conn.execute("ALTER TABLE a ADD FOREIGN KEY (b) REFERENCES b(id) DEFERRABLE INITIALLY DEFERRED")
        conn.execute("INSERT INTO a VALUES (1, 1)")
        conn.execute("INSERT INTO b VALUES (1, 1)")
        conn.commit()
        with pytest.raises(SystemExit, match="cycle"):
            seed_sql.dump(conn, MOMENT)
