"""The v3 facts job end to end: the market chain, the plan review and the check-ups in one transaction, the
persisted run with its check-ups and signals, the draft file and the CLI codes."""

import json
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal
from pathlib import Path

from checkup_support import plan_row, quiet_shape, signal_shape, store, watch

from investment_assistant.config import AssistantConfig, V3Config
from investment_assistant.core import tx as core_tx
from investment_assistant.data import collect as data_collect
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts import collect as facts_collect
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.__main__ import main
from investment_assistant.facts.brief import SECTION_TITLES
from investment_assistant.facts.job import run_facts

NOW = datetime(2026, 11, 5, 3, 30, tzinfo=UTC)  # 北京 11:30；NYSE 最近收盘 = 2026-11-04（周三）
SESSION = date(2026, 11, 4)
STOCKS = ("AAPL", "MSFT", "NVDA", "AMZN", "GOOGL", "META", "TSLA", "INTC")  # 全在纳指 100 范围文件里
SEEN_AT = NOW - timedelta(hours=1)
TITLES = [title for _, title in SECTION_TITLES]


def cfg_with_briefs(tmp_path):
    return AssistantConfig(v3=V3Config(briefs_dir=str(tmp_path)))


def seed_bars(conn, tickers):
    """300 根日线（最后一根是 SESSION）：平静序列。"""
    for ticker in tickers:
        for i in range(300):
            close, volume = 100.0 + (i % 5) * 0.05, 1_000_000
            conn.execute(
                "INSERT INTO price_bars (ticker, price_date, open, high, low, close, adj_close, volume, "
                "source, revision, fetched_at) VALUES (%s, %s, %s, %s, %s, %s, %s, %s, 'yfinance', 1, %s)",
                (
                    ticker,
                    add_trading_days(SESSION, -(299 - i)),
                    close,
                    close,
                    round(close * 0.99, 2),
                    close,
                    close,
                    volume,
                    SEEN_AT,
                ),
            )


def market_tickers(cfg):
    return tuple(dict.fromkeys(("SPY", "QQQ", *cfg.v3.sector_etfs, *STOCKS)))  # sector_etfs 首位就是 QQQ


def seed_world(conn, cfg, *, signal_stock="WATC"):
    """市场与纳指 100 的日线、一只名单股票（当天有回调结束信号）、一只持仓（止损当天被触及）。"""
    seed_bars(conn, market_tickers(cfg))
    watch(conn, signal_stock)
    store(conn, signal_stock, signal_shape(), now=SEEN_AT)
    shape = quiet_shape()
    rows = store(conn, "HELD", shape, now=SEEN_AT)
    low = rows[-1]["low"]
    data_repo.store_bars(  # 持仓当天的最低价穿过止损 100（覆写最后一根）
        conn, "HELD", [{**rows[-1], "low": 99.0, "adj_close": rows[-1]["close"]}], now=SEEN_AT + timedelta(minutes=1)
    )
    assert low > 99.0
    plan_repo.insert_plan(
        conn,
        plan_row(
            "HELD",
            status="open",
            stop=Decimal(100),
            target1=Decimal(300),
            target2=Decimal(310),
            target3=Decimal(320),
            start_session=add_trading_days(SESSION, -3),
            reviewed_through=add_trading_days(SESSION, -1),
        ),
    )
    facts_repo.insert_trade(
        conn,
        {
            "request_id": "held-buy",
            "ticker": "HELD",
            "side": "buy",
            "quantity": 10,
            "price": Decimal(120),
            "executed_at": datetime(2026, 11, 2, 15, tzinfo=UTC),
        },
    )
    conn.commit()


def draft_of(result):
    return Path(result["draft_path"]).read_text(encoding="utf-8")


def test_run_writes_checkups_signals_and_draft(v3_tx, tmp_path):
    cfg = cfg_with_briefs(tmp_path)
    seed_world(v3_tx, cfg)

    result = run_facts(now=NOW, collect=False, cfg=cfg)

    assert result["status"] == "ok" and result["checkups"] == 2 and result["session"] == SESSION.isoformat()
    stored = {row["ticker"]: row for row in checkup_repo.checkups(v3_tx, result["run_id"])}
    assert {ticker: row["role"] for ticker, row in stored.items()} == {"HELD": "holding", "WATC": "watch"}
    assert stored["WATC"]["status"] == "ok" and stored["WATC"]["body"]["signals"][0]["kind"] == "pullback_end"
    signals = checkup_repo.signals_on(v3_tx, SESSION)
    assert [(row["ticker"], row["kind"], row["outcome"]) for row in signals] == [("WATC", "pullback_end", None)]
    run_row = facts_repo.latest_run(v3_tx, SESSION)
    assert run_row is not None and run_row["run_id"] == result["run_id"]
    assert run_row["status"] == "ok" and run_row["error"] is None and set(run_row["factors"]) == {"industry"}
    assert run_row["holdings"] and run_row["holdings"][0]["ticker"] == "HELD"
    assert v3_tx.execute("SELECT count(*) FROM v3_candidates").fetchone()[0] == 0  # 不再写名单
    assert run_row["draft_md"] == draft_of(result) and Path(result["draft_path"]).name == f"{SESSION}.draft.md"
    draft = draft_of(result)
    headings = [line[3:] for line in draft.splitlines() if line.startswith("## ")]
    # 草稿是九个章节，不是十个：「一句话」由 agent 写，只出现在最终简报里（协调者裁定）；其余九个标题齐全、顺序固定
    assert headings == [title for title in TITLES if title != "一句话"]
    assert draft.splitlines()[1] == "二次确认未完成"
    assert "- WATC：回调结束" in draft and "→ 待二次确认" in draft
    assert "HELD：止损已触及，未见卖出记录" in draft


def test_the_run_leaves_no_slots_rotation_research_or_old_rule_words(v3_tx, tmp_path):
    cfg = cfg_with_briefs(tmp_path)
    seed_world(v3_tx, cfg)

    draft = draft_of(run_facts(now=NOW, collect=False, cfg=cfg))

    for word in ("名额", "换仓", "研究", "再次上榜", "规则名单", "放量突破", "趋势回踩修复"):
        assert word not in draft


def test_checkups_are_deterministic_across_runs(v3_tx, tmp_path):
    cfg = cfg_with_briefs(tmp_path)
    seed_world(v3_tx, cfg)

    first = run_facts(now=NOW, collect=False, cfg=cfg)
    second = run_facts(now=NOW, collect=False, cfg=cfg)

    assert first["run_id"] != second["run_id"] and first["review"] == {
        "changes": first["review"]["changes"],
        "unchecked": [],
        "errors": [],
    }
    bodies = lambda run: {row["ticker"]: row["body"] for row in checkup_repo.checkups(v3_tx, run["run_id"])}  # noqa: E731
    assert bodies(first) == bodies(second)
    assert len(checkup_repo.signals_on(v3_tx, SESSION)) == 1  # 同一天重跑，信号不重复
    assert second["review"]["changes"] == []  # 同一交易日的事件已经记过


def test_extra_collection_targets_signal_stocks(v3_tx, tmp_path, monkeypatch):
    """追加采集的股票等于当天有买入信号、结果还空着的股票：已有计划的信号股不追加，没有信号的持仓与名单股也不追加。"""
    cfg = cfg_with_briefs(tmp_path)
    seed_world(v3_tx, cfg)
    watch(v3_tx, "PLNN")  # 也有信号，但已有待入场计划 → 结果预置为「已有计划」，不再追加采集
    store(v3_tx, "PLNN", signal_shape(), now=SEEN_AT)
    plan_repo.insert_plan(v3_tx, plan_row("PLNN"))
    v3_tx.commit()
    calls = []
    monkeypatch.setattr(facts_collect, "collect_daily", lambda **kw: [])
    monkeypatch.setattr(facts_collect, "collect_extra", lambda tickers, **kw: calls.append(list(tickers)) or [])

    run_facts(now=NOW, collect=True, cfg=cfg)

    assert calls == [["WATC"]]
    outcomes = {row["ticker"]: row["outcome"] for row in checkup_repo.signals_on(v3_tx, SESSION)}
    assert outcomes == {"PLNN": "active_plan", "WATC": None}


def test_universe_bars_still_feed_market_and_industry(v3_tx, tmp_path):
    """范围文件里的股票仍参与市场温度与行业强弱，但不出现在体检与信号里。"""
    cfg = cfg_with_briefs(tmp_path)
    seed_world(v3_tx, cfg)
    for ticker in STOCKS:
        v3_tx.execute(
            "INSERT INTO sector_classifications (ticker, \"group\", source, fetched_at) VALUES (%s, '半导体', 't', %s)",
            (ticker, SEEN_AT),
        )
    v3_tx.commit()

    result = run_facts(now=NOW, collect=False, cfg=cfg)

    run_row = facts_repo.latest_run(v3_tx, SESSION)
    assert run_row is not None
    assert run_row["market"]["breadth"]["eligible_50"] >= len(STOCKS)  # 纳指股票的日线算进了广度
    assert run_row["factors"]["industry"]["半导体"]["members"] == len(STOCKS)
    assert {row["ticker"] for row in checkup_repo.checkups(v3_tx, result["run_id"])} == {"HELD", "WATC"}
    assert not {row["ticker"] for row in checkup_repo.signals_on(v3_tx, SESSION)} & set(STOCKS)


def test_benchmark_missing_writes_error_run(v3_tx, tmp_path):
    cfg = cfg_with_briefs(tmp_path)
    seed_bars(v3_tx, [t for t in market_tickers(cfg) if t != "SPY"])
    v3_tx.commit()
    result = run_facts(now=NOW, collect=False, cfg=cfg)
    assert result["status"] == "error" and result["checkups"] == 0
    assert result["error"].startswith("基准日线缺失：SPY")
    run_row = facts_repo.latest_run(v3_tx, SESSION)
    assert run_row is not None and run_row["status"] == "error" and run_row["error"] == result["error"]
    assert checkup_repo.checkups(v3_tx, result["run_id"]) == []
    assert "今天没有简报：基准日线缺失" in run_row["draft_md"]
    assert "今天没有简报：基准日线缺失" in draft_of(result)
    seed_bars(v3_tx, ["SPY"])  # SPY 补上，改缺 QQQ（rules.BenchmarkMissing）
    v3_tx.execute("DELETE FROM price_bars WHERE ticker = 'QQQ'")
    v3_tx.commit()
    again = run_facts(now=NOW, collect=False, cfg=cfg)
    assert again["status"] == "error" and again["error"].startswith("基准日线缺失：QQQ")


NO_040 = "数据库还没有执行迁移 040，今天不出简报"


def test_without_migration_040_the_run_writes_the_error_brief_and_collects_nothing(v3_tx_before_040, tmp_path, monkeypatch):
    """代码已部署、迁移 040 还没跑（数据库停在 039）：事实任务一开始就查迁移记录，写错误运行与错误简报，不碰
    v3.5 才有的表，命令行退出码 1；采集也不做（先查再采）。"""
    conn = v3_tx_before_040
    cfg = cfg_with_briefs(tmp_path)
    seed_bars(conn, market_tickers(cfg))
    conn.commit()
    monkeypatch.setattr(facts_collect, "collect_daily", lambda **kw: (_ for _ in ()).throw(AssertionError("collected")))

    result = run_facts(now=NOW, collect=True, cfg=cfg)

    assert result["status"] == "error" and result["error"] == NO_040 and result["checkups"] == 0
    run_row = facts_repo.latest_run(conn, SESSION)
    assert run_row is not None and run_row["status"] == "error" and run_row["error"] == NO_040
    assert f"今天没有简报：{NO_040}" in draft_of(result)

    monkeypatch.setattr(data_collect, "wall_clock", lambda: NOW)
    assert main(["run", "--no-collect"]) == 1


def test_a_missing_migration_ledger_counts_as_not_migrated(v3_tx, tmp_path):
    v3_tx.execute("DROP TABLE schema_migrations")
    v3_tx.commit()

    result = run_facts(now=NOW, collect=False, cfg=cfg_with_briefs(tmp_path))

    assert result["status"] == "error" and result["error"] == NO_040


def test_holdings_and_coverage_reach_the_draft(v3_tx, tmp_path):
    cfg = cfg_with_briefs(tmp_path)
    seed_world(v3_tx, cfg)

    result = run_facts(now=NOW, collect=False, cfg=cfg)

    assert result["status"] == "ok"
    draft = draft_of(result)
    holdings = draft.split("## 持仓体检", 1)[1].split("##", 1)[0]
    assert "- HELD：" in holdings and "止损 100" in holdings and "浮动盈亏" in holdings
    assert "本次没有采集，用的是库里已有的数据。" in draft  # collect=False 的覆盖率一行


def test_cli_exit_codes(v3_tx, tmp_path, capsys, monkeypatch):
    cfg_path = tmp_path / "config.json"
    cfg_path.write_text(json.dumps({"v3": {"briefs_dir": str(tmp_path)}}), encoding="utf-8")
    monkeypatch.setenv("INVESTMENT_ASSISTANT_CONFIG", str(cfg_path))
    monkeypatch.setattr(data_collect, "wall_clock", lambda: NOW)  # 命令行用墙钟：钉在种子数据的交易日
    seed_bars(v3_tx, market_tickers(cfg_with_briefs(tmp_path)))
    v3_tx.commit()
    assert main(["run", "--no-collect"]) == 0
    assert json.loads(capsys.readouterr().out)["status"] == "ok"
    assert main(["show"]) == 0
    assert "# 简报 · 2026-11-04" in capsys.readouterr().out
    v3_tx.execute("DELETE FROM price_bars WHERE ticker = 'SPY'")
    v3_tx.commit()
    assert main(["run", "--no-collect"]) == 1
    assert json.loads(capsys.readouterr().out)["status"] == "error"

    def unreachable():
        raise core_tx.Unavailable("数据库未配置")

    monkeypatch.setattr(core_tx, "connection", unreachable)
    assert main(["run", "--no-collect"]) == 2
    err = capsys.readouterr().err
    assert err.startswith("数据库不可用：") and "Traceback" not in err and err.count("\n") == 1  # 只有一行，无异常栈


def test_cli_show_without_any_run(v3_tx, capsys):
    assert main(["show"]) == 1
    assert capsys.readouterr().out.strip() == "还没有运行记录。"


def test_run_facts_reviews_plans_and_writes_draft_sections(v3_tx, tmp_path):
    """A17/A6：复查步骤在草稿之前；有止损触及的持仓时草稿含「今日操作」，并标「二次确认未完成」。"""
    cfg = cfg_with_briefs(tmp_path)
    seed_world(v3_tx, cfg)

    result = run_facts(now=NOW, collect=False, cfg=cfg)

    assert result["status"] == "ok"
    events = [row["event"] for row in result["review"]["changes"]]
    assert "stop_hit" in events and result["review"]["unchecked"] == []
    saved = plan_repo.active_plan(v3_tx, "HELD")
    assert saved is not None and saved["stop_hit_session"] == SESSION
    draft = draft_of(result)
    assert draft.splitlines()[1] == "二次确认未完成"
    assert "## 今日操作" in draft and "HELD：止损已触及，未见卖出记录" in draft
    run_row = facts_repo.latest_run(v3_tx, SESSION)
    assert run_row is not None and run_row["dropped"] == []  # jsonb 空列表原样读回
    # 草稿第一段是今日操作，排在市场环境之前
    assert draft.index("## 今日操作") < draft.index("## 市场环境")


def test_a_stock_without_todays_bar_is_listed_and_does_not_stop_the_run(v3_tx, tmp_path):
    cfg = cfg_with_briefs(tmp_path)
    seed_world(v3_tx, cfg)
    watch(v3_tx, "GONE")
    store(v3_tx, "GONE", quiet_shape(), end=add_trading_days(SESSION, -1), now=SEEN_AT)
    v3_tx.commit()

    result = run_facts(now=NOW, collect=False, cfg=cfg)

    rows = {row["ticker"]: row for row in checkup_repo.checkups(v3_tx, result["run_id"])}
    assert rows["GONE"]["status"] == "no_bar" and rows["WATC"]["status"] == "ok"
    assert "- GONE：缺日线" in draft_of(result)
