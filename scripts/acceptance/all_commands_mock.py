"""Positive local upstream contracts for composite command workflows.

These fixtures never bypass CLI validation; recorded HTTP requests remain the
comparison evidence. State is separate for each case and mode.
"""

def response(path,tool,args,url,state):
    if path.startswith("ec ") and tool:return context_response(tool,args,url)
    if tool=='get_scheduled_reports':return {'success':True,'result':{'report_list':[{'report_id':'1001','scheduledSendTime':'1792576800000','report_name':'fixture','report_template_id':'1001','report_template_name':'fixture'}]},'hasMore':False}
    if tool=='cancel_scheduled_report':return {'success':True,'reportId':args['reportId'],'cancelResult':'CANCELLED'}
    if path=='aitable app inspect' and tool=='get_app':return {'status':'success','data':{'created':False,'app':{'appId':'1001','pages':[]}}}
    if path=='aitable app page list-readonly' and tool=='list_app_pages':return {'status':'success','data':{'pages':[],'total':0}}
    if tool=='otable_ask':return {'status':'success','data':{'markdown':'fixture answer','claims':[]}}
    if tool=='batch_audit_join_group':
        rows=[{'index':i,'applyRecordId':item['applyRecordId'],'status':'success'} for i,item in enumerate(args['items'])]
        return {'success':True,'result':{'batchStatus':'success','totalCount':len(rows),'successCount':len(rows),'failCount':0,'alreadyHandledCount':0,'results':rows}}
    if tool=='list_message_resource_folder':return {'complete':True,'truncated':False,'stopReason':'none','root':{'fileId':'1001','name':'fixture','type':'folder'},'children':[]}
    if tool=='set_range_from_csv':
        state['csv']=args.get('csv',args.get('csvData',args.get('data','')))
    if tool=='get_range_as_csv':return {'csv':state.get('csv','fixture\n'),'hasMore':False}
    if tool=='get_filter_views':return {'filterViews':[{'id':'1001','name':'fixture','criteria':{'0':{'filterType':'values','values':['fixture']}}}]}
    if tool in ('create_mind_node','delete_mind_node'):
        result=dict(args,status='APPLIED',applied=True,readVersion='1',committedVersion='2',deletedCountKnown=True,deletedCount=1)
        if tool=='create_mind_node':
            node=args.get('node') or args.get('topic');
            if isinstance(node,str):
                import json
                node=json.loads(node)
            result.update(topicId=node['id'],nodeIdMap={node['id']:node['id']},node=dict(node,parentId=args['parentTopicId']))
        return result
    if tool=='list_mind_nodes':return dict(nodeId=args['nodeId'],schemaVersion='1.0',catalogVersion='mind-v1',readVersion='1',items=[],hasMore=False,truncated=False,nextToken='')
    if tool=='create_skill_upload_credential':return {'success':True,'result':{'temporaryApiKey':'fixture-'+url.rsplit('/',1)[-1],'expireAt':4102444800000}}
    if tool=='list_file_comments':return {'fileId':args.get('fileId','1001'),'items':[],'total':0,'hasMore':False,'nextCursor':''}
    if tool=='otable_pg_list_tables':return {'status':'success','data':[{'tableId':'1001','tableName':'fixture'}]}
    if tool=='search_market_mcps':return {'success':True,'result':{'values':[],'hasMore':False}}
    if tool=='search_contact_by_key_word':return {'success':True,'result':[{'userId':'1001','openDingTalkId':'DAAAAAAAAAAAiE'}]}
    if tool=='get_user_info_by_user_ids':return {'success':True,'result':[{'orgEmployeeModel':{'orgUserId':'1001','corpId':'fixture-corp','depts':[{'deptId':1001}]}}]}
    if tool=='search_dept_by_keyword':return {'success':True,'deptList':[{'deptId':1001,'deptName':'fixture'}]}
    if tool=='get_dept_info_by_dept_id':return {'success':True,'result':{'deptId':1001,'deptName':'fixture'}}
    if tool=='get_dept_members_by_deptId':return {'success':True,'deptUserList':[{'userInfo':{'userId':'1001','name':'fixture'}}]}
    if tool=='get_org_labels':return {'success':True,'result':[{'id':1001,'name':'fixture','labelId':1001,'groupName':'fixture','labels':[]}]}
    if tool=='get_file_info' and path=='drive +upload':return {'nodeId':'1001','dentryId':1001,'name':'report.pdf','fileName':'report.pdf','type':'file','size':23,'fileSize':23}
    if tool=='list_doc_versions':return {'versions':[{'version':3,'historyVersion':3}]}
    if tool=='revert_doc_version':return {'success':True,'version':3,'historyVersion':3,'restoredVersion':3}
    if tool=='batch_get_users_by_org_emails':return {'success':True,'result':{'users':[{'uid':1001+i,'orgEmail':email} for i,email in enumerate(args['orgEmails'])],'notFoundOrgEmails':[]}}
    if tool=='create_records':
        state['records']=[dict(r,recordId='fixture-row-'+str(i)) for i,r in enumerate(args['records'])]
        return {'data':{'baseId':args['baseId'],'tableId':args['tableId'],'createdRecordIds':[r['recordId'] for r in state['records']]}}
    if tool=='query_records' and path=='aitable +record-batch-create':return {'data':{'records':state.get('records',[]),'hasMore':False}}
    if tool=='get_ai_field_task_status' and path=='aitable +field-wait-ai':
        tasks=[]
        for target in args.get('tasks',[]):tasks.append(dict(target,rows=[{'taskId':target['taskId'],'fieldId':target['fieldId'],'recordId':r,'state':'succeeded','terminal':True,'resultVersion':7} for r in target['recordIds']],terminalVerified=True))
        return {'status':'success','data':{'baseId':args['baseId'],'tableId':args['tableId'],'tasks':tasks,'terminalVerified':True,'successTerminalVerifiable':False,'resultVersionAvailable':True,'resultReadableVerified':False,'queryComplete':True,'queryRetryable':False,'queryBudgetExhausted':False}}
    if tool=='insert_document_block':
        import json
        state['block']=args.get('jsonml') or json.dumps(['card',{'uuid':'media','resourceId':'11111111-1111-4111-8111-111111111111'}])
        block=json.loads(state['block']);state['blockId']=block[1]['uuid']
        return {'success':True,'blockId':state['blockId']}
    if tool=='list_document_blocks' and 'block' in state:return {'blocks':[{'blockId':state['blockId'],'jsonml':state['block']}],'hasMore':False}
    if tool in ('create_whiteboard','apply_personal_whiteboard_tpl','apply_public_whiteboard_tpl'):
        return {'success':True,'result':dict(requestId=args['requestId'],nodeId='fixture-board',revision=1,contentType='WBD',requestMatched=True,verified=True,resourceType=9,templateId=args.get('templateId'),templateScope='personal' if 'personal' in tool else 'public')}
    if tool=='list_public_whiteboard_tpls':return {'success':True,'result':{'templates':[{'templateId':'1001','name':'fixture','scope':'public','resourceType':9}],'hasMore':False}}
    if tool=='query_import_task':return {'status':'completed','taskId':args['taskId'],'documentUrl':'https://alidocs.dingtalk.com/i/nodes/1001'}
    if tool=='get_document_info' and path=='doc +import':return {'nodeId':'1001','parentId':'1001','parentFolderId':'1001','folderId':'1001','name':'report'}
    if tool=='query_records' and path in ('aitable +attachment-put','aitable +record-download-attachment'):
        ids=args.get('recordIds') or ['R']
        attachments=state.get('attachments',[])
        if path.endswith('download-attachment'):attachments=[{'resourceId':'A','filename':'fixture.txt','name':'fixture.txt','url':url,'size':8}]
        return {'data':{'records':[{'recordId':r,'cells':{'F':attachments}} for r in ids],'hasMore':False}}
    if tool=='prepare_attachment_upload' and path=='aitable +attachment-put':
        state['attachment_name']=args['fileName'];state['attachment_size']=args['size']
        return {'data':{'uploadUrl':url,'fileToken':'fixture-file-token','uploadHeaders':{}}}
    if tool=='update_records' and path=='aitable +attachment-put':
        state['attachments']=[{'filename':state['attachment_name'],'size':state['attachment_size'],'fileToken':'fixture-file-token'}]
        return {'success':True,'data':{'updatedRecordIds':['R']}}
    if tool=='get_whiteboard_detail' and path=='whiteboard +insert-image':
        import json
        nodes=state.get('image_nodes',[])
        encoded=json.dumps({'schemaVersion':'1.0','catalogVersion':'dml-v1','pages':[{'id':args.get('pageId','1001'),'nodes':nodes}]},separators=(',',':'))
        return {'success':True,'nodeId':args['nodeId'],'revision':state.get('revision',3),'view':args.get('view','page'),'resultJson':encoded,'resultSummary':{'nodeCount':len(nodes),'pageCount':1,'readOnlyNodeCount':0,'unknownNodeCount':0,'resultBytes':len(encoded.encode()),'resultSha256':'0123456789abcdef'}}
    if tool=='update_whiteboard_content' and path=='whiteboard +insert-image':
        import json
        nodes=json.loads(args['nodes']);state['image_nodes']=nodes;state['revision']=4
        return {'success':True,'nodeId':args['nodeId'],'mode':args['mode'],'pageId':args['pageId'],'previousRevision':3,'committedRevision':4,'createdNodeIds':[n['id'] for n in nodes],'idMap':{n['id']:n['id'] for n in nodes},'deletedNodeCount':0,'idempotentReplay':False,'message':'completed'}
    if tool=='create_skill_by_url':return {'success':True,'result':{'skillId':'1001','skill':{'name':'fixture'}}}
    return None


def artifact(path):
    if path in ('whiteboard export','whiteboard export-get'):
        import struct,zlib
        def chunk(k,b):return struct.pack('>I',len(b))+k+b+struct.pack('>I',zlib.crc32(k+b)&0xffffffff)
        return b'\x89PNG\r\n\x1a\n'+chunk(b'IHDR',struct.pack('>IIBBBBB',1,1,8,2,0,0,0))+chunk(b'IDAT',zlib.compress(b'\x00\xff\x00\x00'))+chunk(b'IEND',b'')
    return b'fixture\n'

def context_response(tool,args,url):
    data=dict(contextSetId='fixture',generation=2,learningGeneration=2,hasMore=False,runtimeHasMore=False,
              contextSets=[],sources=[],items=[],results=[],matches=[],nodes=[],edges=[],pages=[],operations=[],
              grants=[],bindings=[],changes=[],status='SUCCESS',operationId='1001',taskId='1001',pageId='1001',
              name='fixture',content='fixture',enabled=True,success=True,complete=True,
              contractVersion=1,accessVersion=2,deleted=True,sourceHasMore=False,accepted=True,
              outcome='NOTHING_TO_RETRY',tree={'pages':[]},evidence=[],spaces=[])
    data.update(phase='SUCCEEDED',operationId=args.get('operationId','1001'),contextSetId=args.get('contextSetId','fixture'),
                type='article',bodyMd='fixture',materialized=True,learningMethods=['emb','wiki'])
    if tool in ('get_context_set_refresh_policy','set_context_set_refresh_policy'):return dict(success=True,refreshPolicies=[],contextSetId=args['contextSetId'])
    if tool=='get_document_info':data.update(nodeId='FixtureDocument123456',nodeType='file',extension='adoc',contentType='ALIDOC')
    if tool=='save_space_recommendations':return dict(success=True,result=True)
    if tool=='context_set_permission_list':data['items']=[dict(grantId='1001',spaceRole='SPACE_MEMBER',contentVisibility='SOURCE_ACL')]
    if tool.startswith('context_set_permission_'):data.update(committedAccessVersion=2,outcome='COMMITTED',organizationWideEnabled=True,grantIds=['1001'])
    if tool in ('context_sources_validate','context_sources_add','context_set_sources_add'):
        data['results']=[dict(clientItemId='doc-1',status='ALLOWED' if tool=='context_sources_validate' else 'ADDED')]
    if tool in ('list_spaces','search','read','find','ask','graph_expand','graph_search','grep'):data['status']='complete'
    if tool=='context_file_operation_get':data['status']='SUCCEEDED'
    if tool=='context_wiki_page_edit_detail':data['editTaskId']='1001'
    if tool=='context_file_capabilities':
        data=dict(uploadAvailable=True,learningAvailable=True,maxFileBytes=1024,
                  formatLimits=[dict(extensions=['txt'],uploadAvailable=True,maxBytes=1024)])
    if tool=='context_file_upload_init':
        data.update(credentialsAvailable=True,expiresAt=1<<60,uploadType='OSS_PRESIGNED_PUT',uploadUrl=url,
                    uploadHeaders={'Content-Type':'text/plain'},uploadId='ticket')
    return dict(success=True,result=data)
