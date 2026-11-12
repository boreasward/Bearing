"""Environment constants shared across the layers."""
from __future__ import annotations

from pathlib import Path

BENCHMARK = 'SPY'  # the US value; the flow reads market.current().benchmark
HISTORY_DAYS = 420          # calendar days fetched; covers MA200 plus look-backs
SEC_EVIDENCE_DIR = Path(__file__).resolve().parents[2] / '.local/us-workbench/sec-evidence'

MIN_BARS_ATR = 15           # bars ATR14 needs (plans.MIN_BARS = ATR_PERIOD + 1)

BACKUP_FILL_SESSIONS = 10   # how many sessions a backup source may fill retroactively
CN_WORKBENCH_DIR = Path(__file__).resolve().parents[2] / '.local/cn-workbench'     # A-share universe snapshots, short names
