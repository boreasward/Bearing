"""The A-share supplement to the agent's instructions: what it says, and where it is attached (offline)."""

from datetime import date
from pathlib import Path

import investment_assistant.core.market as market
from investment_assistant.daily import session as daily_session
from investment_assistant.runtime import base, chat

ROOT = Path(__file__).resolve().parents[1]
SUPPLEMENT = ROOT / "agent" / "market-cn.md"
SESSION = date(2026, 11, 12)


def _workspace(name: str) -> str:
    return (ROOT / "agent" / name).read_text(encoding="utf-8").strip()


def test_supplement_names_every_required_topic():
    text = SUPPLEMENT.read_text(encoding="utf-8")
    for phrase in ("T+1", "条件单", "每手 100 股", "涨跌停", "当日涨停", "未能判断是否涨跌停", "只有标题", "信用利差",
                   "股数与价位", "明天开盘前"):
        assert phrase in text, phrase


def test_supplement_states_the_rules_not_just_the_words():
    text = SUPPLEMENT.read_text(encoding="utf-8")
    for fact in ("买入当天不能卖", "长期有效", "只当天有效", "主板", "±10%", "涨停买不进", "跌停卖不出", "宿主"):
        assert fact in text, fact


def test_market_supplement_is_empty_in_us_and_the_file_in_cn():
    assert base.market_supplement() == ""
    with market.use("cn"):
        assert base.market_supplement() == SUPPLEMENT.read_text(encoding="utf-8").strip() != ""


def test_cn_session_prompt_has_the_supplement_and_us_prompt_is_unchanged():
    instructions, playbook = _workspace("instructions.md"), _workspace("playbook.md")
    header = daily_session.TASK_HEADER.format(session=SESSION.isoformat())
    assert daily_session._prompt(SESSION) == f"{instructions}\n\n{playbook}\n\n{header}"        # byte for byte
    with market.use("cn"):
        prompt = daily_session._prompt(SESSION)
    supplement = _workspace("market-cn.md")
    assert prompt == f"{instructions}\n\n{playbook}\n\n{supplement}\n\n{header}"
    assert prompt.endswith(header)                                                                # the task stays last


def test_first_chat_turn_prompt_follows_the_market():
    playbook = _workspace("playbook.md")
    assert chat.first_turn_prompt("问题") == f"{playbook}\n\n问题"
    with market.use("cn"):
        assert chat.first_turn_prompt("问题") == f"{playbook}\n\n{_workspace('market-cn.md')}\n\n问题"
