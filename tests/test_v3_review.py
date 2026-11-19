"""Host plan review over the v3_tx database (spec §5 补查, §6.3, §7.1, §7.4; v3.5 spec §5.5): reason events,
idempotent reruns, catch-up on missed sessions, missing bars, adopted levels and targets, splits, the staged
exits (three targets, the trend break, the trail after the third target) and the weakening warning."""

from datetime import UTC, date, datetime
from decimal import Decimal as D

from bars_support import UPTREND_HEAD, lower_high_bars, uptrend_closes
from checkup_support import store

from investment_assistant.config import AssistantConfig
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.execution.plan_line import close_outcome
from investment_assistant.execution.positions import build
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts import review as facts_review
from investment_assistant.facts.view import today_actions

SESSION = date(2026, 11, 4)  # 周三
D2 = date(2026, 11, 3)
D1 = date(2026, 11, 2)
D0 = date(2026, 10, 30)  # 周五：计划建立日
NOW = datetime(2026, 11, 5, 3, 30, tzinfo=UTC)
CFG = AssistantConfig()


def bars(n=20, *, end=SESSION, close=100.0, low=None, high=None, split=1.0):
    """n 根连续交易日日线（最后一根是 end），恒定波幅 2，末根可覆写高低收与拆股比例。"""
    days = [add_trading_days(end, -(n - 1 - i)) for i in range(n)]
    return [
        {
            "price_date": day,
            "open": close,
            "high": close + 1.0 if high is None else high,
            "low": close - 1.0 if low is None else low,
            "close": close,
            "adj_close": close,
            "volume": 1000,
            "split_factor": split,
        }
        for day in days
    ]


def plan_row(ticker, **over):
    """一份 034 形状的 v3_plans 行；测试用 over 覆写任意字段。"""
    row = {
        "session": D0,
        "ticker": ticker,
        "origin": "brief",
        "entry_type": "zone_limit",
        "entry_low": D(99),
        "entry_high": D(101),
        "stop": D(96),
        "target1": D(108),
        "target2": D(115),
        "target3": D(125),
        "initial_stop": D(96),
        "atr": D(2),
        "levels_source": "host",
        "max_hold_sessions": 20,
        "valid_from": D1,
        "valid_until": date(2026, 11, 9),
        "shares": None,
        "sizing": {},
        "warnings": [],
        "thesis": "论点",
        "invalidation": "作废条件",
        "counter": "",
        "refs": [],
        "agent_session": "review-test",
        "status": "pending",
        "kind": "planned",
        "start_session": None,
        "reviewed_through": None,
    }
    row.update(over)
    return row


def buy(conn, ticker, request_id, *, quantity=10, price=D(100)):
    facts_repo.insert_trade(
        conn,
        {
            "request_id": request_id,
            "ticker": ticker,
            "side": "buy",
            "quantity": quantity,
            "price": price,
            "executed_at": datetime(2026, 10, 30, 15, tzinfo=UTC),
        },
    )


ADOPTED = {
    "status": "open",
    "start_session": SESSION,
    "stop": None,
    "entry_low": None,
    "entry_high": None,
    "target1": None,
    "target2": None,
    "target3": None,
    "initial_stop": None,
    "atr": None,
    "kind": "adopted",
    "thesis": "补录持仓，没有入场论点",
}


def review(conn, session=SESSION):
    return facts_review.review_plans(conn, session=session, cutoff_at=NOW, cfg=CFG)


def events_of(conn, plan_id, event):
    return [row for row in plan_repo.events(conn, plan_id) if row["event"] == event]


def saved_plan(conn, plan_id):
    row = plan_repo.plan(conn, plan_id)
    assert row is not None
    return row


def active(conn, ticker):
    row = plan_repo.active_plan(conn, ticker)
    assert row is not None
    return row


def test_pending_three_endings_leave_reason_events(v3_tx):
    """A3：过期、收盘跌破止损、财报进入有效期各留一行带原因的变化记录。"""
    data_repo.store_bars(v3_tx, "AAA", bars(19, end=D2) + bars(1, end=SESSION, close=90.0, low=89.0), now=NOW)
    data_repo.store_bars(v3_tx, "BBB", bars(20), now=NOW)
    data_repo.store_bars(v3_tx, "CCC", bars(20), now=NOW)
    data_repo.store_earnings(v3_tx, "BBB", {"status": "known", "earnings_date": SESSION}, now=NOW)
    below_stop = plan_repo.insert_plan(v3_tx, plan_row("AAA"))
    earnings_hit = plan_repo.insert_plan(v3_tx, plan_row("BBB"))
    expired = plan_repo.insert_plan(
        v3_tx,
        plan_row("CCC", session=date(2026, 10, 23), valid_from=date(2026, 10, 26), valid_until=date(2026, 10, 30)),
    )
    v3_tx.commit()

    result = review(v3_tx)

    invalidated = saved_plan(v3_tx, below_stop["id"])
    assert invalidated["status"] == "invalidated" and invalidated["ended_session"] == SESSION
    reason = events_of(v3_tx, below_stop["id"], "invalidated")[0]["reason"]
    assert "90" in reason and "96" in reason and "未买入" in reason

    earnings_plan = saved_plan(v3_tx, earnings_hit["id"])
    assert earnings_plan["status"] == "invalidated"
    assert events_of(v3_tx, earnings_hit["id"], "invalidated")[0]["reason"] == "财报进入有效期"

    expired_plan = saved_plan(v3_tx, expired["id"])
    assert expired_plan["status"] == "expired" and expired_plan["ended_session"] == date(2026, 10, 30)
    assert "未买入" in events_of(v3_tx, expired["id"], "expired")[0]["reason"]
    assert len(result["changes"]) == 3 and result["unchecked"] == []


def test_rerun_same_session_no_duplicate_events(v3_tx):
    """A16：同一交易日重跑不产生重复事件，计划字段不再变化。"""
    data_repo.store_bars(
        v3_tx,
        "AAA",
        bars(19, end=D2)
        + [
            dict(
                bars(1, end=D1, close=110.0, high=111.0)[0],
                price_date=D2,
                open=110.0,
                high=121.0,
                low=109.0,
                close=120.0,
            )
        ]
        + bars(1, end=SESSION, close=130.0, high=131.0, low=129.0),
        now=NOW,
    )
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0))
    buy(v3_tx, "AAA", "a-buy")
    v3_tx.commit()

    first = review(v3_tx)
    plan_after_first = saved_plan(v3_tx, plan["id"])
    counts_first = [(row["session"], row["event"]) for row in plan_repo.events(v3_tx, plan["id"])]

    second = review(v3_tx)

    assert second["changes"] == []
    assert [(row["session"], row["event"]) for row in plan_repo.events(v3_tx, plan["id"])] == counts_first
    assert saved_plan(v3_tx, plan["id"]) == plan_after_first
    # D2 一天跨过第一、第二目标位（10 股：每档 3 股，卖出合并），止损抬到第一目标位 108；
    # SESSION 到第三目标位，不再卖，止损抬到第二目标位 115
    assert plan_after_first["stage"] == 3 and plan_after_first["stop"] == D(115)
    assert plan_after_first["sell_instruction"] == "target" and plan_after_first["sell_quantity"] == 6
    assert plan_after_first["tranche_shares"] == 3
    assert {(row["event"], row["session"]) for row in plan_repo.events(v3_tx, plan["id"])} >= {
        ("target_hit", D2),
        ("target2_hit", D2),
        ("stop_raised", D2),
        ("target3_hit", SESSION),
        ("stop_raised", SESSION),
    }
    assert first["unchecked"] == []


def test_catch_up_finds_stop_hit_on_missed_session(v3_tx):
    """A21：reviewed_through 之后漏跑的交易日里触及止损，补查出来且事件日期是它实际发生的交易日。"""
    data_repo.store_bars(
        v3_tx,
        "AAA",
        [
            dict(bars(1, end=D0)[0], open=105.0, high=106.0, low=104.0, close=105.0),
            dict(bars(1, end=D1)[0], open=104.0, high=105.0, low=103.0, close=104.0),
            dict(bars(1, end=D2)[0], open=103.0, high=104.0, low=90.0, close=102.0),
            dict(bars(1, end=SESSION)[0], open=101.0, high=102.0, low=100.0, close=101.0),
        ],
        now=NOW,
    )
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0, reviewed_through=D1))
    buy(v3_tx, "AAA", "a-buy")
    v3_tx.commit()

    review(v3_tx)

    hits = events_of(v3_tx, plan["id"], "stop_hit")
    assert [row["session"] for row in hits] == [D2]  # D2 的低点 90 穿止损 96
    saved = saved_plan(v3_tx, plan["id"])
    assert saved["stop_hit_session"] == D2 and saved["reviewed_through"] == SESSION


def test_missing_bar_marks_holding_unchecked(v3_tx):
    """Review Focus 1 / A7：缺日线的持仓只标「无法检查止损」，其他持仓照常检查；
    待入场计划同样不推进复查，日线补上后还能查收盘跌破止损。"""
    data_repo.store_bars(v3_tx, "AAA", bars(20), now=NOW)
    data_repo.store_bars(v3_tx, "BBB", bars(20, end=D2), now=NOW)  # BBB 没有 SESSION 的日线
    data_repo.store_bars(v3_tx, "CCC", bars(20, end=D2), now=NOW)  # CCC（待入场）同样缺 SESSION 日线
    plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0))
    plan_repo.insert_plan(v3_tx, plan_row("BBB", status="open", start_session=D0))
    ccc = plan_repo.insert_plan(v3_tx, plan_row("CCC"))  # pending：valid_from=D1
    buy(v3_tx, "AAA", "a-buy")
    buy(v3_tx, "BBB", "b-buy")
    v3_tx.commit()

    result = review(v3_tx)

    assert result["unchecked"] == ["BBB"]
    assert active(v3_tx, "AAA")["reviewed_through"] == SESSION
    assert active(v3_tx, "BBB")["reviewed_through"] == D2  # 缺日线那天不推进
    assert active(v3_tx, "CCC")["reviewed_through"] == D2  # 待入场同样不推进（spec §6.3）
    # 日线补上后重跑：CCC 的复查继续，不会永久漏掉收盘跌破止损
    data_repo.store_bars(v3_tx, "CCC", bars(1, end=SESSION, close=90.0, low=89.0), now=NOW)
    v3_tx.commit()
    review(v3_tx)
    ended = plan_repo.plan(v3_tx, ccc["id"])
    assert ended is not None and ended["status"] == "invalidated"
    actions = today_actions(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG)
    assert [(row["ticker"], row["kind"]) for row in actions] == [("BBB", "unchecked"), ("AAA", "stop_order")]
    assert actions[0]["text"] == "缺日线，无法检查止损"
    assert actions[1]["text"] == "未确认止损单"


def test_adopted_plan_gets_levels_when_bars_arrive(v3_tx):
    """A11 后半：补录计划缺价位，有日线的那天补齐止损、入场区间与 ATR，记 stop_set。"""
    data_repo.store_bars(v3_tx, "AAA", bars(20), now=NOW)
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", **ADOPTED))
    buy(v3_tx, "AAA", "a-buy")
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert saved["stop"] == D(96) and saved["entry_low"] == D(99) and saved["entry_high"] == D(101)
    assert saved["atr"] == D(2)
    stop_set = events_of(v3_tx, plan["id"], "stop_set")
    assert len(stop_set) == 1 and stop_set[0]["session"] == SESSION
    assert "止损" in stop_set[0]["reason"]


def test_adopted_position_gets_three_targets(v3_tx):
    """补录持仓补齐止损之后有 target1..3：成本 100 不低于收盘，风险取成交均价 100 到自动止损 96 的 4，没有够远的关键价位，
    所以是风险的 2、3、4 倍（108、112、116；彼此至少隔 0.5 ATR = 1）。之后不重算。"""
    data_repo.store_bars(v3_tx, "AAA", bars(20), now=NOW)
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", **ADOPTED))
    buy(v3_tx, "AAA", "a-buy")
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert (saved["target1"], saved["target2"], saved["target3"]) == (D(108), D(112), D(116))
    assert saved["target_sources"] == ["风险的 2 倍", "风险的 3 倍", "风险的 4 倍"]
    assert saved["stage"] == 0
    stop_set = events_of(v3_tx, plan["id"], "stop_set")[0]
    assert D(str(stop_set["after"]["target3"])) == D(116)
    review(v3_tx)  # 再跑一次：targets 不动
    again = saved_plan(v3_tx, plan["id"])
    assert (again["target1"], again["target2"], again["target3"]) == (D(108), D(112), D(116))


def test_split_adjusts_levels_with_event(v3_tx):
    """A20：拆股后有效计划的价位按比例调整并留 split_adjusted 一行。日线是拆股日那次采集
    之后读到的形状：拆股前的历史已整段换成新口径（100 → 50）。"""
    data_repo.store_bars(
        v3_tx,
        "AAA",
        bars(19, end=D2, close=50.0) + bars(1, end=SESSION, close=50.0, high=51.0, low=49.0, split=2.0),
        now=NOW,
    )
    plan = plan_repo.insert_plan(
        v3_tx, plan_row("AAA", status="open", start_session=D0, reviewed_through=D2, shares=100)
    )
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert saved["entry_low"] == D("49.50") and saved["entry_high"] == D("50.50")
    assert saved["stop"] == D(48) and saved["target1"] == D(54)
    assert saved["target2"] == D("57.50") and saved["target3"] == D("62.50")
    assert saved["atr"] == D(1) and saved["shares"] == 200
    adjusted = events_of(v3_tx, plan["id"], "split_adjusted")
    assert len(adjusted) == 1 and adjusted[0]["session"] == SESSION
    assert D(str(adjusted[0]["after"]["stop"])) == D(48)


def test_stop_hit_persists_until_sold(v3_tx):
    """A6 前半：触及后没有卖出记录，第二天再跑 today_actions 第一条仍是止损已触及。"""
    data_repo.store_bars(
        v3_tx,
        "AAA",
        [
            dict(bars(1, end=D0)[0], open=105.0, high=106.0, low=104.0, close=105.0),
            dict(bars(1, end=D1)[0], open=104.0, high=105.0, low=90.0, close=101.0),
            dict(bars(1, end=D2)[0], open=101.0, high=102.0, low=99.0, close=101.0),
        ],
        now=NOW,
    )
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0))
    buy(v3_tx, "AAA", "a-buy")
    v3_tx.commit()

    review(v3_tx, session=D1)
    review(v3_tx, session=D2)

    saved = saved_plan(v3_tx, plan["id"])
    assert saved["stop_hit_session"] == D1
    assert len(events_of(v3_tx, plan["id"], "stop_hit")) == 1  # D2 不再重复记
    actions = today_actions(v3_tx, session=D2, cutoff_at=NOW, cfg=CFG)
    assert actions and actions[0]["kind"] == "stop_hit_unresolved"
    assert actions[0]["text"] == "止损已触及，未见卖出记录"


def test_split_in_a_catch_up_keeps_stops_targets_and_shares_on_one_basis(v3_tx):
    """一次补查跨过拆股日：日线整段是拆股后的口径（拆股前实际成交的 100 / 110 读到的是 50 / 55），拆股前的
    那两天先换回当时的口径再与当时的价位比较；拆股日价位、每档股数与待卖股数一起折算。不产生假的止损触及。"""
    data_repo.store_bars(
        v3_tx,
        "AAA",
        [
            dict(bars(1, end=D0)[0], open=50.0, high=50.5, low=49.5, close=50.0),
            dict(bars(1, end=D1)[0], open=55.0, high=55.5, low=54.5, close=55.0),
            dict(bars(1, end=D2)[0], open=58.0, high=59.0, low=57.0, close=58.0, split_factor=2.0),
            dict(bars(1, end=SESSION)[0], open=59.0, high=60.0, low=56.0, close=59.0),
        ],
        now=NOW,
    )
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0, shares=100))
    buy(v3_tx, "AAA", "a-buy")
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    names = [(row["session"], row["event"]) for row in plan_repo.events(v3_tx, plan["id"])]
    assert (D1, "target_hit") in names  # 当时口径：最高 111 ≥ 第一目标位 108
    assert (D2, "split_adjusted") in names and (D2, "target2_hit") in names  # 折算后第二目标位 57.5 ≤ 最高 59
    assert events_of(v3_tx, plan["id"], "stop_hit") == []  # 口径混用时：D0/D1 的最低 49.5/54.5 ≤ 旧口径止损 96 → 假触及
    assert saved["stage"] == 2 and saved["tranche_shares"] == 6  # 买 10 股，每档 3 股，折算成 6
    assert saved["stop"] == D(54)  # 第一目标位 108 / 2；全程低于当日收盘（58 / 59）
    assert saved["target1"] == D(54) and saved["target2"] == D("57.50") and saved["target3"] == D("62.50")
    assert saved["sell_instruction"] == "target" and saved["sell_quantity"] == 12  # 3 × 2 之外再 6 股


def test_split_adjusts_initial_stop_for_r_multiple(v3_tx):
    """拆股同步调整 initial_stop（R6）：平仓结果的 r 倍数与拆股前等价（买 100@50、止损 46、
    2 拆 1、卖 200@29 ≈ 拆股前买 100@50 卖 100@58 的 2.0 倍）。"""
    data_repo.store_bars(
        v3_tx,
        "AAA",
        # 拆股日采集之后读到的形状：拆股前实际成交的 50 已整段换成新口径 25
        bars(3, end=D2, close=25.0) + bars(1, end=SESSION, close=25.0, high=26.0, low=24.0, split=2.0),
        now=NOW,
    )
    plan = plan_repo.insert_plan(
        v3_tx,
        plan_row(
            "AAA",
            status="open",
            start_session=D0,
            entry_low=D(49),
            entry_high=D(51),
            stop=D(46),
            initial_stop=D(46),
            target1=D(60),
            shares=100,
        ),
    )
    facts_repo.insert_trade(
        v3_tx,
        {
            "request_id": "r-buy",
            "ticker": "AAA",
            "side": "buy",
            "quantity": 100,
            "price": D(50),
            "executed_at": datetime(2026, 10, 30, 15, tzinfo=UTC),
        },
    )
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert saved["initial_stop"] == D(23) and saved["stop"] == D(23)  # 46 / 2
    facts_repo.insert_trade(
        v3_tx,
        {
            "request_id": "r-sell",
            "ticker": "AAA",
            "side": "sell",
            "quantity": 200,
            "price": D(29),
            "executed_at": datetime(2026, 11, 4, 15, tzinfo=UTC),
        },
    )
    v3_tx.commit()
    trades = facts_repo.list_trades(v3_tx, "AAA")
    built = build(trades, splits=data_repo.split_events(v3_tx, "AAA", cutoff_at=NOW))
    outcome = close_outcome(
        plan=saved_plan(v3_tx, plan["id"]), closed_lots=built["closed"], trades=trades, sessions_since_stop_hit=None
    )
    assert D(str(outcome["realized_pnl"])) == D(800)  # 200 × (29 − 25)
    assert outcome["r_multiple"] == D("2.00")  # (800/200) / (25 − 23)


def test_one_plans_failure_does_not_crash_the_run(v3_tx, monkeypatch):
    """一份计划的毒数据只回滚它自己（SAVEPOINT）：其余计划照常复查，运行不中断。"""
    data_repo.store_bars(v3_tx, "AAA", bars(20), now=NOW)
    data_repo.store_bars(v3_tx, "BBB", bars(20), now=NOW)
    plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0))
    poisoned = plan_repo.insert_plan(v3_tx, plan_row("BBB", status="open", start_session=D0))
    buy(v3_tx, "AAA", "a-buy")
    buy(v3_tx, "BBB", "b-buy")
    v3_tx.commit()
    original = facts_review._review_one

    def poison(conn, plan, **kwargs):
        if plan["ticker"] == "BBB":
            raise RuntimeError("毒数据：无法核算")
        original(conn, plan, **kwargs)

    monkeypatch.setattr(facts_review, "_review_one", poison)

    result = review(v3_tx)

    assert [entry["ticker"] for entry in result["errors"]] == ["BBB"]
    assert result["errors"][0]["plan_id"] == poisoned["id"]
    assert "毒数据" in result["errors"][0]["error"]
    assert active(v3_tx, "AAA")["reviewed_through"] == SESSION  # 好计划照常复查
    untouched = plan_repo.plan(v3_tx, poisoned["id"])  # 坏计划的写回全部回滚
    assert untouched is not None and untouched["reviewed_through"] is None
    assert result["unchecked"] == [] and result["changes"] == []
    # 事务仍可用：失败之后别的写入照常提交
    plan_repo.update_plan(v3_tx, poisoned["id"], reviewed_through=SESSION)
    v3_tx.commit()
    after = plan_repo.plan(v3_tx, poisoned["id"])
    assert after is not None and after["reviewed_through"] == SESSION


# ---- v3.5：分批出场、趋势破坏、第三目标位之后的跟踪、形态走弱（spec §5.5）----


def _holding(conn, ticker="AAA", *, quantity=30, **over):
    plan = plan_repo.insert_plan(conn, plan_row(ticker, status="open", start_session=D0, reviewed_through=D2, **over))
    buy(conn, ticker, f"{ticker}-buy", quantity=quantity)
    return plan


def test_target_day_writes_stage_tranche_and_instruction(v3_tx):
    """到第一目标位那天：阶段 1、每档 10 股（30 股的三分之一）、卖出指令「target」与待卖 10 股、止损抬到成本价
    100，各一条事件（事件名区分第几目标位）。"""
    data_repo.store_bars(
        v3_tx,
        "AAA",
        bars(19, end=D2) + bars(1, end=SESSION, close=105.0, high=109.0, low=104.0),
        now=NOW,
    )
    plan = _holding(v3_tx)
    v3_tx.commit()

    result = review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert (saved["stage"], saved["tranche_shares"]) == (1, 10)
    assert (saved["sell_instruction"], saved["sell_quantity"]) == ("target", 10)
    assert saved["stop"] == D(100) and saved["target_hit_session"] == SESSION and saved["stop_hit_session"] is None
    hit = events_of(v3_tx, plan["id"], "target_hit")
    assert len(hit) == 1 and hit[0]["session"] == SESSION and "第 1 目标位" in hit[0]["reason"]
    assert hit[0]["after"] == {"stage": 1, "sell_shares": 10}
    raised = events_of(v3_tx, plan["id"], "stop_raised")
    assert len(raised) == 1 and D(str(raised[0]["after"]["stop"])) == D(100)
    assert events_of(v3_tx, plan["id"], "sell_instruction") == []  # 目标位卖出不另记指令事件
    assert {row["event"] for row in result["changes"]} == {"target_hit", "stop_raised"}
    actions = today_actions(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG)
    assert actions[0]["kind"] == "target_sell" and actions[0]["text"] == "下次开盘卖出 10 股（第 1 目标位）"


def test_trend_break_from_bars_becomes_a_sell_instruction(v3_tx):
    """日线构成趋势破坏（收盘跌破已确认的波段低点 138.5，昨天收盘还在它之上）→ 卖出指令 trend_broken，
    不带股数，记一条 sell_instruction 事件；止损、目标位都没碰。"""
    shape = bars_shape(uptrend_closes((74, 150), (80, 138)))
    store(v3_tx, "AAA", shape)
    plan = _holding(v3_tx, stop=D(100), target1=D(300), target2=D(310), target3=D(320))
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert saved["sell_instruction"] == "trend_broken" and saved["sell_quantity"] is None
    assert saved["stage"] == 0 and saved["stop_hit_session"] is None
    event = events_of(v3_tx, plan["id"], "sell_instruction")
    assert len(event) == 1 and "趋势破坏" in event[0]["reason"] and "138.50" in event[0]["reason"]
    assert event[0]["after"] == {"sell_instruction": "trend_broken"}
    actions = today_actions(v3_tx, session=SESSION, cutoff_at=NOW, cfg=CFG)
    assert (actions[0]["kind"], actions[0]["reason"]) == ("sell_next_open", "趋势破坏")


def bars_shape(closes):
    from bars_support import make_bars

    return make_bars(closes)


def test_weakening_is_recorded_as_an_event_and_sells_nothing(v3_tx):
    """形态走弱是预警：记一条 weakening 事件，不产生卖出指令，其余照常。"""
    store(v3_tx, "AAA", lower_high_bars()[:30])
    plan = _holding(v3_tx, stop=D(50), target1=D(300), target2=D(310), target3=D(320))
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert saved["sell_instruction"] is None and saved["stop_hit_session"] is None
    weakening = events_of(v3_tx, plan["id"], "weakening")
    assert len(weakening) == 1 and weakening[0]["session"] == SESSION and "形态走弱" in weakening[0]["reason"]
    review(v3_tx)
    assert len(events_of(v3_tx, plan["id"], "weakening")) == 1  # 同日重跑不重复


def _history():
    """70 sessions of the zigzag uptrend: swing lows at 16, 32, 48, 64, confirmed three sessions later."""
    from checkup_support import rows_of

    return rows_of(bars_shape(uptrend_closes((69, 143))))


def test_trail_only_follows_swing_lows_confirmed_after_the_third_target(v3_tx):
    history = _history()
    day = lambda i: history[i]["price_date"]  # noqa: E731
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0, stage=3))

    def after(reached_index):
        plan_repo.insert_event(
            v3_tx,
            {"plan_id": plan["id"], "session": day(reached_index), "event": "target3_hit", "reason": "x",
             "source": "host"},
        )  # fmt: skip
        return facts_review._swing_low_after_target3(v3_tx, saved_plan(v3_tx, plan["id"]), history, 3)

    assert after(40) == D("138.5")  # 低点 48（51 日确认）与 64（67 日确认）都在之后：取最近的 64 号
    plan_repo.update_plan(v3_tx, plan["id"], stage=2)
    assert facts_review._swing_low_after_target3(v3_tx, saved_plan(v3_tx, plan["id"]), history, 3) is None  # 阶段 3 之前


def test_no_swing_low_after_the_third_target_means_no_trail(v3_tx):
    history = _history()
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0, stage=3))
    plan_repo.insert_event(
        v3_tx,
        {"plan_id": plan["id"], "session": history[68]["price_date"], "event": "target3_hit", "reason": "x",
         "source": "host"},
    )  # fmt: skip

    assert facts_review._swing_low_after_target3(v3_tx, saved_plan(v3_tx, plan["id"]), history, 3) is None


def _stage_three_world(conn, reached_index):
    """AAA at stage 3 (third target reached on the date of session ``reached_index`` of the 70-session uptrend); the
    plan was reviewed through yesterday, so one holding day is processed: today."""
    from checkup_support import rows_of

    shape = bars_shape(uptrend_closes((69, 143)))
    store(conn, "AAA", shape)
    days = [row["price_date"] for row in rows_of(shape)]
    plan = plan_repo.insert_plan(
        conn,
        plan_row(
            "AAA",
            status="open",
            start_session=D0,
            reviewed_through=D2,
            stage=3,
            tranche_shares=10,
            stop=D(100),
            target1=D(110),
            target2=D(120),
            target3=D(130),
        ),
    )
    plan_repo.insert_event(
        conn,
        {"plan_id": plan["id"], "session": days[reached_index], "event": "target3_hit", "reason": "x", "source": "host"},
    )
    buy(conn, "AAA", "AAA-buy", quantity=30)
    conn.commit()
    return plan, shape


def test_stage_three_stop_trails_the_swing_low_confirmed_after_the_third_target(v3_tx):
    """第三目标位（第 40 个交易日）之后确认的最近波段低点是第 64 个交易日的 138.5：止损抬到它下方 0.25 ATR，
    比第二目标位 120 高。"""
    from investment_assistant.derivation.indicators import price as price_indicators

    plan, shape = _stage_three_world(v3_tx, 40)

    review(v3_tx)

    atr = price_indicators.atr14(shape)
    raised = events_of(v3_tx, plan["id"], "stop_raised")
    assert len(raised) == 1 and raised[0]["session"] == SESSION
    assert saved_plan(v3_tx, plan["id"])["stop"] == (D("138.5") - D("0.25") * atr).quantize(D("0.01"))


def test_stage_three_stop_stays_at_target_two_when_no_swing_low_followed_the_third_target(v3_tx):
    """第三目标位在第 68 个交易日：之后没有确认过新的波段低点（64 号的低点 67 日已确认），只抬到第二目标位 120；
    若不看「第三目标位之后」，会错抬到 138.5 下方。"""
    plan, _ = _stage_three_world(v3_tx, 68)

    review(v3_tx)

    assert saved_plan(v3_tx, plan["id"])["stop"] == D(120)


def trade(conn, request_id, side, quantity, executed_at, *, ticker="AAA", price=D(100)):
    facts_repo.insert_trade(
        conn,
        {
            "request_id": request_id,
            "ticker": ticker,
            "side": side,
            "quantity": quantity,
            "price": price,
            "executed_at": executed_at,
        },
    )


T1_DAY_BARS = (
    bars(16, end=D0)
    + [dict(bars(1, end=D1)[0], open=104.0, high=109.0, low=104.0, close=105.0)]  # D1 触及第一目标位 108
    + bars(1, end=D2, close=104.0)  # 止损已抬到成本 100，这天最低 103 不碰
)
T2_DAY_BAR = dict(bars(1, end=SESSION)[0], open=104.0, high=116.0, low=104.0, close=112.0)  # 触及第二目标位 115


def test_back_filled_review_keeps_the_open_holding_as_base_and_offsets_later_sells(v3_tx):
    """补查：第一目标位那天（11-02）开盘持有 30 股，每档 10 股；用户随后（11-04）卖掉 20 股并在复查前记下，
    它冲抵第一档的 10 股，指令自动不再出现——基数仍是 30，不是卖后的 10（若按今天的持仓每档会变成 3 股）。"""
    data_repo.store_bars(v3_tx, "AAA", T1_DAY_BARS + bars(1, end=SESSION, close=104.0), now=NOW)
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0, reviewed_through=D0))
    buy(v3_tx, "AAA", "a-buy", quantity=30)
    trade(v3_tx, "a-sell", "sell", 20, datetime(2026, 11, 4, 15, tzinfo=UTC))  # 纽约 11-04：在第一目标位之后
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert (saved["stage"], saved["tranche_shares"]) == (1, 10)
    assert (saved["sell_instruction"], saved["sell_quantity"]) == (None, None)
    assert events_of(v3_tx, plan["id"], "target_hit")[0]["after"] == {"stage": 1, "sell_shares": 0}


def test_limit_order_filled_on_the_t1_day_offsets_the_tranche_then_t2_gives_a_new_instruction(v3_tx):
    """持有 9 股，事先挂的限价单在第一目标位当天卖出 3 股并在复查前记下：基数 9（卖出不从基数里减），每档 3 股，
    被当天已卖的 3 股冲抵，不给指令；第二目标位那天再给一条 3 股的新指令。"""
    data_repo.store_bars(v3_tx, "AAA", T1_DAY_BARS + [T2_DAY_BAR], now=NOW)
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0, reviewed_through=D0))
    buy(v3_tx, "AAA", "a-buy", quantity=9)
    trade(v3_tx, "a-limit", "sell", 3, datetime(2026, 11, 2, 15, tzinfo=UTC))  # 纽约 11-02：第一目标位当天
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert (saved["stage"], saved["tranche_shares"]) == (2, 3)
    assert (saved["sell_instruction"], saved["sell_quantity"]) == ("target", 3)
    first, second = events_of(v3_tx, plan["id"], "target_hit")[0], events_of(v3_tx, plan["id"], "target2_hit")[0]
    assert first["after"] == {"stage": 1, "sell_shares": 0}
    assert second["after"] == {"stage": 2, "sell_shares": 3}


def test_sells_on_or_after_the_t2_day_offset_the_second_tranche(v3_tx):
    data_repo.store_bars(v3_tx, "AAA", T1_DAY_BARS + [T2_DAY_BAR], now=NOW)
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0, reviewed_through=D0))
    buy(v3_tx, "AAA", "a-buy", quantity=9)
    trade(v3_tx, "a-limit", "sell", 3, datetime(2026, 11, 2, 15, tzinfo=UTC))
    trade(v3_tx, "a-limit-2", "sell", 1, datetime(2026, 11, 4, 15, tzinfo=UTC))  # 第二目标位当天又卖 1 股
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert (saved["sell_instruction"], saved["sell_quantity"]) == ("target", 2)  # 3 - 1


def test_buys_on_the_target_day_count_in_the_tranche_base(v3_tx):
    """基数 = 第一目标位那天开盘的持仓 + 当天的买入：原有 9 股、当天又买 3 股，基数 12，每档 4 股。"""
    data_repo.store_bars(v3_tx, "AAA", T1_DAY_BARS + bars(1, end=SESSION, close=104.0), now=NOW)
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0, reviewed_through=D0))
    buy(v3_tx, "AAA", "a-buy", quantity=9)
    trade(v3_tx, "a-buy-2", "buy", 3, datetime(2026, 11, 2, 15, tzinfo=UTC))
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert (saved["tranche_shares"], saved["sell_quantity"]) == (4, 4)


def test_unbuildable_position_leaves_the_tranche_empty_and_says_so(v3_tx):
    """账本对不上（卖出早于买入，建不出持仓）：第一目标位那天不写 0 股、留空，不给卖出指令；复查结果的 unchecked
    里带上这只股票一次，之后账本补对了再定。"""
    data_repo.store_bars(v3_tx, "AAA", T1_DAY_BARS + bars(1, end=SESSION, close=104.0), now=NOW)
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", status="open", start_session=D0, reviewed_through=D0))
    trade(v3_tx, "a-early-sell", "sell", 5, datetime(2026, 10, 29, 15, tzinfo=UTC))  # 没有买入就卖出
    buy(v3_tx, "AAA", "a-buy", quantity=30)
    v3_tx.commit()

    result = review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert saved["stage"] == 1 and saved["tranche_shares"] is None
    assert (saved["sell_instruction"], saved["sell_quantity"]) == (None, None)
    assert result["unchecked"] == ["AAA"]


def test_trend_break_after_the_purchase_is_not_swallowed_by_a_break_before_it(v3_tx):
    """日线里 10-29（买入前一天）收盘跌破波段低点 138.5，持仓 10-30 起算；今天（11-04）收盘又跌破新的波段低点
    134.5。买入之前的那次不算「十个交易日内已出现」，今天仍是持仓的第一次趋势破坏。"""
    from bars_support import ramp

    shape = bars_shape(ramp(*UPTREND_HEAD, (74, 155), (79, 135), (80, 140), (82, 142), (83, 133)))
    store(v3_tx, "AAA", shape)
    plan = _holding(v3_tx, stop=D(100), target1=D(300), target2=D(310), target3=D(320))
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert saved["sell_instruction"] == "trend_broken"
    assert len(events_of(v3_tx, plan["id"], "sell_instruction")) == 1


def test_trend_break_replacing_a_target_instruction_records_it_in_before(v3_tx):
    shape = bars_shape(uptrend_closes((74, 150), (80, 138)))
    store(v3_tx, "AAA", shape)
    plan = _holding(v3_tx, stop=D(100), stage=1, tranche_shares=10, target1=D(300), target2=D(310), target3=D(320))
    plan_repo.update_plan(v3_tx, plan["id"], sell_instruction="target", sell_quantity=10)
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert saved["sell_instruction"] == "trend_broken" and saved["sell_quantity"] is None
    event = events_of(v3_tx, plan["id"], "sell_instruction")[0]
    assert event["before"] == {"sell_instruction": "target", "sell_quantity": 10}


def test_adopted_targets_of_a_cheap_position_sit_above_the_close(v3_tx):
    """补录持仓的成本（80）远低于收盘（100）：目标位从成本与收盘中较高者（收盘）量起，「风险」是收盘到自动止损 96 的 4，
    所以三个目标位都在现价之上（108、112、116，20 日线 100 不到 1 倍风险以上，不当目标位），入场带 99–101 原样
    （库约束 entry_high < target1 自然成立，截带的保护仍在）。"""
    data_repo.store_bars(v3_tx, "AAA", bars(20), now=NOW)
    plan = plan_repo.insert_plan(v3_tx, plan_row("AAA", **ADOPTED))
    buy(v3_tx, "AAA", "a-buy", price=D(80))
    v3_tx.commit()

    review(v3_tx)

    saved = saved_plan(v3_tx, plan["id"])
    assert saved["stop"] == D(96)
    assert (saved["target1"], saved["target2"], saved["target3"]) == (D(108), D(112), D(116))
    assert saved["target1"] > D(100) and saved["target1"] > saved["stop"]
    assert (saved["entry_low"], saved["entry_high"]) == (D(99), D(101))
    assert saved["entry_low"] <= saved["entry_high"] < saved["target1"] < saved["target2"] < saved["target3"]
