#!/usr/bin/env python3
"""Scaling: functions with many branch joins and many forward gotos must be analysed in bounded
memory and time. Each case runs under a time limit and, where the system can set one, an
address-space limit, so a regression to exponential growth fails here instead of exhausting
the machine. Inputs are analysis-only C."""
import argparse
from pathlib import Path
import subprocess
import sys

repo = Path(__file__).resolve().parent.parent
parser = argparse.ArgumentParser()
parser.add_argument('--koichiro', default=str(repo / 'koichiro'))
binary = str(Path(parser.parse_args().koichiro).resolve())
LIMIT = 2 * 1024 ** 3          # bytes of address space for one analysis
count = 0


# Linux limits the address space of a process; macOS does not enforce the limit and Windows
# has no such call, so there the time limit alone bounds a run.
limited = None
if sys.platform.startswith('linux'):
    import resource

    def limited():
        resource.setrlimit(resource.RLIMIT_AS, (LIMIT, LIMIT))


for name in ['many_joins.c']:
    p = subprocess.run([binary, str(repo / 'tests/scaling' / name)], capture_output=True, text=True,
                       cwd=repo, timeout=120, preexec_fn=limited)
    # 0: clean, 1: findings (the goto into blocks is refused as UNSTRUCTURED_GOTO); never a crash
    assert p.returncode in (0, 1), (name, p.returncode, p.stderr[-500:])
    assert 'out of memory' not in p.stderr.lower(), (name, p.stderr[-500:])
    assert 'UNSTRUCTURED_GOTO' in p.stdout, (name, p.stdout[-500:])
    count += 1
    print('PASS', name)

import json


def findings_of(name):
    p = subprocess.run([binary, '--format=json', str(repo / 'tests/scaling' / name)], capture_output=True,
                       text=True, cwd=repo, timeout=120, preexec_fn=limited)
    return json.loads(p.stdout)['findings']


# Handing objects on from variable to variable is correct, and the length of the chain does not matter.
found = findings_of('hand_on_chain.c')
assert not found, found
count += 1
print('PASS hand_on_chain.c')

# A loop whose analysis does not converge within its iteration limit is refused, never judged
# from an incomplete view; one that converges is not.
findings = findings_of('spread_chain.c')
source = (repo / 'tests/scaling/spread_chain.c').read_text().splitlines()
long_start = next(i + 1 for i, line in enumerate(source) if line.startswith('int spread_20('))
short = {f['code'] for f in findings if f['line'] < long_start}
long = {f['code'] for f in findings if f['line'] >= long_start}
assert 'LOOP_FIXPOINT_LIMIT' not in short and 'DOUBLE_FREE' in short, (short, long)
assert 'LOOP_FIXPOINT_LIMIT' in long, (short, long)
count += 1
print('PASS spread_chain.c')

print(count, 'scaling checks passed')
