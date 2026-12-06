"""Fill an empty database of the disposable cluster with the schema and the seed of the contract snapshots, so that a
temporary Python page service can serve as the upstream when the gateway is compared with it.

    createdb -h 127.0.0.1 -p 55433 -U test workbench_proxy
    python -m scripts.contracts.seed_disposable --database-url postgresql://test@127.0.0.1:55433/workbench_proxy

Only localhost:55433 is accepted, and only a database without tables.
"""

from __future__ import annotations

import argparse
import json

import psycopg

from investment_assistant.db import apply_pending_migrations
from scripts.contracts import common, export_http


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--database-url", required=True)
    args = parser.parse_args(argv)
    url = common.require_disposable(args.database_url)
    with export_http.isolated_environment(), common.deny_external_network(), psycopg.connect(url) as conn:
        tables = conn.execute(
            "SELECT count(*) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')"
        ).fetchone()
        conn.rollback()
        if tables is None or tables[0]:
            raise SystemExit("the database is not empty; create a new disposable database for the seed")
        applied = apply_pending_migrations(conn, common.ROOT / "migrations")
        ids = export_http.seed(conn)
    print(json.dumps({"migrations": len(applied), "plan_ids": ids}))


if __name__ == "__main__":
    main()
