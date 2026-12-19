'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const {PaymentClient,ProtectedStore}=require('../reference/payment-client.cjs');
(async()=>{
 const input=JSON.parse(fs.readFileSync(0,'utf8'));
 const store=new ProtectedStore(input.directory,input.key);let posts=0;
 const transport=async(path,method='GET',body,auth)=>{
  assert(!/credit|refund|reversal/.test(path));
  if(method==='POST'&&path.endsWith('/payments'))posts++;
  const headers={Authorization:'Bearer '+auth.token,'Content-Type':'application/json'};
  if(auth.epoch)headers['X-FreeFSM-Session-Epoch']=auth.epoch;
  if(auth.operation)headers['Operation-ID']=auth.operation;
  const r=await fetch(input.url+path,{method,headers,body:body===undefined?undefined:JSON.stringify(body)});
  const result={status:r.status,...await r.json()};
  if(input.phase==='accept'&&path.endsWith('/payments')&&posts===2){
   assert.equal(result.data.outcome,'accepted');throw Error('lost_response');
  }
  return result;
 };
 const client=new PaymentClient(store,transport);
 if(input.phase==='cleanup'){await client.logout();return;}
 await client.initialize();
 const values={amount:'25.00',method:'cash',date:'2026-01-02',note:'PRIVATE-RESTORE-PAYMENT'};
 if(input.phase==='snapshot'){
  await client.authenticate(input.token);await client.synchronize();
  return;
 }
 if(input.phase==='accept'){
  const target=Object.keys((await client.view()).documents)[0];
  const id=await client.stagePayment(target,values);
  assert.equal((await client.submit(id)).receipt.outcome,'accepted');
  assert(!(await store.load()).pending[id].intent);assert.equal(posts,1);
  for(const name of fs.readdirSync(input.directory))assert(!fs.readFileSync(input.directory+'/'+name).includes(Buffer.from(values.note)));
  await client.synchronize();
  const lost=await client.stagePayment(target,{...values,amount:'10.00'});
  await assert.rejects(client.submit(lost),/lost_response/);
  await client.synchronize();
  assert.equal((await client.view()).pending[lost].state,'unknown');
  console.log(lost);return;
 }
 const entries=(await client.view()).pending;
 const id=Object.keys(entries).find(k=>entries[k].state==='accepted'),prior=entries[id].receipt;
 const lost=Object.keys(entries).find(k=>entries[k].state==='unknown');
 assert.equal(prior.outcome,'accepted');
 await assert.rejects(client.synchronize(),/locked_review/);
 await client.authenticate(input.token);await assert.rejects(client.view(),/locked_review/);
 await client.synchronize();const target=Object.keys((await client.view()).documents)[0];
 assert.equal((await client.view()).pending[lost].intent.amount,'10.00');
 await assert.rejects(client.submit(lost),/reconciliation_or_review_required/);
 assert.equal((await client.reconcile(lost)).state,'restore_uncertain');
 await client.synchronize();
 await assert.rejects(client.stagePayment(target,values),/reconciliation_required/);
 const result=await client.reconcile(id);
 assert.equal(result.state,'restore_uncertain');assert.equal(result.receipt,undefined);
 assert.deepEqual((await store.load()).pending[id].historicalReceipts,[prior]);
  assert(!(await store.load()).pending[id].intent);assert.equal(posts,0);
  // Ordinary session replacement during actual restored-missing review must
  // purge private cache without destroying the safe recovery path.
  await client.authenticate(input.reauth);await assert.rejects(client.acknowledgeUncertain(id),/locked_review/);
  assert(!(await store.load()).pending[id].intent);await client.synchronize();
  await assert.rejects(client.acknowledgeUncertain(id),/restore_reconciliation_required/);
  await assert.rejects(client.stagePayment(target,values),/reconciliation_required/);
  assert.equal((await client.reconcile(id)).state,'restore_uncertain');
  assert.deepEqual((await store.load()).pending[id].historicalReceipts,[prior]);assert.equal(posts,0);
 await client.synchronize();await assert.rejects(client.stagePayment(target,values),/reconciliation_required/);
 await assert.rejects(client.discard(id),/reconciliation_required/);
 await client.acknowledgeUncertain(id);assert.equal(posts,0);
 await assert.rejects(client.stagePayment(target,values),/reconciliation_required/);
 assert.equal((await client.reconcile(lost)).state,'restore_uncertain');
 await client.synchronize();await client.acknowledgeUncertain(lost);
 const next=await client.stagePayment(target,values);assert.notEqual(next,id);assert.equal(posts,0);
 assert.equal((await client.submit(next)).receipt.outcome,'accepted');assert.equal(posts,1);
 assert.deepEqual((await store.load()).pending[id].historicalReceipts,[prior]);
 // The Go fixture owns unconditional cleanup across both child processes.
 console.log('PASS actual backup completed Payment recovery');
})().catch(e=>{console.error(e);process.exit(1);});
