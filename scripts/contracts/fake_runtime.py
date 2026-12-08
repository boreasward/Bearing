"""Run the Python service on a scripted runtime without changing its source: the same script files under
contracts/agent/fake_scripts/ drive the Go ``fake`` runtime (built with the tag ``fakescript``).

A script is ``{"delay_seconds": N, "items": [...]}``; an item is either an event ``{"kind", "text"?, "usage"?}`` or a
tool call ``{"call": name, "args": {...}}``. What happens to them is ``runtime.fake.FakeRuntime``'s business.
"""

from __future__ import annotations

import json
from collections.abc import Iterator
from contextlib import contextmanager
from datetime import date
from pathlib import Path
from unittest.mock import patch

from investment_assistant.api.routes import chats as chats_route
from investment_assistant.runtime import settings as runtime_settings
from investment_assistant.runtime.base import RuntimeEvent
from investment_assistant.runtime.fake import FakeRuntime
from investment_assistant.toolsurface.env import make_env
from scripts.contracts import common

SCRIPTS = common.CONTRACTS / "agent" / "fake_scripts"


def load(path: Path) -> tuple[list, float]:
    """(FakeRuntime items, delay) of a script file."""
    script = json.loads(Path(path).read_text(encoding="utf-8"))
    items = [
        ("call", item["call"], item.get("args", {}))
        if "call" in item
        else RuntimeEvent(item["kind"], text=item.get("text", ""), usage=item.get("usage", {}))
        for item in script["items"]
    ]
    return items, script.get("delay_seconds", 0)


def _tool_env(workdir: Path):
    """The tool environment of the session the host has just configured in ``<workdir>/.pi/mcp.json``."""
    config = json.loads((Path(workdir) / ".pi" / "mcp.json").read_text(encoding="utf-8"))
    args = config["mcpServers"]["ia"]["args"]
    options = dict(zip(args, args[1:]))
    return make_env(
        session=date.fromisoformat(options["--session"]),
        mode=options["--mode"],
        agent_session=options["--agent-session"],
    )


class ScriptedRuntime:
    """A FakeRuntime whose tool calls run as the session of the current turn. ``delay`` overrides the script's."""

    name = "fake"

    def __init__(self, path: Path, *, delay: float | None = None):
        self._items, self._delay = load(path)
        if delay is not None:
            self._delay = delay

    def run(self, **arguments):
        workdir = arguments["workdir"]
        inner = FakeRuntime(self._items, delay=self._delay, env=lambda: _tool_env(workdir))
        yield from inner.run(**arguments)


@contextmanager
def injected(runtime) -> Iterator[None]:
    """Chat turns of the page service and the brief of the daily job run on ``runtime``."""
    with (
        patch.object(chats_route, "_runtime_for", lambda spec: runtime),
        patch.object(runtime_settings, "build", lambda spec: runtime),
    ):
        yield
