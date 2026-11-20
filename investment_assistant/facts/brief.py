"""v3.5 brief rendering (v3.5 spec §5.8): the ten-section Markdown for draft and final, the error brief and the
Discord summary lines. String assembly only — no database, no config reads; everything comes in through the
`view` dict that facts.view.brief_view produces.

view keys consumed here:
- session, as_of (北京时间), first_run
- today_actions: [{'ticker', 'text'}] in §7.4 order; empty -> section 0 absent
- summary: str | None — the agent's one-liner (final only)
- changes: {'new_plans': [str], 'ended_plans': [str], 'holding_changes': [str], 'trends': [str]} — pre-assembled sentences
- market: the market-view dict
- holdings: holdings_view rows, plus optional 'stage', 'next_target' ({'number','price','pct'} | None), 'trend_text',
  'warning', 'earnings_note' and 'review': {'verdict': 'holds'|'broken'|'unknown', 'reasons': str} (final only)
- signals: [{'ticker', 'kind_texts', 'close', 'stop', 'outcome', 'outcome_text', 'reason'}] — today's buy signals;
  pending_plans: [{'ticker', 'day', 'entry_low', 'entry_high', 'stop', 'target1', 'target2', 'target3', 'shares',
  'valid_until', 'missing_bar', 'signal_kinds', 'short_amount', 'reference'?}] — one line each; missing_bar adds
  「缺日线，未复查」, short_amount 「钱不够，差 X 美元」; a 'reference' (facts.backtest_view.plan_reference) adds a
  「历史参照」 line under it, none for status no_run
- watchlist: [{'ticker', 'role', 'industry', 'status', 'trend_text', 'signals', 'above', 'below'}] — one line each
- stats: [{'kind', 'text', 'count', 'sufficient', 'horizons': {'5': {'n', 'wins', 'mean'}}}]
- account: {'cash', 'equity', 'unrealized_pnl', 'realized_pnl', 'exposure'?} | None
- coverage: the facts.coverage dict; unresolved: {'missing_bars': [ticker], 'agenda': [str], 'signals': [str]}
- footer: {'runtime', 'provider', 'model', 'usage': {'input','output'} | None, 'elapsed_seconds', 'note'} — model
  empty -> 「未选定模型，二次确认未做」
"""

from __future__ import annotations

import re
from datetime import date, datetime
from decimal import ROUND_HALF_UP, Decimal

from investment_assistant.core.texts import (
    CONTROL_ALL_TEXT, NO_EQUITY_TEXT, REGIME_LABEL_TEXT, money_value, price_text, quantity_value,
)
from investment_assistant.facts.coverage import coverage_lines
from investment_assistant.facts.exposure import exposure_text

STATE_TEXT = {"strong": "强", "weak": "弱", "mixed": "混合"}
TIER_TEXT = {"favorable": "有利", "neutral": "中性", "unfavorable": "不利", "insufficient": "样本不足"}
REVIEW_VERDICT_TEXT = {"holds": "成立", "broken": "不成立", "unknown": "无法判断"}
AGENT_OUTCOMES = ("planned", "vetoed", "unknown")  # 草稿里 agent 的结论不出现
STAGE_TEXT = {0: "未到目标位", 1: "已到第 1 目标位", 2: "已到第 2 目标位", 3: "已到第 3 目标位"}
SENTINEL_NO_SIGNAL = "今天没有新的买入信号。"
WEEKLY_EXIT_TEXT = {
    "initial_stop": "初始止损",
    "trailing_stop": "移动止损",
    "thesis_broken": "论点失效",
    "trend_broken": "趋势破坏",
    "manual": "用户自行卖出",
    "max_hold": "持有到期",  # 旧计划的离场原因，只在复盘旧记录时出现
    "rotation": "换仓",
}


def _share(breadth: dict, pct_key: str, above_key: str, eligible_key: str) -> str:
    pct = breadth.get(pct_key)
    if pct is None:
        return "样本不足"
    return f"{pct:.0%}（{breadth.get(above_key, 0)}/{breadth.get(eligible_key, 0)}）"


def _etf_table_rows(table: list[dict]) -> list[str]:
    if not table:
        return []
    shown = table if len(table) <= 6 else table[:3] + table[-3:]
    rows = ["| ETF | 20 日 | RS20 | RS60 | 状态 |", "| --- | ---: | ---: | ---: | --- |"]
    for entry in shown:
        ret20 = f"{entry['ret20']:+.1%}" if entry.get("ret20") is not None else "—"
        rs20 = f"{entry['rs20']:+.2f}" if entry.get("rs20") is not None else "—"
        rs60 = f"{entry['rs60']:+.2f}" if entry.get("rs60") is not None else "—"
        rows.append(f"| {entry['etf']} | {ret20} | {rs20} | {rs60} | {STATE_TEXT.get(entry.get('state') or '', '—')} |")
    return rows


def _market_lines(market: dict) -> list[str]:
    label = market.get("label") or "未知"
    tier = market.get("regime_tier") or "insufficient"
    label_text, tier_text = REGIME_LABEL_TEXT.get(label, label), TIER_TEXT.get(tier, tier)
    # 中性区制的档位也是「中性」：同一个词不写两遍
    lines = [f"- 区制：{label_text}" if label_text == tier_text else f"- 区制：{label_text}（{tier_text}）"]
    breadth = market.get("breadth") or {}
    lines.append(
        f"- 广度：站上 50 日线 {_share(breadth, 'pct_50', 'above_50', 'eligible_50')}；"
        f"站上 200 日线 {_share(breadth, 'pct_200', 'above_200', 'eligible_200')}"
    )
    lines.append(f"- 52 周新高 {breadth.get('new_highs', 0)} 只、新低 {breadth.get('new_lows', 0)} 只")
    spy_ret20 = market.get("spy_ret20")
    lines.append(f"- SPY 20 日 {spy_ret20:+.1%}" if spy_ret20 is not None else "- SPY 20 日样本不足")
    lines.extend(_etf_table_rows(market.get("etf_table") or []))
    return lines


def _change_lines(view: dict) -> list[str]:
    if view.get("first_run"):
        return ["首次运行"]
    changes = view.get("changes") or {}
    lines = [
        *(changes.get("new_plans") or []),
        *(changes.get("ended_plans") or []),
        *(changes.get("holding_changes") or []),
        *(changes.get("trends") or []),
    ]
    return lines or ["没有变化"]


def _pct(value) -> str:
    return "—" if value is None else f"{value:+.1%}"


def _holding_lines(holdings: list[dict], *, final: bool) -> list[str]:
    if not holdings:
        return ["没有持仓记录。"]
    lines: list[str] = []
    for row in holdings:
        if row.get("error"):
            lines.append(f"- {row['ticker']}：持仓记录无法核算（{row['error']}）")
            continue
        parts: list[str] = []
        action = row.get("next_action") or {}
        if action.get("text"):
            parts.append(action["text"])
        if row.get("stop") is not None:
            parts.append(f"止损 {price_text(row['stop'])}")
        if row.get("stage") is not None:
            parts.append(STAGE_TEXT.get(row["stage"], f"阶段 {row['stage']}"))
            target = row.get("next_target")
            if target is not None:
                parts.append(f"下一目标位 {price_text(target['price'])}（距 {_pct(target.get('pct'))}）")
        if row.get("trend_text"):
            parts.append(f"趋势 {row['trend_text']}")
        if row.get("warning"):
            parts.append(f"预警：{row['warning']}")
        pnl, pct = money_value(row.get("unrealized_pnl")), row.get("pnl_pct")
        if pnl is not None:
            parts.append(f"浮动盈亏 {pnl}（{pct:+.1%}）" if pct is not None else f"浮动盈亏 {pnl}")
        elif pct is not None:
            parts.append(f"盈亏 {pct:+.1%}")
        if row.get("earnings_note"):
            parts.append(row["earnings_note"])
        review = row.get("review")
        if final and review:
            verdict = REVIEW_VERDICT_TEXT.get(review.get("verdict"), review.get("verdict"))
            reasons = (review.get("reasons") or "").rstrip().rstrip("。")
            parts.append(f"复查：{verdict}——{reasons}" if reasons else f"复查：{verdict}")
        if not parts and row.get("quantity") is not None:
            parts.append(f"{quantity_value(row['quantity'])} 股，均价 {price_text(row['avg_cost'])}")
        lines.append(f"- {row['ticker']}：" + "，".join(parts) + "。")
    return lines


def _shares_text(shares) -> str:
    return NO_EQUITY_TEXT if shares is None else f"{shares} 股"


def _signed(value: str) -> str:
    return f"+{value}" if Decimal(value) > 0 else value


def _own_control_level(reference: dict) -> str | None:
    """What the control would be called at the reference's own level: the level text without its signal kind
    (``回调结束 × 进攻 × 电子`` → ``进攻 × 电子``), ``全部股票`` for the kind alone (``facts.backtest_view`` names the
    control the same way). None when the reference does not say."""
    kind_text, level_text = reference.get("kind_text"), reference.get("level_text")
    if not kind_text or not level_text:
        return None
    if level_text == kind_text:
        return CONTROL_ALL_TEXT
    prefix = f"{kind_text} × "
    return level_text[len(prefix):] if level_text.startswith(prefix) else None


def _reference_line(reference: dict | None) -> str | None:
    """The 「历史参照」 line under a pending plan. None (no line at all) while there is no backtest result, for a plan
    that did not come from a buy signal (``kind`` is None) and for a reference whose numbers are not there. When the
    control fell back further than the signal group (a coarser level), the line names the level it is compared with:
    「比对照（全部股票）高 0.40R」."""
    if reference is None or reference.get("kind") is None or reference["status"] == "no_run":
        return None
    status = reference["status"]
    if status == "stale_params":
        return f"  - 历史参照：{reference['note']}"
    if status != "ok":
        return "  - 历史参照：样本不足"
    stats, control, run = reference.get("stats"), reference.get("control"), reference.get("run")
    if not (stats and run and reference.get("level_text") and stats.get("signals") is not None):
        return None
    if stats.get("win_rate") is None or stats.get("avg_r") is None or run.get("through") is None:
        return None
    win_rate = (Decimal(stats["win_rate"]) * 100).quantize(Decimal(1), ROUND_HALF_UP)
    line = (
        f"  - 历史参照（{reference['level_text']}，{stats['signals']} 次）：胜率 {win_rate}%，"
        f"每笔平均 {_signed(stats['avg_r'])}R"
    )
    edge = control.get("edge_r") if control else None
    if edge is not None:
        gap = Decimal(edge)
        own = _own_control_level(reference)
        fell_back = own is not None and control.get("level_text") not in (None, own)  # the control is coarser
        named = f"（{control['level_text']}）" if fell_back else ""
        line += "，与对照持平" if gap == 0 else f"，比对照{named}{'高' if gap > 0 else '低'} {abs(gap)}R"
    line += f"；回测截至 {run['through']}"
    return line + ("（偏乐观）" if reference.get("optimistic") else "")


def _pending_plan_lines(plans: list[dict]) -> list[str]:
    if not plans:
        return ["今天没有待入场计划。"]
    lines = []
    for row in plans:
        kinds = "、".join(row.get("signal_kinds") or [])
        targets = "/".join(price_text(row.get(key)) for key in ("target1", "target2", "target3") if row.get(key))
        lines.append(
            f"- {row['ticker']}（第 {row.get('day', 1)} 天{'，' + kinds if kinds else ''}）："
            f"入场 {price_text(row['entry_low'])}–{price_text(row['entry_high'])}，止损 {price_text(row['stop'])}，"
            f"目标 {targets or price_text(row['target1'])}，{_shares_text(row['shares'])}，有效至 {row['valid_until']:%Y-%m-%d}"
            + (f"，钱不够，差 {money_value(row['short_amount'])} 美元" if row.get("short_amount") else "")
            + ("，缺日线，未复查" if row.get("missing_bar") else "")
        )
        reference_line = _reference_line(row.get("reference"))
        if reference_line is not None:
            lines.append(reference_line)
    return lines


def _signal_lines(signals: list[dict], *, final: bool) -> list[str]:
    if not signals:
        return [SENTINEL_NO_SIGNAL]
    lines = []
    for row in signals:
        line = f"- {row['ticker']}：{'、'.join(row['kind_texts'])}，收盘 {price_text(row['close'])}"
        if row.get("stop") is not None:
            line += f"，信号止损 {price_text(row['stop'])}"
        outcome = row.get("outcome")
        if outcome in AGENT_OUTCOMES and not final:
            outcome = None  # 草稿里 agent 的结论还不存在
        if outcome is None:
            line += " → 待二次确认"
        else:
            line += f" → {row.get('outcome_text') or outcome}"
            reason = row.get("reason")
            if reason and reason != row.get("outcome_text"):
                line += f"（{reason}）"
        lines.append(line)
    return lines


def _watch_side(label: str, side: dict | None) -> str | None:
    if side is None:
        return None
    return f"{label} {side['price']} {side['text']}（{_pct(side.get('pct'))}）"


def _watchlist_lines(rows: list[dict]) -> list[str]:
    if not rows:
        return ["关注名单是空的。"]
    lines = []
    for row in rows:
        name = row["ticker"] + (f"（{row['industry']}）" if row.get("industry") else "")
        parts = [row["trend_text"]] if row["status"] == "ok" else ["缺日线" if row["status"] == "no_bar" else "数据不足"]
        if row.get("role") == "holding":
            parts.append("持仓")
        if row.get("signals"):
            parts.append("信号 " + "、".join(row["signals"]))
        parts += [text for text in (_watch_side("上方", row.get("above")), _watch_side("下方", row.get("below"))) if text]
        lines.append(f"- {name}：" + "；".join(parts))
    return lines


def _mean(value) -> str:
    return "—" if value is None else f"{value:+.1%}"


def _stats_lines(stats: list[dict]) -> list[str]:
    if not stats:
        return ["还没有信号记录。"]
    lines = []
    for row in stats:
        if not row.get("sufficient"):
            lines.append(f"- {row['text']}：样本不足（出现 {row['count']} 次）")
            continue
        cells = [
            f"{days} 日 {cell['n']} 次、{cell['wins']} 涨、平均 {_mean(cell['mean'])}"
            for days, cell in row["horizons"].items()
        ]
        lines.append(f"- {row['text']}：出现 {row['count']} 次；" + "；".join(cells))
    return lines


def _account_lines(account: dict | None) -> list[str]:
    if not account:
        return ["还没有账户记录。"]

    def show(value) -> str:
        return "—" if value is None else f"{money_value(value):f}"

    lines = [
        (
            f"- 现金 {show(account.get('cash'))}，总资产 {show(account.get('equity'))}，"
            f"浮动盈亏 {show(account.get('unrealized_pnl'))}，已实现盈亏 {show(account.get('realized_pnl'))}"
        )
    ]
    if account.get("exposure"):
        lines.append(f"- {exposure_text(account['exposure'])}")
    return lines


def _unresolved_lines(view: dict) -> list[str]:
    lines = coverage_lines(view.get("coverage") or {"families": {}, "missing_bars": []}) or [
        "本次没有采集，用的是库里已有的数据。"
    ]
    unresolved = view.get("unresolved") or {}
    # §8 有意保持通用数据质量清单的「缺日线」：待入场计划的逐字提示「缺日线，未复查」
    # 在第 5 段（终审 F1 裁定），两处各司其职。
    for ticker in unresolved.get("missing_bars") or []:
        lines.append(f"- {ticker}：缺日线")
    for item in unresolved.get("agenda") or []:
        lines.append(f"- 未完成：{item}")
    for sentence in unresolved.get("signals") or []:
        lines.append(f"- {sentence}")
    return lines


def _footer_text(view: dict, *, final: bool) -> str:
    session, as_of = view["session"], view["as_of"]
    text = f"数据截至 {session:%Y-%m-%d} 收盘（采集于北京时间 {as_of:%Y-%m-%d %H:%M}）。规则未经验证，不构成投资建议。"
    if not final:
        return text + "金额单位美元。"
    footer = view.get("footer") or {}
    if not footer.get("model"):
        return text + " 未选定模型，二次确认未做。金额单位美元。"
    info = [
        f"运行时 {footer.get('runtime') or '—'}",
        f"提供方 {footer.get('provider') or '—'}",
        f"模型 {footer['model']}",
    ]
    usage = footer.get("usage") or {}
    if usage:
        info.append(f"token 输入 {usage.get('input', 0)}、输出 {usage.get('output', 0)}")
    if footer.get("elapsed_seconds") is not None:
        info.append(f"耗时 {footer['elapsed_seconds']} 秒")
    text += " " + "；".join(info) + "。"
    if footer.get("note"):
        text += footer["note"]
    return text + "金额单位美元。"


SECTION_TITLES: tuple[tuple[str, str], ...] = (
    ("actions", "今日操作"),
    ("summary", "一句话"),
    ("changes", "和昨天比变了什么"),
    ("market", "市场环境"),
    ("holdings", "持仓体检"),
    ("signals", "新信号与待入场计划"),
    ("watchlist", "关注名单一览"),
    ("stats", "信号计分"),
    ("account", "账户"),
    ("unresolved", "今天下不了结论的"),
)
_SECTION_KEYS_BY_TITLE = {title: key for key, title in SECTION_TITLES}


def _heading(key: str) -> str:
    title = dict(SECTION_TITLES)[key]
    return f"## {title}"


def split_brief(markdown: str) -> dict:
    """Split a rendered brief into its known sections without discarding unknown text."""
    text = markdown.replace("\r\n", "\n")
    if text.startswith("# "):
        _, _, text = text.partition("\n")

    text = text.rstrip()
    paragraph_parts = re.split(r"(\n(?:[ \t]*\n)+)", text) if text else []
    footer = None
    if paragraph_parts and paragraph_parts[-1].startswith("数据截至"):
        footer = paragraph_parts.pop()
        if paragraph_parts:
            paragraph_parts.pop()
        text = "".join(paragraph_parts)

    lead_lines: list[str] = []
    sections: list[dict] = []
    seen: set[str] = set()
    current_key: str | None = None
    current_lines: list[str] = []

    def save_current() -> None:
        if current_key is not None:
            sections.append(
                {
                    "key": current_key,
                    "title": dict(SECTION_TITLES)[current_key],
                    "markdown": "\n".join(current_lines).strip(),
                }
            )

    for line in text.split("\n"):
        title = line.rstrip()
        key = _SECTION_KEYS_BY_TITLE.get(title[3:]) if title.startswith("## ") else None
        if key is not None and key not in seen:
            save_current()
            current_key = key
            current_lines = []
            seen.add(key)
        elif current_key is None:
            lead_lines.append(line)
        else:
            current_lines.append(line)
    save_current()

    lead = "\n".join(line for line in lead_lines if line.strip() != "二次确认未完成").strip() or None
    return {"lead": lead, "sections": sections, "footer": footer}


def render_brief(view: dict, *, final: bool) -> str:
    """The ten-section brief (v3.5 spec §5.8). `final=False` is the draft: the agent parts are gone (the summary,
    the holding review conclusions, the signal confirmations) and the title is followed by 「二次确认未完成」."""
    head = [f"# 简报 · {view['session']:%Y-%m-%d}"]
    if not final:
        head.append("二次确认未完成")
    sections: list[list[str]] = [head]
    actions = view.get("today_actions") or []
    if actions:
        sections.append([_heading("actions"), *[f"- {row['ticker']}：{row['text']}" for row in actions]])
    if final and view.get("summary"):
        sections.append([_heading("summary"), view["summary"]])
    sections.append([_heading("changes"), *_change_lines(view)])
    sections.append([_heading("market"), *_market_lines(view.get("market") or {})])
    sections.append([_heading("holdings"), *_holding_lines(view.get("holdings") or [], final=final)])
    sections.append(
        [
            _heading("signals"),
            *_signal_lines(view.get("signals") or [], final=final),
            *_pending_plan_lines(view.get("pending_plans") or []),
        ]
    )
    sections.append([_heading("watchlist"), *_watchlist_lines(view.get("watchlist") or [])])
    sections.append([_heading("stats"), *_stats_lines(view.get("stats") or [])])
    sections.append([_heading("account"), *_account_lines(view.get("account"))])
    sections.append([_heading("unresolved"), *_unresolved_lines(view)])
    sections.append([_footer_text(view, final=final)])
    return "\n\n".join("\n".join(section) for section in sections) + "\n"


def render_error_brief(*, session: date, as_of: datetime, error: str, has_holdings: bool) -> str:
    """The reason-only brief of spec §5: with holdings the first line warns that stops
    could not be checked today."""
    lead = f"今天无法检查止损：{error}" if has_holdings else f"今天没有简报：{error}"
    footer = (
        f"数据截至 {session:%Y-%m-%d} 收盘（采集于北京时间 {as_of:%Y-%m-%d %H:%M}）。规则未经验证，不构成投资建议。"
    )
    return f"# 简报 · {session:%Y-%m-%d}\n\n{lead}\n\n{footer}\n"


def discord_lines(view: dict, *, brief_path: str) -> list[str]:
    """The Discord summary：今日操作、一句话、持仓操作、新信号各一行、新计划、结束的计划，最后是简报文件。"""
    lines: list[str] = []
    for row in view.get("today_actions") or []:
        lines.append(f"{row['ticker']}：{row['text']}")
    if view.get("summary"):
        lines.append(view["summary"])
    for row in view.get("holdings") or []:
        action = row.get("next_action")
        if action and action.get("text"):
            lines.append(f"{row['ticker']}：{action['text']}")
    for row in view.get("signals") or []:
        outcome = f" → {row['outcome_text']}" if row.get("outcome_text") else ""
        lines.append(f"新信号 {row['ticker']}：{'、'.join(row['kind_texts'])}{outcome}")
    changes = view.get("changes") or {}
    if changes.get("new_plans"):
        lines.append("新计划：" + "；".join(changes["new_plans"]))
    if changes.get("ended_plans"):
        lines.append("结束的计划：" + "；".join(changes["ended_plans"]))
    lines.append(f"简报文件：{brief_path}")
    return lines


def _hypothetical_sentence(simulation: dict | None) -> str:
    """没买计划的假设结果一句（spec §5.3 / §5.4）：未成交写原因，已离场写日期价格原因与 R，
    进行中按最后一根收盘写浮动 R。"""
    if not simulation:
        return "如果照做：—"
    if simulation.get("status") == "not_filled":
        reason = "收盘跌破止损" if simulation.get("reason") == "close_below_stop" else "价格未进入场区间"
        return f"如果照做：未成交，{reason}"
    if simulation.get("status") == "exited":
        why = WEEKLY_EXIT_TEXT.get(simulation.get("exit_reason") or "", simulation.get("exit_reason") or "—")
        return (
            f"如果照做：{simulation['exit_session']:%Y-%m-%d} 以 {price_text(simulation['exit_price'])} 离场"
            f"（{why}），R {simulation['r_multiple']}"
        )
    return (
        f"如果照做：进行中（{simulation['exit_session']:%Y-%m-%d} 收盘 {price_text(simulation['exit_price'])}，"
        f"R {simulation['r_multiple']}）"
    )


def render_weekly(weekly: dict, *, as_of: datetime) -> str:
    """周报（spec §5.4）：结束的计划、已平仓、没买的、账户、本周信号，页脚与简报同句加「金额单位美元」；
    没有记录的周写「本周没有结束的计划」。"""
    sections = [[f"# 周报 · {weekly['week_start']:%Y-%m-%d}–{weekly['week_end']:%Y-%m-%d}"]]
    ended = ["## 结束的计划"]
    if not weekly.get("ended"):
        ended.append("本周没有结束的计划。")
    else:
        ended.append(f"本周结束 {weekly['ended']} 份：照做 {weekly['followed']} 份、有偏差 {weekly['deviated']} 份。")
        counts = weekly.get("tag_counts") or {}
        if counts:
            ended.append("偏差标签：" + "、".join(f"{text} ×{count}" for text, count in counts.items()) + "。")
    sections.append(ended)
    closed = weekly.get("closed") or []
    if closed:
        rows = ["## 已平仓"]
        for row in closed:
            r = row.get("r_multiple")
            why = WEEKLY_EXIT_TEXT.get(row.get("exit_reason") or "", row.get("exit_reason") or "—")
            tags = "、".join(row.get("tags") or []) or "无"
            rows.append(f"- {row['ticker']}：R {r if r is not None else '—'}，{why}，标签：{tags}")
        rows.append(f"R 合计 {weekly.get('total_r', 0)}。")  # §5.4：只含已平仓，不含假设结果
        sections.append(rows)
    not_bought = weekly.get("not_bought") or []
    if not_bought:
        rows = ["## 没买的计划"]
        for row in not_bought:
            rows.append(
                f"- {row['ticker']}：{row.get('end_reason') or '—'}，{_hypothetical_sentence(row.get('hypothetical'))}。"
            )
        sections.append(rows)

    def show(value) -> str:
        return "—" if value is None else f"{money_value(value)}"

    account_line = (
        f"- 周初总资产 {show(weekly.get('equity_start'))}，周末总资产 {show(weekly.get('equity_end'))}，"
        f"本周已实现盈亏 {show(weekly.get('realized_pnl'))}。"
    )
    sections.append(["## 账户", account_line])
    signals = weekly.get("signals") or {}
    rows = ["## 本周信号"]
    kinds = signals.get("kinds") or []
    if not kinds:
        rows.append("本周没有出现信号。")
    for item in kinds:
        planned = f"，出计划 {item['planned']} 次" if item.get("planned") else ""
        rows.append(f"- {item['text']} {item['count']} 次{planned}")
    sections.append(rows)
    footer = (
        f"数据截至 {weekly['week_end']:%Y-%m-%d} 收盘（采集于北京时间 {as_of:%Y-%m-%d %H:%M}）。"
        "规则未经验证，不构成投资建议。金额单位美元。"
    )
    sections.append([footer])
    return "\n\n".join("\n".join(section) for section in sections) + "\n"
