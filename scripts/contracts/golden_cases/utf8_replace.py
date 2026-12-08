"""Golden cases of ``bytes.decode("utf-8", errors="replace")``, which filing analysis applies to the stored documents:
one U+FFFD stands for each maximal invalid subpart, not for each byte."""

from __future__ import annotations

SOURCE = 'investment_assistant.data.sec.extraction.analyze_files (bytes.decode("utf-8", errors="replace"))'

VALUES = {
    'valid': 'Revenue 营收 😀'.encode(),
    'truncated_sequence': b'a\xe4\xb8b',
    'truncated_at_the_end': b'a\xf0\x9f\x98',
    'lone_continuation': b'a\x80\xbfb',
    'overlong_two': b'\xc0\xaf',
    'overlong_three': b'\xe0\x80\xaf',
    'overlong_four': b'\xf0\x80\x80\xaf',
    'surrogate': b'\xed\xa0\x80',
    'past_the_last_code_point': b'\xf4\x90\x80\x80',
    'never_a_lead': b'\xf5\xfe\xff',
    'lead_after_lead': b'\xe4\xe4\xb8\xad',
    'windows_1252': b'Company\x92s \x93best\x94 \x96 \xa320',
}


def cases() -> list[dict]:
    return [{'source': SOURCE, 'case': f'decode.{name}', 'input': value.hex(),
             'output': value.decode('utf-8', errors='replace')} for name, value in VALUES.items()]
