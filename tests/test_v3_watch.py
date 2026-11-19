"""Ordered, deduplicated market watch rows over the disposable DB (v3.5: holdings and pending plans only)."""

from datetime import timedelta
from decimal import Decimal as D

from test_api_today import NOW, SESSION, _bars, seed

from investment_assistant.data import repo as data_repo
from investment_assistant.facts import plan_repo


def test_watch_rows_prioritizes_plans_and_requires_two_bars(v3_tx):
    seed(v3_tx)
    holding = plan_repo.active_plan(v3_tx, "AAPL")
    assert holding is not None
    template = dict(holding)
    pending = {}
    for ticker in ("MSFT", "NVDA"):
        pending[ticker] = plan_repo.insert_plan(v3_tx, {**template, "ticker": ticker, "status": "pending"})
    for ticker in ("MSFT", "NVDA"):
        bars = _bars(2)
        bars[-1].update(close=96.2, adj_close=96.2)
        data_repo.store_bars(v3_tx, ticker, bars, now=NOW)
    from investment_assistant.facts.watch import watch_rows

    rows = watch_rows(v3_tx, session=SESSION, cutoff_at=NOW)
    assert [r["ticker"] for r in rows] == ["AAPL", "NVDA", "MSFT"]
    assert rows[0] == {
        "ticker": "AAPL",
        "source": "holding",
        "plan_id": holding["id"],
        "last_close": "100.0",
        "prev_close": "100.0",
        "change_pct": "0.00",
    }
    assert rows[1]["source"] == "pending" and rows[1]["plan_id"] == pending["NVDA"]["id"]
    assert D(rows[1]["last_close"]) == D("96.2") and rows[1]["change_pct"] == "-3.80"
    # 只有一根日线的股票没有涨跌幅：这里 MSFT 有两根，换成只有一根的情形
    data_repo.store_bars(v3_tx, "TSLA", _bars(1), now=NOW)
    plan_repo.insert_plan(v3_tx, {**template, "ticker": "TSLA", "status": "pending"})
    v3_tx.commit()
    one_bar = {r["ticker"]: r for r in watch_rows(v3_tx, session=SESSION, cutoff_at=NOW)}["TSLA"]
    assert one_bar["last_close"] is None and one_bar["change_pct"] is None
    # Facts after the cutoff must not leak into the watch table.
    assert all(
        r["last_close"] is None for r in watch_rows(v3_tx, session=SESSION, cutoff_at=NOW - timedelta(seconds=1))
    )
