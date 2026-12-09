"""The Python side of the daily shadow run."""

import json
import os
import subprocess
import sys
from pathlib import Path

from investment_assistant.notify.discord import DiscordChannel
from scripts.shadow.py_daily import FileClient, ScriptedOnce

ROOT = Path(__file__).resolve().parents[2]


def test_refuses_anything_but_the_disposable_server(tmp_path):
    done = subprocess.run(
        [sys.executable, str(ROOT / 'scripts/shadow/py_daily.py'), '--now', '2026-11-09T14:00:00Z',
         '--out', str(tmp_path / 'out.json'), '--script', str(tmp_path / 'script.json'), '--sink', str(tmp_path / 'sink')],
        env={'PATH': os.environ['PATH'],
             'INVESTMENT_ASSISTANT_DATABASE_URL': 'postgresql://x@127.0.0.1:5432/investment_assistant'},
        capture_output=True, text=True, timeout=60)  # fmt: skip
    assert done.returncode != 0 and '拒绝运行' in done.stderr
    assert not list(tmp_path.iterdir())


def test_pushes_are_written_one_line_per_message(tmp_path):
    client = FileClient(tmp_path / 'sink.jsonl')
    client.send_text(DiscordChannel.SIGNALS, '甲' * 1900 + '\n乙')
    lines = [json.loads(line) for line in (tmp_path / 'sink.jsonl').read_text(encoding='utf-8').splitlines()]
    assert lines == [{'channel': 'signals', 'content': '甲' * 1900}, {'channel': 'signals', 'content': '乙'}]


def test_the_script_is_played_once(tmp_path):
    script = tmp_path / 'script.json'
    script.write_text(json.dumps({'once': True, 'items': [{'kind': 'done'}]}), encoding='utf-8')
    runtime = ScriptedOnce(script, now=None)
    arguments = dict(prompt='', workdir=tmp_path, session_id=None, timeout_seconds=60,
                     cancel=__import__('threading').Event(), spec=None, env_extra={})
    assert [event.kind for event in runtime.run(**arguments)] == ['done']
    try:
        list(runtime.run(**arguments))
    except RuntimeError as exc:
        assert str(exc) == '影子脚本已放完'
    else:
        raise AssertionError('the script was played twice')
