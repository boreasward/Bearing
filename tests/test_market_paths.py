"""v3.4 Task 3: runtime directories follow the market; the pi.lock stays one lock per machine."""
from __future__ import annotations

import json
from datetime import date

import pytest

import investment_assistant.core.market as market
from investment_assistant.config import briefs_dir, load_config, runtime_base_dir
from investment_assistant.runtime import lock, mcpconfig


def test_us_paths_unchanged(monkeypatch, tmp_path):
    monkeypatch.setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", str(tmp_path))
    cfg = load_config(None)
    assert briefs_dir(cfg) == tmp_path / "briefs"
    assert runtime_base_dir(cfg) == tmp_path
    assert lock.runtime_base(cfg) == tmp_path and lock.market_base(cfg) == tmp_path


def test_cn_paths_are_separate_but_lock_is_shared(monkeypatch, tmp_path):
    monkeypatch.setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", str(tmp_path))
    with market.use("cn"):
        cfg = load_config(None)
        assert briefs_dir(cfg) == tmp_path / "briefs" / "cn"
        assert lock.market_base(cfg) == tmp_path / "cn"
        assert lock.runtime_base(cfg) == tmp_path  # pi.lock is still the same one
        with lock.acquire("brief", cfg=cfg):
            with market.use("us"), pytest.raises(lock.Busy):
                with lock.acquire("chat", cfg=load_config(None)):
                    pass


def test_configured_briefs_dir_gets_a_market_subdirectory(tmp_path):
    from investment_assistant.config import AssistantConfig, V3Config

    cfg = AssistantConfig(v3=V3Config(briefs_dir=str(tmp_path / "rb" / "briefs")))
    assert briefs_dir(cfg) == tmp_path / "rb" / "briefs"
    with market.use("cn"):
        assert briefs_dir(cfg) == tmp_path / "rb" / "briefs" / "cn"
        assert runtime_base_dir(cfg) == tmp_path / "rb"


def test_mcpconfig_carries_market(tmp_path):
    path = mcpconfig.write(tmp_path, repo_root=tmp_path, session=date(2026, 11, 12), mode="chat",
                           agent_session="a", market="cn")
    args = json.loads(path.read_text())["mcpServers"]["ia"]["args"]
    assert args[args.index("--market") + 1] == "cn"


def test_mcpconfig_defaults_to_us(tmp_path):
    path = mcpconfig.write(tmp_path, repo_root=tmp_path, session=date(2026, 11, 12), mode="chat", agent_session="a")
    args = json.loads(path.read_text())["mcpServers"]["ia"]["args"]
    assert args[args.index("--market") + 1] == "us"
