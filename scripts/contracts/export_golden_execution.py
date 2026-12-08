"""Write contracts/golden/<module>/<function>.json: inputs and what the Python pure functions answer for them.

    python -m scripts.contracts.export_golden_execution [--output contracts/golden]
    (``python -m scripts.contracts.export_golden`` without ``--module`` runs it too)

This file only dispatches: every group of modules keeps its cases in its own golden_*.py, whose ``build()`` returns
``{module: {function: [case, ...]}}``. No database and no network."""

from __future__ import annotations

import argparse
import json
from datetime import date, datetime
from decimal import Decimal
from pathlib import Path

from scripts.contracts import golden_execution

SOURCES = (golden_execution,)
DEFAULT_OUTPUT = Path(__file__).resolve().parents[2] / "contracts" / "golden"


def encode(value):
    """Decimal → str(), date and datetime → isoformat(), tuples → lists; everything else as it is."""
    if isinstance(value, Decimal):
        return str(value)
    if isinstance(value, (date, datetime)):
        return value.isoformat()
    if isinstance(value, dict):
        return {key: encode(item) for key, item in value.items()}
    if isinstance(value, (list, tuple)):
        return [encode(item) for item in value]
    return value


def build() -> dict[str, dict[str, str]]:
    """{module: {function: file content}}."""
    out: dict[str, dict[str, str]] = {}
    for source in SOURCES:
        for module, functions in source.build().items():
            for function, cases in functions.items():
                body = {"function": function, "cases": encode(cases)}
                out.setdefault(module, {})[function] = (
                    json.dumps(body, ensure_ascii=False, indent=1, sort_keys=True, allow_nan=False) + "\n"
                )
    return out


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--output", type=Path, default=DEFAULT_OUTPUT)
    output: Path = parser.parse_args(argv).output
    for module, files in build().items():
        directory = output / module
        directory.mkdir(parents=True, exist_ok=True)
        for stale in directory.glob("*.json"):
            if stale.stem not in files:
                stale.unlink()
        for function, content in files.items():
            (directory / f"{function}.json").write_text(content, encoding="utf-8")


if __name__ == "__main__":
    main()
