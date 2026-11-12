"""v3.4 Task 3: every command-line entry takes --market and sets the process market before anything else."""
from __future__ import annotations

import importlib

import pytest

import investment_assistant.core.market as market

_MODULES = {
    "daily": ("investment_assistant.daily.__main__", ["run"]),
    "facts": ("investment_assistant.facts.__main__", ["run"]),
    "toolsurface": ("investment_assistant.toolsurface.__main__",
                    ["--session", "2026-11-12", "--mode", "chat", "--agent-session", "a"]),
    "derivation.indicators": ("investment_assistant.derivation.indicators.__main__", ["list"]),
    "data.registry": ("investment_assistant.data.registry", ["list"]),
}


def _parse(module, argv):
    name, required = _MODULES[module]
    parser = importlib.import_module(name).build_parser()
    return parser.parse_args([*argv, *required])  # --market is a top-level option, before any sub-command


@pytest.mark.parametrize("module", list(_MODULES))
def test_cli_accepts_market_and_rejects_unknown(module, restore_market):
    assert _parse(module, ["--market", "cn"]).market == "cn"
    assert _parse(module, []).market == "us"
    with pytest.raises(SystemExit):
        _parse(module, ["--market", "hk"])


def test_daily_market_goes_before_the_subcommand():
    parser = importlib.import_module("investment_assistant.daily.__main__").build_parser()
    args = parser.parse_args(["--market", "cn", "run"])
    assert (args.market, args.command) == ("cn", "run")


def _capture_make_env(monkeypatch):
    seen = []
    import investment_assistant.toolsurface.env as env_module
    import investment_assistant.toolsurface.jsonrpc as jsonrpc

    def fake_make_env(**kwargs):
        seen.append(market.current().code)
        return object()

    monkeypatch.setattr(env_module, "make_env", fake_make_env)
    monkeypatch.setattr(jsonrpc, "serve", lambda env: None)
    return seen


def test_toolsurface_cli_sets_process_market_before_env(monkeypatch, restore_market):
    from investment_assistant.toolsurface.__main__ import main as toolsurface_main

    seen = _capture_make_env(monkeypatch)
    toolsurface_main(["--session", "2026-11-12", "--mode", "chat", "--agent-session", "a", "--market", "cn"])
    assert seen == ["cn"]


def test_facts_cli_sets_process_market_before_running(monkeypatch, restore_market):
    import investment_assistant.facts.job as job
    from investment_assistant.facts.__main__ import main as facts_main

    seen = []

    def fake_run_facts(**kwargs):
        seen.append(market.current().code)
        return {"status": "ok"}

    monkeypatch.setattr(job, "run_facts", fake_run_facts)
    assert facts_main(["--market", "cn", "run", "--no-collect"]) == 0
    assert seen == ["cn"]


def test_daily_cli_sets_process_market_before_running(monkeypatch, restore_market):
    import investment_assistant.daily.job as job
    from investment_assistant.daily.__main__ import main as daily_main

    seen = []

    def fake_run_daily(**kwargs):
        seen.append(market.current().code)
        return {"status": "ok"}

    monkeypatch.setattr(job, "run_daily", fake_run_daily)
    assert daily_main(["--market", "cn", "run", "--no-collect"]) == 0
    assert seen == ["cn"]


def test_registry_cli_list_does_not_touch_the_database(restore_market, capsys):
    from investment_assistant.data.registry import main as registry_main

    assert registry_main(["--market", "cn", "list"]) == 0
    assert market.current().code == "cn"
