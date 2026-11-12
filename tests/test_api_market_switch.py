"""v3.4 Task 4: the page API picks the market per request (X-Market), GET /api/markets, market-bound chat threads."""

from __future__ import annotations

import base64
import json
from datetime import date

import pytest

import investment_assistant.api.market as api_market
import investment_assistant.core.market as market
from investment_assistant.api import auth
from investment_assistant.api.app import create_app
from investment_assistant.config import AssistantConfig, V3Config
from investment_assistant.core import tx
from investment_assistant.facts import repo as facts_repo
from investment_assistant.runtime.base import RuntimeEvent
from investment_assistant.runtime.fake import FakeRuntime
from tests._rotation_seed import run_row

US_SESSION = date(2026, 11, 3)
CN_SESSION = date(2026, 11, 4)


@pytest.fixture(autouse=True)
def _fresh_readiness():
    api_market.clear_readiness_cache()
    yield
    api_market.clear_readiness_cache()


def _seed_run(code, run_id, session):
    """One ok run in the given market's table set (the page's /api/runs reports ``session``, not the run id)."""
    with market.use(code), tx._tx() as conn:
        facts_repo.insert_run(conn, run_row(run_id, session))


def _count(code, table):
    with market.use(code), tx.read_only_tx() as conn:
        return conn.execute(f"SELECT count(*) FROM {table}").fetchone()[0]


def _sessions(client, code=None):
    headers = {} if code is None else {"X-Market": code}
    return [row["session"] for row in client.get("/api/runs", headers=headers).json()["runs"]]


def _sse(resp):
    kind, data = None, []
    for line in resp.iter_lines():
        if line.startswith("event: "):
            kind = line[len("event: "):]
        elif line.startswith("data: "):
            data.append(line[len("data: "):])
        elif line == "" and kind is not None:
            yield kind, json.loads("\n".join(data))
            kind, data = None, []


class _RecordingRuntime(FakeRuntime):
    """A FakeRuntime that also notes the args the chat wrote to the run's mcp.json (what the tool surface is told)."""

    def __init__(self, script):
        super().__init__(script)
        self.mcp_args_seen: list[list[str]] = []

    def run(self, *, workdir, **kwargs):
        config = json.loads((workdir / ".pi" / "mcp.json").read_text(encoding="utf-8"))
        self.mcp_args_seen.append(config["mcpServers"]["ia"]["args"])
        yield from super().run(workdir=workdir, **kwargs)


@pytest.fixture
def fake_runtime(monkeypatch, tmp_path):
    """The page chat on a scripted runtime, in strict mode: a worker thread that was handed no market raises."""
    from investment_assistant.api.routes import chats as chats_routes

    runtime = _RecordingRuntime(lambda prompt: [RuntimeEvent("text", text="好的"), RuntimeEvent("done")])
    monkeypatch.setattr(chats_routes, "_cfg", lambda: AssistantConfig(v3=V3Config(briefs_dir=str(tmp_path / "rb" / "briefs"))))
    monkeypatch.setattr(chats_routes, "_runtime_for", lambda spec: runtime)
    market.require_explicit()  # conftest drops it after the test
    return runtime


def _new_chat(client, code):
    headers = {"X-Market": code}
    assert client.put("/api/settings", json={"runtime": "fake", "provider": "prov-x", "model": "model-x"},
                      headers=headers).status_code == 200
    resp = client.post("/api/chats", json={}, headers=headers)
    assert resp.status_code == 200, resp.text
    return resp.json()["chat_id"]


def _send(client, chat_id, text, *, market):
    with client.stream("POST", f"/api/chats/{chat_id}/messages", json={"text": text}, headers={"X-Market": market}) as resp:
        assert resp.status_code == 200
        return list(_sse(resp))


def test_default_and_explicit_market_reach_the_endpoint(client, two_markets_db):
    _seed_run("us", "us-run", US_SESSION)
    _seed_run("cn", "cn-run", CN_SESSION)
    assert _sessions(client) == [US_SESSION.isoformat()]
    assert _sessions(client, "cn") == [CN_SESSION.isoformat()]


def test_header_normalization_and_unknown(client, two_markets_db):
    _seed_run("cn", "cn-run", CN_SESSION)
    for value in ("CN", " cn "):
        assert _sessions(client, value) == [CN_SESSION.isoformat()]
    resp = client.get("/api/runs", headers={"X-Market": "hk"})
    assert (resp.status_code, resp.json()) == (400, {"error": "unknown_market"})


def test_empty_header_is_unknown_not_us(client):
    resp = client.get("/api/runs", headers={"X-Market": "  "})
    assert (resp.status_code, resp.json()) == (400, {"error": "unknown_market"})


def test_unknown_market_is_rejected_before_any_database_access(client):
    for method in ("get", "post", "put", "delete"):
        resp = getattr(client, method)("/api/chats", headers={"X-Market": "hk"})
        assert (resp.status_code, resp.json()) == (400, {"error": "unknown_market"})


def test_markets_endpoint_shape(client, two_markets_db):
    body = client.get("/api/markets", headers={"X-Market": "hk"}).json()  # the request header is not read
    assert [m["code"] for m in body["markets"]] == ["us", "cn"]
    assert body["markets"][0] == {
        "code": "us", "label": "美股", "currency": "USD", "currency_name": "美元", "symbol": "$",
        "timezone": "America/New_York", "tz_label": "美东", "benchmark_label": "SPY", "up_color": "green",
        "ready": True, "reason": None,
    }
    assert body["markets"][1] == {
        "code": "cn", "label": "A 股", "currency": "CNY", "currency_name": "人民币", "symbol": "¥",
        "timezone": "Asia/Shanghai", "tz_label": "北京", "benchmark_label": "沪深 300", "up_color": "red",
        "ready": True, "reason": None,
    }


def test_markets_endpoint_works_without_a_database(client):
    resp = client.get("/api/markets", headers={"X-Market": "cn"})
    assert resp.status_code == 200
    us, cn = resp.json()["markets"]
    assert us["ready"] is True and cn["ready"] is False and cn["reason"]


def test_cn_not_ready_returns_503_and_us_still_works(client, us_only_db):
    resp = client.get("/api/today", headers={"X-Market": "cn"})
    assert (resp.status_code, resp.json()) == (503, {"error": "market_not_ready", "detail": "A 股的表还没建"})
    assert client.get("/api/markets").json()["markets"][1]["ready"] is False
    assert client.get("/api/runs").status_code == 200


def test_not_ready_covers_every_api_path_and_method(client, us_only_db):
    for method, path in (("get", "/api/runs"), ("post", "/api/cash-flows"), ("put", "/api/settings"),
                         ("get", "/api/does-not-exist"), ("post", "/api/markets")):
        resp = getattr(client, method)(path, headers={"X-Market": "cn"})
        assert resp.status_code == 503, (method, path)
        assert resp.json()["error"] == "market_not_ready"


def test_cn_lagging_behind_the_us_is_not_ready(client, two_markets_db):
    import psycopg

    with psycopg.connect(__import__("os").environ["INVESTMENT_ASSISTANT_DATABASE_URL"], autocommit=True) as conn:
        conn.execute(f'DELETE FROM "{two_markets_db["cn"]}".schema_migrations WHERE filename = %s',
                     ("037_v3_3_rotation.sql",))
    resp = client.get("/api/runs", headers={"X-Market": "cn"})
    assert resp.status_code == 503
    assert resp.json() == {"error": "market_not_ready", "detail": "A 股的表落后于美股：缺 037_v3_3_rotation.sql"}


def test_without_a_database_the_cn_is_not_ready_and_the_reason_says_so(client):
    resp = client.get("/api/runs", headers={"X-Market": "cn"})
    assert (resp.status_code, resp.json()) == (503, {"error": "market_not_ready", "detail": "数据库未配置"})


def test_schedule_follows_market(client, two_markets_db):
    assert client.get("/api/runs").json()["schedule"]["hour"] == 11
    cn = client.get("/api/runs", headers={"X-Market": "cn"}).json()["schedule"]
    assert (cn["weekdays"], cn["hour"], cn["minute"], cn["tz"]) == ([1, 2, 3, 4, 5], 19, 0, "Asia/Shanghai")


def test_writes_from_the_page_land_in_the_request_market(client, two_markets_db):  # M2
    _seed_run("us", "us-run", US_SESSION)
    _seed_run("cn", "cn-run", CN_SESSION)
    body = {"kind": "opening", "amount": 100000, "confirmed": True, "request_id": "r1"}  # amount: a number, as the page sends
    resp = client.post("/api/cash-flows", json=body, headers={"X-Market": "cn"})
    assert resp.status_code == 200, resp.text
    assert _count("cn", "v3_cash_flows") == 1 and _count("us", "v3_cash_flows") == 0


def test_chat_worker_thread_runs_in_request_market(client, two_markets_db, fake_runtime):
    _seed_run("cn", "cn-run", CN_SESSION)
    chat_id = _new_chat(client, "cn")
    events = _send(client, chat_id, "你好", market="cn")
    assert [kind for kind, _ in events] == ["start", "text", "done"]  # strict mode: no market_unset error frame
    assert _count("cn", "v3_chat_messages") == 2 and _count("us", "v3_chat_messages") == 0
    args = fake_runtime.mcp_args_seen[-1]
    assert args[args.index("--market") + 1] == "cn"


def test_chats_are_listed_per_market(client, two_markets_db):
    _seed_run("cn", "cn-run", CN_SESSION)
    _new_chat(client, "cn")
    assert client.get("/api/chats").json()["chats"] == []
    assert len(client.get("/api/chats", headers={"X-Market": "cn"}).json()["chats"]) == 1


def test_non_api_paths_are_us_and_do_not_read_the_header(client, monkeypatch):
    from investment_assistant.api import static_files

    seen = []
    original = static_files.static_response_for_path
    monkeypatch.setattr(static_files, "static_response_for_path",
                        lambda path: seen.append(market.current().code) or original(path))
    resp = client.get("/index.html", headers={"X-Market": "hk"})
    assert resp.status_code != 400 and seen == ["us"]


def test_auth_stays_outside_the_market_middleware(monkeypatch):
    monkeypatch.setattr(auth, "AUTH_PASSWORD", "secret")
    monkeypatch.setattr(auth, "AUTH_USER", "someone")
    from fastapi.testclient import TestClient

    anonymous = TestClient(create_app())
    resp = anonymous.get("/api/runs", headers={"X-Market": "hk"})
    assert resp.status_code == 401  # never reached the market check
    token = "Basic " + base64.b64encode(b"someone:secret").decode()
    assert anonymous.get("/api/runs", headers={"X-Market": "hk", "Authorization": token}).status_code == 400


def test_middleware_is_pure_asgi():
    from starlette.middleware.base import BaseHTTPMiddleware

    assert not issubclass(api_market.MarketMiddleware, BaseHTTPMiddleware)
    stack = [m.cls for m in create_app().user_middleware]
    assert stack.index(api_market.MarketMiddleware) > stack.index(__import__("investment_assistant.api.app", fromlist=["x"]).AuthMiddleware)


def test_middleware_passes_non_http_scopes_through_untouched():
    import asyncio

    seen = []

    async def downstream(scope, receive, send):
        seen.append((scope["type"], market._context.get()))

    asyncio.run(api_market.MarketMiddleware(downstream)({"type": "lifespan"}, None, None))
    assert seen == [("lifespan", None)]


def test_readiness_ready_is_cached_thirty_seconds_and_us_is_never_probed(monkeypatch):
    calls = []
    now = [1000.0]
    monkeypatch.setattr(api_market, "_clock", lambda: now[0])
    monkeypatch.setattr(api_market, "_probe", lambda code: calls.append(code) or {"ready": True, "reason": None})
    api_market.clear_readiness_cache()
    assert api_market.readiness("cn") == {"ready": True, "reason": None}
    now[0] += 29
    api_market.readiness("cn")
    assert calls == ["cn"]
    now[0] += 2
    api_market.readiness("cn")
    assert calls == ["cn", "cn"]
    assert api_market.readiness("us") == {"ready": True, "reason": None}
    assert calls == ["cn", "cn"]


def test_readiness_not_ready_is_cached_only_five_seconds(monkeypatch):
    """After ``migrate --market cn`` the switch must open within seconds, not after the 30 s of a ready verdict."""
    calls = []
    now = [1000.0]
    monkeypatch.setattr(api_market, "_clock", lambda: now[0])
    monkeypatch.setattr(api_market, "_probe", lambda code: calls.append(code) or {"ready": False, "reason": "x"})
    api_market.clear_readiness_cache()
    api_market.readiness("cn")
    now[0] += 4
    api_market.readiness("cn")
    assert calls == ["cn"]
    now[0] += 2  # 6 s after the probe
    api_market.readiness("cn")
    assert calls == ["cn", "cn"]


def test_probe_of_an_unreachable_database_gives_up_in_seconds(monkeypatch):
    import time

    from investment_assistant import db

    monkeypatch.setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "postgresql://test@127.0.0.1:1/none")
    started = time.monotonic()
    try:
        verdict = api_market._probe("cn")
    finally:
        db.close_pools()
    assert verdict == {"ready": False, "reason": "数据库不可达"}
    assert time.monotonic() - started < 10  # not the pool's default 30 s


def test_startup_report_warns_once_per_not_ready_market(monkeypatch, caplog):
    monkeypatch.setattr(api_market, "_probe", lambda code: {"ready": False, "reason": "A 股的表还没建"})
    with caplog.at_level("WARNING", logger=api_market.__name__):
        api_market.startup_report()
    assert [r.getMessage() for r in caplog.records if r.levelname == "WARNING"] == ["市场 cn 未就绪：A 股的表还没建"]
    monkeypatch.setattr(api_market, "_probe", lambda code: {"ready": True, "reason": None})
    caplog.clear()
    api_market.startup_report()
    assert not caplog.records


def test_startup_report_never_stops_the_service(monkeypatch):
    def boom(code):
        raise RuntimeError("probe broke")

    monkeypatch.setattr(api_market, "_probe", boom)
    api_market.startup_report()  # does not raise


def test_server_main_requires_explicit_market_and_reports(monkeypatch):
    import uvicorn

    from investment_assistant.api import server

    import dotenv

    order = []
    monkeypatch.setattr(dotenv, "load_dotenv", lambda *a, **k: False)  # a real .env must not leak into the test
    monkeypatch.setattr(uvicorn, "run", lambda *a, **k: order.append("serve"))
    monkeypatch.setattr(api_market, "startup_report", lambda: order.append("report"))
    monkeypatch.setattr(server.auth, "resolve_bind_host", lambda: "127.0.0.1")
    server.main()
    assert order == ["report", "serve"]
    with pytest.raises(market.MarketUnset):
        market.current()
