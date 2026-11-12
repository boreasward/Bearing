"""v3.4 Task 9: the A-share brief (offline, the ``view`` dict is passed in): the tomorrow-before-open section, titles per
market, short names, notices, suspension, the benchmark line, and the Discord lines with the page link."""
from datetime import UTC, date, datetime
from decimal import Decimal as D

import pytest

import investment_assistant.core.market as market
from investment_assistant.core import constants
from investment_assistant.data.cn.names import NamesStore
from investment_assistant.facts import brief
from investment_assistant.facts.brief import (
    discord_lines,
    render_brief,
    render_error_brief,
    render_weekly,
    split_brief,
)

D12 = date(2026, 11, 12)
NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)
AS_OF = datetime(2026, 11, 12, 19, 0)
BUY_LINE = "买入 600036.SH 限价 23.45 300 股（计划第 2/5 天）"


@pytest.fixture(autouse=True)
def _names_dir(tmp_path, monkeypatch):
    """The short-name file lives under the A-share workbench directory: never read the real one."""
    monkeypatch.setattr(constants, "CN_WORKBENCH_DIR", tmp_path / "cn-workbench")


def _holding(**over):
    row = {
        "ticker": "600089.SH", "quantity": D(1000), "avg_cost": D("30.00"), "last_close": 31.2, "pnl_pct": 0.04,
        "stop": D("28.00"), "to_stop_pct": 0.1026, "plan_id": 1, "kind": "adopted", "trailing": False,
        "unrealized_pnl": 1200.0, "held_sessions": 2,
        "next_action": {"kind": "hold", "text": "继续持有", "stop": D("28.00"), "reason": None},
        "stop_order_status": "confirmed", "review": None, "suspended": False,
    }
    row.update(over)
    return row


def _cn_view(**over):
    row = {
        "session": D12, "as_of": AS_OF, "top_n": 5, "first_run": False,
        "today_actions": [{"ticker": "600089.SH", "text": "止损已触及，未见卖出记录"}],
        "summary": "一句话总结。",
        "changes": {"new_plans": [], "ended_plans": [], "holding_changes": [], "new_count": 0, "dropped_count": 0},
        "market": {"label": "neutral", "regime_tier": "neutral", "breadth": {}, "benchmark_ret20": 0.021, "etf_table": []},
        "holdings": [_holding()],
        "pending_plans": [],
        "candidates": [],
        "dropped": [],
        "account": None,
        "coverage": {"families": {}, "missing_bars": []},
        "unresolved": {"missing_bars": [], "agenda": []},
        "footer": {"runtime": "rt", "provider": "p", "model": "m", "usage": {}, "elapsed_seconds": 3, "note": None},
        "tomorrow": {"lines": [BUY_LINE, "卖出 600089.SH 开盘卖出 1000 股（原因：论点失效）"], "rows": [], "unchanged_stops": 0},
        "notices": [],
    }
    row.update(over)
    return row


def _us_view():
    return {
        "session": date(2026, 11, 4), "as_of": datetime(2026, 11, 5, 8, 30), "top_n": 5, "first_run": False,
        "today_actions": [{"ticker": "AAPL", "text": "止损已触及，未见卖出记录"}], "summary": None,
        "changes": {"new_plans": [], "ended_plans": [], "holding_changes": [], "new_count": 0, "dropped_count": 0},
        "market": {"label": "neutral", "regime_tier": "neutral", "breadth": {}, "spy_ret20": -0.013, "etf_table": []},
        "holdings": [], "pending_plans": [], "candidates": [], "dropped": [], "account": None,
        "coverage": {"families": {}, "missing_bars": []}, "unresolved": {"missing_bars": [], "agenda": []},
        "footer": {},
    }


def test_cn_draft_has_the_tomorrow_section_and_no_today_actions_even_without_a_model():          # M14
    with market.use("cn"):
        text = render_brief(
            _cn_view(tomorrow={"lines": [BUY_LINE], "rows": [], "unchanged_stops": 0}, summary=None, footer={}),
            final=False,
        )
    assert "## 明天开盘前\n- 买入 600036.SH" in text and "## 今日操作" not in text
    assert text.startswith("# A 股简报 · 2026-11-12\n二次确认未完成")
    # the final brief carries it too, and it comes where the US brief has its today-actions section
    with market.use("cn"):
        final = render_brief(_cn_view(), final=True)
    headings = [line for line in final.splitlines() if line.startswith("## ")]
    assert headings[:2] == ["## 明天开盘前", "## 一句话"] and "## 今日操作" not in final
    assert "- 卖出 600089.SH 开盘卖出 1000 股（原因：论点失效）" in final


def test_us_brief_never_has_the_tomorrow_section_and_keeps_its_title():
    text = render_brief({**_us_view(), "tomorrow": {"lines": ["x"]}, "notices": ["y"]}, final=True)
    assert "## 明天开盘前" not in text and "## 提醒" not in text
    assert text.startswith("# 简报 · 2026-11-04") and "## 今日操作\n- AAPL：止损已触及，未见卖出记录" in text


def test_titles_of_error_and_weekly_briefs_carry_the_market_label_in_cn_only():
    weekly = {"week_start": date(2026, 11, 9), "week_end": D12, "ended": 0}
    with market.use("cn"):
        assert render_error_brief(session=D12, as_of=NOW, error="x", has_holdings=False).startswith("# A 股简报 · 2026-11-12")
        assert render_weekly(weekly, as_of=NOW).startswith("# A 股周报 · 2026-11-09–2026-11-12")
    assert render_error_brief(session=D12, as_of=NOW, error="x", has_holdings=False).startswith("# 简报 · 2026-11-12")
    assert render_weekly(weekly, as_of=NOW).startswith("# 周报 · 2026-11-09–2026-11-12")


def test_brief_decorates_cn_tickers_with_short_names_exactly_once(tmp_path):             # M18：代码带中文简称
    NamesStore().update({"600089.SH": "特变电工", "600036.SH": "招商银行"})
    with market.use("cn"):
        text = render_brief(_cn_view(), final=True)
        again = render_brief(_cn_view(summary="600089.SH 特变电工今天无事。"), final=True)
    assert "- 买入 600036.SH 招商银行 限价 23.45 300 股" in text
    assert "- 600089.SH 特变电工：" in text and "600089.SH 特变电工 特变电工" not in text
    assert "600089.SH 特变电工今天无事。" in again and "特变电工 特变电工" not in again
    # the US brief is never touched by the short-name file
    assert "招商银行" not in render_brief(_us_view(), final=True)


def test_notices_section_appears_only_when_there_are_notices():
    with market.use("cn"):
        none = render_brief(_cn_view(notices=[]), final=True)
        some = render_brief(_cn_view(notices=["沪深 300 成分快照 12 天未更新", "交易日历只到 2026-12-31"]), final=True)
    assert "## 提醒" not in none
    block = "## 提醒\n- 沪深 300 成分快照 12 天未更新\n- 交易日历只到 2026-12-31\n\n数据截至 2026-11-12 收盘"
    assert block in some                                                                       # right before the footer


def test_split_brief_reads_the_new_sections():
    with market.use("cn"):
        parts = split_brief(render_brief(_cn_view(notices=["快照过期"]), final=True))
    keys = [section["key"] for section in parts["sections"]]
    assert keys[0] == "tomorrow" and keys[-1] == "notices"
    by_key = {section["key"]: section for section in parts["sections"]}
    assert by_key["tomorrow"]["title"] == "明天开盘前" and by_key["tomorrow"]["markdown"].startswith("- 买入 600036.SH")
    assert by_key["notices"]["markdown"] == "- 快照过期" and parts["footer"].startswith("数据截至 2026-11-12")
    assert [title for key, title in brief.SECTION_TITLES if key in ("tomorrow", "notices")] == ["明天开盘前", "提醒"]


def test_suspended_holding_line_says_suspended():
    with market.use("cn"):
        text = render_brief(
            _cn_view(holdings=[_holding(ticker="000725.SZ", suspended=True,
                                        next_action={"kind": "suspended", "text": "停牌，复牌当天按正常口径检查止损",
                                                     "stop": D("4.00"), "reason": None}),
                               _holding()]),
            final=True)
    assert "- 000725.SZ：停牌，复牌当天按正常口径检查止损，止损 28.00，浮动盈亏 1200.00（+4.0%），已持有 2 个交易日。（停牌）" in text
    assert "- 600089.SH：继续持有，止损 28.00，浮动盈亏 1200.00（+4.0%），已持有 2 个交易日。\n" in text   # not suspended: no suffix


def test_market_line_reads_benchmark_ret20_in_cn():
    with market.use("cn"):
        assert "- 沪深 300 20 日 +2.1%" in render_brief(_cn_view(), final=True)
        empty = {"label": "neutral", "regime_tier": "neutral", "breadth": {}, "etf_table": []}
        assert "- 沪深 300 20 日样本不足" in render_brief(_cn_view(market=empty), final=True)
        # a market view that carries both keys keeps the old key first (the US one)
        both = {**empty, "spy_ret20": 0.05, "benchmark_ret20": 0.021}
        assert "- 沪深 300 20 日 +5.0%" in render_brief(_cn_view(market=both), final=True)
    assert "- SPY 20 日 -1.3%" in render_brief(_us_view(), final=True)


def test_discord_lines_lead_with_tomorrow_in_cn_and_page_link_only_when_configured():
    NamesStore().update({"600036.SH": "招商银行"})
    with market.use("cn"):
        plain = discord_lines(_cn_view(), brief_path="/x/briefs/cn/2026-11-12.md", page_base_url="")
        assert plain[0].startswith("买入 600036.SH 招商银行 限价 23.45")
        assert plain[1] == "卖出 600089.SH 开盘卖出 1000 股（原因：论点失效）"
        assert all(not line.startswith("今日操作") and "止损已触及，未见卖出记录" not in line for line in plain)
        assert plain[-1] == "简报文件：/x/briefs/cn/2026-11-12.md" and not any(l.startswith("页面：") for l in plain)
        linked = discord_lines(_cn_view(), brief_path="/x/briefs/cn/2026-11-12.md", page_base_url="http://127.0.0.1:8765")
        assert linked[-1] == "页面：http://127.0.0.1:8765/#cn/today" and linked[:-1] == plain
        assert discord_lines(_cn_view(), brief_path="/p", page_base_url="http://h:1/")[-1] == "页面：http://h:1/#cn/today"
    assert all(not line.startswith("页面：") for line in discord_lines(_us_view(), brief_path="/x/2026-11-12.md", page_base_url=""))
    us = discord_lines(_us_view(), brief_path="/x/2026-11-12.md", page_base_url="http://127.0.0.1:8765")
    assert us[0] == "AAPL：止损已触及，未见卖出记录" and us[-1] == "页面：http://127.0.0.1:8765/#today"
    assert us[:-1] == discord_lines(_us_view(), brief_path="/x/2026-11-12.md")


def test_cn_discord_without_a_tomorrow_key_has_no_action_lines():
    view = _cn_view()
    del view["tomorrow"]
    with market.use("cn"):
        assert discord_lines(view, brief_path="/p") == ["一句话总结。", "600089.SH：继续持有", "简报文件：/p"]
