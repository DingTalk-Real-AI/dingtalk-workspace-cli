import argparse
import importlib.util
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).with_name('context-wiki-e2e.py')
spec = importlib.util.spec_from_file_location('context_wiki_acceptance', SCRIPT)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class ContextWikiAcceptanceTests(unittest.TestCase):
    def instance(self):
        runner = module.Acceptance.__new__(module.Acceptance)
        runner.args = argparse.Namespace(context_set='fixture', wait_seconds=1)
        return runner

    def test_default_refuses_live_writes_before_accessing_binary_or_fixture(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory)/'evidence'
            result = subprocess.run([sys.executable, str(SCRIPT), '--context-set', 'fixture',
                '--fixture-name', 'DINGEC95-test', '--output-dir', str(output)], capture_output=True, text=True)
            self.assertEqual(result.returncode, 2)
            self.assertFalse(output.exists())

    def test_existing_acceptance_evidence_is_never_overwritten(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory)
            report = output/'report.json'
            report.write_text('historical failed acceptance')
            result = subprocess.run([sys.executable, str(SCRIPT), '--dws', sys.executable,
                '--context-set', 'fixture', '--fixture-name', 'DINGEC95-test',
                '--output-dir', str(output), '--yes'], capture_output=True, text=True)
            self.assertEqual(result.returncode, 2)
            self.assertEqual(report.read_text(), 'historical failed acceptance')

    def test_review_receipt_never_counts_as_materialized(self):
        with self.assertRaises(module.AcceptanceBlocked):
            self.instance().await_edit({'outcome': 'pending', 'data': {'result': {'reviewId': 'review'}}}, 'page')

    def test_generic_success_without_applied_business_receipt_is_rejected(self):
        with self.assertRaises(module.AcceptanceFailure):
            self.instance().await_edit({'outcome': 'success', 'data': {'result': {'status': 'ACCEPTED'}}}, 'page')

    def test_materialized_and_applied_receipts_are_accepted(self):
        for business in [{'materialized': True}, {'status': 'SUCCEEDED', 'outcome': 'APPLIED'}, {'status': 'SUCCEEDED', 'outcome': 'NO_CHANGE'}]:
            self.instance().await_edit({'outcome': 'success', 'data': {'result': business}}, 'page')

    def test_duplicate_page_identity_is_not_complete_paging(self):
        runner = self.instance()
        runner.wiki = lambda *args: {'data': {'result': {'contextSetId': 'fixture', 'items': [{'wikiId': 'w'}, {'wikiId': 'w'}]}},
            'meta': {'pagination': {'endpoint_exhausted': True}}}
        with self.assertRaises(module.AcceptanceFailure):
            runner.collection('list', ['list'], ['items'], 'wikiId')

    def test_credentials_and_gateway_endpoint_never_enter_evidence(self):
        result = module.redacted({'cloudUploadInfo': {'accessKeySecret': 'secret'},
            'message': 'https://mcp-gw.dingtalk.com/server?key=private'})
        self.assertNotIn('secret', str(result))
        self.assertNotIn('private', str(result))

    def test_compare_authored_markdown_separately_from_managed_source_footer(self):
        body = '# Test\n\n    keep indentation\n\nmarker'
        footer = '\n\n## 📄 来源文件\n\n- [synthetic.md](https://example.invalid/synthetic)\n<!-- /generated-wiki-source-links -->\n'
        self.assertEqual(module.authored_body(body+'\n'), body)
        self.assertEqual(module.authored_body(body+footer), body)
        ordinary = body+'\n\n## 📄 来源文件\n\nThis section is user content.'
        self.assertEqual(module.authored_body(ordinary), ordinary)


if __name__ == '__main__':
    unittest.main()
