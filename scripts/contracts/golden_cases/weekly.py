"""Golden cases of the weekly report. ``tag_counts`` is written as pairs: the report keeps the order the tags were
first seen, which a JSON object with sorted keys would lose."""

from __future__ import annotations

from datetime import date, datetime
from decimal import Decimal
from zoneinfo import ZoneInfo

from investment_assistant.facts.brief import render_weekly

SOURCE = 'investment_assistant.facts.brief.render_weekly'
BEIJING = ZoneInfo('Asia/Shanghai')


def week(start: date, end: date, **extra) -> dict:
    base = {
        'week_start': start, 'week_end': end, 'ended': 0, 'followed': 0, 'deviated': 0, 'tag_counts': {},
        'closed': [], 'total_r': Decimal('0'), 'not_bought': [], 'equity_start': None, 'equity_end': None,
        'realized_pnl': Decimal('0'), 'signals': {'total': 0, 'kinds': []},
    }
    return base | extra


def simulation(status, **extra) -> dict:
    base = {'status': status, 'reason': None, 'exit_session': None, 'exit_price': None, 'exit_reason': None,
            'r_multiple': None}
    return base | extra


FULL = week(
    date(2026, 11, 2), date(2026, 11, 6), ended=5, followed=3, deviated=2,
    tag_counts={'止损触及后晚卖': 2, '超出入场区间买入': 1},
    closed=[
        {'plan_id': 1, 'ticker': 'AAA', 'r_multiple': Decimal('-1.30'), 'exit_reason': 'initial_stop',
         'tags': ['止损触及后晚卖', '超出入场区间买入']},
        {'plan_id': 2, 'ticker': 'BBB', 'r_multiple': None, 'exit_reason': None, 'tags': []},
        {'plan_id': 3, 'ticker': 'CCC', 'r_multiple': Decimal('2.00'), 'exit_reason': 'something_else', 'tags': []},
    ],
    total_r=Decimal('0.70'),
    not_bought=[
        {'plan_id': 4, 'ticker': 'DDD', 'end_reason': '过期',
         'hypothetical': simulation('not_filled', reason='close_below_stop')},
        {'plan_id': 5, 'ticker': 'EEE', 'end_reason': None, 'hypothetical': simulation('not_filled', reason='no_fill')},
        {'plan_id': 6, 'ticker': 'FFF', 'end_reason': '取消', 'hypothetical': simulation(
            'exited', exit_session=date(2026, 11, 5), exit_price=Decimal('91.4'), exit_reason='trailing_stop',
            r_multiple=Decimal('-1.00'))},
        {'plan_id': 7, 'ticker': 'GGG', 'end_reason': '', 'hypothetical': simulation(
            'unfinished', exit_session=date(2026, 11, 6), exit_price=Decimal('103.123456'), r_multiple=Decimal('0.55'))},
        {'plan_id': 8, 'ticker': 'HHH', 'end_reason': '过期', 'hypothetical': None},
    ],
    equity_start=Decimal('100000.000000'), equity_end=Decimal('99280.004999'), realized_pnl=Decimal('-720.005'),
    signals={'total': 4, 'kinds': [
        {'kind': 'pullback_end', 'text': '回调结束', 'count': 3, 'planned': 1},
        {'kind': 'trend_break', 'text': '趋势破坏', 'count': 1, 'planned': 0},
    ]},
)

CASES = {
    'friday_with_everything': (FULL, datetime(2026, 11, 7, 11, 30, tzinfo=BEIJING)),
    'thursday_before_a_holiday': (
        week(date(2026, 11, 23), date(2026, 11, 25), equity_start=Decimal('5000'), equity_end=Decimal('5000')),
        datetime(2026, 11, 26, 11, 30, tzinfo=BEIJING)),
    'across_the_year': (
        week(date(2026, 12, 28), date(2026, 12, 31), ended=1, followed=1),
        datetime(2027, 1, 1, 0, 5, tzinfo=BEIJING)),
    'nothing_at_all': (week(date(2026, 11, 2), date(2026, 11, 6)), datetime(2026, 11, 7, 11, 30, tzinfo=BEIJING)),
}


def cases() -> list[dict]:
    out = []
    for name, (summary, as_of) in CASES.items():
        given = summary | {'tag_counts': [list(pair) for pair in summary['tag_counts'].items()]}
        out.append({'source': SOURCE, 'case': f'render_weekly.{name}', 'input': {'summary': given, 'as_of': as_of},
                    'output': render_weekly(summary, as_of=as_of), 'fictional_account': True})
    return out
