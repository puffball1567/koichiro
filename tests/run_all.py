#!/usr/bin/env python3
"""Runs the suites that check the built koichiro from outside: --safety, the examples and the agent
skill. Build koichiro and koichiro-c in the root of the repository first.

Most runs are answered by a test binary that is built here from the same sources and stays, see
run_suite.py. With --processes every run starts koichiro anew, which takes several times as long."""
import os
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import subprocess
import sys

repo = Path(__file__).resolve().parent.parent
(repo / 'tmp').mkdir(exist_ok=True)  # the suites write their scratch files there
suites = sorted((repo / 'tests').glob('run_tests_*.py')) + [repo / 'demo/verify_safety_three_state.py']
runner = []
if '--processes' not in sys.argv[1:]:
    # beside koichiro-c, which it needs
    server = repo / ('koichiro-tests.exe' if os.name == 'nt' else 'koichiro-tests')
    subprocess.run(['go', 'test', '-c', '-o', str(server), '.'], cwd=repo, check=True)
    runner = [str(repo / 'tests/run_suite.py'), str(server)]


def run(suite):
    # the examples of the configured checks are always runs of the program itself
    through = runner if suite.parent == repo / 'tests' else []
    return subprocess.run([sys.executable, *through, str(suite)], cwd=repo, capture_output=True, text=True)


failed = 0
with ThreadPoolExecutor(int(os.environ.get('KOICHIRO_JOBS', os.cpu_count() or 1))) as pool:
    for suite, done in zip(suites, pool.map(run, suites)):
        print('PASS' if done.returncode == 0 else 'FAIL', suite.relative_to(repo))
        for line in done.stdout.splitlines():
            if line.startswith('SKIP'):
                print('    ' + line)
        if done.returncode != 0:
            failed += 1
            print(done.stdout[-3000:], done.stderr[-3000:], sep='\n')
print(f'{len(suites) - failed}/{len(suites)} suites passed')
sys.exit(1 if failed else 0)
