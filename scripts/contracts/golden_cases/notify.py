"""Golden cases of the Discord notification: how a long text is cut into messages, and the embed of a notification."""

from __future__ import annotations

from investment_assistant.notify.discord import chunk, render_discord
from investment_assistant.notify.message import Notification, NotifyField

CHUNK = 'investment_assistant.notify.discord.chunk'
RENDER = 'investment_assistant.notify.discord.render_discord'

FAMILY = '\U0001f468‍\U0001f469‍\U0001f467'  # a ZWJ sequence: five code points

TEXTS = {
    'empty': '',
    'only_newlines': '\n\n\n',
    'one_line': 'NVDA：收盘价在止损之下',
    'exactly_the_limit': 'a' * 1900,
    'one_over_the_limit': 'a' * 1901,
    'two_lines_that_just_fit': 'a' * 949 + '\n' + 'b' * 950,
    'two_lines_one_over': 'a' * 950 + '\n' + 'b' * 950,
    'chinese_over_the_limit': '止损' * 1000,
    'emoji_at_the_cut': 'a' * 1899 + '\U0001f4c8\U0001f4c9',
    'zwj_sequence_at_the_cut': 'a' * 1898 + FAMILY,
    'blank_lines_between': 'first\n\n\n\nsecond\n',
    'blank_line_alone_before_a_long_one': '\n' + 'x' * 1900,
    'long_line_among_short': 'head\n' + 'y' * 4000 + '\ntail',
    'many_lines': '\n'.join(f'{i}：' + '行' * 90 for i in range(60)),
    'carriage_returns_stay': 'a\r\nb',
}
SMALL = {'small_limit': ('ab\ncdefgh\n\nij', 3), 'limit_of_one': ('ab\nc', 1)}

NOTIFICATIONS = {
    'bare': Notification(title='简报', color=0),
    'full': Notification(
        title='财报 NVDA', color=0x2ECC71, footer='规则未经验证',
        fields=[NotifyField('营收', '+12%', True), NotifyField('利润', '—')],
    ),
}


def cases() -> list[dict]:
    out = [{'source': CHUNK, 'case': f'chunk.{name}', 'input': {'text': text, 'limit': 1900}, 'output': chunk(text)}
           for name, text in TEXTS.items()]
    out += [{'source': CHUNK, 'case': f'chunk.{name}', 'input': {'text': text, 'limit': limit},
             'output': chunk(text, limit=limit)} for name, (text, limit) in SMALL.items()]
    out += [{'source': RENDER, 'case': f'render_discord.{name}',
             'input': {'title': n.title, 'color': n.color, 'footer': n.footer,
                       'fields': [{'name': f.name, 'value': f.value, 'inline': f.inline} for f in n.fields]},
             'output': render_discord(n)} for name, n in NOTIFICATIONS.items()]
    return out
