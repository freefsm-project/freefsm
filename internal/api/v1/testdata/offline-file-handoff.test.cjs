'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const {OfflineFiles}=require('../reference/offline-files-client.cjs');
const {OfflineNotes}=require('../reference/offline-notes-client.cjs');

for(const format of ['current','legacy'])test(`${format} File queue: Notes handoff drops intent but preserves start and lost chunk receipt lookup`,async()=>{
 let saved,start,chunk,transfer;
 const store={exclusive:fn=>fn(),create(){},load(){
  if(!saved)throw Object.assign(Error(),{code:'ENOENT'});
  return structuredClone(saved);
 },save:s=>{saved=structuredClone(s);}};
 const ok=data=>({status:200,data});
 const job={id:'job',file_parents:[{object_type:'job',object_id:'5',can_upload:true}]};
 const lookups=[];
 const transport=async(path,method,body,auth)=>{
  if(chunk)assert.equal(method,'GET');
  if(path==='/offline/lease')return ok({operation_id:auth.operation,code:'accepted',id:'lease',epoch:'epoch',user_id:'user',
   account_binding:'a'.repeat(64),issued_at:new Date(0).toISOString(),expires_at:new Date(3600000).toISOString()});
  if(path==='/offline/policy')return ok({enabled:true});
  if(path.startsWith('/sync/jobs?'))return ok({records:[job],removed:[],complete:true,purge:'none',completion_cursor:'next',next_page:null});
  if(path==='/files/limits')return ok({max_file_bytes:1024,max_chunk_bytes:8});
  if(path==='/file-transfers'){start=auth.operation;transfer=body.id;return ok({...body,transferred:0});}
  if(method==='PUT'){chunk=auth.operation;throw Error('response lost');}
  if(path.startsWith('/file-transfer-operations/')){
   lookups.push(path);
   return ok({operation_id:path.split('/').at(-1),transfer_id:transfer,code:'accepted',accepted_at:new Date(100).toISOString()});
  }
  throw Error(`Unexpected ${method} ${path}`);
 };
 const files=new OfflineFiles(store,transport,()=>100);
 await files.initialize();await files.authenticate('token');await files.synchronize();
 const id=await files.stageFilePublication('job','private.txt',Buffer.from('private bytes'),[]);
 await assert.rejects(files.transferFile(id),/response lost/);
 if(format==='legacy'){
  // Installed queues stored only operation IDs alongside the protected bytes.
  const publication=saved.pending[id];
  delete publication.transport;
  Object.assign(publication.upload,{start,chunks:{0:chunk}});
 }
 const notes=new OfflineNotes(store,transport,()=>100);
 await notes.synchronize();
 const entry=(await notes.view()).pending[id];
 assert.deepEqual(entry,{family:'file',state:'purged',label:'Inaccessible content purged',transport:{
  start:{id:start,state:format==='legacy'?'unknown':'accepted'},chunks:{[chunk]:{id:chunk,state:'unknown'}}
 }});
 const reopened=new OfflineFiles(store,transport,()=>100);
 for(const operation of [start,chunk]){
  const result=await reopened.reconcileFileTransfer(id,operation);
  assert.equal(result.receipt.operation_id,operation);
 }
 assert.deepEqual(lookups,[`/file-transfer-operations/${start}`,`/file-transfer-operations/${chunk}`]);
 await reopened.synchronize();
 await assert.rejects(reopened.transferFile(id),/review_required/);
});
