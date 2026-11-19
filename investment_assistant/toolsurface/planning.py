"""Plan tools (v3.5 spec §5.4): ``compute_plan_levels`` reads the plan a buy signal of the day gets, ``save_verdict``
records the agent's second look, ``save_plan`` writes the plan.

Every price, share count and date comes from ``facts.checkups.signal_plan``; the agent supplies the thesis, the
invalidation, the counter-evidence and the entry type, nothing numeric. A plan needs a buy signal today and a
``confirm`` verdict from today."""

from __future__ import annotations

from investment_assistant.analysis.signals import SIGNAL_TEXT
from investment_assistant.core.texts import NO_EQUITY_TEXT, money_value, price_text
from investment_assistant.execution.entry_rules import ENTRY_TYPES
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.checkups import signal_plan
from investment_assistant.facts.exposure import exposure_row
from investment_assistant.toolsurface.env import ToolEnv
from investment_assistant.toolsurface.reads import scope_tickers
from investment_assistant.toolsurface.validation import ToolError, in_scope, normalize_ticker, plan_view

VERDICTS = ("confirm", "veto", "unknown")
INCOMPLETE_WARNING = "有持仓缺日线，仓位占比偏低"  # 钱够而有持仓缺收盘时计划照常保存，只加这一条警告
STOP_FAR_TEXT = "止损较远，股数少"
NO_ROOM_TEXT = {
    "risk": "每笔风险预算不够买 1 股，不出计划",
    "single": "单只仓位上限内买不了 1 股，不出计划",
}
NO_RECORDED_SIGNAL = "no_signal: 当天没有记录在案的买入信号（只认关注名单与持仓上、每日任务记下的信号）"
# 确认之后存计划被拒、而当天确有买入信号：信号结果记 unknown（议程算做完），原因写拒绝的代码与说明
SETTLING_REFUSALS = ("active_plan_exists", "earnings_in_validity", "no_room", "plan_blocked")
EARNINGS_REFUSAL = "earnings_in_validity: 财报日落在计划有效期内，不出计划"
LEGACY_MAX_HOLD_SESSIONS = 20  # v3_plans.max_hold_sessions 仍是 NOT NULL（迁移 032）；v3.5 不再按持有天数卖出，只写这个占位值


class _Refused:
    """save_plan 的一次被拒：由 ``_work`` 带出事务，提交后再抛给调用方。"""

    def __init__(self, error: ToolError):
        self.error = error


def _settle_refused(env: ToolEnv, ticker: str, error: ToolError) -> None:
    """The stock has a buy signal today and the plan was refused: settle the signal as ``unknown`` with the refusal as
    its reason, so the agenda counts it as done instead of sending the session round again. Only a signal that is
    still open changes (a ``planned`` or ``vetoed`` one stays); a later successful ``save_plan`` still sets ``planned``."""
    code = str(error).split(":", 1)[0]
    if code not in SETTLING_REFUSALS:
        return
    env.write(
        lambda conn: checkup_repo.set_outcome(
            conn, ticker=ticker, session=env.session, outcome="unknown", reason=str(error)
        )
    )


def _warnings(plan: dict, *, incomplete: bool) -> list[str]:
    """The plan's warnings as stored: the earnings codes the page already knows, then the v3.5 sentences."""
    texts = [STOP_FAR_TEXT if code == "stop_far" else code for code in plan["warnings"]]
    if plan["near_resistance"] is not None:
        texts.append(f"上方 {price_text(plan['near_resistance'])} 处有近阻力")
    sizing = plan["sizing"]
    if sizing.get("short_amount") is not None:
        texts.append(f"钱不够，差 {money_value(sizing['short_amount'])} 美元")
    if sizing.get("status") == "no_equity":
        texts.append(NO_EQUITY_TEXT)
    if incomplete:
        texts.append(INCOMPLETE_WARNING)
    return texts


def compute_plan_levels(env: ToolEnv, *, ticker: str) -> dict:
    """宿主算术：当天买入信号给出的入场区间、止损、三个目标位、有效期与按风险预算的股数；当天没有记录在案的买入信号时报
    no_signal。"""
    ticker = normalize_ticker(ticker)

    def _read(conn):
        if not checkup_repo.has_buy_signal(conn, ticker, env.session):
            raise ValueError(NO_RECORDED_SIGNAL)
        plan = signal_plan(conn, ticker=ticker, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg)
        exposure = exposure_row(conn, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg)
        sizing = plan["sizing"]
        return {
            "ticker": ticker,
            "session": env.session,
            "close": price_text(plan["close"]),
            "atr": price_text(plan["atr"]),
            "signals": [
                {"kind": s["kind"], "text": SIGNAL_TEXT[s["kind"]], "stop": price_text(s["stop"])}
                for s in plan["signals"]
            ],
            "signal_kinds": plan["signal_kinds"],
            "levels": {key: price_text(value) for key, value in plan["levels"].items()},
            "target_sources": plan["target_sources"],
            "risk": price_text(plan["risk"]),
            "near_resistance": None if plan["near_resistance"] is None else price_text(plan["near_resistance"]),
            "valid_from": plan["valid_from"],
            "valid_until": plan["valid_until"],
            "shares": plan["shares"],
            "sizing": sizing,
            "short": bool(sizing.get("short")),
            "short_amount": sizing.get("short_amount"),
            "exposure": exposure,
            "invalid": plan["invalid"],
            "warnings": _warnings(plan, incomplete=bool(exposure["incomplete"])),
            "entry_types": list(ENTRY_TYPES),
        }

    return env.read(_read)


def save_verdict(
    env: ToolEnv, *, ticker: str, verdict: str, reasons: str, counter: str = "", refs: list | None = None
) -> dict:
    """The second look at a stock: confirm / veto / unknown, with reasons. veto and unknown settle the day's buy
    signals of the stock (``vetoed`` / ``unknown``); a veto also ends a pending plan of the stock."""
    ticker = normalize_ticker(ticker)
    refs = list(refs or [])
    if verdict not in VERDICTS:
        raise ValueError("invalid_verdict")
    if not isinstance(reasons, str) or not 1 <= len(reasons) <= 2000:
        raise ValueError("invalid_argument: reasons 需为 1–2000 字")
    text = counter if isinstance(counter, str) else ""
    if not isinstance(counter, str) or any(not isinstance(ref, str) for ref in refs):
        raise ValueError("invalid_argument: counter / refs 类型不符")

    def _work(conn):
        if not in_scope(env.mode, ticker, scope_tickers(conn, env)):
            raise ValueError("out_of_scope")
        known = facts_repo.tool_call_refs(conn, env.agent_session)
        if any(ref not in known for ref in refs) or (verdict in ("confirm", "veto") and not refs):
            raise ValueError("invalid_refs")
        saved = facts_repo.upsert_verdict(
            conn,
            {
                "session": env.session,
                "ticker": ticker,
                "verdict": verdict,
                "reasons": reasons,
                "counter": text,
                "refs": refs,
                "origin": env.mode,
                "agent_session": env.agent_session,
            },
        )
        if verdict in ("veto", "unknown"):
            checkup_repo.set_outcome(
                conn,
                ticker=ticker,
                session=env.session,
                outcome="vetoed" if verdict == "veto" else "unknown",
                reason=reasons,
            )
        pending = plan_repo.active_plan(conn, ticker)
        if verdict == "veto" and pending is not None and pending["status"] == "pending":
            plan_repo.update_plan(
                conn, pending["id"], status="invalidated", ended_session=env.session, end_reason=reasons
            )
            plan_repo.insert_event(
                conn,
                {
                    "plan_id": pending["id"],
                    "session": env.session,
                    "event": "invalidated",
                    "reason": reasons,
                    "before": {"status": "pending"},
                    "after": {"status": "invalidated"},
                    "source": "agent",
                    "refs": refs,
                },
            )
        return saved

    return env.write(_work)


def save_plan(
    env: ToolEnv,
    *,
    ticker: str,
    thesis: str,
    invalidation: str,
    entry_type: str = "zone_limit",
    counter: str = "",
    refs: list | None = None,
) -> dict:
    """检查顺序固定：范围 → 当天的确认结论 → 入场类型 → 当天有记录在案的买入信号（每日任务记下的，名单与持仓之外的
    股票没有）→ 已有有效计划 → 财报在有效期内 → 买得起 1 股。价位、目标位、股数与有效期全部取自 ``signal_plan``；
    「钱不够」时计划照常保存，警告里写差额。信号在而计划被拒时，信号结果记 ``unknown``（原因是拒绝的代码与说明）。"""
    ticker = normalize_ticker(ticker)
    refs = list(refs or [])
    if (
        not isinstance(thesis, str)
        or not isinstance(invalidation, str)
        or not isinstance(counter, str)
        or any(not isinstance(ref, str) for ref in refs)
    ):
        raise ValueError("invalid_argument: thesis / invalidation / counter / refs 类型不符")

    def _work(conn):
        if not in_scope(env.mode, ticker, scope_tickers(conn, env)):
            raise ValueError("out_of_scope")
        verdict = facts_repo.verdicts(conn, env.session).get(ticker)
        if verdict is None or verdict["verdict"] != "confirm":
            raise ValueError("no_confirm_verdict")
        if entry_type not in ENTRY_TYPES:
            allowed = "、".join(ENTRY_TYPES)
            raise ValueError(f"invalid_entry_type: 需为 {allowed} 之一")
        if not checkup_repo.has_buy_signal(conn, ticker, env.session):
            raise ValueError(NO_RECORDED_SIGNAL)
        plan = signal_plan(conn, ticker=ticker, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg)
        existing = plan_repo.active_plan(conn, ticker)
        if existing is not None:
            return _Refused(ToolError("active_plan_exists: 该股票已有有效计划", detail=plan_view(existing)))
        if "earnings_in_validity" in plan["invalid"]:
            return _Refused(ToolError(EARNINGS_REFUSAL))
        if "no_room" in plan["invalid"]:
            return _Refused(
                ToolError(f"no_room: {NO_ROOM_TEXT.get(plan['sizing'].get('applied_cap'), NO_ROOM_TEXT['single'])}")
            )
        if plan["invalid"]:  # signal_plan 以后多出来的拒绝原因也不能写出计划
            return _Refused(ToolError(f"plan_blocked: {', '.join(plan['invalid'])}"))
        exposure = exposure_row(conn, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg)
        levels = plan["levels"]
        saved = plan_repo.insert_plan(
            conn,
            {
                "session": env.session,
                "ticker": ticker,
                "origin": env.origin,
                "entry_type": entry_type,
                "entry_low": levels["entry_low"],
                "entry_high": levels["entry_high"],
                "stop": levels["stop"],
                "target1": levels["target1"],
                "target2": levels["target2"],
                "target3": levels["target3"],
                "target_sources": plan["target_sources"],
                "initial_stop": levels["stop"],
                "atr": plan["atr"],
                "levels_source": "host",
                "max_hold_sessions": LEGACY_MAX_HOLD_SESSIONS,
                "valid_from": plan["valid_from"],
                "valid_until": plan["valid_until"],
                "shares": plan["shares"],
                "sizing": plan["sizing"],
                "warnings": _warnings(plan, incomplete=bool(exposure["incomplete"])),
                "signal_kinds": plan["signal_kinds"],
                "thesis": thesis,
                "invalidation": invalidation,
                "counter": counter,
                "refs": refs,
                "agent_session": env.agent_session,
            },
        )
        plan_repo.insert_event(
            conn,
            {
                "plan_id": saved["id"],
                "session": env.session,
                "event": "created",
                "reason": thesis,
                "before": {},
                "after": {"status": "pending"},
                "source": "agent",
                "refs": refs,
            },
        )
        checkup_repo.set_outcome(
            conn, ticker=ticker, session=env.session, outcome="planned", reason=thesis, plan_id=saved["id"]
        )
        return plan_view(saved)

    result = env.write(_work)
    if isinstance(result, _Refused):
        # 拒绝要先落库再抛：env.write 遇到异常会整笔回滚，结果得在抛出之前的事务里提交
        _settle_refused(env, ticker, result.error)
        raise result.error
    return result
