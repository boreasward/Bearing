"""v3.4 phase 2 / Task 3: the tech-growth ranking layer and limit marks on trigger rows."""

from investment_assistant.facts.ranking import rank_candidates

TECH = ("电子", "计算机", "通信", "电力设备", "医药生物", "国防军工")
OLD_ROW_KEYS = {
    "ticker",
    "rank",
    "screen_group",
    "trigger_rules",
    "rs",
    "atr_pct",
    "setup_tier",
    "industry",
    "industry_tier",
    "reason",
    "detail",
}


def _row(ticker, group, *, rs):
    rules = ["volume_breakout"] if group == "trigger" else []
    return {
        "ticker": ticker,
        "group": group,
        "trigger_rules": rules,
        "rs": rs,
        "atr_pct": 0.03,
        "rank": None,
        "selected": True,
    }


def _results():
    return [
        _row("A", "trigger", rs=0.50),
        _row("B", "setup", rs=0.10),
        _row("C", "trigger", rs=0.20),
        _row("D", "setup", rs=0.40),
        _row("E", "setup", rs=0.05),
    ]


GROUPS = {"A": "银行", "B": "电子", "C": "电子", "D": "银行", "E": "计算机"}
INDUSTRY = {name: {"tier": "neutral"} for name in ("银行", "电子", "计算机")}


def test_empty_tech_list_keeps_the_old_order_and_keys():
    rows = rank_candidates(_results(), setup={}, industry=INDUSTRY, groups=GROUPS)
    assert [r["ticker"] for r in rows] == ["A", "C", "D", "B", "E"]
    assert set(rows[0]) == OLD_ROW_KEYS and all("科技成长" not in r["reason"] for r in rows)
    assert all(set(r) == OLD_ROW_KEYS for r in rows)


def test_tech_layer_sits_after_trigger_group_and_before_setup_tier():  # M9
    rows = rank_candidates(_results(), setup={}, industry=INDUSTRY, groups=GROUPS, tech=TECH)
    assert [r["ticker"] for r in rows] == ["C", "A", "B", "E", "D"]  # 触发组的非科技 A 仍在形态组的科技 B 之前
    assert {r["ticker"] for r in rows} == {"A", "B", "C", "D", "E"}  # 入选集合不变
    assert [("科技成长" in r["reason"]) for r in rows] == [True, False, True, True, False]
    assert [r["tech_growth"] for r in rows] == [True, False, True, True, False]
    assert [r["rank"] for r in rows] == [1, 2, 3, 4, 5]


def test_tech_label_sits_between_industry_text_and_rs():
    rows = {r["ticker"]: r for r in rank_candidates(_results(), setup={}, industry=INDUSTRY, groups=GROUPS, tech=TECH)}
    assert rows["B"]["reason"] == "形态待触发 · 电子 中性 · 科技成长 · RS 0.10"
    assert rows["C"]["reason"] == "放量突破 · 形态近期样本不足（0 次）· 电子 中性 · 科技成长 · RS 0.20"
    assert rows["A"]["reason"] == "放量突破 · 形态近期样本不足（0 次）· 银行 中性 · RS 0.50"


def test_tech_layer_beats_setup_tier_inside_a_group():
    results = [_row("A", "trigger", rs=0.9), _row("C", "trigger", rs=0.1)]
    setup = {"volume_breakout": {"tier": "favorable", "n": 10, "wins": 8, "mean_return": 0.03}}
    rows = rank_candidates(results, setup=setup, industry=INDUSTRY, groups=GROUPS, tech=TECH)
    # 同组同形态档位，科技成长的 C 先于非科技的 A（尽管 A 的 RS 更高）
    assert [r["ticker"] for r in rows] == ["C", "A"]


def test_limit_up_trigger_row_is_marked_and_unknown_is_said():
    results = [
        {**_row("A", "trigger", rs=0.5), "limit": "up"},
        {**_row("C", "trigger", rs=0.2), "limit": "unknown"},
        {**_row("D", "setup", rs=0.4), "limit": "up"},
    ]
    rows = {r["ticker"]: r for r in rank_candidates(results, setup={}, industry=INDUSTRY, groups=GROUPS)}
    assert rows["A"]["reason"].endswith(" · 当日涨停") and rows["C"]["reason"].endswith(" · 未能判断是否涨跌停")
    assert "涨停" not in rows["D"]["reason"]  # 形态组的行不带
    assert (rows["A"]["limit"], rows["C"]["limit"], rows["D"]["limit"]) == ("up", "unknown", "up")


def test_other_limit_states_leave_the_reason_alone_but_keep_the_key():
    results = [{**_row("A", "trigger", rs=0.5), "limit": "none"}, {**_row("C", "trigger", rs=0.2), "limit": "down"}]
    rows = {r["ticker"]: r for r in rank_candidates(results, setup={}, industry=INDUSTRY, groups=GROUPS)}
    assert rows["A"]["reason"].endswith("RS 0.50") and rows["C"]["reason"].endswith("RS 0.20")
    assert (rows["A"]["limit"], rows["C"]["limit"]) == ("none", "down")
