"""v3.4 Task 5: the A-share bars adapter through ``registry.run_adapter`` (v3_db, injected sources, no network)."""
from __future__ import annotations

import json
from contextlib import contextmanager
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D
from pathlib import Path
from types import SimpleNamespace

import pytest

import investment_assistant.core.market as market
from investment_assistant.data import registry, repo
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.data.adapters import cn_bars
from investment_assistant.data.cn.basis import SplitEvent
from investment_assistant.data.fetch_policy import FetchError
from investment_assistant.data.sources import cn_tencent

SESSION = date(2026, 11, 12)
BYD_SESSION = date(2025, 8, 1)                                # the fetch window (420 days back) must contain the BYD ex-date
NOW = datetime(2026, 11, 12, 11, 30, tzinfo=UTC)             # 19:30 in Beijing
LATER = NOW + timedelta(days=1)
FAR = datetime(2100, 1, 1, tzinfo=UTC)
EVENT = SplitEvent(date(2025, 7, 29), D("3.0"), D("0.3"))     # BYD 10 bonus 8 convert 12, 0.3 cash per share
KLINE = (Path(__file__).parent / "fixtures" / "cn" / "tencent_kline.json").read_bytes()


@pytest.fixture(autouse=True)
def _forget_failed_adjustments():
    cn_bars.clear_failed_adjustments()
    yield
    cn_bars.clear_failed_adjustments()


# ---------------------------------------------------------------- fixtures and fakes

def _bar(day, close, volume=1_000_000):
    close = D(str(close))
    return {"price_date": day, "open": close - D("0.1"), "high": close + D("0.2"), "low": close - D("0.2"),
            "close": close, "volume": volume}


def _meta(day, close, prev, trading=True):
    """A baostock raw row (unadjusted); a suspended day keeps only the previous close."""
    if not trading:
        return {"price_date": day, "open": None, "high": None, "low": None, "close": None, "volume": None,
                "prev_close": D(str(prev)), "trading": False}
    return {**_bar(day, close), "prev_close": D(str(prev)), "trading": True}


_BYD = [_bar(date(2025, 7, 28), 360, 1_000_000), _bar(date(2025, 7, 29), 120, 3_000_000)]       # raw: before the split basis
_BYD_META = [_meta(date(2025, 7, 28), 360, 355), _meta(date(2025, 7, 29), 120, "119.9")]
_BYD_FORE = {date(2025, 7, 28): D("119.5"), date(2025, 7, 29): D("120")}
_STOCK = [_bar(date(2026, 11, 9), "30.20"), _bar(date(2026, 11, 11), "30.50"), _bar(date(2026, 11, 12), "30.20")]
_STOCK_META = [_meta(date(2026, 11, 9), "30.20", "30.00"), _meta(date(2026, 11, 11), "30.50", "30.20"),
               _meta(date(2026, 11, 12), "30.20", "30.50")]
_STOCK_FORE = {r["price_date"]: r["close"] for r in _STOCK}


def _value(item):
    if isinstance(item, Exception):
        raise item
    return item


def _sources(*, tencent=_STOCK, events=(), fore=_STOCK_FORE, raw_meta=_STOCK_META, index=None, suspended=None,
             calls=None):
    """Injected source objects; an exception as a value is raised when that function is called."""
    calls = calls if calls is not None else []

    def note(name):
        calls.append(name)

    def fetch_bars(ticker, *, start, end, **kw):
        note("tencent")
        return list(_value(tencent))

    def fetch_events(ticker, *, start, end, **kw):
        note("events")
        return list(_value(events))

    def fetch_fore_close(ticker, *, start, end, **kw):
        note("fore")
        return dict(_value(fore))

    def fetch_raw(ticker, *, start, end, **kw):
        note("raw")
        return list(_value(raw_meta))

    def fetch_index_bars(ticker, *, start, end, **kw):
        note("index")
        return list(_value(index))

    def fetch_suspended_days(*, start, end, **kw):
        note("eastmoney")
        return _value(suspended)

    return {"tencent": SimpleNamespace(fetch_bars=fetch_bars),
            "baostock": SimpleNamespace(fetch_events=fetch_events, fetch_fore_close=fetch_fore_close, fetch_raw=fetch_raw),
            "index": SimpleNamespace(fetch_index_bars=fetch_index_bars),
            "eastmoney": SimpleNamespace(fetch_suspended_days=fetch_suspended_days)}


def _run(conn, ticker, *, sources, now=NOW, session=SESSION, features=None, seen=None):
    @contextmanager
    def transaction():
        yield conn

    deps = AdapterDeps(transaction=transaction, sources=sources, sleep=lambda seconds: None)
    seen = seen if seen is not None else {}
    with market.use("cn"):
        return registry.run_adapter(
            cn_bars.ADAPTER, [ticker], scope="daily", trigger="scheduled", run_id=None, session=session, now=now,
            deps=deps, features={"backup_sources": True} if features is None else features,
            observe=lambda target, source, rows, result: seen.update({target: (source, rows, result)}))


def _record(tally, ticker):
    return tally.record_for(ticker)


def _inserted(tally, ticker):
    return _record(tally, ticker)["rows"]


def _status(tally):
    return tally.row(trigger="scheduled", run_id=None, session=SESSION, started_at=NOW, finished_at=NOW)["status"]


def _bars(conn, ticker, end, cutoff=FAR):
    return {b["price_date"]: b for b in repo.read_bars(conn, ticker, end, cutoff_at=cutoff)}


def _source_of(conn, ticker):
    return {row[0] for row in conn.execute("SELECT source FROM price_bars WHERE ticker = %s", (ticker,)).fetchall()}


def _revisions(conn, ticker, day):
    return [(rev, close) for rev, close in conn.execute(
        "SELECT revision, close FROM price_bars WHERE ticker = %s AND price_date = %s ORDER BY revision", (ticker, day)).fetchall()]


def _revision_counts_never_decrease(conn):
    """Per (ticker, date) the revisions are exactly 1..n: nothing was rewritten or removed."""
    rows = conn.execute("SELECT ticker, price_date, array_agg(revision ORDER BY revision) FROM price_bars GROUP BY 1, 2").fetchall()
    return all(revs == list(range(1, len(revs) + 1)) for _, _, revs in rows)


def _bar_count(conn, ticker):
    return conn.execute("SELECT count(*) FROM price_bars WHERE ticker = %s", (ticker,)).fetchone()[0]


# ---------------------------------------------------------------- ticker kinds and the adapter's shape

def test_ticker_kind_separates_index_stock_and_etf():
    with market.use("cn"):
        assert cn_bars.ticker_kind("000300.SH") == "index"
        assert [cn_bars.ticker_kind(t) for t in ("600089.SH", "002594.SZ")] == ["stock", "stock"]
        assert [cn_bars.ticker_kind(t) for t in ("510300.SH", "159995.SZ", "300750.SZ")] == ["etf", "etf", "etf"]


def test_adapter_shape():
    adapter = cn_bars.ADAPTER
    assert (adapter.id, adapter.table, adapter.per_ticker) == ("bars", "price_bars", True)
    assert [s.id for s in adapter.sources] == ["tencent", "baostock"]
    assert adapter.coverage_note == "覆盖 = 目标中最新日线等于最近已收盘交易日的数量；停牌的交易日不算缺。"


# ---------------------------------------------------------------- stock rows

def test_stock_rows_are_converted_and_stored_with_extras(v3_db):
    conn = v3_db
    tally = _run(conn, "002594.SZ", sources=_sources(tencent=_BYD, events=[EVENT], fore=_BYD_FORE, raw_meta=_BYD_META), session=BYD_SESSION)
    bars = _bars(conn, "002594.SZ", date(2025, 7, 29))
    assert (bars[date(2025, 7, 28)]["close"], bars[date(2025, 7, 29)]["close"], bars[date(2025, 7, 29)]["split_factor"]) == (120.0, 120.0, 3.0)    # M7
    assert bars[date(2025, 7, 28)]["volume"] == 3_000_000 and bars[date(2025, 7, 29)]["volume"] == 3_000_000        # volume the other way
    assert (bars[date(2025, 7, 28)]["adj_close"], bars[date(2025, 7, 29)]["adj_close"]) == (119.5, 120.0)
    extras = repo.read_bar_extras(conn, "002594.SZ", date(2025, 7, 29), cutoff_at=FAR)
    assert extras[date(2025, 7, 29)] == {"prev_close": 119.9, "cash_dividend": 0.1}
    assert extras[date(2025, 7, 28)]["prev_close"] == pytest.approx(355 / 3, abs=1e-6) and extras[date(2025, 7, 28)]["cash_dividend"] is None
    assert _source_of(conn, "002594.SZ") == {"tencent"} and _status(tally) == "success"
    assert _record(tally, "002594.SZ")["source_used"] == "tencent" and _inserted(tally, "002594.SZ") == 2


def test_every_row_carries_prev_close_when_baostock_has_it(v3_db):
    conn = v3_db
    _run(conn, "600089.SH", sources=_sources())
    extras = repo.read_bar_extras(conn, "600089.SH", SESSION, cutoff_at=FAR)
    assert {day: e["prev_close"] for day, e in extras.items()} == {
        date(2026, 11, 9): 30.0, date(2026, 11, 11): 30.2, date(2026, 11, 12): 30.5}


def test_volume_is_in_shares_not_lots(v3_db):
    conn = v3_db
    real_tencent = SimpleNamespace(fetch_bars=lambda ticker, *, start, end: cn_tencent.fetch_bars(
        ticker, start=start, end=end, fetch=lambda url, **kw: KLINE))        # the fixture row says 123456 lots
    sources = _sources(raw_meta=[])
    sources["tencent"] = real_tencent
    _run(conn, "600089.SH", sources=sources)
    assert _bars(conn, "600089.SH", SESSION)[date(2026, 11, 11)]["volume"] == 12_345_600


def test_refetch_without_events_appends_no_revision(v3_db):          # Review Focus 2
    conn = v3_db
    sources = _sources()
    _run(conn, "600089.SH", sources=sources)
    second = _run(conn, "600089.SH", sources=sources, now=LATER)
    assert _inserted(second, "600089.SH") == 0 and _record(second, "600089.SH")["ok"] is True
    assert _bar_count(conn, "600089.SH") == 3 and _revision_counts_never_decrease(conn)


def test_event_discovered_later_rebases_history_with_new_revisions(v3_db):
    conn = v3_db
    _run(conn, "002594.SZ", sources=_sources(tencent=_BYD, events=[], fore=_BYD_FORE, raw_meta=_BYD_META), session=BYD_SESSION)        # 07-28 closes at 360
    assert _revisions(conn, "002594.SZ", date(2025, 7, 28)) == [(1, D("360"))]
    again = _run(conn, "002594.SZ", sources=_sources(tencent=_BYD, events=[EVENT], fore=_BYD_FORE, raw_meta=_BYD_META), now=LATER, session=BYD_SESSION)
    assert _revisions(conn, "002594.SZ", date(2025, 7, 28)) == [(1, D("360")), (2, D("120"))]     # appended, nothing rewritten
    assert _revisions(conn, "002594.SZ", date(2025, 7, 29))[-1][1] == D("120") and _inserted(again, "002594.SZ") == 2
    assert _revision_counts_never_decrease(conn)
    old_view = _bars(conn, "002594.SZ", date(2025, 7, 29), cutoff=NOW + timedelta(hours=1))      # what was known before the event
    assert old_view[date(2025, 7, 28)]["close"] == 360.0


def test_last_bar_older_than_session_is_not_relabelled(v3_db):        # Review Focus 1
    conn = v3_db
    bars = [_bar(date(2026, 11, 10), "30.00"), _bar(date(2026, 11, 11), "30.50"), _bar(date(2026, 11, 13), "99.00")]
    tally = _run(conn, "600089.SH", session=SESSION, sources=_sources(tencent=bars, fore={r["price_date"]: D("30") for r in bars},
                                                                      raw_meta=[]))
    assert repo.latest_bar_dates(conn, ["600089.SH"], cutoff_at=FAR) == {"600089.SH": date(2026, 11, 11)}
    assert _status(tally) == "success" and _record(tally, "600089.SH")["latest"] == "2026-11-11"     # the 11-13 row is beyond the session


def test_empty_tencent_answer_is_an_empty_failure(v3_db):
    tally = _run(v3_db, "600089.SH", sources=_sources(tencent=[]), features={})
    assert _record(tally, "600089.SH")["error_kind"] == "empty" and _bar_count(v3_db, "600089.SH") == 0


# ---------------------------------------------------------------- backup source and the required adjustments

def test_primary_failure_falls_back_to_baostock_and_records_the_vendor(v3_db):
    conn = v3_db
    seen = {}
    sources = _sources(tencent=FetchError("连接失败", kind="network"), raw_meta=[*_STOCK_META, _meta(date(2026, 11, 10), 0, "30.20", trading=False)])
    tally = _run(conn, "600089.SH", sources=sources, seen=seen)
    record = _record(tally, "600089.SH")
    assert record["ok"] and record["source_used"] == "baostock" and record["fallback"]["tried"] is True
    assert _source_of(conn, "600089.SH") == {"baostock"} and seen["600089.SH"][1].facts["vendor"] == "baostock"
    assert set(_bars(conn, "600089.SH", SESSION)) == {date(2026, 11, 9), date(2026, 11, 11), date(2026, 11, 12)}   # no bar for the halt
    assert repo.suspended_days(conn, "600089.SH", since=date(2026, 11, 1), until=SESSION, cutoff_at=FAR) == {date(2026, 11, 10)}
    assert repo.read_bar_extras(conn, "600089.SH", SESSION, cutoff_at=FAR)[date(2026, 11, 11)]["prev_close"] == 30.2


def test_backup_needs_the_feature_flag_and_a_switchable_failure(v3_db):
    flagless = _run(v3_db, "600089.SH", sources=_sources(tencent=FetchError("连接失败", kind="network")), features={})
    assert _record(flagless, "600089.SH")["ok"] is False and _bar_count(v3_db, "600089.SH") == 0
    parse = _run(v3_db, "600089.SH", sources=_sources(tencent=FetchError("乱码", kind="parse")))
    assert _record(parse, "600089.SH")["ok"] is False and _record(parse, "600089.SH")["fallback"]["tried"] is False


def test_events_unavailable_fails_the_stock_and_stores_nothing(v3_db):
    conn = v3_db
    calls = []
    tally = _run(conn, "002594.SZ", sources=_sources(events=FetchError("连接失败", kind="network"), calls=calls))
    assert "复权事件取不到" in _record(tally, "002594.SZ")["reason"] and _bar_count(conn, "002594.SZ") == 0
    assert _record(tally, "002594.SZ")["error_kind"] == "network" and "tencent" not in calls       # the adjustments come first
    assert _status(tally) == "failed"


def test_fore_close_unavailable_fails_the_stock_too(v3_db):
    for fore in (FetchError("超时", kind="timeout"), {}):
        tally = _run(v3_db, "600089.SH", sources=_sources(fore=fore))
        assert "复权事件取不到" in _record(tally, "600089.SH")["reason"] and _bar_count(v3_db, "600089.SH") == 0


def test_backup_also_needs_the_adjustments_and_the_raw_rows(v3_db):
    both = _run(v3_db, "600089.SH", sources=_sources(tencent=FetchError("连接失败", kind="network"), raw_meta=FetchError("断开", kind="network")))
    assert _record(both, "600089.SH")["ok"] is False and _bar_count(v3_db, "600089.SH") == 0


# ---------------------------------------------------------------- suspensions

def test_suspended_day_is_recorded_and_not_counted_as_missing(v3_db):
    conn = v3_db
    seen = {}
    meta = [_meta(date(2026, 11, 9), "30.20", "30.00"), _meta(date(2026, 11, 10), 0, "30.20", trading=False),
            _meta(date(2026, 11, 11), "30.50", "30.20"), _meta(date(2026, 11, 12), "30.20", "30.50")]
    tencent = [_bar(date(2026, 11, 11), "30.50"), _bar(date(2026, 11, 12), "30.20")]       # no row for 11-09 either
    _run(conn, "600089.SH", sources=_sources(tencent=tencent, fore={d: D("30") for d in (date(2026, 11, 11), date(2026, 11, 12))}, raw_meta=meta), seen=seen)
    assert repo.suspended_days(conn, "600089.SH", since=date(2026, 11, 1), until=SESSION, cutoff_at=FAR) == {date(2026, 11, 10)}
    facts = seen["600089.SH"][1].facts
    assert (facts["suspended"], facts["suspension_check"]) == ([date(2026, 11, 10)], "ok")
    assert facts["skipped"] == [date(2026, 11, 9)]            # baostock says it traded, Tencent has no row: a gap, not a halt
    assert conn.execute("SELECT source FROM suspensions WHERE ticker = '600089.SH'").fetchall() == [("baostock",)]


def test_baostock_status_failure_uses_the_eastmoney_suspension_table(v3_db):
    conn = v3_db
    seen = {}
    sources = _sources(raw_meta=FetchError("baostock 断开", kind="network"), suspended={"600089.SH": {date(2026, 11, 10)}, "000001.SZ": {date(2026, 11, 9)}})
    tally = _run(conn, "600089.SH", sources=sources, seen=seen)
    assert _record(tally, "600089.SH")["ok"] is True
    assert set(_bars(conn, "600089.SH", SESSION)) == {r["price_date"] for r in _STOCK}                # bars still stored
    assert all(e["prev_close"] is None for e in repo.read_bar_extras(conn, "600089.SH", SESSION, cutoff_at=FAR).values())
    assert repo.suspended_days(conn, "600089.SH", since=date(2026, 11, 1), until=SESSION, cutoff_at=FAR) == {date(2026, 11, 10)}
    facts = seen["600089.SH"][1].facts
    assert (facts["suspension_check"], facts["suspended"]) == ("eastmoney", [date(2026, 11, 10)])
    assert conn.execute("SELECT source FROM suspensions WHERE ticker = '600089.SH'").fetchall() == [("eastmoney",)]


def test_eastmoney_table_without_the_ticker_means_no_halts(v3_db):
    seen = {}
    _run(v3_db, "600089.SH", sources=_sources(raw_meta=FetchError("断开", kind="network"), suspended={}), seen=seen)
    assert seen["600089.SH"][1].facts["suspension_check"] == "eastmoney" and seen["600089.SH"][1].facts["suspended"] == []


def test_both_status_sources_failing_degrades_to_unknown_and_still_stores_bars(v3_db):
    conn = v3_db
    seen = {}
    sources = _sources(raw_meta=FetchError("baostock 断开", kind="network"), suspended=FetchError("东方财富 断开", kind="network"))
    tally = _run(conn, "600089.SH", sources=sources, seen=seen)
    assert _record(tally, "600089.SH")["ok"] is True and _bar_count(conn, "600089.SH") == 3
    assert repo.suspended_days(conn, "600089.SH", since=date(2026, 11, 1), until=SESSION, cutoff_at=FAR) == set()
    facts = seen["600089.SH"][1].facts
    assert (facts["suspension_check"], facts["suspended"]) == ("unavailable", [])


# ---------------------------------------------------------------- indices and ETFs

def test_index_prefers_the_index_source_and_etf_has_no_events(v3_db):
    conn = v3_db
    calls = []
    index_rows = [_bar(date(2026, 11, 11), "4030.50", 21_234_560_000), _bar(date(2026, 11, 12), "4040.00", 20_000_000_000)]
    _run(conn, "000300.SH", sources=_sources(index=index_rows, calls=calls))
    assert calls == ["index"]                                                    # no Tencent, no events, no raw rows
    assert _source_of(conn, "000300.SH") == {"csindex"}
    index_bars = _bars(conn, "000300.SH", SESSION)
    assert index_bars[date(2026, 11, 12)]["adj_close"] == index_bars[date(2026, 11, 12)]["close"] == 4040.0
    etf_calls = []
    _run(conn, "510300.SH", sources=_sources(tencent=_STOCK, calls=etf_calls))
    assert "events" not in etf_calls and "fore" not in etf_calls and etf_calls == ["tencent", "raw"]
    etf = _bars(conn, "510300.SH", SESSION)
    assert all(b["adj_close"] == b["close"] and b["split_factor"] == 1.0 for b in etf.values())
    assert _source_of(conn, "510300.SH") == {"tencent"}
    assert repo.read_bar_extras(conn, "510300.SH", SESSION, cutoff_at=FAR)[date(2026, 11, 11)]["prev_close"] == 30.2


def test_index_falls_back_to_tencent_when_the_index_source_fails(v3_db):
    conn = v3_db
    seen = {}
    for failing in (FetchError("中证指数 断开", kind="network"), []):          # an error, then an empty answer
        calls = []
        _run(conn, "000300.SH", sources=_sources(index=failing, calls=calls), seen=seen)
        assert calls == ["index", "tencent"]
        assert seen["000300.SH"][1].facts["vendor"] == "tencent"
    assert _source_of(conn, "000300.SH") == {"tencent"}


def test_index_falls_back_to_tencent_when_the_index_source_lacks_the_session_bar(v3_db):
    conn = v3_db
    seen, calls = {}, []
    stale = [_bar(date(2026, 11, 9), "4000.00"), _bar(date(2026, 11, 11), "4030.50")]       # csindex has no 11-12 yet
    _run(conn, "000300.SH", sources=_sources(index=stale, calls=calls), seen=seen)
    assert calls == ["index", "tencent"] and seen["000300.SH"][1].facts["vendor"] == "tencent"
    assert _source_of(conn, "000300.SH") == {"tencent"}
    assert max(_bars(conn, "000300.SH", SESSION)) == SESSION                                # Tencent's own 11-12 bar
    assert _bars(conn, "000300.SH", SESSION)[date(2026, 11, 12)]["close"] == 30.2          # never a relabelled csindex bar


def test_index_keeps_the_index_rows_when_tencent_adds_nothing_or_fails(v3_db):
    stale = [_bar(date(2026, 11, 9), "4000.00"), _bar(date(2026, 11, 11), "4030.50")]
    for tencent in ([_bar(date(2026, 11, 9), "3999.00"), _bar(date(2026, 11, 11), "4029.00")],   # no later bar either
                    FetchError("腾讯 断开", kind="network")):
        seen, calls = {}, []
        _run(v3_db, "000300.SH", sources=_sources(index=stale, tencent=tencent, calls=calls), seen=seen)
        assert calls == ["index", "tencent"] and seen["000300.SH"][1].facts["vendor"] == "csindex"
        assert _source_of(v3_db, "000300.SH") == {"csindex"}
        assert max(_bars(v3_db, "000300.SH", SESSION)) == date(2026, 11, 11)


# ---------------------------------------------------------------- review round: cash events, retries, index robustness

def test_cash_dividend_published_after_the_ex_day_bar_was_stored_appends_a_revision(v3_db):
    conn = v3_db
    cash_event = SplitEvent(date(2025, 7, 29), D("1"), D("0.3"))                  # a pure cash dividend: ratio 1
    flat = _sources(tencent=_BYD, events=[], fore=_BYD_FORE, raw_meta=_BYD_META)
    _run(conn, "002594.SZ", sources=flat, session=BYD_SESSION)                    # baostock had not published it yet
    assert repo.read_bar_extras(conn, "002594.SZ", date(2025, 7, 29), cutoff_at=FAR)[date(2025, 7, 29)]["cash_dividend"] is None
    later = _sources(tencent=_BYD, events=[cash_event], fore=_BYD_FORE, raw_meta=_BYD_META)
    second = _run(conn, "002594.SZ", sources=later, now=LATER, session=BYD_SESSION)
    assert _inserted(second, "002594.SZ") == 1                                     # only the ex-day gets a revision
    assert [rev for rev, _ in _revisions(conn, "002594.SZ", date(2025, 7, 29))] == [1, 2]
    assert [rev for rev, _ in _revisions(conn, "002594.SZ", date(2025, 7, 28))] == [1]
    ex_day = repo.read_bar_extras(conn, "002594.SZ", date(2025, 7, 29), cutoff_at=FAR)[date(2025, 7, 29)]
    assert ex_day["cash_dividend"] == pytest.approx(0.3)                           # cash / ratio
    third = _run(conn, "002594.SZ", sources=later, now=LATER + timedelta(hours=1), session=BYD_SESSION)
    assert _inserted(third, "002594.SZ") == 0 and _revision_counts_never_decrease(conn)


def test_events_failure_is_not_asked_again_on_the_backup_source(v3_db):
    calls = []
    tally = _run(v3_db, "002594.SZ", sources=_sources(events=FetchError("连接失败", kind="network"), calls=calls))
    record = _record(tally, "002594.SZ")
    assert calls.count("events") == 3 and calls.count("fore") == 0                 # the primary's three attempts, nothing more
    assert record["fallback"]["tried"] is True and record["source_used"] is None
    assert "复权事件取不到" in record["reason"] and record["error_kind"] == "network"
    assert "raw" not in calls and "tencent" not in calls


def test_fore_close_failure_is_not_asked_again_on_the_backup_source(v3_db):
    calls = []
    tally = _run(v3_db, "002594.SZ", sources=_sources(fore=FetchError("超时", kind="timeout"), calls=calls))
    assert calls.count("fore") == 3 and calls.count("events") == 3                 # primary only: events then fore, three times
    assert "复权事件取不到" in _record(tally, "002594.SZ")["reason"]


def test_the_backup_asks_baostock_when_the_primary_failed_elsewhere(v3_db):
    calls = []
    tally = _run(v3_db, "600089.SH", sources=_sources(tencent=FetchError("连接失败", kind="network"), calls=calls))
    assert _record(tally, "600089.SH")["source_used"] == "baostock"
    assert calls.count("events") == 4 and calls.count("fore") == 4                 # three primary attempts (Tencent is retried) + the backup's one


def test_a_later_success_clears_the_remembered_failure(v3_db):
    _run(v3_db, "600089.SH", sources=_sources(events=FetchError("连接失败", kind="network")))
    assert ("600089.SH", SESSION) in cn_bars._FAILED_ADJUSTMENTS
    calls = []
    tally = _run(v3_db, "600089.SH", sources=_sources(tencent=FetchError("连接失败", kind="network"), calls=calls), now=LATER)
    assert _record(tally, "600089.SH")["source_used"] == "baostock" and ("600089.SH", SESSION) not in cn_bars._FAILED_ADJUSTMENTS
    assert calls.count("events") == 4                                              # three primary attempts + the backup's one


def test_a_newer_session_drops_older_remembered_failures(v3_db):
    _run(v3_db, "600089.SH", sources=_sources(events=FetchError("x", kind="network")), session=date(2026, 11, 11))
    assert set(cn_bars._FAILED_ADJUSTMENTS) == {("600089.SH", date(2026, 11, 11))}
    _run(v3_db, "000001.SZ", sources=_sources(events=FetchError("x", kind="network")), session=SESSION)
    assert set(cn_bars._FAILED_ADJUSTMENTS) == {("000001.SZ", SESSION)}


def test_index_source_raising_anything_falls_through_to_tencent(v3_db):
    seen = {}
    calls = []
    _run(v3_db, "000300.SH", sources=_sources(index=ValueError("坏数据"), calls=calls), seen=seen)
    assert calls == ["index", "tencent"] and seen["000300.SH"][1].facts["vendor"] == "tencent"
