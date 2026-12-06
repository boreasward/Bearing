"""The tool definition snapshot. Not part of the default test paths (see test_common.py)."""

from __future__ import annotations

import json

from investment_assistant.toolsurface.dispatch import tool_defs
from scripts.contracts import export_mcp


def test_export_matches_tool_defs_in_order(tmp_path):
    output = tmp_path / "tool_defs.json"
    export_mcp.main(["--output", str(output)])
    data = json.loads(output.read_text(encoding="utf-8"))
    assert list(data) == ["brief", "chat"]
    assert (len(data["brief"]), len(data["chat"])) == (21, 32)
    for mode, items in data.items():
        assert items == [
            {"name": tool.name, "description": tool.description, "input_schema": tool.input_schema}
            for tool in tool_defs(mode)
        ]
