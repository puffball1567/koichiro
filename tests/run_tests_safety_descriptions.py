#!/usr/bin/env python3
"""A unit described in the interchange format stands among a project's sources.

The configured checks read facts, not source text: a description that carries the facts of a
unit written in another language is checked with the C translation units it calls into."""
import argparse
import copy
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile

repo = Path(__file__).resolve().parent.parent
parser = argparse.ArgumentParser()
parser.add_argument('--koichiro', default=str(repo / 'koichiro'))
binary = str(Path(parser.parse_args().koichiro).resolve())
fixture = str(repo / 'tests/c/t236_configured_effects.c')
count = 0
with tempfile.TemporaryDirectory(prefix='safety-described-', dir=repo / 'tmp') as temporary:
    work = Path(temporary)
    # The unit the description is about. Its text is never read by koichiro; the description
    # names it as the input its facts were taken from, with the digest it had then.
    worker = work / 'worker.src'
    worker.write_text('handler: calls helper\nisr: calls allocates\nposter: calls post\n')
    described = work / 'worker.koir.json'

    def description(**changes):
        doc = {
            'schemaVersion': 0, 'language': 'example', 'functions': [],
            'effects': {
                'inputs': [{'path': 'worker.src',
                            'sha1': hashlib.sha1(worker.read_bytes()).hexdigest()}],
                'functions': [
                    {'symbol': 'example:worker.handler', 'name': 'handler', 'file': 'worker.src',
                     'first': 1, 'last': 1, 'external': True,
                     'calls': [{'symbol': 'c:@F@helper', 'name': 'helper', 'line': 1}]},
                    {'symbol': 'example:worker.isr', 'name': 'isr', 'file': 'worker.src',
                     'first': 2, 'last': 2, 'external': True,
                     'calls': [{'symbol': 'c:@F@allocates', 'name': 'allocates', 'line': 2}]},
                    {'symbol': 'example:worker.poster', 'name': 'poster', 'file': 'worker.src',
                     'first': 3, 'last': 3, 'external': True,
                     'calls': [{'symbol': 'example:runtime.post', 'name': 'post', 'line': 3}]},
                ],
            },
        }
        doc.update(changes)
        return doc

    contracts = {
        'schemaVersion': 1, 'kind': 'contracts', 'id': 'test.api', 'version': '1',
        'functions': [{'symbol': 'c:@F@free', 'effects': [], 'assumption': 'libc.free'}],
    }
    contract_path = work / 'api.json'
    contract_path.write_text(json.dumps(contracts))
    base = {
        'schemaVersion': 1, 'kind': 'project', 'id': 'test.described',
        'sources': [fixture, str(described)], 'contracts': [str(contract_path)],
        'profiles': {'irq': {'forbid': ['heap_allocate', 'block', 'wait']}},
        'checks': [{'file': str(worker), 'function': 'handler', 'profile': 'irq'}],
        'acceptedAssumptions': ['libc.free'],
    }

    def run(name, config, exit_code, status=None, codes=(), doc=None, message=None):
        global count
        described.write_text(doc if isinstance(doc, str) else json.dumps(doc or description()))
        path = work / 'project.json'
        path.write_text(json.dumps(config))
        result = subprocess.run([binary, '--format=json', '--safety=' + str(path)],
                                text=True, capture_output=True, cwd=repo)
        assert result.returncode == exit_code, (name, result.returncode, result.stdout, result.stderr)
        output = json.loads(result.stdout)
        if status:
            assert output['status'] == status, (name, output)
        found = {f['code'] for f in output['findings']}
        assert set(codes) <= found, (name, found)
        if message:
            assert any(message in f['message'] for f in output['findings']), (name, output)
        assert output['accepted'] == (exit_code == 0), (name, output)
        count += 1
        print('PASS', name)
        return output

    def root(name):
        config = copy.deepcopy(base)
        config['checks'][0]['function'] = name
        return config

    # a described function whose callee, defined in C, has none of the forbidden effects
    report = run('described caller of a pure C function', base, 0, 'verified')
    assert report['obligations'][0]['symbol'] == 'example:worker.handler'
    paths = {x['path'] for x in report['inputs']}
    assert str(described) in paths and str(worker) in paths and fixture in paths

    # the forbidden effect is two calls away, in C: described -> allocates -> malloc
    report = run('forbidden effect reached through C', root('isr'), 1, 'violation',
                 ['FORBIDDEN_EFFECT'])
    finding = next(f for f in report['findings'] if f['code'] == 'FORBIDDEN_EFFECT')
    assert finding['callChain'] == ['example:worker.isr', 'c:@F@allocates', 'c:@F@malloc']

    # a callee nothing defines and no contract covers is not assumed to be harmless
    report = run('callee with no definition and no contract', root('poster'), 1, 'unverified')
    assert report['findings'], report

    # …until a contract states its effects
    with_post = copy.deepcopy(contracts)
    with_post['functions'].append({'symbol': 'example:runtime.post', 'effects': [],
                                   'assumption': 'runtime.post'})
    contract_path.write_text(json.dumps(with_post))
    config = root('poster')
    config['acceptedAssumptions'].append('runtime.post')
    run('callee covered by a contract', config, 0, 'conditional')
    with_post['functions'][-1]['effects'] = ['block']
    contract_path.write_text(json.dumps(with_post))
    run('contracted callee has a forbidden effect', config, 1, 'violation', ['FORBIDDEN_EFFECT'])
    contract_path.write_text(json.dumps(contracts))

    # the description is bound to the text it was taken from
    stale = description()
    worker.write_text(worker.read_text() + 'isr: also calls wait\n')
    run('source changed after the description was written', base, 2, 'unverified',
        ['SAFETY_INPUT_ERROR'], doc=stale, message='differs from current contents')
    worker.write_text('handler: calls helper\nisr: calls allocates\nposter: calls post\n')

    # refused inputs
    no_facts = description()
    del no_facts['effects']
    run('description without effect facts', base, 2, 'unverified', ['SAFETY_INPUT_ERROR'],
        doc=no_facts, message='carries no effect facts')
    unknown = description()
    unknown['effects']['functions'][0]['purity'] = 'pure'
    run('unknown member is refused', base, 2, 'unverified', ['SAFETY_INPUT_ERROR'],
        doc=unknown, message="unknown member 'purity'")
    no_input = description()
    no_input['effects']['inputs'] = []
    run('facts taken from no file', base, 2, 'unverified', ['SAFETY_INPUT_ERROR'],
        doc=no_input, message="'inputs' must name at least one file")
    anonymous = description()
    del anonymous['effects']['functions'][0]['calls'][0]['symbol']
    run('direct call without a callee', base, 2, 'unverified', ['SAFETY_INPUT_ERROR'],
        doc=anonymous, message="names its callee with 'symbol'")
    newer = description(schemaVersion=1)
    run('newer schema version', base, 2, 'unverified', ['SAFETY_INPUT_ERROR'],
        doc=newer, message='schemaVersion 1 is not supported')

    # THE ORDER OF OPERATIONS: a described function drives a resource whose operations it reaches
    # directly and through a function defined in C
    driver = work / 'driver.c'
    driver.write_text('''struct device { int x; };
void device_init(struct device *d);
void device_start(struct device *d);
void device_finish(struct device *d);
void begin(struct device *d) { device_start(d); }
void cycle(struct device *d) { device_init(d); device_start(d); device_finish(d); }
''')
    (work / 'device.json').write_text(json.dumps(
        {'schemaVersion': 1, 'kind': 'protocols', 'id': 'test.device', 'version': '1',
         'machines': [{'id': 'device', 'states': ['new', 'ready', 'busy'], 'initial': 'new',
                       'terminal': ['new', 'ready'],
                       'operations': [{'symbol': 'c:@F@device_' + op, 'argument': 1,
                                       'from': [before], 'to': after}
                                      for op, before, after in [('init', 'new', 'ready'),
                                                                ('start', 'ready', 'busy'),
                                                                ('finish', 'busy', 'ready')]]}]}))
    (work / 'device_api.json').write_text(json.dumps(
        {'schemaVersion': 1, 'kind': 'contracts', 'id': 'test.device.api', 'version': '1',
         'functions': [{'symbol': 'c:@F@device_' + op, 'effects': [], 'assumption': 'device.model'}
                       for op in ['init', 'start', 'finish']]}))
    device_project = {
        'schemaVersion': 1, 'kind': 'project', 'id': 'test.order',
        'sources': [str(driver), str(described)], 'contracts': ['device_api.json'],
        'protocols': ['device.json'], 'profiles': {'driver': {'protocols': ['device']}},
        'checks': [{'file': str(worker), 'function': 'handler', 'profile': 'driver'}],
        'acceptedAssumptions': ['device.model']}

    def call(name, line):
        return {'kind': 'call', 'line': line, 'symbol': 'c:@F@' + name, 'site': line, 'void': True,
                'returnsInt': False, 'returnsPointer': False,
                'arguments': [{'kind': 'address', 'symbol': 'd'}],
                'argumentValues': [{'kind': 'unknown'}]}

    def ordered(*statements):
        doc = description()
        function = doc['effects']['functions'][0]
        names = [s['symbol'] for s in statements if s.get('kind') == 'call']
        function['calls'] = [{'symbol': s, 'name': s[5:], 'line': 1} for s in names]
        function['order'] = {'parameters': [], 'body': {'kind': 'scope', 'line': 1, 'children': [
            {'kind': 'declare', 'line': 1, 'symbol': 'd', 'pointer': False,
             'storagePermission': 'writable', 'storageAlignment': 4, 'storageBytes': 4,
             'value': {'kind': 'unknown'}}] + list(statements)}}
        return doc

    run('operations in order, one of them through C', device_project, 0, 'conditional',
        doc=ordered(call('device_init', 1), call('begin', 2), call('device_finish', 3)))
    report = run('operation before it is allowed, inside the C function', device_project, 1,
                 'violation', ['PROTOCOL_PRECONDITION'],
                 doc=ordered(call('begin', 2), call('device_init', 3)))
    finding = next(f for f in report['findings'] if f['code'] == 'PROTOCOL_PRECONDITION')
    assert finding['callChain'] == ['example:worker.handler', 'c:@F@begin', 'c:@F@device_start'], finding
    run('left in a state it must not end in', device_project, 1, 'violation',
        ['PROTOCOL_EXIT_STATE'], doc=ordered(call('device_init', 1), call('begin', 2)))
    run('only one branch finishes', device_project, 1, 'violation', ['PROTOCOL_EXIT_STATE'],
        doc=ordered(call('device_init', 1), call('begin', 2),
                    {'kind': 'if', 'line': 3, 'condition': 'unknown',
                     'then': {'kind': 'sequence', 'line': 3,
                              'children': [call('device_finish', 3)]},
                     'else': {'kind': 'sequence', 'line': 3, 'children': []}}))
    run('a construct the description could not translate', device_project, 1, 'unverified',
        ['UNSUPPORTED_PROTOCOL_MODEL'],
        doc=ordered({'kind': 'unknown', 'line': 1, 'reason': 'coroutine'}), message='coroutine')
    run('no order given', device_project, 1, 'unverified', ['UNSUPPORTED_PROTOCOL_MODEL'],
        message='no ordered protocol facts')
    short = call('begin', 2)
    del short['void']
    uneven = call('begin', 2)
    uneven['argumentValues'] = []
    for name, statement, message in [
            ('unknown kind', {'kind': 'switch', 'line': 1}, "unknown kind 'switch'"),
            ('member missing from a node', short, "missing member 'void'"),
            ('arguments of two lengths', uneven, 'must have the same length'),
            ('break outside a loop', {'kind': 'break', 'line': 1}, 'no loop encloses it'),
            ('condition of an unknown value',
             {'kind': 'while', 'line': 1, 'condition': 'maybe', 'conditionReads': [],
              'body': {'kind': 'sequence', 'line': 1, 'children': []}}, 'must be one of'),
            ('member of another kind', {'kind': 'return', 'line': 1, 'children': []},
             "unknown member 'children'")]:
        run('order refused: ' + name, device_project, 2, 'unverified', ['SAFETY_INPUT_ERROR'],
            doc=ordered(statement), message=message)

    # an indirect call in a described function is not resolved by guessing
    indirect = description()
    indirect['effects']['functions'][0]['calls'] = [{'line': 1, 'indirect': True}]
    run('indirect call in a described function', base, 1, 'unverified', doc=indirect)

print(f'{count}/{count} described-unit safety checks passed')
