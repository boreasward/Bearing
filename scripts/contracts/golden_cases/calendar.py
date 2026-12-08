"""domain/calendar: data/calendar.py and bars.latest_closed_session."""
from __future__ import annotations

from datetime import date, datetime, timedelta
from zoneinfo import ZoneInfo

from investment_assistant.data import calendar as cal
from investment_assistant.data.adapters.bars import latest_closed_session

NY = ZoneInfo('America/New_York')


def _case(source, name, given, output):
    return {'source': f'investment_assistant.{source}', 'case': f'calendar.{name}', 'input': given, 'output': output}


def _closed_weekdays(start: date, end: date) -> list[date]:
    days = (start + timedelta(days=i) for i in range((end - start).days + 1))
    return [d for d in days if d.isoweekday() < 6 and not cal.is_trading_day(d)]


def cases():
    out = []
    for name, start, end in (('closed_weekdays.1995_2012', date(1995, 1, 1), date(2012, 12, 31)),
                             ('closed_weekdays.2013_2040', date(2013, 1, 1), date(2040, 12, 31))):
        out.append(_case('data.calendar.is_trading_day', name, {'start': start, 'end': end},
                         _closed_weekdays(start, end)))
    steps = [{'day': date(2024, 3, 2), 'n': n} for n in (-5, -1, 0, 1, 5)]
    steps += [{'day': date(2026, 11, 25), 'n': n} for n in (-20, 1, 5, 20, 252)]
    out.append(_case('data.calendar.add_trading_days', 'add_trading_days', steps,
                     [cal.add_trading_days(s['day'], s['n']) for s in steps]))
    spans = [{'start': date(2026, 12, 21), 'end': date(2027, 1, 8)}, {'start': date(2026, 3, 6), 'end': date(2026, 3, 1)}]
    out.append(_case('data.calendar.trading_days_between', 'trading_days_between', spans,
                     [cal.trading_days_between(s['start'], s['end']) for s in spans]))
    moments = [datetime(2026, 12, 4, h, 30, tzinfo=NY) for h in (0, 9, 16, 17, 23)]
    moments += [datetime(2026, 12, 5, 12, tzinfo=NY), datetime(2026, 3, 9, 21, tzinfo=ZoneInfo('UTC')),
                datetime(2026, 11, 3, 22, tzinfo=ZoneInfo('UTC')), datetime(2026, 11, 27, 13, 30, tzinfo=NY)]
    out.append(_case('data.adapters.bars.latest_closed_session', 'latest_closed_session', moments,
                     [latest_closed_session(m) for m in moments]))
    out.append(_case('data.calendar.last_completed_trading_day', 'last_completed_trading_day', moments,
                     [cal.last_completed_trading_day(m) for m in moments]))
    return out
