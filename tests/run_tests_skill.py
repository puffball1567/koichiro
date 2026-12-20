#!/usr/bin/env python3
"""The agent skill against koichiro itself: its examples are checked, and every annotation and
every finding code koichiro has is in its references."""
import argparse
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile

repo = Path(__file__).resolve().parent.parent
parser = argparse.ArgumentParser()
parser.add_argument('--koichiro', default=str(repo / 'koichiro'))
binary = str(Path(parser.parse_args().koichiro).resolve())
skill = repo / 'integrations/agent/koichiro'
count = 0


def passed(name):
    global count
    count += 1
    print('PASS', name)


read = lambda path: path.read_text(encoding='utf-8')
main = read(skill / 'SKILL.md')
front = re.match(r'---\n(.*?)\n---\n', main, re.S).group(1)
assert re.search(r'^name: koichiro$', front, re.M), front
description = re.sub(r'\s+', ' ', front.split('description: >')[1]).strip()
assert 0 < len(description) <= 1024, len(description)
assert main.count('\n') <= 200, 'SKILL.md is read whole each time: keep details in references/'
passed('front matter and size')

pages = [skill / 'SKILL.md', *sorted((skill / 'references').glob('*.md'))]
for page in pages:
    for link in re.findall(r'\]\(([^)#]+)\)', read(page)):
        if not link.startswith('http'):
            assert (page.parent / link).exists(), (page.name, link)
for page in pages[1:]:
    assert 'references/' + page.name in main, page.name + ' is not listed in SKILL.md'
passed('links')

with tempfile.TemporaryDirectory(prefix='skill-', dir=repo / 'tmp') as work:
    for page in pages:
        for n, (want, code) in enumerate(re.findall(r'```c check: ([^\n]+)\n(.*?)```', read(page), re.S)):
            path = Path(work) / f'{page.stem}_{n}.c'
            path.write_text(code, encoding='utf-8')
            proc = subprocess.run([binary, '--format=json', str(path)], text=True, capture_output=True)
            found = sorted({f['code'] for f in json.loads(proc.stdout)['findings']
                            if f['severity'] != 'advisory'})
            assert found == ([] if want == 'clean' else sorted(want.split())), (page.name, n, found)
            passed(f'example {n + 1} of {page.name}: {want}')

sources = {name: read(repo / 'src' / name) for name in
           ['analyze.nim', 'analyze_locks.nim', 'analyze_counts.nim', 'safety_check.nim',
            'protocol_check.nim']}
# every quoted word that reads as a finding code; the second set is the engine's own tags
issue = r'"([A-Z]+(?:_[A-Z]+)+|LEAK)"'
internal = {'NO_DESTRUCTOR', 'NO_DESTRUCTOR_INIT', 'CTOR_ELSEWHERE'}
findings, safety = read(skill / 'references/findings.md'), read(skill / 'references/safety-findings.md')
for names, page, where in [(['analyze.nim', 'analyze_locks.nim', 'analyze_counts.nim'], 'findings.md', findings),
                           (['safety_check.nim', 'protocol_check.nim'], 'safety-findings.md', safety)]:
    codes = set().union(*(re.findall(issue, sources[n]) for n in names)) - internal
    assert len(codes) > 60, (page, len(codes))
    covered = lambda c: ('`' + c + '`' in where or page == 'safety-findings.md' and
                         (re.match(r'(UNKNOWN|UNSUPPORTED|UNRESOLVED|UNMODELED)_', c) or
                          re.search(r'(_ANALYSIS_LIMIT|_ARGUMENT_MISMATCH)$', c)))
    missing = sorted(c for c in codes if not covered(c))
    assert not missing, (page, missing)
    passed(f'{len(codes)} finding codes in {page}')

spelled = set(re.findall(r'of "(@[a-z_]+)"', read(repo / 'src/cfront_annotations.nim')))
for plugin in (repo / 'src/annotations').glob('*.nim'):
    spelled |= set(re.findall(r'register\w+\("(@[a-z_]+)"', read(plugin)))
annotations = read(skill / 'references/annotations.md') + read(skill / 'references/safety.md')
missing = sorted(a for a in spelled - {'@kenbi'} if not re.search(re.escape(a) + r'\b', annotations))
assert len(spelled) > 40 and not missing, missing
passed(f'{len(spelled)} annotations')

subprocess.run([sys.executable, str(repo / 'demo/gen_skill_references.py'), '--check'], check=True)
print(f'{count}/{count} skill checks passed')
