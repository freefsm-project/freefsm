'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const {DeliveryClient, ProtectedStore} = require('../reference/delivery-client.cjs');

(async () => {
  const input = JSON.parse(fs.readFileSync(0, 'utf8'));
  const store = new ProtectedStore(input.directory, input.key);
  const posts = [];
  const lookups = new Map();
  let loseReply;
  let restoreSignal = false;
  const transport = async (path, method = 'GET', body, auth) => {
    const effect = method === 'POST' && (path.endsWith('/deliveries') || path === '/delivery-retries');
    if (effect) {
      posts.push(body.operation_id);
      assert.equal((await store.load()).pending[body.operation_id].state, 'unknown');
    }
    const headers = {Authorization: 'Bearer ' + auth.token, 'Content-Type': 'application/json'};
    if (auth.epoch) headers['X-FreeFSM-Session-Epoch'] = auth.epoch;
    if (auth.operation) headers['Operation-ID'] = auth.operation;
    const r = await fetch(input.url + path, {method, headers, body: JSON.stringify(body)});
    const result = {status: r.status, ...await r.json()};
    if (r.status === 401 && result.error?.code === 'instance_restored' &&
        result.error.recovery_disposition === 'locked_review') restoreSignal = true;
    if (method === 'GET' && path.startsWith('/delivery-operations/')) {
      lookups.set(path.split('/').pop(), r.status);
    }
    if (effect && body.operation_id === loseReply) {
      assert.equal(r.status, 200);
      assert.equal(result.data.outcome, 'accepted');
      assert.equal(result.data.operation_id, loseReply);
      throw Error('lost_response');
    }
    return result;
  };
  const client = new DeliveryClient(store, transport);
  // A separate device holds retries while the sending device reconciles and
  // creates a different communication at the rolled-back sequence position.
  const retries = new DeliveryClient(new ProtectedStore(input.retryDirectory, input.key+'-retry'), transport);
  if (input.phase === 'cleanup-retries') return retries.logout();
  if (input.phase === 'cleanup') return client.logout();
  await client.initialize();
  const sync = () => client.synchronize('estimate');
  const stage = async subject => {
    const targets = Object.keys((await client.view()).documents);
    assert.equal(targets.length, 1);
    const target = targets[0];
    const message = {
      pdf_version_id: input.version, confirm_stale_pdf: false,
      to: ['delivery@example.test'], cc: [], bcc: [], subject,
      text_body: 'Private restored Delivery', html_body: '', extra_file_ids: []
    };
    const reviewed = await client.reviewDelivery(target, message);
    return client.stageDelivery(target, reviewed.review_token);
  };
  const accept = async id => {
    const {receipt} = await client.submit(id);
    assert.equal(receipt.operation_id, id);
    assert.equal(receipt.outcome, 'accepted');
    assert.equal(receipt.delivery_ids.length, 1);
    assert.equal((await store.load()).pending[id].intent, undefined);
    return receipt;
  };

  if (input.phase === 'snapshot') {
    await client.authenticate(input.token);
    await sync();
    const id = await stage('Before backup');
    await accept(id);
    assert.deepEqual(posts, [id]);
    console.log(id);
    return;
  }
  if (input.phase === 'after') {
    await sync();
    const id = await stage('After backup');
    const after = await accept(id);
    const before = (await client.view()).pending[input.accepted].receipt;
    await retries.initialize();
    await retries.authenticate(input.token);
    await retries.synchronize('estimate');
    const target = Object.keys((await retries.view()).documents)[0];
    for (const receipt of [before, after]) {
      const delivery = receipt.delivery_ids[0];
      await retries.reviewRetry(target, delivery);
      await retries.stageRetry(target, delivery, 'Review original communication');
    }
    await sync();
    loseReply = await stage('Lost reply');
    const staged = (await client.view()).pending;
    assert.equal(staged[input.accepted].state, 'accepted');
    assert.equal(staged[id].state, 'accepted');
    assert.equal(staged[loseReply].state, 'pending');
    await assert.rejects(client.submit(loseReply), /lost_response/);
    assert.equal((await store.load()).pending[loseReply].state, 'unknown');
    await assert.rejects(client.view(), /locked_review/);
    assert.deepEqual(posts, [id, loseReply]);
    // Keep only observed receipt evidence and the lost operation ID as test
    // expectations. A failed contact withholds the projection across restart.
    console.log(JSON.stringify({receipts: {[input.accepted]: before, [id]: after}, lost: loseReply}));
    return;
  }
  if (input.phase === 'recover') {
    await assert.rejects(client.view(), /locked_review/);
    const {receipts, lost} = input.observed;
    const accepted = Object.keys(receipts);
    assert.equal(accepted.length, 2);
    assert.ok(lost);
    await assert.rejects(sync(), /locked_review/);
    assert.equal(restoreSignal, true);
    await client.authenticate(input.token);
    await assert.rejects(client.view(), /locked_review/);
    await sync();
    const restored = (await client.view()).pending;
    assert.deepEqual(Object.keys(restored).sort(), [...accepted, lost].sort());
    for (const id of [...accepted, lost]) {
      assert.equal(restored[id].state, 'restore_uncertain');
      assert.equal(restored[id].receipt, undefined);
      await assert.rejects(client.submit(id), /reconciliation_or_review_required/);
      await assert.rejects(client.acknowledgeUncertain(id), /restore_reconciliation_required/);
    }
    // The original operation, not a matching numeric outbox ID, identifies the receipt.
    const before = input.accepted;
    assert(accepted.includes(before));
    const after = accepted.find(id => id !== before);
    for (const id of accepted) assert.deepEqual(restored[id].historicalReceipts, [receipts[id]]);
    assert.deepEqual((await client.reconcile(before)).receipt, receipts[before]);
    assert.equal(lookups.get(before), 200);
    for (const id of [after, lost]) {
      const result = await client.reconcile(id);
      assert.equal(lookups.get(id), 404);
      assert.equal(result.state, 'restore_uncertain');
      assert.equal(result.receipt, undefined);
      await sync();
      await assert.rejects(client.retryUnreceived(id, {confirm: true}), /review_required/);
      await assert.rejects(client.discard(id), /reconciliation_required/);
    }
    const current = (await client.view()).pending;
    assert.equal(current[before].state, 'accepted');
    assert.deepEqual(current[after].historicalReceipts, [receipts[after]]);
    assert.equal(current[after].intent, undefined);
    await assert.rejects(stage('Premature replacement'), /reconciliation_required/);
    assert.deepEqual(posts, []);
    return;
  }
  const pending = (await client.view()).pending;
  if (input.phase === 'reviewed') {
    const missing = Object.keys(pending).filter(id => pending[id].state === 'restore_uncertain');
    assert.equal(missing.length, 2);
    await client.acknowledgeUncertain(missing[0]);
    await assert.rejects(stage('Still blocked'), /reconciliation_required/);
    await client.acknowledgeUncertain(missing[1]);
    const next = await stage('Explicit new communication');
    assert(!Object.hasOwn(pending, next));
    assert.deepEqual(posts, []);
    const receipt = await accept(next);
    const old = Object.entries((await retries.view()).pending);
    assert.equal(old.length, 2);
    const reused = receipt.delivery_ids[0];
    const collision = old.find(([, e]) => e.intent.delivery_id === reused);
    assert.ok(collision, 'restore must actually reuse the post-archive Delivery ID');
    const survivor = old.find(([, e]) => e.intent.delivery_id !== reused);
    assert.equal(survivor[1].intent.delivery_id, pending[input.accepted].receipt.delivery_ids[0]);
    await retries.authenticate(input.token);
    for (const [id] of old) assert.equal((await retries.reconcile(id)).state, 'restore_uncertain');
    await retries.synchronize('estimate');
    for (const [id] of old) await retries.acknowledgeUncertain(id);
    await assert.rejects(retries.repairRetry(collision[0], 'Wrong communication'), /review_required/);
    const target = Object.keys((await retries.view()).documents)[0];
    await assert.rejects(retries.stageRetry(target, reused, 'Implicit reuse'), /review_required/);
    const repaired = await retries.repairRetry(survivor[0], 'Same communication');
    assert.equal((await retries.view()).pending[repaired].intent.delivery_id, survivor[1].intent.delivery_id);
    assert.deepEqual((await client.reconcile(next)).receipt, receipt);
    await sync();
    await stage('Permission withdrawn before submission');
    assert.deepEqual(posts, [next]);
    return;
  }
  assert.equal(input.phase, 'denied');
  const denied = Object.keys(pending).find(id => pending[id].state === 'pending');
  assert.ok(denied);
  await assert.rejects(client.submit(denied), /authorization_purged/);
  const purged = await store.load();
  assert(!purged.token && !purged.pending[denied].intent && !purged.pending[denied].reviewed);
  await client.authenticate(input.token);
  assert.deepEqual((await client.reconcile(denied)).receipt, {operation_id: denied, outcome: 'forbidden'});
  assert.deepEqual(posts, [denied]);
})().catch(err => { console.error(err); process.exit(1); });
