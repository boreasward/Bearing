"""v3.4 Task 9: the A-share daily job and push: the channel choice, a quiet weekly skip at the calendar end, the two
markets' files and rows side by side (M20), and the host-built tomorrow lines going out without a working model.
Everything runs on the disposable two-schema database; the model is the scripted fake runtime."""
import dataclasses
import logging
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal as D
from pathlib import Path

import pytest

import investment_assistant.core.market as market
import investment_assistant.core.tx as core_tx
from investment_assistant.config import NotifyConfig, load_config
from investment_assistant.core import constants
from investment_assistant.daily import job as daily_job
from investment_assistant.daily.job import run_daily
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import CalendarNotCovered
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.notify.discord import DiscordChannel, DiscordClient
from investment_assistant.runtime.base import RuntimeEvent, RuntimeSpec
from investment_assistant.runtime.fake import FakeRuntime
from investment_assistant.toolsurface.env import make_env
from tests.test_cn_facts_job import FILLERS, NON_TECH, TECH, _seed_cn_market
from tests.test_daily_job import BREAKOUTS, Recorder, completing_runtime, market_ticklers, seed_bars

CN_SESSION = date(2026, 11, 12)  # 周四
CN_NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)  # 北京 19:00
US_SESSION = date(2026, 11, 12)
US_NOW = datetime(2026, 11, 13, 3, 30, tzinfo=UTC)  # 美东 22:30
SPEC = RuntimeSpec(runtime="fake", provider="prov-x", model="model-x")
PAGE = "http://127.0.0.1:8765"


@pytest.fixture(autouse=True)
def _runtime_dir(tmp_path, monkeypatch):
    monkeypatch.setattr(constants, "CN_WORKBENCH_DIR", tmp_path / "cn-workbench")


@pytest.fixture
def no_dotenv(monkeypatch):
    """``from_config`` loads the repo's .env: keep the tests independent of whatever it holds."""
    monkeypatch.setattr("dotenv.load_dotenv", lambda *args, **kwargs: False)
    for key in ("DISCORD_WEBHOOK_SIGNALS", "DISCORD_WEBHOOK_SIGNALS_CN", "DISCORD_WEBHOOK_EARNINGS",
                "DISCORD_WEBHOOK_EARNINGS_CN"):
        monkeypatch.delenv(key, raising=False)


def _cfg(tmp_path, code):
    with market.use(code):
        cfg = load_config()
    return dataclasses.replace(cfg, v3=dataclasses.replace(cfg.v3, briefs_dir=str(tmp_path / "rb" / "briefs")),
                               notify=NotifyConfig(page_base_url=PAGE))


# --- the channel -------------------------------------------------------------------------------------------------

def test_cn_discord_client_prefers_the_cn_channel_variable(monkeypatch, no_dotenv):
    monkeypatch.setenv("DISCORD_WEBHOOK_SIGNALS", "https://us")
    monkeypatch.setenv("DISCORD_WEBHOOK_SIGNALS_CN", "https://cn")
    monkeypatch.setenv("DISCORD_WEBHOOK_EARNINGS", "https://us-earnings")
    with market.use("cn"):
        cn = DiscordClient.from_config(NotifyConfig())
    assert cn._urls[DiscordChannel.SIGNALS] == "https://cn"
    assert cn._urls[DiscordChannel.EARNINGS] == "https://us-earnings"              # no _CN variable: the shared one
    assert DiscordClient.from_config(NotifyConfig())._urls[DiscordChannel.SIGNALS] == "https://us"


def test_cn_without_its_own_channel_uses_the_shared_one(monkeypatch, no_dotenv):
    monkeypatch.setenv("DISCORD_WEBHOOK_SIGNALS", "https://us")
    with market.use("cn"):
        assert DiscordClient.from_config(NotifyConfig())._urls[DiscordChannel.SIGNALS] == "https://us"
        # the configuration comes between the two: markets.cn.notify.webhooks beats the shared variable
        configured = DiscordClient.from_config(NotifyConfig(webhooks={"signals": "https://configured"}))
        assert configured._urls[DiscordChannel.SIGNALS] == "https://configured"
        monkeypatch.setenv("DISCORD_WEBHOOK_SIGNALS_CN", "https://cn")             # ... and the _CN variable beats both
        assert DiscordClient.from_config(NotifyConfig(webhooks={"signals": "https://configured"}))._urls[
            DiscordChannel.SIGNALS] == "https://cn"
    # the US ignores the _CN variable: configuration, then its own variable, as before
    assert DiscordClient.from_config(NotifyConfig())._urls[DiscordChannel.SIGNALS] == "https://us"
    assert DiscordClient.from_config(NotifyConfig(webhooks={"signals": "https://configured"}))._urls[
        DiscordChannel.SIGNALS] == "https://configured"


# --- the weekly report at the end of the calendar ------------------------------------------------------------------

def test_weekly_is_skipped_quietly_when_the_calendar_does_not_cover_the_week(monkeypatch, caplog, tmp_path):
    def boom(session):
        raise CalendarNotCovered("calendar_not_covered: 交易日历未更新到 2027 年")

    monkeypatch.setattr(daily_job.retrospect, "is_week_end", boom)
    client = Recorder()
    with caplog.at_level(logging.WARNING, logger=daily_job.logger.name):
        assert daily_job._weekly(date(2026, 12, 31), now=CN_NOW, cfg=_cfg(tmp_path, "us"), client=client) is False
    assert client.sent == []
    assert any(r.levelno == logging.WARNING and "交易日历未更新到 2027 年" in r.getMessage() for r in caplog.records)


# --- the daily run -------------------------------------------------------------------------------------------------

def _holding(conn, ticker="600089.SH"):
    """An open holding with a 28.00 stop and no condition order yet: the tomorrow section lists 新设 for it."""
    facts_repo.insert_trade(conn, {"request_id": f"buy-{ticker}", "ticker": ticker, "side": "buy", "quantity": D(1000),
                                   "price": D(30), "fee": D(0), "executed_at": datetime(2026, 11, 9, 7, 0, tzinfo=UTC)})
    seen = CN_NOW - timedelta(hours=1)
    rows = [{"price_date": day, "open": 31.0, "high": 31.0, "low": 30.9, "close": 31.0, "adj_close": 31.0,
             "volume": 1_000_000, "split_factor": 1.0, "prev_close": 31.0} for day in (date(2026, 11, 11), CN_SESSION)]
    data_repo.store_bars(conn, ticker, rows, now=seen, source="tencent")
    plan = plan_repo.insert_plan(conn, {
        "session": date(2026, 11, 9), "ticker": ticker, "origin": "brief", "entry_type": "zone_limit",
        "entry_low": D("29"), "entry_high": D("31"), "stop": D("28.00"), "target1": D("40"),
        "initial_stop": D("28.00"), "atr": D("0.5"), "levels_source": "host", "max_hold_sessions": 20,
        "valid_from": date(2026, 11, 9), "valid_until": date(2026, 11, 13), "shares": None, "sizing": {},
        "warnings": [], "thesis": "论点", "invalidation": "作废", "counter": "", "refs": [], "agent_session": "seed",
        "status": "open", "kind": "planned", "start_session": date(2026, 11, 9), "reviewed_through": date(2026, 11, 11)})
    return plan["id"]


def _cn_runtime(plan_id):
    """One round that finishes the day: both candidates, the holding review and the one-liner."""

    def script(prompt):
        calls = [("call", "save_verdict", {"ticker": t, "verdict": "unknown", "reasons": "数据不足"}) for t in (TECH, NON_TECH)]
        calls.append(("call", "save_holding_review", {"plan_id": plan_id, "verdict": "holds", "reasons": "论点仍成立"}))
        return [*calls, ("call", "save_summary", {"text": "今天两只都无法判断。"}), RuntimeEvent("done")]

    return FakeRuntime(script, env=lambda: make_env(session=CN_SESSION, mode="brief", agent_session="brief-cn-1"))


def _run_cn(tmp_path, client, **kwargs):
    cfg = _cfg(tmp_path, "cn")
    with market.use("cn"):
        return run_daily(now=CN_NOW, collect=False, cfg=cfg, spec=SPEC, client=client, **kwargs)


def _run_us(tmp_path, client, **kwargs):
    cfg = _cfg(tmp_path, "us")
    with market.use("us"):
        return run_daily(now=US_NOW, collect=False, cfg=cfg, spec=SPEC, client=client, **kwargs)


def _brief_row(code, session):
    with market.use(code), core_tx.read_only_tx() as conn:
        return plan_repo.brief(conn, session)


def test_cn_daily_run_writes_its_own_brief_and_does_not_touch_the_us_files(two_markets_db, tmp_path):    # M20
    cfg_us = _cfg(tmp_path, "us")
    with market.use("us"), core_tx._tx() as conn:
        seed_bars(conn, market_ticklers(cfg_us), breakout=BREAKOUTS, end=US_SESSION)
    _seed_cn_market()
    with market.use("cn"), core_tx._tx() as conn:
        plan_id = _holding(conn)
    cn_client, us_client = Recorder(), Recorder()

    cn = _run_cn(tmp_path, cn_client, runtime=_cn_runtime(plan_id), budget_seconds=60)
    us = _run_us(tmp_path, us_client, runtime=completing_runtime(US_SESSION), budget_seconds=60)
    assert cn["complete"] is True and us["complete"] is True
    assert (cn["status"], cn["pushed"], cn["session"]) == ("final", True, "2026-11-12")
    assert (us["status"], us["pushed"], us["session"]) == ("final", True, "2026-11-12")
    # two files in two directories, each in its own market's wording
    cn_path, us_path = Path(cn["brief_path"]), Path(us["brief_path"])
    assert cn_path == tmp_path / "rb" / "briefs" / "cn" / "2026-11-12.md"
    assert us_path == tmp_path / "rb" / "briefs" / "2026-11-12.md"
    cn_text, us_text = cn_path.read_text(encoding="utf-8"), us_path.read_text(encoding="utf-8")
    assert cn_text.startswith("# A 股简报 · 2026-11-12") and us_text.startswith("# 简报 · 2026-11-12")
    assert "## 明天开盘前" in cn_text and "## 明天开盘前" not in us_text and "## 今日操作" not in cn_text
    # two rows for the same session, one per schema, each pointing at its own run
    cn_row, us_row = _brief_row("cn", CN_SESSION), _brief_row("us", US_SESSION)
    assert cn_row["final_md"] == cn_text and us_row["final_md"] == us_text and cn_row["run_id"] != us_row["run_id"]
    assert cn_row["status"] == us_row["status"] == "final"
    # the pushes carry the right page link, and a rerun of one market does not disturb the other
    assert cn_client.sent[0][1].splitlines()[-1] == f"页面：{PAGE}/#cn/today"
    assert us_client.sent[0][1].splitlines()[-1] == f"页面：{PAGE}/#today"
    before = (us_path.stat().st_mtime_ns, us_text, us_row["updated_at"])
    again = _run_cn(tmp_path, cn_client, runtime=_cn_runtime(plan_id), budget_seconds=60)
    assert again["pushed"] is False and len(cn_client.sent) == 1 and len(us_client.sent) == 1
    after_row = _brief_row("us", US_SESSION)
    assert (us_path.stat().st_mtime_ns, us_path.read_text(encoding="utf-8"), after_row["updated_at"]) == before


def test_cn_daily_without_a_model_still_pushes_the_tomorrow_lines(two_markets_db, tmp_path):
    """The model session fails (the first attempt errors, the second never finishes inside the budget): the final brief
    and the push come from the host alone, and the host's tomorrow lines are what the push leads with."""
    _seed_cn_market()
    with market.use("cn"), core_tx._tx() as conn:
        _holding(conn)
    client = Recorder()
    attempts = {"n": 0}

    def script(prompt):
        attempts["n"] += 1
        if attempts["n"] == 1:
            return [RuntimeEvent("text", text="开始"), RuntimeEvent("error", text="模型返回错误")]
        return [RuntimeEvent("text", text=f"第{i}段") for i in range(80)]

    result = _run_cn(tmp_path, client, runtime=FakeRuntime(script, delay=0.05), budget_seconds=3)
    assert result["status"] == "final" and result["complete"] is False and result["pushed"] is True
    text = Path(result["brief_path"]).read_text(encoding="utf-8")
    assert "## 明天开盘前\n- 条件单 600089.SH 新设 止损 28.00 1000 股" in text and "## 今日操作" not in text
    assert len(client.sent) == 1 and client.sent[0][0] == DiscordChannel.SIGNALS
    lines = client.sent[0][1].splitlines()
    assert lines[0] == "条件单 600089.SH 新设 止损 28.00 1000 股"
    assert lines[-2].startswith("简报文件：") and lines[-2].endswith("/briefs/cn/2026-11-12.md")
    assert lines[-1] == f"页面：{PAGE}/#cn/today"


def test_cn_error_day_notice_and_titles_carry_the_market(two_markets_db, tmp_path):
    """No benchmark bar: the A-share error brief says A 股 in its title and the push is the one reason line."""
    _seed_cn_market(benchmark_last=date(2026, 11, 11))
    client = Recorder()
    result = _run_cn(tmp_path, client)
    assert result["status"] == "error" and result["pushed"] is True
    assert Path(result["brief_path"]).read_text(encoding="utf-8").startswith("# A 股简报 · 2026-11-12\n")
    assert len(client.sent) == 1 and client.sent[0][0] == DiscordChannel.SIGNALS
    assert client.sent[0][1].startswith("今天没有简报：基准日线缺失：000300.SH") and "\n" not in client.sent[0][1]
