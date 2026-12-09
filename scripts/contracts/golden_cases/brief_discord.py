"""Golden cases of the Discord summary lines of the final brief."""

from __future__ import annotations

from investment_assistant.facts.brief import discord_lines

SOURCE = 'investment_assistant.facts.brief.discord_lines'
PATH = '/var/briefs/2026-11-04.md'

VIEWS = {
    'empty': {},
    'summary_only': {'summary': '今天没有需要操作的。'},
    'empty_summary_is_left_out': {'summary': ''},
    'everything': {
        'today_actions': [{'ticker': 'AAA', 'text': '收盘价在止损之下，下一个交易日卖出'}, {'ticker': 'BBB', 'text': '确认止损单'}],
        'summary': '一句话：大盘中性，两只要处理。',
        'holdings': [
            {'ticker': 'AAA', 'next_action': {'text': '卖出 10 股'}},
            {'ticker': 'BBB', 'next_action': {'text': ''}},
            {'ticker': 'CCC', 'next_action': None},
            {'ticker': 'DDD'},
        ],
        'signals': [
            {'ticker': 'NVDA', 'kind_texts': ['回调结束', '区间突破'], 'outcome_text': '出计划'},
            {'ticker': 'AMD', 'kind_texts': ['超跌筑底'], 'outcome_text': None},
        ],
        'changes': {'new_plans': ['NVDA 待入场', 'AMD 待入场'], 'ended_plans': ['KO 过期']},
    },
    'changes_without_plans': {'changes': {'new_plans': [], 'ended_plans': [], 'trends': ['X 转弱']}},
}


def cases() -> list[dict]:
    return [{'source': SOURCE, 'case': f'discord_lines.{name}', 'input': {'view': view, 'brief_path': PATH},
             'output': discord_lines(view, brief_path=PATH)} for name, view in VIEWS.items()]
