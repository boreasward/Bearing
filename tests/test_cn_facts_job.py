"""v3.4 Task 8: the facts job in the A-share market (benchmark, tech layer, error days for the calendar and the benchmark,
notices). Everything runs on the disposable two-schema database; no collection, no network."""
import dataclasses
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal
from pathlib import Path

import pytest

import investment_assistant.core.market as market
import investment_assistant.core.tx as core_tx
from investment_assistant.config import load_config
from investment_assistant.core import constants
from investment_assistant.data import calendar as data_calendar
from investment_assistant.data import registry as data_registry
from investment_assistant.data import repo as data_repo
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.data.cn import universe_snapshots
from investment_assistant.data.cn.universe_snapshots import CnUniverse
from investment_assistant.data.fetch_policy import FetchError
from investment_assistant.facts import collect as facts_collect
from investment_assistant.facts import job as facts_job
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.job import compute, load_inputs, run_facts

SESSION = date(2026, 11, 12)  # 周四
NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)  # 北京 19:00，收盘之后
SEEN_AT = NOW - timedelta(hours=1)
NON_TECH, TECH = "600000.SH", "600100.SH"  # 同样的日线、同样的突破：没有科技成长层时代码小的排前面
FILLERS = tuple(f"6001{n:02d}.SH" for n in range(1, 23))  # 凑满 24 只主板股票（含上面两只）
STOCKS = (NON_TECH, TECH, *FILLERS)
BENCHMARK = "000300.SH"


@pytest.fixture(autouse=True)
def _runtime_dir(tmp_path, monkeypatch):
    monkeypatch.setattr(constants, "CN_WORKBENCH_DIR", tmp_path / "cn-workbench")


def _cfg(tmp_path):
    cfg = load_config()
    return dataclasses.replace(cfg, v3=dataclasses.replace(cfg.v3, briefs_dir=str(tmp_path / "briefs")))


def _bars(end, *, n=300, close=10.0, volume=40_000_000, last_close=None, last_volume=None, prev_close=None):
    """n consecutive A-share sessions ending at ``end``: a calm series, optionally a different last bar
    (``last_close`` / ``last_volume``, with the source's ``prev_close`` on that last row)."""
    days = []
    cur = end
    while len(days) < n:
        if data_calendar.is_trading_day(cur):
            days.append(cur)
        cur -= timedelta(days=1)
    days.reverse()
    rows = []
    for i, day in enumerate(days):
        c = close + (i % 5) * 0.005
        vol = volume
        extra = {}
        if i == n - 1 and last_close is not None:
            c, vol = last_close, last_volume or volume
        if i == n - 1:  # the source's previous close rides on the last row only
            extra["prev_close"] = prev_close if prev_close is not None else rows[-1]["close"]
        rows.append({"price_date": day, "open": c, "high": c, "low": round(c * 0.99, 2), "close": c, "adj_close": c,
                     "volume": vol, "split_factor": 1.0, **extra})
    return rows


def _seed_cn_market(*, benchmark_last=SESSION, end=SESSION, stocks_last=None, breakouts=(TECH, NON_TECH),
                    universe_as_of=SESSION, directory=None, illiquid=()):
    """Benchmark, the eight sector ETFs, 24 main-board stocks (two industries, two breakout days) and the universe snapshot."""
    stocks_last = stocks_last or {}
    with market.use("cn"), core_tx._tx() as conn:
        cfg = load_config()
        data_repo.store_bars(conn, BENCHMARK, _bars(benchmark_last, close=4000.0, volume=0), now=SEEN_AT, source="csindex")
        for etf in cfg.v3.sector_etfs:
            data_repo.store_bars(conn, etf, _bars(end, close=1.0), now=SEEN_AT, source="tencent")
        for ticker in STOCKS:
            last = stocks_last.get(ticker, end)
            kwargs = {}
            if ticker in breakouts and last == end:
                kwargs = {"last_close": 11.0, "last_volume": 120_000_000, "prev_close": 10.0}  # 前收 10.00 → 涨停价 11.00
            vol = 10_000_000 if ticker in illiquid else 40_000_000       # 日均成交额 1 亿 < 3 亿
            data_repo.store_bars(conn, ticker, _bars(last, volume=vol, **kwargs), now=SEEN_AT, source="tencent")
            group = "电子" if ticker == TECH else "银行"
            data_repo.insert_sector_classification(
                conn, {"ticker": ticker, "group": group, "source": "baostock", "fetched_at": SEEN_AT}
            )
    directory = directory if directory is not None else universe_snapshots.default_directory()
    universe_snapshots.write_snapshot(
        CnUniverse("csi300_main", universe_as_of, "csindex", STOCKS, {}, {}), directory=directory
    )


def _run(tmp_path, *, now=NOW, collect=False, deps=None):
    with market.use("cn"):
        return run_facts(now=now, collect=collect, cfg=_cfg(tmp_path), deps=deps)


def _latest_run():
    with market.use("cn"), core_tx.read_only_tx() as conn:
        return facts_repo.latest_run(conn, None)


def test_cn_job_produces_a_draft_with_cn_benchmark_and_tech_layer(two_markets_db, tmp_path):
    _seed_cn_market()
    result = _run(tmp_path)
    assert result["status"] == "ok" and result["session"] == "2026-11-12"
    draft = Path(result["draft_path"]).read_text(encoding="utf-8")
    assert "沪深 300 20 日" in draft and result["draft_path"].endswith("briefs/cn/2026-11-12.draft.md")
    run = _latest_run()
    assert "benchmark_ret20" in run["market"] and "spy_ret20" not in run["market"]
    assert run["market"]["benchmark_ret20"] is not None
    with market.use("cn"), core_tx.read_only_tx() as conn:
        rows = facts_repo.candidates(conn, result["run_id"])
    # both break out on a limit-up day; the tech-growth industry (电子) goes first although its ticker sorts later
    assert [row["ticker"] for row in rows[:2]] == [TECH, NON_TECH] and result["candidates"] == 2
    assert rows[0]["industry"] == "电子" and "科技成长" in rows[0]["reason"] and "科技成长" not in rows[1]["reason"]
    # the US lists none of these: the run belongs to the A-share schema only
    with core_tx.read_only_tx() as conn:
        assert facts_repo.latest_run(conn, None) is None


def test_cn_screen_threshold_comes_from_config_and_marks_limit_up_candidates(two_markets_db, tmp_path):
    _seed_cn_market(illiquid=(NON_TECH,))
    result = _run(tmp_path)
    with market.use("cn"), core_tx.read_only_tx() as conn:
        rows = {row["ticker"]: row for row in facts_repo.candidates(conn, result["run_id"])}
        inputs = load_inputs(conn, session=SESSION, now=NOW, cfg=load_config())
    # 20-day average turnover 1e8 is under the A-share floor (3e8): out; the liquid one is in and says it is limit-up
    assert set(rows) == {TECH}
    assert rows[TECH]["reason"].endswith(" · 当日涨停")
    with market.use("cn"):
        cfg = load_config()
        assert cfg.v3.min_turnover == 300000000
        screen = compute(inputs, session=SESSION, cfg=cfg)["screen"]
        loose = compute(inputs, session=SESSION, cfg=dataclasses.replace(
            cfg, v3=dataclasses.replace(cfg.v3, min_turnover=50_000_000.0)))["screen"]
    by_ticker = {row["ticker"]: row for row in screen["results"]}
    assert by_ticker[NON_TECH]["filters"]["liquidity"] == "illiquid" and by_ticker[TECH]["limit"] == "up"
    assert by_ticker[FILLERS[0]]["limit"] == "none"            # the calm stocks have a previous close, inside the band
    assert {row["ticker"]: row for row in loose["results"]}[NON_TECH]["filters"]["liquidity"] == "ok"


def test_load_inputs_merges_prev_close_in_cn_only(two_markets_db):
    _seed_cn_market()
    with market.use("cn"), core_tx.read_only_tx() as conn:
        inputs = load_inputs(conn, session=SESSION, now=NOW, cfg=load_config())
    last = inputs["bars_by_ticker"][TECH][-1]
    assert last["prev_close"] == 10.0 and inputs["bars_by_ticker"][TECH][-2]["prev_close"] is None  # no source value: None
    assert set(inputs["bars_by_ticker"]) == set(STOCKS)                  # members from the snapshot, benchmark/ETFs excluded
    assert inputs["macro_status"] == {"CN10Y2Y": "ok"}                    # no key needed in the A-share market
    assert "prev_close" not in inputs["spy_bars"][-1] and "prev_close" not in next(iter(inputs["etf_bars"].values()))[-1]


def test_benchmark_without_session_bar_gives_error_brief(two_markets_db, tmp_path):        # Review Focus 1；M16
    _seed_cn_market(benchmark_last=date(2026, 11, 11))
    result = _run(tmp_path)
    assert result["status"] == "error" and result["error"].startswith("基准日线缺失：000300.SH")
    run = _latest_run()
    assert run["status"] == "error" and run["session"] == SESSION and run["error"] == result["error"]
    assert "今天没有简报：基准日线缺失：000300.SH" in run["draft_md"]
    assert result["draft_path"].endswith("briefs/cn/2026-11-12.draft.md")


def test_stock_without_session_bar_is_only_skipped(two_markets_db, tmp_path, monkeypatch):
    late = FILLERS[3]
    _seed_cn_market(stocks_last={late: date(2026, 11, 11)})

    def fake(adapter, targets, *, tally, **_):
        tally.set_targets(targets)
        for target in targets:
            if adapter.id == "bars" and target == late:
                tally.record(target, FetchError("当天没有日线", kind="empty"))
            else:
                tally.ok(target)
        return tally

    monkeypatch.setattr(data_registry, "run_adapter", fake)
    monkeypatch.setattr(facts_collect, "calendar_sentences", lambda now: [])

    class Quote:
        def fetch_names(self, tickers):
            return {}

    result = _run(tmp_path, collect=True, deps=AdapterDeps(transaction=None, sources={"quote": Quote()}))
    assert result["status"] == "ok"                                      # one stock short of a bar is not a failed run
    run = _latest_run()
    assert run["coverage"]["missing_bars"] == [late]
    assert run["coverage"]["families"]["bars"]["missing"][0]["target"] == late
    assert "announcements" in run["coverage"]["families"] and "macro" in run["coverage"]["families"]
    with market.use("cn"), core_tx.read_only_tx() as conn:
        inputs = load_inputs(conn, session=SESSION, now=NOW, cfg=load_config())
        assert compute(inputs, session=SESSION, cfg=load_config())["screen"]["skips"] == {late: "missing_signal_bar"}


def test_calendar_not_covered_gives_error_brief(two_markets_db, tmp_path):                  # Review Focus 3；M6
    result = _run(tmp_path, now=datetime(2027, 1, 5, 11, 0, tzinfo=UTC))
    assert (result["status"], result["error"]) == ("error", "交易日历未更新到 2027 年")
    assert result["draft_path"].endswith("briefs/cn/2027-01-05.draft.md")                  # session 取 now 在上海时区的日期
    run = _latest_run()
    assert run["session"] == date(2027, 1, 5) and run["status"] == "error" and run["error"] == "交易日历未更新到 2027 年"
    assert "交易日历未更新到 2027 年" in run["draft_md"] and "calendar_not_covered" not in run["draft_md"]
    # just after midnight UTC it is already the next Shanghai day: the session date follows the market's own clock
    result = _run(tmp_path, now=datetime(2027, 1, 4, 17, 0, tzinfo=UTC))
    assert result["error"] == "交易日历未更新到 2027 年" and result["draft_path"].endswith("2027-01-05.draft.md")


def test_calendar_end_inside_the_compute_chain_gives_error_brief(two_markets_db, tmp_path):
    # now = 2026-12-29 11:00 UTC（上海 19:00）：session 是 12-29，财报排除窗口 add_trading_days(session, 5) 越过 2026-12-31
    end = date(2026, 12, 29)
    _seed_cn_market(benchmark_last=end, end=end, universe_as_of=end)
    result = _run(tmp_path, now=datetime(2026, 12, 29, 11, 0, tzinfo=UTC))
    assert result["status"] == "error" and result["error"].startswith("交易日历未更新到 2027 年")
    run = _latest_run()
    assert run["session"] == end and run["status"] == "error"
    with market.use("cn"), core_tx.read_only_tx() as conn:
        assert facts_repo.candidates(conn, result["run_id"]) == []


def test_calendar_error_after_the_review_rolls_the_review_back(two_markets_db, tmp_path, monkeypatch):
    _seed_cn_market()
    with market.use("cn"), core_tx._tx() as conn:                        # a pending plan the review would expire today
        plan = plan_repo.insert_plan(conn, _pending_plan("600000.SH"))

    def boom(conn, **kwargs):
        raise data_calendar.CalendarNotCovered("calendar_not_covered: 交易日历未更新到 2027 年")

    with monkeypatch.context() as patched:
        patched.setattr(facts_job.facts_research_review, "review_research", boom)
        result = _run(tmp_path)
    assert result["status"] == "error" and result["error"] == "交易日历未更新到 2027 年"
    with market.use("cn"), core_tx.read_only_tx() as conn:
        after = plan_repo.plan(conn, plan["id"])
        events = plan_repo.events(conn, plan["id"])
    assert after["status"] == "pending" and after["reviewed_through"] is None and not events   # the expiry was rolled back
    ok = _run(tmp_path)
    assert ok["status"] == "ok"                                          # the same plan is reviewed on the next run
    with market.use("cn"), core_tx.read_only_tx() as conn:
        assert plan_repo.plan(conn, plan["id"])["status"] == "expired"


def test_calendar_error_from_brief_rendering_gives_the_error_run(two_markets_db, tmp_path, monkeypatch):
    _seed_cn_market()

    def boom(view, final):
        raise data_calendar.CalendarNotCovered("calendar_not_covered: 交易日历未更新到 2027 年")

    monkeypatch.setattr(facts_job, "render_brief", boom)
    result = _run(tmp_path)
    assert (result["status"], result["error"], result["candidates"]) == ("error", "交易日历未更新到 2027 年", 0)
    run = _latest_run()
    assert run["status"] == "error" and run["session"] == SESSION and run["error"] == result["error"]
    with market.use("cn"), core_tx.read_only_tx() as conn:
        assert facts_repo.candidates(conn, result["run_id"]) == []


def test_coverage_notices_do_not_mutate_the_cross_check_list(two_markets_db, monkeypatch):
    shared = ["交易日历核对：一句"]
    monkeypatch.setattr(facts_collect, "calendar_sentences", lambda now: shared)
    _seed_cn_market(universe_as_of=date(2026, 11, 1))
    with market.use("cn"):
        notices = facts_job.coverage_notices(session=SESSION, now=NOW, cfg=load_config(), collect=True)
    assert notices[0] == "交易日历核对：一句" and len(notices) == 2 and shared == ["交易日历核对：一句"]


def _pending_plan(ticker):
    return {
        "session": date(2026, 11, 6), "ticker": ticker, "origin": "brief", "entry_type": "zone_limit",
        "entry_low": Decimal("9.9"), "entry_high": Decimal("10.1"), "stop": Decimal("9.0"), "target1": Decimal("12"),
        "initial_stop": Decimal("9.0"), "atr": Decimal("0.2"), "levels_source": "host", "max_hold_sessions": 20,
        "valid_from": date(2026, 11, 9), "valid_until": date(2026, 11, 11), "shares": None, "sizing": {}, "warnings": [],
        "thesis": "论点", "invalidation": "作废条件", "counter": "", "refs": [], "agent_session": "seed",
        "status": "pending", "kind": "planned",
    }


def test_error_brief_with_holdings_leads_with_the_stop_warning(two_markets_db, tmp_path):
    _seed_cn_market(benchmark_last=date(2026, 11, 11))
    with market.use("cn"), core_tx._tx() as conn:
        facts_repo.insert_trade(conn, {"request_id": "b1", "ticker": "600000.SH", "side": "buy", "quantity": Decimal(100),
                                       "price": Decimal("10"), "executed_at": NOW - timedelta(days=3)})
    result = _run(tmp_path)
    body = Path(result["draft_path"]).read_text(encoding="utf-8").split("\n")
    assert body[2].startswith("今天无法检查止损：基准日线缺失：000300.SH")
    # the calendar error day says the same thing
    result = _run(tmp_path, now=datetime(2027, 1, 5, 11, 0, tzinfo=UTC))
    assert Path(result["draft_path"]).read_text(encoding="utf-8").split("\n")[2] == "今天无法检查止损：交易日历未更新到 2027 年"


def test_notices_hold_calendar_reminder_and_stale_universe(two_markets_db, tmp_path):
    end = date(2026, 12, 10)
    _seed_cn_market(benchmark_last=end, end=end, universe_as_of=date(2026, 11, 28))
    run_facts_result = _run(tmp_path, now=datetime(2026, 12, 10, 11, 0, tzinfo=UTC))
    assert run_facts_result["status"] == "ok"
    notices = _latest_run()["coverage"]["notices"]
    assert notices == ["交易日历只更新到 2026-12-31，还剩 21 天；请更新 config/calendars/sse.json",
                       "股票池快照 2026-11-28 起未更新（已 12 天，超过 10 天）"]


def test_a_fresh_universe_and_a_far_calendar_end_give_no_notices(two_markets_db, tmp_path):
    _seed_cn_market()
    assert _run(tmp_path)["status"] == "ok"
    assert data_calendar.coverage_notice(SESSION, warn_days=30) is None   # 49 days left: no reminder yet
    assert _latest_run()["coverage"]["notices"] == []


def test_collecting_run_adds_the_calendar_cross_check_first(two_markets_db, tmp_path, monkeypatch):
    _seed_cn_market()
    monkeypatch.setattr(facts_collect, "collect_daily", lambda **kwargs: [])
    monkeypatch.setattr(facts_collect, "collect_extra", lambda *args, **kwargs: [])
    monkeypatch.setattr(facts_collect, "calendar_sentences", lambda now: ["交易日历核对：一句"])
    assert _run(tmp_path, collect=True)["status"] == "ok"
    assert _latest_run()["coverage"]["notices"] == ["交易日历核对：一句"]


def test_us_run_has_no_notices_key(two_markets_db, tmp_path):
    from investment_assistant.config import AssistantConfig, V3Config

    stocks = ("AAPL", "MSFT", "NVDA", "AMZN", "GOOGL", "META", "TSLA", "INTC")
    cfg = AssistantConfig(v3=V3Config(briefs_dir=str(tmp_path / "us-briefs")))
    session, now = date(2026, 11, 4), datetime(2026, 11, 5, 3, 30, tzinfo=UTC)
    with core_tx._tx() as conn:
        for ticker in ("SPY", "QQQ", *cfg.v3.sector_etfs, *stocks):
            rows = []
            cur = session
            days = []
            while len(days) < 300:
                if data_calendar.is_trading_day(cur):
                    days.append(cur)
                cur -= timedelta(days=1)
            for i, day in enumerate(reversed(days)):
                rows.append({"price_date": day, "open": 100.0, "high": 100.0, "low": 99.0, "close": 100.0 + (i % 5) * 0.05,
                             "adj_close": 100.0 + (i % 5) * 0.05, "volume": 1_000_000, "split_factor": 1.0})
            data_repo.store_bars(conn, ticker, rows, now=now - timedelta(hours=1))
    result = run_facts(now=now, collect=False, cfg=cfg)
    assert result["status"] == "ok"
    with core_tx.read_only_tx() as conn:
        run = facts_repo.latest_run(conn, None)
    assert "notices" not in run["coverage"] and "spy_ret20" in run["market"] and "benchmark_ret20" not in run["market"]
    assert run["market"]["spy_ret20"] is not None


def test_market_view_key_follows_the_market():
    from investment_assistant.facts.market import market_view

    bars = [{"price_date": date(2026, 1, 1) + timedelta(days=i), "adj_close": 100.0 + i, "close": 100.0 + i}
            for i in range(30)]
    args = dict(session=bars[-1]["price_date"], universe_bars={}, etf_bars={}, spy_bars=bars, macro_rows={})
    us = market_view(**args)
    assert us["spy_ret20"] == pytest.approx(129 / 109 - 1) and "benchmark_ret20" not in us
    with market.use("cn"):
        cn = market_view(**args)
    assert cn["benchmark_ret20"] == us["spy_ret20"] and "spy_ret20" not in cn
