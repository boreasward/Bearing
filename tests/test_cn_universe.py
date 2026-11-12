"""A-share CSI 300 main-board universe: constituent parsing, snapshots, the adapter's primary/backup path (no network)."""
import dataclasses
import json
from contextlib import contextmanager
from datetime import UTC, date, datetime
from pathlib import Path

import pytest

import investment_assistant.core.market as market
from investment_assistant.core import constants
from investment_assistant.data import registry, universes
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.data.adapters import cn_universe
from investment_assistant.data.adapters import universe as us_universe
from investment_assistant.data.cn import names, universe_snapshots
from investment_assistant.data.cn.names import NamesStore
from investment_assistant.data.cn.universe_snapshots import CnUniverse, UniverseError, write_snapshot
from investment_assistant.data.fetch_policy import FetchError, Fetched
from investment_assistant.data.sources import cn_csindex

FIXTURE = Path(__file__).parent / "fixtures" / "cn" / "csindex_cons.json"
MAIN_PREFIXES = ("600", "601", "603", "605", "000", "001", "002", "003")
# 2026-11-11 18:00 UTC is 2026-11-12 02:00 in Beijing: the as-of date is the Beijing date, not the UTC one.
NOW = datetime(2026, 11, 11, 18, 0, tzinfo=UTC)
SESSION = date(2026, 11, 12)


def _rows():
    return json.loads(FIXTURE.read_text(encoding="utf-8"))


def _snapshot(as_of, *, tickers=("600089.SH", "000001.SZ")):
    return CnUniverse(name="csi300_main", as_of=as_of, source="csindex", tickers=tuple(tickers),
                      names={"600089.SH": "特变电工"}, dropped={"gem": 1})


class _FakeCsindex:
    def __init__(self, rows):
        self.rows, self.calls = rows, 0

    def fetch_constituents(self, *args, **kwargs):
        self.calls += 1
        return list(self.rows)


class _FakeHs300:
    """baostock's ``query_hs300_stocks`` shape: ``code`` is ``sh.600000`` and the name column is ``code_name``."""

    def __init__(self, csindex_rows):
        self.rows, self.queries = csindex_rows, []

    def query(self, name, **kwargs):
        self.queries.append(name)
        assert name == "query_hs300_stocks"
        return [{"updateDate": "2026-11-09",
                 "code": ("sh." if row["成份券代码"][0] == "6" else "sz.") + row["成份券代码"],
                 "code_name": row["成份券名称"]} for row in self.rows]


class _Boom:
    def fetch_constituents(self, *args, **kwargs):
        raise FetchError("connection reset", kind="network")

    def query(self, name, **kwargs):
        raise FetchError("baostock down", kind="network")


@contextmanager
def _no_db():
    yield None


def _run_universe(monkeypatch, *, sources, directory, backup=False):
    """One ``run_adapter`` call of the universe adapter, snapshots and short names redirected to ``directory``."""
    monkeypatch.setattr(universe_snapshots, "default_directory", lambda: directory)
    monkeypatch.setattr(names, "default_path", lambda: directory / "names.json")
    with market.use("cn"):
        return registry.run_adapter(
            cn_universe.ADAPTER, [market.current().universe], scope="daily", trigger="scheduled", run_id=None,
            session=SESSION, now=NOW, deps=AdapterDeps(transaction=_no_db, sources=sources),
            features={"backup_sources": backup})


def _status(tally):
    return tally.row(trigger="scheduled", run_id=None, session=SESSION, started_at=NOW, finished_at=NOW)["status"]


# ---------------------------------------------------------------- parsing

def test_non_main_board_rows_are_dropped_and_counted():              # M8；Review Focus 5
    with market.use("cn"):
        members, info = cn_csindex.parse_constituents(_rows())
    assert len(members) == 250 and all(t.endswith((".SH", ".SZ")) and t[:3] in MAIN_PREFIXES for t, _ in members)
    assert info["dropped"] == {"gem": 30, "star": 20, "bse": 0, "other": 0, "duplicate": 2}


def test_parse_keeps_the_first_of_a_duplicate_and_counts_bse_and_other():
    rows = [{"成份券代码": "600089", "成份券名称": "特变电工"}, {"成份券代码": "600089", "成份券名称": "重复名"},
            {"成份券代码": 1, "成份券名称": "平安银行"},                 # a spreadsheet may hand the code over as an int
            {"成份券代码": "430047", "成份券名称": "北交所甲"}, {"成份券代码": "831010", "成份券名称": "北交所乙"},
            {"成份券代码": "920001", "成份券名称": "北交所丙"}, {"成份券代码": "", "成份券名称": "空"},
            {"成份券代码": "abc", "成份券名称": "乱码"}, {"成份券代码": "301001", "成份券名称": "创业板"},
            {"成份券代码": "689009", "成份券名称": "科创板"}]
    with market.use("cn"):
        members, info = cn_csindex.parse_constituents(rows)
    assert members == [("600089.SH", "特变电工"), ("000001.SZ", "平安银行")]
    assert info["dropped"] == {"gem": 1, "star": 1, "bse": 3, "other": 2, "duplicate": 1}


def test_parse_constituents_is_independent_of_the_current_market():
    members, info = cn_csindex.parse_constituents(_rows()[:2])      # the US is the current market here
    assert [t for t, _ in members] == ["600001.SH", "600002.SH"] and info["dropped"]["gem"] == 0


def test_baostock_hs300_rows_map_to_the_same_constituents():
    rows = [{"code": "sh.600089", "code_name": "特变电工"}, {"code": "sz.000001", "code_name": "平安银行"},
            {"code": "sz.300750", "code_name": "宁德时代"}]
    assert cn_csindex.baostock_rows(rows) == [{"成份券代码": "600089", "成份券名称": "特变电工"},
                                              {"成份券代码": "000001", "成份券名称": "平安银行"},
                                              {"成份券代码": "300750", "成份券名称": "宁德时代"}]


def test_fetch_constituents_reads_the_file_and_trims_bilingual_headers(monkeypatch):
    import pandas

    seen = {}

    def fake_read_excel(buffer, **kwargs):
        seen.update(kwargs, content=buffer.read())
        return pandas.DataFrame({"日期Date": ["20261112"], "成份券代码Constituent Code": ["600089"],
                                 "成份券名称Constituent Name": ["特变电工"]})

    calls = []

    def fetch(url, **kwargs):
        calls.append((url, kwargs))
        return Fetched(b"xls-bytes", [{"n": 1, "kind": None, "status": 200, "elapsed_ms": 1}], 1)

    monkeypatch.setattr(pandas, "read_excel", fake_read_excel)
    rows = cn_csindex.fetch_constituents(fetch=fetch)
    assert rows == [{"日期": "20261112", "成份券代码": "600089", "成份券名称": "特变电工"}]
    assert seen["engine"] == "xlrd" and seen["dtype"] is str and seen["content"] == b"xls-bytes"
    assert calls[0][0].endswith("/000300cons.xls") and calls[0][1]["target"] == "000300cons.xls"


def test_unreadable_file_is_a_parse_error():
    with pytest.raises(FetchError) as exc:
        cn_csindex.fetch_constituents(fetch=lambda url, **kw: Fetched(b"<html>not a sheet</html>"))
    assert exc.value.kind == "parse"


def test_file_without_the_code_column_is_a_parse_error(monkeypatch):
    import pandas

    monkeypatch.setattr(pandas, "read_excel", lambda *a, **k: pandas.DataFrame({"代码": ["600089"]}))
    with pytest.raises(FetchError) as exc:
        cn_csindex.fetch_constituents(fetch=lambda url, **kw: Fetched(b"x"))
    assert exc.value.kind == "parse"


# ---------------------------------------------------------------- the adapter

def test_adapter_shape():
    adapter = cn_universe.ADAPTER
    assert (adapter.id, adapter.per_ticker, adapter.kind, adapter.lock) == ("universe", False, "manual", False)
    assert [s.id for s in adapter.sources] == ["csindex", "baostock"]
    assert "parse" in adapter.fallback_kinds
    with market.use("cn"):
        assert adapter.targets(None, "daily") == ["csi300_main"]


def test_adapter_stores_a_snapshot_with_today_as_of_and_names(tmp_path, monkeypatch):
    tally = _run_universe(monkeypatch, sources={"csindex": _FakeCsindex(_rows())}, directory=tmp_path)
    snap = universe_snapshots.load_latest(tmp_path)
    assert (snap.name, snap.source, len(snap.tickers), snap.as_of) == ("csi300_main", "csindex", 250, date(2026, 11, 12))
    assert snap.names["600089.SH"] == "特变电工" and NamesStore(tmp_path / "names.json").get("600089.SH") == "特变电工"
    assert snap.dropped == {"gem": 30, "star": 20, "bse": 0, "other": 0, "duplicate": 2}
    assert _status(tally) == "success"
    assert tally.detail["tickers"] == 250 and tally.detail["as_of"] == date(2026, 11, 12)
    record = tally.record_for("csi300_main")
    assert record["rows"] == 0 and record["latest"] == "2026-11-12" and record["source_used"] == "csindex"


def test_garbage_file_is_rejected_and_backup_is_used(tmp_path, monkeypatch):      # Review Focus 5
    # the primary returns 5 main-board codes only: FetchError(parse) and the baostock hs300 backup takes over
    tally = _run_universe(monkeypatch, sources={"csindex": _FakeCsindex(_rows()[:5]), "baostock": _FakeHs300(_rows())},
                          directory=tmp_path, backup=True)
    snap = universe_snapshots.load_latest(tmp_path)
    assert snap.source == "baostock" and len(snap.tickers) == 250
    assert all(t[:3] in MAIN_PREFIXES for t in snap.tickers)
    assert snap.dropped["gem"] == 30 and snap.dropped["star"] == 20
    record = tally.record_for("csi300_main")
    assert record["source_used"] == "baostock" and record["fallback"]["tried"] is True


def test_garbage_file_without_backup_stores_nothing(tmp_path, monkeypatch):
    tally = _run_universe(monkeypatch, sources={"csindex": _FakeCsindex(_rows()[:5]), "baostock": _FakeHs300(_rows())},
                          directory=tmp_path, backup=False)
    assert _status(tally) == "failed" and list(tmp_path.iterdir()) == []


@pytest.mark.parametrize("count, accepted", [(199, False), (200, True), (300, True), (301, False)])
def test_main_board_member_count_must_be_between_200_and_300(tmp_path, monkeypatch, count, accepted):
    unique = {r["成份券代码"]: r for r in _rows() if r["成份券代码"][:3] in MAIN_PREFIXES}
    main = list(unique.values())[:count]
    if len(main) < count:                       # 250 main-board rows in the fixture: pad with unique extra codes
        main += [{"成份券代码": f"603{900 + i}", "成份券名称": f"补{i}"} for i in range(count - len(main))]
    tally = _run_universe(monkeypatch, sources={"csindex": _FakeCsindex(main)}, directory=tmp_path)
    assert (_status(tally) == "success") is accepted


def test_both_sources_failing_keeps_the_last_snapshot_untouched(tmp_path, monkeypatch):
    write_snapshot(_snapshot(date(2026, 11, 11)), directory=tmp_path)
    tally = _run_universe(monkeypatch, sources={"csindex": _Boom(), "baostock": _Boom()}, directory=tmp_path, backup=True)
    row = tally.record_for("csi300_main")
    assert _status(tally) == "failed" and row["ok"] is False and row["error_kind"] == "network"
    assert universe_snapshots.load_latest(tmp_path).as_of == date(2026, 11, 11)
    assert sorted(p.name for p in tmp_path.iterdir()) == ["2026-11-11.json"]


def test_empty_backup_answer_is_a_failure_not_an_empty_universe(tmp_path, monkeypatch):
    class Empty:
        def query(self, name, **kwargs):
            return []

    tally = _run_universe(monkeypatch, sources={"csindex": _Boom(), "baostock": Empty()}, directory=tmp_path, backup=True)
    assert _status(tally) == "failed" and list(tmp_path.iterdir()) == []


def test_latest_reports_the_snapshot_date_up_to_the_cutoff(tmp_path, monkeypatch):
    monkeypatch.setattr(universe_snapshots, "default_directory", lambda: tmp_path)
    cutoff = datetime(2026, 11, 12, 12, 0, tzinfo=UTC)          # 20:00 in Beijing, still 2026-11-12
    with market.use("cn"):
        assert cn_universe.ADAPTER.latest(None, ["csi300_main"], cutoff_at=cutoff) == {}      # no snapshot yet
        write_snapshot(_snapshot(date(2026, 11, 12)), directory=tmp_path)
        assert cn_universe.ADAPTER.latest(None, ["csi300_main"], cutoff_at=cutoff) == {"csi300_main": date(2026, 11, 12)}
        assert cn_universe.ADAPTER.latest(None, ["csi300_main"], cutoff_at=datetime(2026, 11, 11, 12, tzinfo=UTC)) == {}
        assert cn_universe.ADAPTER.latest(None, ["other"], cutoff_at=cutoff) == {}


def test_adapter_lagging_follows_the_stale_days_setting():
    with market.use("cn"):
        assert cn_universe.ADAPTER.lagging(None, SESSION) is True
        assert cn_universe.ADAPTER.lagging(date(2026, 11, 2), SESSION) is False        # 10 days
        assert cn_universe.ADAPTER.lagging(date(2026, 11, 1), SESSION) is True         # 11 days


# ---------------------------------------------------------------- staleness, dispatch, snapshots

def test_stale_snapshot_is_flagged():                                # Review Focus 5
    with market.use("cn"):
        assert universes.is_stale(_snapshot(date(2026, 11, 1)), date(2026, 11, 11)) is False     # 10 天
        assert universes.is_stale(_snapshot(date(2026, 11, 1)), date(2026, 11, 12)) is True      # 11 天


def test_us_staleness_keeps_the_120_day_rule():
    u = us_universe.Universe("t", date(2026, 6, 1), "s", ("AAPL",))
    assert universes.is_stale(u, date(2026, 9, 29)) is False
    assert universes.is_stale(u, date(2026, 9, 30)) is True


def test_load_members_dispatches_by_market(tmp_path, monkeypatch):
    monkeypatch.setattr(universe_snapshots, "default_directory", lambda: tmp_path)
    write_snapshot(_snapshot(date(2026, 11, 12)), directory=tmp_path)
    with market.use("cn"):
        cn = universes.load_members()
    assert (cn.name, cn.as_of, cn.source, cn.tickers) == ("csi300_main", date(2026, 11, 12), "csindex",
                                                         ("600089.SH", "000001.SZ"))
    fake = us_universe.Universe("nasdaq-test", date(2026, 10, 22), "file", ("AAPL", "MSFT"))
    monkeypatch.setattr(us_universe, "load", lambda *a, **k: fake)
    monkeypatch.setattr(universe_snapshots, "load_latest", lambda *a, **k: pytest.fail("the US never reads the snapshots"))
    us = universes.load_members()
    assert (us.name, us.as_of, us.source, us.tickers) == ("nasdaq-test", date(2026, 10, 22), "file", ("AAPL", "MSFT"))


def test_us_universe_literal_follows_the_profile_and_keeps_us_behaviour(monkeypatch):     # _latest 只认档案里的 universe 键
    cutoff = datetime(2026, 11, 1, tzinfo=UTC)
    assert us_universe._latest(None, ["nasdaq100"], cutoff_at=cutoff) == {"nasdaq100": date(2026, 10, 22)}
    assert us_universe._latest(None, ["csi300_main"], cutoff_at=cutoff) == {}
    assert us_universe._latest(None, ["nasdaq100"], cutoff_at=datetime(2026, 10, 21, tzinfo=UTC)) == {}
    renamed = dataclasses.replace(market.US, universe="x_universe")
    monkeypatch.setattr(market, "US", renamed)
    assert us_universe._latest(None, ["x_universe"], cutoff_at=cutoff) == {"x_universe": date(2026, 10, 22)}
    assert us_universe._latest(None, ["nasdaq100"], cutoff_at=cutoff) == {}


def test_load_latest_with_no_snapshot_is_a_universe_error(tmp_path):
    with pytest.raises(UniverseError):
        universe_snapshots.load_latest(tmp_path)
    with pytest.raises(UniverseError):
        universe_snapshots.load_latest(tmp_path / "missing")
    assert issubclass(UniverseError, ValueError)


def test_snapshot_round_trip_overwrite_and_latest_date(tmp_path):
    path = write_snapshot(_snapshot(date(2026, 11, 10)), directory=tmp_path)
    assert path == tmp_path / "2026-11-10.json"
    write_snapshot(_snapshot(date(2026, 11, 12), tickers=("600089.SH",)), directory=tmp_path)
    write_snapshot(_snapshot(date(2026, 11, 11)), directory=tmp_path)
    assert universe_snapshots.load_latest(tmp_path).as_of == date(2026, 11, 12)
    again = write_snapshot(_snapshot(date(2026, 11, 12), tickers=("000001.SZ", "600089.SH")), directory=tmp_path)
    loaded = universe_snapshots.load_latest(tmp_path)
    assert again.name == "2026-11-12.json" and loaded.tickers == ("000001.SZ", "600089.SH")      # same day: overwritten
    assert loaded == dataclasses.replace(_snapshot(date(2026, 11, 12)), tickers=("000001.SZ", "600089.SH"))
    assert sorted(p.name for p in tmp_path.iterdir()) == ["2026-11-10.json", "2026-11-11.json", "2026-11-12.json"]


def test_corrupt_or_empty_latest_snapshot_is_a_universe_error(tmp_path):
    write_snapshot(_snapshot(date(2026, 11, 10)), directory=tmp_path)
    (tmp_path / "2026-11-12.json").write_text("{not json", encoding="utf-8")
    with pytest.raises(UniverseError):
        universe_snapshots.load_latest(tmp_path)
    (tmp_path / "2026-11-12.json").write_text(json.dumps({"name": "x", "as_of": "2026-11-12", "source": "s",
                                                           "tickers": [], "names": {}, "dropped": {}}), encoding="utf-8")
    with pytest.raises(UniverseError):
        universe_snapshots.load_latest(tmp_path)


def test_default_locations_hang_off_cn_workbench_dir(tmp_path, monkeypatch):
    monkeypatch.setattr(constants, "CN_WORKBENCH_DIR", tmp_path)
    assert universe_snapshots.default_directory() == tmp_path / "universe"
    assert names.default_path() == tmp_path / "names.json"
    write_snapshot(_snapshot(date(2026, 11, 12)))
    assert (tmp_path / "universe" / "2026-11-12.json").is_file()
    assert universe_snapshots.load_latest().tickers == ("600089.SH", "000001.SZ")
    assert constants.CN_WORKBENCH_DIR == tmp_path


def test_cn_workbench_dir_is_under_dot_local():
    assert constants.CN_WORKBENCH_DIR.parts[-2:] == (".local", "cn-workbench")
    assert constants.CN_WORKBENCH_DIR.parent.parent == constants.SEC_EVIDENCE_DIR.parents[2]
