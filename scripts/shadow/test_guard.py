"""The shadow scripts only ever run against a throwaway database."""

import pytest

from scripts.shadow.guard import require_disposable


@pytest.mark.parametrize('url', [
    'postgresql://test@127.0.0.1:55433/p3_cmp_py',
    'postgres://test@localhost:55433/p3_shadow_py?sslmode=disable',
    'postgresql://test@127.0.0.1:55433/workbench_test_p3',
    'postgresql://test@127.0.0.1:55433/p5_sd_py',
    'postgresql://test@127.0.0.1:55433/workbench_test_p5',
])
def test_accepted(url):
    assert require_disposable(url) == url


@pytest.mark.parametrize('url', [
    None, '', 'host=127.0.0.1 port=55433 dbname=p3_x',
    'postgresql://test@127.0.0.1:5432/p3_x', 'postgresql://test@db.example.com:55433/p3_x',
    'postgresql://test@127.0.0.1:55433/investment_assistant', 'postgresql://test@127.0.0.1:55433/p3_X',
    'postgresql://test@127.0.0.1:55433/p3_x?host=db.example.com',
    'postgresql://test@127.0.0.1:55433,db.example.com:5432/p3_x',
])
def test_refused(url):
    with pytest.raises(SystemExit):
        require_disposable(url)
