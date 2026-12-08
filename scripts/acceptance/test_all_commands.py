#!/usr/bin/env python3
"""Small CI checks for the exhaustive matrix's accounting contract."""
import importlib.util
from pathlib import Path
import unittest


def load(name):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(name + '.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


runner = load('verify_all_commands')
summary = load('summarize_all_commands')


class MatrixAccountingTest(unittest.TestCase):
    def test_required_business_input_is_not_dry_run(self):
        case = runner.make_case({'Path': 'fixture create', 'Flags': [
            {'Name': 'id', 'Type': 'string', 'Required': True, 'Own': True}],
            'Example': 'dws fixture create --id 1001 --dry-run'}, None)
        self.assertEqual(case['category'], 'business')
        self.assertNotIn('--dry-run', case['argv'])
        self.assertIn('--yes', case['argv'])
        self.assertIn('--id', case['argv'])
        self.assertIsNone(case['local'])

    def test_pending_secrets_are_never_reclassified_as_pass(self):
        case = runner.make_case({'Path': 'chat message send-by-webhook'}, None)
        self.assertEqual(case['pending_decision'], 'webhook_operand_boundary')
        self.assertEqual(case['category'], 'business')

    def test_retirement_is_retained_not_removed(self):
        case = runner.make_case({'Path': 'chat thread promote'}, None)
        self.assertEqual(case['path'], 'chat thread promote')
        self.assertIn('retired', case['classification_reason'])

    def test_policy_probe_has_explicit_help_only_scope(self):
        case = runner.make_case({'Path': 'auth logout'}, None)
        self.assertEqual(case['argv'], ['auth', 'logout', '--help'])
        result = summary.summarize([case], 'raw.json')[0]
        self.assertIn('help only', result['execution_scope'])
        self.assertIsNone(result['local'])

    def test_summary_retains_failed_and_unexecuted_records(self):
        cases = [dict(path='fixture read', category='business', argv=['fixture', 'read'],
                      comparison='consistent', **{'pass': False},
                      local=dict(exit_code=3, stdout='error', stderr='invalid', upstream_hits=0),
                      server=None)]
        result = summary.summarize(cases, 'raw.json')
        self.assertEqual(len(result), 1)
        self.assertFalse(result[0]['pass'])
        self.assertEqual(result[0]['local']['exit_code'], 3)
        self.assertEqual(result[0]['local']['stdout_sha256'], summary.digest('error'))
        self.assertIsNone(result[0]['server'])


if __name__ == '__main__':
    unittest.main()
