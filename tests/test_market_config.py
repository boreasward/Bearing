import json
from pathlib import Path

import pytest

from investment_assistant.config import MARKET_DEFAULTS, load_config
from investment_assistant.core import market


def _write(tmp_path, data):
    path = tmp_path / "config.json"
    path.write_text(json.dumps(data), encoding="utf-8")
    return path


def test_us_config_unchanged(tmp_path):
    path = _write(tmp_path, {"v3": {"daily_hour": 11}, "markets": {"cn": {"v3": {"daily_hour": 20}}}})
    cfg = load_config(path)
    assert (cfg.v3.daily_weekdays, cfg.v3.daily_hour, cfg.v3.daily_minute) == ((2, 3, 4, 5, 6), 11, 30)
    assert cfg.v3.sector_etfs[0] == "QQQ"


def test_cn_defaults_and_file_overrides(tmp_path):
    with market.use("cn"):
        cfg = load_config(_write(tmp_path, {}))
        assert (cfg.v3.daily_weekdays, cfg.v3.daily_hour, cfg.v3.daily_minute) == ((1, 2, 3, 4, 5), 19, 0)
        assert cfg.v3.sector_etfs == ("510300.SH", "159995.SZ", "515880.SH", "159852.SZ", "159819.SZ", "515030.SH", "515790.SH", "159992.SZ")
        assert cfg.workbench.total_cap == 0.6
        cfg = load_config(_write(tmp_path, {"markets": {"cn": {"v3": {"daily_hour": 20}, "workbench": {"total_cap": 0.5}}}}))
        assert (cfg.v3.daily_hour, cfg.workbench.total_cap) == (20, 0.5)


def test_cn_layering_base_then_market_defaults_then_file(tmp_path):
    path = _write(tmp_path, {"v3": {"top_n": 7, "daily_hour": 11}, "markets": {"cn": {"v3": {"daily_minute": 15}}}})
    with market.use("cn"):
        cfg = load_config(path)
    assert cfg.v3.top_n == 7                                    # base file value kept
    assert (cfg.v3.daily_hour, cfg.v3.daily_minute) == (19, 15)  # market default beats base, market file beats default
    assert load_config(path).v3.daily_hour == 11                # the US ignores the markets section


def test_market_defaults_shape():
    assert set(MARKET_DEFAULTS) == {"cn"}
    assert MARKET_DEFAULTS["cn"]["v3"]["daily_weekdays"] == [1, 2, 3, 4, 5]


def test_cn_overrides_are_validated(tmp_path):
    with market.use("cn"), pytest.raises(ValueError, match="daily_hour"):
        load_config(_write(tmp_path, {"markets": {"cn": {"v3": {"daily_hour": 99}}}}))
    with market.use("cn"), pytest.raises(ValueError, match="total_cap"):
        load_config(_write(tmp_path, {"markets": {"cn": {"workbench": {"total_cap": 2}}}}))


def test_us_ignores_invalid_cn_overrides(tmp_path):
    cfg = load_config(_write(tmp_path, {"markets": {"cn": {"v3": {"daily_hour": 99}}}}))
    assert cfg.v3.daily_hour == 11


EXAMPLE = Path(__file__).resolve().parents[1] / "config" / "investment-assistant.example.json"


def test_example_config_has_cn_section():
    example = json.loads(EXAMPLE.read_text(encoding="utf-8"))
    assert example["markets"]["cn"]["v3"] == {"daily_hour": 19, "daily_minute": 0, "tech_growth": ["电子", "计算机", "通信", "电力设备", "医药生物", "国防军工"]}
    assert example["markets"]["cn"]["notify"] == {"page_base_url": ""}
    with market.use("cn"):
        assert load_config(EXAMPLE).v3.daily_hour == 19
