"""v3.5 brief rendering (v3.5 spec §5.8): ten sections, draft vs final, error brief, Discord lines, the weekly report."""

from datetime import UTC, date, datetime
from decimal import Decimal as D

from investment_assistant.config import AssistantConfig
from investment_assistant.facts import brief, checkup_repo, plan_repo
from investment_assistant.facts.brief import (
    discord_lines,
    render_brief,
    render_error_brief,
    render_weekly,
    split_brief,
)
from investment_assistant.facts.exposure import exposure, exposure_text
from investment_assistant.facts.view import brief_view

NOW = datetime(2026, 11, 5, 3, 30, tzinfo=UTC)

SESSION = date(2026, 11, 4)
AS_OF = datetime(2026, 11, 5, 8, 30)
FOOTER_BASE = "数据截至 2026-11-04 收盘（采集于北京时间 2026-11-05 08:30）。规则未经验证，不构成投资建议。"
TITLES = (
    "今日操作", "一句话", "和昨天比变了什么", "市场环境", "持仓体检", "新信号与待入场计划", "关注名单一览",
    "信号计分", "账户", "今天下不了结论的",
)  # fmt: skip


def view(**overrides):
    row = {
        "session": SESSION,
        "as_of": AS_OF,
        "first_run": False,
        "today_actions": [{"ticker": "AAPL", "text": "止损已触及，未见卖出记录"}],
        "summary": "一句话总结。",
        "changes": {
            "new_plans": ["新计划 MSFT：回调结束"],
            "ended_plans": ["结束 TSLA：5 个交易日未买入"],
            "holding_changes": ["AAPL 止损上调至 130"],
            "trends": ["NVDA 趋势：上升 → 横盘"],
        },
        "market": {"label": "neutral", "regime_tier": "neutral", "breadth": {}, "spy_ret20": -0.013, "etf_table": []},
        "holdings": [
            {
                "ticker": "AAPL",
                "quantity": D(10),
                "avg_cost": D(105),
                "last_close": 120.0,
                "pnl_pct": 0.14,
                "stop": D(130),
                "to_stop_pct": 0.08,
                "plan_id": 8,
                "kind": "planned",
                "unrealized_pnl": 150.0,
                "held_sessions": 3,
                "next_action": {"kind": "hold", "text": "继续持有", "stop": D(130), "reason": None},
                "stop_order_status": "confirmed",
                "stage": 1,
                "next_target": {"number": 2, "price": D(140), "pct": 0.1667},
                "trend_text": "上升",
                "warning": "形态走弱",
                "review": {"verdict": "holds", "reasons": "论点仍成立"},
                "earnings_note": "财报日 12-02",
            }
        ],
        "signals": [
            {
                "ticker": "MSFT",
                "kinds": ["pullback_end"],
                "kind_texts": ["回调结束"],
                "close": D("305.00"),
                "stop": D("290.00"),
                "outcome": "planned",
                "outcome_text": "已出计划",
                "reason": None,
            },
            {
                "ticker": "NVDA",
                "kinds": ["range_breakout"],
                "kind_texts": ["整理突破"],
                "close": D("120.00"),
                "stop": D("110.00"),
                "outcome": None,
                "outcome_text": None,
                "reason": None,
            },
            {
                "ticker": "AMD",
                "kinds": ["oversold_base"],
                "kind_texts": ["超跌企稳"],
                "close": D("90.00"),
                "stop": D("80.00"),
                "outcome": "earnings",
                "outcome_text": "财报临近，不出计划",
                "reason": "财报临近，不出计划",
            },
        ],
        "pending_plans": [
            {
                "ticker": "MSFT",
                "day": 2,
                "entry_low": D(300),
                "entry_high": D(310),
                "stop": D(290),
                "target1": D(340),
                "target2": D(350),
                "target3": D(365),
                "shares": 20,
                "valid_until": date(2026, 11, 10),
                "signal_kinds": ["回调结束"],
                "short_amount": None,
            }
        ],
        "watchlist": [
            {
                "ticker": "MSFT",
                "role": "watch",
                "industry": "软件",
                "status": "ok",
                "trend_text": "上升",
                "signals": ["回调结束"],
                "above": {"price": "340.00", "text": "波段高点", "pct": D("0.1148")},
                "below": {"price": "290.00", "text": "20 日线", "pct": D("-0.0492")},
            },
            {
                "ticker": "IBM",
                "role": "watch",
                "industry": None,
                "status": "no_bar",
                "trend_text": "数据不足",
                "signals": [],
                "above": None,
                "below": None,
            },
        ],
        "stats": [
            {
                "kind": "pullback_end",
                "text": "回调结束",
                "count": 12,
                "sufficient": True,
                "horizons": {
                    "5": {"n": 10, "wins": 6, "mean": D("0.0123")},
                    "10": {"n": 8, "wins": 5, "mean": D("0.0210")},
                    "20": {"n": 0, "wins": 0, "mean": None},
                },
            },
            {
                "kind": "range_breakout",
                "text": "整理突破",
                "count": 3,
                "sufficient": False,
                "horizons": {"5": {"n": 1, "wins": 1, "mean": D("0.02")}},
            },
        ],
        "account": {"cash": D(9398), "equity": D(12698), "unrealized_pnl": D("299.4"), "realized_pnl": D("398.6")},
        "coverage": {
            "families": {
                "bars": {"total": 138, "ok": 130, "missing": [{"target": "IBM", "reason": "x"}], "skipped": None}
            },
            "missing_bars": ["IBM"],
        },
        "unresolved": {"missing_bars": ["IBM"], "agenda": ["AAPL 持仓复查"], "signals": []},
        "footer": {
            "runtime": "rt-1",
            "provider": "prov",
            "model": "m-1",
            "usage": {"input": 1200, "output": 340},
            "elapsed_seconds": 95,
            "note": None,
        },
    }
    row.update(overrides)
    return row


def _section(text, title):
    return next(s["markdown"] for s in split_brief(text)["sections"] if s["title"] == title)


def test_ten_section_titles_are_exact_and_in_order():
    assert tuple(title for _, title in brief.SECTION_TITLES) == TITLES
    assert [key for key, _ in brief.SECTION_TITLES] == [
        "actions", "summary", "changes", "market", "holdings", "signals", "watchlist", "stats", "account",
        "unresolved",
    ]  # fmt: skip
    headings = [line[3:] for line in render_brief(view(), final=True).splitlines() if line.startswith("## ")]
    assert tuple(headings) == TITLES


def test_today_actions_section_first_or_absent():
    text = render_brief(view(), final=True)
    headings = [line for line in text.splitlines() if line.startswith("## ")]
    assert headings[0] == "## 今日操作"
    assert "- AAPL：止损已触及，未见卖出记录" in text
    # 没有内容时整段不出现（spec §11 第 0 段）
    empty = render_brief(view(today_actions=[]), final=True)
    assert "今日操作" not in empty


def test_no_changes_says_so():
    text = render_brief(view(changes=None), final=True)
    assert "没有变化" in text
    first_run = render_brief(view(first_run=True, changes=None), final=True)
    assert "首次运行" in first_run and "没有变化" not in first_run
    changed = render_brief(view(), final=True)
    assert "新计划 MSFT：回调结束" in changed and "NVDA 趋势：上升 → 横盘" in changed
    assert "名单新上榜" not in changed
    only_trend = render_brief(view(changes={"trends": ["NVDA 趋势：上升 → 横盘"]}), final=True)
    assert "没有变化" not in only_trend


def test_draft_marks_unfinished_and_hides_agent_parts():
    draft = render_brief(view(), final=False)
    assert draft.splitlines()[1] == "二次确认未完成"
    assert "## 一句话" not in draft and "一句话总结。" not in draft
    assert "复查：" not in draft  # 持仓体检段的复查结论不出现
    assert "已出计划" not in draft  # agent 给的信号结果不出现
    assert "- MSFT：回调结束，收盘 305.00，信号止损 290.00 → 待二次确认" in draft
    assert "财报临近，不出计划" in draft  # 宿主预置的结果照写
    final = render_brief(view(), final=True)
    assert "二次确认未完成" not in final
    assert "## 一句话" in final and "一句话总结。" in final
    assert "复查：成立——论点仍成立" in final
    assert "- MSFT：回调结束，收盘 305.00，信号止损 290.00 → 已出计划" in final
    assert "- NVDA：整理突破，收盘 120.00，信号止损 110.00 → 待二次确认" in final


def test_footer_has_disclaimer_and_model():
    final = render_brief(view(), final=True)
    assert FOOTER_BASE in final
    assert "模型 m-1" in final and "规则未经验证，不构成投资建议" in final
    assert "耗时 95 秒" in final and "token" in final
    no_model = render_brief(view(footer={"runtime": None, "provider": None, "model": None}), final=True)
    assert FOOTER_BASE in no_model and "未选定模型，二次确认未做" in no_model
    draft = render_brief(view(), final=False)
    assert FOOTER_BASE in draft and "m-1" not in draft.split(FOOTER_BASE)[-1]


def test_error_brief_leads_with_stop_warning_when_holding():
    text = render_error_brief(session=SESSION, as_of=AS_OF, error="数据库不可达", has_holdings=True)
    lines = text.splitlines()
    assert lines[0] == "# 简报 · 2026-11-04"
    assert lines[2] == "今天无法检查止损：数据库不可达"  # 有持仓时第一行
    assert FOOTER_BASE in text
    no_holdings = render_error_brief(session=SESSION, as_of=AS_OF, error="数据库不可达", has_holdings=False)
    assert "今天无法检查止损" not in no_holdings
    assert "今天没有简报：数据库不可达" in no_holdings


def test_no_downgrade_word():
    for kwargs, final in (
        ({}, True),
        ({}, False),
        (
            {
                "today_actions": [],
                "changes": None,
                "pending_plans": [],
                "signals": [],
                "unresolved": {"missing_bars": [], "agenda": [], "signals": []},
            },
            True,
        ),
    ):
        assert "降级" not in render_brief(view(**kwargs), final=final)
    assert "降级" not in render_error_brief(session=SESSION, as_of=AS_OF, error="基准日线缺失：SPY", has_holdings=True)


def test_discord_lines_order():
    lines = discord_lines(view(), brief_path="/tmp/briefs/2026-11-04.md")
    # 顺序：今日操作 → 一句话 → 持仓操作各一行 → 新信号各一行 → 新计划 / 结束的计划 → 文件位置
    assert lines[0] == "AAPL：止损已触及，未见卖出记录"
    assert lines[1] == "一句话总结。"
    assert lines[2] == "AAPL：继续持有"
    assert lines[3] == "新信号 MSFT：回调结束 → 已出计划"
    assert lines[4] == "新信号 NVDA：整理突破"
    assert lines[5] == "新信号 AMD：超跌企稳 → 财报临近，不出计划"
    assert lines[6] == "新计划：新计划 MSFT：回调结束"
    assert lines[7] == "结束的计划：结束 TSLA：5 个交易日未买入"
    assert lines[-1] == "简报文件：/tmp/briefs/2026-11-04.md"
    assert len(lines) == 9


def test_signal_section_without_signals_and_pending_plans_says_so():
    text = render_brief(view(signals=[], pending_plans=[]), final=True)
    lines = _section(text, "新信号与待入场计划").splitlines()
    assert lines == ["今天没有新的买入信号。", "今天没有待入场计划。"]


def test_unprocessed_signal_line_and_reason():
    row = {**view()["signals"][1], "outcome": "unprocessed", "outcome_text": "未处理"}
    final = render_brief(view(signals=[row]), final=True)
    assert "- NVDA：整理突破，收盘 120.00，信号止损 110.00 → 未处理" in final
    vetoed = {**row, "outcome": "vetoed", "outcome_text": "已否决", "reason": "消息面有反证"}
    assert "→ 已否决（消息面有反证）" in render_brief(view(signals=[vetoed]), final=True)
    assert "已否决" not in render_brief(view(signals=[vetoed]), final=False)


def test_short_of_room_is_spelled_out():
    plan = {**view()["pending_plans"][0], "short_amount": D("1234.5")}
    text = render_brief(view(pending_plans=[plan]), final=True)
    line = next(row for row in text.splitlines() if row.startswith("- MSFT（第"))
    assert line.endswith("，钱不够，差 1234.50 美元")
    assert "钱不够" not in render_brief(view(), final=True)


def test_pending_line_names_the_three_targets_and_the_signal():
    line = next(row for row in render_brief(view(), final=True).splitlines() if row.startswith("- MSFT（第"))
    assert line == (
        "- MSFT（第 2 天，回调结束）：入场 300.00–310.00，止损 290.00，目标 340.00/350.00/365.00，20 股，有效至 2026-11-10"
    )


def _reference(status="ok", **over):
    """A plan reference in the interface contract's shape (the sample of the plan, 回调结束 × 进攻 × 电子)."""
    row = {
        "status": status, "note": None, "run": {"id": 3, "through": "2026-11-19", "stale": False},
        "kind": "pullback_end", "kind_text": "回调结束", "level": "kind_regime_industry",
        "level_text": "回调结束 × 进攻 × 电子", "optimistic": False,
        "stats": {"signals": 132, "filled": 96, "win_rate": "0.430", "avg_r": "0.52"},
        "control": {"level_text": "进攻 × 电子", "filled": 310, "avg_r": "0.12", "ret20": "0.011", "edge_r": "0.40",
                    "edge_ret20": "0.020"},
        "others": [],
    }  # fmt: skip
    row.update(over)
    return row


def _under_the_plan(reference):
    """The lines of the signals section from the pending plan on (the plan's own line first)."""
    plan = {**view()["pending_plans"][0], "reference": reference}
    lines = _section(render_brief(view(pending_plans=[plan]), final=True), "新信号与待入场计划").splitlines()
    start = next(i for i, row in enumerate(lines) if row.startswith("- MSFT（第"))
    return lines[start + 1 :]


def test_pending_plan_gets_one_reference_line():
    assert _under_the_plan(_reference()) == [
        "  - 历史参照（回调结束 × 进攻 × 电子，132 次）：胜率 43%，每笔平均 +0.52R，比对照高 0.40R；回测截至 2026-11-19"
    ]
    assert _under_the_plan(_reference(optimistic=True)) == [
        "  - 历史参照（回调结束 × 进攻 × 电子，132 次）：胜率 43%，每笔平均 +0.52R，比对照高 0.40R；"
        "回测截至 2026-11-19（偏乐观）"
    ]
    assert _under_the_plan(_reference(status="stale_params", note="信号参数已变，需要重跑回测", stats=None,
                                      control=None, level_text=None)) == ["  - 历史参照：信号参数已变，需要重跑回测"]  # fmt: skip
    assert _under_the_plan(_reference(status="insufficient", note="样本不足", stats=None, control=None,
                                      level_text=None)) == ["  - 历史参照：样本不足"]  # fmt: skip
    assert _under_the_plan(_reference(status="no_run", note="还没有回测结果", run=None, stats=None, control=None,
                                      level_text=None)) == []  # fmt: skip
    # a plan that did not come from a buy signal: nothing to say, certainly not 样本不足
    assert _under_the_plan(_reference(status="insufficient", note="这份计划不是由买入信号生成的", kind=None,
                                      kind_text=None, stats=None, control=None, level_text=None)) == []  # fmt: skip
    # an ok reference whose numbers are missing prints nothing rather than failing
    assert _under_the_plan(_reference(stats={"signals": 5, "filled": 5, "win_rate": None, "avg_r": None})) == []
    assert _under_the_plan(_reference(stats=None)) == []
    assert _under_the_plan(_reference(level_text=None)) == []


def test_reference_line_signs_and_control_edge():
    worse = _reference(
        stats={"signals": 61, "filled": 45, "win_rate": "0.4444", "avg_r": "-0.31"},
        control={"level_text": "电子", "filled": 90, "avg_r": "-0.05", "ret20": "0.001", "edge_r": "-0.26",
                 "edge_ret20": "-0.004"},
        level="kind_industry", level_text="回调结束 × 电子",
    )  # fmt: skip
    assert _under_the_plan(worse) == [
        "  - 历史参照（回调结束 × 电子，61 次）：胜率 44%，每笔平均 -0.31R，比对照低 0.26R；回测截至 2026-11-19"
    ]
    even = _reference(
        stats={"signals": 50, "filled": 40, "win_rate": "0.500", "avg_r": "0.00"},
        control={"level_text": "全部股票", "filled": 90, "avg_r": "0.00", "ret20": "0.001", "edge_r": "0.00",
                 "edge_ret20": None},
    )  # fmt: skip
    assert _under_the_plan(even)[0].endswith("每笔平均 0.00R，与对照持平；回测截至 2026-11-19")
    alone = _reference(control=None, level="kind", level_text="回调结束")
    assert _under_the_plan(alone) == ["  - 历史参照（回调结束，132 次）：胜率 43%，每笔平均 +0.52R；回测截至 2026-11-19"]


def test_reference_line_names_the_control_level_when_it_fell_back_further_than_the_signal_group():
    def fell_back(edge, control_level, **over):
        control = {"level_text": control_level, "filled": 90, "avg_r": "0.12", "ret20": None, "edge_r": edge,
                   "edge_ret20": None}  # fmt: skip
        return _reference(control=control, **over)

    assert _under_the_plan(fell_back("0.40", "全部股票")) == [
        "  - 历史参照（回调结束 × 进攻 × 电子，132 次）：胜率 43%，每笔平均 +0.52R，比对照（全部股票）高 0.40R；"
        "回测截至 2026-11-19"
    ]
    assert "比对照（电子）低 0.26R；" in _under_the_plan(fell_back("-0.26", "电子"))[0]
    # the control at the reference's own level reads as before, whatever that level is
    assert "，比对照高 0.40R；" in _under_the_plan(fell_back("0.40", "进攻 × 电子"))[0]
    kind_industry = {"level": "kind_industry", "level_text": "回调结束 × 电子"}
    assert "，比对照低 0.26R；" in _under_the_plan(fell_back("-0.26", "电子", **kind_industry))[0]
    assert "比对照（全部股票）低 0.26R；" in _under_the_plan(fell_back("-0.26", "全部股票", **kind_industry))[0]
    alone = {"level": "kind", "level_text": "回调结束"}
    assert "，比对照高 0.40R；" in _under_the_plan(fell_back("0.40", "全部股票", **alone))[0]
    # a tie keeps the plain wording (it names no direction to qualify)
    assert "，与对照持平；" in _under_the_plan(fell_back("0.00", "全部股票"))[0]


def test_brief_is_unchanged_without_a_run(v3_tx):
    """没有回测结果时简报与加这一行之前逐字节相同：待入场计划行之下没有任何新行。"""
    plan_repo.insert_plan(
        v3_tx,
        {
            "session": SESSION, "ticker": "MSFT", "origin": "brief", "entry_type": "zone_limit",
            "entry_low": D(300), "entry_high": D(310), "stop": D(290), "target1": D(340), "initial_stop": D(290),
            "atr": D(6), "levels_source": "host", "max_hold_sessions": 20, "valid_from": SESSION,
            "valid_until": date(2026, 11, 10), "shares": 20, "sizing": {}, "warnings": [], "thesis": "论点",
            "invalidation": "作废条件", "counter": "", "refs": [], "agent_session": "t-brief", "status": "pending",
            "kind": "planned", "signal_kinds": ["pullback_end"], "target2": D(350), "target3": D(365),
        },
    )  # fmt: skip
    v3_tx.commit()
    run = {"run_id": "run-1", "session": SESSION, "market": {}, "coverage": {"families": {}, "missing_bars": []},
           "checkups": []}  # fmt: skip
    kw = {"session": SESSION, "cutoff_at": NOW, "cfg": AssistantConfig(), "run": run}
    shown = brief_view(v3_tx, **kw)
    assert shown["pending_plans"][0]["reference"]["status"] == "no_run"
    stripped = {**shown, "pending_plans": [{k: v for k, v in p.items() if k != "reference"} for p in shown["pending_plans"]]}
    for final in (False, True):
        text = render_brief(shown, final=final)
        assert text == render_brief(stripped, final=final)  # byte for byte
        assert "历史参照" not in text
    assert _section(render_brief(shown, final=True), "新信号与待入场计划").splitlines() == [
        "今天没有新的买入信号。",
        "- MSFT（第 1 天，回调结束）：入场 300.00–310.00，止损 290.00，目标 340.00/350.00/365.00，20 股，"
        "有效至 2026-11-10，缺日线，未复查",
    ]


def test_holding_line_has_stop_stage_next_target_trend_and_warning():
    text = render_brief(view(), final=True)
    line = next(row for row in text.splitlines() if row.startswith("- AAPL：继续持有"))
    assert "止损 130.00" in line and "已到第 1 目标位" in line
    assert "下一目标位 140.00（距 +16.7%）" in line and "趋势 上升" in line and "预警：形态走弱" in line
    assert "已持有" not in line  # 持有满 N 天的说法不再有
    done = {**view()["holdings"][0], "stage": 3, "next_target": None, "warning": None, "trend_text": None}
    line = next(
        r for r in render_brief(view(holdings=[done]), final=True).splitlines() if r.startswith("- AAPL：继续持有")
    )
    assert "已到第 3 目标位" in line and "下一目标位" not in line and "趋势" not in line and "预警" not in line


def test_watchlist_lines_one_per_stock():
    lines = _section(render_brief(view(), final=True), "关注名单一览").splitlines()
    assert lines == [
        "- MSFT（软件）：上升；信号 回调结束；上方 340.00 波段高点（+11.5%）；下方 290.00 20 日线（-4.9%）",
        "- IBM：缺日线",
    ]
    assert _section(render_brief(view(watchlist=[]), final=True), "关注名单一览") == "关注名单是空的。"


def test_stats_lines_show_small_samples_as_insufficient():
    lines = _section(render_brief(view(), final=True), "信号计分").splitlines()
    assert lines[0] == "- 回调结束：出现 12 次；5 日 10 次、6 涨、平均 +1.2%；10 日 8 次、5 涨、平均 +2.1%；20 日 0 次、0 涨、平均 —"
    assert lines[1] == "- 整理突破：样本不足（出现 3 次）"
    assert len(lines) == 2


def test_unresolved_lists_unprocessed_signals():
    unresolved = {
        "missing_bars": [],
        "agenda": [],
        "signals": ["未处理：NVDA（整理突破），当天没有结论，不出计划"],
    }
    text = render_brief(view(unresolved=unresolved), final=True)
    assert "- 未处理：NVDA（整理突破），当天没有结论，不出计划" in _section(text, "今天下不了结论的").splitlines()


def test_unprocessed_signals_are_listed(v3_tx):
    """定稿时还空着的信号：在「今天下不了结论的」里，结果记成 unprocessed；草稿里它还是一条未完成的二次确认。"""
    checkup_repo.insert_signals(
        v3_tx,
        [{"ticker": "NVDA", "session": SESSION, "kind": "range_breakout", "close": D("120"), "stop": D("110")}],
    )
    plan_repo.upsert_brief(v3_tx, {"session": SESSION, "status": "draft", "summary": "无。"})
    v3_tx.commit()
    run = {"run_id": "run-1", "session": SESSION, "market": {}, "coverage": {"families": {}, "missing_bars": []},
           "checkups": []}  # fmt: skip
    kw = {"session": SESSION, "cutoff_at": NOW, "cfg": AssistantConfig(), "run": run}

    draft = render_brief(brief_view(v3_tx, **kw), final=False)
    assert "- 未完成：二次确认 NVDA" in _section(draft, "今天下不了结论的").splitlines()

    assert checkup_repo.close_unprocessed(v3_tx, SESSION) == 1
    v3_tx.commit()
    assert checkup_repo.signals_on(v3_tx, SESSION)[0]["outcome"] == "unprocessed"
    final = render_brief(brief_view(v3_tx, **kw), final=True)
    assert "- 未处理：NVDA（整理突破），当天没有结论，不出计划" in _section(final, "今天下不了结论的").splitlines()
    assert "- NVDA：整理突破，收盘 120.00，信号止损 110.00 → 未处理" in _section(final, "新信号与待入场计划")


def test_price_text_trims_storage_zeros_without_rounding():
    from investment_assistant.core.texts import price_text

    assert price_text(D("164.130000")) == "164.13"
    assert price_text(D("40.500000")) == "40.50"
    assert price_text(D("34.457")) == "34.46"  # 取到分、四舍五入（spec §7 / B14）
    assert price_text(D("100.000000")) == "100.00"
    assert price_text(None) == "—"


def _keys(parts):
    return [section["key"] for section in parts["sections"]]


def test_split_brief_final_sections_follow_the_title_table():
    parts = brief.split_brief(render_brief(view(), final=True))
    order = [key for key, _ in brief.SECTION_TITLES]
    assert _keys(parts) == [key for key in order if key in _keys(parts)]
    assert {"changes", "market", "holdings", "signals", "watchlist", "stats", "account", "unresolved"} <= set(
        _keys(parts)
    )
    titles = dict(brief.SECTION_TITLES)
    assert all(section["title"] == titles[section["key"]] for section in parts["sections"])
    assert not any(section["markdown"].startswith("## ") for section in parts["sections"])
    assert parts["lead"] is None and parts["footer"].startswith("数据截至")
    assert "数据截至" not in parts["sections"][-1]["markdown"]


def test_split_brief_draft_drops_the_unfinished_line():
    parts = brief.split_brief(render_brief(view(), final=False))
    assert parts["lead"] is None and "summary" not in _keys(parts)


def test_split_brief_error_brief_is_lead_and_footer():
    md = render_error_brief(session=date(2026, 11, 4), as_of=NOW, error="no_bars", has_holdings=True)
    parts = brief.split_brief(md)
    assert parts["lead"] == "今天无法检查止损：no_bars" and parts["sections"] == []
    assert parts["footer"].startswith("数据截至 2026-11-04")


def test_split_brief_ignores_unknown_and_repeated_headings():
    md = (
        "# 简报 · 2026-11-04\n\n## 一句话\n第一行\n## 我的小标题\n第二行\n\n"
        "## 持仓体检\n- A\n\n## 持仓体检\n- 重复的标题留在正文\n\n数据截至 2026-11-04 收盘。\n"
    )
    parts = brief.split_brief(md)
    assert _keys(parts) == ["summary", "holdings"]
    assert parts["sections"][0]["markdown"] == "第一行\n## 我的小标题\n第二行"
    assert parts["sections"][1]["markdown"] == "- A\n\n## 持仓体检\n- 重复的标题留在正文"
    assert parts["footer"] == "数据截至 2026-11-04 收盘。"


def test_split_brief_extracts_footer_after_blank_separators():
    for separator in ("\n\n\n", "\n \n\t\n"):
        md = f"# 标题\n\n## 持仓体检\n- A{separator}数据截至 2026-11-04 收盘。\n"
        parts = brief.split_brief(md)
        assert parts["footer"] == "数据截至 2026-11-04 收盘。"
        assert parts["sections"][0]["markdown"] == "- A"


def test_split_brief_without_footer_or_body():
    assert brief.split_brief("") == {"lead": None, "sections": [], "footer": None}
    assert brief.split_brief("# 旧草稿") == {"lead": None, "sections": [], "footer": None}
    assert brief.split_brief("# 标题\r\n\r\n一段说明\r\n") == {"lead": "一段说明", "sections": [], "footer": None}
    parts = brief.split_brief("# 标题\n\n## 持仓体检\n- A\n")
    assert parts["footer"] is None and parts["sections"][0]["markdown"] == "- A"


def test_render_brief_headings_come_from_the_title_table():
    headings = [line for line in render_brief(view(), final=True).splitlines() if line.startswith("## ")]
    assert set(headings) <= {f"## {title}" for _, title in brief.SECTION_TITLES}


def test_pending_line_formats_prices_and_unsized_shares():
    """2026-11-07 上线冒烟：待入场行出现「164.130000」与「None 股」；股数没算时用固定文案。"""
    plan = {
        "ticker": "GILD",
        "day": 1,
        "entry_low": D("164.130000"),
        "entry_high": D("169.650000"),
        "stop": D("155.850000"),
        "target1": D("188.980000"),
        "target2": D("200.500000"),
        "target3": None,
        "shares": None,
        "valid_until": date(2026, 11, 13),
    }
    text = render_brief(view(pending_plans=[plan]), final=True)
    line = next(row for row in text.splitlines() if row.startswith("- GILD"))
    assert line == (
        "- GILD（第 1 天）：入场 164.13–169.65，止损 155.85，目标 188.98/200.50，未提供账户资金，未算股数，有效至 2026-11-13"
    )
    assert "None" not in text


def test_regime_line_does_not_repeat_the_same_word():
    market = {"breadth": {}, "spy_ret20": None, "etf_table": []}
    neutral = render_brief(view(market={**market, "label": "neutral", "regime_tier": "neutral"}), final=True)
    assert "- 区制：中性\n" in neutral and "中性（中性）" not in neutral
    risk_on = render_brief(view(market={**market, "label": "risk_on", "regime_tier": "favorable"}), final=True)
    assert "- 区制：进攻（有利）" in risk_on


def test_display_values_for_money_quantity_and_price():
    from investment_assistant.core.texts import money_value, price_value, quantity_value

    assert str(money_value(D("-2736.000000000000"))) == "-2736.00"
    assert str(money_value(D("12.345"))) == "12.35"
    assert money_value(None) is None
    assert str(quantity_value(D("120.000000"))) == "120"
    assert str(quantity_value(D("0.500000"))) == "0.5"
    assert str(price_value(D("75.870000"))) == "75.87"
    assert str(price_value(D("100.000000"))) == "100.00"


def test_holding_line_shows_money_to_the_cent():
    holding = {
        "ticker": "RKLB",
        "next_action": {"kind": "hold", "text": "继续持有"},
        "stop": D("44.280000"),
        "unrealized_pnl": D("-2736.000000000000"),
        "pnl_pct": -0.3005,
    }
    text = render_brief(view(holdings=[holding]), final=True)
    line = next(row for row in text.splitlines() if row.startswith("- RKLB"))
    assert "止损 44.28" in line and "浮动盈亏 -2736.00（-30.0%）" in line


def test_footer_says_usd():
    assert "金额单位美元" in render_brief(view(), final=True)
    assert "金额单位美元" in render_brief(view(), final=False)
    assert render_brief(view(), final=True).strip().endswith("金额单位美元。")


def _weekly(**over):
    row = {
        "week_start": date(2026, 11, 2),
        "week_end": date(2026, 11, 6),
        "ended": 0,
        "followed": 0,
        "deviated": 0,
        "tag_counts": {},
        "closed": [],
        "total_r": D(0),
        "not_bought": [],
        "equity_start": None,
        "equity_end": None,
        "realized_pnl": D("0.00"),
        "signals": {"total": 0, "kinds": []},
    }
    row.update(over)
    return row


def test_weekly_renders_with_no_records():
    """Review Focus 6：空周的周报照常产出，有标题与页脚。"""
    md = render_weekly(_weekly(), as_of=AS_OF)
    assert md.splitlines()[0] == "# 周报 · 2026-11-02–2026-11-06"
    assert "本周没有结束的计划" in md
    assert (
        "数据截至 2026-11-06 收盘（采集于北京时间 2026-11-05 08:30）。规则未经验证，不构成投资建议。金额单位美元。"
        in md
    )


def test_weekly_lists_closed_and_not_bought():
    weekly = _weekly(
        ended=2,
        followed=1,
        deviated=1,
        tag_counts={"早卖": 1},
        closed=[
            {"ticker": "AAPL", "r_multiple": D("1.25"), "exit_reason": "manual", "tags": ["早卖"]},
            {"ticker": "MSFT", "r_multiple": D("-0.50"), "exit_reason": "initial_stop", "tags": []},
        ],
        total_r=D("0.75"),
        not_bought=[
            {
                "ticker": "TSLA",
                "end_reason": "5 个交易日未买入",
                "hypothetical": {"status": "not_filled", "reason": "never_in_zone"},
            },
            {
                "ticker": "NVDA",
                "end_reason": "被替换",
                "hypothetical": {
                    "status": "exited",
                    "exit_session": date(2026, 11, 5),
                    "exit_price": D("32.45"),
                    "exit_reason": "trailing_stop",
                    "r_multiple": D("0.56"),
                },
            },
            {
                "ticker": "ORCL",
                "end_reason": "收盘跌破止损，未买入",
                "hypothetical": {
                    "status": "unfinished",
                    "exit_session": date(2026, 11, 6),
                    "exit_price": D("33.00"),
                    "r_multiple": D("1.25"),
                },
            },
        ],
        equity_start=D("12000.00"),
        equity_end=D("12500.50"),
        realized_pnl=D("300.00"),
        signals={
            "total": 4,
            "kinds": [
                {"kind": "pullback_end", "text": "回调结束", "count": 3, "planned": 1},
                {"kind": "range_breakout", "text": "整理突破", "count": 1, "planned": 0},
            ],
        },
    )
    md = render_weekly(weekly, as_of=AS_OF)
    assert "本周结束 2 份：照做 1 份、有偏差 1 份。" in md
    assert "偏差标签：早卖 ×1。" in md
    assert "- AAPL：R 1.25，用户自行卖出，标签：早卖" in md
    assert "- MSFT：R -0.50，初始止损，标签：无" in md
    assert "R 合计 0.75。" in md  # §5.4 的 R 合计只含已平仓，不含假设结果的 0.56
    assert "- TSLA：5 个交易日未买入，如果照做：未成交，价格未进入场区间。" in md
    assert "- NVDA：被替换，如果照做：2026-11-05 以 32.45 离场（移动止损），R 0.56。" in md
    assert "- ORCL：收盘跌破止损，未买入，如果照做：进行中（2026-11-06 收盘 33.00，R 1.25）。" in md
    assert "- 周初总资产 12000.00，周末总资产 12500.50，本周已实现盈亏 300.00。" in md
    assert "## 本周信号" in md
    assert "- 回调结束 3 次，出计划 1 次" in md and "- 整理突破 1 次" in md.splitlines()
    assert "换仓" not in md and "名单" not in md
    assert md.strip().endswith("金额单位美元。")


def test_weekly_without_signals_says_so():
    md = render_weekly(_weekly(), as_of=AS_OF)
    assert "## 本周信号\n本周没有出现信号。" in md


def test_weekly_names_the_new_exit_reasons():
    assert brief.WEEKLY_EXIT_TEXT["trend_broken"] == "趋势破坏"
    assert brief.WEEKLY_EXIT_TEXT["trailing_stop"] == "移动止损"


# ---- 仓位占比 ----


def _exposure_row(**over):
    row = exposure(equity=D(100000), market_value=D(55000), cap=D("0.8"))
    row.update(over)
    return row


def test_account_section_shows_exposure():
    row = _exposure_row()
    account = {"cash": D(9398), "equity": D(12698), "unrealized_pnl": D("299.4"), "realized_pnl": D("398.6")}
    text = render_brief(view(account={**account, "exposure": row}), final=True)
    lines = _section(text, "账户").splitlines()
    assert lines[0].startswith("- 现金 9398")
    assert lines[1] == "- 仓位占比 55.0%（上限 80%），剩余额度 $25000.00"
    assert lines[1] == f"- {exposure_text(row)}"
    assert len(lines) == 2
    # 占比偏低的提示进同一行；没有 exposure 键时账户段保持原样
    incomplete = render_brief(view(account={**account, "exposure": _exposure_row(incomplete=True)}), final=True)
    assert "（有持仓缺日线，占比偏低）" in _section(incomplete, "账户").splitlines()[1]
    assert len(_section(render_brief(view(), final=True), "账户").splitlines()) == 1


def test_brief_has_no_slots_rotation_research_or_old_rule_words():
    text = render_brief(view(), final=True) + render_brief(view(), final=False)
    for word in ("名额", "换仓", "研究", "再次上榜", "规则名单", "适合交易什么", "放量突破", "趋势回踩修复"):
        assert word not in text


def test_account_money_is_shown_to_the_cent():
    account = {"cash": D("3822.920000000000"), "equity": D("8868.429994000000"),
               "unrealized_pnl": D("-80.670006000000"), "realized_pnl": D("-1685.300000000000")}
    line = _section(render_brief(view(account=account), final=True), "账户").splitlines()[0]
    assert line == "- 现金 3822.92，总资产 8868.43，浮动盈亏 -80.67，已实现盈亏 -1685.30"


def test_review_reason_ending_with_a_full_stop_is_not_doubled():
    from investment_assistant.facts.brief import _holding_lines
    row = {"ticker": "FER", "review": {"verdict": "holds", "reasons": "催化仍在。"}, "quantity": D(23),
           "avg_cost": D("60.83")}
    line = _holding_lines([row], final=True)[0]
    assert line.endswith("复查：成立——催化仍在。") and "。。" not in line
