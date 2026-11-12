"""拆股口径的回归用例：用真实采集形状的日线跑每日复查与周复盘。

真实采集的形状（2026-11-12 用 NFLX 2025-11-17 十拆一、NVDA 2024-06-10 十拆一实测确认）：
yfinance ``history(auto_adjust=False, actions=True)`` 在拆股生效后返回的 **拆股日之前** 的
OHLC 已按新口径回调、成交量反向放大；每日运行重取约 420 天，``store_bars`` 把拆股日之前
的每一天都追加成新修订行，``read_bars`` 读到的整段历史都在拆股后的口径下。

读日线的一方按 ``execution.basis`` 的约定换算：计划价位、周初股数这些「当时记下的数」在
当时的口径，比较之前把日线换到那一天的口径。本文件最初是这个缺陷的复现（修复前后五个
用例由失败变通过），``yahoo_rows`` 按上面的形状造数据，逐日运行与补查两种节奏都覆盖。
"""

from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D
from zoneinfo import ZoneInfo

import pandas as pd
import pytest

from investment_assistant.config import AssistantConfig
from investment_assistant.data import repo as data_repo
from investment_assistant.data.adapters.bars import normalize_history
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.facts import plan_repo, research_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts import review as facts_review
from investment_assistant.facts.research_review import SPLIT_NOTE, review_research
from investment_assistant.facts.retrospect import records, weekly_view

NY = ZoneInfo("America/New_York")
CFG = AssistantConfig()  # v3.trail_atr = 3

D0 = date(2026, 10, 30)  # 周五：买入日 / 起算日
D1 = date(2026, 11, 2)  # 周一：拆股前最后一个交易日
D2 = date(2026, 11, 3)  # 周二：拆股生效日
D3 = date(2026, 11, 4)  # 周三


def run_time(day: date) -> datetime:
    """当天收盘后的那次运行（次日 03:30 UTC，纽约仍是当天夜里）。"""
    return datetime(day.year, day.month, day.day, 3, 30, tzinfo=UTC) + timedelta(days=1)


def yahoo_rows(raw: list[tuple], *, as_of: date, split_day: date, factor: float) -> list[dict]:
    """``as_of`` 当晚 yfinance 会返回、并经 ``normalize_history`` 归一后的日线行。

    ``raw`` 是各日**实际成交口径**的 (日期, 开, 高, 低, 收)。``as_of`` 到了拆股日之后，拆股日
    之前的价格 ÷ factor、成交量 × factor，拆股日那行 ``Stock Splits = factor``；之前则原样返回。
    """
    adjusted = as_of >= split_day
    index, records = [], []
    for day, open_, high, low, close in raw:
        if day > as_of:
            continue
        scale = factor if adjusted and day < split_day else 1.0
        index.append(pd.Timestamp(day, tz=NY))
        records.append(
            {
                "Open": open_ / scale,
                "High": high / scale,
                "Low": low / scale,
                "Close": close / scale,
                "Adj Close": close / scale,
                "Volume": int(1000 * scale),
                "Stock Splits": factor if adjusted and day == split_day else 0.0,
            }
        )
    rows, skipped = normalize_history(pd.DataFrame(records, index=index))
    assert not skipped
    return rows


def daily_run(conn, ticker: str, raw: list[tuple], day: date, *, split_day: date, factor: float) -> dict:
    """一次每日运行里与本问题有关的两步：采集落库（重取整段历史），再跑宿主复查。"""
    now = run_time(day)
    data_repo.store_bars(conn, ticker, yahoo_rows(raw, as_of=day, split_day=split_day, factor=factor), now=now)
    result = facts_review.review_plans(conn, session=day, cutoff_at=now, cfg=CFG)
    assert result["errors"] == []
    return result


def plan_row(ticker: str, **over) -> dict:
    row = {
        "session": D0,
        "ticker": ticker,
        "origin": "brief",
        "entry_type": "zone_limit",
        "entry_low": D(99),
        "entry_high": D(101),
        "stop": D(96),
        "target1": D(108),
        "initial_stop": D(96),
        "atr": D(2),
        "levels_source": "host",
        "max_hold_sessions": 20,
        "valid_from": D1,
        "valid_until": date(2026, 11, 9),
        "shares": 10,
        "sizing": {},
        "warnings": [],
        "thesis": "论点",
        "invalidation": "作废条件",
        "counter": "",
        "refs": [],
        "agent_session": "split-basis-repro",
        "status": "open",
        "kind": "planned",
        "start_session": D0,
        "reviewed_through": None,
    }
    row.update(over)
    return row


def buy(conn, ticker: str, *, price: D, quantity: int = 10) -> None:
    facts_repo.insert_trade(
        conn,
        {
            "request_id": f"{ticker}-buy",
            "ticker": ticker,
            "side": "buy",
            "quantity": quantity,
            "price": price,
            "executed_at": datetime(2026, 10, 30, 15, tzinfo=UTC),
        },
    )


def events_of(conn, plan_id: int, event: str) -> list[dict]:
    return [row for row in plan_repo.events(conn, plan_id) if row["event"] == event]


@pytest.fixture
def highest_seen(monkeypatch) -> dict:
    """记下复查每天传给 ``holding_check`` 的 highest_close（移动止损实际用的最高收盘）。"""
    seen: dict = {}
    original = facts_review.plan_line.holding_check

    def spy(**kwargs):
        seen[kwargs["session"]] = kwargs["highest_close"]
        return original(**kwargs)

    monkeypatch.setattr(facts_review.plan_line, "holding_check", spy)
    return seen


# 2 拆 1：拆股前收盘高点 107（新口径 53.5）出现在目标价触及之前；拆股后才触及目标、进入移动止损
FORWARD = [
    (D0, 100.0, 101.0, 99.0, 100.0),
    (D1, 104.0, 107.5, 103.0, 107.0),  # 最高 107.5 < 目标 108：还没进入移动止损
    (D2, 52.0, 53.0, 51.0, 52.0),  # 拆股日（新口径）；目标折成 54，最高 53 仍未触及
    (D3, 52.0, 54.5, 51.5, 52.5),  # 最高 54.5 ≥ 54：进入移动止损
]

# 1 并 10（factor 0.1）：拆股前已进入移动止损
REVERSE = [
    (D0, 5.00, 5.05, 4.95, 5.00),
    (D1, 5.30, 5.45, 5.25, 5.40),  # 最高 5.45 ≥ 目标 5.40：进入移动止损，止损 4.80 → 5.10
    (D2, 54.0, 55.0, 53.5, 54.5),  # 并股日（新口径）
    (D3, 54.5, 55.5, 54.0, 55.0),
]


def test_split_day_run_rewrites_history_into_the_new_basis(v3_tx):
    """前提（通过）：拆股日那次运行把拆股前的每一天追加成新口径的修订行；按当时截止时间读
    仍是旧口径，按拆股日之后的截止时间读整段都是新口径。"""
    for day in (D0, D1, D2):
        daily_run(v3_tx, "AAA", FORWARD, day, split_day=D2, factor=2.0)

    revisions = data_repo.bar_revision_counts(v3_tx, "AAA", since=D0, cutoff_at=run_time(D2))
    assert revisions == {D0: 2, D1: 2, D2: 1}
    before = data_repo.read_bars(v3_tx, "AAA", D1, cutoff_at=run_time(D1))
    after = data_repo.read_bars(v3_tx, "AAA", D2, cutoff_at=run_time(D2))
    assert [bar["close"] for bar in before] == [100.0, 107.0]  # 拆股前那晚看到的：旧口径
    assert [bar["close"] for bar in after] == [50.0, 53.5, 52.0]  # 拆股日那晚看到的：整段新口径
    assert [bar["volume"] for bar in after] == [2000, 2000, 1000]
    assert data_repo.split_events(v3_tx, "AAA", cutoff_at=run_time(D1)) == []
    assert data_repo.split_events(v3_tx, "AAA", cutoff_at=run_time(D2)) == [(D2, D(2))]


def test_trailing_after_forward_split_uses_new_basis_highest_close(v3_tx, highest_seen):
    """拆股前买入，拆股后进入移动止损：最高收盘是「全部在新口径下」的 53.5（拆股前的 107）。
    修复前已回调的历史被再除一次 2，只剩 52.5，止损只到成本保底 50。"""
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA"))
    buy(v3_tx, "AAA", price=D(100))
    v3_tx.commit()

    for day in (D0, D1, D2, D3):
        daily_run(v3_tx, "AAA", FORWARD, day, split_day=D2, factor=2.0)

    saved = plan_repo.plan(v3_tx, plan["id"])
    assert saved["trailing"] is True and saved["atr"] == D(1)  # 拆股折算与目标触及都如预期
    assert highest_seen[D3] == D("53.5")
    assert saved["stop"] == D("50.50")  # 53.5 − 3×1


def test_reverse_split_does_not_push_trailing_stop_above_price(v3_tx, highest_seen):
    """并股（factor < 1）：修复前多折一次是把历史收盘再放大 10 倍，移动止损被抬到 537（现价
    的 10 倍），次日假 stop_hit；止损只上不下，之后也降不回来。"""
    plan = plan_repo.insert_plan(
        v3_tx,
        plan_row(
            "BBB",
            entry_low=D("4.95"),
            entry_high=D("5.05"),
            stop=D("4.80"),
            initial_stop=D("4.80"),
            target1=D("5.40"),
            atr=D("0.10"),
        ),
    )
    buy(v3_tx, "BBB", price=D("5.00"))
    v3_tx.commit()

    for day in (D0, D1, D2, D3):
        daily_run(v3_tx, "BBB", REVERSE, day, split_day=D2, factor=0.1)

    saved = plan_repo.plan(v3_tx, plan["id"])
    assert highest_seen[D1] == D("5.4")
    assert highest_seen[D2] == D("54.5")
    assert saved["stop"] == D("52.00")  # 并股日 54.5 − 3 = 51.5，次日 55 − 3 = 52
    assert events_of(v3_tx, plan["id"], "stop_hit") == []
    assert saved["stop_hit_session"] is None


def test_catch_up_across_split_does_not_fake_stop_hit(v3_tx):
    """补查跨过拆股日（D1、D2 没跑成，D3 一次补查三天）：D1 的日线读到的是新口径（最低 51.5），
    计划价位要到循环走到 D2 才折算（止损还是 96）；D1 的日线先换回当时的口径（最低 103）再比。"""
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA"))
    buy(v3_tx, "AAA", price=D(100))
    v3_tx.commit()

    daily_run(v3_tx, "AAA", FORWARD, D0, split_day=D2, factor=2.0)
    daily_run(v3_tx, "AAA", FORWARD, D3, split_day=D2, factor=2.0)

    saved = plan_repo.plan(v3_tx, plan["id"])
    assert saved["reviewed_through"] == D3 and saved["atr"] == D(1)
    assert events_of(v3_tx, plan["id"], "stop_hit") == []
    assert saved["stop_hit_session"] is None


def test_catch_up_across_split_does_not_invalidate_pending_plan(v3_tx):
    """同一个补查场景下的待入场计划：D1 读到的收盘 53.5 不能直接和当时的止损 96 比（修复前
    被判「收盘跌破止损，未买入」，invalidated 是终态）。"""
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="pending", start_session=None))
    v3_tx.commit()

    daily_run(v3_tx, "AAA", FORWARD, D3, split_day=D2, factor=2.0)

    saved = plan_repo.plan(v3_tx, plan["id"])
    assert saved["status"] == "pending"
    assert saved["stop"] == D(48) and saved["entry_high"] == D("50.50")


def test_catch_up_fills_adopted_levels_in_the_basis_of_that_day(v3_tx):
    """补查时给补录计划补价位：D0 那天的价位要用当时口径的日线算（收盘 100、ATR 2 → 止损 96），
    走到拆股日再折半成 48。修复前用读到的新口径日线算出 48，到拆股日又被除一次成 24。"""
    flat = [(add_trading_days(D0, -offset), 100.0, 101.0, 99.0, 100.0) for offset in range(19, 0, -1)]
    raw = flat + [
        (D0, 100.0, 101.0, 99.0, 100.0),
        (D1, 100.0, 101.0, 99.0, 100.0),
        (D2, 50.0, 50.5, 49.5, 50.0),  # 2 拆 1
        (D3, 50.0, 50.5, 49.5, 50.0),
    ]
    plan = plan_repo.insert_plan(
        v3_tx,
        plan_row(
            "DDD",
            kind="adopted",
            stop=None,
            entry_low=None,
            entry_high=None,
            target1=None,
            initial_stop=None,
            atr=None,
            thesis="补录持仓，没有入场论点",
        ),
    )
    v3_tx.commit()

    daily_run(v3_tx, "DDD", raw, D3, split_day=D2, factor=2.0)

    stop_set = events_of(v3_tx, plan["id"], "stop_set")
    assert len(stop_set) == 1 and stop_set[0]["session"] == D0
    assert D(str(stop_set[0]["after"]["stop"])) == D(96)  # 当时口径：100 − 2×2
    saved = plan_repo.plan(v3_tx, plan["id"])
    assert saved["stop"] == D(48) and saved["atr"] == D(1)  # 拆股日折半
    assert saved["entry_low"] == D("49.50") and saved["target1"] == D(54)
    assert events_of(v3_tx, plan["id"], "stop_hit") == []


def test_weekly_start_snapshot_values_position_in_one_basis(v3_tx):
    """周复盘的周初快照：拆股只算到周初（10 股），收盘按周末的截止时间读到的是 50，要换回
    周初的口径 100 再乘股数（修复前周初权益少算 500）。"""
    plan_repo.insert_cash_flow(
        v3_tx,
        {
            "request_id": "open-1",
            "kind": "opening",
            "amount": D(20000),
            "effective_at": datetime(2026, 10, 20, tzinfo=UTC),
            "note": "",
        },
    )
    facts_repo.insert_trade(
        v3_tx,
        {
            "request_id": "buy-1",
            "ticker": "CCC",
            "side": "buy",
            "quantity": 10,
            "price": D(100),
            "executed_at": datetime(2026, 10, 28, 15, tzinfo=NY),
        },
    )
    flat = [(day, 100.0, 100.0, 100.0, 100.0) for day in (date(2026, 10, 28), date(2026, 10, 29), D0, D1, D2)]
    raw = flat + [(D3, 50.0, 50.0, 50.0, 50.0)]  # 周三 2 拆 1
    for day in (D2, D3):
        now = run_time(day)
        data_repo.store_bars(v3_tx, "CCC", yahoo_rows(raw, as_of=day, split_day=D3, factor=2.0), now=now)
    v3_tx.commit()

    weekly = weekly_view(v3_tx, week_end=D3, cutoff_at=run_time(D3), cfg=CFG)

    assert weekly["equity_end"] == D(20000)  # 20 股 × 50 + 现金 19000
    assert weekly["equity_start"] == D(20000)  # 10 股 × 100 + 现金 19000


def test_ended_plan_retrospect_reads_bars_in_the_plans_own_basis(v3_tx):
    """计划结束之后才拆股：计划价位停在结束那天的口径（入场区间 99–101），复盘读到的日线却已是
    新口径（50 上下）。先换回计划的口径：有效期内进过区间、假设按 100 成交。修复前「没进过区间」
    的判断与假设成交价（50）都是错的。"""
    saved_day = date(2026, 10, 23)  # 周五保存；有效期 10/26–10/30，D0 过期
    flat = [(add_trading_days(D0, -offset), 100.0, 101.0, 99.0, 100.0) for offset in range(9, -1, -1)]
    raw = flat + [(D1, 100.0, 101.0, 99.0, 100.0), (D2, 50.0, 50.5, 49.5, 50.0), (D3, 50.0, 50.5, 49.5, 50.0)]
    plan_repo.insert_plan(
        v3_tx,
        plan_row(
            "EEE",
            session=saved_day,
            valid_from=date(2026, 10, 26),
            valid_until=D0,
            status="expired",
            start_session=None,
            reviewed_through=D0,
            ended_session=D0,
            end_reason="5 个交易日未买入",
        ),
    )
    data_repo.store_bars(v3_tx, "EEE", yahoo_rows(raw, as_of=D3, split_day=D2, factor=2.0), now=run_time(D3))
    v3_tx.commit()

    (row,) = records(v3_tx, session=D3, cutoff_at=run_time(D3), cfg=CFG)

    assert [tag["code"] for tag in row["tags"]] == ["not_bought_in_zone"]
    assert row["hypothetical"]["fill_session"] == date(2026, 10, 26)
    assert row["hypothetical"]["fill_price"] == D(100)
    assert row["hypothetical"]["exit_price"] == D(100)  # 拆股后的日线也在计划的口径里：序列不断开
    assert row["planned"]["entry_high"] == D(101)  # 计划说的价位原样


def test_research_condition_compares_in_the_basis_of_the_day_it_was_set(v3_tx):
    """研究条件的价位不随拆股改写，比较时把日线换到条件设定那天的口径：2 拆 1 之后「最低触及
    95 或以下」不会因为读到 49.5 而假触发；「收盘站上 105」在拆股后的 53（当时口径 106）触发，
    原因里写当时口径的价格并注明发生过拆股。"""
    raw = [(add_trading_days(D0, -offset), 100.0, 101.0, 99.0, 100.0) for offset in range(9, -1, -1)] + [
        (D1, 100.0, 101.0, 99.0, 100.0),
        (D2, 50.0, 50.5, 49.5, 50.0),  # 2 拆 1
        (D3, 52.0, 53.5, 51.5, 53.0),
    ]
    base = {
        "thesis": "论点",
        "origin": "chat",
        "created_session": D0,
        "valid_until": add_trading_days(D0, 20),
        "agent_session": "split-basis-repro",
    }
    touch = research_repo.insert_research(
        v3_tx, {**base, "ticker": "FFF", "condition": {"kind": "touch_below", "level": 95}}
    )
    above = research_repo.insert_research(
        v3_tx, {**base, "ticker": "GGG", "condition": {"kind": "close_above", "level": 105}}
    )
    v3_tx.commit()

    for day in (D1, D2, D3):
        for ticker in ("FFF", "GGG"):
            rows = yahoo_rows(raw, as_of=day, split_day=D2, factor=2.0)
            data_repo.store_bars(v3_tx, ticker, rows, now=run_time(day))
        result = review_research(v3_tx, session=day, cutoff_at=run_time(day), cfg=CFG)
        assert result["errors"] == []

    untouched = research_repo.research(v3_tx, touch["id"])
    assert untouched["triggered_session"] is None and untouched["checked_through"] == D3
    hit = research_repo.research(v3_tx, above["id"])
    assert hit["triggered_session"] == D3
    (event,) = [row for row in research_repo.research_events(v3_tx, above["id"]) if row["event"] == "triggered"]
    assert "106" in event["reason"] and event["reason"].endswith(SPLIT_NOTE)
