# Tool result snapshots

These 32 JSON files contain each tool's successful `data` payload, exported through real tool dispatch against an isolated disposable PostgreSQL schema. Confirmation tools use `confirmed=true` and fixed request IDs. Plan snapshots retain every original database column. The seed holds one open holding (AAPL), one watched stock with a pullback-end signal today whose check-up is stored the way the daily job stores it (MSFT), and one pending plan (NVDA).

These files are frozen (see `../../README.md`). The exporter, `scripts.dev.export_tool_fixtures`, was deleted with the Python code in phase 6; it exists only in commit `68e8a440`. To regenerate, check that commit out in a temporary worktree under `.local/` and run it from there against a disposable database on port 55433, as `../../README.md` describes for the other exporters.

The exporter accepts only an explicit test database on localhost:55433, creates and drops its own schema, applies the focused test migration manifest plus migration 014 for fundamentals, and routes every transaction to that schema. It clears inherited environment variables and never loads local credentials or configuration. Acquisition uses deterministic offline `AdapterDeps`; `ensure_data`, collection, normalization, coverage and database writes execute normally. A Python socket guard rejects attempted outbound connections. Temporary SEC evidence is deleted with the export scratch directory.

These are UI examples with simulated acquisition inputs, not live market evidence. Database-generated timestamps reflect export time; market dates and tool inputs are fixed. The Go tests (`internal/platform/contracttest` and the tool tests of the services) read them as the expected result of each tool.
