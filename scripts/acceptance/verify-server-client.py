#!/usr/bin/env python3
"""Real-binary local CLI/proxy comparison. No business upstream calls."""
import json, os, pathlib, signal, subprocess, sys, tempfile, time, urllib.request, socket
binary = str(pathlib.Path(sys.argv[1] if len(sys.argv)>1 else './dws').resolve())
results=[]
with tempfile.TemporaryDirectory(prefix='dws-client-') as tmp:
    home=pathlib.Path(tmp).resolve()
    env={k:v for k,v in os.environ.items() if not k.startswith('DWS_') and k not in ('HOME','CODEX_HOME')}
    env.update(HOME=str(home),DWS_CONFIG_DIR=str(home/'config'),DWS_CACHE_DIR=str(home/'cache'),DO_NOT_TRACK='1',DWS_NO_UPDATE_CHECK='1',DWS_CONNECT_NO_INSTALL='1')
    with socket.socket() as reserve:
        reserve.bind(('127.0.0.1',0));port=reserve.getsockname()[1]
    endpoint=f'http://127.0.0.1:{port}'
    serverenv=dict(env,DWS_SERVER_URL='http://127.0.0.1:1') # serve must ignore even an invalid proxy target
    log=open(home/'server.log','w')
    proc=subprocess.Popen([binary,'serve','--listen',f'127.0.0.1:{port}','--fs-mode','disabled'],env=serverenv,cwd=home,stdin=subprocess.DEVNULL,stdout=log,stderr=log)
    try:
        deadline=time.monotonic()+15
        while True:
            try:
                with urllib.request.urlopen(endpoint+'/readyz',timeout=.3) as r:
                    if r.status==200:break
            except Exception:
                if proc.poll() is not None:raise RuntimeError('serve exited: '+(home/'server.log').read_text())
                if time.monotonic()>deadline:raise RuntimeError('readiness timeout')
                time.sleep(.05)
        for mode in ('local','proxy'):
            for args in (['contact','user','--help'],['auth','status']):
                childenv=dict(env)
                if mode=='proxy':childenv['DWS_SERVER_URL']=endpoint
                start=time.monotonic()
                p=subprocess.run([binary]+args,env=childenv,cwd=home,input='',text=True,stdout=subprocess.PIPE,stderr=subprocess.PIPE,timeout=15)
                result=dict(mode=mode,argv=args,exit_code=p.returncode,duration_ms=round((time.monotonic()-start)*1000,3),stdout=p.stdout,stderr=p.stderr)
                if args[-1]=='--help':assert p.returncode==0 and 'Usage:' in p.stdout,result
                if mode=='proxy' and args[0]=='auth':assert p.returncode==3 and 'HTTP 403' in p.stderr,result
                results.append(result);print('PASS '+json.dumps(result,ensure_ascii=False),flush=True)
        assert results[0]['stdout']==results[2]['stdout'], 'local/proxy help bytes differ'
        print('PASS local/proxy help byte equality',flush=True)
        envbad=dict(env,DWS_SERVER_URL='unix://'+str(home/'missing.sock'))
        p=subprocess.run([binary,'contact','user','--help'],env=envbad,cwd=home,input='',text=True,capture_output=True,timeout=10)
        assert p.returncode==5 and 'cannot connect' in p.stderr
        print('PASS missing socket exit5',flush=True)
    finally:
        if proc.poll() is None:proc.send_signal(signal.SIGTERM)
        try:code=proc.wait(timeout=20)
        except subprocess.TimeoutExpired:proc.kill();proc.wait();raise
        log.close()
        assert code==0,code
        print('PASS SIGTERM service cleanup exit0',flush=True)
print('PASS V4 real binary demonstration')
