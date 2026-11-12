"""GET /api/markets：市场档案加就绪状态（v3.4 spec §13）。不看 X-Market；市场开关靠它列出可选市场，
所以当前市场不可用时它也必须能答。"""

from __future__ import annotations

from fastapi import APIRouter

import investment_assistant.api.market as api_market
import investment_assistant.core.market as market
from investment_assistant.api import deps

router = APIRouter(prefix="/api")


@router.get("/markets")
def markets():
    rows = []
    for code in market.codes():
        profile = market.get(code)
        verdict = api_market.readiness(code)
        rows.append(
            {
                "code": profile.code,
                "label": profile.label,
                "currency": profile.currency,
                "currency_name": profile.currency_name,
                "symbol": profile.symbol,
                "timezone": profile.timezone,
                "tz_label": profile.tz_label,
                "benchmark_label": profile.benchmark_label,
                "up_color": profile.up_color,
                "ready": verdict["ready"],
                "reason": verdict["reason"],
            }
        )
    return deps.ok({"markets": rows})
