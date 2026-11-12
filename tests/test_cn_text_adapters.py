"""A-share news, announcements, earnings dates, fundamentals and term-spread adapters (pure helpers offline; the rest
through ``registry.run_adapter`` against the disposable database with injected sources, no network)."""
import time
from contextlib import contextmanager
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal
from pathlib import Path
from types import SimpleNamespace

import pytest

import investment_assistant.core.market as market
from investment_assistant.data import registry, repo
from investment_assistant.data.adapter_types import AdapterDeps, Rows
from investment_assistant.data.adapters import cn_announcements, cn_earnings, cn_fundamentals, cn_macro, cn_news
from investment_assistant.data.adapters.cn_earnings import next_report_periods, pick_date
from investment_assistant.data.fetch_policy import FetchError

D = Decimal
SESSION = date(2026, 11, 12)
NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)                  # 19:00 in Shanghai
LATER = NOW + timedelta(hours=1)
FAR = datetime(2100, 1, 1, tzinfo=UTC)
ROOT = Path(__file__).resolve().parents[1]


# ---------------------------------------------------------------- pure helpers

def test_next_report_periods():
    assert next_report_periods(date(2026, 11, 12)) == [date(2026, 9, 30), date(2026, 12, 31)]
    assert next_report_periods(date(2026, 12, 31)) == [date(2026, 12, 31), date(2027, 3, 31)]
    assert next_report_periods(date(2026, 1, 5)) == [date(2025, 12, 31), date(2026, 3, 31)]
    assert next_report_periods(date(2026, 3, 30)) == [date(2025, 12, 31), date(2026, 3, 31)]


def test_pick_date_takes_the_earliest_scheduled_date_not_before_the_session():
    assert pick_date([{"600089.SH": date(2026, 11, 20)}, {"600089.SH": date(2027, 4, 25)}], "600089.SH",
                     date(2026, 11, 12)) == {"status": "known", "earnings_date": date(2026, 11, 20)}
    assert pick_date([{"600089.SH": date(2026, 10, 25)}], "600089.SH", date(2026, 11, 12)) == {
        "status": "unknown", "earnings_date": None}
    # the session itself counts; a ticker that is in no table is unknown
    assert pick_date([{"600089.SH": date(2026, 11, 12)}], "600089.SH", SESSION)["earnings_date"] == SESSION
    assert pick_date([{"000001.SZ": date(2026, 11, 20)}, {}], "600089.SH", SESSION)["status"] == "unknown"
    assert pick_date([], "600089.SH", SESSION) == {"status": "unknown", "earnings_date": None}


def test_announcements_module_never_mentions_the_edgar_only_reader():       # leftover: latest_filing_dates is EDGAR only
    assert "latest_filing_dates" not in Path(ROOT, "investment_assistant/data/adapters/cn_announcements.py").read_text(encoding="utf-8")


def test_adapter_identities_and_notes():
    assert [a.id for a in (cn_news.ADAPTER, cn_announcements.ADAPTER, cn_earnings.ADAPTER, cn_fundamentals.ADAPTER,
                           cn_macro.ADAPTER)] == ["news", "announcements", "earnings", "fundamentals", "macro"]
    assert [s.id for s in cn_news.ADAPTER.sources] == ["eastmoney"]
    assert [s.id for s in cn_announcements.ADAPTER.sources] == ["cninfo", "eastmoney"]
    assert [s.id for s in cn_earnings.ADAPTER.sources] == ["eastmoney", "cninfo"]
    assert [s.id for s in cn_fundamentals.ADAPTER.sources] == ["eastmoney", "baostock"]
    assert [s.id for s in cn_macro.ADAPTER.sources] == ["eastmoney"]
    assert cn_announcements.ADAPTER.coverage_note == "覆盖 = 近 120 天有公告的标的；无公告不等于缺数据。"
    assert cn_macro.ADAPTER.per_ticker is False and cn_macro.ADAPTER.tool is None
    assert all(a.per_ticker for a in (cn_news.ADAPTER, cn_announcements.ADAPTER, cn_earnings.ADAPTER, cn_fundamentals.ADAPTER))
    assert cn_announcements.ADAPTER.concept == "family.announcements"


def test_macro_targets_are_the_profile_series():
    with market.use("cn"):
        assert cn_macro.ADAPTER.targets(None, "daily") == ["CN10Y2Y"]
        assert cn_macro.ADAPTER.targets(None, "manual") == ["CN10Y2Y"]


class ScheduleSource:
    """A fake source whose schedule fetch counts calls; ``tables`` maps the report period to the table."""

    def __init__(self, tables, fail=False):
        self.tables, self.fail, self.calls = tables, fail, []

    def fetch_earnings_schedule(self, period, **_):
        self.calls.append(period)
        if self.fail:
            raise FetchError("HTTP 503", kind="http_5xx", status=503)
        return self.tables.get(period, {})


@pytest.fixture(autouse=True)
def _fresh_schedule_cache():
    cn_earnings.clear_cache()
    yield
    cn_earnings.clear_cache()


def test_earnings_schedule_is_fetched_once_per_period_across_tickers():
    source = ScheduleSource({date(2026, 9, 30): {"600089.SH": date(2026, 10, 25)},
                             date(2026, 12, 31): {"600089.SH": date(2026, 12, 20), "000001.SZ": date(2027, 1, 20)}})
    deps = AdapterDeps(transaction=None, sources={"eastmoney": source})
    results = {t: cn_earnings._fetch(t, session=SESSION, start=None, end=SESSION, deps=deps, now=NOW)
               for t in ("600089.SH", "000001.SZ", "601318.SH")}
    assert source.calls == [date(2026, 9, 30), date(2026, 12, 31)]                    # two periods, three tickers
    assert results["600089.SH"] == [{"status": "known", "earnings_date": date(2026, 12, 20)}]
    assert results["000001.SZ"] == [{"status": "known", "earnings_date": date(2027, 1, 20)}]
    assert results["601318.SH"] == [{"status": "unknown", "earnings_date": None}]
    cn_earnings._fetch("600089.SH", session=SESSION + timedelta(days=1), start=None, end=None, deps=deps, now=NOW)
    assert len(source.calls) == 4                                                    # another session: a fresh download


def test_a_failed_schedule_download_is_not_retried_by_every_ticker(monkeypatch):
    clock = [1000.0]
    monkeypatch.setattr(cn_earnings, "_clock", lambda: clock[0])
    source = ScheduleSource({}, fail=True)
    deps = AdapterDeps(transaction=None, sources={"eastmoney": source})
    for ticker in ("600089.SH", "000001.SZ", "601318.SH"):
        with pytest.raises(FetchError) as exc:
            cn_earnings._fetch(ticker, session=SESSION, start=None, end=SESSION, deps=deps, now=NOW)
        assert exc.value.kind == "http_5xx"
    assert len(source.calls) == 1
    clock[0] += 600                                                                  # the failure memory is short
    with pytest.raises(FetchError):
        cn_earnings._fetch("600089.SH", session=SESSION, start=None, end=SESSION, deps=deps, now=NOW)
    assert len(source.calls) == 2


def test_the_two_sources_do_not_share_cached_tables():
    em = ScheduleSource({date(2026, 12, 31): {"600089.SH": date(2026, 12, 20)}})
    cn = ScheduleSource({date(2026, 12, 31): {"600089.SH": date(2026, 12, 22)}})
    deps = AdapterDeps(transaction=None, sources={"eastmoney": em, "cninfo": cn})
    assert cn_earnings._fetch("600089.SH", session=SESSION, start=None, end=SESSION, deps=deps, now=NOW)[0]["earnings_date"] == date(2026, 12, 20)
    assert cn_earnings._cninfo("600089.SH", session=SESSION, start=None, end=SESSION, deps=deps, now=NOW)[0]["earnings_date"] == date(2026, 12, 22)


def test_the_backup_earnings_source_fails_on_unknown():
    cn = ScheduleSource({})
    deps = AdapterDeps(transaction=None, sources={"cninfo": cn})
    with pytest.raises(FetchError) as exc:
        cn_earnings._cninfo("600089.SH", session=SESSION, start=None, end=SESSION, deps=deps, now=NOW)
    assert exc.value.kind == "empty"


# ---------------------------------------------------------------- stores through run_adapter

@pytest.fixture()
def cn(v3_db):
    """The disposable schema in the A-share market. ``WORKBENCH_MIGRATIONS`` stops short of 014, the migration that
    creates the observation tables ``repo.store_observation_rows`` writes; the real databases have it."""
    v3_db.execute(Path(ROOT, "migrations/014_us_research.sql").read_text(encoding="utf-8"))
    with market.use("cn"):
        yield v3_db


def _deps(conn, **sources):
    @contextmanager
    def transaction():
        yield conn

    return AdapterDeps(transaction=transaction, sources=sources, sleep=lambda s: None)


def _run(adapter, targets, deps, *, backup=True, session=SESSION, now=NOW):
    return registry.run_adapter(adapter, targets, scope="daily", trigger="test", run_id=None, session=session, now=now,
                                deps=deps, features={"backup_sources": backup})


def _failing(message="HTTP 503", kind="http_5xx"):
    def fail(*args, **kwargs):
        raise FetchError(message, kind=kind, status=503 if kind == "http_5xx" else None, attempts=[{"n": 1}])

    return fail


def test_news_are_stored_with_the_eastmoney_source_and_future_items_are_dropped(cn):
    items = [{"source": "eastmoney", "title": "特变电工签订合同", "url": "http://e/1", "publisher": "证券时报",
              "published_at": datetime(2026, 11, 12, 1, 30, tzinfo=UTC)},
             {"source": "eastmoney", "title": "来自未来", "url": "http://e/2", "publisher": None,
              "published_at": NOW + timedelta(hours=2)},
             {"source": "eastmoney", "title": "没有时间", "url": "http://e/3", "publisher": None, "published_at": None}]
    seen = []
    source = SimpleNamespace(fetch_news=lambda ticker, **kw: (seen.append((ticker, kw)) or Rows(items, fetched=5, skipped=2)))
    deps = _deps(cn, eastmoney=source)
    tally = _run(cn_news.ADAPTER, ["600089.SH"], deps)
    assert tally.outcomes == {"600089.SH": None} and seen[0][0] == "600089.SH"
    stored = repo.read_news(cn, "600089.SH", cutoff_at=FAR)
    assert sorted(r["title"] for r in stored) == sorted(["特变电工签订合同", "没有时间"])
    assert {r["source"] for r in stored} == {"eastmoney"}
    record = tally.record_for("600089.SH")
    assert record["source_used"] == "eastmoney" and record["rows"] == 2
    again = _run(cn_news.ADAPTER, ["600089.SH"], deps, now=LATER)
    assert again.record_for("600089.SH")["rows"] == 0                          # first sighting wins, nothing new
    # the undated item counts from the day it was first fetched, which is later than the dated one
    assert cn_news.ADAPTER.latest(cn, ["600089.SH"], cutoff_at=FAR) == {"600089.SH": NOW}


def test_news_store_receipt_reports_what_was_dropped(cn):
    rows = Rows([{"source": "eastmoney", "title": "未来", "url": "http://e/9", "publisher": None,
                  "published_at": NOW + timedelta(days=1)}], fetched=1, skipped=0)
    result = cn_news.ADAPTER.store(cn, rows, target="600089.SH", source_id="eastmoney", now=NOW)
    assert result["inserted"] == 0 and result["after_cutoff_dropped"] == 1


def _ann(key, day, source="cninfo", **over):
    return {"ticker": "600089.SH", "ann_key": key, "title": f"公告{key}", "category": "临时公告",
            "announced_on": day, "url": f"http://pdf/{key}", "source": source, **over}


def test_announcements_primary_then_backup_and_dedup_by_source_and_key(cn):
    primary_rows = [_ann("c1", date(2026, 11, 10)), _ann("c2", date(2026, 11, 11))]
    backup_rows = [_ann("e1", date(2026, 11, 10), source="eastmoney")]
    windows = []
    cninfo_ok = SimpleNamespace(fetch_announcements=lambda t, *, since, until, **kw: (windows.append((since, until)) or primary_rows))
    cninfo_down = SimpleNamespace(fetch_announcements=_failing())
    em = SimpleNamespace(fetch_announcements=lambda t, *, since, until, **kw: backup_rows)
    # cninfo fails -> eastmoney is used (backup sources on)
    down = _run(cn_announcements.ADAPTER, ["600089.SH"], _deps(cn, cninfo=cninfo_down, eastmoney=em))
    record = down.record_for("600089.SH")
    assert record["ok"] and record["source_used"] == "eastmoney" and record["fallback"]["tried"] and record["rows"] == 1
    # with the backup switched off the failure stays a failure and nothing is stored from eastmoney
    off = _run(cn_announcements.ADAPTER, ["000001.SZ"], _deps(cn, cninfo=cninfo_down, eastmoney=em), backup=False)
    assert off.outcomes["000001.SZ"] is not None
    # primary works: same keys twice -> existing
    deps = _deps(cn, cninfo=cninfo_ok, eastmoney=em)
    first = _run(cn_announcements.ADAPTER, ["600089.SH"], deps, now=LATER)
    assert first.record_for("600089.SH")["rows"] == 2 and first.record_for("600089.SH")["source_used"] == "cninfo"
    second = _run(cn_announcements.ADAPTER, ["600089.SH"], deps, now=LATER + timedelta(hours=1))
    assert second.record_for("600089.SH")["rows"] == 0
    stored = repo.read_announcements(cn, "600089.SH", since=date(2026, 11, 1), cutoff_at=FAR)
    assert sorted((r["source"], r["ann_key"]) for r in stored) == [("cninfo", "c1"), ("cninfo", "c2"), ("eastmoney", "e1")]
    assert windows[0] == (SESSION - timedelta(days=120), SESSION)
    assert cn_announcements.ADAPTER.latest(cn, ["600089.SH", "000001.SZ"], cutoff_at=FAR) == {"600089.SH": date(2026, 11, 11)}


def test_announcements_with_nothing_to_list_is_a_success_with_no_rows(cn):
    quiet = SimpleNamespace(fetch_announcements=lambda t, *, since, until, **kw: [])
    tally = _run(cn_announcements.ADAPTER, ["600089.SH"], _deps(cn, cninfo=quiet))
    assert tally.outcomes == {"600089.SH": None} and tally.record_for("600089.SH")["rows"] == 0
    assert cn_announcements.ADAPTER.lagging(None, SESSION) is True                    # no announcement at all is "stale"
    assert cn_announcements.ADAPTER.lagging(SESSION - timedelta(days=100), SESSION) is False
    assert cn_announcements.ADAPTER.lagging(SESSION - timedelta(days=121), SESSION) is True


def test_earnings_known_unknown_and_backup_only_counts_when_known(cn):
    em = ScheduleSource({date(2026, 12, 31): {"600089.SH": date(2026, 12, 20)}})
    deps = _deps(cn, eastmoney=em)
    tally = _run(cn_earnings.ADAPTER, ["600089.SH", "000001.SZ"], deps)
    assert tally.outcomes == {"600089.SH": None, "000001.SZ": None}
    known = repo.latest_earnings(cn, "600089.SH", cutoff_at=FAR)
    assert (known["status"], known["earnings_date"], known["source"]) == ("known", date(2026, 12, 20), "eastmoney")
    unknown = repo.latest_earnings(cn, "000001.SZ", cutoff_at=FAR)
    assert (unknown["status"], unknown["earnings_date"]) == ("unknown", None)
    # a same-day refetch of the same answer writes nothing
    again = _run(cn_earnings.ADAPTER, ["600089.SH"], deps, now=LATER)
    assert again.record_for("600089.SH")["rows"] == 0
    assert cn_earnings.ADAPTER.latest(cn, ["600089.SH"], cutoff_at=FAR)["600089.SH"] == NOW

    # primary down: the backup counts only when it knows a date
    cn_earnings.clear_cache()
    down = SimpleNamespace(fetch_earnings_schedule=_failing())
    cninfo = ScheduleSource({date(2026, 12, 31): {"601318.SH": date(2026, 12, 28)}})
    tally = _run(cn_earnings.ADAPTER, ["601318.SH", "600519.SH"], _deps(cn, eastmoney=down, cninfo=cninfo), now=LATER)
    assert tally.outcomes["601318.SH"] is None and tally.record_for("601318.SH")["source_used"] == "cninfo"
    assert tally.outcomes["600519.SH"] is not None and "503" in tally.outcomes["600519.SH"]    # the primary's reason
    assert repo.latest_earnings(cn, "600519.SH", cutoff_at=FAR) is None                       # no "unknown" invented
    backup = repo.latest_earnings(cn, "601318.SH", cutoff_at=FAR)
    assert (backup["status"], backup["earnings_date"], backup["source"]) == ("known", date(2026, 12, 28), "cninfo")


STATEMENTS = {
    "income": [{"report_date": "2026-03-31", "notice_date": "2026-04-28", "report_type": "一季报", "revenue": "100", "net_income": "12"},
               {"report_date": "2026-06-30", "notice_date": "2026-08-28", "report_type": "中报", "revenue": "230", "net_income": "30"},
               {"report_date": "2026-09-30", "notice_date": "2026-10-29", "report_type": "三季报", "revenue": "390", "net_income": "50"}],
    "balance": [{"report_date": "2026-09-30", "notice_date": "2026-10-29", "report_type": "三季报", "assets": "1000"}],
    "cashflow": [],
    "source_url": "https://example.test/stm/600089", "source_hash": "a" * 64,
}


def test_fundamentals_rows_round_trip_through_financial_quarters(cn):             # M17: same shape as the US rows
    source = SimpleNamespace(fetch_statements=lambda ticker, **kw: STATEMENTS)
    tally = _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=source))
    assert tally.outcomes == {"600089.SH": None}
    record = tally.record_for("600089.SH")
    assert record["source_used"] == "eastmoney" and record["rows"] > 0
    rows = repo.financial_quarters(cn, "600089.SH", cutoff_at=LATER + timedelta(days=1))
    revenue = {r["period"]: r for r in rows if r["metric"] == "revenue"}
    assert {"metric": "revenue", "value": 160, "unit": "CNY", "period": "2026-09-30", "start": "2026-07-01",
            "form": "三季报", "filed": "2026-10-29", "conflict": False}.items() <= revenue["2026-09-30"].items()
    assert revenue["2026-06-30"]["value"] == 130 and revenue["2026-03-31"]["value"] == 100
    debt = [r for r in rows if r["metric"] == "long_term_debt"]
    assert [(r["period"], r["value"]) for r in debt] == [("2026-09-30", None)]
    assert next(r for r in rows if r["metric"] == "assets")["value"] == 1000
    # a repeat stores nothing; latest follows the notice date
    again = _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=source), now=LATER)
    assert again.record_for("600089.SH")["rows"] == 0
    assert cn_fundamentals.ADAPTER.latest(cn, ["600089.SH"], cutoff_at=FAR) == {
        "600089.SH": datetime(2026, 10, 29, tzinfo=UTC)}


def test_fundamentals_backup_is_baostock_with_empty_rows_for_what_it_lacks(cn, monkeypatch):
    calls = []

    def query(name, **kwargs):
        calls.append((name, kwargs["code"], kwargs["year"], kwargs["quarter"]))
        table = {(2026, 1): ("2026-04-28", "2026-03-31", "100000000", "12000000"),
                 (2026, 2): ("2026-08-28", "2026-06-30", "230000000", "30000000")}
        if (kwargs["year"], kwargs["quarter"]) not in table:
            return []
        pub, stat, revenue, profit = table[(kwargs["year"], kwargs["quarter"])]
        return [{"code": kwargs["code"], "pubDate": pub, "statDate": stat, "MBRevenue": revenue, "netProfit": profit,
                 "roeAvg": "0.05"}]

    monkeypatch.setattr(cn_fundamentals.baostock_client, "query", query)
    down = SimpleNamespace(fetch_statements=_failing())
    tally = _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=down))
    record = tally.record_for("600089.SH")
    assert record["ok"] and record["source_used"] == "baostock" and record["fallback"]["tried"]
    assert all(name == "query_profit_data" and code == "sh.600089" for name, code, _, _ in calls)
    assert {(2026, 1), (2026, 2)} <= {(y, q) for _, _, y, q in calls}
    assert not [c for c in calls if (c[2], c[3]) > (2026, 4)]                             # nothing from the future
    rows = repo.financial_quarters(cn, "600089.SH", cutoff_at=FAR)
    by = {(r["metric"], r["period"]): r for r in rows}
    assert by[("revenue", "2026-06-30")]["value"] == 130000000 and by[("revenue", "2026-03-31")]["value"] == 100000000
    assert by[("net_income", "2026-06-30")]["value"] == 18000000
    assert by[("assets", "2026-06-30")]["value"] is None and by[("operating_cash_flow", "2026-03-31")]["value"] is None
    assert repo.read_rows(cn, "CN:stock:600089.SH", "financials")[0]["source_url"].startswith("baostock")


def test_fundamentals_backup_with_no_data_at_all_is_a_failure(cn, monkeypatch):
    monkeypatch.setattr(cn_fundamentals.baostock_client, "query", lambda name, **kw: [])
    tally = _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=SimpleNamespace(fetch_statements=_failing())))
    assert tally.outcomes["600089.SH"] is not None
    assert repo.read_rows(cn, "CN:stock:600089.SH", "financials") == []


def test_macro_series_is_stored_under_cn10y2y_without_any_api_key(cn):
    seen = []
    rows = [{"obs_date": date(2026, 11, 9), "value": D("0.48")}, {"obs_date": date(2026, 11, 12), "value": D("0.47")}]
    source = SimpleNamespace(fetch_term_spread=lambda *, start, end, **kw: (seen.append((start, end)) or rows))
    deps = _deps(cn, eastmoney=source)
    assert deps.fred_api_key is None
    tally = _run(cn_macro.ADAPTER, ["CN10Y2Y"], deps)
    assert tally.outcomes == {"CN10Y2Y": None} and tally.record_for("CN10Y2Y")["rows"] == 2
    assert seen == [(SESSION - timedelta(days=120), SESSION)]
    assert repo.read_macro(cn, "CN10Y2Y", end_date=SESSION, cutoff_at=FAR) == rows
    assert cn_macro.ADAPTER.latest(cn, ["CN10Y2Y"], cutoff_at=FAR) == {"CN10Y2Y": date(2026, 11, 12)}
    again = _run(cn_macro.ADAPTER, ["CN10Y2Y"], deps, now=LATER)
    assert again.record_for("CN10Y2Y")["rows"] == 0


def test_macro_with_no_observation_in_the_window_is_a_failure(cn):
    source = SimpleNamespace(fetch_term_spread=lambda *, start, end, **kw: [])
    tally = _run(cn_macro.ADAPTER, ["CN10Y2Y"], _deps(cn, eastmoney=source))
    assert tally.outcomes["CN10Y2Y"] is not None


def test_every_cn_family_failure_is_a_failure_row_not_a_stale_copy(cn, monkeypatch):               # M16
    ok = SimpleNamespace(
        fetch_news=lambda t, **kw: Rows([{"source": "eastmoney", "title": "旧闻", "url": "http://e/old", "publisher": None,
                                          "published_at": NOW - timedelta(days=1)}], fetched=1, skipped=0),
        fetch_announcements=lambda t, **kw: [_ann("old", date(2026, 11, 10), source="eastmoney")],
        fetch_earnings_schedule=lambda p, **kw: {"600089.SH": date(2026, 12, 20)},
        fetch_statements=lambda t, **kw: STATEMENTS,
        fetch_term_spread=lambda **kw: [{"obs_date": date(2026, 11, 11), "value": D("0.5")}])
    assert all(_run(a, [t], _deps(cn, eastmoney=ok, cninfo=ok)).outcomes[t] is None for a, t in (
        (cn_news.ADAPTER, "600089.SH"), (cn_announcements.ADAPTER, "600089.SH"), (cn_earnings.ADAPTER, "600089.SH"),
        (cn_fundamentals.ADAPTER, "600089.SH"), (cn_macro.ADAPTER, "CN10Y2Y")))

    boom = _failing()
    dead = SimpleNamespace(fetch_news=boom, fetch_announcements=boom, fetch_earnings_schedule=boom,
                           fetch_statements=boom, fetch_term_spread=boom)
    cn_earnings.clear_cache()
    def baostock_down(name, **kwargs):
        raise FetchError("down", kind="network")

    monkeypatch.setattr(cn_fundamentals.baostock_client, "query", baostock_down)
    later = LATER + timedelta(days=1)
    next_session = SESSION + timedelta(days=1)
    for adapter, target in ((cn_news.ADAPTER, "600089.SH"), (cn_announcements.ADAPTER, "600089.SH"),
                            (cn_earnings.ADAPTER, "600089.SH"), (cn_fundamentals.ADAPTER, "600089.SH"),
                            (cn_macro.ADAPTER, "CN10Y2Y")):
        tally = _run(adapter, [target], _deps(cn, eastmoney=dead, cninfo=dead), session=next_session, now=later)
        assert tally.outcomes[target] is not None, adapter.id
        assert tally.record_for(target)["rows"] == 0 and tally.record_for(target)["ok"] is False
    # nothing was copied forward: each table still holds only the first run's rows
    assert len(repo.read_news(cn, "600089.SH", cutoff_at=FAR)) == 1
    assert len(repo.read_announcements(cn, "600089.SH", since=date(2026, 1, 1), cutoff_at=FAR)) == 1
    assert len(repo.read_earnings_history(cn, "600089.SH", cutoff_at=FAR)) == 1
    assert [r["obs_date"] for r in repo.read_macro(cn, "CN10Y2Y", end_date=next_session, cutoff_at=FAR)] == [date(2026, 11, 11)]


# ---------------------------------------------------------------- parse failures read the backup

def _parse_failing():
    def fail(*args, **kwargs):
        raise FetchError("响应格式不对", kind="parse", attempts=[{"n": 1}])

    return fail


def test_a_parse_failure_of_the_primary_reads_the_backup_for_every_family_that_has_one(cn):
    # announcements
    em = SimpleNamespace(fetch_announcements=lambda t, *, since, until, **kw: [_ann("e1", date(2026, 11, 10), source="eastmoney")])
    tally = _run(cn_announcements.ADAPTER, ["600089.SH"], _deps(cn, cninfo=SimpleNamespace(fetch_announcements=_parse_failing()), eastmoney=em))
    assert tally.record_for("600089.SH")["source_used"] == "eastmoney" and tally.outcomes["600089.SH"] is None
    # earnings: the backup counts because it returns a known date
    cn_earnings.clear_cache()
    cninfo = ScheduleSource({date(2026, 12, 31): {"600089.SH": date(2026, 12, 28)}})
    tally = _run(cn_earnings.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=SimpleNamespace(fetch_earnings_schedule=_parse_failing()), cninfo=cninfo))
    assert tally.record_for("600089.SH")["source_used"] == "cninfo" and tally.outcomes["600089.SH"] is None
    # ... and a backup that only knows "unknown" still fails, with the primary's reason
    cn_earnings.clear_cache()
    tally = _run(cn_earnings.ADAPTER, ["000001.SZ"], _deps(cn, eastmoney=SimpleNamespace(fetch_earnings_schedule=_parse_failing()),
                                                            cninfo=ScheduleSource({})), now=LATER)
    assert tally.outcomes["000001.SZ"] is not None and "响应格式不对" in tally.outcomes["000001.SZ"]
    # fundamentals
    query = lambda name, **kw: [{"code": kw["code"], "pubDate": "2026-04-28", "statDate": "2026-03-31", "MBRevenue": "100", "netProfit": "12"}] if (kw["year"], kw["quarter"]) == (2026, 1) else []
    tally = _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=SimpleNamespace(fetch_statements=_parse_failing()),
                                                               baostock=SimpleNamespace(query=query)))
    assert tally.record_for("600089.SH")["source_used"] == "baostock" and tally.outcomes["600089.SH"] is None


def _observation_count(conn):
    return conn.execute("SELECT count(*) FROM us_research_observations").fetchone()[0]


def test_the_backup_never_revises_a_key_the_primary_already_stored(cn):
    ok = SimpleNamespace(fetch_statements=lambda t, **kw: STATEMENTS)
    _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=ok))
    before = repo.financial_quarters(cn, "600089.SH", cutoff_at=FAR)
    count = _observation_count(cn)

    def query(name, **kw):                  # different numbers, and nothing for the lines the primary has
        table = {(2026, 1): ("2026-04-28", "2026-03-31", "999", "1"), (2026, 3): ("2026-10-29", "2026-09-30", "2000", "2")}
        if (kw["year"], kw["quarter"]) not in table:
            return []
        pub, stat, revenue, profit = table[(kw["year"], kw["quarter"])]
        return [{"code": kw["code"], "pubDate": pub, "statDate": stat, "MBRevenue": revenue, "netProfit": profit}]

    down = SimpleNamespace(fetch_statements=_failing())
    tally = _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=down, baostock=SimpleNamespace(query=query)),
                 now=LATER)
    record = tally.record_for("600089.SH")
    assert record["ok"] and record["source_used"] == "baostock"
    after = repo.financial_quarters(cn, "600089.SH", cutoff_at=FAR + timedelta(days=1))
    assert all(row in after for row in before)                               # no stored row was changed
    added = [row for row in after if row not in before]
    assert added and all(row["value"] is None for row in added)              # only empty rows for lines nobody had
    keys = {r["natural_key"] for r in repo.read_rows(cn, "CN:stock:600089.SH", "financials")}
    assert _observation_count(cn) - count == record["rows"]                  # only keys the store did not have are new
    stored = {(r["metric"], r["period"]): r["value"] for r in repo.financial_quarters(cn, "600089.SH", cutoff_at=FAR)}
    assert stored[("revenue", "2026-03-31")] == 100 and stored[("revenue", "2026-09-30")] == 160
    assert stored[("net_income", "2026-09-30")] == 20 and ("revenue", "2026-03-31") in stored and keys
    # a repeat of the same backup writes nothing at all
    again = _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=down, baostock=SimpleNamespace(query=query)),
                 now=LATER + timedelta(hours=1))
    assert again.record_for("600089.SH")["rows"] == 0


def test_the_backup_on_an_empty_store_stores_all_of_its_rows(cn):
    query = lambda name, **kw: [{"code": kw["code"], "pubDate": "2026-04-28", "statDate": "2026-03-31", "MBRevenue": "100", "netProfit": "12"}] if (kw["year"], kw["quarter"]) == (2026, 1) else []
    tally = _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=SimpleNamespace(fetch_statements=_failing()),
                                                               baostock=SimpleNamespace(query=query)))
    assert tally.record_for("600089.SH")["rows"] == 13               # 4 income, 3 cash-flow and 6 balance lines of the period
    stored = {r["metric"]: r["value"] for r in repo.financial_quarters(cn, "600089.SH", cutoff_at=FAR)}
    assert stored["revenue"] == 100 and stored["net_income"] == 12 and stored["assets"] is None


def test_the_primary_still_revises_what_the_backup_stored_earlier(cn):
    query = lambda name, **kw: [{"code": kw["code"], "pubDate": "2026-04-28", "statDate": "2026-03-31", "MBRevenue": "90", "netProfit": "9"}] if (kw["year"], kw["quarter"]) == (2026, 1) else []
    _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=SimpleNamespace(fetch_statements=_failing()),
                                                       baostock=SimpleNamespace(query=query)))
    _run(cn_fundamentals.ADAPTER, ["600089.SH"], _deps(cn, eastmoney=SimpleNamespace(fetch_statements=lambda t, **kw: STATEMENTS)),
         now=LATER)
    stored = {(r["metric"], r["period"]): r["value"] for r in repo.financial_quarters(cn, "600089.SH", cutoff_at=FAR)}
    assert stored[("revenue", "2026-03-31")] == 100 and stored[("assets", "2026-09-30")] == 1000
