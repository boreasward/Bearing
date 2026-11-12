"""v3.4 Task 8: the daily collection follows the market (families and order, universe fallback, names, workers)."""
import logging
from datetime import UTC, date, datetime
from decimal import Decimal

import pytest

import investment_assistant.core.market as market
from investment_assistant.config import AssistantConfig, load_config
from investment_assistant.core import constants
from investment_assistant.data import registry as data_registry
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.data.cn import calendar_check, names, universe_snapshots
from investment_assistant.data.cn.universe_snapshots import CnUniverse
from investment_assistant.data.fetch_policy import FetchError
from investment_assistant.facts import collect as facts_collect
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo

SESSION = date(2026, 11, 12)
NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)  # 北京 19:00
MEMBERS = ("600089.SH", "000001.SZ", "000300.SH", "601318.SH")  # 基准混进成员里：不许在行业 ETF 之后再出现一次


@pytest.fixture(autouse=True)
def _cn_runtime_dir(tmp_path, monkeypatch):
    """Snapshots and the short-name file never touch the repo-local runtime directory."""
    monkeypatch.setattr(constants, "CN_WORKBENCH_DIR", tmp_path / "cn-workbench")


class FakeQuote:
    def __init__(self, answer=None, error=None):
        self.answer, self.error, self.asked = answer or {}, error, []

    def fetch_names(self, tickers):
        self.asked.append(list(tickers))
        if self.error is not None:
            raise self.error
        return {t: self.answer[t] for t in tickers if t in self.answer}


def _deps(quote=None):
    return AdapterDeps(transaction=None, sources={"quote": quote or FakeQuote()})


def _record_run_adapter(monkeypatch, *, universe_members=MEMBERS, fail=()):
    """Replace run_adapter by a recorder; the universe family reports ``universe_members`` the way the real one does
    (through ``observe``), unless it is listed in ``fail``."""
    calls = []

    def fake(adapter, targets, *, scope, trigger, run_id, session, now, deps, features, tally,
             observe=None, whole_call_target=None, workers=1):
        calls.append({"family": adapter.id, "targets": list(targets), "workers": workers, "scope": scope})
        tally.set_targets(targets)
        if adapter.id in fail:
            tally.record("*", RuntimeError("down"))
            return tally
        if adapter.id == "universe" and observe is not None:
            observe(targets[0], "csindex", [{"tickers": list(universe_members)}], None)
        for target in targets:
            tally.ok(target)
        return tally

    monkeypatch.setattr(data_registry, "run_adapter", fake)
    return calls


def _collect_daily(deps=None):
    return facts_collect.collect_daily(
        session=SESSION, now=NOW, run_id="r", trigger="scheduled", cfg=load_config(), deps=deps or _deps()
    )


def test_cn_daily_families_run_in_order_and_bars_head_is_the_benchmark_then_etfs(two_markets_db, monkeypatch):
    calls = _record_run_adapter(monkeypatch)
    with market.use("cn"):
        rows = _collect_daily()
        cfg = load_config()
    assert [c["family"] for c in calls] == [
        "universe", "bars", "earnings", "sector", "macro", "news", "announcements", "fundamentals"
    ]
    bars = next(c for c in calls if c["family"] == "bars")["targets"]
    assert bars[:9] == ["000300.SH", *cfg.v3.sector_etfs] and "000300.SH" not in bars[9:]
    assert len(cfg.v3.sector_etfs) == 8 and set(MEMBERS) - {"000300.SH"} <= set(bars[9:])
    assert next(c for c in calls if c["family"] == "macro")["targets"] == ["CN10Y2Y"]
    assert next(c for c in calls if c["family"] == "universe")["targets"] == ["csi300_main"]
    # the members are wide-family targets for earnings and sector too, minus the benchmark and the ETFs
    sector = next(c for c in calls if c["family"] == "sector")["targets"]
    assert sector == sorted(set(MEMBERS) - {"000300.SH"})
    assert [row["family"] for row in rows] == [c["family"] for c in calls] and len(rows) == 8


def test_us_daily_families_are_unchanged(v3_tx, monkeypatch):
    calls = _record_run_adapter(monkeypatch, universe_members=("AAPL", "MSFT"))
    cfg = AssistantConfig()
    facts_collect.collect_daily(session=date(2026, 11, 4), now=NOW, run_id="r", trigger="scheduled", cfg=cfg)
    assert [c["family"] for c in calls] == list(facts_collect.DAILY_FAMILIES)
    assert [c["family"] for c in calls] == ["universe", "bars", "earnings", "sector", "fred", "news", "sec_filings",
                                            "fundamentals"]
    assert facts_collect.daily_families() == facts_collect.DAILY_FAMILIES
    assert facts_collect.extra_families() == facts_collect.EXTRA_FAMILIES == ("news", "sec_filings", "fundamentals")
    assert next(c for c in calls if c["family"] == "fred")["targets"] == list(market.US.macro_series)
    assert "announcements" not in {c["family"] for c in calls} and "macro" not in {c["family"] for c in calls}
    assert v3_tx.execute("SELECT COUNT(*) FROM data_fetch_runs").fetchone()[0] == 8


def test_universe_failure_falls_back_to_the_last_snapshot_for_wide_targets(two_markets_db, monkeypatch, tmp_path):
    directory = tmp_path / "snapshots"
    monkeypatch.setattr(universe_snapshots, "default_directory", lambda: directory)
    universe_snapshots.write_snapshot(
        CnUniverse("csi300_main", date(2026, 11, 10), "csindex", ("600089.SH", "601318.SH"), {}, {}),
        directory=directory,
    )
    calls = _record_run_adapter(monkeypatch, fail=("universe",))
    with market.use("cn"):
        _collect_daily()
    bars = next(c for c in calls if c["family"] == "bars")["targets"]
    assert {"600089.SH", "601318.SH"} <= set(bars[9:])
    # no snapshot at all: the wide families simply have no members, the run goes on
    for path in directory.iterdir():
        path.unlink()
    calls.clear()
    with market.use("cn"):
        _collect_daily()
    assert next(c for c in calls if c["family"] == "bars")["targets"][9:] == []
    assert [c["family"] for c in calls][-1] == "fundamentals"


def test_collect_extra_uses_the_cn_extra_families(two_markets_db, monkeypatch):
    calls = _record_run_adapter(monkeypatch)
    with market.use("cn"):
        cfg = load_config()
        rows = facts_collect.collect_extra(
            ["600089.SH", "000001.SZ"], session=SESSION, now=NOW, run_id="r", trigger="scheduled", cfg=cfg,
            deps=_deps(),
        )
    assert [(c["family"], c["targets"], c["scope"]) for c in calls] == [
        (family, ["600089.SH", "000001.SZ"], "screen_new_members") for family in ("news", "announcements", "fundamentals")
    ]
    assert {c["family"]: c["workers"] for c in calls} == {
        "news": cfg.v3.collect_workers, "announcements": cfg.v3.collect_workers, "fundamentals": cfg.v3.sec_workers
    }
    assert len(rows) == 3 and all(row["scope"] == "screen_new_members" for row in rows)
    with market.use("cn"):
        assert facts_collect.collect_extra([], session=SESSION, now=NOW, run_id="r", trigger="t",
                                           cfg=load_config(), deps=_deps()) == []


def test_names_are_fetched_for_what_has_none_and_a_failure_is_swallowed(two_markets_db, monkeypatch, caplog):
    _record_run_adapter(monkeypatch)
    with market.use("cn"), __import__("investment_assistant.core.tx", fromlist=["_tx"])._tx() as conn:
        conn.execute("INSERT INTO watchlist_items (ticker, status, thesis, tags) VALUES ('600089.SH', 'active', '', %s)",
                     ([],))
    store = names.NamesStore()
    store.update({"000300.SH": "沪深 300"})  # already known: not asked for again
    quote = FakeQuote({"600089.SH": "特变电工", "510300.SH": "300ETF"})
    with market.use("cn"):
        _collect_daily(_deps(quote))
    asked = quote.asked[0]
    assert "000300.SH" not in asked and "600089.SH" in asked and "510300.SH" in asked and "159995.SZ" in asked
    assert names.NamesStore().get("600089.SH") == "特变电工" and names.NamesStore().get("510300.SH") == "300ETF"
    # the source is down: one warning, the collection still returns its eight rows
    failing = FakeQuote(error=FetchError("quote down", kind="network"))
    with market.use("cn"), caplog.at_level(logging.WARNING, logger=facts_collect.logger.name):
        rows = _collect_daily(_deps(failing))
    assert len(rows) == 8 and failing.asked
    warnings = [r for r in caplog.records if r.levelno == logging.WARNING and "short-name" in r.getMessage()]
    assert len(warnings) == 1


def test_us_collection_never_asks_for_short_names(v3_tx, monkeypatch):
    _record_run_adapter(monkeypatch, universe_members=("AAPL",))

    class Boom:
        def fetch_names(self, tickers):
            raise AssertionError("short names are an A-share thing")

    facts_collect.collect_daily(session=date(2026, 11, 4), now=NOW, run_id="r", trigger="scheduled",
                                cfg=AssistantConfig(), deps=_deps(Boom()))


def test_workers_follow_the_family_groups():
    cfg = AssistantConfig()
    assert facts_collect._workers("announcements", cfg) == cfg.v3.collect_workers
    assert facts_collect._workers("macro", cfg) == cfg.v3.sec_workers
    assert facts_collect._workers("news", cfg) == cfg.v3.collect_workers
    assert facts_collect._workers("fundamentals", cfg) == cfg.v3.sec_workers
    assert facts_collect._workers("universe", cfg) == 1
    assert facts_collect.DAILY_FAMILIES == ("universe", "bars", "earnings", "sector", "fred", "news", "sec_filings",
                                            "fundamentals")  # the module constants keep the US values


def test_calendar_sentences_are_the_cross_check_in_cn_and_empty_in_the_us(monkeypatch):
    seen = []
    monkeypatch.setattr(calendar_check, "check", lambda now: seen.append(now) or ["核对一句"])
    assert facts_collect.calendar_sentences(NOW) == []
    with market.use("cn"):
        assert facts_collect.calendar_sentences(NOW) == ["核对一句"]
    assert seen == [NOW]


def test_a_names_store_oserror_never_crashes_the_collection(two_markets_db, monkeypatch, caplog):
    _record_run_adapter(monkeypatch)

    def broken(self):
        raise OSError("disk full")

    monkeypatch.setattr(names.NamesStore, "all", broken)
    with market.use("cn"), caplog.at_level(logging.WARNING, logger=facts_collect.logger.name):
        rows = _collect_daily()
    assert len(rows) == 8
    warnings = [r for r in caplog.records if r.levelno == logging.WARNING and "short-name" in r.getMessage()]
    assert len(warnings) == 1 and "disk full" in warnings[0].getMessage()
