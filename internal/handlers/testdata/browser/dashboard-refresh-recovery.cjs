const {chromium} = require('playwright-core');
const assert = require('node:assert/strict');

(async () => {
  const [base, session, restricted] = process.argv.slice(2);
  const browser = await chromium.launch({executablePath: process.env.BROWSER_EXECUTABLE, args: ['--no-sandbox']});
  try {
    const context = await browser.newContext();
    await context.addInitScript(() => { delete AbortSignal.timeout; });
    const openDashboard = async (value = session) => {
      await context.addCookies([{name: 'session', value, url: base}]);
      const page = await context.newPage();
      page.setDefaultTimeout(5000);
      await page.goto(`${base}/?edit_dashboard=1`);
      return page;
    };
    const card = (page, kind) => page.locator(`[data-dashboard-widget="${kind}"]`);
    const refresh = widget => widget.locator('[data-dashboard-refresh]').click();
    {
      const page = await openDashboard();
      const clock = card(page, 'clock');
      const move = clock.getByLabel('Move widget down');
      await page.route('**/dashboard/widgets/reorder', route => route.fulfill({status: 400}), {times: 1});
      await move.click();
      const notice = clock.locator('[data-form-status]');
      await notice.getByText(/Request failed/).waitFor();
      const failure = await notice.innerText();
      let hold;
      const delayed = new Promise(resolve => { hold = resolve; });
      await page.route('**/clock/refresh*', hold, {times: 1});
      await refresh(clock);
      const route = await delayed;
      assert.equal(await notice.innerText(), failure);
      await clock.locator('.dashboard-refresh').getByText('Refreshing…').waitFor();
      for (const button of [move, clock.locator('[data-clock-free]'), clock.locator('[data-clock-gps]')]) {
        assert.ok(await button.isDisabled());
      }
      await clock.locator('[data-clock-free]').evaluate(button => button.form.requestSubmit());
      assert.equal(await clock.locator('.clock-form [data-form-status]').count(), 0);
      await route.continue();
      await clock.locator('.dashboard-refresh time').waitFor();
      assert.ok(await clock.locator('[data-clock-free]').isEnabled());
      await page.close();
    }
    {
      const page = await openDashboard(restricted);
      const widget = card(page, 'customers');
      const timestamp = widget.locator('.dashboard-refresh time');
      const original = await timestamp.getAttribute('datetime');
      await page.route('**/customers/refresh*', route => route.abort(), {times: 1});
      await refresh(widget);
      await widget.getByText('Retry', {exact: true}).waitFor();
      assert.equal(await widget.locator('.dashboard-metric').count(), 0);
      await refresh(widget);
      await widget.locator(`.dashboard-refresh time:not([datetime="${original}"])`).waitFor();
      assert.equal((await page.request.post(`${base}/__fixture/revoke`)).status(), 204);
      await refresh(widget);
      await widget.waitFor({state: 'detached'});
      await card(page, 'jobs').waitFor();
      await page.close();
    }
    {
      const page = await openDashboard();
      const clock = card(page, 'clock');
      await page.evaluate(() => {
        navigator.geolocation.getCurrentPosition = (success, failure) => { window.denyLocation = failure; };
      });
      await clock.locator('[data-clock-gps]').click();
      await refresh(clock);
      assert.equal(await clock.locator('.dashboard-refresh time').count(), 1);
      await page.evaluate(() => window.denyLocation());
      await clock.getByText(/Location unavailable/).waitFor();
      await refresh(clock);
      await clock.getByText(/Location is optional/).waitFor();
      await page.close();
    }
    for (const [kind, path, control] of [
      ['customers', '/dashboard/widgets/reorder', '[aria-label="Move widget down"]'],
      ['clock', '/time-entries/clock-in', '[data-clock-free]'],
    ]) {
      const page = await openDashboard();
      const widget = card(page, kind);
      let posts = 0;
      let release;
      const delayed = new Promise(resolve => { release = resolve; });
      await page.route('**/save-actions/*', route => route.abort(), {times: 1});
      await page.route(base + path, async route => {
        posts++;
        await delayed;
        await route.continue();
      });
      if (kind === 'clock') {
        await page.evaluate(() => {
          navigator.geolocation.getCurrentPosition = success => {
            window.lateCapture = () => success({coords: {latitude: 10, longitude: 20, accuracy: 5}, timestamp: Date.now()});
          };
        });
        await widget.locator('[data-clock-gps]').click();
      }
      await widget.locator(control).click();
      const notice = widget.locator('[data-form-status]');
      await notice.getByText(/Saving—waiting/).waitFor();
      try {
        if (kind === 'clock') {
          await page.evaluate(() => window.lateCapture());
          assert.equal(await widget.locator('[data-clock-coordinate]').count(), 0);
        }
        await refresh(widget);
        assert.match(await notice.innerText(), /Saving—waiting/);
        assert.equal(await widget.locator('.dashboard-refresh time').count(), 1);
      } finally {
        release();
      }
      const check = notice.getByRole('button', {name: 'Check save status'});
      await check.waitFor();
      await refresh(widget);
      await widget.locator(control).evaluate(button => button.form.requestSubmit(button));
      assert.equal(await widget.locator('.dashboard-refresh time').count(), 1);
      await check.click();
      await notice.waitFor({state: 'detached'});
      if (kind === 'clock') await page.getByText('Clocked in', {exact: true}).waitFor();
      assert.equal(posts, 1);
      await page.close();
    }
    for (const failure of ['login', '401']) {
      const page = await openDashboard();
      await card(page, 'financial_summary').waitFor();
      if (failure === 'login') {
        await page.route('**/save-actions/*', route => route.abort(), {times: 1});
        await card(page, 'jobs').getByLabel('Move widget down').click();
        await page.getByRole('button', {name: 'Check save status'}).waitFor();
        await context.clearCookies();
      }
      else await page.route('**/customers/refresh*', route => route.fulfill({status: 401}));
      await refresh(card(page, 'customers'));
      await page.getByRole('alert').filter({hasText: 'Session expired'}).waitFor();
      assert.equal(await page.locator('[data-dashboard-widget], .dashboard-toolbar').count(), 0);
      if (failure === 'login') await page.getByText(/unconfirmed action identity is retained/).waitFor();
      await page.getByRole('link', {name: 'Sign in'}).click();
      await page.waitForURL(`${base}/login`);
      await page.close();
    }
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
