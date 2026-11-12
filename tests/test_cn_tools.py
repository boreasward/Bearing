"""The tool surface in the A-share market: descriptions, the three reads that differ, the condition-order
confirmation, the calendar end and a call of every tool (database tests on the two-schema fixture)."""

import re
from datetime import date
from decimal import Decimal as D

import cn_tool_support as support
import pytest

import investment_assistant.core.market as market
import investment_assistant.core.tx as core_tx
from investment_assistant.data import repo as data_repo
from investment_assistant.facts import plan_repo
from investment_assistant.toolsurface import jsonrpc
from investment_assistant.toolsurface.dispatch import CN_DESCRIPTIONS, call, describe, tool_defs
from investment_assistant.toolsurface.planning import compute_plan_levels
from investment_assistant.toolsurface.plans import confirm_stop_order
from investment_assistant.toolsurface.reads import get_filings, get_fundamentals, get_market

US_TOKENS = re.compile(r"\b(SEC|SPY|QQQ|FRED|EDGAR)\b|纳指|美元")
TOOL_NAMES = [tool.name for tool in tool_defs("chat")]
US_GET_MARKET = "读取当日市场环境：区制标签与档位、广度、SPY 20 日收益、行业 ETF 强弱表与宏观指标；每天看盘先调它。"
US_GET_FILINGS = "读取某只股票最近 days 天的 SEC 申报（类型、申报日、受理时间、条目），最多 20 条。"
US_GET_FUNDAMENTALS = "读取某只股票最近几个财季的 SEC 基本面数字（每条指标一行，最新在前），最多 40 行。"
NOTE = "A 股口径：利润表与现金流量表为单季值；长期借款、应付债券等数据源没有的科目给空值"


# ---------------------------------------------------------------- descriptions (offline)

def test_tool_descriptions_follow_the_market():
    assert "SPY" in describe("get_market") and "SEC" in describe("get_filings")
    with market.use("cn"):
        assert "沪深 300" in describe("get_market") and "公告" in describe("get_filings")
        assert "三大报表" in describe("get_fundamentals")
        assert not [name for name in TOOL_NAMES if US_TOKENS.search(describe(name))]       # M17


def test_cn_descriptions_are_verbatim_and_only_the_four_differ():
    assert CN_DESCRIPTIONS == {
        "get_market": "读取当日市场环境：区制标签与档位、广度、沪深 300 20 日收益、行业 ETF 强弱表与宏观指标"
                      "（宏观只有国债期限利差，没有信用利差）；每天看盘先调它。",
        "get_filings": "读取某只股票最近 days 天的公告列表（日期、标题、类别、PDF 链接；只有标题，没有正文），最多 20 条。",
        "get_fundamentals": "读取某只股票最近几个财季的三大报表科目（每条指标一行，最新在前；利润表与现金流量表是单季值，"
                            "数据源没有的科目给空值并写明），最多 40 行。",
        "ensure_data": "给名单外的股票补日线、资讯、公告、财报日与基本面五族数据（仅对话模式），返回各族覆盖率。",
    }
    with market.use("cn"):
        assert [describe(n) for n in TOOL_NAMES if n not in CN_DESCRIPTIONS] == \
               [t.description for t in tool_defs("chat") if t.name not in CN_DESCRIPTIONS]


def test_us_descriptions_stay_identical():                                              # the list and the strings
    assert [t.name for t in tool_defs("chat")][:3] == ["get_market", "get_candidates", "get_coverage"]
    assert len(TOOL_NAMES) == 38
    assert describe("get_market") == US_GET_MARKET and describe("get_filings") == US_GET_FILINGS
    assert describe("get_fundamentals") == US_GET_FUNDAMENTALS
    assert all(describe(t.name) == t.description for t in tool_defs("chat"))


def test_tools_list_reads_the_description_of_the_envs_market():
    with market.use("cn"):
        env = support.cn_env()
    # built in the A-share market, asked outside it: the answer still follows the env
    listed = jsonrpc.handle(env, {"jsonrpc": "2.0", "id": 1, "method": "tools/list"})["result"]["tools"]
    by_name = {tool["name"]: tool["description"] for tool in listed}
    assert by_name["get_market"] == CN_DESCRIPTIONS["get_market"]
    assert by_name["get_filings"] == CN_DESCRIPTIONS["get_filings"]
    assert by_name["get_candidates"] == next(t.description for t in tool_defs("chat") if t.name == "get_candidates")
    assert not [name for name, text in by_name.items() if US_TOKENS.search(text)]
    us_env = support.cn_env()                                                           # the default market is us
    us_listed = jsonrpc.handle(us_env, {"jsonrpc": "2.0", "id": 2, "method": "tools/list"})["result"]["tools"]
    assert {t["name"]: t["description"] for t in us_listed}["get_market"] == US_GET_MARKET


# ---------------------------------------------------------------- get_market / get_filings / get_fundamentals

def test_get_market_in_cn_has_benchmark_key_term_spread_and_no_credit_spread_source(two_markets_db):
    with market.use("cn"):
        with core_tx._tx() as conn:
            support.seed_run(conn, {**support.CN_RUN_MARKET, "macro": {
                **support.CN_RUN_MARKET["macro"], "T10Y2Y": {"value": 0.4}}})            # a stray US series is dropped
        out = get_market(support.cn_env())
    assert out["benchmark_ret20"] == 0.012 and "spy_ret20" not in out
    assert set(out["macro"]) == {"CN10Y2Y", "credit_spread"}
    assert out["macro"]["CN10Y2Y"]["value"] == 0.35
    assert out["macro"]["credit_spread"] == {"status": "no_source", "note": "没有可取的数据源"}
    assert set(out) == {"session", "calc_version", "label", "regime_tier", "breadth", "benchmark_ret20", "etf_table",
                        "macro"}
    assert out["etf_table"][0]["etf"] == "510300.SH" and out["label"] == "neutral"


def test_get_market_in_cn_without_a_stored_term_spread_still_says_no_credit_source(two_markets_db):
    with market.use("cn"):
        with core_tx._tx() as conn:
            support.seed_run(conn, {**support.CN_RUN_MARKET, "macro": None})
        out = get_market(support.cn_env())
    assert out["macro"] == {"credit_spread": {"status": "no_source", "note": "没有可取的数据源"}}


def test_get_market_in_us_is_unchanged(two_markets_db):
    with core_tx._tx() as conn:
        support.seed_run(conn, support.US_RUN_MARKET, tickers=("AAPL",), benchmark="SPY")
    out = get_market(support.cn_env())
    assert list(out) == ["session", "calc_version", "label", "regime_tier", "breadth", "spy_ret20", "etf_table",
                         "macro"]
    assert out["spy_ret20"] == 0.011 and out["macro"] == support.US_RUN_MARKET["macro"]


def test_get_filings_in_cn_reads_announcements_and_accepts_bare_codes(two_markets_db):
    with market.use("cn"):
        with core_tx._tx() as conn:
            support.seed_announcement(conn, "600089.SH")
        env = support.cn_env()
        rows = get_filings(env, ticker="600089", days=30)
        assert rows == [{"announced_on": date(2026, 10, 30), "title": "2026 年三季度报告", "category": "定期报告",
                         "url": "https://static.cninfo.com.cn/x.pdf"}]
        assert get_filings(env, ticker="600089.SH", days=30) == rows
        assert get_filings(env, ticker="600089", days=7) == []                           # 10-30 is 13 days back
        with pytest.raises(ValueError, match="invalid_ticker"):
            get_filings(env, ticker="AAPL")


def test_get_filings_in_cn_returns_the_newest_twenty_newest_first(two_markets_db):
    with market.use("cn"):
        with core_tx._tx() as conn:
            for day in range(1, 26):                                                     # 25 announcements, Oct 1..25
                support.seed_announcement(conn, "600089.SH", ann_key=f"k{day}", title=f"公告{day}",
                                          announced_on=date(2026, 10, day))
        rows = get_filings(support.cn_env(), ticker="600089", days=60)
    assert len(rows) == 20
    assert rows[0]["title"] == "公告25" and rows[-1]["title"] == "公告6"
    assert [r["announced_on"] for r in rows] == sorted((r["announced_on"] for r in rows), reverse=True)


def test_get_fundamentals_in_cn_always_notes_the_basis_and_says_when_empty(two_markets_db):
    with market.use("cn"):
        with core_tx._tx() as conn:
            support.create_observation_tables(conn)
        env = support.cn_env()
        empty = get_fundamentals(env, ticker="600089")
        assert empty == {"rows": [], "note": f"{NOTE}；没有基本面数据"}
        support.seed_fundamentals("600089.SH")
        full = get_fundamentals(env, ticker="600089.SH")
    assert full["note"] == NOTE and set(full) == {"rows", "note"}
    revenue = {r["period"]: r["value"] for r in full["rows"] if r["metric"] == "revenue"}
    assert revenue == {"2026-09-30": 160, "2026-06-30": 130, "2026-03-31": 100}                           # single-quarter values
    assert full["rows"][0]["period"] == "2026-09-30"                                      # newest first
    assert [r["value"] for r in full["rows"] if r["metric"] == "long_term_debt"] == [None]


def test_get_fundamentals_in_us_is_the_bare_rows_dict(two_markets_db):
    with core_tx._tx() as conn:
        support.create_observation_tables(conn)
    assert get_fundamentals(support.cn_env(), ticker="AAPL") == {"rows": []}


def test_get_filings_in_us_still_reads_sec_filings(two_markets_db):
    assert get_filings(support.cn_env(), ticker="AAPL") == []


# ---------------------------------------------------------------- confirm_stop_order

def _confirm_case(code: str, ticker: str, quantity: int, stop: str, price: int):
    with market.use(code):
        with core_tx._tx() as conn:
            plan = support.seed_holding(conn, ticker, quantity=quantity, stop=stop)
            other = plan_repo.insert_plan(conn, support.plan_row("000001.SZ" if code == "cn" else "MSFT",
                                                                 status="open", stop=D(stop),
                                                                 start_session=date(2026, 11, 10)))
        env = support.cn_env()
        preview = confirm_stop_order(env, plan_id=plan["id"], price=price, request_id="r1", confirmed=False)
        done = confirm_stop_order(env, plan_id=plan["id"], price=price, request_id="r1", confirmed=True)
        replay = confirm_stop_order(env, plan_id=plan["id"], price=price, request_id="r1", confirmed=True)
        no_position = confirm_stop_order(env, plan_id=other["id"], price=price, request_id="r2", confirmed=True)
        with core_tx._tx() as conn:
            stored = plan_repo.confirmed_quantities(conn, [plan["id"], other["id"]])
    return plan, other, preview, done, replay, no_position, stored


def test_confirm_stop_order_records_held_quantity_in_both_markets_and_uses_the_term(two_markets_db):
    plan, other, preview, done, replay, no_position, stored = _confirm_case("cn", "600089.SH", 1000, "28.00", 28)
    assert preview == {"write": False, "preview": "将确认 600089.SH 的条件单价位 28.00，持仓 1000 股。确认后写入。"}
    assert done["event"]["reason"] == "已确认条件单，价位 28，数量 1000 股"
    assert stored == {plan["id"]: D("1000"), other["id"]: None}                          # no position: nothing written
    assert replay["replay"] is True and replay["event"]["id"] == done["event"]["id"]
    assert no_position["event"]["reason"] == "已确认条件单，价位 28"

    plan, other, preview, done, replay, no_position, stored = _confirm_case("us", "AAPL", 10, "96.00", 96)
    assert preview["preview"].startswith("将确认 AAPL 的止损单挂单价 96")
    assert preview["preview"].endswith("，持仓 10 股。确认后写入。") and "条件单" not in preview["preview"]
    assert done["event"]["reason"] == "已确认挂单，价位 96，数量 10 股"
    assert done["event"]["after"] == {"confirmed_stop_order": "96", "stop_quantity_stale": False}   # quantity stays out
    assert stored == {plan["id"]: D("10"), other["id"]: None}                            # the new column is written too
    assert no_position["event"]["reason"] == "已确认挂单，价位 96"


# ---------------------------------------------------------------- calendar end

def test_plan_levels_across_calendar_end_reports_not_covered(two_markets_db):             # Review Focus 3
    end = date(2026, 12, 29)
    with market.use("cn"):
        with core_tx._tx() as conn:
            data_repo.store_bars(conn, "600089.SH", support.bars(end=end), now=support.NOW)
        env = support.cn_env(session=end, agent="t")
        with pytest.raises(ValueError, match="calendar_not_covered: 交易日历未更新到 2027 年"):
            compute_plan_levels(env, ticker="600089")
        assert call(env, "compute_plan_levels", {"ticker": "600089"})["error"] == \
               "calendar_not_covered: 交易日历未更新到 2027 年"
        # five days earlier the validity window (valid_sessions = 5 trading days) still ends inside the table
        inside = compute_plan_levels(support.cn_env(session=date(2026, 12, 24), agent="t2"), ticker="600089")
    assert (inside["valid_from"], inside["valid_until"]) == (date(2026, 12, 25), date(2026, 12, 31))


# ---------------------------------------------------------------- every tool

# The only error envelopes ``call_all`` may produce, tool -> error code (the part before ``:``). Anything else, or a
# tool of this list answering with another code or without an error, fails the test: a new failure (no_run,
# stop_mismatch, invalid_argument…) cannot hide behind "the call returned an envelope".
EXPECTED_ERRORS = {
    # the seeded pending plan has no confirm verdict of its own (save_verdict is called for another ticker): the
    # plan write tools refuse it, which is the A-share path of the same rule as in the US market
    "continue_plan": "no_confirm_verdict",
    "revise_plan": "no_confirm_verdict",
    # the seed holds one position and the portfolio has room, so there is nothing to rotate; the check itself
    # answering (not a market or ticker error) is what proves the tool is callable in A-share
    "get_rotation_table": "room_enough",
    "save_rotation": "room_enough",
    # no rotation instruction was ever saved (save_rotation above was refused with room_enough), so there is
    # nothing to withdraw
    "withdraw_rotation": "no_rotation_instruction",
}


def test_all_38_tools_are_callable_in_cn_without_ticker_errors_or_us_wording(two_markets_db):   # M17
    results = support.call_all()
    assert len(results) == 38
    errors = {name: result["error"].split(":", 1)[0] for name, result in results.items() if "error" in result}
    assert errors == EXPECTED_ERRORS, {name: results[name]["error"] for name in errors}
    text = {name: support.dumps(result) for name, result in results.items()}
    assert not [n for n, t in text.items() if "invalid_ticker" in t]
    assert not [n for n, t in text.items() if n != "get_concept" and US_TOKENS.search(t)]
    # the three reads answer in the A-share shape, and the write path went through
    assert "benchmark_ret20" in results["get_market"]["data"] and "spy_ret20" not in results["get_market"]["data"]
    assert [r["title"] for r in results["get_filings"]["data"]] == ["2026 年三季度报告"]
    assert results["get_fundamentals"]["data"]["note"] == NOTE
    assert results["confirm_stop_order"]["data"]["event"]["reason"].startswith("已确认条件单")
    assert "error" not in results["get_positions"] and results["get_positions"]["data"][0]["ticker"] == "600089.SH"


def test_ensure_data_in_cn_collects_the_cn_families_through_the_registry(two_markets_db, monkeypatch):
    """Only the adapter run is stubbed: the family locks, the registry lookups and target resolution are real, so a
    US-only family id (``sec_filings``) in the list would raise here."""
    from investment_assistant.data import registry as data_registry

    seen = []
    monkeypatch.setattr(data_registry, "run_adapter",
                        lambda adapter, targets, **kwargs: seen.append((adapter.id, list(targets), kwargs["scope"])))
    with market.use("cn"):
        out = call(support.cn_env(), "ensure_data", {"ticker": "601899"})
    assert "error" not in out, out
    assert [family for family, _targets, _scope in seen] == ["bars", "news", "announcements", "earnings",
                                                             "fundamentals"]
    assert all(targets == ["601899.SH"] and scope == "screen_new_members" for _f, targets, scope in seen)
    assert set(out["data"]["families"]) == {"bars", "news", "announcements", "earnings", "fundamentals"}
    assert "sec_filings" not in out["data"]["families"]
