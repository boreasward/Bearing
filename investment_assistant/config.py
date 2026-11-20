from __future__ import annotations

import json
import os
from dataclasses import dataclass, field, replace
from datetime import date
from pathlib import Path
from typing import Any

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


@dataclass(frozen=True)
class WorkbenchConfig:
    """Position-sizing parameters of a trade plan (``execution/plan_levels``)."""

    risk_pct: float = 0.01
    single_cap: float = 0.25
    total_cap: float = 0.8


@dataclass(frozen=True)
class V3Config:
    """v3 agent-first phase parameters (v3 spec §15.6); the v3.1 keys follow the v3.1 design §14
    the v3.2 keys the v3.2 design §12 and the v3.5 keys the v3.5 design §5. Fixed values are the spec's, verbatim.
    A config file may still carry keys removed in v3.5: loading ignores any key this class does not have."""

    collect_workers: int = 6
    sec_workers: int = 3
    min_group: int = 3
    valid_sessions: int = 5
    brief_budget_minutes: int = 20
    chat_turn_seconds: int = 300
    retro_min_sample: int = 10
    daily_weekdays: tuple[int, ...] = (2, 3, 4, 5, 6)
    daily_hour: int = 11
    daily_minute: int = 30
    tool_result_max_bytes: int = 524288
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
    watch_cap: int = 30
    signal_horizons: tuple[int, ...] = (5, 10, 20)
    signal_min_sample: int = 10
    signals: dict[str, Any] = field(default_factory=dict)  # overrides of the SignalParams fields


@dataclass(frozen=True)
class BacktestConfig:
    """v3.6 historical backtest parameters (v3.6 design §5). Fixed values are the spec's, verbatim; dates are
    ``YYYY-MM-DD`` strings. The signal parameters are ``v3.signals`` and the validity window ``v3.valid_sessions``."""

    start: str = "2016-01-01"  # signals count from the first session after this day
    fetch_start: str = "2014-07-01"  # where the daily bars are fetched from
    hold_cap: int = 252  # most sessions a filled trade is held
    slippage: float = 0.0005  # taken off the fill price of the buy and of each sell
    min_sample: int = 30  # finished fills a group needs before it shows a win rate
    control_per_year: int = 4  # control days drawn per ticker per calendar year
    control_stop_atr: float = 2.0  # control stop, in ATRs under the close
    control_seed: int = 20261120  # seed of the control sampling
    max_fetch_failure: float = 0.10  # the share of the pool that may fail to fetch
    stale_days: int = 90  # calendar days after which a rerun is suggested


@dataclass(frozen=True)
class AssistantConfig:
    filings: FilingsConfig = field(default_factory=FilingsConfig)
    sec_monitor: SecMonitorConfig = field(default_factory=SecMonitorConfig)
    notify: NotifyConfig = field(default_factory=NotifyConfig)
    workbench: WorkbenchConfig = field(default_factory=WorkbenchConfig)
    v3: V3Config = field(default_factory=V3Config)
    backtest: BacktestConfig = field(default_factory=BacktestConfig)


def load_config(path: str | Path | None = None) -> AssistantConfig:
    """Load investment assistant config with runtime-safe defaults."""
    config_path = _resolve_config_path(path)
    data: dict[str, Any] = {}
    if config_path and config_path.exists():
        data = json.loads(config_path.read_text(encoding="utf-8"))
    return _config_from_dict(data)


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
    if "backtest" in data and isinstance(data["backtest"], dict):
        cfg = replace(cfg, backtest=_validate_backtest(_dataclass_from_dict(data["backtest"], cfg.backtest)))
    return cfg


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
    if not 1 <= cfg.collect_workers <= 6:
        raise ValueError("v3.collect_workers must be in [1, 6]")
    if not 1 <= cfg.sec_workers <= 4:
        raise ValueError("v3.sec_workers must be in [1, 4]")
    if cfg.min_group < 2:
        raise ValueError("v3.min_group must be >= 2")
    if not 1 <= cfg.valid_sessions <= 20:
        raise ValueError("v3.valid_sessions must be in [1, 20]")
    if not 1 <= cfg.brief_budget_minutes <= 120:
        raise ValueError("v3.brief_budget_minutes must be in [1, 120]")
    if not 30 <= cfg.chat_turn_seconds <= 1800:
        raise ValueError("v3.chat_turn_seconds must be in [30, 1800]")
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
    if not 1 <= cfg.watch_cap <= 200:
        raise ValueError("v3.watch_cap must be in [1, 200]")
    signal_horizons = cfg.signal_horizons
    if (
        not isinstance(signal_horizons, (list, tuple))
        or not signal_horizons
        or any(type(days) is not int or days not in (5, 10, 20) for days in signal_horizons)
        or any(later <= earlier for earlier, later in zip(signal_horizons, signal_horizons[1:]))
    ):
        raise ValueError("v3.signal_horizons must be a non-empty ascending subset of (5, 10, 20)")
    if not 1 <= cfg.signal_min_sample <= 100:
        raise ValueError("v3.signal_min_sample must be in [1, 100]")
    if not isinstance(cfg.signals, dict):
        raise ValueError("v3.signals must be an object of SignalParams overrides")
    return replace(
        cfg,
        signal_horizons=tuple(cfg.signal_horizons),
        signals=dict(cfg.signals),
        sector_etfs=tuple(str(etf).strip().upper() for etf in cfg.sector_etfs),
        daily_weekdays=tuple(cfg.daily_weekdays),
    )


def _validate_backtest(cfg: BacktestConfig) -> BacktestConfig:
    days = {}
    for name in ("start", "fetch_start"):
        try:
            days[name] = date.fromisoformat(str(getattr(cfg, name)))
        except ValueError:
            raise ValueError(f"backtest.{name} must be a YYYY-MM-DD date") from None
    if (days["start"] - days["fetch_start"]).days < 480:
        raise ValueError("backtest.start must be at least 480 days after backtest.fetch_start (320 bars of room)")
    for name in ("hold_cap", "min_sample", "control_per_year"):
        if getattr(cfg, name) < 1:
            raise ValueError(f"backtest.{name} must be a positive integer")
    if not cfg.control_stop_atr > 0:
        raise ValueError("backtest.control_stop_atr must be greater than 0")
    if cfg.stale_days < 1:
        raise ValueError("backtest.stale_days must be a positive integer")
    if not 0 <= cfg.slippage <= 0.01:
        raise ValueError("backtest.slippage must be in [0, 0.01]")
    if not 0 < cfg.max_fetch_failure <= 0.5:
        raise ValueError("backtest.max_fetch_failure must be in (0, 0.5]")
    return replace(cfg, start=str(cfg.start), fetch_start=str(cfg.fetch_start))


def briefs_dir(cfg: AssistantConfig) -> Path:
    """Where the v3 daily brief lands: cfg.v3.briefs_dir, else $INVESTMENT_ASSISTANT_RUNTIME_BASE/briefs,
    else the repo-local .local/v3/briefs."""
    if cfg.v3.briefs_dir:
        return Path(cfg.v3.briefs_dir)
    base = os.environ.get("INVESTMENT_ASSISTANT_RUNTIME_BASE")
    if base:
        return Path(base) / "briefs"
    return Path(".local/v3/briefs")


def _normalize_forms(raw: Any) -> list[str]:
    if not isinstance(raw, list):
        raise ValueError("filings.forms must be a list")
    forms = [str(item).strip().upper() for item in raw if str(item).strip()]
    if not forms:
        raise ValueError("filings.forms must not be empty")
    return forms
