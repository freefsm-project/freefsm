const assert = require('node:assert/strict');
const { chromium } = require('playwright-core');

// Keep the real boosted navigation and authorized list reload. Only the
// independently loaded Activity widget controls how far the page can scroll.
async function delayedActivityReturn(page, list, interrupt = false) {
  const activity = '**/customers/activity';
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  let returning = false;
  await page.route(activity, async route => {
    if (returning) await pending;
    await route.fulfill({contentType:'text/html', body:
      '<div style="height:1600px"></div><a href="/preferences">Activity destination</a>'});
  });
  try {
    await page.goto(list);
    const link = page.getByRole('link',{name:'Activity destination'});
    await link.scrollIntoViewIfNeeded();
    const saved = await page.evaluate(()=>scrollY);
    await link.click();
    await page.waitForURL('**/preferences');
    returning = true;
    await Promise.all([page.waitForRequest(activity), page.goBack()]);
    await page.waitForLoadState();
    const frames = () => page.evaluate(()=>new Promise(resolve =>
      requestAnimationFrame(()=>requestAnimationFrame(()=>resolve(scrollY)))));
    const clamped = await frames();
    assert.ok(await page.evaluate(()=>document.documentElement.scrollHeight-innerHeight) < saved,
      'the first Back frame cannot reach the saved offset');
    if (interrupt) {
      assert.ok(clamped > 0, 'Home can move away from the initial clamp');
      await page.keyboard.press('Home');
      await page.waitForFunction(()=>scrollY===0);
    }
    release();
    await link.waitFor();
    if (interrupt) {
      assert.equal(await frames(),0,'late Activity must not override user scrolling');
    } else {
      await page.waitForFunction(y=>Math.abs(scrollY-y)<2,saved,{timeout:3000});
      assert.ok(Math.abs(await frames()-saved)<2,'Back restores after late Activity growth');
    }
  } finally {
    release();
    await page.unroute(activity);
  }
}

(async () => {
  const [base, workflowCookie, readerCookie, adminCookie, roleID, profile] = process.argv.slice(2);
  const context = await chromium.launchPersistentContext(profile, {
    executablePath: process.env.BROWSER_EXECUTABLE || '/usr/bin/chromium-browser',
    headless: true, args: ['--no-sandbox'], viewport: { width: 320, height: 640 }, reducedMotion: 'reduce'
  });
  try {
    await context.addCookies([{name:'session',value:workflowCookie,url:base,httpOnly:true}]);
    const page = await context.newPage();
    const sorts = {'/jobs':'schedule_desc','/projects':'updated','/assets':'updated','/estimates':'created_desc','/invoices':'created_desc','/items':'name'};
    async function expectCollection(path, state, authorized = true) {
      await page.waitForURL(url=>url.origin===new URL(base).origin && url.pathname===path);
      const url = new URL(page.url());
      assert.equal(url.hash,'');
      assert.deepEqual([...url.searchParams].sort(), Object.entries(state).sort(), 'canonical authorized state for '+path);
      if (authorized) await page.locator('#main-content').waitFor();
    }
    await page.goto(base+'/preferences');
    for (const path of ['/jobs','/customers','/projects','/assets','/estimates','/invoices','/schedule','/time-entries','/settings','/users']) {
      assert.equal(await page.locator(`#sidebar a[href="${path}"]`).count(),0,'workflow-only hides '+path);
    }
    for (const type of ['job','project','estimate','invoice']) {
      await page.getByRole('button',{name:'Menu',exact:true}).click();
      await page.locator(`#sidebar a[href="/settings/statuses/${type}"]`).click();
      await page.waitForURL(base+'/settings/statuses/'+type);
      assert.equal(await page.locator(`#sidebar a[href="/settings/statuses/${type}"]`).getAttribute('aria-current'),'page');
      if (type === 'job') {
        // Exercise the new dashboard button before HTMX restores the sidebar's class.
        await page.evaluate(() => {
          document.addEventListener('htmx:afterSwap', () => {
            const menu = document.querySelector('button[aria-label="Menu"]');
            menu.focus();
            menu.click();
            document.addEventListener('htmx:afterSettle', () => {
              window.dashboardSettled = true;
            }, {once:true});
          }, {once:true});
        });
      }
      await page.locator('.status-settings-back').click();
      await page.waitForURL(base+'/');
      if (type === 'job') {
        await page.waitForFunction(() => window.dashboardSettled);
        const menuState = () => page.evaluate(() => {
          const sidebar = document.querySelector('#sidebar');
          const button = document.querySelector('button[aria-label="Menu"]');
          return {
            expanded: button.getAttribute('aria-expanded'),
            sidebarInert: sidebar.inert,
            contentInert: document.querySelector('.main-content').inert,
            focus: sidebar.contains(document.activeElement) ? 'sidebar' :
              document.activeElement === button ? 'button' : 'elsewhere'
          };
        });
        assert.deepEqual(await menuState(), {expanded:'true',sidebarInert:false,contentInert:true,focus:'sidebar'});
        await page.locator('#sidebar a[href="/settings/statuses/project"]').click({trial:true});
        await page.keyboard.press('Escape');
        assert.deepEqual(await menuState(), {expanded:'false',sidebarInert:true,contentInert:false,focus:'button'});
      }
    }
    await page.goto(base+'/settings/statuses/job');
    await page.getByRole('button',{name:'Create Custom Status',exact:true}).click();
    const dialog = page.getByRole('dialog',{name:'Create Custom Status',exact:true});
    await dialog.getByLabel('Status label').fill('Navigation persisted workflow');
    await dialog.getByRole('button',{name:'Create status',exact:true}).click();
    await page.waitForURL(base+'/settings/statuses/job');
    await page.locator('.status-chip-name',{hasText:'Navigation persisted workflow'}).waitFor();
    await page.reload();
    assert.equal(await page.locator('.status-chip-name',{hasText:'Navigation persisted workflow'}).count(),1);

    await context.addCookies([{name:'session',value:readerCookie,url:base,httpOnly:true}]);
    await page.setViewportSize({width:1280,height:900});
    await page.goto(base+'/preferences');
    for (const path of ['/jobs','/projects','/assets','/estimates','/invoices','/items','/time-entries','/activity']) {
      await page.locator(`#sidebar a[href="${path}"]`).click();
      if (sorts[path]) await expectCollection(path,{page:'1',per_page:'25',q:'',sort:sorts[path]});
      else await page.waitForURL(base+path);
      assert.equal(await page.locator('#main-content').count(),1,'destination renders '+path);
      assert.equal(await page.locator(`#sidebar a[href="${path}"]`).getAttribute('aria-current'),'page');
    }
    const list = base+'/customers?search=Navigation&sort=name_desc&per_page=25&page=2';
    await delayedActivityReturn(page, list);
    await delayedActivityReturn(page, list, true);
    await page.goto(list);
    const customerState = {page:'2',per_page:'25',q:'',search:'Navigation',sort:'name_desc'};
    await expectCollection('/customers',customerState);
    const row = page.locator('.work-queue-title').nth(15);
    await row.scrollIntoViewIfNeeded();
    const scroll = await page.evaluate(()=>scrollY);
    await row.click();
    await page.waitForURL(/\/customers\/\d+$/);
    await page.goBack();
    await expectCollection('/customers',customerState);
    await page.waitForFunction(y=>Math.abs(scrollY-y)<5,scroll);
    assert.match(await page.locator('.work-queue-title').first().innerText(),/Navigation return 055/);
    await page.goto(base+'/preferences');

    // A second persisted account changes authority through the production form.
    const adminContext = await context.browser().newContext();
    await adminContext.addCookies([{name:'session',value:adminCookie,url:base,httpOnly:true}]);
    const administrator = await adminContext.newPage();
    await administrator.goto(base+'/settings/authorization');
    const form = administrator.locator('form[action="/settings/authorization/roles"]').filter({has:administrator.locator(`input[name=role_id][value="${roleID}"]`)});
    await form.locator('[name=name]').fill('Navigation permission removed');
    await form.locator('summary').click();
    const checked = form.locator('input[name=grant]:checked');
    while(await checked.count()) await checked.first().uncheck();
    await form.getByRole('button',{name:'Save Role and grants',exact:true}).click();
    await administrator.getByRole('heading',{name:'Navigation permission removed',exact:true}).waitFor();
    const deniedReturn = page.waitForResponse(response=>{
      const url = new URL(response.url());
      return url.origin===new URL(base).origin && url.pathname==='/customers' && response.status()===403;
    });
    await page.goBack();
    assert.equal((await deniedReturn).status(),403,'revoked collection return is denied');
    await expectCollection('/customers',customerState,false);
    await page.waitForFunction(()=>!document.body.innerText.includes('Navigation return'));
    assert.doesNotMatch(await page.locator('body').innerText(),/Navigation return/,'Back never restores revoked records');
    await page.goto(base+'/preferences');
    for (const path of ['/customers','/jobs','/projects','/assets','/estimates','/invoices','/items','/time-entries','/activity','/settings/statuses/job']) {
      assert.equal(await page.locator(`#sidebar a[href="${path}"]`).count(),0,'permission loss removes '+path);
    }
    await adminContext.close();
    console.log('PASS persistent workflow-only mobile configuration, saved workflow, equal-authority destinations, filtered Back/scroll and production grant-loss purge');
  } finally { await context.close(); }
})().catch(error=>{ console.error(error); process.exit(1); });
