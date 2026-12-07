from scripts.contracts import export_adapter_cases


def test_export_writes_the_committed_files(tmp_path):
    families = sorted(export_adapter_cases.FAMILIES)
    export_adapter_cases.export(tmp_path)
    for family in families:
        produced = sorted(p.name for p in (tmp_path / family).glob('*.json'))
        committed = export_adapter_cases.TARGET / family
        assert produced == sorted(p.name for p in committed.glob('*.json')), family
        changed = [n for n in produced if (tmp_path / family / n).read_text() != (committed / n).read_text()]
        assert changed == [], family


def test_the_split_eve_case_refetches_the_older_range():
    case = next(c for c in export_adapter_cases.bars_cases() if c['case'] == 'bars.split_eve_rebases_older_bars')
    assert [bar['date'].isoformat() for bar in case['output']['bars']] == [
        '2026-11-16', '2026-11-17', '2026-11-18', '2026-11-19', '2026-11-20']
