"""Concept cards with US wording get an A-share note: one file per card in docs/knowledge/cn-notes, shown by
``get_concept`` only in the A-share market (offline)."""

import re
from pathlib import Path

import pytest

import investment_assistant.core.market as market
from investment_assistant.core import knowledge
from investment_assistant.toolsurface.reads import get_concept

from cn_tool_support import cn_env

ROOT = Path(__file__).resolve().parents[1]
NOTES_DIR = ROOT / "docs" / "knowledge" / "cn-notes"
US_FLAVOUR = re.compile(r"\b(SPY|QQQ|FRED|SEC)\b|纳指|美元")
REPLACES = {                                    # the US wording -> what its A-share note must name instead
    "SPY": "沪深 300", "QQQ": "沪深 300", "纳指": "沪深 300", "FRED": "国债期限利差", "SEC": "公告", "美元": "人民币",
}


def _flagged() -> set[str]:
    return {c.id for c in knowledge.catalog().concepts.values() if US_FLAVOUR.search(c.body_text)}


def _notes() -> dict[str, str]:
    return {p.stem: p.read_text(encoding="utf-8") for p in NOTES_DIR.glob("*.md")}


def test_every_card_with_us_wording_has_a_cn_note():                                    # found by the test, not listed
    cards = knowledge.catalog().concepts.values()
    flagged = {c.id for c in cards if US_FLAVOUR.search(c.body_text)}
    notes = {p.stem for p in NOTES_DIR.glob("*.md")}
    assert flagged and flagged <= notes
    assert all(Path(NOTES_DIR, f"{i}.md").read_text(encoding="utf-8").strip() for i in flagged)
    assert notes <= {c.id for c in cards}                                                # every note matches a card


def test_market_note_reads_the_file_trimmed_and_is_none_without_one(tmp_path, monkeypatch):
    (tmp_path / "cn-notes").mkdir()
    (tmp_path / "cn-notes" / "indicator.demo.md").write_text("\n\n  A 股口径：示例。\n\n", encoding="utf-8")
    (tmp_path / "cn-notes" / "indicator.blank.md").write_text("  \n", encoding="utf-8")
    monkeypatch.setattr(knowledge, "DEFAULT_ROOT", tmp_path)
    assert knowledge.market_note("indicator.demo") == "A 股口径：示例。"
    assert knowledge.market_note("indicator.missing") is None
    assert knowledge.market_note("indicator.blank") is None
    assert knowledge.market_note("../concepts/indicator.demo") is None                  # an id, never a path
    assert knowledge.market_note("") is None


def test_get_concept_adds_the_note_only_in_cn():
    cat = knowledge.catalog()
    flagged = sorted(_flagged())[0]
    plain = next(c.id for c in cat.concepts.values() if c.id not in _notes())
    us = knowledge.agent_text(cat, flagged)
    assert "market_note" not in us
    with market.use("cn"):
        cn = knowledge.agent_text(cat, flagged)
        assert cn == {**us, "market_note": knowledge.market_note(flagged)} and cn["market_note"]
        assert "market_note" not in knowledge.agent_text(cat, plain)                    # no note, no key
        listing = knowledge.agent_text(cat, None)
        assert set(listing) == {"knowledge_version", "point_in_time", "concepts"}        # the list keeps its shape
        assert set(get_concept(cn_env(), concept_id=flagged)) == set(cn)
    assert knowledge.agent_text(cat, None) == listing and "market_note" not in get_concept(cn_env(), concept_id=flagged)


def test_cn_notes_say_what_replaces_the_us_wording():
    notes, cards = _notes(), knowledge.catalog().concepts
    for card_id in _flagged():
        body, note = cards[card_id].body_text, notes[card_id]
        assert "A 股" in note, card_id
        for us_word, replacement in REPLACES.items():
            if re.search(rf"\b{us_word}\b" if us_word.isascii() else us_word, body):
                assert replacement in note, (card_id, us_word, replacement)
    text = "\n".join(notes.values())
    for phrase in ("沪深 300", "条件单", "国债期限利差", "没有信用利差", "公告", "东方财富", "人民币", "T+1", "涨跌停"):
        assert phrase in text, phrase


@pytest.mark.parametrize("card_id", ["indicator.hy_oas", "indicator.t10y2y", "indicator.dollar_volume_20"])
def test_the_notes_for_three_known_cards_name_the_a_share_figures(card_id):
    note = _notes()[card_id]
    expected = {"indicator.hy_oas": ("没有信用利差", "没有数据源"), "indicator.t10y2y": ("CN10Y2Y", "10 年", "2 年"),
                "indicator.dollar_volume_20": ("3 亿元", "300000000", "成交额")}[card_id]
    assert all(word in note for word in expected[:1]) and any(word in note for word in expected[1:])
