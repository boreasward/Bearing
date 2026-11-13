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
        self.delays, self.calls = [], 0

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
            self.calls += 1
            time.sleep(self.delays.pop(0) if self.delays else 0.05)
            if self.raises is not None:
                raise self.raises
            self.kwargs = kwargs
            self.reply._i = -1              # a fresh cursor for every call
            return self.reply
        finally:
            with self.lock:
                self.active -= 1


@pytest.fixture()
def bs(monkeypatch):
    fake = FakeBs()
    monkeypatch.setattr(client, "_bs", fake)
    monkeypatch.setattr(client, "_logged_in", False)
    client.reset_breaker()
    yield fake
    client.reset_breaker()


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
    assert exc.value.kind == "network" and "10002007" in str(exc.value)     # 10002xxx: baostock's network failures
    assert client._logged_in is False


def test_a_10002_error_code_from_a_query_is_a_network_error_and_others_stay_other(bs):
    bs.reply = Result(error_code="10002001", error_msg="网络接收错误")
    with pytest.raises(FetchError) as exc:
        client.query("query_trade_dates")
    assert exc.value.kind == "network"
    bs.reply = Result(error_code="10004011", error_msg="参数错误")
    with pytest.raises(FetchError) as other:
        client.query("query_trade_dates")
    assert other.value.kind == "other"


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


def test_a_timed_out_call_keeps_the_lock_until_its_thread_ends(bs, monkeypatch):
    bs.delays = [0.3]                               # the first call hangs inside baostock for 0.3 s
    monkeypatch.setattr(client, "DEADLINE_S", 0.1)
    with pytest.raises(FetchError) as exc:
        client.query("query_trade_dates")
    assert exc.value.kind == "timeout" and bs.active == 1       # the abandoned thread is still in the connection
    monkeypatch.setattr(client, "DEADLINE_S", 2.0)
    assert client.query("query_trade_dates")                    # queues behind it, then runs alone
    assert bs.peak == 1 and bs.calls == 2 and bs.logins == 2    # the timeout dropped the login


def test_a_queued_call_whose_caller_gave_up_does_not_run_later(bs, monkeypatch):
    bs.delays = [0.3]
    monkeypatch.setattr(client, "DEADLINE_S", 0.1)
    for _ in range(2):                              # both time out: the second never got the lock
        with pytest.raises(FetchError):
            client.query("query_trade_dates")
    time.sleep(0.4)
    assert bs.calls == 1 and bs.peak == 1


def test_waiting_for_a_turn_is_not_counted_against_the_deadline(bs, monkeypatch):
    bs.delays = [0.15] * 6                          # six callers, 0.15 s each: the last one waits 0.75 s for its turn
    monkeypatch.setattr(client, "DEADLINE_S", 0.4)  # longer than one call, shorter than the whole queue
    results, errors = [], []

    def call():
        try:
            results.append(client.query("query_trade_dates"))
        except FetchError as exc:
            errors.append(exc)

    threads = [threading.Thread(target=call) for _ in range(6)]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()
    assert errors == [] and len(results) == 6 and bs.peak == 1


# ---------------------------------------------------------------- circuit breaker

class Clock:
    def __init__(self):
        self.now = 1000.0

    def __call__(self):
        return self.now


@pytest.fixture()
def clock(monkeypatch):
    fake = Clock()
    monkeypatch.setattr(client, "_clock", fake)
    return fake


def test_three_network_failures_open_the_breaker_for_120_seconds(bs, clock):
    bs.raises = ConnectionResetError("reset")
    for _ in range(3):
        with pytest.raises(FetchError):
            client.query("query_trade_dates")
    assert bs.calls == 3
    with pytest.raises(FetchError) as exc:
        client.query("query_trade_dates")
    assert exc.value.kind == "network" and "熔断" in str(exc.value) and bs.calls == 3        # baostock not touched
    assert exc.value.attempts                                   # final: the enclosing fetch does not retry it
    clock.now += 119
    with pytest.raises(FetchError):
        client.query("query_trade_dates")
    assert bs.calls == 3
    clock.now += 2                                              # 121 s after the third failure: one probe goes out
    bs.raises = None
    assert client.query("query_trade_dates")
    assert bs.calls == 4
    client.query("query_trade_dates")                           # and the breaker is closed again
    assert bs.calls == 5


def test_a_failing_probe_after_the_window_reopens_the_breaker(bs, clock):
    bs.raises = ConnectionResetError("reset")
    for _ in range(3):
        with pytest.raises(FetchError):
            client.query("query_trade_dates")
    clock.now += 121
    with pytest.raises(FetchError):
        client.query("query_trade_dates")                       # the probe fails
    assert bs.calls == 4
    with pytest.raises(FetchError) as exc:
        client.query("query_trade_dates")
    assert "熔断" in str(exc.value) and bs.calls == 4


def test_a_success_or_an_answered_error_resets_the_streak(bs, clock):
    bs.raises = ConnectionResetError("reset")
    for _ in range(2):
        with pytest.raises(FetchError):
            client.query("query_trade_dates")
    bs.raises = None
    client.query("query_trade_dates")                           # a success: the streak starts over
    bs.raises = ConnectionResetError("reset")
    for _ in range(2):
        with pytest.raises(FetchError):
            client.query("query_trade_dates")
    bs.raises = None
    bs.reply = Result(error_code="10004011", error_msg="参数错误")
    with pytest.raises(FetchError) as other:                    # baostock answered (kind other): ends the streak too
        client.query("query_trade_dates")
    assert other.value.kind == "other"
    bs.reply = Result(fields=["calendar_date"], rows=[["2026-01-02"]])
    bs.raises = ConnectionResetError("reset")
    for _ in range(2):
        with pytest.raises(FetchError):
            client.query("query_trade_dates")
    bs.raises = None
    assert client.query("query_trade_dates") and bs.calls == 9      # never opened: all nine calls reached baostock


def test_timeouts_count_towards_the_breaker(bs, clock, monkeypatch):
    monkeypatch.setattr(client, "DEADLINE_S", 0.01)
    for _ in range(3):
        with pytest.raises(FetchError) as exc:
            client.query("query_trade_dates")
        assert exc.value.kind == "timeout"
    with pytest.raises(FetchError) as opened:
        client.query("query_trade_dates")
    assert "熔断" in str(opened.value)


# ---------------------------------------------------------------- the library's socket loop (hardened send)

class _Socket:
    def __init__(self, chunks):
        self.chunks, self.sent, self.timeout = list(chunks), [], None

    def settimeout(self, value):
        self.timeout = value

    def sendall(self, data):
        self.sent.append(data)

    def recv(self, size):
        item = self.chunks.pop(0) if self.chunks else b""
        if isinstance(item, BaseException):
            raise item
        return item


@pytest.fixture
def lib_socket(monkeypatch):
    from baostock.util import socketutil
    holder = {}

    def install(chunks):
        holder["socket"] = _Socket(chunks)
        monkeypatch.setattr(socketutil.context, "default_socket", holder["socket"], raising=False)
        return holder["socket"]

    return install


def test_hardened_send_returns_the_message_and_sets_a_timeout(lib_socket):
    from baostock.util import socketutil
    body = b"00.9.40\x0100\x0100000000000000000000000000000012\x01payload<![CDATA[]]>\n"
    sock = lib_socket([body[:20], body[20:]])
    assert client._hardened_send_msg("login") == bytes.decode(body)
    assert sock.timeout == client.SOCKET_TIMEOUT_S and sock.sent == [b"login\n"]
    assert socketutil is not None


def test_hardened_send_stops_when_the_server_closes_the_connection(lib_socket):
    lib_socket([b"partial"])                     # then b"": the library would spin on this forever
    with pytest.raises(ConnectionError):
        client._hardened_send_msg("query")


def test_hardened_send_lets_a_socket_timeout_through_as_an_oserror(lib_socket):
    import socket
    lib_socket([socket.timeout("timed out")])
    with pytest.raises(OSError):
        client._hardened_send_msg("query")


def test_importing_baostock_through_the_client_installs_the_hardened_send(monkeypatch):
    from baostock.util import socketutil
    monkeypatch.setattr(client, "_bs", None)
    monkeypatch.setattr(socketutil, "send_msg", lambda msg: None)
    client._module()
    assert socketutil.send_msg is client._hardened_send_msg
