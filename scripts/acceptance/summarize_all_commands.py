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


def iter_cases(path, chunk_size=1 << 20):
    """Read one complete JSON array member at a time; reject truncation."""
    decoder = json.JSONDecoder()
    with Path(path).open(encoding='utf-8') as stream:
        buffer = ''; eof = False
        def more():
            nonlocal buffer, eof
            part = stream.read(chunk_size)
            buffer += part
            if not part: eof = True
        more()
        buffer = buffer.lstrip()
        while not buffer and not eof:
            more(); buffer=buffer.lstrip()
        if not buffer.startswith('['): raise ValueError('matrix must be an array')
        buffer = buffer[1:]; first = True; need_value = True
        while True:
            buffer = buffer.lstrip()
            while not buffer and not eof:
                more(); buffer = buffer.lstrip()
            if not buffer: raise ValueError('truncated matrix')
            if buffer.startswith(']'):
                if need_value and not first: raise ValueError('trailing comma')
                if buffer[1:].strip(): raise ValueError('trailing data')
                while not eof:
                    buffer = ''; more()
                    if buffer.strip(): raise ValueError('trailing data')
                return
            if not need_value:
                if not buffer.startswith(','): raise ValueError('missing comma')
                buffer = buffer[1:]; need_value = True; continue
            while True:
                try: value, end = decoder.raw_decode(buffer); break
                except json.JSONDecodeError:
                    if eof: raise
                    more()
            if not isinstance(value, dict): raise ValueError('matrix member must be an object')
            yield value
            buffer = buffer[end:]; first = False; need_value = False


def file_digest(path):
    h = hashlib.sha256()
    with Path(path).open('rb') as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b''): h.update(chunk)
    return h.hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('input'); parser.add_argument('output')
    parser.add_argument('--source-reference')
    parser.add_argument('--expected-count',type=int,default=1735)
    args = parser.parse_args()
    seen=set()
    records = []; categories = collections.Counter(); passed = canonical = presentations = 0
    source = args.source_reference or Path(args.input).name
    for case in iter_cases(args.input):
        if case['path'] in seen:raise ValueError('duplicate command path')
        seen.add(case['path'])
        if case['category']=='server-forbidden' and case.get('pass') is True and not (case['local']['exit_code']==0 and case['server']['http_status']==403 and case['server']['upstream_hits']==0):raise ValueError('invalid forbidden-command receipt')
        if case['category'] == 'business' and case.get('pass') is True:
            if not all(case[mode]['exit_code'] == 0 and case[mode]['upstream_hits'] > 0 for mode in ('local', 'server')):
                raise ValueError('business success without actual upstream execution')
        categories[case['category']] += 1
        passed += case.get('pass') is True
        if case.get('record_kind') == 'runtime-presentation': presentations += 1
        else: canonical += 1
        records.extend(summarize([case], source))
    if len(records)!=args.expected_count:raise ValueError('unexpected matrix denominator')
    result = {
        'format_version': 2,
        'acceptance_complete': passed == len(records),
        'raw_matrix_sha256': file_digest(args.input),
        'canonical_records': canonical,
        'runtime_presentation_records': presentations,
        'categories': dict(categories),
        'passed': passed, 'failed_or_unexecuted': len(records) - passed,
        'records': records,
    }
    Path(args.output).write_text(json.dumps(result, ensure_ascii=False, indent=2) + '\n')
    print(json.dumps({k: v for k, v in result.items() if k != 'records'}))
    return 0


if __name__ == '__main__': raise SystemExit(main())
