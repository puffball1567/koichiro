#!/usr/bin/env python3
"""Write the skill's references that the MCP server also serves.

`mcp/src/annotations.ts` and `mcp/src/safety_reference.ts` hold the annotation and `--safety`
references. The skill in integrations/agent/koichiro/ carries the same text as files.

Usage:  python3 demo/gen_skill_references.py           # write the files
        python3 demo/gen_skill_references.py --check   # exit 1 if one is stale
"""
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / 'integrations' / 'agent' / 'koichiro' / 'references'
stale = []
for source, name in [('annotations.ts', 'annotations.md'), ('safety_reference.ts', 'safety.md')]:
    text = (ROOT / 'mcp' / 'src' / source).read_text(encoding='utf-8')
    body = text[text.index('= `') + 3:text.rindex('`;')]
    body = body.replace('\\`', '`').replace('\\$', '$').replace('\\\\', '\\')
    target = OUT / name
    if '--check' in sys.argv[1:]:
        if not target.exists() or target.read_text(encoding='utf-8') != body:
            stale.append(name)
    else:
        target.write_text(body, encoding='utf-8')
if stale:
    sys.exit('stale: ' + ', '.join(stale) + ' (run python3 demo/gen_skill_references.py)')
print('skill references are in sync')
