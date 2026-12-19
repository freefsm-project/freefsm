'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const {PaymentClient}=require('../reference/payment-client.cjs');
const {DeliveryClient}=require('../reference/delivery-client.cjs');
const {OfflineFiles}=require('../reference/offline-files-client.cjs');

const payment={amount:'12.50',method:'cash',date:'2026-01-01'};
const message={pdf_version_id:5,to:['recipient@example.test'],subject:'Receipt'};
const ok=data=>({status:200,data});
const missing={status:404,error:{code:'not_found'}};
const now=Date.parse('2026-02-01T00:00:00Z');

// Simulate process boundaries by persisting only serialized checkpoints.
async function fixture(Client){
 let saved;
 const store={
  exclusive:fn=>fn(),create:async()=>{},
  async load(){if(!saved)throw Object.assign(Error(),{code:'ENOENT'});return JSON.parse(saved);},
  async save(value){saved=JSON.stringify(value);}
 };
 const server={epoch:'one',binding:'a'.repeat(64),calls:[],receipts:new Map()};
 const transport=async(path,method,body,auth)=>{
  server.calls.push(path);
  if(path==='/offline/lease'){
   server.lease={code:'accepted',operation_id:auth.operation,id:'lease',user_id:'1',account_binding:server.binding,
    epoch:server.epoch,issued_at:new Date(now).toISOString(),expires_at:new Date(now+3600000).toISOString()};
   if(server.interrupt)throw Error('lost_issuance');
   return ok(server.lease);
  }
  if(path==='/offline-authorization-operations/'+server.lease.operation_id)return ok(server.lease);
  if(server.revoked)return {status:401,error:{code:'unauthorized'}};
  if(path==='/offline/policy')return ok({enabled:true});
  if(path.startsWith('/sync/'))return ok({records:[{id:'doc',legacy_id:2,job_id:3,customer_id:4,
   file_parents:[{object_type:'job',object_id:'3',can_upload:true}]}],
   complete:true,completion_cursor:'cursor',next_page:null,purge:'none',removed:[]});
  if(path==='/invoices/2/payment-methods')return ok([{id:'cash'}]);
  if(path==='/invoices/2/deliveries/review')return ok({document_id:2,job_id:3,pdf_version_id:5,review_token:'review'});
  if(path==='/invoices/2/deliveries'){
   const result=ok({operation_id:body.operation_id,outcome:'accepted',delivery_ids:[77]});
   server.receipts.set(body.operation_id,result);
   if(server.loseReply)throw Error('lost_response');
   return result;
  }
  if(path.includes('-operations/'))return server.receipts.get(path.split('/').at(-1))||missing;
  throw Error('unexpected request: '+path);
 };
 const restart=()=>new Client(store,transport,()=>now);
 const client=restart();
 await client.initialize();await client.authenticate('initial');await client.synchronize(Client===DeliveryClient?'invoice':undefined);
 return {client,server,restart};
}

test('interrupted different-account issuance allows only issuance recovery, even after restart',async()=>{
 const {client,server,restart}=await fixture(PaymentClient);
 const original=await client.stagePayment('doc',payment);
 server.binding='b'.repeat(64);server.interrupt=true;
 await assert.rejects(client.authenticate('other'),/lost_issuance/);
 server.calls.length=0;
 const resumed=restart();
 await assert.rejects(resumed.synchronize(),/authentication_required/);
 await assert.rejects(resumed.reconcile(original),/authentication_required/);
 assert.deepEqual(server.calls,[]);
 await resumed.authenticate('other');
 assert.equal(server.calls.length,1);assert.match(server.calls[0],/^\/offline-authorization-operations\//);
 await resumed.synchronize();
 assert.deepEqual((await resumed.view()).pending,{});
});

test('ordinary purge followed by restore invalidates publication and separate transfer evidence',async()=>{
 const {client,server,restart}=await fixture(OfflineFiles);
 const id=await client.stageFilePublication('doc','work.txt',Buffer.from('work'),[]);
 const entry=(await client.view()).pending[id],start=entry.transport.start.id;
 const accepted={code:'accepted',accepted_at:new Date(now).toISOString()};
 server.receipts.set(start,ok({...accepted,operation_id:start,transfer_id:entry.file.target}));
 server.receipts.set(id,ok({...accepted,operation_id:id,file_id:55}));
 assert.equal((await client.reconcileFileTransfer(id,start)).state,'accepted');
 assert.equal((await client.reconcile(id)).state,'accepted');
 server.revoked=true;
 await assert.rejects(client.synchronize(),/authorization_purged/);
 server.revoked=false;server.epoch='two';server.receipts.clear();
 const resumed=restart();await resumed.authenticate('restored');await resumed.synchronize();
 const publication=await resumed.reconcile(id);
 assert.equal(publication.receipt,undefined);
 assert.equal(publication.state,'restore_uncertain');
 const transport=await resumed.reconcileFileTransfer(id,start);
 assert.equal(transport.receipt,undefined);
 assert.equal(transport.state,'restore_uncertain');
});

test('a missing original-ID lookup before sync counts only in that restored generation',async()=>{
 const {client,server,restart}=await fixture(PaymentClient);
 const id=await client.stagePayment('doc',payment);
 server.epoch='two';await client.authenticate('restored');
 assert.equal((await client.reconcile(id)).state,'restore_uncertain');
 await assert.rejects(client.acknowledgeUncertain(id),/locked_review/);
 const resumed=restart();await resumed.synchronize();
 await resumed.acknowledgeUncertain(id);
 server.epoch='three';await resumed.authenticate('again');await resumed.synchronize();
 await assert.rejects(resumed.acknowledgeUncertain(id),/restore_reconciliation_required/);
});

test('a lost Delivery response blocks even an already staged second send',async()=>{
 const {client,server,restart}=await fixture(DeliveryClient);
 const review=await client.reviewDelivery('doc',message);
 const first=await client.stageDelivery('doc',review.review_token);
 const second=await client.stageDelivery('doc',review.review_token);
 server.loseReply=true;
 await assert.rejects(client.submit(first),/lost_response/);
 server.loseReply=false;
 const resumed=restart();await resumed.synchronize('invoice');server.calls.length=0;
 await assert.rejects(resumed.submit(second),/reconciliation_required/);
 assert.deepEqual(server.calls,[]);
 assert.equal((await resumed.reconcile(first)).state,'accepted');
 await resumed.synchronize('invoice');
 assert.equal((await resumed.submit(second)).state,'accepted');
});

for(const Client of [PaymentClient,DeliveryClient]){
 test(`${Client.name}: a second restore requires checking both the original and its replacement`,async()=>{
  const {client,server,restart}=await fixture(Client);
  const stage=async c=>Client===PaymentClient?c.stagePayment('doc',payment):
   c.stageDelivery('doc',(await c.reviewDelivery('doc',message)).review_token);
  const repair=async(c,id)=>Client===PaymentClient?c.repairPayment(id,payment):
   c.repairDelivery(id,(await c.reviewDelivery('doc',message)).review_token);
  const original=await stage(client);
  server.epoch='two';await client.authenticate('restored');await client.synchronize('invoice');
  await client.reconcile(original);await client.synchronize('invoice');await client.acknowledgeUncertain(original);
  const next=await repair(client,original);
  assert.notEqual(next,original);
  server.epoch='three';
  const resumed=restart();await resumed.authenticate('again');await resumed.synchronize('invoice');
  await resumed.reconcile(next);await resumed.synchronize('invoice');await resumed.acknowledgeUncertain(next);
  await assert.rejects(stage(resumed),/reconciliation_required/);
  await assert.rejects(resumed.discard(original),/reconciliation_required/);
  assert.equal((await resumed.reconcile(original)).state,'restore_uncertain');
  await resumed.synchronize('invoice');await resumed.acknowledgeUncertain(original);
  await assert.rejects(repair(resumed,original),/review_required/);
  const latest=await repair(resumed,next);
  assert.notEqual(latest,next);
  await assert.rejects(repair(resumed,next),/review_required/);
  assert(!server.calls.some(p=>p.endsWith('/deliveries')||p.endsWith('/payments')));
 });
}

test('a restored acceptance on the original prevents repairing its missing successor',async()=>{
 const {client,server}=await fixture(PaymentClient);
 const original=await client.stagePayment('doc',payment);
 server.epoch='two';await client.authenticate('first restore');await client.synchronize();
 await client.reconcile(original);await client.synchronize();await client.acknowledgeUncertain(original);
 const successor=await client.repairPayment(original,payment);
 const receipt={operation_id:original,outcome:'accepted',accepted_at:new Date(now).toISOString(),
  payment_id:'ffcd8d51-b3d3-4b87-bc82-8183f4a8eb21'};
 server.receipts.set(original,ok(receipt));server.epoch='three';
 await client.authenticate('second restore');await client.synchronize();
 assert.deepEqual((await client.reconcile(original)).receipt,receipt);
 assert.equal((await client.reconcile(successor)).state,'restore_uncertain');
 await client.synchronize();await client.acknowledgeUncertain(successor);
 await assert.rejects(client.repairPayment(successor,payment),/review_required/);
});
