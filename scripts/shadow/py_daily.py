"""The Python side of `ia shadow-run --daily`: daily.job.run_daily without collecting, on a throwaway database, with
the business code untouched. The runtime replays --script as the fake runtime, the pushes go into --sink, "now" is
--now, and the result goes to --out.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
from datetime import date, datetime
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from investment_assistant.notify.discord import DiscordClient  # noqa: E402
from investment_assistant.runtime.base import RuntimeEvent  # noqa: E402
from investment_assistant.runtime.fake import FakeRuntime  # noqa: E402
from scripts.shadow.guard import require_disposable, require_worktree_package  # noqa: E402


class FileClient(DiscordClient):
    """A DiscordClient that writes each message down as the Go side's file sink does, and sends nothing."""

    def __init__(self, path: Path):
        super().__init__('', '')
        self._path = Path(path)

    def send(self, channel, payload: dict) -> None:
        with self._path.open('a', encoding='utf-8') as out:
            out.write(json.dumps({'channel': channel.value, **payload}, ensure_ascii=False) + '\n')


class ScriptedOnce:
    """The fake runtime on a script file, tool calls as the session the host has just configured, with the data cutoff
    ``now``. A second run fails as a runtime that cannot run does, so both sides make the same number of attempts."""

    name = 'fake'

    def __init__(self, path: Path, *, now: datetime | None):
        script = json.loads(Path(path).read_text(encoding='utf-8'))
        self._items = [
            ('call', item['call'], item.get('args', {}))
            if 'call' in item
            else RuntimeEvent(item['kind'], text=item.get('text', ''), usage=item.get('usage', {}))
            for item in script['items']
        ]
        self._once, self._now, self._played = script.get('once', False), now, False

    def _env(self, workdir: Path):
        from investment_assistant.toolsurface.env import make_env

        config = json.loads((Path(workdir) / '.pi' / 'mcp.json').read_text(encoding='utf-8'))
        args = config['mcpServers']['ia']['args']
        options = dict(zip(args, args[1:]))
        return make_env(session=date.fromisoformat(options['--session']), mode=options['--mode'],
                        agent_session=options['--agent-session'], now=self._now)

    def run(self, **arguments):
        if self._played and self._once:
            raise RuntimeError('影子脚本已放完')
        self._played = True
        yield from FakeRuntime(self._items, env=lambda: self._env(arguments['workdir'])).run(**arguments)


def main() -> None:
    parser = argparse.ArgumentParser()
    for name in ('--now', '--out', '--script', '--sink'):
        parser.add_argument(name, required=True)
    args = parser.parse_args()
    require_disposable(os.environ.get('INVESTMENT_ASSISTANT_DATABASE_URL'))
    require_worktree_package()
    for name in ('FRED_API_KEY', 'SEC_USER_AGENT'):
        if not os.environ.get(name):
            os.environ.pop(name, None)

    now = datetime.fromisoformat(args.now.replace('Z', '+00:00'))
    with patch('dotenv.load_dotenv', lambda *a, **k: False):  # nothing of a .env: no real database, no webhooks
        from investment_assistant.config import load_config
        from investment_assistant.daily.job import run_daily
        from investment_assistant.data import collect as data_collect
        from investment_assistant.runtime.base import RuntimeSpec

        with patch.object(data_collect, 'wall_clock', lambda: now):
            result = run_daily(now=now, collect=False, cfg=load_config(), spec=RuntimeSpec('fake', 'fake', 'fake'),
                               runtime=ScriptedOnce(Path(args.script), now=now), client=FileClient(Path(args.sink)))
    Path(args.out).write_text(json.dumps(result, ensure_ascii=False), encoding='utf-8')


if __name__ == '__main__':
    main()
