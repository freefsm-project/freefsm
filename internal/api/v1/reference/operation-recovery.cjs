'use strict';
const clone=value=>JSON.parse(JSON.stringify(value));

// Both money and outbound messages can have consequences outside restored history.
const external=e=>['payment','delivery','delivery_retry'].includes(e.family);
const uncertain=e=>external(e)&&(!!e.financialUncertain||!!e.deliveryUncertain||['unknown','unreceived','locked_review','restore_uncertain'].includes(e.state));
const blocksReplacement=e=>uncertain(e)&&!(e.state==='restore_uncertain'&&e.reconciled);
// A repair links two different operations. It does not settle what happened
// to the original, which may reappear in a subsequent backup.
function linkRepair(s,id,next){
 s.pending[id].replacedBy=next;
 s.pending[next].replaces=id;
}
function requireUnsettledTip(s,e){
 if(e.replacedBy||e.superseded||e.state==='replaced')throw Error('review_required');
 // A different backup can contain an earlier success but not its successor.
 // Missing lineage also cannot establish that another repair is appropriate.
 const seen=new Set();
 while(e.replaces){
  if(seen.has(e.replaces))throw Error('review_required');
  seen.add(e.replaces);
  e=s.pending[e.replaces];
  if(!e||e.receipt?.outcome==='accepted')throw Error('review_required');
 }
}
function lockExternal(e){
 // Legacy 'replaced' recorded no successor ID. Do not invent one.
 if(e.state==='replaced')e.superseded=true;
 e.restoreReview={epoch:null};e.state='locked_review';
}
function archiveReceipt(e){
 if(!e.receipt)return;
 e.historicalReceipts||=[];
 if(!e.historicalReceipts.some(r=>JSON.stringify(r)===JSON.stringify(e.receipt)))e.historicalReceipts.push(clone(e.receipt));
 delete e.receipt;
}
function purged(e,safe){
 if(!external(e))return safe;
 const restoreReview=e.restoreReview||(['locked_review','restore_uncertain'].includes(e.state)?{epoch:null}:undefined);
 return {...safe,generation:e.generation,historicalReceipts:e.historicalReceipts,restoreReview,
  replaces:e.replaces,replacedBy:e.replacedBy,superseded:e.superseded||e.state==='replaced'||undefined,
  [e.family==='payment'?'financialUncertain':'deliveryUncertain']:uncertain(e)};
}
function preserveGeneration(s){
 for(const e of Object.values(s.pending))if(external(e)&&!e.generation&&s.authority?.epoch)e.generation=s.authority.epoch;
}
function beginRestore(s){
 for(const e of Object.values(s.pending)){
  if(external(e))lockExternal(e);
  archiveReceipt(e);
  if(e.family==='file'&&e.transport){
   // A transfer receipt is not publication, even if every chunk survived.
   for(const op of [e.transport.start,...Object.values(e.transport.chunks)]){
    delete op.receipt;op.state='restore_uncertain';
   }
   if(e.upload)delete e.upload.verified;
  }
 }
}
function authenticated(s,previous){
 for(const e of Object.values(s.pending))if(external(e)){
  const generation=e.generation||previous?.epoch;
  // An unversioned legacy receipt is historical until original-ID lookup.
  if(generation&&generation!==s.authority.epoch||!generation&&e.receipt){
   archiveReceipt(e);delete e.lookupMissing;delete e.reconciled;
   lockExternal(e);
  }
  e.generation=s.authority.epoch;
 }
}
function refreshRestoreReview(s,e){
 if(!external(e)||e.state==='replaced')return;
 if(e.state==='locked_review'&&!e.restoreReview)e.restoreReview={epoch:null};
 if(!e.restoreReview)return;
 if(e.restoreReview.epoch!==s.lease.epoch){
  e.restoreReview={epoch:s.lease.epoch};
  delete e.lookupMissing;delete e.reconciled;
 }
 if(!e.receipt)e.state='restore_uncertain';
}
module.exports={external,uncertain,blocksReplacement,linkRepair,requireUnsettledTip,purged,preserveGeneration,beginRestore,authenticated,refreshRestoreReview};
