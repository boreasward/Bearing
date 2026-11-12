"""data.cn.net: fetch-1 policy over HTTP with per-host spacing (no network)."""
import pytest

from investment_assistant.data.cn import net
from investment_assistant.data.fetch_policy import FetchError, FetchPolicy


class Resp:
    def __init__(self, status=200, content=b"ok", headers=None):
        self.status_code, self.content, self.headers = status, content, headers or {}


class FakeSession:
    def __init__(self, statuses, calls):
        self.statuses, self.calls, self.closed = statuses, calls, False

    def get(self, url, params=None, headers=None):
        self.calls.append((url, params, headers))
        item = self.statuses.pop(0)
        if isinstance(item, BaseException):
            raise item
        return item if isinstance(item, Resp) else Resp(item)

    def close(self):
        self.closed = True


def factory(statuses, calls):
    return lambda policy: FakeSession(statuses, calls)


def test_success_returns_bytes_with_one_attempt():
    calls = []
    out = net.get_bytes("https://x.test/a", params={"q": 1}, headers={"h": "v"}, target="T",
                        session_factory=factory([Resp(200, b"payload")], calls), sleep=lambda s: None)
    assert out.value == b"payload" and len(out.attempts) == 1
    assert calls == [("https://x.test/a", {"q": 1}, {"h": "v"})]


def test_4xx_fails_at_once_and_5xx_retries():
    sleeps, calls = [], []
    with pytest.raises(FetchError) as exc:
        net.get_bytes("https://x.test/a", target="T", session_factory=factory([404, 200], calls), sleep=sleeps.append)
    assert exc.value.kind == "http_4xx" and exc.value.status == 404 and len(calls) == 1 and sleeps == []
    sleeps.clear(), calls.clear()
    out = net.get_bytes("https://x.test/a", target="T", session_factory=factory([503, 500, Resp(200, b"x")], calls), sleep=sleeps.append)
    assert out.value == b"x" and len(calls) == 3 and sleeps == [2.0, 8.0]
    assert [a["kind"] for a in out.attempts] == ["http_5xx", "http_5xx", None]


def test_429_retries_and_gives_up_with_its_kind():
    sleeps = []
    with pytest.raises(FetchError) as exc:
        net.get_bytes("https://x.test/a", target="T", session_factory=factory([429, 429, 429], []), sleep=sleeps.append)
    assert exc.value.kind == "http_429" and len(exc.value.attempts) == 3


def test_connection_error_and_timeout_are_retried_with_their_kinds():
    import requests

    out = net.get_bytes("https://x.test/a", target="T", sleep=lambda s: None,
                        session_factory=factory([requests.ConnectionError("boom"), requests.Timeout("slow"), Resp(200, b"k")], []))
    assert [a["kind"] for a in out.attempts] == ["network", "timeout", None]
    with pytest.raises(FetchError) as exc:
        net.get_bytes("https://x.test/a", target="T", policy=FetchPolicy(backoff_s=()), sleep=lambda s: None,
                      session_factory=factory([requests.Timeout("slow")], []))
    assert exc.value.kind == "timeout"


def test_the_session_is_closed_after_each_attempt():
    made = []

    def make(policy):
        made.append(FakeSession([Resp(200)], []))
        return made[-1]

    net.get_bytes("https://x.test/a", target="T", session_factory=make, sleep=lambda s: None)
    assert made[0].closed


def test_min_interval_spaces_requests_to_the_same_host(monkeypatch):
    clock = {"now": 1000.0}
    slept = []

    def sleep(seconds):
        slept.append(seconds)
        clock["now"] += seconds

    monkeypatch.setattr(net, "_monotonic", lambda: clock["now"])
    monkeypatch.setattr(net, "_LAST", {})
    for _ in range(3):
        net.get_bytes("https://a.test/x", target="T", min_interval=1.5, session_factory=factory([Resp(200)], []), sleep=sleep)
    assert slept == [1.5, 1.5]                                # the first request is not delayed
    clock["now"] += 10                                        # long idle: no wait
    net.get_bytes("https://a.test/x", target="T", min_interval=1.5, session_factory=factory([Resp(200)], []), sleep=sleep)
    assert slept == [1.5, 1.5]
    net.get_bytes("https://b.test/x", target="T", min_interval=1.5, session_factory=factory([Resp(200)], []), sleep=sleep)
    assert slept == [1.5, 1.5]                                # another host has its own clock


def test_min_interval_zero_never_sleeps(monkeypatch):
    slept = []
    monkeypatch.setattr(net, "_LAST", {})
    for _ in range(2):
        net.get_bytes("https://a.test/x", target="T", session_factory=factory([Resp(200)], []), sleep=slept.append)
    assert slept == []


def test_concurrent_requests_to_one_host_get_distinct_slots(monkeypatch):
    clock = {"now": 50.0}
    monkeypatch.setattr(net, "_monotonic", lambda: clock["now"])
    monkeypatch.setattr(net, "_LAST", {})
    waits = [net._reserve("h.test", 2.0) for _ in range(3)]
    assert waits == [0.0, 2.0, 4.0]


def test_decode_failure_is_a_parse_error():
    with pytest.raises(FetchError) as exc:
        net.decode(b"\xff\xfe\x00bad", "utf-8")
    assert exc.value.kind == "parse"
    with pytest.raises(FetchError) as unknown:
        net.decode(b"abc", "no-such-codec")
    assert unknown.value.kind == "parse"
    assert net.decode("沪深".encode("gbk"), "gbk") == "沪深"
    assert net.decode("沪深".encode()) == "沪深"
