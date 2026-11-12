"""v3.4 Task 8: lot-aware sizing and rotation, and per-side fee estimates in the A-share market.

The AST guard runs offline; the rest run on the disposable two-schema database through the tool surface and the
rotation facts (the numbers are worked out in the comments)."""
import ast
from datetime import UTC, datetime
from decimal import Decimal as D
from pathlib import Path

import pytest
from _rotation_seed import NOW, SESSION, add_holding, holding_review, seed_c4, seed_opening, seed_run

import investment_assistant.core.market as market
import investment_assistant.core.tx as core_tx
from investment_assistant.config import load_config
from investment_assistant.data import repo as data_repo
from investment_assistant.execution import rotation as rotation_math
from investment_assistant.facts import plan_repo, rotation_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts import rotation as facts_rotation
from investment_assistant.toolsurface.dispatch import call
from investment_assistant.toolsurface.env import make_env

ROOT = Path(__file__).resolve().parents[1]
A, B, C = "600001.SH", "600002.SH", "600003.SH"
TEXTS = {"thesis": "放量突破后回踩入场", "invalidation": "跌破 46 止损"}


def _calls_named(path: Path, name: str):
    for node in ast.walk(ast.parse(path.read_text(encoding="utf-8"))):
        if isinstance(node, ast.Call):
            func = node.func
            if (isinstance(func, ast.Name) and func.id == name) or (isinstance(func, ast.Attribute) and func.attr == name):
                yield node


def test_every_size_call_passes_lot():
    seen = 0
    for path in (ROOT / "investment_assistant").rglob("*.py"):
        for call_node in _calls_named(path, "size"):
            seen += 1
            assert "lot" in {kw.arg for kw in call_node.keywords}, f"{path}:{call_node.lineno}"
    assert seen >= 4          # facts/rotation.py once, toolsurface/planning.py twice, toolsurface/plans.py once


def test_every_sale_call_passes_lot():
    for path in (ROOT / "investment_assistant").rglob("*.py"):
        for call_node in _calls_named(path, "sale"):
            assert "lot" in {kw.arg for kw in call_node.keywords}, f"{path}:{call_node.lineno}"


def _cn(fn):
    with market.use("cn"), core_tx._tx() as conn:
        return fn(conn)


def _env(mode="brief"):
    with market.use("cn"):
        return make_env(session=SESSION, mode=mode, agent_session="t-cn-rot", cfg=load_config(), now=NOW)


def _levels(opening, *, ticker=B):
    """Opening cash ``opening``, no holdings; B has flat bars at 50 with range 2 (ATR 2)."""
    def seed(conn):
        seed_run(conn, (ticker,))                       # today's run lists the ticker; flat bars at 50, range 2
        seed_opening(conn, opening)

    _cn(seed)
    with market.use("cn"):
        return call(_env(), "compute_plan_levels", {"ticker": ticker})


def test_cn_plan_levels_shares_are_multiples_of_100(two_markets_db):               # M10
    # equity 1001605: risk 10016.05 / (50 − 46) = 2504 → 2500; single 250401.25 / 51 = 4909 → 4900; total 600963 / 51 = 11783 → 11700
    out = _levels(1001605)["data"]
    sizing = out["sizing"]
    assert out["levels"]["stop"] == "46.00" and out["levels"]["entry_high"] == "51.00"
    assert sizing["shares"] == 2500 and sizing["applied_cap"] == "risk" and sizing["uncapped_shares"] == 2500
    assert sizing["lot_size"] == 100 and sizing["lot_note"] is None
    assert out["uncapped_shares"] == 2500 and all(shares % 100 == 0 for shares in (sizing["shares"], out["uncapped_shares"]))


def test_us_plan_levels_are_whole_shares_without_lot_keys(v3_tx):
    seed_run(v3_tx, ("BBB",))
    seed_opening(v3_tx, 1001605)
    v3_tx.commit()
    out = call(make_env(session=SESSION, mode="brief", agent_session="t-us", cfg=load_config(), now=NOW),
               "compute_plan_levels", {"ticker": "BBB"})["data"]
    assert out["sizing"]["shares"] == 2504 and "lot_size" not in out["sizing"] and "lot_note" not in out["sizing"]


def test_cn_unaffordable_lot_saves_zero_shares_with_the_note(two_markets_db):
    # equity 20000: risk 200 / 4 = 50, single 5000 / 51 = 98, total 12000 / 51 = 235 → lots 0 / 0 / 200 → 0 shares
    out = _levels(20000)["data"]
    sizing = out["sizing"]
    assert sizing["shares"] == 0 and sizing["status"] == "no_room" and sizing["lot_size"] == 100
    assert sizing["lot_note"] == "一手都买不起（按当前上限最多 50 股，不足 100 股一手）"
    # spec §9.2: the plan is saved as usual, shares 0, and says why (the sizing carries the note too)
    with market.use("cn"):
        env = _env()
        _verdict(env, B)
        saved = call(env, "save_plan", {"ticker": B, **TEXTS})
    assert "data" in saved, saved
    plan = saved["data"]
    note = "一手都买不起（按当前上限最多 50 股，不足 100 股一手）"
    assert plan["shares"] == 0 and plan["status"] == "pending" and note in plan["warnings"]
    assert plan["sizing"]["lot_note"] == note and plan["sizing"]["lot_size"] == 100
    stored = _cn(lambda conn: plan_repo.active_plan(conn, B))
    assert stored["shares"] == 0 and note in stored["warnings"]
    assert _cn(lambda conn: conn.execute("SELECT count(*) FROM v3_plans").fetchone()[0]) == 1


def test_cn_save_with_the_cap_itself_used_up_still_raises_no_room(two_markets_db):
    # equity 100: risk 1 / 4 = 0 shares before any rounding, so there is no 一手 note: the refusal stays
    _levels(100)
    with market.use("cn"):
        env = _env()
        _verdict(env, B)
        saved = call(env, "save_plan", {"ticker": B, **TEXTS})
    assert saved["error"] == "no_room: 按风险预算算出 0 股，止损过宽或资金过小"
    assert _cn(lambda conn: conn.execute("SELECT count(*) FROM v3_plans").fetchone()[0]) == 0


def test_us_save_with_zero_shares_still_raises_no_room(v3_tx):                      # v3.3 C21，美股不变
    seed_run(v3_tx, ("BBB",))
    seed_opening(v3_tx, 100)
    v3_tx.commit()
    env = make_env(session=SESSION, mode="brief", agent_session="t-us", cfg=load_config(), now=NOW)
    _verdict(env, "BBB")
    saved = call(env, "save_plan", {"ticker": "BBB", **TEXTS})
    assert saved["error"] == "no_room: 按风险预算算出 0 股，止损过宽或资金过小"
    assert v3_tx.execute("SELECT count(*) FROM v3_plans").fetchone()[0] == 0


# --------------------------------------------------------------------------- half rotation

def _scenario(a_quantity):
    """A-share version of the rotation reference scenario: equity 1,000,000, C 12,500 shares at 43 (537,500) and A
    ``a_quantity`` at 40, B (candidate) at 50 / ATR 2. Total cap 600,000 → room 600,000 − 551,500 = 48,500 → 950 → 900 shares
    for B, under half of its 2500 risk shares: short of room."""
    def seed(conn):
        seed_run(conn, (B,))
        seed_opening(conn, 1000000)
        a = add_holding(conn, A, a_quantity, "40", 40.0)
        c = add_holding(conn, C, 12500, "43", 43.0)
        holding_review(conn, a["id"])
        holding_review(conn, c["id"])
        return a, c

    return _cn(seed)


def _verdict(env, ticker):
    ref = call(env, "get_market", {})["ref"]
    result = call(env, "save_verdict", {"ticker": ticker, "verdict": "confirm", "reasons": "理由充分", "refs": [ref]})
    assert "data" in result, result


def _refs(env):
    table = call(env, "get_rotation_table", {"ticker": B})
    assert "data" in table, table
    read = call(env, "get_price_bars", {"ticker": A})
    assert "data" in read, read
    return [table["ref"], read["ref"]]


def _half(env, holding, refs, verdict="half"):
    args = {"ticker": B, "verdict": verdict, "reasons": "B 的相对强度与行业都更强", "holding_plan_id": holding["id"],
            "weakness": "A 持有数日没有放量，和论点不符", "counter": "A 行业近期偏弱但没破位",
            "cost_response": "两笔手续费合计很小，相对换仓规模可以接受", "refs": refs, **TEXTS}
    return call(env, "save_rotation", args)


def test_cn_half_rotation_floors_to_lots_and_refuses_with_two_lots_message(two_markets_db):
    # A 350 shares: half = 175 → 100 (a lot); B then has room 48,500 + 4,000 = 52,500 / 51 = 1029 → 1000 shares
    a, _ = _scenario(350)
    with market.use("cn"):
        env = _env()
        _verdict(env, B)
        table = call(env, "get_rotation_table", {"ticker": B})["data"]
        half_line = table["holdings"][0]["half"]
        assert half_line["sell_quantity"] == "100" and half_line["buy_shares"] == 1000
        assert table["holdings"][0]["full"]["sell_quantity"] == "350"     # a full rotation sells the odd lot too
        saved = _half(env, a, _refs(env))
    assert "data" in saved, saved
    data = saved["data"]
    assert data["rotation"]["sell_quantity"] == "100.000000" and data["rotation"]["buy_shares"] == "1000.000000"
    assert data["plan"]["shares"] == 1000 and data["plan"]["shares"] % 100 == 0
    assert data["holding"]["sell_quantity"] == "100.000000"
    event = [e for e in _cn(lambda conn: plan_repo.events(conn, a["id"])) if e["event"] == "rotation_instruction"][0]
    assert event["reason"] == "换仓指令：卖出 100 股，换至 " + B


def test_cn_half_rotation_with_less_than_two_lots_is_refused(two_markets_db):
    a, _ = _scenario(150)                                              # half = 75 → 0 lots
    with market.use("cn"):
        env = _env()
        _verdict(env, B)
        table = call(env, "get_rotation_table", {"ticker": B})["data"]
        assert table["holdings"][0]["half"] is None                      # no half line at all
        refs = _refs(env)
        rejected = _half(env, a, refs)
    assert rejected["error"] == "half_needs_two_lots: 持仓不足 200 股，不能半仓换"
    assert _cn(lambda conn: conn.execute("SELECT count(*) FROM v3_rotations").fetchone()[0]) == 0


def test_us_half_rotation_message_is_unchanged(v3_tx):
    seed_run(v3_tx, ("BBB",))
    seed_opening(v3_tx)
    one = add_holding(v3_tx, "AAA", 1, "40", 40.0)
    big = add_holding(v3_tx, "CCC", 1340, "40", 40.0)
    holding_review(v3_tx, one["id"])
    holding_review(v3_tx, big["id"])
    v3_tx.commit()
    env = make_env(session=SESSION, mode="brief", agent_session="t-us", cfg=load_config(), now=NOW)
    _verdict(env, "BBB")
    table = call(env, "get_rotation_table", {"ticker": "BBB"})
    read = call(env, "get_price_bars", {"ticker": "AAA"})
    args = {"ticker": "BBB", "verdict": "half", "reasons": "BBB 更强", "holding_plan_id": one["id"], "weakness": "弱",
            "counter": "无", "cost_response": "可以接受", "refs": [table["ref"], read["ref"]], **TEXTS}
    assert call(env, "save_rotation", args)["error"] == "half_needs_two_shares: 持仓不足 2 股，不能半仓换"


# --------------------------------------------------------------------------- fees

def _trade(conn, request_id, ticker, side, fee, day):
    facts_repo.insert_trade(conn, {"request_id": request_id, "ticker": ticker, "side": side, "quantity": D(100),
                                   "price": D(10), "fee": D(fee), "executed_at": datetime(2026, 10, day, 3, 0, tzinfo=UTC)})


def test_cn_rotation_fees_use_buy_sell_medians_or_default_rates(two_markets_db):  # M15
    cfg = None
    with market.use("cn"):
        cfg = load_config()
    base = {"levels": {"entry_high": D("51")}}
    sizing = {"uncapped_shares": 2500}

    def estimate(conn):
        return facts_rotation._fees(conn, cfg=cfg, base=base, sizing=sizing)

    # no trades at all: both sides at the default rates on 2500 × 51 = 127,500
    # buy: max(127500 × 0.00025 = 31.875, 5) + 127500 × 0.00001 = 1.275 → 33.15; sell adds stamp 127500 × 0.0005 = 63.75 → 96.90
    fees = _cn(estimate)
    assert (fees["buy"], fees["sell"], fees["total"], fees["per_trade"]) == (D("33.15"), D("96.90"), D("130.05"), D("65.03"))
    assert fees["sample"] == 0 and fees["note"] == "没有成交费用记录，买卖两边都按默认费率估"
    # without sizing there is no amount: the commission minimum applies (5 + 0), the sell side has no stamp duty either
    with market.use("cn"), core_tx._tx() as conn:
        assert facts_rotation._fees(conn, cfg=cfg, base=None, sizing={})["total"] == D("10.00")

    def seed(conn):
        for i, fee in enumerate((5, 7, 6), start=1):
            _trade(conn, f"b{i}", "600010.SH", "buy", fee, i)
        _trade(conn, "s1", "600010.SH", "sell", 25, 10)

    _cn(seed)
    fees = _cn(estimate)                                                 # buys: median 6; one sell: 25 — no default needed
    assert (fees["buy"], fees["sell"], fees["total"], fees["per_trade"]) == (D("6.00"), D("25.00"), D("31.00"), D("15.50"))
    assert fees["sample"] == 4 and fees["note"] is None

    sell_missing = _cn(lambda conn: rotation_math.fee_estimate_by_side(
        [t for t in facts_repo.list_trades(conn) if t["side"] == "buy"], lookback=20, notional=D("127500"),
        rates=rotation_math.FeeRates(D("0.00025"), D("5"), D("0.0005"), D("0.00001"))))
    assert (sell_missing["buy"], sell_missing["sell"]) == (D("6.00"), D("96.90"))
    assert sell_missing["note"] == "没有卖出成交费用记录，卖出一边按默认费率估"


def test_cn_comparison_table_fees_come_from_the_per_side_estimate(two_markets_db):
    a, _ = _scenario(350)

    def seed(conn):
        _trade(conn, "fee-b", "600010.SH", "buy", 6, 20)
        _trade(conn, "fee-s", "600010.SH", "sell", 25, 21)

    _cn(seed)
    with market.use("cn"), core_tx.read_only_tx() as conn:
        table = facts_rotation.comparison_table(conn, session=SESSION, cutoff_at=NOW, cfg=load_config(), candidate=B)
    # buys on record: A 0, C 0 (seed trades carry no fee) and 6 → median 0; sell 25
    assert table["fees"]["sample"] == 4 and table["fees"]["note"] is None
    assert table["fees"] == {"per_trade": "12.50", "total": "25.00", "sample": 4, "note": None}


def test_us_rotation_fee_estimate_is_unchanged(v3_db):
    seed_c4(v3_db, ("BBB",))
    rows = facts_repo.list_trades(v3_db)
    table = facts_rotation.comparison_table(v3_db, session=SESSION, cutoff_at=NOW, cfg=load_config(), candidate="BBB")
    expected = rotation_math.fee_estimate(rows, lookback=load_config().v3.rotation_fee_trades)
    assert table["fees"] == {"per_trade": "0.00", "total": "0.00", "sample": 2, "note": None} == {
        "per_trade": f"{expected['per_trade']:.2f}", "total": f"{expected['total']:.2f}", "sample": expected["sample"],
        "note": expected["note"]}
    assert set(table["fees"]) == {"per_trade", "total", "sample", "note"}       # the US table never grows buy / sell keys
