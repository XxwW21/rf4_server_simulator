// 登录成功后总览页必须立即刷新：hero 数字、「未登录时只显示数据库连接状态」
// 横幅、运行日志都按鉴权状态渲染，不能停在登录前的样子等用户手动 F5。
const {test} = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');

test('登录后总览页立即显示真实数字、去掉未登录横幅并出现运行日志', async t => {
  const browser = await chromium.launch({executablePath:process.env.RF4_TEST_BROWSER});
  t.after(() => browser.close());
  const page = await browser.newPage({viewport:{width:1280,height:900}, reducedMotion:'reduce'});
  page.setDefaultTimeout(5000);
  const errors = [], dashboards = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.route('**/*', route => {
    const req = route.request(), url = new URL(req.url());
    if (!url.pathname.startsWith('/api/')) {
      return route.fulfill({path:path.join(__dirname,'web',url.pathname==='/'?'index.html':url.pathname.slice(1))});
    }
    const signedIn = req.headers().authorization === 'Bearer renewed';
    if (url.pathname === '/api/login') return route.fulfill({json:{token:'renewed'}});
    if (url.pathname === '/api/me') return signedIn ? route.fulfill({json:{username:'fixture'}}) : route.fulfill({status:401,json:{}});
    if (url.pathname === '/api/audit') {
      return signedIn
        ? route.fulfill({json:[{TS:1761300000,Admin:'fixture',Action:'fixture_action',Target:'demo'}]})
        : route.fulfill({status:401,json:{}});
    }
    if (url.pathname === '/api/dashboard') {
      dashboards.push(signedIn);
      return route.fulfill({json:signedIn
        ? {sessions:3,players:9,tunables:41,items:32,audits:1,pg:'up'}
        : {pg:'up'}});
    }
    return route.fulfill({json:{}});
  });

  const heroValue = label => page.locator('.hero-side > div')
    .filter({has:page.locator('i',{hasText:label})}).locator('b').innerText();

  // 未登录打开总览页：hero 是占位符，页面提示只显示数据库状态。
  await page.goto('http://fixture.test/#dashboard');
  await page.getByText('未登录时只显示数据库连接状态。').waitFor();
  assert.equal(await heroValue('在线玩家'),'—');
  assert.equal(await heroValue('档案'),'—');
  assert.equal(await heroValue('可调参数'),'—');

  // 在总览页正文里登录，不再手动刷新。
  await page.locator('#view').getByRole('button',{name:'登录管理后台'}).click();
  const dialog = page.getByRole('dialog',{name:'登录管理后台'});
  await dialog.getByLabel('密码').fill('fixture');
  await dialog.getByRole('button',{name:'登录',exact:true}).click();
  await dialog.waitFor({state:'hidden'});

  // 当前路由不换、DOM 自动重建：数字、横幅、日志都要跟着变。
  await page.getByText('未登录时只显示数据库连接状态。').waitFor({state:'detached'});
  assert.equal(await heroValue('在线玩家'),'3');
  assert.equal(await heroValue('档案'),'9');
  assert.equal(await heroValue('可调参数'),'41');
  await page.getByRole('heading',{name:'运行日志'}).waitFor();
  await page.locator('.logs').getByText('fixture_action demo').waitFor();
  assert.equal(dashboards[0],false);
  assert.equal(dashboards.at(-1),true);
  assert.deepEqual(errors,[]);
});

// 审计页未登录时只渲染登录提示；页内登录后必须立即重建页面并加载记录，
// 不能停在「这一页需要登录」等用户手动 F5。
test('登录后审计页立即加载记录并退出登录提示', async t => {
  const browser = await chromium.launch({executablePath:process.env.RF4_TEST_BROWSER});
  t.after(() => browser.close());
  const page = await browser.newPage({viewport:{width:1280,height:900}, reducedMotion:'reduce'});
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.route('**/*', route => {
    const req = route.request(), url = new URL(req.url());
    if (!url.pathname.startsWith('/api/')) {
      return route.fulfill({path:path.join(__dirname,'web',url.pathname==='/'?'index.html':url.pathname.slice(1))});
    }
    const signedIn = req.headers().authorization === 'Bearer renewed';
    if (url.pathname === '/api/login') return route.fulfill({json:{token:'renewed'}});
    if (url.pathname === '/api/me') return signedIn ? route.fulfill({json:{username:'fixture'}}) : route.fulfill({status:401,json:{}});
    if (url.pathname === '/api/audit') {
      return signedIn
        ? route.fulfill({json:[{TS:1761300000,Admin:'fixture',Action:'fixture_action',Target:'demo'}]})
        : route.fulfill({status:401,json:{}});
    }
    if (url.pathname === '/api/dashboard') return route.fulfill({json:{pg:'up'}});
    return route.fulfill({json:{}});
  });

  await page.goto('http://fixture.test/#audit');
  await page.getByText('这一页需要登录').waitFor();
  await page.locator('#view').getByRole('button',{name:'登录管理后台'}).click();
  const dialog = page.getByRole('dialog',{name:'登录管理后台'});
  await dialog.getByLabel('密码').fill('fixture');
  await dialog.getByRole('button',{name:'登录',exact:true}).click();
  await dialog.waitFor({state:'hidden'});

  await page.getByText('这一页需要登录').waitFor({state:'detached'});
  await page.locator('tbody tr').filter({hasText:'fixture_action'}).waitFor();
  assert.deepEqual(errors,[]);
});

test('非总览路由登录刷新 hero 和侧页登录态且保留草稿 DOM', async t => {
  const browser = await chromium.launch({executablePath:process.env.RF4_TEST_BROWSER});
  t.after(() => browser.close());
  const page = await browser.newPage({viewport:{width:1280,height:900}, reducedMotion:'reduce'});
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.route('**/*', route => {
    const req = route.request(), url = new URL(req.url());
    if (!url.pathname.startsWith('/api/')) {
      return route.fulfill({path:path.join(__dirname,'web',url.pathname==='/'?'index.html':url.pathname.slice(1))});
    }
    const signedIn = req.headers().authorization === 'Bearer renewed';
    if (url.pathname === '/api/login') return route.fulfill({json:{token:'renewed'}});
    if (url.pathname === '/api/me') return signedIn ? route.fulfill({json:{username:'fixture'}}) : route.fulfill({status:401,json:{}});
    if (url.pathname === '/api/players/detail') {
      return signedIn
        ? route.fulfill({json:{uid:42,name:'夹具角色',level:3}})
        : route.fulfill({status:401,json:{}});
    }
    if (url.pathname === '/api/dashboard') {
      return route.fulfill({json:signedIn
        ? {sessions:3,players:9,tunables:41,items:32,audits:1,pg:'up'}
        : {pg:'up'}});
    }
    return route.fulfill({json:{}});
  });

  const heroValue = label => page.locator('.hero-side > div')
    .filter({has:page.locator('i',{hasText:label})}).locator('b').innerText();

  await page.goto('http://fixture.test/#mail/42');
  const draft = page.locator('#view textarea');
  await draft.fill('未发送的正文');
  await page.getByRole('button',{name:'添加物品'}).click();
  const side = page.locator('.side-page[aria-label="添加附件"]');
  const sideLogin = side.getByRole('button',{name:'登录管理后台'});
  await sideLogin.waitFor();
  assert.equal(await heroValue('在线玩家'),'—');
  await page.evaluate(() => {
    window.mailDraftBeforeLogin = document.querySelector('#view textarea');
    window.mailHeroBeforeLogin = document.querySelector('#view .hero');
    window.sidePageBeforeLogin = document.querySelector('.side-page');
  });

  // 从顶栏登录，侧页自己的 onDone 不会执行；全局登录态仍应同步到侧页。
  await page.locator('#loginBtn').click();
  const dialog = page.getByRole('dialog',{name:'登录管理后台'});
  await dialog.getByLabel('密码').fill('fixture');
  await dialog.getByRole('button',{name:'登录',exact:true}).click();
  await dialog.waitFor({state:'hidden'});
  await sideLogin.waitFor({state:'hidden'});
  await page.waitForFunction(() => document.querySelector('.hero-side .k1 b')?.textContent === '3');

  assert.equal(await heroValue('在线玩家'),'3');
  assert.equal(await heroValue('档案'),'9');
  assert.equal(await heroValue('可调参数'),'41');
  assert.equal(await draft.inputValue(),'未发送的正文');
  assert.ok(await page.evaluate(() =>
    window.mailDraftBeforeLogin === document.querySelector('#view textarea') &&
    window.mailHeroBeforeLogin === document.querySelector('#view .hero') &&
    window.sidePageBeforeLogin === document.querySelector('.side-page')));
  assert.deepEqual(errors,[]);
});
