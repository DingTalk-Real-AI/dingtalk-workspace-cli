#!/usr/bin/env python3
"""Acceptance comparators must reject business drift, even with transient fields."""
import copy,json,pathlib,tempfile,unittest
import all_commands_compare as compare
import all_commands_replay as replay
import all_commands_mock as mock

class AcceptanceComparisonTests(unittest.TestCase):
    def test_ec_parallel_reads_keep_multiplicity_arguments_and_result_order(self):
        case={'path':'ec task status-batch'}
        meta={'tool':'get_mcp_server_url'}
        a,b=[{'tool':'context_file_operation_get','arguments':{'operationId':i}} for i in ('a','b')]
        norm=lambda rows:compare.normalize(case,rows)
        self.assertEqual(norm([meta,a,b]),norm([meta,b,a]))
        self.assertNotEqual(norm([meta,a,b]),norm([meta,a,a]))
        self.assertNotEqual(norm([meta,a,b]),norm([meta,a]))
        self.assertNotEqual(norm([a,b]),norm([b,a]))

    def test_ec_upload_key_relationship_is_preserved(self):
        def requests(first, second):
            return [{'mcp_method':'tools/call','arguments':{'idempotencyKey':'dws-context-file-'+stage+'-'+suffix}}
                    for stage,suffix in [('init',first),('complete',second)]]
        case={'path':'ec put'}
        a,b='a'*32,'b'*32
        expected=compare.normalize(case,requests(a,a))
        self.assertEqual(expected,compare.normalize(case,requests(b,b)))
        self.assertNotEqual(expected,compare.normalize(case,requests(a,b)))
        self.assertNotEqual(expected,compare.normalize(case,requests('bad','bad')))
        self.assertNotEqual(compare.normalize({'path':'other'},requests(a,a)),
                            compare.normalize({'path':'other'},requests(b,b)))

    def test_generated_uuid_scope_is_narrow(self):
        value={'requestId':'11111111-1111-4111-8111-111111111111','bizCardId':'22222222-2222-4222-8222-222222222222','userId':'11111111-1111-4111-8111-111111111111'}
        result=compare.normalize({'path':'aicard preview'},value)
        self.assertEqual(result['requestId'],'{GENERATED_requestId}')
        self.assertEqual(result['userId'],value['userId'])
        self.assertEqual(compare.normalize({'path':'contact +lookup'},value),value)
        self.assertEqual(compare.normalize({'path':'aicard preview'},{'requestId':'caller-defined'}),{'requestId':'caller-defined'})
    def test_clock_window_requires_same_width_and_bounded_shift(self):
        def case(a,b):return {'path':'chat +at-me','local':{'requests':[{'arguments':a}]},'server':{'requests':[{'arguments':b}]}}
        a={'startTime':10000,'endTime':20000};b={'startTime':10050,'endTime':20050}
        self.assertEqual(compare.normalize(case(a,b),a),compare.normalize(case(a,b),b))
        changed=dict(b,endTime=20051)
        self.assertNotEqual(compare.normalize(case(a,changed),a),compare.normalize(case(a,changed),changed))
        late={'startTime':20000,'endTime':30000}
        self.assertNotEqual(compare.normalize(case(a,late),a),compare.normalize(case(a,late),late))
    def test_payload_and_identity_are_exact(self):
        c={'path':'aitable +build-plan'}
        a={'elapsedMs':1,'identity':'tenant-a','cells':{'title':'a'}}
        b={'elapsedMs':999,'identity':'tenant-b','cells':{'title':'a'}}
        self.assertNotEqual(compare.normalize(c,a),compare.normalize(c,b))
        b=dict(a,elapsedMs=2,cells={'title':'changed'})
        self.assertNotEqual(compare.normalize(c,a),compare.normalize(c,b))
    def test_receipt_hash_mismatch_is_not_hidden(self):
        c={'receipt_witnesses':{'local':{'sha256':'a'},'server':{'sha256':'b'}}}
        self.assertFalse(compare.witnesses_match(c))
        c['receipt_witnesses']['server']['sha256']='a'
        self.assertTrue(compare.witnesses_match(c))
    def test_whiteboard_generated_ids_require_valid_witness(self):
        c={'path':'doc whiteboard insert'}
        calls=[{'tool':'insert_document_block','arguments':{'jsonml':json.dumps(['card',{'uuid':'not-a-uuid','metadata':{'id':'also-invalid'}}])}}]
        with self.assertRaises(ValueError):compare.capture_witnesses(c,'local',calls,{'exit_code':0},pathlib.Path('/tmp'))
    def test_empty_recording_is_a_result_not_a_mock_crash(self):
        frame={'calls':[{'tool':'read','result':{'Content':None}}]}
        self.assertEqual(replay.rpc_result(frame,'read',0,'https://fixture.invalid'),{'content':[]})
    def test_mock_record_write_readback_uses_actual_input(self):
        state={};args={'baseId':'B','tableId':'T','records':[{'cells':{'title':'unique'}}]}
        receipt=mock.response('aitable +record-batch-create','create_records',args,'',state)
        result=mock.response('aitable +record-batch-create','query_records',{},'',state)
        self.assertEqual(receipt['data']['createdRecordIds'],[result['data']['records'][0]['recordId']])
        self.assertEqual(result['data']['records'][0]['cells'],args['records'][0]['cells'])
    def test_skill_zip_does_not_encode_the_execution_clock(self):
        import all_commands_fixtures,zipfile
        with tempfile.TemporaryDirectory() as tmp:
            root=pathlib.Path(tmp);all_commands_fixtures.prepare({'path':'fixture'},root)
            with zipfile.ZipFile(root/'my-skill.zip') as archive:self.assertEqual(archive.infolist()[0].date_time,(2026,1,2,0,0,0))
    def test_replay_cannot_create_files_outside_owned_cwd(self):
        with tempfile.TemporaryDirectory() as tmp:
            c={'recorded_fixture':{'files':{'../escape':'eA=='}}}
            with self.assertRaises(RuntimeError):replay.write_files(c,pathlib.Path(tmp))

if __name__=='__main__':unittest.main()
