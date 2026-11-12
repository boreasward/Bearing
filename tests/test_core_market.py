import ast
import sys
import threading
from pathlib import Path
from datetime import time

import pytest

from investment_assistant.core import market


@pytest.fixture()
def restore_market():
    market._reset()
    yield
    market._reset()


def _try_current():
    try:
        return market.current().code
    except Exception as exc:  # noqa: BLE001 - the test records the class name
        return type(exc).__name__


def test_default_is_us_and_profile_matches_hardcoded_values():
    m = market.current()
    assert (m.code, m.symbol, m.timezone, m.calendar, m.settled) == ("us", "$", "America/New_York", "nyse", time(17, 0))
    assert (m.benchmark, m.rs_benchmark, m.macro_series, m.universe, m.db_schema) == ("SPY", "QQQ", ("BAMLH0A0HYM2", "T10Y2Y"), "nasdaq100", None)


def test_us_profile_text_fields():
    m = market.US
    assert (m.label, m.currency, m.currency_name, m.tz_label, m.benchmark_label, m.up_color) == ("美股", "USD", "美元", "美东", "SPY", "green")


def test_cn_profile():
    m = market.get("cn")
    assert (m.label, m.symbol, m.currency_name, m.timezone, m.tz_label, m.db_schema, m.up_color) == ("A 股", "¥", "人民币", "Asia/Shanghai", "北京", "cn", "red")
    assert (m.benchmark, m.rs_benchmark, m.benchmark_label, m.settled) == ("000300.SH", "000300.SH", "沪深 300", time(16, 0))
    assert (m.currency, m.calendar, m.macro_series, m.universe) == ("CNY", "sse", ("CN10Y2Y",), "csi300_main")


def test_codes_and_get_normalizes_and_rejects_unknown():
    assert market.codes() == ("us", "cn")
    assert market.get(" CN ").code == "cn"
    with pytest.raises(ValueError, match="unknown_market"):
        market.get("hk")
    with pytest.raises(ValueError, match="unknown_market"):
        market.get(None)


def test_use_is_scoped_and_nested():
    with market.use("cn"):
        assert market.current().code == "cn"
        with market.use("us"):
            assert market.current().code == "us"
        assert market.current().code == "cn"
    assert market.current().code == "us"


def test_use_restores_after_exception():
    with pytest.raises(RuntimeError):
        with market.use("cn"):
            raise RuntimeError("boom")
    assert market.current().code == "us"


def test_tz_follows_current_market():
    assert str(market.tz()) == "America/New_York"
    with market.use("cn"):
        assert str(market.tz()) == "Asia/Shanghai"


def test_process_default_and_context_precedence(restore_market):
    market.set_process_market("cn")
    assert market.current().code == "cn"
    with market.use("us"):
        assert market.current().code == "us"


def test_strict_mode_raises_when_unset(restore_market):
    market.require_explicit()
    seen = []
    t = threading.Thread(target=lambda: seen.append(_try_current()))
    t.start()
    t.join()
    assert seen == ["MarketUnset"]


def test_strict_mode_not_triggered_after_process_market(restore_market):
    market.require_explicit()
    market.set_process_market("us")
    seen = []
    t = threading.Thread(target=lambda: seen.append(_try_current()))
    t.start()
    t.join()
    assert seen == ["us"]


def test_bind_carries_market_into_thread(restore_market):
    market.require_explicit()
    with market.use("cn"):
        fn = market.bind(lambda: market.current().code)
    out = []
    t = threading.Thread(target=lambda: out.append(fn()))
    t.start()
    t.join()
    assert out == ["cn"]


def test_bind_passes_arguments_and_returns_value(restore_market):
    with market.use("cn"):
        fn = market.bind(lambda a, b=0: (market.current().code, a + b))
    assert fn(1, b=2) == ("cn", 3)


def test_market_module_imports_only_the_standard_library():
    """tests/test_layer_dependencies.py lets every layer import core.market only because it is a stdlib-only leaf."""
    tree = ast.parse(Path(market.__file__).read_text(encoding="utf-8"))
    imported = set()
    for node in ast.walk(tree):
        if isinstance(node, ast.Import):
            imported |= {alias.name.split(".")[0] for alias in node.names}
        elif isinstance(node, ast.ImportFrom):
            assert node.level == 0, "relative import in core/market.py"
            imported.add((node.module or "").split(".")[0])
    assert imported
    assert imported - {"__future__"} <= set(sys.stdlib_module_names), imported - set(sys.stdlib_module_names)
