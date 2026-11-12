"""uvicorn entry point. `python -m investment_assistant.api.server`."""
from __future__ import annotations

import investment_assistant.core.market as market
from investment_assistant.api import auth
from investment_assistant.api import market as api_market
from investment_assistant.api.app import create_app

app = create_app()


def main() -> None:
    from dotenv import load_dotenv
    import uvicorn

    load_dotenv()

    host = auth.resolve_bind_host()  # fail-closed：公网绑定无认证直接拒绝启动
    market.require_explicit()  # 页面服务里没带市场的线程报错，不悄悄落到美股
    api_market.startup_report()  # 有市场未就绪时写一行警告；服务照常启动，美股不受影响
    uvicorn.run(app, host=host, port=auth.PORT, log_level="warning")


if __name__ == "__main__":
    main()
