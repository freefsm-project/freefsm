const assert = require('node:assert/strict');
const { chromium } = require('playwright-core');

(async () => {
  const browser = await chromium.launch({ executablePath: process.env.BROWSER_EXECUTABLE || '/usr/bin/chromium-browser', headless: true });
  try {
    for (const initial of [
      { backup: 'encrypting', upload: 'queued', restore: 'queued' },
      { backup: 'complete', upload: 'validating', restore: 'complete' },
      { backup: 'queued', upload: 'ready', restore: 'queued' },
    ]) {
    const page = await browser.newPage({ acceptDownloads: true });
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    let statusCalls = 0;
    let activityRequests = 0;
    async function activityText() {
      await page.locator('#backup-activity .activity-item').waitFor();
      assert.equal(await page.locator('#backup-activity h4').textContent(), 'Recent Activity');
      assert.equal(await page.locator('#backup-activity form').count(), 0, 'activity must be a shared fragment, not a nested Backup page');
      assert.equal(await page.locator('#backup-activity a').last().getAttribute('href'), '/activity?type=instance');
      return page.locator('#backup-activity').textContent();
    }
    async function activityRefreshed(previous) {
      await page.waitForFunction(previous => {
        const panel = document.getElementById('backup-activity');
        return panel?.querySelector('.activity-item') && panel.textContent !== previous;
      }, previous);
      await activityText();
    }
    const op = JSON.parse(process.argv[3]); // Go json.Marshal(backup.Operation), not a hand-shaped success mock.
    assert.deepEqual(op.Failure, { Category: '', Phase: '', Message: '', DiagnosticID: '' });
    assert.equal(op.Error, '');
    const recoveryFailure = { Category: 'recovery_required', Phase: 'restore-audit', Message: 'Activity publication needs recovery. <safe text>', DiagnosticID: 'diagnostic-only' };
    let pending = [];
    let last = op;
    let failNextStatus = '';
    let failNextCreate = false;
    let initiation;
    let holdInitiation = initial.backup === 'encrypting';
    await page.route('**/*', async route => {
      const request = route.request();
      const url = new URL(request.url());
      if (url.origin !== process.argv[2]) return route.abort();
      if (url.pathname.startsWith('/settings/backup')) assert.equal(url.search, '', 'secrets must not enter query strings');
      assert.ok(!request.url().includes(op.ID), 'capability must not enter URLs');
      assert.ok(!(request.headers().referer || '').includes(op.ID), 'capability must not enter referrers');
      if (url.pathname === '/settings/backup/activity') {
        activityRequests++;
        assert.equal(request.headers()['hx-request'], 'true', 'shared activity must load through production HTMX');
      }
      if (request.method() !== 'POST') return route.continue();
      assert.equal(request.headers()['hx-request'], undefined, 'HTMX must not intercept backup forms');
      const body = new URLSearchParams(request.postData());
      switch (url.pathname) {
        case '/settings/backup/create':
          initiation=request.headers()['x-backup-action'];
          assert.match(initiation || '',/^[0-9a-f]{64}$/,'backup identity exists before dispatch');
          assert.equal(await page.evaluate(()=>JSON.parse(sessionStorage.getItem('freefsm.backup.status')).action),initiation,'capability persists before dispatch');
          assert.equal(body.get('archive_password'), 'archive-secret');
          if (failNextCreate) {
            failNextCreate = false;
            pending = [];
            last = { ...op, Phase: 'failed', Error: 'Backup could not be created.' };
            return route.fulfill({ json: last });
          }
          pending = initial.backup === 'queued' ? [{ ...op, Phase: 'encrypting' }, op] : [op];
          last = { ...op, Phase: initial.backup };
          return initial.backup === 'encrypting' ? route.abort('failed') : route.fulfill({ json: { ...op, Phase: initial.backup } });
        case '/settings/backup/action-status':
          assert.equal(request.headers()['x-backup-action'],initiation,'lost initial response checks original capability');
          if(holdInitiation)return route.fulfill({status:503,body:'receipt unavailable'});
          return route.fulfill({json:{action_id:initiation,operation_id:op.ID,kind:last.Kind,disposition:'accepted',phase:last.Phase,available:true}});
        case '/settings/backup/status':
          assert.equal(request.headers()['x-backup-operation'], op.ID);
          statusCalls++;
          if (failNextStatus) {
            const failure = failNextStatus; failNextStatus = '';
            return failure === 'network' ? route.abort('failed') : route.fulfill({ status: 503, body: 'Temporarily unavailable' });
          }
          last = pending.shift() || last;
          return route.fulfill({ json: last });
        case '/settings/backup/download':
          assert.equal(body.get('current_password'), 'account-secret');
          assert.equal(body.get('operation'), op.ID);
          return route.fulfill({ headers: { 'Content-Type': 'application/octet-stream', 'Content-Disposition': 'attachment; filename="freefsm-backup.age"' }, body: 'encrypted-archive' });
        case '/settings/backup/review':
          assert.equal(request.headers()['x-backup-operation'], op.ID);
          return route.fulfill({ json: { ...op, Kind: 'upload', Phase: 'ready' } });
        case '/settings/backup/upload':
          assert.match(request.headers()['x-backup-action'] || '',/^[0-9a-f]{64}$/,'upload identity exists before transfer');
          assert.equal(request.headers()['content-type'], 'application/octet-stream');
          assert.equal(JSON.parse(request.headers()['x-archive-password']), ' päss密 ');
          assert.equal(request.postData(), 'encrypted-archive');
          pending = initial.upload === 'queued' ? [{ ...op, Kind: 'upload', Phase: 'validating' }] : [];
          pending.push({ ...op, Kind: 'upload', Phase: 'ready' });
          last = { ...op, Kind: 'upload', Phase: initial.upload };
          return route.fulfill({ json: { ...op, Kind: 'upload', Phase: initial.upload } });
        case '/settings/backup/restore':
          assert.equal(body.get('current_password'), 'destination-password');
          assert.equal(body.get('operation'), op.ID);
          assert.equal(body.get('archive_digest'), op.ArchiveDigest);
          assert.equal(body.get('confirmation'), 'Destination');
          last = { ...op, Kind: 'restore', Phase: initial.restore, Release: 'verified-open' };
          if (initial.restore === 'complete') last = { ...last, Release: 'unresolved', Failure: recoveryFailure, Error: recoveryFailure.Message };
          pending = [{ ...last, Phase: 'complete' }];
          return route.fulfill({ json: last });
        default: throw new Error('Unexpected POST ' + url.pathname);
      }
    });
    await page.goto(process.argv[2] + '/setup/company');
    assert.equal(await page.locator('.settings-tabs [data-tab=backup]').count(), 0);
    await page.goto(process.argv[2] + '/settings');
    for (const tab of ['company', 'pdf', 'security']) {
      await page.locator('.settings-tabs [data-tab=' + tab + ']').click();
      assert.equal(await page.locator('#tab-' + tab).isVisible(), true);
      assert.equal(await page.locator('.settings-tabs .active').getAttribute('data-tab'), tab);
      assert.equal(await page.locator('.settings-tabs [aria-current=true]').getAttribute('data-tab'), tab);
    }
    await page.getByRole('link', { name: 'Mail', exact: true }).click();
    await page.waitForURL('**/settings/mail');
    assert.equal(await page.getByRole('heading', { name: /^mail settings$/i }).isVisible(), true, 'Mail opens its independent settings page');
    assert.equal(await page.getByLabel('SMTP host').isVisible(), true, 'Mail settings remain operable from Settings navigation');
    await page.goBack();
    await page.waitForURL(url => url.pathname === '/settings');
    assert.equal(await page.getByLabel('Business Name').inputValue(), 'Destination', 'Back returns to Settings');
    assert.equal(await page.locator('.settings-tabs a[href="/settings/maps"]').count(),1,'maps use independent settings route');
    assert.equal(await page.locator('form[action="/settings"] form').count(), 0);
    assert.equal(await page.locator('form[action="/settings/enable-email"]').count(), 1);
    await page.locator('.settings-tabs [data-tab=backup]').click();
    await page.waitForURL('**/settings/backup');
    assert.equal(await page.title(), 'Settings - FreeFSM');
    assert.equal(await page.locator('.settings-tabs .active').getAttribute('data-tab'), 'backup');
    assert.equal(await page.locator('.settings-tabs [aria-current=true]').getAttribute('data-tab'), 'backup');
    assert.equal(await page.locator('#backup-create').evaluate(form => form.parentElement.closest('form')), null);
    await activityText();
    await page.locator('.settings-tabs [data-tab=company]').click();
    await page.waitForURL('**/settings#tab-company');
    assert.equal(await page.locator('#tab-company').isVisible(), true);
    await page.locator('.settings-tabs [data-tab=backup]').click();
    await page.waitForURL('**/settings/backup');
    await activityText();
    await page.locator('#backup-activity a').last().click();
    await page.waitForURL('**/activity?type=instance');
    await page.locator('.activity-item').waitFor();
    assert.ok((await page.locator('.activity-list').textContent()).includes('Historical administrator'));
    await page.goto(process.argv[2] + '/settings/backup');
    const beforeBackup = await activityText();
    assert.equal(await page.locator('#backup-ui').getAttribute('hx-history'), 'false', 'HTMX must not persist the administrator DOM in its history cache');
    await page.locator('#backup-create input').fill('archive-secret');
    await page.locator('#backup-create button').click();
    if(holdInitiation) {
      await page.getByRole('button',{name:'Check initiation status',exact:true}).waitFor();
      assert.equal(await page.locator('#backup-create button').isDisabled(),true);
      assert.doesNotMatch(await page.evaluate(()=>sessionStorage.getItem('freefsm.backup.status')),/archive-secret|Source|password/);
      await page.locator('#backup-dismiss').click();
      assert.equal(await page.locator('#backup-create button').isDisabled(),true,'dismissing unknown initiation does not enable replay');
      holdInitiation=false;
      await page.getByRole('button',{name:'Check initiation status',exact:true}).click();
    }
    await page.waitForFunction(id => JSON.parse(sessionStorage.getItem('freefsm.backup.status') || '{}').id===id,op.ID);
    assert.deepEqual(await page.evaluate(() => JSON.parse(sessionStorage.getItem('freefsm.backup.status'))), { id: op.ID, kind: 'backup' });
    if (initial.backup === 'encrypting') {
      failNextStatus = 'network';
      const beforeShell = activityRequests;
      await page.reload();
      assert.equal(new URL(page.url()).pathname, '/settings/backup/status-page');
      assert.equal(await page.locator('form').count(), 0, 'status shell must have no mutation forms');
      await page.waitForFunction(() => document.getElementById('backup-progress').textContent.includes('Retrying'));
      await page.waitForFunction(() => document.getElementById('backup-progress').textContent.includes('Backup complete'));
      assert.equal(await page.locator('#backup-activity').count(), 0);
      assert.equal(activityRequests, beforeShell, 'status-only shell must not request activity');
      await page.goto(process.argv[2] + '/elsewhere');
      await page.goBack();
      await page.waitForFunction(() => document.getElementById('backup-progress').textContent.includes('Backup complete'));
      await page.locator('#backup-controls').click();
    }
    await page.waitForFunction(() => /complete/i.test(document.getElementById('backup-progress')?.textContent || ''));
    assert.equal(await page.locator('#backup-download').isVisible(), true, 'completed backup must offer download');
    assert.equal(await page.locator('#backup-progress a[href="/login"]').count(), 0, 'backup must not announce restore completion');
    assert.equal(await page.locator('#backup-review').isVisible(), false);
    await activityRefreshed(beforeBackup);
    assert.equal(statusCalls > 0, initial.backup !== 'complete');
    await page.locator('#backup-download [name=current_password]').fill('account-secret');
    const download = page.waitForEvent('download');
    await page.locator('#backup-download button').click();
    assert.equal((await download).suggestedFilename(), 'freefsm-backup.age');
    const beforeUpload = await activityText();
    await page.locator('#backup-upload [name=archive]').setInputFiles({ name: 'archive.age', mimeType: 'application/octet-stream', buffer: Buffer.from('encrypted-archive') });
    await page.locator('#backup-upload [name=archive_password]').fill(' päss密 ');
    await page.locator('#backup-upload button').click();
    if (initial.upload !== 'ready') {
      await page.waitForFunction(() => /upload: (queued|validating)/.test(document.getElementById('backup-progress').textContent));
      assert.equal(await page.locator('#backup-review').isVisible(), false, 'unvalidated upload must not offer restore');
    }
    await page.locator('#backup-review').waitFor({ state: 'visible' });
    const review = await page.locator('#backup-review').innerText();
    assert.match(review, /All history after the backup will be lost/);
    assert.match(review, /Email sent since the backup may be sent again/);
    assert.match(review, /encrypted SMTP credentials, come from the archive/);
    assert.match(review, /keeps its configuration, database credentials, upload and recovery storage roots, and external encryption keys/);
    assert.match(review, /archive password does not replace those keys/);
    await activityRefreshed(beforeUpload);
    assert.equal(await page.locator('#backup-progress a[href="/login"]').count(), 0);
    assert.ok((await page.locator('#backup-metadata').textContent()).includes(op.SourceName));
    assert.ok((await page.locator('#backup-metadata').textContent()).includes('Source build: development'));
    assert.ok((await page.locator('body').textContent()).includes('Destination build: development'));
    assert.equal(await page.locator('#backup-metadata script').count(), 0);
    await page.locator('#backup-restore [name=current_password]').fill('destination-password');
    await page.locator('#backup-restore [name=confirmation]').fill('Destination');
    const beforeRestore = activityRequests;
    await page.locator('#backup-restore button').click();
    if (initial.restore === 'complete') await page.locator('#backup-ui[data-status-only]').waitFor();
    await page.waitForFunction(() => JSON.parse(sessionStorage.getItem('freefsm.backup.status')).kind === 'restore');
    assert.deepEqual(await page.evaluate(() => JSON.parse(sessionStorage.getItem('freefsm.backup.status'))), { id: op.ID, kind: 'restore' });
    if (initial.backup === 'encrypting') {
      failNextStatus = 'http';
      await page.reload();
      assert.equal(await page.locator('form').count(), 0);
      await page.waitForFunction(() => document.getElementById('backup-progress').textContent.includes('Retrying'));
    }
    if (initial.restore === 'complete') {
      for (const failure of [
        { Failure: recoveryFailure, Error: recoveryFailure.Message },
        { Failure: recoveryFailure },
        { Error: recoveryFailure.Message },
      ]) {
        pending = [];
        last = { ...op, Kind: 'restore', Phase: 'complete', ...failure };
        await page.reload();
        await page.waitForFunction(() => document.getElementById('backup-progress').textContent.includes('Restore committed, but the instance is unavailable'));
        const status = await page.locator('#backup-progress').textContent();
        assert.ok(status.includes(recoveryFailure.Message), 'show the safe failure message as text');
        assert.ok(status.includes('deployment operator') && status.includes('restart') && status.includes('recovery'));
        assert.ok(!status.includes('Log in again'), 'committed does not mean ready');
        assert.equal(await page.locator('a[href="/login"]').count(), 0);
        assert.equal(await page.locator('#backup-controls').isVisible(), false);
        assert.equal(await page.locator('#backup-activity').count(), 0);
        assert.equal(await page.locator('form, #backup-progress script, #backup-progress safe').count(), 0);
        assert.equal(activityRequests, beforeRestore, 'closed-maintenance status must not load activity');
      }
      // Repaired matching release retains history without treating it as a current failure.
      last = { ...op, Kind: 'restore', Phase: 'complete', Release: 'verified-open', Outcome: 'restore', Reconstructed: true, Failure: recoveryFailure, Diagnostics: [recoveryFailure] };
      await page.reload();
      console.log('Committed restore needing recovery: safe message, no login/controls/activity until recovered passed');
    }
    await page.locator('#backup-progress a[href="/login"]').waitFor();
    assert.equal(await page.locator('#backup-download').isVisible(), false);
    assert.equal(await page.locator('#backup-review').isVisible(), false);
    assert.equal(await page.locator('form').count(), 0, 'restore completion must discard pre-restore administrator controls');
    assert.equal(await page.locator('#backup-activity').count(), 0, 'restored status shell must not retain pre-restore activity');
    const afterRestore = activityRequests;
    await page.reload();
    await page.locator('#backup-progress a[href="/login"]').waitFor();
    assert.equal(activityRequests, afterRestore, 'restored status shell must not request authenticated activity');
    if (initial.backup === 'encrypting') {
      // A terminal failure is fetched again on reload, not lost or auto-dismissed.
      pending = [];
      last = { ...op, Kind: 'restore', Phase: 'failed', Error: 'Operation failed during replacing-files.' };
      await page.reload();
      await page.waitForFunction(() => document.getElementById('backup-progress').textContent.includes('Operation failed'));
      await page.reload();
      await page.waitForFunction(() => document.getElementById('backup-progress').textContent.includes('Operation failed'));
      assert.deepEqual(await page.evaluate(() => Object.keys(sessionStorage).filter(key=>!key.startsWith('freefsm-scroll:'))), ['freefsm.backup.status']);
      assert.equal(await page.evaluate(()=>Object.entries(sessionStorage).filter(([key])=>key.startsWith('freefsm-scroll:')).every(([,value])=>{const position=JSON.parse(value);return Object.keys(position).sort().join(',')==='x,y' && typeof position.x==='number' && typeof position.y==='number';})),true,'shared navigation stores coordinates only');
      await page.locator('#backup-dismiss').click();
      assert.equal(await page.evaluate(() => sessionStorage.getItem('freefsm.backup.status')), null);
      await page.reload();
      assert.ok((await page.locator('#backup-progress').textContent()).includes('No saved operation'));
    }
    if (initial.backup === 'queued') {
      await page.evaluate(() => sessionStorage.removeItem('freefsm.backup.status'));
      await page.goto(process.argv[2] + '/settings/backup');
      const beforeFailure = await activityText();
      failNextCreate = true;
      await page.locator('#backup-create input').fill('archive-secret');
      await page.locator('#backup-create button').click();
      await page.waitForFunction(() => document.getElementById('backup-progress').textContent.includes('Backup could not be created'));
      await activityRefreshed(beforeFailure);
      console.log('Recent Activity refresh after terminal failure passed');
    }
    assert.deepEqual(errors, []);
    console.log('Recent Activity initial load, completion refresh, instance-filtered global link, DB-free status shell; backup/download, upload/review, restore/login passed:', initial);
    await page.close();
    }
    const page = await browser.newPage();
    const base = JSON.parse(process.argv[3]);
    let status = { ...base, Reconstructed: true, SourceName: '', ArchiveDigest: '', Kind: 'backup', Phase: 'complete' };
    let mutations = 0;
    await page.route('**/settings/backup/*', async route => {
      const request = route.request();
      if (request.method() !== 'POST') return route.continue();
      const path = new URL(request.url()).pathname;
      if (path.endsWith('/action-status')) return route.fulfill({ json: { status_available: true, available: false, operation_id: base.ID } });
      if (path.endsWith('/status')) return route.fulfill({ json: status });
      mutations++; return route.abort();
    });
    await page.goto(process.argv[2] + '/settings/backup/status-page');
    await page.evaluate(() => sessionStorage.setItem('freefsm.backup.status', JSON.stringify({ action: 'a3'.repeat(32), kind: 'backup' })));
    await page.reload();
    await page.waitForFunction(() => document.getElementById('backup-progress').textContent.includes('Reconstructed durable status'));
    assert.match(await page.locator('#backup-progress').textContent(), /artifacts are unavailable/);
    assert.equal(await page.locator('form').count(), 0);
    status = { ...status, Kind: 'restore', Phase: 'recovery-required', Outcome: 'restore', Release: 'unresolved', ActivityPending: true, Diagnostics: [{ Message: 'Retained safe diagnostic', Category: 'storage', DiagnosticID: 'original-diagnostic' }] };
    await page.reload();
    await page.getByRole('button', { name: 'Check operation status' }).waitFor();
    assert.equal(await page.locator('#backup-progress a[href="/login"]').count(), 0);
    assert.match(await page.locator('#backup-progress').textContent(), /Selected outcome: restore.*unresolved.*Activity publication pending.*original-diagnostic/);
    status = { ...status, Phase: 'complete', Release: 'verified-open', ActivityPending: false };
    await page.getByRole('button', { name: 'Check operation status' }).click();
    await page.locator('#backup-progress a[href="/login"]').waitFor();
    assert.match(await page.locator('#backup-progress').textContent(), /original-diagnostic/);
    status = { ...status, Phase: 'recovery-required', Release: 'unresolved' };
    await page.reload();
    await page.getByRole('button', { name: 'Check operation status' }).waitFor();
    assert.equal(await page.locator('#backup-progress a[href="/login"]').count(), 0);
    assert.equal(mutations, 0, 'reconstructed status never replays commands');
    await page.close();
    console.log('Reconstructed initiation/status, unavailable artifacts, retained diagnostics, repaired and later closed release passed');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exit(1); });
