'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const {randomUUID} = require('node:crypto');
const {tmpdir} = require('node:os');
const {join} = require('node:path');
const {OfflineNotes, ProtectedStore} = require('../reference/offline-notes-client.cjs');

(async () => {
  const {url, token} = JSON.parse(fs.readFileSync(0, 'utf8'));
  const directory = fs.mkdtempSync(join(tmpdir(), 'contact-cutover-'));
  const store = new ProtectedStore(directory, randomUUID());
  let phase = 'baseline', fresh, originalCursor;
  const submissions = [], syncs = [];
  const fixture = name => fetch(url + '/__fixture/' + name, {method: 'POST'});
  const transport = async (path, method, body, auth) => {
    const headers = {Authorization: 'Bearer ' + auth.token};
    if (auth.epoch) headers['X-FreeFSM-Session-Epoch'] = auth.epoch;
    if (auth.operation) headers['Operation-ID'] = auth.operation;
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    if (method === 'POST' && path.endsWith('/field-notes')) submissions.push(body.operation_id);
    const request = new URL(path, url);
    if (request.pathname === '/sync/jobs') {
      syncs.push(phase);
      assert.notEqual(phase, 'review');
      assert(!request.searchParams.has('page'));
      if (phase === 'cutover') assert(request.searchParams.get('cursor') === originalCursor);
      else assert(!request.searchParams.has('cursor'));
      assert(auth.token === (phase === 'fresh' ? fresh : token));
    }
    const response = await fetch(request, {method, headers, body: JSON.stringify(body)});
    const result = {status: response.status, ...await response.json()};
    if (request.pathname === '/sync/jobs' && phase === 'cutover') {
      assert.equal(result.status, 409);
      assert.equal(result.error.code, 'resnapshot_required');
      assert.equal(result.error.recovery_disposition, 'purge_and_resnapshot');
    }
    return result;
  };

  try {
    let client = new OfflineNotes(store, transport);
    await client.initialize();
    await client.authenticate(token);
    await client.synchronize();
    const [job] = Object.keys((await client.view()).cache);
    assert.equal((await client.view()).cache[job].masters.contact.name, 'Removed A');
    originalCursor = (await store.load()).syncCursor;
    assert(originalCursor);
    phase = 'review';
    await client.readNotes(job);
    const sent = await client.stage(job, 'accepted before cutover');
    const unsent = await client.stage(job, 'discard by explicit review');
    await assert.rejects(client.submit(sent), /fetch failed/);

    // Freeze the writer. Review receipts out of band: client.reconcile itself
    // invalidates the local cursor, which would mask the installed delta case.
    client = new OfflineNotes(new ProtectedStore(directory, store.id), transport);
    const {pending} = await client.view();
    assert.equal(pending[sent].state, 'unknown');
    assert.equal(pending[unsent].state, 'pending');
    assert.equal(pending[unsent].intent.field_notes, 'discard by explicit review');
    assert.deepEqual(submissions, [sent]); // A missing receipt alone cannot prove non-submission.
    const auth = {token, epoch: (await store.load()).lease.epoch};
    const lookup = id => transport('/job-execution-operations/' + id, 'GET', undefined, auth);
    const missing = await lookup(unsent);
    assert.equal(missing.status, 404);
    assert.equal(missing.error.code, 'not_found');
    const accepted = await lookup(sent);
    assert.equal(accepted.status, 200);
    assert.equal(accepted.data.operation_id, sent);
    assert.equal(accepted.data.code, 'accepted');
    assert(accepted.data.effect_id);
    await client.discard(unsent);
    assert(!(unsent in (await store.load()).pending));
    assert.equal((await fixture('cutover')).status, 204);

    phase = 'cutover';
    await assert.rejects(client.synchronize(true), /authorization_purged/);
    const purged = await store.load();
    for (const key of ['token', 'lease', 'authority', 'contactEpoch', 'syncCursor']) assert(purged[key] === null);
    assert.equal(purged.restore, false);
    assert.equal(purged.synced, false);
    assert.deepEqual(purged.cache, {});
    assert.deepEqual(purged.notes, {});
    assert.deepEqual(purged.pending, {[sent]: {state: 'purged'}});
    await assert.rejects(client.view(), /locked_review/);

    fresh = (await (await fixture('reauthorize')).json()).token;
    assert(fresh && fresh !== token);
    phase = 'fresh';
    await client.authenticate(fresh);
    await assert.rejects(client.view(), /locked_review/);
    await client.synchronize();
    const view = await client.view();
    const {masters} = view.cache[job];
    assert(!Object.hasOwn(masters, 'contact'));
    assert.deepEqual(masters.contacts.map(c => c.name), ['Retained B']);
    assert(!(unsent in view.pending));
    for (const id of [unsent, sent]) await assert.rejects(client.submit(id), /reconciliation_or_review_required/);
    const receipt = await client.reconcile(sent);
    assert.equal(receipt.state, 'accepted');
    assert.equal(receipt.receipt.effect_id, accepted.data.effect_id);
    assert.deepEqual(syncs, ['baseline', 'cutover', 'fresh']);
    assert.deepEqual(submissions, [sent]);
  } finally {
    try { await store.destroy(); }
    finally { fs.rmSync(directory, {recursive: true, force: true}); }
  }
})().catch(error => {
  console.error(error.code || error.name, error.stack?.split('\n').find(line => line.includes('at ') && line.includes(__filename)));
  process.exitCode = 1;
});
