const {chromium} = require('playwright-core');
const assert = require('node:assert/strict');
(async () => {
  const [base, session] = process.argv.slice(2);
  const browser = await chromium.launch({executablePath: process.env.BROWSER_EXECUTABLE, args: ['--no-sandbox']});
  try {
    const context = await browser.newContext({viewport: {width: 320, height: 680}, hasTouch: true});
    await context.addCookies([{name: 'session', value: session, url: base}]);
    const page = await context.newPage();
    page.setDefaultTimeout(8000);
    const card = type => page.locator(`[data-dashboard-widget="${type}"]`);
    const cards = page.locator('[data-dashboard-widget]');
    const order = () => cards.evaluateAll(nodes => nodes.map(n => n.dataset.dashboardWidget));
    const change = async name => assert.equal((await page.request.post(`${base}/__fixture/${name}`)).status(), 204);
    const navigate = async control => {
      await control.evaluate(node => { node.dataset.pendingNavigation = 'true'; });
      await control.click();
      await page.locator('[data-pending-navigation]').waitFor({state: 'detached'});
      await page.waitForLoadState();
    };
    await page.goto(base);
    assert.equal(await cards.count(), 11);
    const original = await order();
    const projects = card('projects');
    await navigate(page.getByText('Customize Dashboard'));
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    const first = card(original[0]);
    const move = first.getByLabel('Move widget down');
    const dimensions = await move.boundingBox();
    assert.ok(dimensions.width >= 44 && dimensions.height >= 44);
    await navigate(move);
    await page.reload();
    assert.equal((await order())[1], original[0]);
    await navigate(projects.getByLabel('Remove widget'));
    await page.reload();
    assert.equal(await projects.count(), 0);
    await navigate(page.getByText('Add Widget', {exact: true}));
    await navigate(page.locator('.dashboard-add-card').filter({hasText: 'Projects'}).getByRole('button'));
    await page.reload();
    assert.equal(await projects.count(), 1);
    const reset = page.getByRole('button', {name:'Reset', exact:true});
    const publish = page.getByRole('button', {name:'Save Company Default', exact:true});
    const posts = [];
    page.on('request', request => {
      if (request.method() === 'POST') posts.push(new URL(request.url()).pathname);
    });
    for (const [control, scope] of [[publish, /company default/i], [reset, /your personal/i]]) {
      let message;
      page.once('dialog', async dialog => {
        message = dialog.message();
        await dialog.dismiss();
      });
      await control.focus();
      await control.press('Enter');
      assert.match(message ?? '', scope);
      assert.equal(await control.evaluate(button => button === document.activeElement), true);
      assert.deepEqual(posts, []);
    }
    page.once('dialog', dialog => dialog.accept());
    await navigate(reset);
    assert.deepEqual(posts, ['/dashboard/widgets/reset']);
    await page.reload();
    assert.deepEqual(await order(), original);
    await navigate(page.getByText('Customize Dashboard'));
    await navigate(projects.getByLabel('Remove widget'));
    await page.reload();
    assert.equal(await projects.count(), 0);
    page.once('dialog', dialog => dialog.accept());
    await navigate(reset);
    await page.goto(base);
    assert.equal(await cards.locator('[data-dashboard-refresh]').count(), 11);
    assert.match(await card('today_overview').innerText(), /Estimates/);
    assert.match(await card('today_overview').innerText(), /No scheduled Jobs/);
    assert.deepEqual(await card('quick_actions').locator('a').evaluateAll(links => links.map(a => a.pathname)),
      ['/customers/new', '/jobs/new', '/estimates/new', '/invoices/new']);
    assert.equal(await card('clock').locator('a').getAttribute('href'), '/time-entries');
    const clock = card('clock');
    const assertClockZone = async () => {
      assert.match(await clock.locator('[role=status]').first().innerText(), /Updated at.*UTC/s);
      assert.match(await clock.locator('.clock-note').innerText(), /Since.*UTC/s);
    };
    await assertClockZone();
    const previousTime = await clock.locator('time').getAttribute('datetime');
    await clock.getByText('Refresh', {exact:true}).click();
    await clock.locator(`time:not([datetime="${previousTime}"])`).waitFor();
    await assertClockZone();
    const elapsed = await page.locator('#clock-duration').innerText();
    await page.waitForFunction(old => document.querySelector('#clock-duration').innerText !== old, elapsed);
    const customers = card('customers');
    const jobsTime = await card('jobs').locator('time').getAttribute('datetime');
    assert.equal(await customers.locator('.dashboard-monthly-bars a').count(), 12);
    const chart = customers.locator('.dashboard-monthly-bars');
    const chartLayout = await chart.evaluate(container => {
      const links = [...container.querySelectorAll('a')];
      // Exercise large labels without inserting hundreds of thousands of rows.
      links[6].lastElementChild.textContent = '999999';
      const rects = links.map(link => link.getBoundingClientRect());
      const bounds = container.getBoundingClientRect();
      container.scrollLeft = container.scrollWidth;
      return {
        contained: container.scrollLeft > 0 && document.documentElement.scrollWidth <= innerWidth,
        reachable: rects[0].left >= bounds.left && links.at(-1).getBoundingClientRect().right <= bounds.right,
        targets: rects.every((r, i) => r.width >= 44 && r.height >= 44 && (!i || rects[i - 1].right <= r.left)),
        readable: [...container.querySelectorAll('small')].every(label =>
          label.scrollWidth <= label.clientWidth && label.scrollHeight <= label.clientHeight),
      };
    });
    assert.deepEqual(chartLayout, {contained: true, reachable: true, targets: true, readable: true});
    await change('customer');
    await change('off');
    await projects.getByText('Refresh', {exact: true}).click();
    await projects.getByText('Retry', {exact: true}).waitFor();
    assert.match(await projects.innerText(), /unavailable/);
    assert.equal(await projects.locator('.dashboard-metric').count(), 0);
    await customers.getByText('Refresh', {exact: true}).click();
    await customers.getByText('1 new this month').waitFor();
    assert.match(await customers.locator('[role=status]').first().innerText(), /Updated at.*UTC/s);
    assert.equal(await card('jobs').locator('time').getAttribute('datetime'), jobsTime);
    const scheduled = card('today_schedule');
    await scheduled.getByText('Refresh', {exact: true}).click();
    const job = scheduled.getByRole('link', {name: 'Dashboard call'});
    await job.waitFor();
    assert.match(await scheduled.innerText(), /Newly visible Customer/);
    assert.match(await scheduled.innerText(), /Assigned to:/);
    const assigned = card('assigned_work');
    await assigned.getByText('Refresh', {exact: true}).click();
    const myJob = assigned.getByRole('link', {name: 'Dashboard call'});
    assert.equal(await myJob.getAttribute('href'), await job.getAttribute('href'));
    await change('on');
    await projects.getByText('Retry', {exact: true}).click();
    await projects.locator('time').waitFor();
    await navigate(customers.getByText('1 new this month'));
    await page.getByText('Newly visible Customer').first().waitFor();
    await page.goto(base);
    assert.equal(await cards.locator('time[datetime]').count(), 11);
    const recent = card('recent_activity');
    assert.match(await recent.innerText(), /Dashboard call/);
    assert.match(await recent.innerText(), /Recent Estimates/i);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
