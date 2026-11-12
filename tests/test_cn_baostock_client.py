"""data.cn.baostock_client: one lock, anonymous login once, error codes as FetchError (no network)."""
import threading
import time

import pytest

from investment_assistant.core import market
from investment_assistant.data.cn import baostock_client as client
from investment_assistant.data.fetch_policy import FetchError


class Result:
    def __init__(self, error_code="0", error_msg="success", fields=(), rows=()):
        self.error_code, self.error_msg, self.fields = error_code, error_msg, list(fields)
        self._rows, self._i = list(rows), -1

    def next(self):
        self._i += 1
        return self._i < len(self._rows)

    def get_row_data(self):
        return self._rows[self._i]


class FakeBs:
    def __init__(self):
        self.logins, self.logouts, self.active, self.peak, self.markets = 0, 0, 0, 0, []
        self.lock = threading.Lock()
        self.reply = Result(fields=["calendar_date", "is_trading_day"], rows=[["2026-01-02", "1"], ["2026-01-03", "0"]])
        self.raises = None

    def login(self):
        self.logins += 1
        return Result()

    def logout(self):
        self.logouts += 1
        return Result()

    def query_trade_dates(self, **kwargs):
        with self.lock:
            self.active += 1
            self.peak = max(self.peak, self.active)
        try:
            self.markets.append(market.current().code)
            time.sleep(0.05)
            if self.raises is not None:
                raise self.raises
            self.kwargs = kwargs
            return self.reply
        finally:
            with self.lock:
                self.active -= 1


@pytest.fixture()
def bs(monkeypatch):
    fake = FakeBs()
    monkeypatch.setattr(client, "_bs", fake)
    monkeypatch.setattr(client, "_logged_in", False)
    return fake


def test_rows_are_dicts_zipped_with_fields_and_login_happens_once(bs):
    rows = client.query("query_trade_dates", start_date="2026-01-01", end_date="2026-01-31")
    assert rows == [{"calendar_date": "2026-01-02", "is_trading_day": "1"}, {"calendar_date": "2026-01-03", "is_trading_day": "0"}]
    assert bs.kwargs == {"start_date": "2026-01-01", "end_date": "2026-01-31"}
    client.query("query_trade_dates")
    assert bs.logins == 1


def test_calls_are_serialized_by_one_lock(bs):
    errors = []

    def call():
        try:
            client.query("query_trade_dates")
        except Exception as exc:        # noqa: BLE001
            errors.append(exc)

    threads = [threading.Thread(target=call) for _ in range(2)]
    [t.start() for t in threads]
    [t.join() for t in threads]
    assert errors == [] and bs.peak == 1 and len(bs.markets) == 2


def test_error_code_is_a_fetch_error_and_empty_result_is_an_empty_list(bs):
    bs.reply = Result(error_code="10001001", error_msg="用户未登录")
    with pytest.raises(FetchError) as exc:
        client.query("query_trade_dates")
    assert exc.value.kind == "other" and "10001001" in str(exc.value) and "用户未登录" in str(exc.value)
    bs.reply = Result(fields=["calendar_date"], rows=[])
    assert client.query("query_trade_dates") == []


def test_login_failure_is_a_fetch_error(bs, monkeypatch):
    monkeypatch.setattr(bs, "login", lambda: Result(error_code="10002007", error_msg="网络接收错误"))
    with pytest.raises(FetchError) as exc:
        client.query("query_trade_dates")
    assert exc.value.kind == "other" and "10002007" in str(exc.value)
    assert client._logged_in is False


def test_connection_exceptions_are_network_errors_and_force_a_new_login(bs):
    bs.raises = ConnectionResetError("reset")
    with pytest.raises(FetchError) as exc:
        client.query("query_trade_dates")
    assert exc.value.kind == "network"
    bs.raises = None
    client.query("query_trade_dates")
    assert bs.logins == 2


def test_the_deadline_gives_a_timeout_error(bs, monkeypatch):
    monkeypatch.setattr(client, "DEADLINE_S", 0.01)
    with pytest.raises(FetchError) as exc:
        client.query("query_trade_dates")
    assert exc.value.kind == "timeout" and client._logged_in is False


def test_the_callers_market_is_visible_inside_the_deadline_thread(bs, restore_market):
    market.require_explicit()
    with market.use("cn"):
        client.query("query_trade_dates")
    assert bs.markets == ["cn"]


def test_logout_at_exit_is_quiet(bs):
    client.query("query_trade_dates")
    client._logout()
    assert bs.logouts == 1 and client._logged_in is False
    client._logout()
    assert bs.logouts == 1
