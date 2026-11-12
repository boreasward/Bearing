from __future__ import annotations

import json
import os
from dataclasses import dataclass, field, replace
from pathlib import Path
from typing import Any

import investment_assistant.core.market as market

from .runtime_paths import DEFAULT_CONFIG_PATH, DEFAULT_FILINGS_DIR


@dataclass(frozen=True)
class FilingsConfig:
    forms: list[str] = field(default_factory=lambda: ["10-Q", "10-K"])
    output_dir: Path = DEFAULT_FILINGS_DIR


@dataclass(frozen=True)
class SecMonitorConfig:
    """Paths of the OpenClaw SEC monitor migration (``data/sec/monitor``)."""

    watchlist_path: str = ""
    legacy_log_path: str = ""
    state_dir: str = ""


@dataclass(frozen=True)
class NotifyConfig:
    """Discord webhook overrides read by ``DiscordClient.from_config``; unset channels fall back to the environment."""

    webhooks: dict[str, str] = field(default_factory=dict)
    page_base_url: str = ""


@dataclass(frozen=True)
class WorkbenchConfig:
    """Position-sizing parameters of a trade plan (``execution/plan_levels``)."""

    risk_pct: float = 0.01
    single_cap: float = 0.25
    total_cap: float = 0.6


@dataclass(frozen=True)
class V3Config:
    """v3 agent-first phase parameters (v3 spec §15.6); the v3.1 keys follow the v3.1 design §14
    the v3.2 keys the v3.2 design §12 and the v3.3 keys the v3.3 design §12. Fixed values are the spec's, verbatim."""

    top_n: int = 5
    collect_workers: int = 6
    sec_workers: int = 3
    replay_sessions: int = 20
    hold_sessions: int = 5
    min_triggers: int = 10
    win_hi: float = 0.60
    win_lo: float = 0.40
    min_group: int = 3
    pending_cap: int = 3
    valid_sessions: int = 5
    max_hold_default: int = 20
    trail_atr: float = 3.0
    brief_budget_minutes: int = 20
    chat_turn_seconds: int = 300
    research_sessions: int = 20
    research_entry_atr: float = 4.0
    retro_min_sample: int = 10
    daily_weekdays: tuple[int, ...] = (2, 3, 4, 5, 6)
    daily_hour: int = 11
    daily_minute: int = 30
    tool_result_max_bytes: int = 524288
    rotation_cooldown_sessions: int = 5
    rotation_min_fill: float = 0.5
    rotation_fee_trades: int = 20
    rotation_horizons: tuple[int, ...] = (5, 10, 20)
    sector_etfs: tuple[str, ...] = (
        "QQQ",
        "SMH",
        "XLK",
        "XLV",
        "XLY",
        "XLP",
        "XLE",
        "XLF",
        "XLI",
        "XLB",
        "XLU",
        "XLRE",
        "XLC",
    )
    briefs_dir: str = ""
    # Market-specific keys (v3.4 phase 2); the defaults are the US values.
    tech_growth: tuple[str, ...] = ()
    min_turnover: float = 50_000_000.0
    fee_commission_rate: float = 0.00025
    fee_commission_min: float = 5.0
    fee_stamp_rate: float = 0.0005
    fee_transfer_rate: float = 0.00001
    universe_stale_days: int = 10
    calendar_warn_days: int = 30


@dataclass(frozen=True)
class AssistantConfig:
    filings: FilingsConfig = field(default_factory=FilingsConfig)
    sec_monitor: SecMonitorConfig = field(default_factory=SecMonitorConfig)
    notify: NotifyConfig = field(default_factory=NotifyConfig)
    workbench: WorkbenchConfig = field(default_factory=WorkbenchConfig)
    v3: V3Config = field(default_factory=V3Config)


# Settings the A-share market starts from; the US keeps the dataclass defaults above.
MARKET_DEFAULTS: dict[str, dict[str, dict[str, Any]]] = {
    "cn": {
        "v3": {
            "daily_weekdays": [1, 2, 3, 4, 5],
            "daily_hour": 19,
            "daily_minute": 0,
            "sector_etfs": [
                "510300.SH", "159995.SZ", "515880.SH", "159852.SZ",
                "159819.SZ", "515030.SH", "515790.SH", "159992.SZ",
            ],
            "tech_growth": ["电子", "计算机", "通信", "电力设备", "医药生物", "国防军工"],
            "min_turnover": 300000000,
            "collect_workers": 4,
            "sec_workers": 2,
        },
    },
}


def load_config(path: str | Path | None = None) -> AssistantConfig:
    """The effective config of the current market: the base file settings, then (outside the US) the market's
    defaults, then the ``markets.<code>`` sections of the file."""
    config_path = _resolve_config_path(path)
    data: dict[str, Any] = {}
    if config_path and config_path.exists():
        data = json.loads(config_path.read_text(encoding="utf-8"))
    return _apply_market(_config_from_dict(data), data, market.current().code)


def _resolve_config_path(path: str | Path | None) -> Path | None:
    if path is not None:
        return Path(path)
    env_path = os.environ.get("INVESTMENT_ASSISTANT_CONFIG")
    if env_path:
        return Path(env_path)
    return DEFAULT_CONFIG_PATH


def _config_from_dict(data: dict[str, Any]) -> AssistantConfig:
    """Known sections override the defaults; any other key (including the sections of the removed v2 system) is ignored."""
    cfg = AssistantConfig()
    if "filings" in data:
        cfg = replace(cfg, filings=_filings_from_dict(data["filings"], cfg.filings))
    if "sec_monitor" in data and isinstance(data["sec_monitor"], dict):
        cfg = replace(cfg, sec_monitor=_dataclass_from_dict(data["sec_monitor"], cfg.sec_monitor))
    if "notify" in data and isinstance(data["notify"], dict):
        cfg = replace(cfg, notify=_dataclass_from_dict(data["notify"], cfg.notify))
    if "workbench" in data:
        cfg = replace(cfg, workbench=_validate_workbench(_dataclass_from_dict(data["workbench"], cfg.workbench)))
    if "v3" in data and isinstance(data["v3"], dict):
        cfg = replace(cfg, v3=_validate_v3(_dataclass_from_dict(data["v3"], cfg.v3)))
    return cfg


def _apply_market(cfg: AssistantConfig, data: dict[str, Any], code: str) -> AssistantConfig:
    """Overlay the market's defaults and then the file's ``markets.<code>`` ``workbench`` / ``v3`` / ``notify``
    sections (``notify.webhooks`` merge, ``page_base_url`` overrides); the overlaid sections are validated again. The US is the base config and ignores the ``markets`` key."""
    if code == "us":
        return cfg
    file_section = ((data.get("markets") or {}).get(code) or {}) if isinstance(data.get("markets"), dict) else {}
    for layer in (MARKET_DEFAULTS.get(code, {}), file_section if isinstance(file_section, dict) else {}):
        if isinstance(layer.get("workbench"), dict):
            cfg = replace(cfg, workbench=_validate_workbench(_dataclass_from_dict(layer["workbench"], cfg.workbench)))
        if isinstance(layer.get("v3"), dict):
            cfg = replace(cfg, v3=_validate_v3(_dataclass_from_dict(layer["v3"], cfg.v3)))
        if isinstance(layer.get("notify"), dict):
            cfg = replace(cfg, notify=_overlay_notify(layer["notify"], cfg.notify))
    return cfg


def _overlay_notify(layer: dict[str, Any], base: NotifyConfig) -> NotifyConfig:
    values: dict[str, Any] = {}
    if isinstance(layer.get("webhooks"), dict):
        for name, url in layer["webhooks"].items():
            if not isinstance(url, str):
                raise ValueError(f"markets notify.webhooks.{name} must be a string")
        values["webhooks"] = {**base.webhooks, **layer["webhooks"]}
    if "page_base_url" in layer:
        page_base_url = layer["page_base_url"]
        if page_base_url is not None and not isinstance(page_base_url, str):
            raise ValueError("markets notify.page_base_url must be a string")
        values["page_base_url"] = page_base_url or ""
    return replace(base, **values)


def _dataclass_from_dict(data: dict[str, Any], base: Any) -> Any:
    """Shallow override of a frozen dataclass from a dict, casting to field types."""
    from dataclasses import fields

    values: dict[str, Any] = {}
    type_map = {f.name: f.type for f in fields(base)}
    for key, value in data.items():
        if key not in type_map:
            continue
        current = getattr(base, key)
        if isinstance(current, bool):
            values[key] = bool(value)
        elif isinstance(current, int) and not isinstance(current, bool):
            values[key] = int(value)
        elif isinstance(current, float):
            values[key] = float(value)
        elif isinstance(current, list):
            values[key] = list(value)
        else:
            values[key] = value
    return replace(base, **values)


def _filings_from_dict(data: dict[str, Any], base: FilingsConfig) -> FilingsConfig:
    values: dict[str, Any] = {}
    if "forms" in data:
        values["forms"] = _normalize_forms(data["forms"])
    if "output_dir" in data:
        values["output_dir"] = Path(data["output_dir"])
    return replace(base, **values)


def _validate_workbench(cfg: WorkbenchConfig) -> WorkbenchConfig:
    """Range-check the sizing parameters."""
    if not 0 < cfg.risk_pct <= 0.05:
        raise ValueError("workbench.risk_pct must be in (0, 0.05]")
    if not 0 < cfg.single_cap <= 1:
        raise ValueError("workbench.single_cap must be in (0, 1]")
    if not 0 < cfg.total_cap <= 1:
        raise ValueError("workbench.total_cap must be in (0, 1]")
    return cfg


def _validate_v3(cfg: V3Config) -> V3Config:
    if not 1 <= cfg.top_n <= 20:
        raise ValueError("v3.top_n must be in [1, 20]")
    if not 1 <= cfg.collect_workers <= 6:
        raise ValueError("v3.collect_workers must be in [1, 6]")
    if not 1 <= cfg.sec_workers <= 4:
        raise ValueError("v3.sec_workers must be in [1, 4]")
    if not 5 <= cfg.replay_sessions <= 60:
        raise ValueError("v3.replay_sessions must be in [5, 60]")
    if not 1 <= cfg.hold_sessions <= 20:
        raise ValueError("v3.hold_sessions must be in [1, 20]")
    if not 0 < cfg.win_lo < cfg.win_hi < 1:
        raise ValueError("v3.win_lo / v3.win_hi must satisfy 0 < win_lo < win_hi < 1")
    if cfg.min_group < 2:
        raise ValueError("v3.min_group must be >= 2")
    if not 1 <= cfg.pending_cap <= 10:
        raise ValueError("v3.pending_cap must be in [1, 10]")
    if not 1 <= cfg.valid_sessions <= 20:
        raise ValueError("v3.valid_sessions must be in [1, 20]")
    if not 3 <= cfg.max_hold_default <= 30:
        raise ValueError("v3.max_hold_default must be in [3, 30]")
    if not 0 < cfg.trail_atr <= 10:
        raise ValueError("v3.trail_atr must be in (0, 10]")
    if not 1 <= cfg.brief_budget_minutes <= 120:
        raise ValueError("v3.brief_budget_minutes must be in [1, 120]")
    if not 30 <= cfg.chat_turn_seconds <= 1800:
        raise ValueError("v3.chat_turn_seconds must be in [30, 1800]")
    if not 1 <= cfg.research_sessions <= 60:
        raise ValueError("v3.research_sessions must be in [1, 60]")
    if not 2 <= cfg.research_entry_atr <= 8:
        raise ValueError("v3.research_entry_atr must be in [2, 8]")
    if not 1 <= cfg.retro_min_sample <= 100:
        raise ValueError("v3.retro_min_sample must be in [1, 100]")
    if (
        not isinstance(cfg.daily_weekdays, (list, tuple))
        or not cfg.daily_weekdays
        or any(type(day) is not int or not 1 <= day <= 7 for day in cfg.daily_weekdays)
    ):
        raise ValueError("v3.daily_weekdays must be a non-empty subset of 1..7")
    if not 0 <= cfg.daily_hour <= 23:
        raise ValueError("v3.daily_hour must be in [0, 23]")
    if not 0 <= cfg.daily_minute <= 59:
        raise ValueError("v3.daily_minute must be in [0, 59]")
    if not 65536 <= cfg.tool_result_max_bytes <= 8388608:
        raise ValueError("v3.tool_result_max_bytes must be in [65536, 8388608]")
    if not 1 <= cfg.rotation_cooldown_sessions <= 20:
        raise ValueError("v3.rotation_cooldown_sessions must be in [1, 20]")
    if not 0 < cfg.rotation_min_fill <= 1:
        raise ValueError("v3.rotation_min_fill must be in (0, 1]")
    if not 1 <= cfg.rotation_fee_trades <= 200:
        raise ValueError("v3.rotation_fee_trades must be in [1, 200]")
    horizons = cfg.rotation_horizons
    if (
        not isinstance(horizons, (list, tuple))
        or not 1 <= len(horizons) <= 5
        or any(type(days) is not int or not 1 <= days <= 60 for days in horizons)
        or any(later <= earlier for earlier, later in zip(horizons, horizons[1:]))
    ):
        raise ValueError("v3.rotation_horizons must be 1-5 ascending integers in [1, 60]")
    for name in ("min_turnover", "fee_commission_rate", "fee_commission_min", "fee_stamp_rate", "fee_transfer_rate"):
        if getattr(cfg, name) < 0:
            raise ValueError(f"v3.{name} must be >= 0")
    if (
        not isinstance(cfg.tech_growth, (list, tuple))
        or any(not isinstance(item, str) or not item.strip() for item in cfg.tech_growth)
    ):
        raise ValueError("v3.tech_growth must be a list of non-empty strings")
    if cfg.universe_stale_days < 1:
        raise ValueError("v3.universe_stale_days must be a positive integer")
    if cfg.calendar_warn_days < 1:
        raise ValueError("v3.calendar_warn_days must be a positive integer")
    return replace(
        cfg,
        tech_growth=tuple(item.strip() for item in cfg.tech_growth),
        sector_etfs=tuple(str(etf).strip().upper() for etf in cfg.sector_etfs),
        daily_weekdays=tuple(cfg.daily_weekdays),
        rotation_horizons=tuple(cfg.rotation_horizons),
    )


def _us_briefs_dir(cfg: AssistantConfig) -> Path:
    if cfg.v3.briefs_dir:
        return Path(cfg.v3.briefs_dir)
    base = os.environ.get("INVESTMENT_ASSISTANT_RUNTIME_BASE")
    if base:
        return Path(base) / "briefs"
    return Path(".local/v3/briefs")


def briefs_dir(cfg: AssistantConfig) -> Path:
    """Where the v3 daily brief lands: cfg.v3.briefs_dir, else $INVESTMENT_ASSISTANT_RUNTIME_BASE/briefs,
    else the repo-local .local/v3/briefs. Outside the US, a sub-directory named after the market code."""
    us = _us_briefs_dir(cfg)
    code = market.current().code
    return us if code == "us" else us / code


def runtime_base_dir(cfg: AssistantConfig) -> Path:
    """The base of all runtime files (parent of the US briefs directory); the same for every market."""
    return _us_briefs_dir(cfg).parent


def _normalize_forms(raw: Any) -> list[str]:
    if not isinstance(raw, list):
        raise ValueError("filings.forms must be a list")
    forms = [str(item).strip().upper() for item in raw if str(item).strip()]
    if not forms:
        raise ValueError("filings.forms must not be empty")
    return forms
