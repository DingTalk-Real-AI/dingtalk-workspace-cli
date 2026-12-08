#!/usr/bin/env python3
"""Publish a compact, exhaustive index without duplicating large Mock payloads.

The raw matrix remains authoritative for stdout bytes; keep its SHA-256 and
compressed copy alongside the command receipts when sharing this index.
"""
import argparse
import collections
import hashlib
import json
from pathlib import Path


def digest(text):
    return hashlib.sha256(text.encode('utf-8')).hexdigest()


def summarize(cases, source):
    records = []
    for case in cases:
        item = {key: value for key, value in case.items()
                if key not in ('local', 'server', 'fixture_attempts')}
        changes = []
        if case['path'].startswith('chat ') and not case['path'].split()[1].startswith('+'):
            changes.append('be05c318: request thin chat tree compatibility annotation')
        if case['path'] == 'chat thread promote':
            changes.append('be05c318: unified failure JSON and stderr deprecation notice')
        if '--image' in case.get('argv', []):
            changes.append('be05c318: preserve URL-or-file image input')
        if case['category'] == 'business':
            changes.append('be05c318: request admission scans trailing confirmation flags')
        if case['category'] == 'server-forbidden':
            changes.append('be05c318: help survives pre-parse fuzzy matching')
        item['fixes'] = list(item.get('fixes', [])) + changes
        for mode in ('local', 'server'):
            raw = case.get(mode)
            if raw is None:
                item[mode] = None
                continue
            result = dict(raw)
            stdout = result.pop('stdout') or ''
            stderr = result.pop('stderr') or ''
            result.update(stdout_sha256=digest(stdout), stdout_bytes=len(stdout.encode()),
                          stderr_sha256=digest(stderr), stderr_bytes=len(stderr.encode()),
                          stderr_excerpt=stderr[:2000], stdout_excerpt=stdout[:1000])
            result['transcript_reference'] = source + '#' + case['path'] + '/' + mode
            item[mode] = result
        if case.get('fixture_attempts'):
            item['fixture_attempt_count'] = len(case['fixture_attempts'])
        item['execution_scope'] = ('local help only; server policy rejection; no host mutation'
                                   if case['category'] == 'server-forbidden'
                                   else 'actual executable invocation')
        records.append(item)
    return records


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('input')
    parser.add_argument('output')
    args = parser.parse_args()
    raw = Path(args.input).read_bytes()
    cases = json.loads(raw)
    result = {
        'format_version': 1,
        'acceptance_complete': all(c.get('pass') is True for c in cases),
        'raw_matrix_sha256': hashlib.sha256(raw).hexdigest(),
        'canonical_records': sum(c.get('record_kind') != 'runtime-presentation' for c in cases),
        'runtime_presentation_records': sum(c.get('record_kind') == 'runtime-presentation' for c in cases),
        'categories': dict(collections.Counter(c['category'] for c in cases)),
        'passed': sum(c.get('pass') is True for c in cases),
        'failed_or_unexecuted': sum(c.get('pass') is not True for c in cases),
        'records': summarize(cases, Path(args.input).name),
    }
    Path(args.output).write_text(json.dumps(result, ensure_ascii=False, indent=2) + '\n')
    print(json.dumps({k: v for k, v in result.items() if k != 'records'}))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
