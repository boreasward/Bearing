"""v3.1 页面路由（spec §12）：today、briefs、plans、ledger、chats、settings；v3.2 加
retrospect（spec §10）；v3.5 加 watchlist（关注名单与信号计分）；v3.6 加 backtest（回测参照、单只历史与回测页）。

`api.app.create_app` 在两个兜底路由之前 include 这里的每个 router——新的 `/api/...`
router 必须登记在那里、且在兜底之前，否则会被拦成 404。"""

from investment_assistant.api.routes import (  # noqa: F401 - create_app 经包属性取各 router
    backtest,
    briefs,
    chats,
    ledger,
    market,
    plans,
    retrospect,
    runs,
    settings,
    today,
    watchlist,
)
