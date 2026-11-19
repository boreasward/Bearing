"""toolsurface.validation: ticker normalization, brief/chat scope."""

import pytest

from investment_assistant.toolsurface.validation import TICKER_RE, in_scope, normalize_ticker


def test_normalize_ticker():
    assert normalize_ticker(" aapl ") == "AAPL" and normalize_ticker("BRK.B") == "BRK.B"
    for bad in ("", "AA PL", "1ABC", "TOOLONGTICKER", None, 123):
        with pytest.raises(ValueError, match="invalid_ticker"):
            normalize_ticker(bad)


def test_ticker_re_matches_the_shapes_the_tool_accepts():
    assert TICKER_RE.match("AAPL") and TICKER_RE.match("BRK.B") and TICKER_RE.match("BF-B")
    assert not TICKER_RE.match("aapl") and not TICKER_RE.match("A PL") and not TICKER_RE.match("1A")


def test_in_scope():
    assert in_scope("brief", "AAPL", ["AAPL"]) and not in_scope("brief", "MSFT", ["AAPL"])
    assert not in_scope("brief", "AAPL", []) and in_scope("chat", "MSFT", [])
