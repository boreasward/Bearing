"""拆股之后，采集窗口（420 个自然日）之外的已存日线也要换成新口径。

每日采集每次只重取最近 ``HISTORY_DAYS`` 个自然日。库里的历史长过这个窗口之后，拆股只会把窗口内
的日期追加成新修订行，更早的日期停在旧口径；体检一次读 ``CHECKUP_BARS`` 根，读到的就是新旧口径
混在一起的日线。修法：取回的窗口与库里已存的日线不在同一口径时，采集补取库里更早的全部日期，
与窗口内的行在同一个事务里入库；补不齐就整只不入库，下次运行再来。

两种真实形状都覆盖：

- 拆股行与历史回调同一天出现（2026-11-12 实测 NFLX、NVDA）；
- 历史先回调、拆股行晚一天才出现（2026-11-20 真实库里的 SNDK：8 拆 1 生效前一晚，窗口内 291 根
  已是新口径，没有一行 ``split_factor <> 1``）。

``Yahoo`` 按这两种形状造 ``history(auto_adjust=False, actions=True)`` 的返回；测试走真实的
``registry.run_adapter`` → ``bars._fetch`` → ``repo.store_bars``，只有网络被替换。
"""

from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D
from zoneinfo import ZoneInfo

import pandas as pd
import pytest
import requests

from _adapter_calls import adapter_run, item
from investment_assistant.core.constants import HISTORY_DAYS
from investment_assistant.data import repo
from investment_assistant.data.adapters import bars
from investment_assistant.data.adapters.bars import normalize_history
from investment_assistant.data.calendar import add_trading_days
from investment_assistant.facts.checkups import CHECKUP_BARS

NY = ZoneInfo("America/New_York")

D2 = date(2026, 11, 3)  # 拆股生效日
D1 = add_trading_days(D2, -1)  # 拆股前最后一个交易日
D0 = add_trading_days(D2, -2)
D3 = add_trading_days(D2, 1)
DAYS = [add_trading_days(D2, -offset) for offset in range(329, -2, -1)]  # 331 个交易日，到 D3 为止
FIRST = DAYS[0]
FACTOR = 2.0


def run_time(day: date) -> datetime:
    """当天收盘后的那次运行（次日 03:30 UTC，纽约仍是当天夜里）。"""
    return datetime(day.year, day.month, day.day, 3, 30, tzinfo=UTC) + timedelta(days=1)


def window_start(day: date) -> date:
    return day - timedelta(days=HISTORY_DAYS)


class Yahoo:
    """一只 2 拆 1 的股票：拆股前每天收 100，拆股日起每天收 50（实际成交口径）。

    ``today`` 是「现在」。``today`` 到了 ``adjusted_from``，拆股日之前的价格 ÷ 2、成交量 × 2；
    ``today`` 到了拆股日，拆股日那行才带 ``Stock Splits = 2``。"""

    def __init__(self, *, adjusted_from: date = D2):
        self.adjusted_from = adjusted_from
        self.today = D0
        self.calls: list[tuple[date, date]] = []
        self.fail_before: date | None = None  # 起点早于这一天的请求断网
        self.dropped: set[date] = set()  # Yahoo 这次没给的日期

    def frame(self, start: date, end: date) -> pd.DataFrame:
        adjusted = self.today >= self.adjusted_from
        index, records = [], []
        for day in DAYS:
            if not (start <= day <= min(end, self.today)) or day in self.dropped:
                continue
            price = 100.0 if day < D2 else 50.0
            scale = FACTOR if adjusted and day < D2 else 1.0
            index.append(pd.Timestamp(day, tz=NY))
            records.append(
                {
                    "Open": price / scale,
                    "High": price * 1.01 / scale,
                    "Low": price * 0.99 / scale,
                    "Close": price / scale,
                    "Adj Close": price / scale,
                    "Volume": int(1000 * scale),
                    "Stock Splits": FACTOR if day == D2 else 0.0,
                }
            )
        return pd.DataFrame(records, index=index)

    def __call__(self, ticker: str, start: date, end_exclusive: date) -> pd.DataFrame:
        end = end_exclusive - timedelta(days=1)
        self.calls.append((start, end))
        if self.fail_before is not None and start < self.fail_before:
            raise requests.ConnectionError("offline")
        return self.frame(start, end)


def seed(conn, yahoo: Yahoo, *, through: date) -> None:
    """此前各次运行攒下的日线：到 ``through`` 为止整段都在库里（都是当时的口径）。"""
    yahoo.today = through
    rows, skipped = normalize_history(yahoo.frame(FIRST, through))
    assert not skipped
    repo.store_bars(conn, "AAA", rows, now=run_time(through))
    conn.commit()


def collect(yahoo: Yahoo, day: date):
    """``day`` 收盘后的那次采集，走真实的适配器。"""
    yahoo.today = day
    yahoo.calls.clear()
    run = adapter_run("bars", ["AAA"], session=day, now=run_time(day), bar_fetcher=yahoo, sleep=lambda _: None)
    return item(run, "AAA")


def checkup_read(conn, day: date) -> list[dict]:
    """体检读日线的读法：``day`` 那次运行的截止时间、``CHECKUP_BARS`` 根。"""
    return repo.read_bars(conn, "AAA", day, cutoff_at=run_time(day), limit=CHECKUP_BARS)


def row_count(conn) -> int:
    return conn.execute("SELECT count(*) FROM price_bars WHERE ticker = 'AAA'").fetchone()[0]


def test_fixture_history_is_longer_than_the_collection_window():
    """前提：库里的历史长过采集窗口，体检的一次读取也伸到窗口之外。"""
    assert FIRST < window_start(D2)
    outside = [day for day in DAYS if day < window_start(D2)]
    inside = [day for day in DAYS if window_start(D2) <= day <= D2]
    assert outside and len(inside) < CHECKUP_BARS < len(outside) + len(inside)


def test_split_rewrites_the_bars_older_than_the_window_too(v3_tx):
    """重现：拆股日那次运行之后读 320 根，窗口之外的那段也在新口径（修复前那段停在收盘 100）。"""
    yahoo = Yahoo()
    seed(v3_tx, yahoo, through=D0)

    ordinary = collect(yahoo, D1)
    assert ordinary["ok"] and ordinary["rows"] == 1  # 平日只新增当天一根
    assert yahoo.calls == [(window_start(D1), D1)]  # 平日只有窗口这一次请求

    booked = collect(yahoo, D2)

    assert booked["ok"]
    assert yahoo.calls == [(window_start(D2), D2), (FIRST, window_start(D2) - timedelta(days=1))]
    read = checkup_read(v3_tx, D2)
    assert len(read) == CHECKUP_BARS and read[0]["price_date"] < window_start(D2)
    assert {bar["close"] for bar in read} == {50.0}  # 整段同一口径
    assert {bar["volume"] for bar in read[:-1]} == {2000} and read[-1]["volume"] == 1000
    assert repo.split_events(v3_tx, "AAA", cutoff_at=run_time(D2)) == [(D2, D(2))]
    # 已有的行不改写：按拆股前那晚的截止时间读，仍是当时的口径
    assert {bar["close"] for bar in checkup_read(v3_tx, D1)} == {100.0}
    assert repo.bar_revision_counts(v3_tx, "AAA", since=FIRST, cutoff_at=run_time(D2)) == {
        **{day: 2 for day in DAYS if day < D2},
        D2: 1,
    }

    after = collect(yahoo, D3)  # 拆股已经折进库里：次日回到一次请求
    assert after["ok"] and after["rows"] == 1 and yahoo.calls == [(window_start(D3), D3)]


def test_history_adjusted_before_the_split_row_appears(v3_tx):
    """SNDK 的形状：拆股生效前一晚 Yahoo 已把历史回调，拆股行第二天才出现。回调那晚就要补取更早的
    日期（窗口里最老的一根已存日线变了），不等拆股行。"""
    yahoo = Yahoo(adjusted_from=D1)
    seed(v3_tx, yahoo, through=D0)

    booked = collect(yahoo, D1)

    assert booked["ok"]
    assert yahoo.calls == [(window_start(D1), D1), (FIRST, window_start(D1) - timedelta(days=1))]
    assert {bar["close"] for bar in checkup_read(v3_tx, D1)} == {50.0}
    assert repo.split_events(v3_tx, "AAA", cutoff_at=run_time(D1)) == []  # 拆股行还没来

    rows_before = row_count(v3_tx)
    booked = collect(yahoo, D2)  # 拆股行出现：再核对一遍更早的日期，没有变化就不追加

    assert booked["ok"] and booked["rows"] == 1
    assert row_count(v3_tx) == rows_before + 1
    assert {bar["close"] for bar in checkup_read(v3_tx, D2)} == {50.0}
    assert repo.split_events(v3_tx, "AAA", cutoff_at=run_time(D2)) == [(D2, D(2))]


def test_split_row_heals_a_tail_left_stale_by_an_earlier_window_only_run(v3_tx):
    """修复上线之前留下的状态（2026-11-20 的 SNDK）：窗口内已是新口径、窗口外还是旧口径、库里没有
    拆股行。拆股行出现的那次运行把更早的日期补齐。"""
    yahoo = Yahoo(adjusted_from=D1)
    seed(v3_tx, yahoo, through=D0)
    yahoo.today = D1
    window, _ = normalize_history(yahoo.frame(window_start(D1), D1))
    repo.store_bars(v3_tx, "AAA", window, now=run_time(D1))  # 旧采集：只存窗口
    v3_tx.commit()
    assert {bar["close"] for bar in checkup_read(v3_tx, D1)} == {100.0, 50.0}  # 新旧口径混在一起

    booked = collect(yahoo, D2)

    assert booked["ok"]
    assert {bar["close"] for bar in checkup_read(v3_tx, D2)} == {50.0}


def test_failed_refetch_of_older_bars_stores_nothing_and_the_next_run_retries(v3_tx):
    """更早的日期没取回来：这只股票这次整体失败、什么都不入库（窗口内的行也不入），下次运行再触发。"""
    yahoo = Yahoo()
    seed(v3_tx, yahoo, through=D1)
    rows_before = row_count(v3_tx)
    yahoo.fail_before = window_start(D2)

    booked = collect(yahoo, D2)

    assert booked["ok"] is False and booked["error_kind"] == "network"
    assert row_count(v3_tx) == rows_before
    assert repo.latest_bar_dates(v3_tx, ["AAA"], cutoff_at=run_time(D2)) == {"AAA": D1}

    yahoo.fail_before = None
    booked = collect(yahoo, D3)  # 次日：拆股行仍是库里不知道的，再补取一次

    assert booked["ok"]
    assert yahoo.calls == [(window_start(D3), D3), (FIRST, window_start(D3) - timedelta(days=1))]
    assert {bar["close"] for bar in checkup_read(v3_tx, D3)} == {50.0}


def test_refetch_missing_a_stored_date_fails_the_target(v3_tx):
    """补取回来的日期不全（库里有、这次没给）：缺的那天会停在旧口径，所以整只不入库，原因里写出日期。"""
    yahoo = Yahoo()
    seed(v3_tx, yahoo, through=D1)
    rows_before = row_count(v3_tx)
    hole = DAYS[5]
    assert hole < window_start(D2)
    yahoo.dropped = {hole}

    booked = collect(yahoo, D2)

    assert booked["ok"] is False and booked["error_kind"] == "empty"
    assert hole.isoformat() in booked["reason"]
    assert row_count(v3_tx) == rows_before


def test_no_older_bars_means_no_second_request(v3_tx):
    """库里没有窗口之外的日线（新加入的股票、历史还短）：拆股日也只有窗口这一次请求。"""
    yahoo = Yahoo()

    booked = collect(yahoo, D2)

    assert booked["ok"] and yahoo.calls == [(window_start(D2), D2)]


# ---------------------------------------------------------------- 判断本身（不需要库）


def _row(day: date, close: str = "50", *, split: str = "1") -> dict:
    return {
        "price_date": day,
        "open": D(close),
        "high": D(close),
        "low": D(close),
        "close": D(close),
        "adj_close": D(close),
        "volume": 1000,
        "split_factor": D(split),
    }


@pytest.mark.parametrize(
    ("fetched", "known", "anchor", "moved"),
    [
        ([_row(D1), _row(D2)], set(), _row(D1), False),  # 平日
        ([_row(D1), _row(D2, split="2")], {(D2, D(2))}, _row(D1), False),  # 已知的拆股
        ([_row(D1), _row(D2, split="2")], set(), _row(D1), True),  # 新的拆股行
        ([_row(D1), _row(D2, split="2")], {(D2, D(4))}, _row(D1), True),  # 比例被改过
        ([_row(D1), _row(D2)], set(), _row(D1, "100"), True),  # 最老的已存日线变了
        ([_row(D1), _row(D2)], set(), {**_row(D1), "adj_close": D("49")}, False),  # 只有分红改了复权价
        ([_row(D1), _row(D2)], set(), None, True),  # 没有可比的已存日线
    ],
)
def test_basis_change_reasons(fetched, known, anchor, moved):
    assert (bars.basis_change(fetched, known_splits=known, anchor=anchor) is not None) is moved
