"""agent 工作区（spec §9.5）：两个说明文件存在、非空、不含「降级」，说明文件含止损纪律增补。离线。"""

from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
INSTRUCTIONS = ROOT / "agent" / "instructions.md"
PLAYBOOK = ROOT / "agent" / "playbook.md"


def test_workspace_files_exist_and_are_non_empty():
    for path in (INSTRUCTIONS, PLAYBOOK):
        assert path.is_file(), path
        assert path.read_text(encoding="utf-8").strip()


def test_instructions_carry_the_discipline_addendum():
    text = INSTRUCTIONS.read_text(encoding="utf-8")
    assert "不给出也不修改止损价、卖出价和股数" in text
    assert "只引用工具返回" in text


def test_workspace_never_says_degradation():
    for path in (INSTRUCTIONS, PLAYBOOK):
        assert "降级" not in path.read_text(encoding="utf-8")


def test_playbook_has_four_sections_and_the_nomination_discipline():
    """v3.5：持仓复查、信号确认、一句话总结、对话里的行业提名；提名来自模型自己的知识，用户确认后才写名单。"""
    text = PLAYBOOK.read_text(encoding="utf-8")
    sections = [line for line in text.splitlines() if line.startswith("## ")]
    assert sections == ["## 一、持仓复查", "## 二、信号确认", "## 三、一句话总结", "## 对话里", "## 纪律"]
    assert "提名来自模型自己的知识，可能过时" in text
    assert "ensure_data" in text and "get_checkup" in text and "watchlist_add" in text
    assert "不要替用户确认" in text


def test_playbook_names_no_removed_tool_or_concept():
    text = PLAYBOOK.read_text(encoding="utf-8") + INSTRUCTIONS.read_text(encoding="utf-8")
    removed = (
        "get_candidates", "continue_plan", "revise_plan", "get_rotation_table", "save_rotation",
        "withdraw_rotation", "get_research", "start_research", "conclude_research", "drop_research",
        "换仓", "研究", "名额", "再次上榜", "趋势回踩修复", "放量突破",
    )  # fmt: skip
    assert [word for word in removed if word in text] == []


def test_playbook_never_lets_the_agent_pass_a_price_or_share_count():
    text = PLAYBOOK.read_text(encoding="utf-8")
    for word in ("levels", "stop", "target1", "shares", "quantity", "max_hold_sessions"):
        assert word in text  # 只出现在「不要自带」的清单里
    assert "不要自带" in text
