"""Pure conversion of A-share statements (cumulative within a year) to US-shaped single-quarter observation rows."""
import json
from decimal import Decimal

from investment_assistant.data.cn import financials

D = Decimal
NOTICE = {"03-31": "04-28", "06-30": "08-28", "09-30": "10-29", "12-31": "04-28"}
TYPE = {"03-31": "一季报", "06-30": "中报", "09-30": "三季报", "12-31": "年报"}


def _entries(by_date):
    out = []
    for day, values in by_date.items():
        month_day = day[5:]
        year = int(day[:4]) + (1 if month_day == "12-31" else 0)
        out.append({"report_date": day, "notice_date": f"{year}-{NOTICE[month_day]}", "report_type": TYPE[month_day], **values})
    return out


def _statements(income=None, balance=None, cashflow=None):
    return {"income": _entries(income or {}), "balance": _entries(balance or {}), "cashflow": _entries(cashflow or {}),
            "source_url": "https://example.test/statements", "source_hash": "h" * 64}


def _by_end(rows, metric):
    return {r["payload"]["end"]: r["payload"] for r in rows if r["payload"]["metric"] == metric}


def test_cumulative_income_is_split_into_single_quarters():
    stm = _statements(income={"2026-03-31": {"revenue": "100"}, "2026-06-30": {"revenue": "230"},
                              "2026-09-30": {"revenue": "390"}})
    rows = {(r["payload"]["end"], r["payload"]["metric"]): r["payload"]
            for r in financials.statements_to_rows(stm, ticker="600089.SH")}
    assert [(rows[(e, "revenue")]["start"], rows[(e, "revenue")]["value"])
            for e in ("2026-03-31", "2026-06-30", "2026-09-30")] == [
        ("2026-01-01", D("100")), ("2026-04-01", D("130")), ("2026-07-01", D("160"))]
    assert all(rows[(e, "revenue")]["period_kind"] == "duration" and rows[(e, "revenue")]["unit"] == "CNY"
               for e in ("2026-03-31", "2026-06-30", "2026-09-30"))


def test_missing_prior_cumulative_drops_the_quarter_instead_of_inventing_it():
    stm = _statements(income={"2026-03-31": {"revenue": "100"}, "2026-09-30": {"revenue": "390"}})      # no half-year
    ends = {r["payload"]["end"] for r in financials.statements_to_rows(stm, ticker="600089.SH")
            if r["payload"]["metric"] == "revenue"}
    assert ends == {"2026-03-31"}                                       # Q3 needs the half-year cumulative; without it, no Q3


def test_fourth_quarter_is_year_minus_nine_months():
    stm = _statements(income={"2026-03-31": {"revenue": "100"}, "2026-06-30": {"revenue": "230"},
                              "2026-09-30": {"revenue": "390"}, "2026-12-31": {"revenue": "540"}})
    q4 = _by_end(financials.statements_to_rows(stm, ticker="600089.SH"), "revenue")["2026-12-31"]
    assert (q4["start"], q4["end"], q4["value"], q4["form"]) == ("2026-10-01", "2026-12-31", D("150"), "年报")


def test_each_metric_is_split_on_its_own_and_cash_flow_is_cumulative_too():
    stm = _statements(
        income={"2026-03-31": {"revenue": "100", "net_income": "12"}, "2026-06-30": {"revenue": "230"}},
        cashflow={"2026-03-31": {"operating_cash_flow": "40", "investing_cash_flow": "-25", "financing_cash_flow": "5"},
                  "2026-06-30": {"operating_cash_flow": "70", "investing_cash_flow": "-40", "financing_cash_flow": "-10"}})
    rows = financials.statements_to_rows(stm, ticker="600089.SH")
    assert set(_by_end(rows, "net_income")) == {"2026-03-31"}                    # no half-year net income: no Q2
    assert _by_end(rows, "operating_cash_flow")["2026-06-30"]["value"] == D("30")
    assert _by_end(rows, "investing_cash_flow")["2026-06-30"]["value"] == D("-15")
    assert _by_end(rows, "financing_cash_flow")["2026-06-30"]["value"] == D("-15")
    assert _by_end(rows, "operating_cash_flow")["2026-03-31"]["period_kind"] == "duration"


def test_balance_sheet_rows_are_instants_and_missing_debt_lines_say_so():
    rows = financials.statements_to_rows(_statements(balance={"2026-09-30": {"assets": "1000"}}), ticker="600089.SH")
    debt = [r["payload"] for r in rows if r["payload"]["metric"] == "long_term_debt"]
    assert debt == [{**debt[0], "value": None, "period_kind": "instant", "note": "数据源的资产负债表没有这一项"}] \
        and debt[0]["start"] is None
    bonds = [r["payload"] for r in rows if r["payload"]["metric"] == "bonds_payable"]
    assert len(bonds) == 1 and bonds[0]["value"] is None and bonds[0]["end"] == "2026-09-30"
    assets = _by_end(rows, "assets")["2026-09-30"]
    assert assets["value"] == D("1000") and assets["period_kind"] == "instant" and assets["start"] is None
    assert not [r for r in rows if r["payload"]["metric"] in ("cash", "liabilities", "equity_parent")]   # only the two debt lines


def test_payload_has_the_us_shape_and_is_json_ready():
    stm = _statements(income={"2026-03-31": {"revenue": "100.5", "net_income_parent": "11"}},
                      balance={"2026-03-31": {"equity_parent": "350", "long_term_debt": "20"}})
    rows = financials.statements_to_rows(stm, ticker="600089.SH")
    revenue = _by_end(rows, "revenue")["2026-03-31"]
    assert set(revenue) == {"metric", "value", "unit", "basis", "start", "end", "period_kind", "form", "accession",
                            "filed", "concept", "label", "note"}
    assert revenue["value"] == 100.5 and revenue["accession"] is None and revenue["concept"] is None
    assert revenue["basis"] == "cn:consolidated" and _by_end(rows, "net_income_parent")["2026-03-31"]["basis"] == "cn:parent"
    assert _by_end(rows, "equity_parent")["2026-03-31"]["basis"] == "cn:parent"
    assert revenue["label"] == "营业收入" and revenue["note"] is None
    assert _by_end(rows, "long_term_debt")["2026-03-31"]["value"] == D("20")
    json.dumps(rows, allow_nan=False)                     # what store_observation_rows will do with it


def test_disclosed_at_is_the_notice_date_and_natural_keys_are_unique():
    stm = _statements(income={"2026-03-31": {"revenue": "100", "net_income": "12"}, "2026-06-30": {"revenue": "230"},
                              "2026-09-30": {"revenue": "390"}, "2026-12-31": {"revenue": "540"}},
                      balance={"2026-06-30": {"assets": "900"}, "2026-09-30": {"assets": "1000"}})
    rows = financials.statements_to_rows(stm, ticker="600089.SH")
    assert len({r["natural_key"] for r in rows}) == len(rows)
    revenue = {r["payload"]["end"]: r for r in rows if r["payload"]["metric"] == "revenue"}
    assert [(e, revenue[e]["disclosed_at"], revenue[e]["payload"]["filed"], revenue[e]["payload"]["form"])
            for e in sorted(revenue)] == [
        ("2026-03-31", "2026-04-28", "2026-04-28", "一季报"),
        ("2026-06-30", "2026-08-28", "2026-08-28", "半年报"),
        ("2026-09-30", "2026-10-29", "2026-10-29", "三季报"),
        ("2026-12-31", "2027-04-28", "2027-04-28", "年报")]
    assert all(r["source_url"] == "https://example.test/statements" and r["source_hash"] == "h" * 64 for r in rows)
    assert all(set(r) == {"natural_key", "payload", "disclosed_at", "source_url", "source_hash"} for r in rows)


def test_a_period_without_a_notice_date_has_no_row():
    stm = _statements(income={"2026-03-31": {"revenue": "100"}})
    stm["income"][0]["notice_date"] = None
    assert financials.statements_to_rows(stm, ticker="600089.SH") == []


def test_rebuilding_the_same_statements_gives_the_same_rows():
    stm = _statements(income={"2026-03-31": {"revenue": "100"}, "2026-06-30": {"revenue": "230"}})
    assert financials.statements_to_rows(stm, ticker="600089.SH") == financials.statements_to_rows(stm, ticker="600089.SH")


def test_a_backup_that_covers_few_metrics_can_ask_for_empty_rows_with_its_own_note():
    stm = _statements(income={"2026-03-31": {"revenue": "100"}, "2026-06-30": {"revenue": "230"}},
                      balance={"2026-03-31": {}}, cashflow={"2026-03-31": {}})
    rows = financials.statements_to_rows(stm, ticker="600089.SH", missing_note="baostock 没有这一项")
    by_metric = {(r["payload"]["metric"], r["payload"]["end"]): r["payload"] for r in rows}
    assert by_metric[("revenue", "2026-06-30")]["value"] == D("130")
    for metric in ("operating_income", "net_income", "net_income_parent"):
        assert by_metric[(metric, "2026-03-31")]["value"] is None and by_metric[(metric, "2026-03-31")]["note"] == "baostock 没有这一项"
        assert by_metric[(metric, "2026-03-31")]["period_kind"] == "duration"
        assert by_metric[(metric, "2026-03-31")]["start"] == "2026-01-01"
    for metric in ("operating_cash_flow", "assets", "equity_parent", "cash"):
        assert by_metric[(metric, "2026-03-31")]["value"] is None and by_metric[(metric, "2026-03-31")]["note"] == "baostock 没有这一项"
    assert by_metric[("long_term_debt", "2026-03-31")]["note"] == "baostock 没有这一项"
    assert by_metric[("assets", "2026-03-31")]["start"] is None


def test_a_restated_report_date_uses_the_entry_with_the_latest_notice_date_in_either_order():
    first = {"report_date": "2026-03-31", "notice_date": "2026-04-28", "report_type": "一季报", "revenue": "100"}
    restated = {**first, "notice_date": "2026-06-10", "revenue": "105"}
    for entries in ([first, restated], [restated, first]):
        stm = {"income": entries, "balance": [], "cashflow": [], "source_url": "u", "source_hash": "h"}
        rows = [r for r in financials.statements_to_rows(stm, ticker="600089.SH") if r["payload"]["metric"] == "revenue"]
        assert [(r["payload"]["value"], r["payload"]["filed"], r["disclosed_at"]) for r in rows] == [
            (105, "2026-06-10", "2026-06-10")]
