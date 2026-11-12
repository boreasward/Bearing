"""A-share short names: the store, text decoration, refresh and the quote source parser (no network)."""
import json
from datetime import date
from pathlib import Path

import pytest

from investment_assistant.data.cn import names, net
from investment_assistant.data.cn.names import NamesStore
from investment_assistant.data.fetch_policy import FetchError, Fetched
from investment_assistant.data.sources import cn_quote

QUOTE = Path(__file__).parent / "fixtures" / "cn" / "quote.txt"


def test_decorate_adds_the_short_name_once(tmp_path):
    store = NamesStore(tmp_path / "n.json"); store.update({"600089.SH": "特变电工"})
    text = "- 600089.SH：止损已触及；000001.SZ 无简称"
    once = names.decorate(text, store=store)
    assert once == "- 600089.SH 特变电工：止损已触及；000001.SZ 无简称"
    assert names.decorate(once, store=store) == once


def test_decorate_handles_repeats_neighbours_and_non_tickers(tmp_path):
    store = NamesStore(tmp_path / "n.json")
    store.update({"600089.SH": "特变电工", "000001.SZ": "平安银行"})
    text = "600089.SH 与 000001.SZ、600089.SH；价格 1600089.SH 不是代码；2026-11-12；SPY"
    done = names.decorate(text, store=store)
    assert done == "600089.SH 特变电工 与 000001.SZ 平安银行、600089.SH 特变电工；价格 1600089.SH 不是代码；2026-11-12；SPY"
    assert names.decorate("", store=store) == "" and names.decorate("无代码", store=store) == "无代码"
    # a ticker followed by another company's name still gets its own
    assert names.decorate("600089.SH 平安银行", store=store) == "600089.SH 特变电工 平安银行"


def test_ticker_label_without_a_name_is_the_ticker(tmp_path):
    store = NamesStore(tmp_path / "n.json")
    assert names.ticker_label("600089.SH", store=store) == "600089.SH"
    store.update({"600089.SH": "特变电工"})
    assert names.ticker_label("600089.SH", store=store) == "600089.SH 特变电工"
    assert names.ticker_label("000001.SZ", store=store) == "000001.SZ"


def test_refresh_only_asks_for_missing_names_and_reports_what_it_found(tmp_path):
    store = NamesStore(tmp_path / "n.json")
    store.update({"600089.SH": "特变电工"})
    asked = []

    def fetch(tickers):
        asked.append(list(tickers))
        return {"000001.SZ": "平安银行", "600089.SH": "不该覆盖", "999999.SH": "没人问过"}

    report = names.refresh(["600089.SH", "000001.SZ", "600519.SH", "000001.SZ"], fetch=fetch, store=store)
    assert asked == [["000001.SZ", "600519.SH"]]
    assert report == {"requested": 2, "found": 1, "missing": ["600519.SH"]}
    assert store.get("000001.SZ") == "平安银行" and store.get("600089.SH") == "特变电工" and store.get("999999.SH") is None
    # everything known: the source is not asked at all
    assert names.refresh(["600089.SH", "000001.SZ"], fetch=lambda t: pytest.fail("no call expected"), store=store) \
        == {"requested": 0, "found": 0, "missing": []}


def test_refresh_propagates_a_fetch_error_and_writes_nothing(tmp_path):
    store = NamesStore(tmp_path / "n.json")

    def fetch(tickers):
        raise FetchError("down", kind="network")

    with pytest.raises(FetchError):
        names.refresh(["600089.SH"], fetch=fetch, store=store)
    assert not (tmp_path / "n.json").exists()


def test_parse_quotes_decodes_gbk_and_maps_exchange_suffix():        # sh600089 → 600089.SH
    text = net.decode(QUOTE.read_bytes(), "gbk")
    assert cn_quote.parse_quotes(text) == {"600089.SH": "特变电工", "000001.SZ": "平安银行"}
    assert cn_quote.parse_quotes("") == {} and cn_quote.parse_quotes('v_sh600089="";') == {}


def test_fetch_names_batches_sixty_codes_per_request():
    tickers = [f"600{i:03d}.SH" for i in range(1, 62)] + ["000001.SZ"]          # 62 codes
    urls = []

    def fetch(url, **kwargs):
        urls.append((url, kwargs["target"]))
        body = url.split("q=")[1].split(",")
        text = "".join(f'v_{code}="1~名{code[2:]}~{code[2:]}~1.0";\n' for code in body)
        return Fetched(text.encode("gbk"), [{"n": 1, "kind": None, "status": 200, "elapsed_ms": 1}], 1)

    found = cn_quote.fetch_names(tickers, fetch=fetch)
    assert [len(u.split("q=")[1].split(",")) for u, _ in urls] == [60, 2]
    assert urls[0][0].startswith("https://qt.gtimg.cn/q=sh600001,sh600002")
    assert urls[1][0].endswith("sh600061,sz000001")
    assert len(found) == 62 and found["000001.SZ"] == "名000001" and found["600061.SH"] == "名600061"
    assert cn_quote.fetch_names([], fetch=lambda *a, **k: pytest.fail("no request")) == {}


def test_fetch_names_ignores_unknown_codes_and_rejects_undecodable_text():
    ok = cn_quote.fetch_names(["600089.SH", "600000.SH"], fetch=lambda url, **kw: Fetched(QUOTE.read_bytes()))
    assert ok == {"600089.SH": "特变电工"}                    # 000001.SZ is in the answer but was not asked for; 600000.SH has no quote line
    with pytest.raises(FetchError) as exc:
        cn_quote.fetch_names(["600089.SH"], fetch=lambda url, **kw: Fetched("特变".encode("utf-16")))
    assert exc.value.kind == "parse"


def test_names_store_survives_a_corrupt_file(tmp_path):
    path = tmp_path / "n.json"
    path.write_text("{truncated", encoding="utf-8")
    store = NamesStore(path)
    assert store.get("600089.SH") is None and names.ticker_label("600089.SH", store=store) == "600089.SH"
    assert names.decorate("600089.SH", store=store) == "600089.SH"
    store.update({"600089.SH": "特变电工"})                    # and the next write repairs it
    assert json.loads(path.read_text(encoding="utf-8")) == {"600089.SH": "特变电工"}
    path.write_text('["not", "a", "mapping"]', encoding="utf-8")
    assert NamesStore(path).get("600089.SH") is None


def test_names_store_merges_updates_atomically(tmp_path):
    store = NamesStore(tmp_path / "sub" / "n.json")
    store.update({"600089.SH": "特变电工"})
    store.update({"000001.SZ": "平安银行", "600089.SH": "特变电工"})
    store.update({"600519.SH": ""})                         # blank names are ignored
    assert NamesStore(tmp_path / "sub" / "n.json").all() == {"000001.SZ": "平安银行", "600089.SH": "特变电工"}
    assert [p.name for p in (tmp_path / "sub").iterdir()] == ["n.json"]      # no temp file left behind


def test_decorate_needs_a_boundary_after_the_code(tmp_path):
    store = NamesStore(tmp_path / "n.json"); store.update({"600089.SH": "特变电工"})
    for text in ("600089.SHX", "600089.SH2", "x600089.SHy", "1600089.SH"):
        assert names.decorate(text, store=store) == text
    assert names.decorate("600089.SH.", store=store) == "600089.SH 特变电工."
    assert names.decorate("(600089.SH)", store=store) == "(600089.SH 特变电工)"


def test_decorate_treats_a_name_stuck_to_the_code_as_decorated(tmp_path):
    store = NamesStore(tmp_path / "n.json"); store.update({"600089.SH": "特变电工"})
    for text in ("600089.SH特变电工 止损", "600089.SH 特变电工 止损"):
        assert names.decorate(text, store=store) == text
        assert names.decorate(names.decorate(text, store=store), store=store) == text
    other = "600089.SH平安银行"                        # another name stuck to it is not this company's name
    assert names.decorate(other, store=store) == "600089.SH 特变电工平安银行"
