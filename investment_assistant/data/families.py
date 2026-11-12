"""Data-menu catalog and coverage projections of the authoritative adapters."""
import investment_assistant.core.market as market
from investment_assistant.data.registry import ADAPTERS, adapters_for, get as get
from investment_assistant.data.fetch_status import classify as classify
from investment_assistant.data.adapters import universe

EVIDENCE = '这里只展示采集事实。所有规则都未经验证（Phase 0 Gate HOLD）：数据完整不代表信号有效。'
FAMILIES = ADAPTERS
RECORDED = tuple(adapter.id for adapter in ADAPTERS)
COVERAGE_NOTES = {adapter.id: adapter.coverage_note for adapter in ADAPTERS}      # the three names above are the US values


def recorded() -> tuple[str, ...]:
    """The family ids of the current market."""
    return tuple(adapter.id for adapter in adapters_for(market.current().code))


def coverage_notes() -> dict[str, str]:
    return {adapter.id: adapter.coverage_note for adapter in adapters_for(market.current().code)}


def lagging(family_id, latest, *, session):
    return get(family_id).lagging(latest, session)


def coverage(family_id, targets, latest, *, session, universe_members=None):
    """FRED's observed coverage is independent of staleness; universe counts members."""
    adapter = get(family_id)
    lagged = [target for target in targets if adapter.lagging(latest.get(target), session)]
    if family_id == 'universe':
        key = market.current().universe
        members = 0
        if latest.get(key) is not None and key in targets:
            members = len(universe_members if universe_members is not None else _universe_tickers())
        return {'targets': members, 'covered': members, 'lagging': lagged}
    covered = (sum(latest.get(target) is not None for target in targets) if family_id in ('fred', 'macro')
               else len(targets) - len(lagged))
    return {'targets': len(targets), 'covered': covered, 'lagging': lagged}


def _universe_tickers():
    if market.current().code == 'us':
        return universe.load().tickers
    import importlib

    # A-share snapshot members; resolved through sys.modules so a stand-in module is honoured however it was imported.
    return importlib.import_module('investment_assistant.data.universes').load_members().tickers
