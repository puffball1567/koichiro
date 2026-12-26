#!/usr/bin/env python3
"""Runs the suites that check the built koichiro from outside: --safety, the examples and the agent
skill. Build koichiro and koichiro-c in the root of the repository first."""
import os
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import subprocess
import sys

repo = Path(__file__).resolve().parent.parent
(repo / 'tmp').mkdir(exist_ok=True)  # the suites write their scratch files there
suites = sorted((repo / 'tests').glob('run_tests_*.py')) + [repo / 'demo/verify_safety_three_state.py']


def run(suite):
    return subprocess.run([sys.executable, str(suite)], cwd=repo, capture_output=True, text=True)


failed = 0
with ThreadPoolExecutor(int(os.environ.get('KOICHIRO_JOBS', os.cpu_count() or 1))) as pool:
    for suite, done in zip(suites, pool.map(run, suites)):
        print('PASS' if done.returncode == 0 else 'FAIL', suite.relative_to(repo))
        if done.returncode != 0:
            failed += 1
            print(done.stdout[-3000:], done.stderr[-3000:], sep='\n')
print(f'{len(suites) - failed}/{len(suites)} suites passed')
sys.exit(1 if failed else 0)
