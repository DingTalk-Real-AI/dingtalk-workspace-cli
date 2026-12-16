#!/usr/bin/env python3
"""Live Context Wiki acceptance on an explicitly selected disposable fixture.

Prepare a new DINGEC95-* space with synthetic Markdown via `ec mkdir
--learning-method emb --learning-method wiki` and `ec put`; wait for source status
READY first. This script writes a marker to one article, replays the same
idempotency key, and reads it back. Delete the disposable space afterwards.
It never lists personal spaces, changes permissions, or reads credentials.
"""

import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import time


class AcceptanceFailure(RuntimeError):
    pass


class AcceptanceBlocked(AcceptanceFailure):
    pass


def authored_body(body):
    # The live Wiki service regenerates this marked source footer on edits.
    # Compare user Markdown independently; preserve its interior whitespace.
    text = body.rstrip('\n')
    if text.endswith('<!-- /generated-wiki-source-links -->'):
        prefix, separator, _ = text.rpartition('\n## 📄 来源文件\n')
        if separator:
            return prefix.rstrip('\n')
    return text


def redacted(value):
    if isinstance(value, dict):
        return {k: ('[REDACTED]' if k.lower() in {
            'mcpurl', 'token', 'access_token', 'authorization', 'cookie',
            'accesskeyid', 'accesskeysecret', 'accesstoken', 'clouduploadinfo',
        } else redacted(v)) for k, v in value.items()}
    if isinstance(value, list):
        return [redacted(v) for v in value]
    if isinstance(value, str):
        return re.sub(r'https://[^\s"<>]*mcp[^\s"<>]*', '[MCP_ENDPOINT_REDACTED]', value)
    return value


class Acceptance:
    def __init__(self, args):
        self.args = args
        self.output = args.output_dir.resolve()
        self.output.mkdir(parents=True, exist_ok=True)
        self.sequence = 0
        self.active_case = ''
        self.report = {
            'started_at': datetime.datetime.now(datetime.timezone.utc).isoformat(),
            'context_set_id': args.context_set,
            'binary_sha256': hashlib.sha256(args.dws.read_bytes()).hexdigest(),
            'cases': {f'E2E-WIKI-{n:02}': {'status': 'not_run'} for n in range(1, 7)},
            'service_deployment_revision': 'unknown; not inferred from CLI source',
        }
        revision = subprocess.run(['git', '-C', str(args.dws.resolve().parent), 'rev-parse', 'HEAD'], capture_output=True, text=True)
        self.report['source_revision'] = revision.stdout.strip() if revision.returncode == 0 else 'unknown'
        self.save()

    def save(self):
        self.report['counts'] = {status: sum(case['status'] == status for case in self.report['cases'].values())
            for status in ('passed', 'failed', 'blocked', 'not_run')}
        (self.output/'report.json').write_text(json.dumps(redacted(self.report), ensure_ascii=False, indent=2)+'\n')

    def check(self, case, condition, message):
        self.active_case = case
        if not condition:
            raise AcceptanceFailure(message)
        self.report['cases'][case] = {'status': 'passed', 'assertion': message}
        self.save()
        print('PASS', case, message, flush=True)

    def cli(self, label, argv):
        self.sequence += 1
        process = subprocess.run([str(self.args.dws.resolve()), *argv, '--format', 'json'],
            env=dict(os.environ, DO_NOT_TRACK='1'), text=True, capture_output=True, timeout=90)
        try:
            result = json.loads(process.stdout)
        except json.JSONDecodeError as error:
            raise AcceptanceFailure(f'{label}: non-JSON response; exit={process.returncode}') from error
        evidence = {'argv': argv, 'exit_code': process.returncode, 'result': redacted(result)}
        (self.output/f'{self.sequence:03}-{label}.json').write_text(json.dumps(evidence, ensure_ascii=False, indent=2)+'\n')
        if process.returncode or result.get('ok') is not True:
            error = result.get('error') or {}
            raise AcceptanceFailure(f'{label}: {error.get("subtype", "command_failed")}')
        return result

    def wiki(self, label, path, extra=()):
        return self.cli(label, ['ec', *path, '--context-set', self.args.context_set, *extra])

    def collection(self, label, path, fields, identity):
        rows, cursor, seen = [], '', set()
        for _ in range(100):
            extra = ['--page-size', '1'] + (['--cursor', cursor] if cursor else [])
            envelope = self.wiki(label, path, extra)
            result = envelope['data']['result']
            if result.get('contextSetId') != self.args.context_set:
                raise AcceptanceFailure(label+': incorrect business scope')
            page = result
            for field in fields:
                page = page[field]
            if not isinstance(page, list):
                raise AcceptanceFailure(label+': collection is not an array')
            rows.extend(page)
            pagination = envelope.get('meta', {}).get('pagination', {})
            if pagination.get('endpoint_exhausted') is True:
                ids = [row.get(identity) for row in rows]
                if not all(ids) or len(ids) != len(set(ids)):
                    raise AcceptanceFailure(label+': missing or repeated resource identity')
                return rows
            cursor = pagination.get('next_token')
            if not cursor or cursor in seen:
                raise AcceptanceFailure(label+': missing or repeated continuation')
            seen.add(cursor)
        raise AcceptanceFailure(label+': pagination budget exhausted')

    def await_edit(self, receipt, page):
        data = receipt['data']['result']
        task = data.get('taskId')
        if not task and receipt.get('outcome') == 'pending':
            raise AcceptanceBlocked('review_required: receipt does not prove materialization')
        deadline = time.monotonic() + self.args.wait_seconds
        while receipt.get('outcome') == 'pending' and time.monotonic() < deadline:
            time.sleep(5)
            receipt = self.wiki('edit-operation', ['wiki', 'task', 'status'], ['--page-id', page, '--task-id', task])
        if receipt.get('outcome') != 'success':
            raise AcceptanceBlocked('edit operation did not reach an applied terminal state')
        business = receipt['data']['result']
        if business.get('materialized') is not True and not (
            business.get('status') == 'SUCCEEDED' and business.get('outcome') in ('APPLIED', 'NO_CHANGE')
        ):
            raise AcceptanceFailure('success envelope lacks proof of an applied edit')

    def execute(self):
        self.active_case = 'E2E-WIKI-01'
        meta = self.cli('fixture-identity', ['ec', 'stat', '--context-set', self.args.context_set, '--view', 'metadata'])
        # Require both the caller's exact fixture name and the disposable prefix.
        business = meta.get('data', {}).get('result', meta.get('data', {}))
        if business.get('name') != self.args.fixture_name or not self.args.fixture_name.startswith('DINGEC95-'):
            raise AcceptanceBlocked('fixture identity mismatch; no Wiki page was read or modified')
        wikis = self.collection('wiki-list', ['wiki', 'ls'], ['items'], 'wikiId')
        self.check('E2E-WIKI-01', bool(wikis), 'non-empty Wiki list with complete paging')
        self.active_case = 'E2E-WIKI-02'
        status = self.wiki('wiki-status', ['wiki', 'stat'], ['--view', 'status'])['data']['result']
        self.check('E2E-WIKI-02', status.get('contextSetId') == self.args.context_set and bool(status.get('sources')), 'scoped Wiki status retains source state')
        self.active_case = 'E2E-WIKI-03'
        pages = self.collection('wiki-tree', ['tree'], ['tree', 'pages'], 'pageId')
        self.check('E2E-WIKI-03', bool(pages), 'non-empty directory with complete paging')
        article = next((p for p in pages if p.get('type') and p['type'].lower() not in ('homepage', 'index')), None)
        if article is None:
            self.active_case = 'E2E-WIKI-04'
            raise AcceptanceBlocked('no editable article in fixture')
        page = article['pageId']
        self.report['page_id'] = page
        self.active_case = 'E2E-WIKI-04'
        full = self.wiki('page-full', ['read'], ['--page-id', page, '--max-content-length', '200000'])['data']['result']
        text = full.get('page', {}).get('content')
        small = self.wiki('page-truncated', ['read'], ['--page-id', page, '--max-content-length', '16'])['data']['result']
        self.check('E2E-WIKI-04', isinstance(text, str) and len(text) > 16 and not full.get('truncated')
            and full.get('page', {}).get('pageId') == page and small.get('truncated') is True,
            'correct full page identity and real truncation signal')
        marker = 'DINGEC95-E2E-' + secrets.token_hex(8)
        key = marker + '-edit'
        editable = self.wiki('page-editable', ['read'], ['--page-id', page, '--view', 'edit'])['data']['result']
        if editable.get('pageId') != page or not isinstance(editable.get('bodyMd'), str):
            raise AcceptanceFailure('editable view lacks matching page identity or bodyMd')
        body = authored_body(editable['bodyMd'])+'\n\n## CLI 验收标记\n\n'+marker+'\n'
        body_file = self.output/'edit.md'
        body_file.write_text(body)
        self.report.update(marker=marker, idempotency_key=key)
        self.save()
        edit_args = ['--page-id', page, '--content', '@'+str(body_file), '--idempotency-key', key, '--note', 'Disposable synthetic Context Wiki acceptance']
        self.active_case = 'E2E-WIKI-05'
        self.wiki('edit-preview', ['write'], edit_args+['--dry-run'])
        receipt = self.wiki('edit-submit', ['write'], edit_args+['--yes'])
        self.await_edit(receipt, page)
        current = self.wiki('edit-readback', ['read'], ['--page-id', page, '--max-content-length', '200000'])['data']['result']
        editable = self.wiki('edit-body-readback', ['read'], ['--page-id', page, '--view', 'edit'])['data']['result']
        self.check('E2E-WIKI-05', isinstance(editable.get('bodyMd'), str) and authored_body(editable['bodyMd']) == authored_body(body)
            and marker in current.get('page', {}).get('content', '') and not current.get('truncated'),
            'edit applied; authored Markdown retained separately from managed source footer')
        self.active_case = 'E2E-WIKI-06'
        replay = self.wiki('edit-replay', ['write'], edit_args+['--yes'])
        self.await_edit(replay, page)
        original, repeated = receipt['data']['result'], replay['data']['result']
        identity = next((k for k in ('taskId', 'revisionNo', 'reviewId') if original.get(k) is not None), None)
        self.check('E2E-WIKI-06', bool(identity) and original[identity] == repeated.get(identity), 'same key preserves the operation or revision identity')

    def run(self):
        try:
            self.execute()
        except (AcceptanceFailure, subprocess.TimeoutExpired, KeyError, TypeError) as error:
            state = 'blocked' if isinstance(error, AcceptanceBlocked) else 'failed'
            self.report['cases'][self.active_case] = {'status': state, 'reason': str(error)}
            self.report['result'] = state
            print(state.upper(), self.active_case, str(error), flush=True)
            return 1
        finally:
            self.report['finished_at'] = datetime.datetime.now(datetime.timezone.utc).isoformat()
            self.save()
        self.report['result'] = 'passed'
        self.save()
        return 0


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dws', type=Path, default=Path(__file__).resolve().parents[2]/'dws')
    parser.add_argument('--context-set', required=True)
    parser.add_argument('--fixture-name', required=True)
    parser.add_argument('--output-dir', required=True, type=Path)
    parser.add_argument('--wait-seconds', type=int, default=300)
    parser.add_argument('--yes', action='store_true', help='authorize editing this disposable synthetic fixture')
    args = parser.parse_args()
    if not args.yes or args.wait_seconds < 1:
        parser.error('explicit --yes and a positive wait budget are required')
    if args.output_dir.exists() and (not args.output_dir.is_dir() or any(args.output_dir.iterdir())):
        parser.error('--output-dir must be new or empty; previous acceptance evidence is preserved')
    return Acceptance(args).run()


if __name__ == '__main__':
    raise SystemExit(main())
