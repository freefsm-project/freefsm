'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const {randomUUID}=require('node:crypto');
const {SubtaskReference}=require('../reference/subtasks-reference.cjs');
const {DeliveryClient}=require('../reference/delivery-client.cjs');
const {CommercialClient}=require('../reference/commercial-client.cjs');
const {OfflineFiles}=require('../reference/offline-files-client.cjs');
const {OfflineClocks}=require('../reference/offline-clocks-client.cjs');
const {DocumentCreationClient}=require('../reference/document-creation-client.cjs');

async function fixture(Client,server){
 let saved;
 const store={exclusive:fn=>fn(),create(){},load(){
  if(!saved)throw Object.assign(Error(),{code:'ENOENT'});
  return structuredClone(saved);
 },save:s=>{saved=structuredClone(s);}};
 const ok=data=>({status:200,data});
 const client=new Client(store,async(path,method,body,auth)=>{
  const lease={operation_id:auth.operation,code:'accepted',id:'lease',epoch:auth.token,user_id:'user',account_binding:'a'.repeat(64),issued_at:new Date(0).toISOString(),expires_at:new Date(3600000).toISOString()};
  if(path==='/offline/lease'||path==='/time-entries/lease')return ok(lease);
  if(path==='/offline/policy')return ok({enabled:true});
  if(path==='/capabilities')return ok(server.capabilities);
  if(method==='PATCH'&&server.denied)return {status:404,error:{code:'not_found'}};
  if(path.startsWith('/sync/'))return ok({records:server[path.split(/[/?]/)[2]],removed:[],complete:true,purge:'none',completion_cursor:'next',next_page:null});
  if(path.endsWith('/deliveries/review')&&server.delivery)return ok(server.delivery);
  if(path==='/delivery-retries/review'&&server.delivery)return ok({...body,action:'delivery.retry',communication_binding:server.binding});
  if(path.startsWith('/delivery-operations/'))return {status:404,error:{code:'not_found'}};
  if(path.endsWith('/field-notes'))return ok(server.notes);
  throw Error(`Unexpected ${method} ${path}`);
 },()=>100);
 await client.initialize();await client.authenticate('before');
 return client;
}

test('restored retry cannot follow a reused Delivery ID on the same document',async()=>{
 const server={invoices:[{id:'doc',legacy_id:7,customer_id:2,job_id:3}],delivery:true,binding:'a'.repeat(64)};
 const client=await fixture(DeliveryClient,server);
 await client.synchronize('invoice');
 await client.reviewRetry('doc',9);
 const id=await client.stageRetry('doc',9,'original reason');
 server.binding='b'.repeat(64);
 await client.authenticate('restored');
 await client.reconcile(id);await client.synchronize('invoice');await client.acknowledgeUncertain(id);
 await assert.rejects(client.repairRetry(id,'reviewed reason'),/review_required/);
 await assert.rejects(client.stageRetry('doc',9,'implicit reuse'),/review_required/);
 assert.equal((await client.view()).pending[id].intent,undefined);
});

test('an independent review cannot substitute another communication during retry repair',async()=>{
 const server={invoices:[{id:'doc',legacy_id:7,customer_id:2,job_id:3}],delivery:true,binding:'a'.repeat(64)};
 const client=await fixture(DeliveryClient,server);
 await client.synchronize('invoice');
 await client.reviewRetry('doc',9);
 const id=await client.stageRetry('doc',9,'original reason');
 await client.authenticate('restored');
 await client.reconcile(id);await client.synchronize('invoice');await client.acknowledgeUncertain(id);
 server.binding='b'.repeat(64);
 await client.reviewRetry('doc',9);
 await assert.rejects(client.repairRetry(id,'wrong message'),/review_required/);
 server.binding='a'.repeat(64);
 await client.reviewRetry('doc',9);
 assert.notEqual(await client.repairRetry(id,'same message'),id);
});

test('restored commercial edit excludes Delivery recipients, content and retry authority',async()=>{
 const doc={id:'doc',legacy_id:7,customer_id:2,job_id:3,revision:'old',actions:{edit:true}};
 const server={invoices:[doc],binding:'a'.repeat(64),delivery:{document_id:7,job_id:3,pdf_version_id:8,review_token:'private'}};
 const client=await fixture(DeliveryClient,server);
 await client.synchronize('invoice');
 await client.reviewDelivery('doc',{pdf_version_id:8,to:['private@example.org'],text_body:'confidential'});
 await client.reviewRetry('doc',9);
 const id=await client.stageEdit('doc','old',{title:'proposal'});
 const original=structuredClone(doc);
 delete server.delivery;
 doc.revision='new';
 await client.authenticate('restored');await client.synchronize('invoice');
 const e=(await client.view()).pending[id];
 assert.equal(e.state,'restore_uncertain');
 assert.equal(e.intent.title,'proposal');
 assert.deepEqual(e.reviewed,original);
});

test('settlement blocks editing but only lost authority purges the original batch',async()=>{
 const doc={id:'doc',legacy_id:7,customer_id:2,job_id:3,revision:'old',actions:{edit:true}};
 const server={invoices:[doc],capabilities:{grants:[{permission:'invoice.edit',scope:'J'}]}};
 const client=await fixture(DeliveryClient,server);
 await client.synchronize('invoice');
 const id=await client.stageBatch('doc','old',{title:'private'},'edit',[]);
 doc.actions.edit=false;doc.settlement_locked=true;
 await client.authenticate('restored');await client.synchronize('invoice');
 assert.equal((await client.view()).pending[id].intent.title,'private');
 server.capabilities.grants=[];
 await client.synchronize('invoice');
 const e=(await client.view()).pending[id];
 for(const key of ['intent','reviewed','target','customer','batch'])assert.equal(e[key],undefined,key);
});

test('lost Pricebook access purges a new selection, not a retained invoice line',async()=>{
 const line={item_id:1,unit_price:'1.00'};
 const doc={id:'doc',legacy_id:7,customer_id:2,job_id:3,revision:'old',actions:{edit:true},line_items:[line]};
 const server={invoices:[doc],capabilities:{grants:[{permission:'item.view',scope:'A'}]}};
 const client=await fixture(DeliveryClient,server);
 await client.synchronize('invoice');
 const retained=await client.stageEdit('doc','old',{line_items:[line]});
 const added=await client.stageEdit('doc','old',{line_items:[line,line]});
 await client.authenticate('restored');await client.synchronize('invoice');
 const {pending}=await client.view();
 assert.deepEqual(pending[retained].intent.line_items,[line]);
 assert.equal(pending[added].intent,undefined);
});

test('a missing commercial parent erases sibling anchors before another sync',async()=>{
 const doc={id:'doc',legacy_id:7,customer_id:2,job_id:3,revision:'old',actions:{edit:true}};
 const client=await fixture(CommercialClient,{invoices:[doc],denied:true});
 await client.synchronize('invoice');
 const id=await client.stageEdit('doc','old',{notes:'restricted'});
 const sibling=await client.stageBatch('doc','old',{notes:'restricted'},'edit',[]);
 assert.equal((await client.submit(id)).status,404);
 await client.synchronize('invoice');
 const {pending}=await client.view();
 for(const key of [id,sibling])for(const field of ['intent','target','customer','batch','reviewed'])assert.equal(pending[key][field],undefined);
});

test('checklist staging and queued operations refuse positional or unreviewed identity',async()=>{
 const revision=randomUUID(),id=randomUUID();
 const job={id:'job',field_capabilities:{subtask_complete:true},subtask_review_required:true,
  subtasks:[{id,completed:false,completion_revision:revision},{id:'1',completed:false,completion_revision:revision}]};
 const client=await fixture(OfflineFiles,{jobs:[job]});
 await client.synchronize();
 await assert.rejects(client.stageSubtask('job',id,true,revision,[]),/review_required/);
 job.subtask_review_required=false;
 await client.synchronize();
 await assert.rejects(client.stageSubtask('job','1',true,revision,[]),/review_required/);
 const key=await client.stageSubtask('job',id,true,revision,[]);
 const queued=(await client.view()).pending[key];
 assert.equal(client.batchOperation(queued,key).completion_revision,revision);
 for(const change of [{target:'another-job'},{completion_revision:randomUUID()}]){
  assert.throws(()=>client.batchOperation({...queued,batch:{...queued.batch,...change}},key),/reconciliation_or_review_required/);
 }
 for(const change of [{subtask_id:'1'},{subtask_id:randomUUID()},{completion_revision:null}]){
  const legacy={...queued,intent:{...queued.intent,...change}};
  assert.throws(()=>client.batchOperation(legacy,key),/reconciliation_or_review_required/);
 }
 const reference=new SubtaskReference(()=>assert.fail('unexpected request'),()=>true);
 assert.throws(()=>reference.stage('job',job.subtasks[1],true),/invalid_intent/);
 assert.equal(reference.pending.size,0);
});

test('Job visibility alone cannot recover removed targets or revoked field and File actions',async()=>{
 const task=randomUUID(),revision=randomUUID();
 const file={id:'file',object_type:'job',object_id:'5',revision:'old',capabilities:{rename:true,remove:true}};
 const job={id:'job',files:[file],field_capabilities:{subtask_complete:true,status:true},
  subtask_review_required:false,subtasks:[{id:task,completed:false,completion_revision:revision}],
  status_revision:'old',status_definitions:[{id:'open',category:'job:new',meaning_revision:'old'}],
  custom_fields:{can_edit:true,definitions:[{id:1},{id:2}],revisions:{1:'a',2:'b'}}};
 const server={jobs:[job],notes:{can_edit_notes:true,notes_revision:'a'},capabilities:{grants:[]}};
 const client=await fixture(OfflineFiles,server);
 await client.synchronize();await client.readNotes('job');
 const lost=[await client.stage('job','private'),await client.stageFields('job',[{definition_id:1,value:'private'}],[]),
  await client.stageSubtask('job',task,true,revision,[]),await client.stageStatus('job','open','old','old',[]),
  await client.stageFileMutation('job','file','rename','private',[])];
 const remove=await client.stageFileMutation('job','file','remove',undefined,[]);
 const retained=await client.stageFields('job',[{definition_id:2,value:'original'}],[]);
 job.subtasks=[];job.custom_fields.definitions.shift();job.custom_fields.revisions[2]='changed';
 job.field_capabilities.status=false;file.capabilities.rename=false;file.revision='new';server.notes.can_edit_notes=false;
 await client.authenticate('restored');await client.synchronize();
 const {pending}=await client.view();
 for(const id of lost){assert.equal(pending[id].state,'purged');assert.equal(pending[id].job,undefined);assert.equal(pending[id].intent,undefined);}
 assert.equal(pending[remove].intent.revision,'old');
 assert.deepEqual(pending[retained].intent.revisions,{2:'b'});
});

test('clock review preserves closed-entry drift but purges lost clock and GPS authority',async()=>{
 const clocks={clock_in:true,clock_out:true,gps_capture:true,available:true};
 const entry={id:'entry',entry_id:'1',state:'active',capabilities:{clock_out:true,gps_capture:true}};
 const client=await fixture(OfflineClocks,{clocks:[entry],capabilities:{clocks}});
 await client.synchronize();
 const gps={latitude:1,longitude:2,captured_at:new Date(0).toISOString()};
 const located=await client.stageClock('in',{gps},[]);
 const plain=await client.stageClock('in',{notes:'private'},[]);
 const out=await client.stageClock('out',{entry_id:'1'},[]);
 clocks.gps_capture=false;entry.capabilities.clock_out=false;entry.state='closed';
 await client.authenticate('restored');await client.synchronize();
 const {pending}=await client.view();
 assert.equal(pending[located].intent,undefined);
 assert.equal(pending[plain].intent.clock.notes,'private');
 assert.equal(pending[out].intent.clock.entry_ref,'1');
 await assert.rejects(client.stageClock('in',{gps},[]),/review_required/);
 clocks.clock_in=false;clocks.clock_out=false;
 await client.synchronize();
 for(const e of Object.values((await client.view()).pending))assert.equal(e.intent,undefined);
});

test('creation loses inaccessible selections permanently while authorized default drift preserves intent',async()=>{
 const inputs={can_create:true,job_id:1,customer_id:2,tax_rate:'0',company_today:'2026-01-01',company_defaults:{},customer_defaults:{},definitions:[{id:3,default:null}]};
 const server={jobs:[{id:'job',document_creation:{estimate:inputs}}],items:[{id:'item',legacy_id:4,name:'private',unit_price:'1.00'}],capabilities:{grants:[{permission:'item.view',scope:'A'}]}};
 const client=await fixture(DocumentCreationClient,server);
 await client.synchronize();
 const selection=await client.selectItem('item','1');
 const stage=async values=>client.stageCreation('estimate','job',await client.prepareCreation('estimate','job',{title:'test',...values}));
 const item=await stage({line_items:[selection]}),field=await stage({custom_fields:[{definition_id:3,value:'private'}]}),plain=await stage({});
 server.capabilities.grants=[];
 await client.synchronize();
 await assert.rejects(client.submitCreation(item),/reconciliation_or_review_required/);
 server.capabilities.grants=[{permission:'item.view',scope:'A'}];
 inputs.definitions=[];inputs.tax_rate='1';
 await client.authenticate('restored');await client.synchronize();
 const {pending}=await client.view();
 assert.equal(pending[item].intent,undefined);
 assert.equal(pending[field].intent,undefined);
 assert.equal(pending[plain].intent.tax_rate,'0');
 assert.deepEqual(pending[plain].reviewedInputs.definitions,[]);
});
