"""Export the brief cases of the Go services: facts/brief.py's render_brief and render_error_brief (research),
split_brief (agent), facts/exposure.py and core/texts.py.

    .venv/bin/python -m scripts.contracts.export_brief_cases

The files go to ``contracts/brief``, not ``contracts/golden``: a brief view has holdings and an account section, and
the golden directory holds no account data at all (test_export_golden checks it). Everything here is made up — the
sample view of tests/test_v3_brief.py and variations of it; no database, no network.

``unrealized_pnl`` of a holding is a float and ``as_of`` is Beijing time, as in the live view. The signal-score
horizons go in as a list, because their order is printed."""
from __future__ import annotations

import sys
from decimal import Decimal as D
from pathlib import Path
from zoneinfo import ZoneInfo

from investment_assistant.core import texts
from investment_assistant.facts.brief import render_brief, render_error_brief, split_brief
from investment_assistant.facts.exposure import exposure, exposure_text
from scripts.contracts import common
from scripts.contracts.export_golden import dumps, normalize

sys.path.insert(0, str(common.ROOT / 'tests'))  # the cases start from the sample view of the brief tests
from test_v3_brief import AS_OF, SESSION, _reference, view  # noqa: E402

TARGET = common.CONTRACTS / 'brief'
BASE = 'investment_assistant'
BEIJING_AS_OF = AS_OF.replace(tzinfo=ZoneInfo('Asia/Shanghai'))


def _case(name, source, given, output):
    return {'source': f'{BASE}.{source}', 'case': name, 'input': given, 'output': output}


def _render(name, **over):
    built = view(as_of=BEIJING_AS_OF, **over)
    built['holdings'] = [
        {**row, 'unrealized_pnl': float(row['unrealized_pnl'])} if row.get('unrealized_pnl') is not None else row
        for row in built['holdings'] or []
    ]
    output = {'draft': render_brief(built, final=False), 'final': render_brief(built, final=True)}
    given = {**built, 'stats': [{**row, 'horizons': [{'days': days, **cell} for days, cell in row['horizons'].items()]}
                                for row in built['stats'] or []]}
    return _case(name, 'facts.brief.render_brief', given, output)


def _plan(**over):
    return {**view()['pending_plans'][0], **over}


def _holding(**over):
    return {**view()['holdings'][0], **over}


def _signal(**over):
    return {**view()['signals'][1], **over}


def _market(**over):
    return {'label': 'risk_on', 'regime_tier': 'favorable', 'breadth': {}, 'spy_ret20': None, 'etf_table': [], **over}


def _etf(name, ret20, rs20, state):
    return {'etf': name, 'ret20': ret20, 'rs20': rs20, 'rs60': None if rs20 is None else rs20 / 3, 'state': state}


def _renders():
    breadth = {'pct_50': 0.625, 'above_50': 5, 'eligible_50': 8, 'pct_200': 0.005, 'above_200': 1,
               'eligible_200': 200, 'new_highs': 3, 'new_lows': 2}
    table = [_etf('A', 0.12345, 0.105, 'strong'), _etf('B', -0.0004, -0.004, 'mixed'), _etf('C', 0.0, 0.0, 'weak'),
             _etf('D', 0.5, 1.005, 'strong'), _etf('E', -0.25, -0.125, 'weak'), _etf('F', None, None, None),
             _etf('G', 0.001, None, 'other'), _etf('H', -1.0, -2.0, 'weak')]
    families = {
        'bars': {'total': 138, 'ok': 120, 'missing': [{'target': f'T{i:02d}', 'reason': 'x'} for i in range(15)],
                 'skipped': None},
        'sec_filings': {'total': 0, 'ok': 0, 'missing': [{'target': '*', 'reason': '登录过期'}], 'skipped': None},
        'fred': {'total': 2, 'ok': 0, 'missing': [], 'skipped': 'FRED_API_KEY 未配置'},
        'universe': {'total': 1, 'ok': 0, 'missing': [], 'skipped': ''},
        'extra': {'total': 1, 'ok': 1, 'missing': [], 'skipped': None},
    }
    references = [
        _reference(), _reference(optimistic=True),
        _reference(status='stale_params', note='信号参数已变，需要重跑回测', stats=None, control=None, level_text=None),
        _reference(status='insufficient', note='样本不足', stats=None, control=None, level_text=None),
        _reference(status='no_run', note='还没有回测结果', run=None, stats=None, control=None, level_text=None),
        _reference(status='insufficient', note='x', kind=None, kind_text=None, stats=None, control=None,
                   level_text=None),
        _reference(stats={'signals': 5, 'filled': 5, 'win_rate': None, 'avg_r': None}),
        _reference(stats=None), _reference(level_text=None),
        _reference(run={'id': 1, 'through': None, 'stale': False}),
        _reference(stats={'signals': 61, 'filled': 45, 'win_rate': '0.4445', 'avg_r': '-0.31'},
                   control={'level_text': '电子', 'edge_r': '-0.26'}, level='kind_industry',
                   level_text='回调结束 × 电子'),
        _reference(stats={'signals': 50, 'filled': 40, 'win_rate': '0.125', 'avg_r': '0.00'},
                   control={'level_text': '全部股票', 'edge_r': '0.00'}),
        _reference(control=None, level='kind', level_text='回调结束'),
        _reference(control={'level_text': '全部股票', 'edge_r': '0.40'}),
        _reference(control={'level_text': '全部股票', 'edge_r': '0.40'}, level='kind', level_text='回调结束'),
        _reference(control={'level_text': None, 'edge_r': '1.00'}),
        _reference(control={'level_text': '进攻 × 电子', 'edge_r': None}),
    ]
    account = {'cash': D(9398), 'equity': D(12698), 'unrealized_pnl': D('299.4'), 'realized_pnl': D('398.6')}
    return [
        _render('brief.render.sample'),
        _render('brief.render.empty', today_actions=[], summary=None, changes=None, first_run=True, market={},
                holdings=[], signals=[], pending_plans=[], watchlist=[], stats=[], account=None,
                coverage={'families': {}, 'missing_bars': []},
                unresolved={'missing_bars': [], 'agenda': [], 'signals': []}, footer={}),
        _render('brief.render.no_changes', today_actions=[], changes=None, summary='',
                footer={'runtime': None, 'provider': None, 'model': None}),
        _render('brief.render.market', market=_market(breadth=breadth, spy_ret20=0.0125, etf_table=table)),
        _render('brief.render.market_same_word', market=_market(label='neutral', regime_tier='neutral',
                                                                  spy_ret20=-0.00001, etf_table=table[:6])),
        _render('brief.render.market_insufficient', market=_market(label='insufficient', regime_tier='insufficient')),
        _render('brief.render.market_unknown', market=_market(label=None, regime_tier=None)),
        _render('brief.render.holdings', holdings=[
            {'ticker': 'BAD', 'error': 'position_invalid'},
            {'ticker': 'FER', 'quantity': D('23.000000'), 'avg_cost': D('60.830000')},
            {'ticker': 'HALF', 'quantity': D('0.500000'), 'avg_cost': D('1.005')},
            {'ticker': 'PNL', 'unrealized_pnl': D('-2736.000000000000'), 'pnl_pct': None},
            {'ticker': 'PCT', 'pnl_pct': -0.3005},
            {'ticker': 'ZERO', 'unrealized_pnl': D('-0.000000001'), 'pnl_pct': -0.0000001},
            _holding(ticker='DONE', stage=3, next_target=None, warning=None, trend_text=None, earnings_note=None,
                     review={'verdict': 'broken', 'reasons': '催化仍在。。 '}),
            _holding(ticker='NEW', stage=0, next_target={'number': 1, 'price': D('140.005'), 'pct': None},
                     review={'verdict': 'unknown', 'reasons': ''}),
            _holding(ticker='ODD', stage=5, stop=None, next_action=None, review={'verdict': 'maybe', 'reasons': None}),
        ]),
        _render('brief.render.signals', signals=[
            _signal(ticker='A', outcome='vetoed', outcome_text='已否决', reason='消息面有反证'),
            _signal(ticker='B', outcome='unprocessed', outcome_text='未处理'),
            _signal(ticker='C', outcome='earnings', outcome_text='财报临近，不出计划', reason='财报临近，不出计划'),
            _signal(ticker='D', stop=None, kind_texts=['回调结束', '整理突破'], close=D('10.005')),
            _signal(ticker='E', outcome='other', outcome_text=None, reason='r'),
        ]),
        _render('brief.render.pending', pending_plans=[
            _plan(short_amount=D('1234.5'), missing_bar=True),
            _plan(ticker='A', shares=None, target2=None, target3=None, signal_kinds=[], day=1),
            _plan(ticker='B', target1=D('0'), target2=None, target3=D('10.125'), short_amount=D('0'),
                  entry_low=D('1.005'), entry_high=D('2.015'), stop=D('0.995')),
            _plan(ticker='C', signal_kinds=['回调结束', '超跌企稳']),
        ]),
        _render('brief.render.references',
                pending_plans=[_plan(ticker=f'R{i:02d}', reference=r) for i, r in enumerate(references)]),
        _render('brief.render.watchlist', watchlist=[
            {'ticker': 'A', 'role': 'holding', 'industry': '', 'status': 'ok', 'trend_text': '下降', 'signals': [],
             'above': {'price': '1.00', 'text': '波段高点', 'pct': None}, 'below': None},
            {'ticker': 'B', 'role': 'watch', 'industry': '半导体', 'status': 'insufficient', 'trend_text': '数据不足',
             'signals': ['回调结束', '整理突破'], 'above': None,
             'below': {'price': '0.50', 'text': '50 日线', 'pct': D('-0.0005')}},
        ]),
        _render('brief.render.stats', stats=[
            {'kind': 'trend_break', 'text': '趋势破坏', 'count': 20, 'sufficient': True,
             'horizons': {'5': {'n': 20, 'wins': 4, 'mean': D('-0.0125000000000000')},
                          '20': {'n': 1, 'wins': 0, 'mean': D('0.00050000000000000000')}}},
        ]),
        _render('brief.render.account_no_cash', account={'cash': None, 'equity': None, 'unrealized_pnl': D(0),
                                                          'realized_pnl': D('-0.001'),
                                                          'exposure': exposure(equity=None, market_value=D(5),
                                                                               cap=D('0.8'), missing_close=True)}),
        _render('brief.render.account_exposure', account={**account, 'exposure': exposure(
            equity=D(100000), market_value=D(55000), cap=D('0.8'))}),
        _render('brief.render.coverage', coverage={'families': families, 'missing_bars': []},
                unresolved={'missing_bars': ['IBM', 'FER'], 'agenda': ['持仓复查 AAPL', '一句话总结'],
                            'signals': ['未处理：NVDA（整理突破），当天没有结论，不出计划']}),
        _render('brief.render.no_collect', coverage={}, unresolved={'missing_bars': [], 'agenda': [], 'signals': []}),
        _render('brief.render.footer_note', footer={'runtime': None, 'provider': '', 'model': 'm', 'usage': {},
                                                    'elapsed_seconds': 0, 'note': '备注。'}),
        _render('brief.render.footer_partial_usage', footer={'runtime': 'r', 'provider': 'p', 'model': 'm',
                                                             'usage': {'output': 7}, 'elapsed_seconds': None}),
    ]


_FOOTER = '数据截至 2026-11-05 08:30（收盘价）。金额单位美元。'
_SPLIT_EDGES = {
    'empty': '',
    'only_blank': '\n\n  \n',
    'only_title': '# 简报 · 2026-11-04',
    'title_without_space': '#简报\n正文',
    'lead_only': '# 简报\n二次确认未完成\n\n 引言一行\n二次确认未完成 \n另一行\n',
    'crlf': '# 简报\r\n\r\n## 今日操作\r\n- AAPL：持有\r\n\r\n' + _FOOTER + '\r\n',
    'footer_only': _FOOTER,
    'footer_without_blank_line': '## 账户\n现金\n' + _FOOTER,
    'footer_not_last': _FOOTER + '\n\n## 账户\n现金',
    'blank_lines_with_spaces': '## 账户\n现金\n \t\n\n' + _FOOTER,
    'unknown_heading': '## 今日操作\n- a\n## 别的\nb\n### 账户\nc',
    'repeated_heading': '## 账户\n一\n## 账户\n二\n## 市场环境\n三',
    'trailing_spaces_on_heading': '## 账户  \u3000\n现金\u3000\n\n## 信号计分\n',
    'heading_with_two_spaces': '##  账户\n现金',
    'wide_space_around': '\u3000引言\u3000\n\n## 一句话\n\u3000总结\u3000',
}


def _splits(renders):
    texts_to_split = dict(_SPLIT_EDGES)
    for case in renders:
        for form, markdown in case['output'].items():
            texts_to_split[f"{case['case'].removeprefix('brief.')}.{form}"] = markdown
    return [_case(f'brief.split.{name}', 'facts.brief.split_brief', value, split_brief(value))
            for name, value in texts_to_split.items()]


def cases():
    out = _renders()
    out += _splits(out)
    for name, holding in (('brief.error.holding', True), ('brief.error.none', False)):
        given = {'session': SESSION, 'as_of': BEIJING_AS_OF, 'error': '基准日线缺失：SPY: missing_signal_bar',
                 'has_holdings': holding}
        out.append(_case(name, 'facts.brief.render_error_brief', given, render_error_brief(**given)))

    inputs = [('100000', '55000', '0.8', False), (None, '5', '0.8', True), ('0', '5', '0.8', False),
              ('-1', '5', '0.8', False), ('12698', '3300.55', '0.755', True), ('1000', '2000', '1', False),
              ('3', '1', '0.100', False), ('100000', '63250', '0.80', False)]
    rows = []
    for equity, value, cap, missing in inputs:
        row = exposure(equity=None if equity is None else D(equity), market_value=D(value), cap=D(cap),
                       missing_close=missing)
        rows.append({'row': row, 'text': exposure_text(row)})
    out.append(_case('brief.exposure', 'facts.exposure.exposure',
                     [{'equity': e, 'market_value': v, 'cap': c, 'missing_close': m} for e, v, c, m in inputs], rows))

    values = ['-2736.000000000000', '12.345', '12.355', '120.000000', '0.500000', '75.870000', '100', '1000000.000',
              '-0.004', '0', '0.00', '1E+3', '98.000000', '-12.5000']
    out.append(_case('brief.texts', 'core.texts', values, [
        {'price': texts.price_text(D(v)), 'money': str(texts.money_value(D(v))),
         'quantity': str(texts.quantity_value(D(v)))} for v in values]))
    return out


def export(target: Path = TARGET) -> int:
    with common.deny_external_network():
        built = cases()
    target.mkdir(parents=True, exist_ok=True)
    written = set()
    for case in built:
        name = f"{case['case']}.json"
        (target / name).write_text(dumps(normalize(case)), encoding='utf-8')
        written.add(name)
    for stale in target.glob('*.json'):  # a renamed or removed case leaves no file behind
        if stale.name not in written:
            stale.unlink()
    return len(written)


def main() -> int:
    print(f'exported {export()} brief cases')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
