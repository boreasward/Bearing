"""Market-scoped adapter registry, injected sources, macro targets and family catalog (no network)."""
import sys
from datetime import date
from types import SimpleNamespace

import pytest

import investment_assistant.core.market as market
from investment_assistant.data import adapter_support, families, registry
from investment_assistant.data.adapter_types import AdapterDeps

CN_IDS = ("universe", "bars", "earnings", "sector", "macro", "news", "announcements", "fundamentals")
PREFIX = "investment_assistant.data.adapters."


def _fake(adapter_id):
    return SimpleNamespace(ADAPTER=SimpleNamespace(
        id=adapter_id, title=adapter_id, tool=None, coverage_note=f"{adapter_id} note",
        lagging=lambda latest, session: latest is None))


@pytest.fixture()
def cn_fakes(monkeypatch):
    adapters = {}
    for module, adapter_id in zip(registry.CN_MODULES, CN_IDS):
        fake = _fake(adapter_id)
        adapters[adapter_id] = fake.ADAPTER
        monkeypatch.setitem(sys.modules, PREFIX + module, fake)
    return adapters


def test_cn_modules_are_the_eight_in_collection_order():
    assert registry.CN_MODULES == ("cn_universe", "cn_bars", "cn_earnings", "cn_sector", "cn_macro", "cn_news",
                                   "cn_announcements", "cn_fundamentals")


def test_us_registry_is_unchanged():
    assert registry.ids() == tuple(a.id for a in registry.ADAPTERS)
    assert registry.adapters_for("us") is registry.ADAPTERS
    assert registry.get("bars") is registry.ADAPTERS[0] and registry.tool_families() == [a for a in registry.ADAPTERS if a.tool is not None]
    with pytest.raises(LookupError, match="未知数据族：universe_x"):
        registry.get("universe_x")


def test_cn_registry_follows_cn_modules_order_and_ids(cn_fakes):
    with market.use("cn"):
        assert registry.ids() == CN_IDS
        assert registry.get("bars") is cn_fakes["bars"]
        assert registry.get("bars") is not registry.adapters_for("us")[1]
        assert tuple(a.id for a in registry.adapters_for("cn")) == CN_IDS
        with pytest.raises(LookupError, match="未知数据族：fred"):
            registry.get("fred")
    assert registry.get("fred").id == "fred"            # back in the US everything is as before
    assert registry.ids() == tuple(a.id for a in registry.ADAPTERS)


def test_us_adapters_do_not_load_cn_modules(monkeypatch):
    monkeypatch.setattr(registry, "CN_MODULES", ("cn_missing_everywhere",))
    assert registry.ids() == tuple(a.id for a in registry.ADAPTERS)


def test_missing_cn_module_names_the_module(monkeypatch, cn_fakes):
    monkeypatch.setattr(registry, "CN_MODULES", (*registry.CN_MODULES[:-1], "cn_nonexistent_zz", "cn_other_missing_zz"))
    with pytest.raises(ImportError) as exc:
        registry.adapters_for("cn")
    assert "cn_nonexistent_zz" in str(exc.value) and "cn_other_missing_zz" in str(exc.value)
    assert "cn_bars" not in str(exc.value)


def test_unknown_market_code_is_rejected():
    with pytest.raises(ValueError):
        registry.adapters_for("jp")


def test_cn_source_prefers_the_injected_one(monkeypatch):
    injected = object()
    deps = AdapterDeps(transaction=None, sources={"tencent": injected})
    assert adapter_support.cn_source(deps, "tencent") is injected
    module = SimpleNamespace(name="cn_baostock module")
    monkeypatch.setitem(sys.modules, "investment_assistant.data.sources.cn_baostock", module)
    assert adapter_support.cn_source(deps, "baostock") is module                  # not injected -> the module
    assert adapter_support.cn_source(AdapterDeps(transaction=None), "baostock") is module
    assert AdapterDeps(transaction=None).sources is None


def test_macro_family_targets_follow_the_market_series_and_us_fred_is_unchanged():
    with market.use("cn"):
        assert adapter_support.targets(None, "daily", family="macro") == ["CN10Y2Y"]
        assert adapter_support.targets(None, "manual", family="macro") == ["CN10Y2Y"]
        assert adapter_support.targets(None, "manual", family="macro", explicit=["cn10y2y"]) == ["cn10y2y"]
    assert adapter_support.targets(None, "daily", family="fred") == ["BAMLH0A0HYM2", "T10Y2Y"]
    assert adapter_support.targets(None, "manual", family="fred", explicit=["t10y2y"]) == ["t10y2y"]
    assert adapter_support.targets(None, "manual", family="bars", explicit=["aapl"]) == ["AAPL"]


def test_recorded_and_coverage_notes_follow_the_market(cn_fakes):
    assert families.RECORDED == tuple(a.id for a in registry.ADAPTERS)
    assert families.recorded() == families.RECORDED
    assert set(families.coverage_notes()) == set(families.COVERAGE_NOTES)
    with market.use("cn"):
        assert families.recorded() == CN_IDS
        assert families.coverage_notes() == {i: f"{i} note" for i in CN_IDS}
    assert families.FAMILIES is registry.ADAPTERS


def test_family_coverage_universe_branch_uses_the_market_universe_key(cn_fakes, monkeypatch):
    session = date(2026, 11, 12)
    with market.use("cn"):
        members = tuple(f"{600000 + i}.SH" for i in range(300))
        assert families.coverage("universe", ["csi300_main"], {"csi300_main": session}, session=session,
                                 universe_members=members) == {"targets": 300, "covered": 300, "lagging": []}
        # members come from data.universes when not given
        monkeypatch.setitem(sys.modules, "investment_assistant.data.universes",
                            SimpleNamespace(load_members=lambda: SimpleNamespace(tickers=members[:247])))
        assert families.coverage("universe", ["csi300_main"], {"csi300_main": session}, session=session) == {
            "targets": 247, "covered": 247, "lagging": []}
        # a snapshot that was never taken: no members, and the target is lagging
        assert families.coverage("universe", ["csi300_main"], {}, session=session) == {
            "targets": 0, "covered": 0, "lagging": ["csi300_main"]}
        # the US key does not count as the cn universe
        assert families.coverage("universe", ["nasdaq100"], {"nasdaq100": session}, session=session,
                                 universe_members=members)["targets"] == 0


def test_macro_coverage_counts_observations_like_fred(cn_fakes):
    session = date(2026, 11, 12)
    with market.use("cn"):
        # the fake's lagging() is "no observation": an observed series is covered either way
        assert families.coverage("macro", ["CN10Y2Y"], {"CN10Y2Y": date(2026, 11, 1)}, session=session) == {
            "targets": 1, "covered": 1, "lagging": []}
        assert families.coverage("macro", ["CN10Y2Y"], {}, session=session) == {
            "targets": 1, "covered": 0, "lagging": ["CN10Y2Y"]}
    # even a lagging observation is covered for macro (as for fred): observed coverage is independent of staleness
    stale = SimpleNamespace(id="macro", lagging=lambda latest, s: True)
    original = families.get
    families.get = lambda family_id: stale
    try:
        assert families.coverage("macro", ["CN10Y2Y"], {"CN10Y2Y": date(2026, 1, 1)}, session=session) == {
            "targets": 1, "covered": 1, "lagging": ["CN10Y2Y"]}
    finally:
        families.get = original
