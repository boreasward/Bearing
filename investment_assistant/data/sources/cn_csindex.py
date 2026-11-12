"""CSI 300 constituents: the index company's ``000300cons.xls`` (backup rows from baostock take the same shape).

Pure parsing plus one download. The main-board filter is ``market.normalize_ticker`` under the A-share profile; what it
rejects is counted by board in ``dropped`` so a file that suddenly carries mostly other boards is visible.
"""
from __future__ import annotations

import io
import re
from collections.abc import Callable

import investment_assistant.core.market as market
from investment_assistant.data.cn import net
from investment_assistant.data.fetch_policy import FetchError

# Download link of the constituent workbook (assumption: verify the URL and the column names in go-live step R3).
URL = ('https://csi-web-dev.oss-cn-shanghai-finance-1-pub.aliyuncs.com/static/html/csindex/public/uploads/file/'
       'autofile/cons/000300cons.xls')
FILE_NAME = '000300cons.xls'
CODE_KEY, NAME_KEY = '成分券代码', '成分券名称'
_CHINESE_HEAD = re.compile(r'^[一-鿿]+')        # the real header is bilingual: '成分券代码Constituent Code'


def _board_of_rejected(digits: str) -> str:
    if digits[:3] in ('300', '301'):
        return 'gem'
    if digits[:3] in ('688', '689'):
        return 'star'
    if digits[:1] in ('4', '8') or digits[:3] == '920':
        return 'bse'
    return 'other'


def _digits(raw) -> str:
    text = str(raw).strip() if raw is not None else ''
    return text.zfill(6) if text.isdigit() and len(text) < 6 else text


def parse_constituents(rows: list[dict]) -> tuple[list[tuple[str, str]], dict]:
    """``([(ticker, short name)], {"dropped": {gem, star, bse, other, duplicate}})`` from the file's rows.

    Only main-board codes are kept, in file order; a repeated code is counted as ``duplicate`` and the first kept."""
    dropped = {'gem': 0, 'star': 0, 'bse': 0, 'other': 0, 'duplicate': 0}
    members: list[tuple[str, str]] = []
    seen: set[str] = set()
    with market.use('cn'):
        for row in rows:
            code = _digits(row.get(CODE_KEY))
            try:
                ticker = market.normalize_ticker(code)
            except ValueError:
                dropped[_board_of_rejected(code) if code.isdigit() and len(code) == 6 else 'other'] += 1
                continue
            if ticker in seen:
                dropped['duplicate'] += 1
                continue
            seen.add(ticker)
            members.append((ticker, str(row.get(NAME_KEY) or '').strip()))
    return members, {'dropped': dropped}


def baostock_rows(rows: list[dict]) -> list[dict]:
    """baostock ``query_hs300_stocks`` rows (``code`` ``sh.600000``, ``code_name``) in the file's row shape."""
    return [{CODE_KEY: str(row.get('code', '')).split('.')[-1], NAME_KEY: str(row.get('code_name', '')).strip()}
            for row in rows]


def fetch_constituents(fetch: Callable = net.get_bytes) -> list[dict]:
    """Download and read the constituent workbook as row dicts keyed by the Chinese part of each header."""
    import pandas

    content = fetch(URL, target=FILE_NAME).value
    try:
        frame = pandas.read_excel(io.BytesIO(content), engine='xlrd', dtype=str)
    except Exception as exc:        # noqa: BLE001 - xlrd / pandas raise a zoo of types for a file that is not a sheet
        raise FetchError(f'{FILE_NAME} cannot be read: {type(exc).__name__}', kind='parse') from None
    frame.columns = [(_CHINESE_HEAD.match(str(c).strip()) or [str(c).strip()])[0] for c in frame.columns]
    if CODE_KEY not in frame.columns or NAME_KEY not in frame.columns:
        raise FetchError(f'{FILE_NAME} has no {CODE_KEY} / {NAME_KEY} columns: {list(frame.columns)}', kind='parse')
    return frame.fillna('').to_dict('records')
