const assert = require('node:assert/strict');
const { chromium } = require('playwright-core');

(async () => {
  const [base, cookie, path] = process.argv.slice(2);
  const browser = await chromium.launch({ executablePath: process.env.BROWSER_EXECUTABLE || '/usr/bin/chromium-browser', args: ['--no-sandbox'] });
  try {
    const context = await browser.newContext({ viewport: { width: 320, height: 900 } });
    await context.addCookies([{ name: 'session', value: cookie, url: base, httpOnly: true }]);
    const page = await context.newPage();
    for (const suffix of ['/edit', '/links', '/contacts']) {
      await page.goto(base + path + suffix);
      assert.doesNotMatch(await page.content(), /"84110[123]"|HIDDEN_/);
      if (suffix === '/edit') {
        const form = page.locator(`form[action="${path}"]`);
        const fields = await form.evaluate(node => [...new FormData(node).keys()]);
        for (const key of ['location_id', 'project_id', 'customer_contact_id', 'asset_id']) {
          const label = form.locator('label').filter({ has: page.locator(`select[name="${key}"]`) });
          assert(await label.locator('select').isDisabled(), `${key} is locked`);
          assert(await label.getByRole('button', { name: 'Create', exact: true }).isDisabled(), `Cannot create for locked ${key}`);
          assert(!fields.includes(key), `${key} is omitted from submission`);
        }
      }
    }
    const visible = page.getByRole('checkbox', { name: 'Visible Contact' });
    assert(await visible.isChecked());
    await visible.uncheck();
    await page.getByRole('button', { name: 'Save Contacts' }).click();
    await page.waitForURL('**/contacts?flash=*');
    await page.reload();
    assert(!(await visible.isChecked()));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
