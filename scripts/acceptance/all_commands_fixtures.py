"""Reviewed synthetic arguments and files; no production validation is bypassed."""
import json
import zipfile
UUID='11111111-1111-4111-8111-111111111111'
DID='DAAAAAAAAAAAiE'
# These exact implementations return unconditionally before any upstream call.
# Keep their rows and assert the established failure contract, not business success.
FAIL_CLOSED={
 'live +list-my-lives':'capability_unavailable',
 'aisearch +search-behavior': 'capability_unavailable',
 'aisearch +search-enterprise': 'capability_unavailable',
 'ding +send-by-message':'write_fixture_unavailable',
 'pat +authorize':'classified=routed',
 'chat media upload':'已下线',
 'todo +upload-attachment':'暂不复制原子上传事务',
}
LOCAL={'whiteboard render','aitable +task-report','dingtalk-tag channel binding'}

def set_arg(argv, key, value):
    name='--'+key
    for i,a in enumerate(argv):
        if a==name:
            argv[i+1]=str(value);return
        if a.startswith(name+'='):
            argv[i]=name+'='+str(value);return
    argv.extend([name,str(value)])


def configure(case):
    path=case['path'];argv=case['argv']
    if path in FAIL_CLOSED:
        case['category']='local';case['expected_failure']=FAIL_CLOSED[path]
        case['classification_reason']='reviewed unconditional capability/retirement guard; upstream zero required'
    if path in LOCAL:
        case['category']='local';case['classification_reason']='reviewed local rendering/checkpoint report; no upstream implementation'
    changes={}
    if path.startswith('dingtalk-tag channel ') and path.split()[-1] in ('binding','reply','operator-private'):
        changes['profile']='fixture-corp:1001'
        base={'schemaVersion':1,'protocolVersion':1,'agentUuid':'1001','bindingRevision':1,'text':'fixture','idempotencyKey':'fixture-key'}
        if path.endswith('binding'):base={'agentUuid':'1001','bindingRevision':1}
        elif path.endswith('reply'):base.update(eventId='1001',sessionId='1001',conversationId='cid-fixture',referenceMessageId='1001')
        else:base['operatorOpenDingTalkId']=DID
        case['stdin']=json.dumps(base)
    if path in ('oa approval list-cc','oa approval list-executed','oa approval list-submitted'):changes.update(page='1',limit='10')
    if path=='aitable +app-block-update':changes['name']='fixture'
    if path in ('aitable +role-members-add','aitable +role-members-update','aitable advperm role-members-add','aitable advperm role-members-update'):changes['members']='[{"type":"user","id":"1001"}]'
    if path in ('aitable record stats','aitable record group-stats'):changes['stats']='[{"fieldId":"1001","statsType":"count"}]'
    if path=='aitable +record-upsert':changes['client-token']=UUID
    if path=='aitable supabase api-key revoke':changes['key-id']=UUID
    if path in ('aitable workflow create','aitable workflow update'):changes['dsl']='{"version":"workflow-dsl/v1","name":"fixture"}'
    if path=='aitable form field hide':changes['hidden']='true'
    if path=='aitable form submit':changes['value']='{"1001":"fixture"}'
    if path in ('doc +media-download','doc +media-preview','doc media download'):changes['resource-id']=UUID
    if path=='chat +messages-edit':changes['group']='cid-fixture'
    if path=='sheet comment batch-query':changes['comment-ref']='topic:comment'
    if path=='doc +import':changes['folder']='1001'
    if path=='chat crypto decrypt':changes.update(layer='ding',text='fixture')
    if path=='chat +chat-members-get':changes['users']=DID
    if path=='chat +messages-send-card':changes['at-open-dingtalk-ids']=DID
    if path.startswith('aitable +resolve-'):changes['name']='fixture'
    if path=='aitable entity search':changes['keyword']='fixture'
    if path=='wiki +wiki-new-doc':changes['space']='fixture'
    if path in ('sheet chart create','sheet chart update'):changes['properties']='{"title":"fixture","position":{"row":0,"column":0,"width":400,"height":300}}'
    if path in ('aitable +chart-templates','aitable chart templates'):changes['chart-types']='LINE'
    if path in ('chat +messages-edit','chat +messages-reply','chat +messages-resource-download'):changes['message-id']='1001'
    for key,value in changes.items():set_arg(argv,key,value)
    case['fixture_revision']='reviewed-v2'


def prepare(case,cwd):
    if case['path'].startswith('ec '):
        (cwd/'sources.json').write_text('[{"sourceType":"TODO","platform":"DINGTALK","memberIds":["123"]}]')
        (cwd/'bindings.json').write_text('[{"principal":{"type":"USER","id":"123"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL"}]')
        (cwd/'recommendations.json').write_text('[{"name":"Guide","description":"Help","materials":[{"sourceType":"DOC","sourceId":"doc-1"}]}]')
        for name in ('a.txt','b.txt'):(cwd/name).write_text(name)

    # Valid OpenNodes input supports pure rendering and read/write comparisons.
    (cwd/'whiteboard.json').write_text(json.dumps({'schemaVersion':'1.0','catalogVersion':'dml-v1','nodes':[{'id':'n1','type':'shape','text':{'blocks':[{'type':'paragraph','runs':[{'text':'fixture'}]}]},'x':0,'y':0,'width':200,'height':80}]}))
    (cwd/'report.json').write_text(json.dumps([{'key':'fixture','sort':1,'content':'fixture','contentType':'markdown','type':1}]))
    (cwd/'mcp.json').write_text(json.dumps({'name':'fixture','configString':json.dumps({'mcpServers':{'fixture':{'type':'streamable-http','url':'https://fixture.invalid/mcp'}}})}))
    import hashlib
    binding={'schemaVersion':1,'agentUuid':'1001','dwsProfile':'fixture-corp:1001','operatorOpenDingTalkId':DID,'channel':'dsh','bindingRevision':1,'bindingState':'bound','desiredState':'running'}
    directory=cwd/'.dws'/'digital-employees';directory.mkdir(parents=True,exist_ok=True)
    (directory/(hashlib.sha256(b'fixture-corp:1001').hexdigest()+'.json')).write_text(json.dumps(binding))
    (cwd/'report.pdf').write_bytes(b'%PDF-1.4\nfixture\n%%EOF\n')
    with zipfile.ZipFile(cwd/'my-skill.zip','w') as z:z.writestr(zipfile.ZipInfo('fixture/SKILL.md',(2026,1,2,0,0,0)),'---\nname: fixture\ndescription: owned fixture\n---\nfixture\n')

    if case['path']=='whiteboard update':
        source=json.loads((cwd/'whiteboard.json').read_text());(cwd/'whiteboard.json').write_text(json.dumps({'source':source}))

    if case['path']=='aitable +task-report':
        (cwd/'task.json').write_text(json.dumps({'version':1,'runId':'fixture-run','identity':'fixture-identity','planDigest':'fixture-digest','baseId':'B','status':'verified','steps':[{'id':'board','status':'verified'}],'calls':[],'elapsedMs':0,'invocationComplete':True,'metrics':{'invocations':1}}))

    if case['path'] in ('aitable +build-plan','aitable +build-plan-verify') and not case.get('recorded_fixture'):
        (cwd/'plan.json').write_text(json.dumps({'version':1,'baseId':'B','steps':[{'id':'board','tool':'create_dashboard','arguments':{'baseId':'B','config':{'name':'fixture'}},'verify':{'tool':'get_dashboard','arguments':{'baseId':'B','dashboardId':{'$ref':'board.dashboardId'}},'expected':{'data':{'baseId':'B','dashboardId':{'$ref':'board.dashboardId'},'dashboardName':'fixture'}}}}]}))
