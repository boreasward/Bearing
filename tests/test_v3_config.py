"""V3Config defaults, file overrides, range validation and the briefs_dir resolution order."""

import json
from pathlib import Path

import pytest

from investment_assistant.config import briefs_dir, load_config


def _write(tmp_path, payload):
    path = tmp_path / "config.json"
    path.write_text(json.dumps(payload), encoding="utf-8")
    return path


def test_defaults(tmp_path):
    cfg = load_config(tmp_path / "missing.json")
    assert cfg.v3.min_group == 3
    assert cfg.v3.sector_etfs[:3] == ("QQQ", "SMH", "XLK") and len(cfg.v3.sector_etfs) == 13


def test_v3_1_defaults(tmp_path):
    cfg = load_config(tmp_path / "missing.json")
    assert (cfg.v3.valid_sessions, cfg.v3.brief_budget_minutes, cfg.v3.chat_turn_seconds) == (5, 20, 300)


def test_v3_1_ranges(tmp_path):
    for bad in (
        {"valid_sessions": 0},
        {"valid_sessions": 21},
        {"brief_budget_minutes": 0},
        {"brief_budget_minutes": 121},
        {"chat_turn_seconds": 29},
        {"chat_turn_seconds": 1801},
    ):
        with pytest.raises(ValueError):
            load_config(_write(tmp_path, {"v3": bad}))
    ok = {"valid_sessions": 20, "brief_budget_minutes": 120, "chat_turn_seconds": 1800}
    cfg = load_config(_write(tmp_path, {"v3": ok}))  # 边界值本身合法
    assert (cfg.v3.valid_sessions, cfg.v3.brief_budget_minutes, cfg.v3.chat_turn_seconds) == (20, 120, 1800)


def test_v3_2_defaults(tmp_path):
    assert load_config(tmp_path / "missing.json").v3.retro_min_sample == 10


def test_v3_2_ranges(tmp_path):
    for bad, message in (
        ({"retro_min_sample": 0}, r"v3\.retro_min_sample must be in \[1, 100\]"),
        ({"retro_min_sample": 101}, r"v3\.retro_min_sample must be in \[1, 100\]"),
    ):
        with pytest.raises(ValueError, match=message):
            load_config(_write(tmp_path, {"v3": bad}))
    cfg = load_config(_write(tmp_path, {"v3": {"retro_min_sample": 100}}))  # 边界值本身合法
    assert cfg.v3.retro_min_sample == 100


REMOVED_KEYS = (
    "top_n",
    "pending_cap",
    "replay_sessions",
    "hold_sessions",
    "min_triggers",
    "win_hi",
    "win_lo",
    "max_hold_default",
    "trail_atr",
    "research_sessions",
    "research_entry_atr",
    "rotation_cooldown_sessions",
    "rotation_min_fill",
    "rotation_fee_trades",
    "rotation_horizons",
)


def test_example_config_matches_the_v3_5_defaults(tmp_path):
    path = Path(__file__).resolve().parents[1] / "config" / "investment-assistant.example.json"
    example = load_config(path)
    assert example.workbench.total_cap == 0.8
    assert (example.v3.watch_cap, example.v3.signal_horizons, example.v3.signal_min_sample) == (30, (5, 10, 20), 10)
    assert not set(REMOVED_KEYS) & set(json.loads(path.read_text(encoding="utf-8"))["v3"])


def test_removed_keys_are_not_config_fields(tmp_path):
    cfg = load_config(tmp_path / "missing.json")
    assert not [key for key in REMOVED_KEYS if hasattr(cfg.v3, key)]


def test_total_cap_default_is_point_eight(tmp_path):
    assert load_config(tmp_path / "missing.json").workbench.total_cap == 0.8
    assert load_config(_write(tmp_path, {"workbench": {"total_cap": 0.5}})).workbench.total_cap == 0.5


def test_removed_keys_in_a_user_file_do_not_break_loading(tmp_path):
    removed = {key: 1 for key in REMOVED_KEYS}
    path = _write(tmp_path, {"v3": {**removed, "no_such_key": 1}, "workbench": {"no_such_key": 1}, "extra": {}})
    cfg = load_config(path)
    assert not [key for key in REMOVED_KEYS if hasattr(cfg.v3, key)]
    assert cfg.workbench.total_cap == 0.8 and cfg.v3.watch_cap == 30


def test_v3_5_defaults_and_overrides(tmp_path):
    cfg = load_config(tmp_path / "missing.json")
    assert (cfg.v3.watch_cap, cfg.v3.signal_horizons, cfg.v3.signal_min_sample, cfg.v3.signals) == (
        30,
        (5, 10, 20),
        10,
        {},
    )
    ok = {"watch_cap": 200, "signal_horizons": [5, 20], "signal_min_sample": 100, "signals": {"stop_buffer_atr": 0.5}}
    cfg = load_config(_write(tmp_path, {"v3": ok}))
    assert (cfg.v3.watch_cap, cfg.v3.signal_horizons, cfg.v3.signal_min_sample) == (200, (5, 20), 100)
    assert cfg.v3.signals == {"stop_buffer_atr": 0.5}


def test_v3_5_ranges(tmp_path):
    horizons = r"v3\.signal_horizons must be a non-empty ascending subset of \(5, 10, 20\)"
    for bad, message in (
        ({"watch_cap": 0}, r"v3\.watch_cap must be in \[1, 200\]"),
        ({"watch_cap": 201}, r"v3\.watch_cap must be in \[1, 200\]"),
        ({"signal_min_sample": 0}, r"v3\.signal_min_sample must be in \[1, 100\]"),
        ({"signal_min_sample": 101}, r"v3\.signal_min_sample must be in \[1, 100\]"),
        ({"signal_horizons": []}, horizons),
        ({"signal_horizons": [10, 5]}, horizons),
        ({"signal_horizons": [5, 61]}, horizons),
        ({"signal_horizons": [3, 7]}, horizons),  # only 5, 10 and 20 have a stored return
        ({"signal_horizons": [5, 5]}, horizons),
        ({"signal_horizons": [5, 10.0]}, horizons),
        ({"signals": [1]}, r"v3\.signals must be an object"),
    ):
        with pytest.raises(ValueError, match=message):
            load_config(_write(tmp_path, {"v3": bad}))


def test_file_overrides_and_validation(tmp_path):
    cfg = load_config(_write(tmp_path, {"v3": {"collect_workers": 3, "min_group": 4}}))
    assert cfg.v3.collect_workers == 3 and cfg.v3.min_group == 4
    for bad in (
        {"collect_workers": 7},
        {"sec_workers": 5},
        {"min_group": 1},
    ):
        with pytest.raises(ValueError):
            load_config(_write(tmp_path, {"v3": bad}))


def test_briefs_dir(monkeypatch, tmp_path):
    cfg = load_config(_write(tmp_path, {"v3": {"briefs_dir": str(tmp_path / "briefs")}}))
    assert briefs_dir(cfg) == tmp_path / "briefs"

    monkeypatch.delenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", raising=False)
    cfg = load_config(tmp_path / "missing.json")
    assert briefs_dir(cfg) == Path(".local/v3/briefs")

    monkeypatch.setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", str(tmp_path / "runtime"))
    assert briefs_dir(cfg) == tmp_path / "runtime" / "briefs"
