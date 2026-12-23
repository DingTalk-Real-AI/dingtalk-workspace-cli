#!/usr/bin/env python3
"""Strict opt-in dual-mode runner: validation failures never count as upstream hits."""
from all_commands_fixtures import configure, prepare, FAIL_CLOSED
import all_commands_replay as replay
import all_commands_mock as fixtures_mock
import all_commands_compare as compare
import copy
import ssl, struct, zlib, shutil, io, zipfile
import argparse, collections, concurrent.futures, hashlib, http.server, json, os, pathlib, re, shlex, signal, socket, subprocess, sys, tempfile, threading, time, urllib.request, urllib.error
FORBIDDEN=('ec memory link','auth','profile','upgrade','plugin','skill','config','cache','completion','event','dev','devapp','serve','audit','doctor','recovery','dingtalk-tag connect','drive sync','drive status','drive pull','drive push','chat message send-by-webhook','chat +messages-send-by-webhook','chat crypto','dingtalk-tag manage login')
RETIRED={'chat thread promote','contract review analysis','contract review benefit','contract review create','contract review result'}
GLOBAL={'token','client-id','client-secret','debug','dry-run','fields','format','jq','mock','no-proxy','proxy','output','profile','timeout','verbose','yes','delegator-user-id','delegator-corp-id','delegator-open-dingtalk-id'}
def forbidden(path):return any(path==p or path.startswith(p+' ') for p in FORBIDDEN)
def clean(v):
    if isinstance(v,dict):return {k:clean(x) for k,x in v.items() if k not in ('request_id','duration_ms','trace_id','generatedAt')}
    if isinstance(v,list):return [clean(x) for x in v]
    return v

def value(name,flag=None,param=None):
    flag,param=flag or {},param or {};desc=(flag.get('Usage','')+' '+param.get('description','')).lower();typ=flag.get('Type',param.get('type','string'))
    if param.get('enum'):return str(param['enum'][0])
    if typ in ('bool','boolean'):return 'true'
    if typ.startswith(('int','uint','float')):return '1'
    if name in ('enabled','hidden','visible'):return 'true'
    if 'email' in name:return 'fixture@example.invalid'
    if 'url' in name:return '{MOCK}/artifact/input'
    if name in ('file','input','input-file','request-file','json-file','path') or name.endswith('-file'):return 'fixture.png' if any(t in desc for t in ('png','图片','image/')) else 'fixture.json' if 'json' in desc else 'fixture.csv' if 'csv' in desc else 'fixture.pdf' if 'pdf' in desc else 'fixture.txt'
    if 'date' in name:return '2026-01-02'
    if name in ('start','start-time','start-at','time-min','from'):return '2026-01-02T03:00:00+08:00'
    if name in ('end','end-time','end-at','time-max','to'):return '2026-01-02T04:00:00+08:00'
    if 'timestamp' in name:return '1767312000000'
    if 'json' in name or name in ('body','data','params','arguments','filter','options','config','fields') or ('json' in desc and name not in ('text','title','name')):return '{}'
    if name in ('range','cell','ranges'):return 'A1:B2'
    if name in ('values','rows'):return '[["fixture"]]'
    if 'conversation' in name or name=='cid':return 'cid-fixture'
    if 'phone' in name or 'mobile' in name:return '13800000000'
    if 'id' in name or 'code' in name:return '1001'
    return 'fixture'

def make_case(entry,tool):
    path=entry['Path'];words=path.split();flags={f['Name']:f for f in entry.get('Flags',[])};params=(tool or {}).get('parameters',{})
    category='server-forbidden' if forbidden(path) else 'local' if path in RETIRED or (tool or {}).get('interface_mode')=='local' or words[0] in ('schema','version') else 'business'
    reason='existing server policy' if category=='server-forbidden' else 'command_retired fail-closed' if path in RETIRED else 'declared local operation' if category=='local' else 'requires actual upstream hits in both modes'
    args=[]
    examples=((tool or {}).get('examples') or [])+entry.get('Example','').replace('\\\n',' ').splitlines()
    for line in examples:
        try:tokens=shlex.split(line,comments=True)
        except ValueError:continue
        if tokens[:len(words)+1]==['dws']+words and not any(t in ('|','>','>>','&&',';') for t in tokens):args=tokens[len(words)+1:];break
    result=[];i=0
    while i<len(args):
        a=args[i]
        if a.startswith('--'):
            n,eq,v=a[2:].partition('=');f=flags.get(n,{})
            if n=='dry-run' or (n in GLOBAL and n!='yes' and not f.get('Own')):
                if not eq and f.get('Type','string')!='bool' and i+1<len(args):i+=1
                i+=1;continue
            if eq:result.append('--'+n+'='+ (value(n,f,params.get(n)) if re.search(r'<[^>]+>|YOUR_',v) else v))
            else:
                result.append(a)
                if f.get('Type')!='bool' and i+1<len(args) and not args[i+1].startswith('--'):
                    i+=1;v=args[i];result.append(value(n,f,params.get(n)) if re.search(r'<[^>]+>|YOUR_',v) else v)
        else:result.append('1001' if re.search(r'[<>]|YOUR_',a) else a)
        i+=1
    present={a.split('=')[0].lstrip('-') for a in result if a.startswith('--')}
    for n,f in flags.items():
        p=params.get(n,{})
        if (n not in GLOBAL or f.get('Own')) and n not in present and (f.get('Required') or p.get('required') or p.get('cli_required')):result+=['--'+n,value(n,f,p)]
    for n,p in params.items():
        if n not in flags and n not in present and p.get('required'):result+=['--'+n,value(n,None,p)]
    if not result:
        for arg in entry.get('Use','').split()[1:]:
            if arg.startswith('<'):result.append('1001')
    if category=='server-forbidden':result=['--help']
    if path in RETIRED:result=[]
    if path=='api':result=['GET','/fixture','--base-url','https://api.dingtalk.com']
    if path=='version':result=[]
    for i,arg in enumerate(result[:-1]):
        if arg in ('--file','--input','--input-file','--request-file','--json-file','--plan','--contents-file','--config-file','--file-path','--media-files','--dsl'):
            candidate=result[i+1]
            if candidate!='-' and (candidate.startswith('/') or '..' in pathlib.PurePath(candidate).parts):result[i+1]=pathlib.PurePath(candidate).name
    if path=='doc +script':result=['--command','parse','--node','1001']
    if path in ('pat browser-policy','pat +browser-policy'):
        result=['--enabled=false','--yes'];category='local';reason='request-scoped local policy write (approved decision)'
    if path in ('aitable +url-resolve','dingtalk-tag channel capabilities','pat +browser-policy'):category='local';reason='reviewed local-only implementation, no upstream operation'

    if path in ('calendar +next-event','chat +at-me') and 'start-time' in flags and 'end-time' in flags and not any(a.startswith('--start-time') for a in result):
        unit=flags['start-time'].get('Usage','')
        start,end=('1767312000000','1767315600000') if '毫秒' in unit or flags['start-time'].get('Type','').startswith('int') else ('2026-01-02T03:00:00+08:00','2026-01-02T04:00:00+08:00')
        result+=['--start-time',start,'--end-time',end]
    pending=None
    return {'pending_decision':pending,'path':path,'category':category,'classification_reason':reason,'schema':bool(tool),'schema_availability':(tool or {}).get('availability'),'cobra_hidden':entry.get('Hidden',False),'aliases':entry.get('Aliases',[]),'argv':words+result+(['--yes']+([] if flags.get('format',{}).get('Own') else ['-f','json']) if category=='business' else []),'mock_parameters':{'response_profile':'generic-v1'},'local':None,'server':None,'comparison':'not-run','fixes':[]}

def adapt_candidate(value,arguments,url):
    value=json.loads(json.dumps(value));replacements={}
    def find(v,key):
        if isinstance(v,dict):
            if key in v and isinstance(v[key],(str,int,float)):return v[key]
            for child in v.values():
                hit=find(child,key)
                if hit is not None:return hit
        if isinstance(v,list):
            for child in v:
                hit=find(child,key)
                if hit is not None:return hit
        return None
    if isinstance(arguments,dict):
        for key,wanted in arguments.items():
            if key.endswith('Id') and isinstance(wanted,(str,int,float)):
                old=find(value,key)
                if old is not None:replacements[str(old)]=wanted
        for key in ('messageId','recordId','eventId','taskId','resourceId','nodeId','calendarId','viewId','tableId','baseId','userId','id'):
            if key in arguments:
                old=find(value,'id')
                if old is not None:replacements[str(old)]=arguments[key]
                break
    def walk(v):
        if isinstance(v,dict):return {k:walk(x) for k,x in v.items()}
        if isinstance(v,list):return [walk(x) for x in v]
        if isinstance(v,str):
            if v.startswith(('https://','http://')):return url
            return replacements.get(v,v)
        return v
    return walk(value)

class Mock(http.server.BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1';calls=collections.defaultdict(list);active={};tools=set();overrides={};artifacts={};replays={};replay_counts={};case_paths={};states={};lock=threading.Lock()
    def log_message(self,*_):pass
    def do_CONNECT(self):
        host=self.path.rsplit(':',1)[0].lower()
        if not (host.endswith('.dingtalk.com') or host.endswith('.dingtalk.cn') or host in ('fixture.oss-cn-hangzhou.aliyuncs.com','example.com','example.invalid')):
            self.reply(502,{'error':'unknown external target blocked by owned proxy'});return
        self.send_response(200,'Connection established');self.end_headers();self.wfile.flush()
        secure=self.server.tls.wrap_socket(self.connection,server_side=True)
        self.connection=self.request=secure;self.rfile=secure.makefile('rb');self.wfile=secure.makefile('wb')
        self.close_connection=False;self.handle_one_request()
    def reply(self,status,body,ctype='application/json'):
        data=json.dumps(body).encode() if not isinstance(body,bytes) else body
        self.send_response(status);self.send_header('Content-Type',ctype);self.send_header('Content-Length',str(len(data)));self.end_headers()
        try:self.wfile.write(data)
        except (BrokenPipeError,ConnectionResetError):pass
    def dispatch(self):
        if self.path.endswith('/cli/dws/gray'):
            self.reply(200,{'grayProducts':['ec'],'grayCommands':[],'ttlSeconds':300})
            return
        if self.headers.get('Transfer-Encoding','').lower()=='chunked':
            chunks=[];total=0
            while True:
                size=int(self.rfile.readline().split(b';',1)[0],16)
                if not size:
                    while self.rfile.readline() not in (b'\r\n',b'\n',b''):pass
                    break
                total+=size
                if total>64<<20:raise ValueError('Mock input exceeds 64 MiB')
                chunks.append(self.rfile.read(size));self.rfile.read(2)
            raw=b''.join(chunks)
        else:raw=self.rfile.read(int(self.headers.get('Content-Length','0')))
        try:body=json.loads(raw or b'{}')
        except ValueError:body={'raw':raw.decode(errors='replace'),'size':len(raw),'sha256':hashlib.sha256(raw).hexdigest()}
        if self.headers.get('Content-Type','').startswith('multipart/form-data'):
            from email.parser import BytesParser
            from email.policy import default
            mime=BytesParser(policy=default).parsebytes(('Content-Type: '+self.headers['Content-Type']+'\r\nMIME-Version: 1.0\r\n\r\n').encode()+raw)
            body={'multipart':[]}
            for part in mime.iter_parts():
                payload=part.get_payload(decode=True) or b''
                item={'name':part.get_param('name',header='content-disposition'),'filename':part.get_filename(),'size':len(payload),'sha256':hashlib.sha256(payload).hexdigest()}
                if not item['filename']:item['value']=payload.decode()
                body['multipart'].append(item)
        marker=self.headers.get('Authorization','').removeprefix('Bearer ') or self.headers.get('x-user-access-token','') or self.headers.get('x-acs-dingtalk-access-token','')
        for header_value in self.headers.values():
            correlation=re.search(r'fixture-[0-9a-f]{12}-(?:local|server)',header_value)
            if correlation:marker=correlation.group(0);break
        if not marker:
            correlation=re.search(r'fixture-[0-9a-f]{12}-(?:local|server)',json.dumps(body))
            if correlation:marker=correlation.group(0)
        match=re.search(r'(fixture-[0-9a-f]+-(?:local|server))',self.path)
        if match:marker=match.group(1)
        if re.fullmatch(r'fixture-[0-9a-f]{12}',marker):marker=self.active.get(marker[8:],marker)
        body=body if isinstance(body,dict) else {'raw_body':body}
        params=body.get('params') or {}
        resource=re.search(r'/artifact/([0-9a-f]{12})',self.path)
        if resource:
            marker=self.active.get(resource.group(1),marker)
            if self.command=='PUT':
                with self.lock:self.artifacts[resource.group(1)]=raw
        with self.lock:self.calls[marker].append({'method':self.command,'path':self.path,'tool':params.get('name'),'arguments':params.get('arguments',body),'mcp_method':body.get('method') if isinstance(body,dict) else None,'header_names':sorted(self.headers.keys())})
        url='https://fixture.oss-cn-hangzhou.aliyuncs.com/artifact/'+marker.removeprefix('fixture-').split('-')[0]
        if body.get('method')=='tools/call':
            ident=marker.removeprefix('fixture-').split('-')[0]
            with self.lock:
                frame=self.replays.get(ident)
                key=(marker,params.get('name'));index=self.replay_counts.get(key,0);self.replay_counts[key]=index+1
            if frame:
                response=replay.rpc_result(frame,params.get('name'),index,url)
                if response is not None:
                    self.reply(200,{'jsonrpc':'2.0','id':body.get('id'),'result':response});return
        arguments=params.get('arguments') or {}
        current_path=self.case_paths.get(marker.removeprefix('fixture-').split('-')[0],'')
        record={'id':'1001','name':'fixture','title':'fixture','text':'fixture','content':'fixture','type':'text','status':'SUCCESS','success':True,'code':0,'errcode':0,'userId':'1001','unionId':'1001','openId':'1001','docId':'1001','dentryId':1001,'spaceId':1001,'baseId':'1001','tableId':'1001','sheetId':'1001','recordId':'1001','taskId':'1001','jobId':'1001','messageId':'1001','conversationId':'cid-fixture','openConversationId':'cid-fixture','email':'fixture@example.invalid','fileName':'fixture.txt','url':url,'downloadUrl':url,'resourceUrl':url,'uploadUrl':url,'presignedUrl':url,'uploadKey':'fixture','hasMore':False,'nextCursor':'','createdAt':'2026-01-02T03:00:00Z'}
        if isinstance(arguments,dict):
            for key,val in arguments.items():
                camel=re.sub(r'_([a-z])',lambda m:m.group(1).upper(),key)
                if camel in record and not isinstance(val,(dict,list)):record[camel]=val
            for kind in ('base','table','view','record','calendar','event','user','message','task','doc','space','dentry','folder'):
                if kind in str(params.get('name','')) and kind+'Id' in record:record['id']=record[kind+'Id']
        record.update(fileUrl=url,ossUrl=url,uploadId='1001',sourceType='person',senderOpenDingTalkId='DAAAAAAAAAAAiE',openMessageId='1001',baseName='fixture',tableName='fixture',viewName='fixture',dashboardName='fixture',chartId='1001',dashboardId='1001',widgetId='1001',pageId='1001',fieldName='fixture',fieldType='text',openDingTalkId='DAAAAAAAAAAAiE',sessionId='1001',mcpURL=url,poolCode='1001',fieldId='1001',resourceId=arguments.get('resourceId','11111111-1111-4111-8111-111111111111'),tagId='1001',labelId='1001',blockId='1001',nodeId='1001',markdown='# fixture',jsonml='["p",{"uuid":"1001"},"fixture"]')
        if isinstance(arguments,dict):
            for key in ('messageId','recordId','eventId','taskId','resourceId','nodeId','docId','folderId','calendarId','viewId','tableId','baseId','spaceId','userId','id'):
                if key in arguments:record['id']=arguments[key];break
        if current_path.startswith('markdown '):record['fileName']='fixture.md'
        if current_path.startswith('html '):record['fileName']='fixture.html'
        data=dict(record)
        for key in ('items','itemList','list','records','rows','data','dataList','users','calendars','events','tasks','messages','files','folders','fields','tables','sheets','emailAccounts','views','widgets','dashboards','pools','departments','nodes','comments','attachments','bases','candidates','rules','resourceUrls'):data[key]=[record]
        data.update(hasMore=False,hasNext=False,hasFinish=True,nextCursor='',nextToken='',cursor='',total=1,totalCount=1,page=1,pageSize=20,headers={'Authorization':'OSS fixture','x-oss-date':'2026-01-02T03:00:00Z'},resourceUrls=[url])
        for key in ('event','calendar','user','profile','item','message'):data[key]=record
        payload=dict(data,result=dict(data),data=dict(data))
        if params.get('name') in ('list_op_contract_fields','list_user_rules','list_goal_templates'):payload['content']=[record]
        if 'hrbrain' in self.path:payload['content']=dict(data)
        if params.get('name') in ('enterprise_person_search','query_check_record','query_check_result','query_at_approve_template','get_leave_balance_records_v2','getScheduleByRange','query_user_approve','get_leave_types'):
            payload['result']=[record]
        if params.get('name') in ('create_aicard_template','update_aicard_template'):payload={'success':True,'templateId':arguments.get('templateId','1001'),'version':'1'}
        if params.get('name')=='get_aicard_template':payload={'success':True,'file':json.dumps([{'version':'v1.0','createSurface':{'surfaceId':'s','catalogId':'https://dingtalk.com/card/a2ui/catalogs/public/catalog.json','dataModel':{}}},{'version':'v1.0','updateComponents':{'surfaceId':'s','components':[{'id':'root','component':'Text','text':'fixture'}]}}])}
        if params.get('name')=='otable_pg_list_tables':payload=[]
        if params.get('name')=='pat.batch_plan':payload={'data':{'allGranted':True,'selectedScopes':[]}}
        if params.get('name')=='batch_ding_decrypt_messages':payload={'success':True,'result':{'items':[{'messageId':'manual','status':'success','plaintextContent':'fixture','keyVersion':9}]}}
        with self.lock: specific=fixtures_mock.response(current_path,params.get('name'),arguments,url,self.states.setdefault(marker,{}))
        if specific is not None:payload=specific
        if current_path.startswith('ec ') and params.get('name')=='get_mcp_server_url':
            payload={'success':True,'result':{'mcpURL':'https://mcp-gw.dingtalk.com/fixture-ec'}}
        ident=marker.removeprefix('fixture-').split('-')[0]
        chosen=self.overrides.get(ident,{}).get(params.get('name'))
        if chosen is not None:payload=adapt_candidate(chosen['value'],arguments,url)
        if body.get('method')=='initialize':self.reply(200,{'jsonrpc':'2.0','id':body.get('id'),'result':{'protocolVersion':'2024-11-05','capabilities':{},'serverInfo':{'name':'fixture','version':'1'}}});return
        if body.get('method')=='tools/list':self.reply(200,{'jsonrpc':'2.0','id':body.get('id'),'result':{'tools':[{'name':n,'description':'owned mock operation','inputSchema':{'type':'object','properties':{'autoCreate':{'type':'boolean'}}} if n in ('get_app','list_app_pages') else {'type':'object','properties':{'contextSetId':{'type':'string'},'learningMethods':{'type':'array','items':{'type':'string'}}}} if n in ('context_set_create','context_set_learning_upgrade') else {'type':'object'}} for n in sorted(self.tools)]}});return
        if body.get('jsonrpc') or body.get('method')=='tools/call':self.reply(200,{'jsonrpc':'2.0','id':body.get('id',3),'result':{'content':[{'type':'text','text':json.dumps(payload)}]}});return
        if self.path=='/v1.0/assistant/skills/upload':self.reply(200,{'success':True,'data':{'fileUrl':url}});return
        if self.command=='GET' and self.path.startswith('/artifact/'):self.reply(200,self.artifacts.get(resource.group(1),fixtures_mock.artifact(current_path)) if resource else fixtures_mock.artifact(current_path),'application/octet-stream');return
        self.reply(200,payload)
    do_GET=do_POST=do_PUT=do_PATCH=do_DELETE=dispatch

def execute_cases(args,cases):
    if sys.platform!='darwin':raise RuntimeError('requires reviewed Darwin loopback-only sandbox-exec containment')
    wrapper=['/usr/bin/sandbox-exec','-p','(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote ip "localhost:*"))(deny process-exec (literal "/usr/bin/open"))(deny process-exec (literal "/usr/bin/osascript"))(deny appleevent-send)']
    guard=subprocess.run(wrapper+[sys.executable,'-c','import socket,errno; s=socket.socket(); s.settimeout(1); raise SystemExit(0 if s.connect_ex(("203.0.113.1",443))==errno.EPERM else 1)'],capture_output=True)
    if guard.returncode:raise RuntimeError('network containment self-test failed')
    print('PASS network containment: non-loopback connect denied EPERM',flush=True)
    mock=http.server.ThreadingHTTPServer(('127.0.0.1',0),Mock);mock.tls=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER);mock.tls.load_cert_chain(args.tls+'.pem',args.tls+'.key');thread=threading.Thread(target=mock.serve_forever);thread.start()
    endpoint='http://127.0.0.1:'+str(mock.server_port)
    try:
      with tempfile.TemporaryDirectory(prefix='dws-all-') as tmp:
        root=pathlib.Path(tmp).resolve();jail=root/'jail';jail.mkdir();home=root/'home';home.mkdir();owned_tmp=root/'tmp';owned_tmp.mkdir()
        env={k:v for k,v in os.environ.items() if k in ('PATH','TMPDIR','TMP','TEMP','LANG','LC_ALL','TZ','GOMAXPROCS','SYSTEMROOT','WINDIR','PATHEXT')}
        env.update(TMPDIR=str(owned_tmp),HOME=str(home),DWS_CONFIG_DIR=str(home/'config'),DWS_CACHE_DIR=str(home/'cache'),DWS_KEYCHAIN_DIR=str(home/'keychain'),DWS_KEYCHAIN_TEST_NAMESPACE=str(home),DWS_DISABLE_KEYCHAIN='1',DO_NOT_TRACK='1',DWS_NO_UPDATE_CHECK='1',DWS_CONNECT_NO_INSTALL='1',DWS_ALLOW_HTTP_ENDPOINTS='1',DWS_TRUSTED_DOMAINS='127.0.0.1,mcp.dingtalk.com,mcp-gw.dingtalk.com,fixture.oss-cn-hangzhou.aliyuncs.com,api.dingtalk.com,oapi.dingtalk.com',DWS_CA_BUNDLE=args.tls+'.pem',NO_COLOR='1',DWS_PROXY=endpoint,DWS_NO_PROXY='')
        local_home=root/'local-home';local_home.mkdir()
        seed_env=dict(os.environ,DWS_ALL_COMMANDS_LOCAL_HOME=str(local_home));seed_env.pop('CODEX_HOME',None)
        seeded=subprocess.run([args.go,'test','./internal/app','-run','^TestAllCommandsSeedLocalProfile$','-count=1','-v'],cwd=args.repo,env=seed_env,capture_output=True,text=True)
        pathlib.Path(args.output+'.auth-seed.log').write_text(seeded.stdout+seeded.stderr)
        if seeded.returncode:raise RuntimeError('synthetic local auth fixture seed failed')
        binding_config=local_home/'config'/'digital-employees';binding_config.mkdir(parents=True,exist_ok=True)
        binding={'schemaVersion':1,'agentUuid':'1001','dwsProfile':'fixture-corp:1001','operatorOpenDingTalkId':'DAAAAAAAAAAAiE','channel':'dsh','bindingRevision':1,'bindingState':'bound','desiredState':'running'}
        (binding_config/(hashlib.sha256(b'fixture-corp:1001').hexdigest()+'.json')).write_text(json.dumps(binding))
        cfg=home/'config';cfg.mkdir(parents=True,exist_ok=True)
        (cfg/'profiles.json').write_text(json.dumps({'version':2,'currentProfile':'fixture-corp:1001','profiles':[{'name':'fixture','corpId':'fixture-corp','corpName':'Fixture','userId':'1001','userName':'Fixture'}]}))
        (cfg/'pat_policy.json').write_text('{"default":{"openBrowser":false}}')
        for product in {c['path'].split()[0] for c in cases}|{'aitable-helper'}:env['DINGTALK_'+product.upper().replace('-','_')+'_MCP_URL']=endpoint+'/'+product
        with socket.socket() as port:port.bind(('127.0.0.1',0));number=port.getsockname()[1]
        target='http://127.0.0.1:'+str(number);log=open(args.output+'.server.log','w')
        proc=subprocess.Popen(wrapper+[args.binary,'serve','--listen','127.0.0.1:'+str(number),'--fs-mode','jailed','--fs-root',str(jail),'--max-concurrency','16','--default-timeout','3s'],env=env,cwd=jail,stdin=subprocess.DEVNULL,stdout=log,stderr=log)
        try:
            deadline=time.monotonic()+20
            while True:
                try:
                    with urllib.request.urlopen(target+'/readyz',timeout=.5) as r:
                        if r.status==200:break
                except Exception:
                    if proc.poll() is not None:raise RuntimeError('serve exited')
                    if time.monotonic()>deadline:raise RuntimeError('readiness timeout')
                    time.sleep(.05)
            def call(case):
                ident=hashlib.sha256(case['path'].encode()).hexdigest()[:12];cwd=jail/ident;cwd.mkdir(exist_ok=True)
                def reset():
                    for child in cwd.iterdir():
                        if child.is_dir() and not child.is_symlink():shutil.rmtree(child)
                        else:child.unlink()
                    prepare(case,cwd)
                    replay.write_files(case,cwd)
                    (cwd/'fixture.txt').write_text('fixture\n');(cwd/'fixture.md').write_text('# fixture\n');(cwd/'fixture.json').write_text('{"title":"fixture","text":"fixture","content":"fixture","items":[]}')
                with Mock.lock:
                    Mock.overrides.pop(ident,None)
                    if case.get('fixture_seed') and case.get('mock_parameters',{}).get('response_overrides'):Mock.overrides[ident]=json.loads(json.dumps(case['mock_parameters']['response_overrides']))
                    if case.get('recorded_fixture'):Mock.replays[ident]=case['recorded_fixture']
                    else:Mock.replays.pop(ident,None)
                argv=[s.replace('{MOCK}',endpoint) for s in case['argv']]
                def files_from_args():
                    for i,arg in enumerate(argv[:-1]):
                        if arg in ('--file','--input','--input-file','--request-file','--json-file','--plan','--contents-file','--config-file','--file-path','--media-files','--dsl'):
                            filename=argv[i+1]
                            if filename=='-' or filename.startswith(('{','[')):continue
                            path=cwd/filename
                            if not path.resolve().is_relative_to(cwd):raise RuntimeError('fixture input escapes case directory')
                            path.parent.mkdir(parents=True,exist_ok=True)
                            if path.exists():continue
                            if path.suffix.lower()=='.png':
                                def chunk(k,b):return struct.pack('>I',len(b))+k+b+struct.pack('>I',zlib.crc32(k+b)&0xffffffff)
                                path.write_bytes(b'\x89PNG\r\n\x1a\n'+chunk(b'IHDR',struct.pack('>IIBBBBB',1,1,8,2,0,0,0))+chunk(b'IDAT',zlib.compress(b'\x00\xff\x00\x00'))+chunk(b'IEND',b''))
                            elif path.suffix=='.json':
                                if case['path']=='aicard chart build':content={'specVersion':'1.0','presetId':'G26','title':'Score','data':{'kind':'measure','name':'Score','value':5,'min':0,'max':10}}
                                elif case['path'].startswith('aicard '):content=[{'version':'v1.0','createSurface':{'surfaceId':'s','catalogId':'https://dingtalk.com/card/a2ui/catalogs/public/catalog.json','dataModel':{}}},{'version':'v1.0','updateComponents':{'surfaceId':'s','components':[{'id':'root','component':'Text','text':'fixture'}]}}]
                                else:content={}
                                path.write_text(json.dumps(content))
                            elif path.suffix=='.csv':path.write_text('f1\nfixture\n')
                            elif path.suffix=='.pdf':path.write_bytes(b'%PDF-1.4\nfixture\n%%EOF\n')
                            else:path.write_text('# fixture\n')
                for mode in ('local','server'):
                    reset();files_from_args();marker='fixture-'+ident+'-'+mode;token='fixture-'+ident;start=time.monotonic()
                    with Mock.lock:Mock.calls[marker]=[];Mock.active[ident]=marker;Mock.artifacts.pop(ident,None);Mock.states[marker]={};Mock.replay_counts={k:v for k,v in Mock.replay_counts.items() if k[0]!=marker}
                    for arg in argv:
                        if arg.startswith('@') and len(arg)>1:
                            path=cwd/arg[1:]
                            if not path.resolve().is_relative_to(cwd):raise RuntimeError('fixture @file escapes jail')
                            path.parent.mkdir(parents=True,exist_ok=True)
                            if not path.exists():path.write_text('# fixture\n')
                    if mode=='local':
                        e=dict(env,DWS_TOKEN=token,DINGTALK_TRACE_ID=marker,HOME=str(local_home),DWS_CONFIG_DIR=str(local_home/'config'),DWS_CACHE_DIR=str(local_home/'cache'),DWS_KEYCHAIN_DIR=str(local_home/'keychain'),DWS_KEYCHAIN_TEST_NAMESPACE=str(local_home))
                        # Cached product discovery must start cold in both modes.
                        # Other CLI processes can write profile-specific gray grants.
                        if case['path'] in ('help','--help','schema'):
                            e['DWS_CONFIG_DIR']=str(root/('presentation-'+ident))
                        if case['path']=='aitable +build-plan-verify':
                            prerequisite=[a.replace('+build-plan-verify','+build-plan') for a in argv]
                            pp=subprocess.run(wrapper+[args.binary]+prerequisite+['--token='+token],env=e,cwd=cwd,text=True,capture_output=True,timeout=args.timeout)
                            with Mock.lock:
                                case.setdefault('prerequisites',{})[mode]={'argv':prerequisite,'exit_code':pp.returncode,'requests':list(Mock.calls[marker]),'stdout':pp.stdout,'stderr':pp.stderr};Mock.calls[marker]=[]
                            if pp.returncode:raise RuntimeError('build-plan prerequisite failed')
                        try:
                            p=subprocess.run(wrapper+[args.binary]+argv+(['--token='+token] if case['category']=='business' and not case.get('pending_decision') else []),env=e,cwd=cwd,input=case.get('stdin',''),text=True,capture_output=True,timeout=args.timeout)
                            result={'exit_code':p.returncode,'stdout':p.stdout,'stderr':p.stderr}
                        except subprocess.TimeoutExpired:result={'exit_code':124,'stdout':'','stderr':'fixture process timeout'}
                        status=None
                        attempts=[];tried={};budget=args.adapt
                        while result['exit_code']!=0 and budget>0 and case['category']=='business' and not case.get('recorded_fixture'):
                            with Mock.lock:recent=list(Mock.calls.get(marker,[]))
                            tool=next((c['tool'] for c in reversed(recent) if c.get('tool')),None)
                            options=args.candidates.get(tool,[]);index=tried.get(tool,0)
                            if not tool or index>=len(options):break
                            candidate=options[index];tried[tool]=index+1;budget-=1
                            attempts.append({'exit_code':result['exit_code'],'upstream_hits':len(recent),'candidate_tool':tool,'next_source':candidate['source'],'next_line':candidate['line']})
                            with Mock.lock:Mock.overrides.setdefault(ident,{})[tool]=candidate;Mock.calls[marker]=[]
                            try:
                                p=subprocess.run(wrapper+[args.binary]+argv+(['--token='+token] if case['category']=='business' and not case.get('pending_decision') else []),env=e,cwd=cwd,input=case.get('stdin',''),text=True,capture_output=True,timeout=args.timeout)
                                result={'exit_code':p.returncode,'stdout':p.stdout,'stderr':p.stderr}
                            except subprocess.TimeoutExpired:result={'exit_code':124,'stdout':'','stderr':'fixture process timeout'}
                        if attempts and result['exit_code']!=0:
                            with Mock.lock:Mock.overrides.pop(ident,None);Mock.calls[marker]=[]
                            try:
                                p=subprocess.run(wrapper+[args.binary]+argv+(['--token='+token] if case['category']=='business' else []),env=e,cwd=cwd,input=case.get('stdin',''),text=True,capture_output=True,timeout=args.timeout)
                                result={'exit_code':p.returncode,'stdout':p.stdout,'stderr':p.stderr}
                            except subprocess.TimeoutExpired:result={'exit_code':124,'stdout':'','stderr':'fixture process timeout'}
                        if attempts:case['fixture_attempts']=attempts
                        if ident in Mock.overrides:case['mock_parameters']['response_overrides']=Mock.overrides[ident]
                    if mode=='server':
                        if case['path']=='aitable +build-plan-verify':
                            prerequisite=[a.replace('+build-plan-verify','+build-plan') for a in argv]
                            preq=urllib.request.Request(target+'/v1/exec',data=json.dumps({'argv':prerequisite,'cwd':str(cwd),'timeout_ms':int(args.timeout*1000)}).encode(),headers={'Content-Type':'application/json','Authorization':'Bearer '+token,'X-Dws-Auth-Type':'oauth','X-Dws-Corp-Id':'fixture-corp','X-Dws-User-Id':'1001','X-Dingtalk-Trace-Id':marker})
                            with urllib.request.urlopen(preq,timeout=args.timeout+2) as r:pr=json.load(r)
                            with Mock.lock:
                                case.setdefault('prerequisites',{})[mode]=dict(pr,argv=prerequisite,requests=list(Mock.calls[marker]));Mock.calls[marker]=[]
                            if pr['exit_code']:raise RuntimeError('build-plan prerequisite failed')
                        body=json.dumps({'argv':case['path'].split() if case['category']=='server-forbidden' else argv,'cwd':str(cwd),'stdin':case.get('stdin',''),'timeout_ms':int(args.timeout*1000)}).encode()
                        req=urllib.request.Request(target+'/v1/exec',data=body,headers={'Content-Type':'application/json','Authorization':'Bearer '+token,'X-Dws-Auth-Type':'oauth','X-Dws-Corp-Id':'fixture-corp','X-Dws-User-Id':'1001','X-Dingtalk-Trace-Id':marker})
                        try:
                            with urllib.request.urlopen(req,timeout=args.timeout+2) as r:status=r.status;result=json.load(r)
                        except urllib.error.HTTPError as e:status=e.code;result=json.load(e)
                        except Exception as e:status=None;result={'exit_code':124,'stdout':'','stderr':'fixture HTTP failure: '+type(e).__name__}
                    if case['path']=='aicard chart build' and result.get('exit_code')==0:
                        card=json.loads(result.get('stdout') or '{}')
                        surface=card['data']['surfaceId']
                        if not re.fullmatch(r'chart-[0-9a-f]{32}',surface):raise RuntimeError('unexpected generated surface identifier')
                        case.setdefault('generated_surface_ids',{})[mode]=surface
                        out=argv[argv.index('--out')+1]
                        artifact_path=(cwd/(out+'.artifact.json')).resolve()
                        if not artifact_path.is_relative_to(cwd):raise RuntimeError('chart artifact outside owned case')
                        artifact_text=artifact_path.read_text().replace(surface,'{GENERATED_SURFACE_ID}')
                        artifact_digest=hashlib.sha256(json.dumps(json.loads(artifact_text),sort_keys=True).encode()).hexdigest()
                        case.setdefault('generated_artifacts',{})[mode]=artifact_digest
                    artifact=None
                    if case['path']=='doc +media-preview' and result.get('exit_code')==0:
                        preview=json.loads(result.get('stdout') or '{}')['data']['previewPath']
                        artifact_path=pathlib.Path(preview).resolve()
                        if not artifact_path.is_relative_to(root):raise RuntimeError('preview artifact escapes owned test root')
                        artifact=hashlib.sha256(artifact_path.read_bytes()).hexdigest()
                        case.setdefault('transient_artifacts',{})[mode]={'path':preview,'sha256':artifact}
                    with Mock.lock:calls=list(Mock.calls.get(marker,[]))
                    compare.capture_witnesses(case,mode,calls,result,root)
                    result={k:result.get(k) for k in ('exit_code','stdout','stderr')};result.update(http_status=status,upstream_hits=len(calls),requests=calls,success=result['exit_code']==0,duration_ms=round((time.monotonic()-start)*1000,3));case[mode]=result
                a,b=case['local'],case['server']
                def norm(s):
                    s=compare.text(case,s)
                    for surface_id in case.get('generated_surface_ids',{}).values():s=s.replace(surface_id,'{GENERATED_SURFACE_ID}')
                    for item in case.get('transient_artifacts',{}).values():s=s.replace(item['path'],'{PREVIEW}/'+pathlib.Path(item['path']).name)
                    s=s.replace(str(cwd),'{CWD}').replace(endpoint,'{MOCK}').replace('fixture-'+ident+'-local','{TOKEN}').replace('fixture-'+ident+'-server','{TOKEN}')
                    try:return compare.normalize(case,clean(json.loads(s)))
                    except ValueError:return s.strip()
                same=compare.witnesses_match(case) and (not case.get('generated_artifacts') or len(case['generated_artifacts'])==2 and len(set(case['generated_artifacts'].values()))==1) and (not case.get('transient_artifacts') or len({v['sha256'] for v in case['transient_artifacts'].values()})==1 and len(case['transient_artifacts'])==2) and a['exit_code']==b['exit_code'] and norm(a['stdout'])==norm(b['stdout']) and norm(json.dumps([{k:v for k,v in r.items() if k!='header_names'} for r in a['requests']],sort_keys=True))==norm(json.dumps([{k:v for k,v in r.items() if k!='header_names'} for r in b['requests']],sort_keys=True))
                case['comparison']='consistent' if same else 'different'
                if case['category']=='server-forbidden':case['pass']=a['exit_code']==0 and b['http_status']==403 and b['upstream_hits']==0
                elif case['path'] in RETIRED:case['pass']=same and a['exit_code']!=0 and a['upstream_hits']==b['upstream_hits']==0 and all('command_retired' in r['stdout']+r['stderr'] for r in (a,b))
                elif case.get('expected_failure'):case['pass']=same and a['exit_code']!=0 and a['upstream_hits']==b['upstream_hits']==0 and all(case['expected_failure'] in r['stdout']+r['stderr'] for r in (a,b))
                elif case['category']=='local':case['pass']=same and a['success'] and b['success']
                else:case['pass']=same and a['success'] and b['success'] and a['upstream_hits']>0 and b['upstream_hits']>0
                return case
            def with_recordings(case):
                if case['category']!='business' or case['path'] in ('aitable +build-plan','aitable +build-plan-verify'):return call(case)
                attempts=[];best=None
                if case.get('fixture_seed'):
                    result=call(case)
                    if result['pass']:return result
                for frame in args.recordings.get(case['path'],[])[:args.recording_attempts]:
                    candidate=replay.variant(case,frame)
                    try:result=call(candidate)
                    except Exception as exc:
                        attempts.append({'source':frame['source'],'fixture_error':str(exc)});continue
                    if result['local']['exit_code']==result['server']['exit_code']==0:best=result
                    attempts.append({'source':frame['source'],'local_exit':result['local']['exit_code'],'server_exit':result['server']['exit_code'],'pass':result['pass']})
                    if result['pass']:
                        case.clear();case.update(result);case['recording_attempts']=attempts
                        return case
                result=call(case)
                if not result['pass'] and best is not None:result=best
                result['recording_attempts']=attempts
                return result
            selected_paths={c['path'] for c in json.loads(pathlib.Path(args.failed_from).read_text()) if c.get('local') is not None and not c.get('pass')} if args.failed_from else None
            selected=[c for c in cases if (not args.match or re.search(args.match,c['path'])) and (selected_paths is None or c['path'] in selected_paths)]
            with concurrent.futures.ThreadPoolExecutor(max_workers=args.jobs) as pool:
                # Only the coordinator mutates cases while serializing checkpoints.
                futures={pool.submit(with_recordings,copy.deepcopy(c)):c for c in selected}
                for completed,f in enumerate(concurrent.futures.as_completed(futures),1):
                    
                    c=futures[f]
                    try:
                        result=f.result()
                        c.clear()
                        c.update(result)
                    except Exception as exc:
                        c['fixture_error']=str(exc);c['pass']=False
                    print(('PASS' if c['pass'] else 'FAIL')+' '+c['path']+' local='+str((c.get('local') or {}).get('exit_code'))+'/'+str((c.get('local') or {}).get('upstream_hits'))+' server='+str((c.get('server') or {}).get('exit_code'))+'/'+str((c.get('server') or {}).get('upstream_hits')),flush=True)
                    if completed%25==0:pathlib.Path(args.output).write_text(json.dumps(cases,ensure_ascii=False,indent=2)+'\n')
            pathlib.Path(args.output).write_text(json.dumps(cases,ensure_ascii=False,indent=2)+'\n')
        finally:
            if proc.poll() is None:proc.send_signal(signal.SIGTERM)
            try:proc.wait(timeout=20)
            except subprocess.TimeoutExpired:proc.kill();proc.wait();raise
            log.close()
    finally:
        pathlib.Path(args.output+'.unmatched.json').write_text(json.dumps(Mock.calls.get('',[]),ensure_ascii=False,indent=2))
        mock.shutdown();mock.server_close();thread.join()

def main():
    p=argparse.ArgumentParser();p.add_argument('--inventory',required=True);p.add_argument('--schema',required=True);p.add_argument('--tls',required=True);p.add_argument('--output',required=True);p.add_argument('--binary',default='./dws');p.add_argument('--execute',action='store_true');p.add_argument('--match',default='');p.add_argument('--recordings',default='');p.add_argument('--case-seed',default='',help='previous positive fixtures only; every case is still executed again');p.add_argument('--recording-attempts',type=int,default=16);p.add_argument('--failed-from',default='',help='debug subset only; omitted rows remain unexecuted/nonzero');p.add_argument('--jobs',type=int,default=4);p.add_argument('--candidates',default='');p.add_argument('--discovery',default='',help='explicit JSON array of Mock advertised tool names');p.add_argument('--adapt',type=int,default=8);p.add_argument('--go',default='go');p.add_argument('--repo',default='.');p.add_argument('--timeout',type=float,default=8);args=p.parse_args();args.binary=str(pathlib.Path(args.binary).resolve());args.tls=str(pathlib.Path(args.tls).resolve());args.repo=str(pathlib.Path(args.repo).resolve())
    args.recordings=replay.load(args.recordings)
    args.case_seed={c['path']:c for c in json.loads(pathlib.Path(args.case_seed).read_text()) if c.get('fixture_validated') or c.get('pass')} if args.case_seed else {}
    args.candidates=json.loads(pathlib.Path(args.candidates).read_text()) if args.candidates else {}
    args.candidates={tool:[c for c in options if isinstance(c['value'],dict)] for tool,options in args.candidates.items()}
    for options in args.candidates.values():
        def score(candidate):
            text=json.dumps(candidate['value']).lower()
            penalty=sum(text.count(w) for w in ('\"bad\"','denied','malformed','future','wrong','missing'))
            return (penalty, -len(text))
        options.sort(key=score)
    inventory=json.loads(pathlib.Path(args.inventory).read_text());schema=json.loads(pathlib.Path(args.schema).read_text());tools={t['cli_path']:t for product in schema['products'] for t in product['tools']};nodes={e['Path']:e for e in inventory}
    paths={e['Path'] for e in inventory if e['Leaf'] and e['Runnable'] and not e.get('Hidden')}|set(tools)
    Mock.tools={t.get('name','') for t in tools.values()}|set(args.candidates)
    Mock.tools.update(call['tool'] for frames in args.recordings.values() for frame in frames for call in frame['calls'])
    Mock.tools.update(call['tool'] for case in args.case_seed.values() for call in case.get('recorded_fixture',{}).get('calls',[]))
    Mock.tools.update(tool for case in args.case_seed.values() for tool in case.get('mock_parameters',{}).get('response_overrides',{}))
    if args.discovery:
        Mock.tools.update(json.loads(pathlib.Path(args.discovery).read_text()))
    for presentation in ('help','--help','--version'):
        paths.add(presentation);nodes[presentation]={'Path':presentation,'Use':presentation,'Flags':[],'Aliases':[]}
    cases=[make_case(nodes.get(path,{'Path':path}),tools.get(path)) for path in sorted(paths)]
    for case in cases:
        configure(case)
        if case['path']=='ec source validate':
            case['argv'].remove('--local-only')
            case['argv']+=['--context-set','fixture']
        if case['path'] in ('ec space upgrade','ec task refresh-policy status','ec task refresh-policy update'):
            case['argv'][case['argv'].index('--context-set')+1]='12345678-1234-4234-8234-123456789abc'
        if case['path']=='ec task status-batch':case['argv'][case['argv'].index('1001')]='1002'
        if case['path'] in ('ec source rm','ec retry','ec write','ec rm','ec mkdir','ec acl set','ec acl grant','ec acl revoke','ec acl update'):case['argv']+=['--idempotency-key','fixture-key']
        if case['path']=='ec add-resource':case['argv'][case['argv'].index('--source')+1]='https://alidocs.dingtalk.com/i/nodes/FixtureDocument123456'
        if case['path']=='ec put-batch':case['argv']=['ec','put-batch','--context-set','fixture','--files','a.txt','--files','b.txt','--concurrency','1','--yes','-f','json']
        seed=args.case_seed.get(case['path'])
        if seed and seed['category']==case['category'] and case['category']!='server-forbidden':
            for key in ('argv','stdin','mock_parameters','recorded_fixture'):
                if key in seed:case[key]=json.loads(json.dumps(seed[key]))
            case['fixture_seed']=True
        # An implicit clock can tick between the two independent executions.
        if case['path']=='chat message list' and '--time' not in case['argv']:
            case['argv']+=['--time','2026-12-01 10:00:00']
        if case['path'] in ('help','--help','--version'):
            case['category']='local';case['argv']=[case['path']];case['classification_reason']='Cobra runtime help or root presentation flag';case['record_kind']='runtime-presentation'

    Mock.case_paths={hashlib.sha256(case['path'].encode()).hexdigest()[:12]:case['path'] for case in cases}
    pathlib.Path(args.output).write_text(json.dumps(cases,ensure_ascii=False,indent=2)+'\n');print(json.dumps({'total':len(cases),'categories':dict(collections.Counter(c['category'] for c in cases))}),flush=True)
    if args.execute:execute_cases(args,cases)
    executed=[c for c in cases if c.get('local') is not None];failed=[c for c in executed if not c.get('pass')];print(json.dumps({'total':len(cases),'executed':len(executed),'passed':len(executed)-len(failed),'failed':len(failed)}),flush=True)
    return 1 if failed or len(executed)!=len(cases) else 0
if __name__=='__main__':raise SystemExit(main())
