"""Narrow normalization of generated identifiers and clock observations.

Business identities, credentials, selectors and payloads stay exact. A clock
window is equivalent only when its width is exact and starts differ by <=5s.
"""
import json
import re
UUID=re.compile(r'^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$')
GENERATED={
 'aitable +record-batch-create':{'clientToken'},
 'aicard preview':{'requestId','bizCardId'},
 'chat message send-a2ui-card':{'requestId','bizCardId'},
 'chat message update-a2ui-card':{'requestId'},
 'aitable +build-plan':{'runId'},
 'aitable +build-plan-verify':{'runId'},
}

def normalize(case,value):
    path=case['path']
    if isinstance(value,list):
        if (path=='ec task status-batch' and value and isinstance(value[0],dict)
                and value[0].get('tool')=='get_mcp_server_url'
                and all(isinstance(r,dict) and (r.get('mcp_method')=='tools/list'
                    or r.get('tool')=='context_file_operation_get') for r in value[1:])):
            # Independent parallel reads may finish in either order. Compare
            # the full multiset after discovery, never reorder result rows.
            value=[value[0]]+sorted(value[1:],key=lambda r:json.dumps(r,sort_keys=True))
        if path in ('ec put','ec put-batch','ec add-resource') and value and all(isinstance(r,dict) and 'mcp_method' in r for r in value):
            # Preserve generated key relationships across upload-init/complete.
            keys={}
            for request in value:
                args=request.get('arguments')
                if not isinstance(args,dict):continue
                match=re.fullmatch(r'(dws-context-(?:add|file-init|file-complete)-)([0-9a-f]{32})',str(args.get('idempotencyKey','')))
                if match:
                    args['idempotencyKey']=match[1]+str(keys.setdefault(match[2],len(keys)))
        return [normalize(case,v) for v in value]
    if not isinstance(value,dict):return value
    out={}
    for key,item in value.items():
        if key in GENERATED.get(path,set()) and isinstance(item,str) and UUID.fullmatch(item):
            out[key]='{GENERATED_'+key+'}';continue
        if path in ('aitable +build-plan','aitable +build-plan-verify','aitable +field-wait-ai') and key in ('elapsedMs','requestMs','backoffMs') and isinstance(item,(int,float)) and item>=0:
            out[key]='{OBSERVED_DURATION}';continue
        if path in ('calendar +next-event','chat +at-me') and key in ('startTime','endTime'):
            peers=[]
            for mode in ('local','server'):
                requests=case[mode]['requests']
                peers.extend(r['arguments'] for r in requests if isinstance(r.get('arguments'),dict) and 'startTime' in r['arguments'] and 'endTime' in r['arguments'])
            if len(peers)==2 and all(isinstance(p[k],int) for p in peers for k in ('startTime','endTime')):
                a,b=peers
                if a['endTime']-a['startTime']==b['endTime']-b['startTime'] and abs(a['startTime']-b['startTime'])<=5000:
                    out[key]=0 if key=='startTime' else a['endTime']-a['startTime'];continue
        out[key]=normalize(case,item)
    return out


def capture_witnesses(case,mode,calls,result,root):
    import json,pathlib,hashlib
    if result.get('exit_code')!=0:return
    values={}
    if case['path']=='doc whiteboard insert':
        requests=[r for r in calls if r.get('tool')=='insert_document_block']
        if len(requests)!=1:raise ValueError('expected exactly one whiteboard insert')
        card=json.loads(requests[0]['arguments']['jsonml'])[1]
        for role,value in (('BLOCK_ID',card['uuid']),('WHITEBOARD_ID',card['metadata']['id'])):
            if not UUID.fullmatch(value):raise ValueError('unexpected generated whiteboard ID')
            values[value]='{'+role+'}'
    if case['path']=='whiteboard +insert-image':
        requests=[r for r in calls if r.get('tool')=='update_whiteboard_content']
        if len(requests)!=1:raise ValueError('expected exactly one image update')
        args=requests[0]['arguments'];nodes=json.loads(args['nodes'])
        for role,value,prefix in (('IMAGE_ID',nodes[0]['id'],'image-'),('IMAGE_REQUEST',args['requestId'],'wb-image-')):
            if not value.startswith(prefix) or not UUID.fullmatch(value[len(prefix):]):raise ValueError('unexpected generated image ID')
            values[value]='{'+role+'}'
        data=json.loads(result['stdout'])['data'];file=pathlib.Path(data['receiptFile']).resolve()
        if not file.is_relative_to(root):raise ValueError('image receipt escaped owned test root')
        receipt=json.loads(file.read_text())
        if receipt.get('committed') is not True or receipt.get('verified') is not True:raise ValueError('image receipt lacks verification')
        case.setdefault('receipt_witnesses',{})[mode]={'path':str(file),'sha256':hashlib.sha256(json.dumps(receipt,sort_keys=True,separators=(',',':')).encode()).hexdigest()}
        values[str(file)]='{IMAGE_RECEIPT_FILE}'
    if values:case.setdefault('generated_identifiers',{})[mode]=values


def text(case,value):
    for replacements in case.get('generated_identifiers',{}).values():
        for original,label in replacements.items():value=value.replace(original,label)
    return value


def witnesses_match(case):
    receipts=case.get('receipt_witnesses',{})
    return not receipts or len(receipts)==2 and receipts['local']['sha256']==receipts['server']['sha256']
