"""A-share industry groups: the Shenwan names file, table parsing, the sector adapter and its baostock backup (no network)."""
import json
import threading
from contextlib import contextmanager
from datetime import UTC, date, datetime, timedelta
from pathlib import Path

import pytest
from psycopg.rows import dict_row

import investment_assistant.core.market as market
from investment_assistant.config import MARKET_DEFAULTS
from investment_assistant.data import registry, repo
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.data.adapters import cn_sector
from investment_assistant.data.fetch_policy import FetchError, FetchPolicy, Fetched
from investment_assistant.data.sources import cn_sw

ROOT = Path(__file__).resolve().parents[1]
FIXTURE = Path(__file__).parent / "fixtures" / "cn" / "sw_table.json"
NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)
SESSION = date(2026, 11, 12)
NAMES = {"prefix_length": 2, "level1_by_prefix": {"63": "电力设备", "48": "银行", "28": "汽车", "34": "食品饮料",
                                                  "73": "通信", "24": "有色金属", "27": "电子"}}


def _rows():
    return json.loads(FIXTURE.read_text(encoding="utf-8"))


def test_sw_names_file_has_the_six_tech_growth_names_and_31_level1_entries():
    data = json.loads((ROOT / "config/cn/sw_industry_names.json").read_text(encoding="utf-8"))
    values = set(data["level1_by_prefix"].values())
    assert data["checked_on"] and len(values) == 31 and set(MARKET_DEFAULTS["cn"]["v3"]["tech_growth"]) <= values
    assert len(data["level1_by_prefix"]) == 31 and data["source"]
    assert {len(k) for k in data["level1_by_prefix"]} == {data["prefix_length"]}
    assert {"电子", "计算机", "通信", "电力设备", "医药生物", "国防军工", "非银金融"} <= values


def test_parse_sw_table_maps_stock_to_level1_by_code_prefix():
    table = cn_sw.parse_sw_table(_rows(), NAMES)
    assert table == {"600089.SH": ("630205", "电力设备"), "000001.SZ": ("480101", "银行"),
                     "002594.SZ": ("280101", "汽车"), "600519.SH": ("340501", "食品饮料"),
                     "000063.SZ": ("730101", "通信"), "601899.SH": ("240201", "有色金属"),
                     "600584.SH": ("270301", "电子")}
    # not kept: gem / star codes, an unknown prefix (600000), an empty code (600036), the footnote row; the row with the latest 计入日期 wins


def test_parse_sw_table_honours_a_configurable_prefix_length():
    names = {"prefix_length": 4, "level1_by_prefix": {"6302": "电力设备", "2701": "电子"}}
    assert cn_sw.parse_sw_table(_rows(), names) == {"600089.SH": ("630205", "电力设备")}
    assert cn_sw.parse_sw_table(_rows(), {"level1_by_prefix": {"63": "电力设备"}}) == {"600089.SH": ("630205", "电力设备")}


def test_load_names_reads_the_shipped_file():
    names = cn_sw.load_names()
    assert names["level1_by_prefix"]["27"] == "电子" and names["prefix_length"] == 2


def _fetcher(calls, content=b"xls"):
    def fetch(url, **kwargs):
        calls.append((url, kwargs))
        return Fetched(content, [{"n": 1, "kind": None, "status": 200, "elapsed_ms": 1}], 1)
    return fetch


@pytest.fixture()
def sw(monkeypatch):
    monkeypatch.setattr(cn_sw, "_CACHE", {})
    monkeypatch.setattr(cn_sw, "_read_table", lambda content: _rows())
    monkeypatch.setattr(cn_sw, "load_names", lambda *a, **k: NAMES)
    return cn_sw


def test_sw_table_is_downloaded_once_per_day_across_tickers(sw):
    calls = []
    fetch = _fetcher(calls)
    first = sw.fetch_sw_table(today=date(2026, 11, 12), fetch=fetch)
    again = sw.fetch_sw_table(today=date(2026, 11, 12), fetch=fetch)
    assert first is again and len(calls) == 1 and first["600089.SH"] == ("630205", "电力设备")
    sw.fetch_sw_table(today=date(2026, 11, 13), fetch=fetch)
    assert len(calls) == 2


def test_concurrent_callers_share_one_download(sw):
    calls = []
    gate = threading.Event()

    def fetch(url, **kwargs):
        calls.append(url)
        gate.wait(0.2)
        return Fetched(b"xls")

    out = []
    threads = [threading.Thread(target=lambda: out.append(sw.fetch_sw_table(today=date(2026, 11, 12), fetch=fetch)))
               for _ in range(8)]
    [t.start() for t in threads]
    [t.join() for t in threads]
    assert len(calls) == 1 and len(out) == 8 and all(o is out[0] for o in out)


def test_download_relaxes_certificate_checks_for_the_one_host_only(sw):
    calls = []
    sw.fetch_sw_table(today=date(2026, 11, 12), fetch=_fetcher(calls))
    url, kwargs = calls[0]
    assert url.startswith("https://www.swsresearch.com/")
    session = kwargs["session_factory"](FetchPolicy())
    assert session.verify is False
    from investment_assistant.data.fetch_policy import policy_session
    assert policy_session(FetchPolicy()).verify is not False          # every other source keeps verification


def test_failed_download_is_remembered_briefly_not_retried_per_ticker(sw, monkeypatch):
    clock = [1000.0]
    monkeypatch.setattr(cn_sw, "_monotonic", lambda: clock[0])
    attempts = []

    def fetch(url, **kwargs):
        attempts.append(url)
        raise FetchError("tls", kind="network", attempts=[{"n": 1, "kind": "network", "status": None, "elapsed_ms": 1}])

    for _ in range(3):
        with pytest.raises(FetchError) as exc:
            sw.fetch_sw_table(today=date(2026, 11, 12), fetch=fetch)
        assert exc.value.kind == "network"
    assert len(attempts) == 1
    clock[0] += 601
    with pytest.raises(FetchError):
        sw.fetch_sw_table(today=date(2026, 11, 12), fetch=fetch)
    assert len(attempts) == 2


def test_table_with_nothing_mappable_is_a_parse_error(sw, monkeypatch):
    monkeypatch.setattr(cn_sw, "_read_table", lambda content: [{"股票代码": "600089", "行业代码": "990101"}])
    with pytest.raises(FetchError) as exc:
        sw.fetch_sw_table(today=date(2026, 11, 12), fetch=_fetcher([]))
    assert exc.value.kind == "parse"


def test_unreadable_workbook_is_a_parse_error(monkeypatch):
    monkeypatch.setattr(cn_sw, "_CACHE", {})
    with pytest.raises(FetchError) as exc:
        cn_sw.fetch_sw_table(today=date(2026, 11, 12), fetch=_fetcher([], b"<html>no</html>"))
    assert exc.value.kind == "parse"


# ---------------------------------------------------------------- the adapter

class _FakeSw:
    def __init__(self, table):
        self.table, self.days = table, []

    def fetch_sw_table(self, *, today, fetch=None):
        self.days.append(today)
        return self.table


class _FakeBaostock:
    def __init__(self, rows):
        self.rows, self.calls = rows, []

    def query(self, name, **kwargs):
        self.calls.append((name, kwargs))
        return self.rows


def _run(conn, sources, *, ticker="600089.SH", now=NOW, backup=False):
    @contextmanager
    def tx():
        yield conn

    with market.use("cn"):
        return registry.run_adapter(cn_sector.ADAPTER, [ticker], scope="daily", trigger="scheduled", run_id=None,
                                    session=SESSION, now=now, deps=AdapterDeps(transaction=tx, sources=sources),
                                    features={"backup_sources": backup})


def _stored(conn, ticker="600089.SH"):
    return conn.cursor(row_factory=dict_row).execute('SELECT ticker, sic, sic_description, "group", source FROM sector_classifications '
                        "WHERE ticker = %s ORDER BY id", (ticker,)).fetchall()


def test_adapter_shape():
    adapter = cn_sector.ADAPTER
    assert (adapter.id, adapter.per_ticker) == ("sector", True)
    assert [s.id for s in adapter.sources] == ["sw", "baostock"]


def test_sw_source_row_shape_and_missing_target():
    deps = AdapterDeps(transaction=None, sources={"sw": _FakeSw({"600089.SH": ("630205", "电力设备")})})
    with market.use("cn"):
        rows = cn_sector._fetch_sw("600089.SH", session=SESSION, start=None, end=None, deps=deps, now=NOW)
        assert rows == [{"sic": "630205", "sic_description": "电力设备", "group": "电力设备", "source": "sw"}]
        with pytest.raises(FetchError) as exc:
            cn_sector._fetch_sw("000001.SZ", session=SESSION, start=None, end=None, deps=deps, now=NOW)
    assert exc.value.kind == "empty" and deps.sources["sw"].days == [SESSION, SESSION]


def test_sw_day_is_the_beijing_day():
    deps = AdapterDeps(transaction=None, sources={"sw": _FakeSw({"600089.SH": ("630205", "电力设备")})})
    late = datetime(2026, 11, 11, 18, 0, tzinfo=UTC)          # 02:00 on the 12th in Beijing
    with market.use("cn"):
        cn_sector._fetch_sw("600089.SH", session=SESSION, start=None, end=None, deps=deps, now=late)
    assert deps.sources["sw"].days == [date(2026, 11, 12)]


def test_baostock_source_row_shape():
    row = {"updateDate": "2026-11-01", "code": "sh.600089", "code_name": "特变电工",
           "industry": "C38电气机械和器材制造业", "industryClassification": "证监会行业分类"}
    bs = _FakeBaostock([row])
    deps = AdapterDeps(transaction=None, sources={"baostock": bs})
    rows = cn_sector._fetch_baostock("600089.SH", session=SESSION, start=None, end=None, deps=deps, now=NOW)
    assert rows == [{"sic": "C38", "sic_description": "电气机械和器材制造业", "group": "电气机械和器材制造业", "source": "baostock"}]
    assert bs.calls == [("query_stock_industry", {"code": "sh.600089"})]
    assert cn_sector._fetch_baostock("000001.SZ", session=SESSION, start=None, end=None, deps=deps, now=NOW)
    assert bs.calls[-1][1] == {"code": "sz.000001"}


@pytest.mark.parametrize("rows", [[], [{"code": "sh.600089", "industry": ""}]])
def test_baostock_without_an_industry_is_empty(rows):
    deps = AdapterDeps(transaction=None, sources={"baostock": _FakeBaostock(rows)})
    with pytest.raises(FetchError) as exc:
        cn_sector._fetch_baostock("600089.SH", session=SESSION, start=None, end=None, deps=deps, now=NOW)
    assert exc.value.kind == "empty"


def test_sector_adapter_stores_group_and_is_idempotent(v3_db):
    sources = {"sw": _FakeSw({"600089.SH": ("630205", "电力设备")})}
    first = _run(v3_db, sources)
    assert first.record_for("600089.SH")["rows"] == 1
    assert _stored(v3_db) == [{"ticker": "600089.SH", "sic": "630205", "sic_description": "电力设备",
                               "group": "电力设备", "source": "sw"}]
    second = _run(v3_db, sources, now=NOW + timedelta(hours=1))
    assert second.record_for("600089.SH")["rows"] == 0 and len(_stored(v3_db)) == 1       # same answer: nothing appended
    changed = {"sw": _FakeSw({"600089.SH": ("270101", "电子")})}
    _run(v3_db, changed, now=NOW + timedelta(days=1))
    assert [r["group"] for r in _stored(v3_db)] == ["电力设备", "电子"]                     # answer changed: appended
    latest = repo.latest_sectors(v3_db, ["600089.SH"], cutoff_at=NOW + timedelta(days=2))
    assert latest["600089.SH"]["group"] == "电子"


def test_sector_falls_back_to_baostock_when_sw_lacks_the_ticker(v3_db):
    sources = {"sw": _FakeSw({"000001.SZ": ("480101", "银行")}),
               "baostock": _FakeBaostock([{"code": "sh.600089", "code_name": "特变电工",
                                           "industry": "C38电气机械和器材制造业"}])}
    tally = _run(v3_db, sources, backup=True)
    record = tally.record_for("600089.SH")
    assert record["ok"] is True and record["source_used"] == "baostock" and record["fallback"]["tried"] is True
    rows = _stored(v3_db)
    assert rows[0]["group"] == "电气机械和器材制造业" and rows[0]["source"] == "baostock"
    assert "电力设备" not in {r["group"] for r in rows}            # a CSRC name never hits the tech-growth list (spec §7.1)


def test_missing_in_sw_without_backup_is_a_failure(v3_db):
    tally = _run(v3_db, {"sw": _FakeSw({})}, backup=False)
    record = tally.record_for("600089.SH")
    assert record["ok"] is False and record["error_kind"] == "empty" and _stored(v3_db) == []


def test_sector_latest_reports_the_stored_answer_time(v3_db):
    _run(v3_db, {"sw": _FakeSw({"600089.SH": ("630205", "电力设备")})})
    got = cn_sector.ADAPTER.latest(v3_db, ["600089.SH", "000001.SZ"], cutoff_at=NOW + timedelta(hours=1))
    assert set(got) == {"600089.SH"} and got["600089.SH"] == NOW


def test_sw_parse_error_switches_to_the_baostock_backup(v3_db):
    class BrokenSw:
        def fetch_sw_table(self, *, today, fetch=None):
            raise FetchError("Shenwan table cannot be read: ValueError", kind="parse")

    assert "parse" in cn_sector.ADAPTER.fallback_kinds
    sources = {"sw": BrokenSw(), "baostock": _FakeBaostock([{"code": "sh.600089", "industry": "C38电气机械和器材制造业"}])}
    tally = _run(v3_db, sources, backup=True)
    record = tally.record_for("600089.SH")
    assert record["ok"] is True and record["source_used"] == "baostock" and record["fallback"]["tried"] is True
    assert _stored(v3_db)[0]["group"] == "电气机械和器材制造业" and _stored(v3_db)[0]["source"] == "baostock"
    # without the backup switch the parse error stays a failure
    assert _run(v3_db, {"sw": BrokenSw()}, ticker="000001.SZ", backup=False).record_for("000001.SZ")["error_kind"] == "parse"


def test_unverified_session_and_its_warning_stay_inside_the_sw_download(sw):
    import warnings

    from urllib3.exceptions import InsecureRequestWarning

    from investment_assistant.data.fetch_policy import policy_session

    def fetch(url, **kwargs):
        warnings.warn("unverified", InsecureRequestWarning)         # what the real request would emit
        return Fetched(b"xls")

    before = list(warnings.filters)
    with warnings.catch_warnings(record=True) as caught:
        warnings.simplefilter("always")
        sw.fetch_sw_table(today=date(2026, 11, 12), fetch=fetch)
        assert caught == []                                          # silenced inside the download
        warnings.warn("elsewhere", InsecureRequestWarning)
        assert len(caught) == 1                                      # not silenced afterwards, nor at import time
    assert warnings.filters == before
    assert policy_session(FetchPolicy()).verify is True              # default sessions keep verification
    assert sw._relaxed_session(FetchPolicy()).verify is False
    assert policy_session(FetchPolicy()).verify is True              # and the relaxed one did not leak into them
