"""Short names from the Tencent quote text (``v_sh600089="1~特变电工~600089~…";``, GBK)."""
from __future__ import annotations

import re
from collections.abc import Callable, Iterable

from investment_assistant.data.cn import net

URL = 'https://qt.gtimg.cn/q='
BATCH = 60
_LINE = re.compile(r'v_(sh|sz)(\d{6})="([^"]*)"')


def _symbol(ticker: str) -> str:
    code, _, board = ticker.partition('.')
    return f'{board.lower()}{code}'


def parse_quotes(text: str) -> dict[str, str]:
    """``{"600089.SH": "特变电工"}`` for every quote line that carries a name; unknown symbols answer without one."""
    found: dict[str, str] = {}
    for board, code, body in _LINE.findall(text):
        fields = body.split('~')
        name = fields[1].strip() if len(fields) > 1 else ''
        if name:
            found[f'{code}.{board.upper()}'] = name
    return found


def fetch_names(tickers: Iterable[str], fetch: Callable = net.get_bytes) -> dict[str, str]:
    """Short names for ``tickers`` (``600089.SH`` form), at most 60 codes per request."""
    wanted = list(dict.fromkeys(tickers))
    found: dict[str, str] = {}
    for start in range(0, len(wanted), BATCH):
        batch = wanted[start:start + BATCH]
        url = URL + ','.join(_symbol(t) for t in batch)
        content = fetch(url, target='quote:' + ','.join(batch[:3]), min_interval=0.2).value
        found.update({t: n for t, n in parse_quotes(net.decode(content, 'gbk')).items() if t in batch})
    return found
