#!/usr/bin/env python3
"""Strict opt-in dual-mode runner: validation failures never count as upstream hits."""
import ssl, struct, zlib, shutil, io, zipfile
import argparse, collections, concurrent.futures, hashlib, http.server, json, os, pathlib, re, shlex, signal, socket, subprocess, sys, tempfile, threading, time, urllib.request, urllib.error
FORBIDDEN=('auth','profile','upgrade','plugin','skill','config','cache','completion','event','dev','devapp','serve','audit','doctor','recovery','dingtalk-tag connect','drive sync','drive status','drive pull','drive push')
RETIRED={'chat thread promote','contract review analysis','contract review benefit','contract review create','contract review result'}
GLOBAL={'token','client-id','client-secret','debug','dry-run','fields','format','jq','mock','no-proxy','proxy','output','profile','timeout','verbose','yes','delegator-user-id','delegator-corp-id','delegator-open-dingtalk-id'}
def forbidden(path):return any(path==p or path.startswith(p+' ') for p in FORBIDDEN)
def clean(v):
    if isinstance(v,dict):return {k:clean(x) for k,x in v.items() if k not in ('request_id','duration_ms','trace_id')}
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
    if path=='api':result=['GET','/fixture','--base-url','{MOCK}']
    if path=='version':result=[]
    for i,arg in enumerate(result[:-1]):
        if arg in ('--file','--input','--input-file','--request-file','--json-file','--plan'):
            candidate=result[i+1]
            if candidate!='-' and (candidate.startswith('/') or '..' in pathlib.PurePath(candidate).parts):result[i+1]=pathlib.PurePath(candidate).name
    if path=='doc +script':result=['--command','parse','--node','1001']
    if path in ('pat browser-policy','pat +browser-policy'):result=['--enabled=false']
    if path in ('aitable +url-resolve','dingtalk-tag channel capabilities','pat +browser-policy'):category='local';reason='reviewed local-only implementation, no upstream operation'

    if 'start-time' in flags and 'end-time' in flags and not any(a.startswith('--start-time') for a in result):
        unit=flags['start-time'].get('Usage','')
        start,end=('1767312000000','1767315600000') if '毫秒' in unit or flags['start-time'].get('Type','').startswith('int') else ('2026-01-02T03:00:00+08:00','2026-01-02T04:00:00+08:00')
        result+=['--start-time',start,'--end-time',end]
    pending='webhook_operand_boundary' if path in ('chat +messages-send-by-webhook','chat message send-by-webhook') else 'pat_policy_boundary' if path in ('pat browser-policy','pat +browser-policy') else None
    return {'pending_decision':pending,'path':path,'category':category,'classification_reason':reason,'schema':bool(tool),'schema_availability':(tool or {}).get('availability'),'cobra_hidden':entry.get('Hidden',False),'aliases':entry.get('Aliases',[]),'argv':words+result+(['--yes','-f','json'] if category=='business' else []),'mock_parameters':{'response_profile':'generic-v1'},'local':None,'server':None,'comparison':'not-run','fixes':[]}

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
    protocol_version='HTTP/1.1';calls=collections.defaultdict(list);active={};tools=set();overrides={};lock=threading.Lock()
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
        raw=self.rfile.read(int(self.headers.get('Content-Length','0')))
        try:body=json.loads(raw or b'{}')
        except ValueError:body={'raw':raw.decode(errors='replace')}
        marker=self.headers.get('Authorization','').removeprefix('Bearer ') or self.headers.get('x-user-access-token','') or self.headers.get('x-acs-dingtalk-access-token','')
        for header_value in self.headers.values():
            correlation=re.search(r'fixture-[0-9a-f]{12}-(?:local|server)',header_value)
            if correlation:marker=correlation.group(0);break
        if not marker:
            correlation=re.search(r'fixture-[0-9a-f]{12}-(?:local|server)',json.dumps(body))
            if correlation:marker=correlation.group(0)
        match=re.search(r'(fixture-[0-9a-f]+-(?:local|server))',self.path)
        if match:marker=match.group(1)
        body=body if isinstance(body,dict) else {'raw_body':body}
        params=body.get('params') or {}
        resource=re.search(r'/artifact/([0-9a-f]{12})',self.path)
        if resource:marker=self.active.get(resource.group(1),marker)
        with self.lock:self.calls[marker].append({'method':self.command,'path':self.path,'tool':params.get('name'),'arguments':params.get('arguments',body),'mcp_method':body.get('method') if isinstance(body,dict) else None,'header_names':sorted(self.headers.keys())})
        url='https://fixture.oss-cn-hangzhou.aliyuncs.com/artifact/'+marker.removeprefix('fixture-').split('-')[0]
        arguments=params.get('arguments') or {}
        record={'id':'1001','name':'fixture','title':'fixture','text':'fixture','content':'fixture','type':'text','status':'SUCCESS','success':True,'code':0,'errcode':0,'userId':'1001','unionId':'1001','openId':'1001','docId':'1001','dentryId':1001,'spaceId':1001,'baseId':'1001','tableId':'1001','sheetId':'1001','recordId':'1001','taskId':'1001','jobId':'1001','messageId':'1001','conversationId':'cid-fixture','openConversationId':'cid-fixture','email':'fixture@example.invalid','fileName':'fixture.txt','url':url,'downloadUrl':url,'resourceUrl':url,'uploadUrl':url,'presignedUrl':url,'uploadKey':'fixture','hasMore':False,'nextCursor':'','createdAt':'2026-01-02T03:00:00Z'}
        if isinstance(arguments,dict):
            for key,val in arguments.items():
                camel=re.sub(r'_([a-z])',lambda m:m.group(1).upper(),key)
                if camel in record and not isinstance(val,(dict,list)):record[camel]=val
            for kind in ('base','table','view','record','calendar','event','user','message','task','doc','space','dentry','folder'):
                if kind in str(params.get('name','')) and kind+'Id' in record:record['id']=record[kind+'Id']
        record.update(poolCode='1001',fieldId='1001',resourceId='1001',tagId='1001',labelId='1001',blockId='1001',nodeId='1001',markdown='# fixture',jsonml='["p",{"uuid":"1001"},"fixture"]')
        if isinstance(arguments,dict):
            for key in ('messageId','recordId','eventId','taskId','resourceId','nodeId','docId','folderId','calendarId','viewId','tableId','baseId','spaceId','userId','id'):
                if key in arguments:record['id']=arguments[key];break
        data=dict(record)
        for key in ('items','list','records','rows','data','users','calendars','events','tasks','messages','files','folders','fields','tables','sheets','emailAccounts','views','widgets','dashboards','pools','departments','nodes','comments','attachments'):data[key]=[record]
        data.update(hasMore=False,nextCursor='',cursor='',total=1)
        for key in ('event','calendar','user','profile','item'):data[key]=record
        payload=dict(data,result=dict(data),data=dict(data))
        if params.get('name') in ('list_op_contract_fields','list_user_rules','list_goal_templates'):payload['content']=[record]
        if 'hrbrain' in self.path:payload['content']=dict(data)
        ident=marker.removeprefix('fixture-').split('-')[0]
        chosen=self.overrides.get(ident,{}).get(params.get('name'))
        if chosen is not None:payload=adapt_candidate(chosen['value'],arguments,url)
        if body.get('method')=='initialize':self.reply(200,{'jsonrpc':'2.0','id':body.get('id'),'result':{'protocolVersion':'2024-11-05','capabilities':{},'serverInfo':{'name':'fixture','version':'1'}}});return
        if body.get('method')=='tools/list':self.reply(200,{'jsonrpc':'2.0','id':body.get('id'),'result':{'tools':[{'name':n,'description':'owned mock operation','inputSchema':{'type':'object'}} for n in sorted(self.tools)]}});return
        if body.get('jsonrpc') or body.get('method')=='tools/call':self.reply(200,{'jsonrpc':'2.0','id':body.get('id',3),'result':{'content':[{'type':'text','text':json.dumps(payload)}]}});return
        if self.command=='GET' and self.path.startswith('/artifact/'):self.reply(200,b'fixture\n','application/octet-stream');return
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
        root=pathlib.Path(tmp).resolve();jail=root/'jail';jail.mkdir();home=root/'home';home.mkdir()
        env={k:v for k,v in os.environ.items() if k in ('PATH','TMPDIR','TMP','TEMP','LANG','LC_ALL','TZ','GOMAXPROCS','SYSTEMROOT','WINDIR','PATHEXT')}
        env.update(HOME=str(home),DWS_CONFIG_DIR=str(home/'config'),DWS_CACHE_DIR=str(home/'cache'),DWS_KEYCHAIN_DIR=str(home/'keychain'),DWS_KEYCHAIN_TEST_NAMESPACE=str(home),DWS_DISABLE_KEYCHAIN='1',DO_NOT_TRACK='1',DWS_NO_UPDATE_CHECK='1',DWS_CONNECT_NO_INSTALL='1',DWS_ALLOW_HTTP_ENDPOINTS='1',DWS_TRUSTED_DOMAINS='127.0.0.1,fixture.oss-cn-hangzhou.aliyuncs.com,api.dingtalk.com,oapi.dingtalk.com',DWS_CA_BUNDLE=args.tls+'.pem',NO_COLOR='1',DWS_PROXY=endpoint,DWS_NO_PROXY='')
        local_home=root/'local-home';local_home.mkdir()
        seed_env=dict(os.environ,DWS_ALL_COMMANDS_LOCAL_HOME=str(local_home));seed_env.pop('CODEX_HOME',None)
        seeded=subprocess.run([args.go,'test','./internal/app','-run','^TestAllCommandsSeedLocalProfile$','-count=1','-v'],cwd=args.repo,env=seed_env,capture_output=True,text=True)
        pathlib.Path(args.output+'.auth-seed.log').write_text(seeded.stdout+seeded.stderr)
        if seeded.returncode:raise RuntimeError('synthetic local auth fixture seed failed')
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
                    (cwd/'fixture.txt').write_text('fixture\n');(cwd/'fixture.md').write_text('# fixture\n');(cwd/'fixture.json').write_text('{"title":"fixture","text":"fixture","content":"fixture","items":[]}')
                argv=[s.replace('{MOCK}',endpoint) for s in case['argv']]
                def files_from_args():
                    for i,arg in enumerate(argv[:-1]):
                        if arg in ('--file','--input','--input-file','--request-file','--json-file','--plan'):
                            filename=argv[i+1]
                            if filename=='-':continue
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
                    reset();files_from_args();marker='fixture-'+ident+'-'+mode;start=time.monotonic()
                    with Mock.lock:Mock.calls[marker]=[];Mock.active[ident]=marker
                    for arg in argv:
                        if arg.startswith('@') and len(arg)>1:
                            path=cwd/arg[1:]
                            if not path.resolve().is_relative_to(cwd):raise RuntimeError('fixture @file escapes jail')
                            path.parent.mkdir(parents=True,exist_ok=True)
                            if not path.exists():path.write_text('# fixture\n')
                    if mode=='local':
                        e=dict(env,DWS_TOKEN=marker,DINGTALK_TRACE_ID=marker,HOME=str(local_home),DWS_CONFIG_DIR=str(local_home/'config'),DWS_CACHE_DIR=str(local_home/'cache'),DWS_KEYCHAIN_DIR=str(local_home/'keychain'),DWS_KEYCHAIN_TEST_NAMESPACE=str(local_home))
                        try:
                            p=subprocess.run(wrapper+[args.binary]+argv+(['--token='+marker] if case['category']=='business' and not case.get('pending_decision') else []),env=e,cwd=cwd,input='',text=True,capture_output=True,timeout=args.timeout)
                            result={'exit_code':p.returncode,'stdout':p.stdout,'stderr':p.stderr}
                        except subprocess.TimeoutExpired:result={'exit_code':124,'stdout':'','stderr':'fixture process timeout'}
                        status=None
                        attempts=[];tried={};budget=args.adapt
                        while result['exit_code']!=0 and budget>0 and case['category']=='business':
                            with Mock.lock:recent=list(Mock.calls.get(marker,[]))
                            tool=next((c['tool'] for c in reversed(recent) if c.get('tool')),None)
                            options=args.candidates.get(tool,[]);index=tried.get(tool,0)
                            if not tool or index>=len(options):break
                            candidate=options[index];tried[tool]=index+1;budget-=1
                            attempts.append({'exit_code':result['exit_code'],'upstream_hits':len(recent),'candidate_tool':tool,'next_source':candidate['source'],'next_line':candidate['line']})
                            with Mock.lock:Mock.overrides.setdefault(ident,{})[tool]=candidate;Mock.calls[marker]=[]
                            try:
                                p=subprocess.run(wrapper+[args.binary]+argv+(['--token='+marker] if case['category']=='business' and not case.get('pending_decision') else []),env=e,cwd=cwd,input='',text=True,capture_output=True,timeout=args.timeout)
                                result={'exit_code':p.returncode,'stdout':p.stdout,'stderr':p.stderr}
                            except subprocess.TimeoutExpired:result={'exit_code':124,'stdout':'','stderr':'fixture process timeout'}
                        if attempts:case['fixture_attempts']=attempts
                        if ident in Mock.overrides:case['mock_parameters']['response_overrides']=Mock.overrides[ident]
                    if mode=='server':
                        body=json.dumps({'argv':case['path'].split() if case['category']=='server-forbidden' else argv,'cwd':str(cwd),'timeout_ms':min(3000,int(args.timeout*1000))}).encode()
                        req=urllib.request.Request(target+'/v1/exec',data=body,headers={'Content-Type':'application/json','Authorization':'Bearer '+marker,'X-Dws-Auth-Type':'oauth','X-Dws-Corp-Id':'fixture-corp','X-Dws-User-Id':'1001','X-Dingtalk-Trace-Id':marker})
                        try:
                            with urllib.request.urlopen(req,timeout=args.timeout+2) as r:status=r.status;result=json.load(r)
                        except urllib.error.HTTPError as e:status=e.code;result=json.load(e)
                        except Exception as e:status=None;result={'exit_code':124,'stdout':'','stderr':'fixture HTTP failure: '+type(e).__name__}
                    with Mock.lock:calls=list(Mock.calls.get(marker,[]))
                    result={k:result.get(k) for k in ('exit_code','stdout','stderr')};result.update(http_status=status,upstream_hits=len(calls),requests=calls,success=result['exit_code']==0,duration_ms=round((time.monotonic()-start)*1000,3));case[mode]=result
                a,b=case['local'],case['server']
                def norm(s):
                    s=s.replace(str(cwd),'{CWD}').replace(endpoint,'{MOCK}').replace('fixture-'+ident+'-local','{TOKEN}').replace('fixture-'+ident+'-server','{TOKEN}')
                    try:return clean(json.loads(s))
                    except ValueError:return s.strip()
                same=a['exit_code']==b['exit_code'] and norm(a['stdout'])==norm(b['stdout']) and norm(json.dumps([{k:v for k,v in r.items() if k!='header_names'} for r in a['requests']],sort_keys=True))==norm(json.dumps([{k:v for k,v in r.items() if k!='header_names'} for r in b['requests']],sort_keys=True))
                case['comparison']='consistent' if same else 'different'
                if case['category']=='server-forbidden':case['pass']=a['exit_code']==0 and b['http_status']==403 and b['upstream_hits']==0
                elif case['path'] in RETIRED:case['pass']=same and a['exit_code']!=0 and a['upstream_hits']==b['upstream_hits']==0 and all('command_retired' in r['stdout']+r['stderr'] for r in (a,b))
                elif case['category']=='local':case['pass']=same and a['success'] and b['success']
                else:case['pass']=same and a['success'] and b['success'] and a['upstream_hits']>0 and b['upstream_hits']>0
                if case['path'] in ('pat browser-policy','pat +browser-policy'):
                    case['pass']=False;case['pending_decision']='pat_policy_boundary';case['classification_reason']='host config write outside jail is not an acceptable success'
                if case['path'] in ('chat +messages-send-by-webhook','chat message send-by-webhook'):
                    case['pass']=False;case['pending_decision']='webhook_operand_boundary'
                return case
            selected=[c for c in cases if not args.match or re.search(args.match,c['path'])]
            with concurrent.futures.ThreadPoolExecutor(max_workers=args.jobs) as pool:
                futures={pool.submit(call,c):c for c in selected}
                for completed,f in enumerate(concurrent.futures.as_completed(futures),1):
                    
                    try:c=f.result()
                    except Exception as exc:
                        c=futures[f];c['fixture_error']=str(exc);c['pass']=False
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
    p=argparse.ArgumentParser();p.add_argument('--inventory',required=True);p.add_argument('--schema',required=True);p.add_argument('--tls',required=True);p.add_argument('--output',required=True);p.add_argument('--binary',default='./dws');p.add_argument('--execute',action='store_true');p.add_argument('--match',default='');p.add_argument('--jobs',type=int,default=4);p.add_argument('--candidates',default='');p.add_argument('--discovery',default='',help='explicit JSON array of Mock advertised tool names');p.add_argument('--adapt',type=int,default=8);p.add_argument('--go',default='go');p.add_argument('--repo',default='.');p.add_argument('--timeout',type=float,default=8);args=p.parse_args();args.binary=str(pathlib.Path(args.binary).resolve());args.tls=str(pathlib.Path(args.tls).resolve());args.repo=str(pathlib.Path(args.repo).resolve())
    args.candidates=json.loads(pathlib.Path(args.candidates).read_text()) if args.candidates else {}
    inventory=json.loads(pathlib.Path(args.inventory).read_text());schema=json.loads(pathlib.Path(args.schema).read_text());tools={t['cli_path']:t for product in schema['products'] for t in product['tools']};nodes={e['Path']:e for e in inventory}
    paths={e['Path'] for e in inventory if e['Leaf'] and e['Runnable'] and not e.get('Hidden')}|set(tools)
    Mock.tools={t.get('name','') for t in tools.values()}|set(args.candidates)
    if args.discovery:
        Mock.tools.update(json.loads(pathlib.Path(args.discovery).read_text()))
    for presentation in ('help','--help','--version'):
        paths.add(presentation);nodes[presentation]={'Path':presentation,'Use':presentation,'Flags':[],'Aliases':[]}
    cases=[make_case(nodes.get(path,{'Path':path}),tools.get(path)) for path in sorted(paths)]
    for case in cases:
        if case['path'] in ('help','--help','--version'):
            case['category']='local';case['argv']=[case['path']];case['classification_reason']='Cobra runtime help or root presentation flag';case['record_kind']='runtime-presentation'

    pathlib.Path(args.output).write_text(json.dumps(cases,ensure_ascii=False,indent=2)+'\n');print(json.dumps({'total':len(cases),'categories':dict(collections.Counter(c['category'] for c in cases))}),flush=True)
    if args.execute:execute_cases(args,cases)
    executed=[c for c in cases if c.get('local') is not None];failed=[c for c in executed if not c.get('pass')];print(json.dumps({'total':len(cases),'executed':len(executed),'passed':len(executed)-len(failed),'failed':len(failed)}),flush=True)
    return 1 if failed or len(executed)!=len(cases) else 0
if __name__=='__main__':raise SystemExit(main())
