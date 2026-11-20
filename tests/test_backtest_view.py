"""The read side of the v3.6 backtest (v3.6 spec §5.6–§5.8): the visible run, the reference of a plan or a cell, one
ticker's own history and the backtest page. Runs are written through the repository; summaries come from
``summarize`` over hand-made trade rows."""

import dataclasses
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D

from backtest_view_support import (
    THROUGH, changed_signals_cfg, control_fills, fills, run_params, seed_run, trade,
)  # fmt: skip

from investment_assistant.config import AssistantConfig
from investment_assistant.data import repo as data_repo
from investment_assistant.facts import backtest_repo, checkup_repo, plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.backtest_view import (
    backtest_view, plan_reference, reference_for, ticker_history, visible_run,
)  # fmt: skip
from investment_assistant.facts.brief import render_brief
from investment_assistant.facts.view import brief_view

CFG = AssistantConfig()
TODAY = date(2026, 11, 20)
SESSION = date(2026, 11, 4)
NOW = datetime(2026, 11, 5, 3, 30, tzinfo=UTC)
ONE = ["pullback_end"]


def ref(conn, *, kinds=ONE, regime="risk_on", industry="电子", cfg=CFG, today=TODAY):
    return reference_for(conn, kinds=kinds, regime=regime, industry=industry, cfg=cfg, today=today)


def _plan(ticker="AAAA", **over):
    row = {
        "session": SESSION, "ticker": ticker, "origin": "brief", "entry_type": "zone_limit", "entry_low": D(99),
        "entry_high": D(101), "stop": D(96), "target1": D(108), "initial_stop": D(96), "atr": D(2),
        "levels_source": "host", "max_hold_sessions": 20, "valid_from": SESSION, "valid_until": date(2026, 11, 10),
        "shares": 10, "sizing": {}, "warnings": [], "thesis": "论点", "invalidation": "作废条件", "counter": "",
        "refs": [], "agent_session": "bt-test", "status": "pending", "kind": "planned", "start_session": None,
        "reviewed_through": None, "signal_kinds": ["pullback_end"],
    }  # fmt: skip
    row.update(over)
    return row


def _daily_run(conn, label="risk_on", session=SESSION):
    facts_repo.insert_run(conn, {
        "run_id": f"run-{session}", "session": session, "trigger": "scheduled", "status": "ok", "error": None,
        "market": {"label": label}, "factors": {}, "coverage": {"families": {}, "missing_bars": []},
        "holdings": [], "dropped": [], "draft_md": "", "started_at": NOW - timedelta(minutes=5), "finished_at": NOW,
    })  # fmt: skip


def _sector(conn, ticker, group):
    data_repo.insert_sector_classification(
        conn, {"ticker": ticker, "sic": "3674", "sic_description": "x", "group": group, "source": "test",
               "fetched_at": NOW - timedelta(days=1)},
    )  # fmt: skip


# ---------------------------------------------------------------- Review Focus 1: no tables, no run

def test_no_tables_and_no_run_degrade_quietly(v3_tx_before_041):
    conn = v3_tx_before_041
    assert backtest_repo.tables_ready(conn) is False
    assert visible_run(conn, CFG, today=TODAY) == (None, "no_run")
    plan = _plan()
    for out in (
        plan_reference(conn, plan, cutoff_at=NOW, cfg=CFG),
        ref(conn),
        ticker_history(conn, "AAAA", cfg=CFG, today=TODAY),
        backtest_view(conn, cfg=CFG, today=TODAY),
    ):
        assert out["status"] == "no_run" and out["note"] == "还没有回测结果" and out["run"] is None
    assert plan_reference(conn, plan, cutoff_at=NOW, cfg=CFG)["stats"] is None
    plan_repo.insert_plan(conn, plan)
    conn.commit()
    run = {"run_id": "run-1", "session": SESSION, "market": {}, "coverage": {"families": {}, "missing_bars": []},
           "checkups": []}  # fmt: skip
    view = brief_view(conn, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run)
    assert view["pending_plans"][0]["reference"]["status"] == "no_run"
    assert "历史参照" not in render_brief(view, final=True)


def test_tables_but_no_finished_run_is_no_run(v3_tx):
    assert visible_run(v3_tx, CFG, today=TODAY) == (None, "no_run")
    running = backtest_repo.start_run(v3_tx, params=run_params())
    failed = backtest_repo.start_run(v3_tx, params=run_params())
    backtest_repo.finish_run(v3_tx, failed, status="failed", through=None, summary=None, report={})
    assert running and visible_run(v3_tx, CFG, today=TODAY) == (None, "no_run")
    assert backtest_view(v3_tx, cfg=CFG, today=TODAY)["status"] == "no_run"


# ---------------------------------------------------------------- the reference

def test_reference_ok_shape(v3_tx):
    run_id = seed_run(v3_tx)
    out = ref(v3_tx)
    assert list(out) == ["status", "note", "run", "kind", "kind_text", "level", "level_text", "optimistic", "stats",
                         "control", "others"]  # fmt: skip
    assert (out["status"], out["note"]) == ("ok", None)
    assert out["run"] == {"id": run_id, "through": "2026-11-19", "stale": False}
    assert (out["kind"], out["kind_text"]) == ("pullback_end", "回调结束")
    assert (out["level"], out["level_text"], out["optimistic"]) == ("kind_regime_industry", "回调结束 × 进攻 × 电子", False)
    assert set(out["stats"]) == {
        "signals", "filled", "fill_rate", "tickers", "months", "win_rate", "avg_r", "median_r", "q1_r", "q3_r",
        "payoff", "max_losing_streak", "hold_median", "hold_q1", "hold_q3", "exits", "targets", "ret",
    }  # fmt: skip
    assert (out["stats"]["signals"], out["stats"]["filled"], out["stats"]["win_rate"], out["stats"]["avg_r"]) == (
        40, 40, "0.650", "0.30")  # fmt: skip
    assert out["control"] == {
        "level_text": "进攻 × 电子", "filled": 40, "avg_r": "-0.13", "ret20": "0.010", "edge_r": "0.43",
        "edge_ret20": "0.020",
    }
    assert out["others"] == []


def test_reference_starts_from_the_usable_level(v3_tx):
    seed_run(v3_tx, trades=[*fills(40), *fills(10, kinds=("range_breakout",))])
    no_industry = ref(v3_tx, industry=None)
    assert (no_industry["level"], no_industry["level_text"]) == ("kind", "回调结束")
    assert no_industry["control"]["level_text"] == "全部股票"
    no_regime = ref(v3_tx, regime="insufficient")  # the market label of the day could not be told
    assert (no_regime["level"], no_regime["level_text"]) == ("kind_industry", "回调结束 × 电子")
    assert no_regime["control"]["level_text"] == "电子"
    other_industry = ref(v3_tx, industry="医药")  # no cell of its own: back to the kind
    assert (other_industry["level"], other_industry["level_text"]) == ("kind", "回调结束")
    none_at_all = ref(v3_tx, kinds=["range_breakout"])  # 10 fills: the chain runs out
    assert none_at_all["status"] == "insufficient" and none_at_all["note"] == "样本不足"
    assert none_at_all["stats"] is None and none_at_all["control"] is None and none_at_all["level_text"] is None
    assert none_at_all["run"]["through"] == "2026-11-19"  # the run is still named


def test_changed_signal_params_hide_the_numbers(v3_tx):
    run_id = seed_run(v3_tx)
    out = ref(v3_tx, cfg=changed_signals_cfg())
    assert (out["status"], out["note"]) == ("stale_params", "信号参数已变，需要重跑回测")
    assert out["stats"] is None and out["control"] is None and out["level_text"] is None
    assert out["run"]["id"] == run_id
    assert visible_run(v3_tx, changed_signals_cfg(), today=TODAY)[1] == "stale_params"
    assert ticker_history(v3_tx, "T1", cfg=changed_signals_cfg(), today=TODAY)["status"] == "stale_params"
    page = backtest_view(v3_tx, cfg=changed_signals_cfg(), today=TODAY)
    assert page["status"] == "stale_params" and page["run"]["id"] == run_id and page["by_kind"] == []
    assert ref(v3_tx)["status"] == "ok"  # the unchanged configuration still reads it


def test_a_changed_cost_or_holding_parameter_also_hides_the_numbers(v3_tx):
    seed_run(v3_tx)
    for backtest in (
        dataclasses.replace(CFG.backtest, slippage=0.001),
        dataclasses.replace(CFG.backtest, hold_cap=100),
        dataclasses.replace(CFG.backtest, control_stop_atr=3.0),
    ):
        assert ref(v3_tx, cfg=dataclasses.replace(CFG, backtest=backtest))["status"] == "stale_params"
    assert ref(v3_tx, cfg=dataclasses.replace(CFG, v3=dataclasses.replace(CFG.v3, valid_sessions=6)))[
        "status"] == "stale_params"  # fmt: skip
    same = dataclasses.replace(CFG, backtest=dataclasses.replace(CFG.backtest, slippage=0.0005, control_stop_atr=2))
    assert ref(v3_tx, cfg=same)["status"] == "ok"  # 0.0005 and "0.0005", 2 and 2.0 are the same value


def test_a_run_made_with_the_old_fill_rule_is_stale(v3_tx):
    for key, value in (("zone_fill", None), ("zone_fill", False)):
        params = {name: val for name, val in run_params().items() if name != "zone_fill"}
        if value is not None:
            params["zone_fill"] = value
        seed_run(v3_tx, params=params)
        assert ref(v3_tx)["status"] == "stale_params", (key, value)
    seed_run(v3_tx)
    assert ref(v3_tx)["status"] == "ok"


def test_min_sample_and_the_sampling_parameters_are_part_of_the_params_check(v3_tx):
    seed_run(v3_tx)
    for backtest in (
        dataclasses.replace(CFG.backtest, min_sample=20),
        dataclasses.replace(CFG.backtest, control_per_year=5),
        dataclasses.replace(CFG.backtest, control_seed=1),
        dataclasses.replace(CFG.backtest, start="2017-01-01"),
    ):
        assert ref(v3_tx, cfg=dataclasses.replace(CFG, backtest=backtest))["status"] == "stale_params", backtest
    # the run records the first session on or after the configured start (2016-01-01 is a holiday)
    on_the_holiday = dataclasses.replace(CFG, backtest=dataclasses.replace(CFG.backtest, start="2016-01-02"))
    assert ref(v3_tx, cfg=on_the_holiday)["status"] == "ok"  # still the session of 2016-01-04
    # a run recorded without one of these keys cannot be said to match
    for key in ("min_sample", "control_per_year", "control_seed", "start"):
        params = {name: value for name, value in run_params().items() if name != key}
        seed_run(v3_tx, params=params)
        assert ref(v3_tx)["status"] == "stale_params", key
    seed_run(v3_tx)  # the newest complete run is visible again
    assert ref(v3_tx)["status"] == "ok"


def test_run_older_than_90_days_is_flagged_not_hidden(v3_tx):
    seed_run(v3_tx, through=TODAY - timedelta(days=91))
    old = ref(v3_tx)
    assert old["status"] == "ok" and old["run"]["stale"] is True and old["stats"] is not None
    assert backtest_view(v3_tx, cfg=CFG, today=TODAY)["run"]["stale"] is True
    seed_run(v3_tx, through=TODAY - timedelta(days=90))  # the newest run is the visible one
    assert ref(v3_tx)["run"]["stale"] is False


def test_oversold_base_is_marked_optimistic(v3_tx):
    seed_run(v3_tx, trades=[*fills(40), *fills(40, kinds=("oversold_base",))])
    assert ref(v3_tx, kinds=["oversold_base"])["optimistic"] is True
    assert ref(v3_tx)["optimistic"] is False
    assert ref(v3_tx, kinds=["oversold_base"], industry=None)["optimistic"] is True


def test_others_lists_the_remaining_kinds(v3_tx):
    seed_run(v3_tx, trades=[*fills(40), *fills(40, kinds=("range_breakout",)), *fills(10, kinds=("oversold_base",))])
    out = ref(v3_tx, kinds=["pullback_end", "range_breakout", "oversold_base"])
    assert out["kind"] == "pullback_end"
    assert out["others"] == [
        {"kind": "range_breakout", "kind_text": "整理突破", "level": "kind_regime_industry",
         "level_text": "整理突破 × 进攻 × 电子", "signals": 40, "avg_r": "0.30"},
        {"kind": "oversold_base", "kind_text": "超跌企稳", "level": None, "level_text": None, "signals": 10,
         "avg_r": None},  # no usable level: no number, no level
    ]
    both = ref(v3_tx, kinds=["pullback_end", "range_breakout"], industry=None)
    assert both["others"][0]["signals"] == 40 and both["others"][0]["level_text"] == "整理突破"  # each names its own
    # another kind may sit at another level than the main one
    trades = [*fills(40), *fills(35, kinds=("range_breakout",), regime="neutral")]
    seed_run(v3_tx, trades=trades)
    mixed = ref(v3_tx, kinds=["pullback_end", "range_breakout"], regime="risk_on")
    assert mixed["level_text"] == "回调结束 × 进攻 × 电子"
    assert (mixed["others"][0]["level"], mixed["others"][0]["level_text"]) == ("kind_industry", "整理突破 × 电子")


def test_kinds_must_be_buy_signals(v3_tx):
    import pytest

    seed_run(v3_tx)
    for bad in (["trend_break"], ["nonsense"], []):
        with pytest.raises(ValueError, match="invalid_argument"):
            ref(v3_tx, kinds=bad)


def test_plan_without_signal_kinds(v3_tx):
    seed_run(v3_tx)
    for kinds in (None, [], ["trend_break"]):
        out = plan_reference(v3_tx, _plan(signal_kinds=kinds), cutoff_at=NOW, cfg=CFG)
        assert (out["status"], out["note"]) == ("insufficient", "这份计划不是由买入信号生成的")
        assert out["stats"] is None and out["control"] is None and out["run"]["through"] == "2026-11-19"
        assert out["kind"] is None  # the brief prints no line for such a plan


def test_plan_reference_reads_the_market_label_of_the_saving_day_and_the_industry(v3_tx):
    seed_run(v3_tx)
    _daily_run(v3_tx, "risk_on")
    _sector(v3_tx, "AAAA", "电子")
    out = plan_reference(v3_tx, _plan(), cutoff_at=NOW, cfg=CFG)
    assert out["status"] == "ok" and out["level_text"] == "回调结束 × 进攻 × 电子"
    assert plan_reference(v3_tx, _plan("BBBB"), cutoff_at=NOW, cfg=CFG)["level_text"] == "回调结束"  # 未分类：没有「信号类型 × 市场环境」这一级
    _daily_run(v3_tx, "insufficient", session=date(2026, 11, 3))
    saved_on_that_day = plan_reference(v3_tx, _plan(session=date(2026, 11, 3)), cutoff_at=NOW, cfg=CFG)
    assert saved_on_that_day["level_text"] == "回调结束 × 电子"
    nothing_that_day = plan_reference(v3_tx, _plan(session=date(2026, 11, 2)), cutoff_at=NOW, cfg=CFG)
    assert nothing_that_day["level_text"] == "回调结束 × 电子"  # no run that day: no label, start from the industry


# ---------------------------------------------------------------- one ticker's own history

def test_ticker_history_latest_ten_and_total(v3_tx):
    seed_run(v3_tx, trades=[trade(900, ticker="T1")], controls=[])  # an older run is not the visible one
    many = [trade(i, ticker="T1", session=date(2025, 1, 1) + timedelta(days=i), r="-1.03") for i in range(12)]
    controls = [trade(5, ticker="T1", control=True, kinds=())]  # a control draw is not a signal of the ticker
    seed_run(v3_tx, trades=[*many, trade(30, ticker="T2")], controls=controls)
    out = ticker_history(v3_tx, "T1", cfg=CFG, today=TODAY)
    assert (out["status"], out["note"], out["total"]) == ("ok", None, 12)
    assert list(out) == ["status", "note", "run", "total", "rows"]
    assert len(out["rows"]) == 10
    assert [row["session"] for row in out["rows"]] == [(date(2025, 1, 1) + timedelta(days=i)).isoformat()
                                                       for i in range(11, 1, -1)]  # fmt: skip
    assert out["rows"][0] == {
        "session": "2025-01-12", "kinds_text": ["回调结束"], "status": "exited", "status_text": "已结束",
        "r_net": "-1.03", "sessions_held": 5, "exit_reason_text": "移动止损",
    }


def test_ticker_history_row_texts(v3_tx):
    rows = [
        trade(0, ticker="AAAA", session=date(2025, 6, 3), kinds=("range_breakout",), r="-1.0349", held=4,
              exit_reason="initial_stop"),
        trade(1, ticker="AAAA", session=date(2025, 6, 2), status="not_filled", reason="never_in_zone"),
        trade(2, ticker="AAAA", session=date(2025, 6, 1), status="unfinished"),
        trade(3, ticker="AAAA", session=date(2025, 5, 30), status="skipped", reason="active_plan",
              kinds=("pullback_end", "oversold_base")),
        trade(4, ticker="AAAA", session=date(2025, 5, 29), r="0.000", exit_reason="cap", held=252),
    ]
    seed_run(v3_tx, trades=rows, controls=[])
    out = ticker_history(v3_tx, "AAAA", cfg=CFG, today=TODAY)
    assert out["rows"][0] == {
        "session": "2025-06-03", "kinds_text": ["整理突破"], "status": "exited", "status_text": "已结束",
        "r_net": "-1.03", "sessions_held": 4, "exit_reason_text": "初始止损",
    }
    assert [(row["status_text"], row["r_net"], row["exit_reason_text"]) for row in out["rows"][1:]] == [
        ("未成交", None, None), ("进行中", None, None), ("已有计划", None, None), ("已结束", "0.00", "到上限"),
    ]
    assert out["rows"][3]["kinds_text"] == ["回调结束", "超跌企稳"]


def test_ticker_not_in_the_run(v3_tx):
    seed_run(v3_tx)
    out = ticker_history(v3_tx, "ZZZZ", cfg=CFG, today=TODAY)
    assert (out["status"], out["note"], out["total"], out["rows"]) == ("insufficient", "上次回测不含这只股票，重跑后才有", 0, [])
    assert out["run"]["through"] == "2026-11-19"


def test_ticker_in_the_run_that_never_fired_is_ok_and_empty(v3_tx):
    report = {"failed": [], "errors": {}, "tickers": ["AAAA", "QUIET"], "counts": {}}
    seed_run(v3_tx, trades=[trade(0, ticker="AAAA")], controls=[], report=report)
    out = ticker_history(v3_tx, "quiet".upper(), cfg=CFG, today=TODAY)
    assert (out["status"], out["note"], out["total"], out["rows"]) == ("ok", None, 0, [])
    assert ticker_history(v3_tx, "ZZZZ", cfg=CFG, today=TODAY)["status"] == "insufficient"


def test_a_run_without_the_ticker_list_cannot_say_the_ticker_never_fired(v3_tx):
    seed_run(v3_tx, trades=[trade(0, ticker="AAAA")], controls=[], report={"failed": [], "counts": {}})
    out = ticker_history(v3_tx, "QUIET", cfg=CFG, today=TODAY)
    assert (out["status"], out["note"]) == ("insufficient", "上次回测不含这只股票，重跑后才有")


# ---------------------------------------------------------------- the backtest page

def test_backtest_view_tables_and_notes(v3_tx):
    run_id = seed_run(v3_tx, trades=[*fills(40), *fills(10, kinds=("range_breakout",))])
    signals = checkup_repo.insert_signals(
        v3_tx,
        [{"ticker": f"L{i}", "session": date(2026, 10, 1) + timedelta(days=i), "kind": "pullback_end",
          "close": D("100")} for i in range(4)],
    )  # fmt: skip
    for row, value in zip(signals, ("0.01", "0.02", "0.03", "0.04"), strict=True):
        checkup_repo.set_return(v3_tx, row["id"], 5, D(value))
    page = backtest_view(v3_tx, cfg=CFG, today=TODAY)
    assert list(page) == ["status", "note", "run", "notes", "by_kind", "by_kind_regime", "by_kind_industry", "by_year"]
    assert (page["status"], page["note"]) == ("ok", None)
    assert page["notes"] == ["数字来自今天的成分股，偏乐观", "不含 agent 二次确认和财报回避", "规则未经样本外验证"]
    run = page["run"]
    assert list(run) == ["id", "through", "stale", "start", "pool_as_of", "pool_size", "failed", "errors",
                         "market_missing", "behind", "finished_at", "counts", "params"]  # fmt: skip
    assert (run["errors"], run["market_missing"], run["behind"]) == ([], [], [])
    assert (run["id"], run["through"], run["stale"], run["start"]) == (run_id, "2026-11-19", False, "2016-01-04")
    assert (run["pool_as_of"], run["pool_size"], run["failed"]) == ("2026-11-20", 521, ["XXXX"])
    assert run["counts"] == {"signals": 50, "controls": 40, "unfinished": 0}
    assert run["params"]["slippage"] == "0.0005" and run["params"]["signals"]["swing_k"] == "3"
    assert isinstance(run["finished_at"], str)

    by_kind = {row["kind"]: row for row in page["by_kind"]}
    pullback = by_kind["pullback_end"]
    assert list(pullback) == ["kind", "kind_text", "optimistic", "stats", "control", "live"]
    assert pullback["kind_text"] == "回调结束" and pullback["optimistic"] is False
    assert pullback["stats"]["signals"] == 40 and pullback["control"]["level_text"] == "全部股票"
    assert pullback["live"] == {
        "count": 4, "ret": {"5": "0.025", "10": None, "20": None},
        "n": {"5": 4, "10": 0, "20": 0}, "sufficient": {"5": False, "10": False, "20": False},
    }  # 4 signals are under the live score's own 10-signal rule: the mean is there, the page must not show it
    assert by_kind["range_breakout"]["stats"] is None and by_kind["range_breakout"]["control"] is None
    assert by_kind["range_breakout"]["live"] == {
        "count": 0, "ret": {"5": None, "10": None, "20": None},
        "n": {"5": 0, "10": 0, "20": 0}, "sufficient": {"5": False, "10": False, "20": False},
    }

    cells = {(row["kind"], row["regime"]): row for row in page["by_kind_regime"]}
    assert cells[("pullback_end", "risk_on")]["level_text"] == "回调结束 × 进攻"
    assert cells[("pullback_end", "risk_on")]["stats"]["signals"] == 40
    assert cells[("pullback_end", "neutral")]["stats"] is None  # no trade, so below the threshold: 样本不足
    assert cells[("range_breakout", "risk_on")]["stats"] is None
    industries = {(row["kind"], row["industry"]): row for row in page["by_kind_industry"]}
    assert industries[("pullback_end", "电子")]["level_text"] == "回调结束 × 电子"
    assert industries[("pullback_end", "电子")]["stats"]["signals"] == 40
    assert industries[("range_breakout", "电子")]["stats"] is None
    first = page["by_year"][0]
    assert first == {"year": 2020, "kind": "pullback_end", "signals": first["signals"], "filled": first["filled"],
                     "avg_r": first["avg_r"]}  # fmt: skip
    assert {row["kind"] for row in page["by_year"]} == {"pullback_end", "range_breakout"}


def test_live_score_carries_its_sample_size_and_the_sufficient_rule(v3_tx):
    """The live columns come with the number of scored signals per horizon and whether the live score's own sample
    rule (``signal_min_sample``, ``facts.watchlist.signal_stats``) is met, so the page can refuse a thin mean."""
    seed_run(v3_tx)
    signals = checkup_repo.insert_signals(
        v3_tx,
        [{"ticker": f"L{i}", "session": date(2026, 9, 1) + timedelta(days=i), "kind": "pullback_end",
          "close": D("100")} for i in range(12)],
    )  # fmt: skip
    for position, row in enumerate(signals):
        checkup_repo.set_return(v3_tx, row["id"], 5, D("0.01"))  # all twelve scored at 5 days
        if position < 3:
            checkup_repo.set_return(v3_tx, row["id"], 20, D("0.05"))  # only three at 20 days
    live = {row["kind"]: row["live"] for row in backtest_view(v3_tx, cfg=CFG, today=TODAY)["by_kind"]}["pullback_end"]
    assert live["count"] == 12
    assert live["n"] == {"5": 12, "10": 0, "20": 3}
    assert live["ret"] == {"5": "0.010", "10": None, "20": "0.050"}
    assert live["sufficient"] == {"5": True, "10": False, "20": False}  # 12 signals, but 3 scored at 20 days
    lower = dataclasses.replace(CFG, v3=dataclasses.replace(CFG.v3, signal_min_sample=3))
    low = {row["kind"]: row["live"] for row in backtest_view(v3_tx, cfg=lower, today=TODAY)["by_kind"]}["pullback_end"]
    assert low["sufficient"] == {"5": True, "10": False, "20": True}  # the threshold is the live score's, not ours


def test_backtest_view_run_lists_what_the_report_says_went_wrong(v3_tx):
    report = {
        "failed": ["XXXX"], "errors": {"ZZZZ": "bars do not line up", "BBBB": "boom"}, "market_missing": ["MKT2", "MKT1"],
        "behind": ["LATE", "ALSO"], "tickers": ["AAAA"], "counts": {"signals": 40, "controls": 40, "unfinished": 0},
    }
    seed_run(v3_tx, report=report)
    run = backtest_view(v3_tx, cfg=CFG, today=TODAY)["run"]
    assert run["failed"] == ["XXXX"]
    assert run["errors"] == ["BBBB", "ZZZZ"]  # the tickers only, sorted: the reasons stay in the report
    assert run["market_missing"] == ["MKT1", "MKT2"] and run["behind"] == ["ALSO", "LATE"]


def test_backtest_view_run_tolerates_a_report_without_these_keys(v3_tx):
    seed_run(v3_tx, report={"failed": ["XXXX"], "tickers": ["AAAA"], "counts": {}})  # an older run
    run = backtest_view(v3_tx, cfg=CFG, today=TODAY)["run"]
    assert (run["failed"], run["errors"], run["market_missing"], run["behind"]) == (["XXXX"], [], [], [])
    seed_run(v3_tx, report={})
    run = backtest_view(v3_tx, cfg=CFG, today=TODAY)["run"]
    assert (run["failed"], run["errors"], run["market_missing"], run["behind"]) == ([], [], [], [])


def test_backtest_view_rows_with_a_control(v3_tx):
    seed_run(v3_tx, trades=fills(40), controls=control_fills(40))
    page = backtest_view(v3_tx, cfg=CFG, today=TODAY)
    assert page["by_kind"][0]["control"] == {
        "level_text": "全部股票", "filled": 40, "avg_r": "-0.13", "ret20": "0.010", "edge_r": "0.43",
        "edge_ret20": "0.020",
    }
    assert THROUGH.isoformat() == page["run"]["through"]


def test_a_pending_plan_in_the_brief_carries_the_reference_line(v3_tx):
    seed_run(v3_tx)
    _daily_run(v3_tx, "risk_on")
    _sector(v3_tx, "AAAA", "电子")
    plan_repo.insert_plan(v3_tx, _plan())
    v3_tx.commit()
    run = {"run_id": "run-1", "session": SESSION, "market": {"label": "risk_on"},
           "coverage": {"families": {}, "missing_bars": []}, "checkups": []}  # fmt: skip
    view = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG, run=run)
    assert view["pending_plans"][0]["reference"]["level_text"] == "回调结束 × 进攻 × 电子"
    lines = render_brief(view, final=True).splitlines()
    assert "  - 历史参照（回调结束 × 进攻 × 电子，40 次）：胜率 65%，每笔平均 +0.30R，比对照高 0.43R；回测截至 2026-11-19" in lines
    assert changed_signals_cfg() != CFG
    stale = brief_view(v3_tx, session=SESSION, cutoff_at=NOW, cfg=changed_signals_cfg(), run=run)
    assert "  - 历史参照：信号参数已变，需要重跑回测" in render_brief(stale, final=True).splitlines()


def _brief_with_plans(conn, tickers=("AAAA",), cfg=CFG):
    for ticker in tickers:
        plan_repo.insert_plan(conn, _plan(ticker))
    conn.commit()
    run = {"run_id": "run-1", "session": SESSION, "market": {"label": "risk_on"},
           "coverage": {"families": {}, "missing_bars": []}, "checkups": []}  # fmt: skip
    return brief_view(conn, session=SESSION, cutoff_at=NOW, cfg=cfg, run=run)


def test_the_brief_survives_a_broken_summary(v3_tx):
    """A finished run whose stored summary is malformed leaves the reference out; the brief is still written and the
    daily job's transaction is not aborted."""
    _brief_with_plans(v3_tx)  # the pending plan
    for summary in ({}, {"cells": {}, "controls": {}}, {"cells": {"pullback_end||": {"signals": 1}}, "controls": {},
                                                          "tables": {"by_kind": []}}):  # fmt: skip
        run_id = backtest_repo.start_run(v3_tx, params=run_params())
        backtest_repo.finish_run(v3_tx, run_id, status="done", through=THROUGH, summary=summary, report={})
        view = _brief_with_plans(v3_tx, ())
        reference = view["pending_plans"][0]["reference"]
        assert reference["status"] in ("no_run", "ok") and (reference["status"] == "no_run") == (len(summary) < 3)
        assert "历史参照" not in render_brief(view, final=True)  # no line, whichever way it failed
        assert v3_tx.execute("SELECT 1").fetchone() == (1,)  # the transaction is still usable


def test_a_failing_sql_read_cannot_abort_the_transaction(v3_tx, monkeypatch):
    seed_run(v3_tx)

    def broken(conn, *args, **kwargs):
        conn.execute("SELECT * FROM no_such_table_for_the_test")

    monkeypatch.setattr("investment_assistant.facts.backtest_view.market_label", broken)
    view = _brief_with_plans(v3_tx)
    assert view["pending_plans"][0]["reference"]["status"] == "no_run"
    assert v3_tx.execute("SELECT 1").fetchone() == (1,)


def test_the_run_is_read_once_for_all_the_plans_of_a_brief(v3_tx, monkeypatch):
    seed_run(v3_tx)
    calls = []
    real = backtest_repo.latest_done_run
    monkeypatch.setattr(backtest_repo, "latest_done_run", lambda conn: calls.append(1) or real(conn))
    view = _brief_with_plans(v3_tx, ("AAAA", "BBBB", "CCCC"))
    assert [row["reference"]["status"] for row in view["pending_plans"]] == ["ok", "ok", "ok"]
    assert len(calls) == 1
    calls.clear()
    plan_reference(v3_tx, _plan(), cutoff_at=NOW, cfg=CFG)  # the public call without it reads once too
    assert len(calls) == 1
