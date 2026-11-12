"""Cninfo source: announcement query (POST) and the earnings-schedule backup, on hand-written minimal fixtures.

Field names are assumptions about the vendor responses; go-live step R3 compares them with real ones. No network."""
import json
from datetime import date
from pathlib import Path
from types import SimpleNamespace

import pytest

from investment_assistant.data.fetch_policy import FetchError, Fetched
from investment_assistant.data.sources import cn_cninfo as cninfo

FIX = Path(__file__).parent / "fixtures" / "cn"


def _fixture():
    return json.loads((FIX / "cninfo_announcements.json").read_text(encoding="utf-8"))


class Post:
    """A fake POST transport: ``(url, data=..., headers=..., target=...)`` -> bytes or Fetched."""

    def __init__(self, respond):
        self.respond = respond
        self.calls = []

    def __call__(self, url, *, data=None, headers=None, target, **_):
        self.calls.append({"url": url, "data": dict(data or {}), "headers": headers, "target": target})
        return self.respond(dict(data or {}))


def _bytes(obj):
    return json.dumps(obj, ensure_ascii=False).encode()


def test_announcement_entries_carry_pdf_link_and_stable_key():
    post = Post(lambda data: Fetched(_bytes(_fixture())))
    rows = cninfo.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12), fetch=post)
    assert [r["ann_key"] for r in rows] == ["1224000003", "1224000002", "1224000001"]
    first = rows[0]
    assert first == {"ticker": "600089.SH", "ann_key": "1224000003", "title": "特变电工股份有限公司2026年第三季度报告",
                     "category": "第三季度报告", "announced_on": date(2026, 10, 29), "source": "cninfo",
                     "url": "http://static.cninfo.com.cn/finalpage/2026-10-29/1224000003.PDF"}
    assert rows[1]["category"] is None                 # the vendor gave no type name: no category invented
    assert rows[2]["url"] is None                       # no attachment: no link invented
    assert rows[1]["announced_on"] == date(2026, 10, 20)    # the millisecond epoch is read in Shanghai time


def test_the_query_names_the_stock_exchange_organisation_and_the_date_window():
    post = Post(lambda data: _bytes(_fixture()))
    cninfo.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12), fetch=post)
    call = post.calls[0]
    assert call["url"].startswith("http") and "cninfo.com.cn" in call["url"] and call["target"] == "announcements:600089.SH"
    assert call["data"]["stock"] == "600089,gssh0600089" and call["data"]["column"] == "sse"
    assert call["data"]["seDate"] == "2026-07-01~2026-11-12" and call["data"]["pageNum"] == 1
    post = Post(lambda data: _bytes(_fixture()))
    cninfo.fetch_announcements("000001.SZ", since=date(2026, 7, 1), until=date(2026, 11, 12), fetch=post)
    assert post.calls[0]["data"]["stock"] == "000001,gssz0000001" and post.calls[0]["data"]["column"] == "szse"


def test_announcements_follow_has_more_across_pages():
    def page(data):
        number = int(data["pageNum"])
        item = {"announcementId": f"id{number}", "announcementTitle": f"t{number}", "announcementTime": 1761667200000,
                "adjunctUrl": f"finalpage/2026-10-29/id{number}.PDF", "announcementTypeName": None}
        return _bytes({"announcements": [item], "hasMore": number < 3})

    post = Post(page)
    rows = cninfo.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12), fetch=post)
    assert [r["ann_key"] for r in rows] == ["id1", "id2", "id3"] and len(post.calls) == 3


def test_no_announcements_is_an_empty_list_not_a_failure():
    post = Post(lambda data: _bytes({"announcements": None, "hasMore": False, "totalAnnouncement": 0}))
    assert cninfo.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12), fetch=post) == []


@pytest.mark.parametrize("body", [b"", b"<html>x</html>", b'{"unexpected": 1}'])
def test_garbage_payload_is_a_parse_failure(body):
    with pytest.raises(FetchError) as exc:
        cninfo.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12),
                                   fetch=Post(lambda data: body))
    assert exc.value.kind == "parse"


def test_a_failure_of_the_transport_passes_through():
    def boom(data):
        raise FetchError("HTTP 429", kind="http_429", status=429, attempts=[{"n": 1}])

    with pytest.raises(FetchError) as exc:
        cninfo.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12), fetch=Post(boom))
    assert exc.value.kind == "http_429"


def test_earnings_schedule_backup_has_the_same_shape_and_main_board_only():
    rows = [{"SECCODE": "600089", "F001D": "2026-10-25"}, {"SECCODE": "688001", "F001D": "2026-10-26"},
            {"SECCODE": "000001", "F001D": "2026-10-24"}, {"SECCODE": "002594", "F001D": None}]
    post = Post(lambda data: _bytes({"prbookinfos": rows, "hasMore": False}))
    got = cninfo.fetch_earnings_schedule(date(2026, 9, 30), fetch=post)
    assert got == {"600089.SH": date(2026, 10, 25), "000001.SZ": date(2026, 10, 24)}
    assert post.calls[0]["data"]["sectionTime"] == "2026-09-30"


def test_earnings_schedule_backup_pages_until_it_is_done():
    def page(data):
        number = int(data["pageNum"])
        return _bytes({"prbookinfos": [{"SECCODE": f"60008{number}", "F001D": "2026-10-2%d" % number}],
                       "hasMore": number < 2})

    post = Post(page)
    got = cninfo.fetch_earnings_schedule(date(2026, 9, 30), fetch=post)
    assert got == {"600081.SH": date(2026, 10, 21), "600082.SH": date(2026, 10, 22)}


def test_earnings_schedule_backup_garbage_is_a_parse_failure():
    with pytest.raises(FetchError) as exc:
        cninfo.fetch_earnings_schedule(date(2026, 9, 30), fetch=Post(lambda data: b"nope"))
    assert exc.value.kind == "parse"


class _FakeSession:
    def __init__(self, status, body=b"{}"):
        self.status, self.body, self.sent, self.closed = status, body, [], False

    def post(self, url, data=None, headers=None):
        self.sent.append((url, data))
        return SimpleNamespace(status_code=self.status, content=self.body, headers={})

    def close(self):
        self.closed = True


def test_default_post_goes_through_the_fetch_policy_and_closes_the_session(monkeypatch):
    session = _FakeSession(200, b'{"announcements": [], "hasMore": false}')
    monkeypatch.setattr(cninfo.fetch_policy, "policy_session", lambda policy: session)
    monkeypatch.setattr(cninfo.time, "sleep", lambda s: None)
    assert cninfo.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12)) == []
    assert session.closed and session.sent[0][0] == cninfo.ANNOUNCEMENT_URL


def test_default_post_fails_at_once_on_a_4xx(monkeypatch):
    session = _FakeSession(403)
    monkeypatch.setattr(cninfo.fetch_policy, "policy_session", lambda policy: session)
    monkeypatch.setattr(cninfo.time, "sleep", lambda s: None)
    with pytest.raises(FetchError) as exc:
        cninfo.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12))
    assert exc.value.kind == "http_4xx" and len(session.sent) == 1 and session.closed


def test_announcements_that_never_stop_having_more_are_a_failure_not_a_truncation():
    def page(data):
        item = {"announcementId": f"id{data['pageNum']}", "announcementTitle": "t", "announcementTime": 1761667200000,
                "adjunctUrl": None, "announcementTypeName": None}
        return _bytes({"announcements": [item], "hasMore": True})

    post = Post(page)
    with pytest.raises(FetchError) as exc:
        cninfo.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12), fetch=post)
    assert exc.value.kind == "parse" and len(post.calls) == cninfo.ANNOUNCEMENT_MAX_PAGES


def test_earnings_schedule_backup_past_its_page_cap_is_a_failure():
    post = Post(lambda data: _bytes({"prbookinfos": [{"SECCODE": "600089", "F001D": "2026-10-25"}], "hasMore": True}))
    with pytest.raises(FetchError) as exc:
        cninfo.fetch_earnings_schedule(date(2026, 9, 30), fetch=post)
    assert exc.value.kind == "parse" and len(post.calls) == cninfo.SCHEDULE_MAX_PAGES
