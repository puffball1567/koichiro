#!/usr/bin/env python3
"""Runs one suite, with a single koichiro for all its runs of --safety.

Usage:  python3 tests/run_suite.py SERVER SUITE

SERVER is the test binary of the Go package in the root of the repository (`go test -c`), which answers
for one run after another. The suite does not know: its calls of subprocess.run with nothing but a
project to check go to the server, and every other call starts the program as before. A suite can
also be started by itself; then each run is a process."""
import json
import os
from pathlib import Path
import runpy
import subprocess
import sys

repo = Path(__file__).resolve().parent.parent
binary = str((repo / 'koichiro').resolve())
server_path, suite = sys.argv[1:]
server = None
start = subprocess.run


def run(args, **options):
    global server
    plain = (args[0] == binary and len(args) == 3 and args[1] == '--format=json' and args[2].startswith('--safety=')
             and {'cwd': repo, **options} == {'cwd': repo, 'text': True, 'capture_output': True})
    if not plain:
        return start(args, **options)
    if server is None:
        server = subprocess.Popen([server_path], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True,
                                  encoding='utf-8', cwd=repo, env=dict(os.environ, KOICHIRO_TEST_AS_SERVER='1'))
    server.stdin.write(json.dumps(args[1:]) + '\n')
    server.stdin.flush()
    answer = server.stdout.readline()
    if not answer:
        raise RuntimeError(f'koichiro stopped with status {server.wait()} on {args[2]}')
    answer = json.loads(answer)
    return subprocess.CompletedProcess(args, answer['status'], answer['out'], answer['err'])


subprocess.run = run
sys.argv = [suite]
try:
    runpy.run_path(suite, run_name='__main__')
finally:
    if server:
        server.stdin.close()
        server.wait()
