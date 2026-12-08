"""Golden cases of the ticker normalisation: ``value.strip().upper()``, which ``toolsurface.validation.normalize_ticker``,
``data.identity.stock_id`` and the watchlist route apply before they look at the shape."""

from __future__ import annotations

SOURCE = 'investment_assistant.toolsurface.validation.normalize_ticker (str.strip().upper())'

VALUES = {
    'plain': ' nvda ',
    'dotted': 'brk-b',
    'file_separator': ' aapl\x1c',
    'unit_separators': '\x1d\x1e\x1fmsft\x1f',
    'next_line': ' msft\x85',
    'no_break_and_ideographic_spaces': '\xa0\u3000amd\u2009',
    'zero_width_space_stays': '\u200bamd',
    'sharp_s': 'stra\u00dfe',
    'ligature': '\ufb01x',
    'apostrophe_n': '\u0149a',
    'greek_expansion': '\u0390',
    'dotless_i': '\u0131bm',
    'inner_space_stays': ' a\x1cb ',
    'empty': '',
    'only_space': ' \t\r\n\x0b\x0c\x1c\x1d\x1e\x1f\x85 ',
}


def cases() -> list[dict]:
    return [{'source': SOURCE, 'case': f'normalize_ticker.{name}', 'input': value, 'output': value.strip().upper()}
            for name, value in VALUES.items()]
