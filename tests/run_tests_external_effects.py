#!/usr/bin/env python3
"""Network traffic, other processes, files and output as effects a profile can forbid."""
import argparse
import copy
import json
from pathlib import Path
import subprocess
import tempfile

repo = Path(__file__).resolve().parent.parent
parser = argparse.ArgumentParser()
parser.add_argument('--koichiro', default=str(repo / 'koichiro'))
binary = str(Path(parser.parse_args().koichiro).resolve())
fixture = str(repo / 'tests/c/t356_external_effects.c')
count = 0
with tempfile.TemporaryDirectory(prefix='external-effects-', dir=repo / 'tmp') as temporary:
    work = Path(temporary)

    def run(name, function, forbid, status, codes=(), contracts=None, chain=None, message=None,
            source=fixture, exit_code=None, target=None):
        global count
        config = {'schemaVersion': 1, 'kind': 'project', 'id': 'test.external',
                  'sources': [str(source)], 'profiles': {'closed': {'forbid': list(forbid)}},
                  'checks': [{'file': str(fixture) if source == fixture else str(work / 'unit.src'),
                              'function': function, 'profile': 'closed'}]}
        if target:
            config['clangArgs'] = ['--target=' + target]
        if contracts:
            (work / 'api.json').write_text(json.dumps(contracts))
            config['contracts'] = ['api.json']
            config['acceptedAssumptions'] = sorted({f['assumption'] for f in contracts['functions']})
        (work / 'project.json').write_text(json.dumps(config))
        proc = subprocess.run([binary, '--format=json', '--safety=' + str(work / 'project.json')],
                              text=True, capture_output=True, cwd=repo)
        report = json.loads(proc.stdout)
        expected = (0 if status in ('verified', 'conditional') else 1) if exit_code is None else exit_code
        assert proc.returncode == expected, (name, proc.returncode, proc.stdout, proc.stderr)
        assert report['status'] == status, (name, report)
        found = {f['code'] for f in report['findings']}
        assert found == set(codes), (name, found)
        if chain:
            assert any(f.get('callChain') == chain for f in report['findings']), (name, report)
        if message:
            assert any(message in f['message'] for f in report['findings']), (name, report)
        if expected != 2:
            assert 'source-external-effects.c.v1' in report['capabilities'], name
        count += 1
        print('PASS', name)
        return report

    every = ['network', 'process', 'file_write', 'output']
    bad, open_ = 'violation', 'unverified'
    run('nothing outside the program', 'computes', every, 'verified')
    run('socket two calls away', 'talks', ['network'], bad, ['FORBIDDEN_EFFECT'])
    run('socket does not write files', 'talks', ['file_write', 'output', 'process'], 'verified')
    run('command', 'runs_command', ['process'], bad, ['FORBIDDEN_EFFECT'])
    run('a command may do anything else', 'runs_command', ['network'], open_, ['UNSETTLED_EFFECT'],
        message='the program it starts')
    run('unlink', 'deletes', ['file_write'], bad, ['FORBIDDEN_EFFECT'])
    run('printf is output', 'prints', ['output'], bad, ['FORBIDDEN_EFFECT'])
    run('printf is not a file', 'prints', ['network', 'process', 'file_write'], 'verified')
    run('fprintf to stderr is output', 'reports', ['output'], bad, ['FORBIDDEN_EFFECT'])
    run('fprintf to stderr is not a file', 'reports', ['file_write', 'network'], 'verified')

    run('the standard streams of Windows', 'reports_on_windows', ['output'], bad, ['FORBIDDEN_EFFECT'])
    run('... are no files', 'reports_on_windows', ['file_write', 'network'], 'verified')
    for target in ['x86_64-pc-windows-msvc', 'arm64-apple-macosx', 'x86_64-unknown-linux-gnu', 'armv7-none-eabi']:
        run('for ' + target, 'computes', every, 'verified', target=target)

    # what a call does can be in its arguments
    run('fopen for reading', 'reads_file', every, 'verified')
    for name in ['writes_file', 'updates_file']:
        run('fopen: ' + name, name, ['file_write'], bad, ['FORBIDDEN_EFFECT'])
    run('fopen with a mode that is not constant', 'opens_either', ['file_write'], open_,
        ['UNSETTLED_EFFECT'], message='mode is not a constant')
    run('open for reading', 'opens_for_reading', every, 'verified')
    run('open for writing', 'opens_for_writing', ['file_write'], bad, ['FORBIDDEN_EFFECT'])
    for name in ['opens_with', 'opens_with_local']:
        run('open with flags that are not constant: ' + name, name, ['file_write'], open_,
            ['UNSETTLED_EFFECT'], message='flags are not a constant')
    run('write to standard output', 'writes_standard', ['output'], bad, ['FORBIDDEN_EFFECT'])
    run('write to standard output is no file', 'writes_standard', ['file_write', 'network'], 'verified')
    run('write to an unknown descriptor', 'writes_to', ['network'], open_, ['UNSETTLED_EFFECT'])
    run('two calls of one function that differ in an argument', 'both_ways', ['file_write'], bad,
        ['FORBIDDEN_EFFECT'])

    # a function without a body: its contract has to speak about these effects
    run('no contract', 'pokes', ['network'], open_, ['MISSING_EFFECT_CONTRACT'])
    api = {'schemaVersion': 1, 'kind': 'contracts', 'id': 'test.board', 'version': '1',
           'functions': [{'symbol': 'c:@F@device_poke', 'effects': [], 'assumption': 'board'}]}
    run('contract from before these effects', 'pokes', ['network'], open_, ['UNSTATED_EFFECT'],
        contracts=api)
    stated = dict(api, effectVocabulary=2)
    run('contract that excludes them', 'pokes', every, 'conditional', contracts=stated)
    talking = copy.deepcopy(stated)
    talking['functions'][0]['effects'] = ['network']
    run('contract that names one', 'pokes', ['network'], bad, ['FORBIDDEN_EFFECT'], contracts=talking)
    run('effect named without the vocabulary', 'pokes', ['network'], open_, ['SAFETY_INPUT_ERROR'],
        contracts=dict(talking, effectVocabulary=1), exit_code=2, message='effectVocabulary')
    settled = {'schemaVersion': 1, 'kind': 'contracts', 'id': 'test.fd', 'version': '1',
               'effectVocabulary': 2,
               'functions': [{'symbol': 'c:@F@write', 'effects': ['file_write'], 'assumption': 'fd'}]}
    run('contract settles an open call', 'writes_to', ['network'], 'conditional', contracts=settled)
    lying = copy.deepcopy(settled)
    lying['functions'] = [{'symbol': 'c:@F@socket', 'effects': [], 'assumption': 'none'}]
    run('a contract cannot take a known effect away', 'talks', ['network'], bad,
        ['FORBIDDEN_EFFECT'], contracts=lying)
    body = copy.deepcopy(stated)
    body['functions'] = [{'symbol': 'c:@F@deletes', 'effects': [], 'assumption': 'pure'}]
    run('contract against the body', 'computes', every, bad,
        ['CONTRACT_EFFECT_MISMATCH', 'CONTRACT_BODY_UNVERIFIED'],
        contracts=body)

    # the same from a described unit that calls into the library
    import hashlib
    unit = work / 'unit.src'
    unit.write_text('load: opens a file\n')
    described = work / 'unit.koir.json'

    def describe(constants):
        call = {'symbol': 'c:@F@fopen', 'name': 'fopen', 'line': 1}
        if constants is not None:
            call['constantArguments'] = constants
        described.write_text(json.dumps({'schemaVersion': 0, 'functions': [], 'effects': {
            'inputs': [{'path': 'unit.src', 'sha1': hashlib.sha1(unit.read_bytes()).hexdigest()}],
            'functions': [{'symbol': 'example:load', 'name': 'load', 'file': 'unit.src',
                           'first': 1, 'last': 1, 'calls': [call]}]}}))

    describe([{'position': 1, 'string': 'r'}])
    run('described: reading', 'load', ['file_write'], 'verified', source=described)
    describe([{'position': 1, 'string': 'w'}])
    run('described: writing', 'load', ['file_write'], bad, ['FORBIDDEN_EFFECT'], source=described)
    describe(None)
    run('described: mode not given', 'load', ['file_write'], open_, ['UNSETTLED_EFFECT'],
        source=described)
    describe([{'position': 1, 'string': 'r', 'integer': 1}])
    run('described: two kinds of constant', 'load', ['file_write'], open_, ['SAFETY_INPUT_ERROR'],
        source=described, exit_code=2)

print(f'{count}/{count} external-effect checks passed')
