import json

import pytest

from investment_assistant.config import load_config
from investment_assistant.core import market


def _write(tmp_path, data):
    path = tmp_path / "config.json"
    path.write_text(json.dumps(data), encoding="utf-8")
    return path


def test_us_config_new_keys_default_to_us_values(tmp_path):
    cfg = load_config(_write(tmp_path, {}))
    assert (cfg.v3.tech_growth, cfg.v3.min_turnover, cfg.v3.universe_stale_days, cfg.v3.calendar_warn_days) == ((), 50_000_000.0, 10, 30)
    assert cfg.notify.page_base_url == ""


def test_cn_defaults_and_overrides(tmp_path):
    with market.use("cn"):
        cfg = load_config(_write(tmp_path, {}))
        assert cfg.v3.tech_growth == ("电子", "计算机", "通信", "电力设备", "医药生物", "国防军工")
        assert (cfg.v3.min_turnover, cfg.v3.collect_workers, cfg.v3.sec_workers) == (300_000_000.0, 4, 2)
        assert (cfg.v3.fee_commission_rate, cfg.v3.fee_commission_min, cfg.v3.fee_stamp_rate, cfg.v3.fee_transfer_rate) == (0.00025, 5.0, 0.0005, 0.00001)
        cfg = load_config(_write(tmp_path, {"markets": {"cn": {"v3": {"tech_growth": ["电子"], "fee_commission_min": 0.0}, "notify": {"page_base_url": "http://127.0.0.1:8765"}}}}))
        assert (cfg.v3.tech_growth, cfg.v3.fee_commission_min, cfg.notify.page_base_url) == (("电子",), 0.0, "http://127.0.0.1:8765")


def test_cn_overrides_are_validated(tmp_path):
    with market.use("cn"), pytest.raises(ValueError, match="universe_stale_days"):
        load_config(_write(tmp_path, {"markets": {"cn": {"v3": {"universe_stale_days": 0}}}}))


def test_cn_notify_webhooks_merge_and_us_ignores_market_notify(tmp_path):
    data = {"notify": {"webhooks": {"brief": "http://a", "err": "http://b"}},
            "markets": {"cn": {"notify": {"webhooks": {"brief": "http://c"}, "page_base_url": "http://x"}}}}
    with market.use("cn"):
        cfg = load_config(_write(tmp_path, data))
    assert cfg.notify.webhooks == {"brief": "http://c", "err": "http://b"}
    assert cfg.notify.page_base_url == "http://x"
    us = load_config(_write(tmp_path, data))
    assert us.notify.webhooks == {"brief": "http://a", "err": "http://b"} and us.notify.page_base_url == ""


@pytest.mark.parametrize("v3", [{"min_turnover": -1}, {"fee_stamp_rate": -0.1}, {"tech_growth": [""]},
                                {"tech_growth": [1]}, {"calendar_warn_days": 0}, {"universe_stale_days": -3}])
def test_cn_bad_new_keys_are_rejected(tmp_path, v3):
    with market.use("cn"), pytest.raises(ValueError):
        load_config(_write(tmp_path, {"markets": {"cn": {"v3": v3}}}))


def test_cn_null_page_base_url_is_empty_not_the_string_none(tmp_path):
    data = {"notify": {"page_base_url": "http://base"}, "markets": {"cn": {"notify": {"page_base_url": None}}}}
    with market.use("cn"):
        assert load_config(_write(tmp_path, data)).notify.page_base_url == ""


@pytest.mark.parametrize("notify", [{"page_base_url": 8765}, {"page_base_url": ["http://x"]},
                                    {"webhooks": {"brief": None}}, {"webhooks": {"brief": 3}}])
def test_cn_non_string_notify_values_are_rejected(tmp_path, notify):
    with market.use("cn"), pytest.raises(ValueError, match="notify"):
        load_config(_write(tmp_path, {"markets": {"cn": {"notify": notify}}}))
