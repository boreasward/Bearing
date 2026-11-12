import pytest

from investment_assistant.core import market
from investment_assistant.data import identity
from investment_assistant.toolsurface import validation


def test_us_identity_unchanged():
    assert identity.stock_id("aapl") == "US:stock:AAPL"
    with pytest.raises(ValueError, match="Invalid US stock ticker"):  # US message unchanged; the plan's "Non-US" branch is unreachable
        identity.stock_id("600089.SH")


@pytest.mark.parametrize("raw, expected", [
    ("600089", "600089.SH"), ("600089.sh", "600089.SH"), ("000001", "000001.SZ"), (" 002594 ", "002594.SZ"),
    ("605117", "605117.SH"), ("003816.SZ", "003816.SZ"),
])
def test_cn_normalize_accepts_main_board(raw, expected):
    with market.use("cn"):
        assert market.normalize_ticker(raw) == expected
        assert identity.stock_id(raw) == f"CN:stock:{expected}"
        assert validation.normalize_ticker(raw) == expected


@pytest.mark.parametrize("raw, text", [
    ("688981", "科创板不在范围内"), ("689009", "科创板不在范围内"), ("300750", "创业板不在范围内"),
    ("301236", "创业板不在范围内"), ("830799", "北交所不在范围内"), ("430047", "北交所不在范围内"),
    ("920002", "北交所不在范围内"), ("510300", "不是 A 股主板代码"), ("600089.SZ", "不是 A 股主板代码"),
])
def test_cn_normalize_rejects_other_boards(raw, text):
    with market.use("cn"), pytest.raises(ValueError, match=text):
        market.normalize_ticker(raw)


def test_cross_market_and_malformed_tickers_rejected():
    with market.use("cn"):
        for raw in ("AAPL", "６０００８９", "600 089", "60008", "6000890", "", None, 600089):
            with pytest.raises(ValueError):
                market.normalize_ticker(raw)
            with pytest.raises(ValueError):
                identity.stock_id(raw)
    for raw in ("600089", "600089.SH", "000001.SZ"):
        with pytest.raises(ValueError):
            market.normalize_ticker(raw)


def test_us_normalize_matches_validation_rules():
    assert market.normalize_ticker(" brk.b ") == "BRK.B"
    assert validation.normalize_ticker("aapl") == "AAPL"
    for raw in ("", "1ABC", "AAPL$", "A" * 11, None, 5):
        with pytest.raises(ValueError, match="invalid_ticker"):
            market.normalize_ticker(raw)
        with pytest.raises(ValueError, match="invalid_ticker"):
            validation.normalize_ticker(raw)


def test_cn_rejection_texts_carry_invalid_ticker_code():
    with market.use("cn"), pytest.raises(ValueError, match="^invalid_ticker: 科创板不在范围内"):
        market.normalize_ticker("688981")
