"""GET /api/names：A 股代码到中文简称的对照（v3.4 spec §9.1）。美股没有简称，返回空对象；页面按代码查表。"""

from __future__ import annotations

from fastapi import APIRouter

import investment_assistant.core.market as market_profile
from investment_assistant.api import deps
from investment_assistant.data.cn.names import NamesStore

router = APIRouter(prefix="/api")


@router.get("/names")
def names():
    if market_profile.current().code == "us":
        return deps.ok({"names": {}})
    return deps.ok({"names": NamesStore().all()})
