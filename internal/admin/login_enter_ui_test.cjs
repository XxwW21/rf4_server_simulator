// 弹窗登录的回车路径：回车等同于点「登录」，连按只发一次请求，输入法确认候选词
// 的回车不触发提交。点击路径由 session_route / active_layout 等既有套件覆盖。
const {test} = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');

async function fixture(t, {delay = 0} = {}) {
  const browser = await chromium.launch({executablePath:process.env.RF4_TEST_BROWSER});
  t.after(() => browser.close());
  const page = await browser.newPage({viewport:{width:1280,height:800}, reducedMotion:'reduce'});
  page.setDefaultTimeout(5000);
  const logins = [];
  await page.route('**/*', async route => {
    const req = route.request(), url = new URL(req.url());
    if (url.pathname.startsWith('/icons/')) return route.fulfill({status:404,body:''});
    if (!url.pathname.startsWith('/api/')) {
      return route.fulfill({path:path.join(__dirname,'web',url.pathname==='/'?'index.html':url.pathname.slice(1))});
    }
    if (url.pathname === '/api/login') {
      logins.push(req.postDataJSON());
      if (delay) await new Promise(r => setTimeout(r, delay));
      return route.fulfill({json:{token:'entered'}});
    }
    if (url.pathname === '/api/me') {
      return req.headers().authorization === 'Bearer entered'
        ? route.fulfill({json:{username:'fixture'}})
        : route.fulfill({status:401,json:{}});
    }
    if (url.pathname === '/api/dashboard') return route.fulfill({json:{pg:'up'}});
    return route.fulfill({json:{}});
  });
  return {page, logins};
}

async function openLogin(page) {
  await page.goto('http://fixture.test/#dashboard');
  await page.getByRole('button',{name:'登录管理后台'}).first().click();
  const dialog = page.getByRole('dialog',{name:'登录管理后台'});
  await dialog.getByLabel('密码').waitFor();
  return dialog;
}

test('弹窗登录：密码框回车与点「登录」等价', async t => {
  const {page, logins} = await fixture(t);
  const dialog = await openLogin(page);
  await dialog.getByLabel('密码').fill('fixture');
  await dialog.getByLabel('密码').press('Enter');
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(logins, [{username:'admin', password:'fixture'}]);
  assert.equal(await page.evaluate(() => localStorage.getItem('rf4_admin_token')), 'entered');
});

test('弹窗登录：账号框回车同样提交', async t => {
  const {page, logins} = await fixture(t);
  const dialog = await openLogin(page);
  await dialog.getByLabel('密码').fill('fixture');
  await dialog.getByLabel('账号').press('Enter');
  await dialog.waitFor({state:'hidden'});
  assert.equal(logins.length, 1);
});

test('弹窗登录：请求未返回时连按两次回车只发一次', async t => {
  const {page, logins} = await fixture(t, {delay:400});
  const dialog = await openLogin(page);
  const pass = dialog.getByLabel('密码');
  await pass.fill('fixture');
  await pass.press('Enter');
  await pass.press('Enter');
  await dialog.waitFor({state:'hidden'});
  assert.equal(logins.length, 1);
});

test('弹窗登录：输入法确认候选词的回车不提交', async t => {
  const {page, logins} = await fixture(t);
  const dialog = await openLogin(page);
  await dialog.getByLabel('密码').fill('nihao');
  await page.evaluate(() => {
    document.querySelector('#lp').dispatchEvent(new KeyboardEvent('keydown', {
      key:'Enter', keyCode:229, isComposing:true, bubbles:true, cancelable:true,
    }));
  });
  await page.waitForTimeout(200);
  assert.equal(logins.length, 0);
  assert.ok(await dialog.isVisible());
});
