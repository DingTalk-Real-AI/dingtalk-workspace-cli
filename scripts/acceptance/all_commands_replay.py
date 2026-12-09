"""Replay fixtures captured from successful standalone unit-test executions.

Only a real CLI + Server success can promote a recording to the final matrix.
"""
import base64
import copy
import json
import pathlib
import re
import urllib.parse

PATH_FLAGS={'file','input','input-file','source','plan','checkpoint','output','output-dir','out','file-path','media-files'}

def load(directory):
    result={}
    if not directory:return result
    for path in sorted(pathlib.Path(directory).glob('*.json')):
        frame=json.loads(path.read_text());frame['source']=path.name
        result.setdefault(frame['path'],[]).append(frame)
    for frames in result.values():frames.sort(key=lambda f:(len(f['calls']),len(json.dumps(f))))
    return result


def variant(case, frame):
    result=copy.deepcopy(case)
    argv=[]
    for arg in frame['argv']:
        if arg in ('--dry-run','--dry-run=true'):continue
        if arg.startswith('--'):
            name,eq,value=arg[2:].partition('=')
            if name in ('token','client-secret'):continue
            if name in PATH_FLAGS or name.endswith(('-file','-path','-dir')):
                if value.startswith('/'):
                    value=pathlib.Path(value).name+('/' if value.endswith('/') else '')
                if value.startswith('@/'):
                    value='@'+pathlib.Path(value[1:]).name
            arg='--'+name+('='+value if eq else '')
        argv.append(arg)
    if not any(a=='--yes' or a.startswith('--yes=') for a in argv):argv.append('--yes')
    result['argv']=argv;result['stdin']=frame.get('stdin','')
    result['recorded_fixture']=frame
    result['mock_parameters']={'response_profile':'successful-unit-recording','source':frame['source']}
    return result


def write_files(case,cwd):
    for name,encoded in case.get('recorded_fixture',{}).get('files',{}).items():
        path=(cwd/name).resolve()
        if not path.is_relative_to(cwd) or path.name!=name:raise RuntimeError('recorded input filename escapes case')
        path.write_bytes(base64.b64decode(encoded,validate=True))


def rpc_result(frame,tool,index,url):
    calls=[c for c in frame.get('calls',[]) if c['tool']==tool]
    if not calls:return None
    # Repeating a terminal read is allowed to observe the same stable state;
    # write results repeat only as the exact idempotent response in this Mock.
    entry=calls[min(index,len(calls)-1)]
    result=entry['result'];blocks=[]
    def rewrite(value,key=''):
        if isinstance(value,dict):return {k:rewrite(v,k) for k,v in value.items()}
        if isinstance(value,list):return [rewrite(v,key) for v in value]
        if isinstance(value,str) and value.startswith(('http://','https://')):
            host=urllib.parse.urlparse(value).hostname or ''
            if key.lower() in ('resourceurl','resourceurls','downloadurl','uploadurl','presignedurl','mcpurl') or host in ('localhost','127.0.0.1') or any(s in tool for s in ('upload','download','export_job')):return url
        return value
    for block in (result.get('Content') or []):
        text=block.get('Text','')
        try:text=json.dumps(rewrite(json.loads(text)),ensure_ascii=False)
        except ValueError:pass
        blocks.append({'type':block['Type'],'text':text})
    return {'content':blocks}
