"""Only the shared disposable server: loopback, port 55433, workbench_test_p<N> or a p<N>_* database.

The same rule as backend/cmd/ia/disposable.go, checked again here because these scripts run the Python business code,
which would write wherever INVESTMENT_ASSISTANT_DATABASE_URL points.
"""

from __future__ import annotations

import re
import sys
from pathlib import Path
from urllib.parse import parse_qsl, urlsplit

ROOT = Path(__file__).resolve().parents[2]
_DATABASE = re.compile(r'/(workbench_test_p[0-9]+|p[0-9]+_[a-z0-9_]+)')


def require_disposable(url: str | None) -> str:
    parts = urlsplit(url or '')
    try:
        port = parts.port
    except ValueError:
        port = None
    if (parts.scheme not in ('postgresql', 'postgres') or ',' in parts.netloc
            or parts.hostname not in ('127.0.0.1', 'localhost') or port != 55433
            or not _DATABASE.fullmatch(parts.path)
            or any(key != 'sslmode' for key, _ in parse_qsl(parts.query, keep_blank_values=True))):
        sys.exit('拒绝运行：INVESTMENT_ASSISTANT_DATABASE_URL 不是 127.0.0.1:55433 上的一次性库')
    return url


def require_worktree_package() -> None:
    """The interpreter may be another checkout's venv: the code under comparison must be this checkout's."""
    import investment_assistant

    found = Path(investment_assistant.__file__).resolve()
    if ROOT not in found.parents:
        sys.exit(f'拒绝运行：investment_assistant 来自 {found.parent}，不是本仓库')
