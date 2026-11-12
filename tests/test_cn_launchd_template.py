"""v3.4 Task 9: the A-share LaunchAgent template."""
import plistlib
import re
from pathlib import Path

LAUNCHD = Path(__file__).parents[1] / "scripts" / "launchd"
CN = LAUNCHD / "local.investment-assistant.daily.cn.plist.example"
US = LAUNCHD / "local.investment-assistant.daily.plist.example"


def _load(path):
    return plistlib.loads(path.read_text(encoding="utf-8").encode("utf-8"))


def test_cn_plist_runs_weekdays_at_19_with_market_before_run():
    plist = _load(CN)
    assert plist["Label"] == "local.investment-assistant.daily.cn"
    args = plist["ProgramArguments"]
    assert args == [
        "__REPO__/.venv/bin/python", "-m", "investment_assistant.daily", "--market", "cn", "run", "--env-file",
        "__REPO__/.env",
    ]
    assert args.index("--market") < args.index("run")
    slots = plist["StartCalendarInterval"]
    assert [slot["Weekday"] for slot in slots] == [1, 2, 3, 4, 5]
    assert all((slot["Hour"], slot["Minute"]) == (19, 0) for slot in slots)
    assert plist["WorkingDirectory"] == "__REPO__"
    assert plist["StandardOutPath"].endswith("/logs/daily.cn.stdout.log")
    assert plist["StandardErrorPath"].endswith("/logs/daily.cn.stderr.log")


def test_cn_plist_shares_the_runtime_base_with_the_us_one():
    cn_env, us_env = _load(CN)["EnvironmentVariables"], _load(US)["EnvironmentVariables"]
    assert cn_env["INVESTMENT_ASSISTANT_RUNTIME_BASE"] == us_env["INVESTMENT_ASSISTANT_RUNTIME_BASE"]
    assert cn_env["INVESTMENT_ASSISTANT_RUNTIME_BASE"] == "__HOME__/Library/Application Support/investment-assistant"
    assert cn_env == us_env
    # the two templates never collide: label and log names differ, and the US one is untouched (still 5 slots, no --market)
    assert _load(US)["Label"] == "local.investment-assistant.daily" and "--market" not in _load(US)["ProgramArguments"]
    assert len(re.findall("<key>Weekday</key>", US.read_text(encoding="utf-8"))) == 5
    assert set(re.findall(r"__[A-Z]+__", CN.read_text(encoding="utf-8"))) == {"__REPO__", "__HOME__"}
