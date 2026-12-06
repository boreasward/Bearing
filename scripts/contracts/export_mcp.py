"""Snapshot the tool definitions of the two modes, in the order the Python MCP server lists them.

Run from the repository root: ``python -m scripts.contracts.export_mcp`` (no database, no network).
"""

from __future__ import annotations

import argparse
import json
from pathlib import Path

from investment_assistant.toolsurface.dispatch import tool_defs
from scripts.contracts import common

MODES = ("brief", "chat")


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=common.CONTRACTS / "mcp" / "tool_defs.json")
    args = parser.parse_args(argv)
    result = {
        mode: [
            {"name": tool.name, "description": tool.description, "input_schema": tool.input_schema}
            for tool in tool_defs(mode)
        ]
        for mode in MODES
    }
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print("exported " + ", ".join(f"{len(result[mode])} {mode} tools" for mode in MODES))


if __name__ == "__main__":
    main()
