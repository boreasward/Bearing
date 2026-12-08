"""Golden cases of the tree lxml's HTML parser builds, which filing analysis locates its quotes in: which start tags
close which open elements, which end tags are ignored, and where what follows ``</body>`` and ``</html>`` goes."""

from __future__ import annotations

from lxml import html

SOURCE = 'investment_assistant.data.sec.extraction (lxml.html.fromstring with an HTMLParser)'

#: elements whose content is read as elements; void and raw text elements cannot hold the second tag of the probe
CONTAINERS = ('a abbr acronym address applet article aside audio b bdi bdo big blink blockquote button canvas caption '
              'center cite code colgroup data datalist dd del details dfn dialog dir div dl dt em fieldset figcaption '
              'figure font footer form frameset h1 h2 h3 h4 h5 h6 header i ins kbd label layer legend li listing main '
              'map mark marquee menu meter multicol nav nobr noscript object ol optgroup option output p pre progress '
              'q rp rt ruby s samp section select small span strike strong sub summary sup table tbody td template '
              'tfoot th thead time tr tt u ul var video').split()
STARTS = sorted(set(CONTAINERS) | set(('area base basefont br col embed frame hr iframe img input isindex link meta '
                                       'noembed noframes param plaintext script source style textarea title track wbr '
                                       'xmp').split()))

DOCUMENTS = {
    'bold_closed_by_paragraph': '<html><body><b>文本<p>段落</p></b></body></html>',
    'italic_closed_by_center': '<html><body><i>x<center>y</center></i></body></html>',
    'nested_inline_closed_in_turn': '<html><body><div><b><i><font><p>x</p></font></i></b></div></body></html>',
    'span_holds_a_paragraph': '<html><body><div><span>a<p>b</p>c</span>d</div></body></html>',
    'only_the_innermost_is_asked': '<html><body><table><tr><td><b>a<tr><td>b</table></body></html>',
    'inline_end_tag_across_a_div': '<html><body><div><b>a<div>b</b>c</div>d</div></body></html>',
    'div_end_tag_inside_a_cell': '<html><body><div><table><tr><td>a</div>b</td></tr></table>c</div></body></html>',
    'stray_end_tags': '<html><body><div>a</p>b</br>c</div></div></body></html>',
    'text_and_tags_after_body': '<html><body><p>in</p></body>after<div>more</div></html>',
    'body_closes_the_cell': '<html><body><table><tr><td></body>x</td></tr></table></html>',
    'second_body': '<html><body>a</body><body>b</body></html>',
    'end_of_body_before_body': '<html><head></head></body>x</html>',
    'everything_after_html_is_lost': '<html><body><div>a</div></body>  \n</html>trailing<p>tail</p>',
    'html_closes_the_div': '<html><body><div>a</html>b</body>',
}


def _tree(markup: str):
    return html.fromstring(markup.encode('utf-8'), parser=html.HTMLParser(encoding='utf-8'))


def _elements(markup: str) -> list[list[str]]:
    root = _tree(markup)
    tree = root.getroottree()
    # a document that went on after </html> has its root numbered; the root is the same one
    return [[tree.getpath(e).replace('/html[1]', '/html'), e.text_content()]
            for e in root.iter() if isinstance(e.tag, str)]


def _closed_by(open_name: str) -> list[str]:
    closing = []
    for name in STARTS:
        root = _tree(f'<html><body><zz><{open_name}>a<{name}>b</body></html>')
        found = [e for e in root.iter(name)]
        if found and found[-1].getparent().tag != open_name:
            closing.append(name)
    return closing


def cases() -> list[dict]:
    documents = [{'source': SOURCE, 'case': f'parse.{name}', 'input': markup, 'output': _elements(markup)}
                 for name, markup in DOCUMENTS.items()]
    closes = {'source': SOURCE, 'case': 'closes.every_pair', 'input': {'containers': CONTAINERS, 'starts': STARTS},
              'output': {name: _closed_by(name) for name in CONTAINERS}}
    return [*documents, closes]
