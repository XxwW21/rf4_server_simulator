const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright');

test('equipment enhancement validates the full rule and saves silver in cents', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
  await page.addInitScript(() => localStorage.setItem('rf4_admin_token', 'fixture'));
  const webRoot = path.join(__dirname, 'web');
  const posts = [];
  const silverByLevel = [100, 10000, 50000, 100000, 200000, 300000, 400000, 500000, 600000, 700000];
  const rules = silverByLevel.map((silver, i) => ({
    targetLevel: i + 1, stones: i === 0 ? 3 : i * 10, silverCents: silver * 100,
    successPercent: i === 0 ? 70 : 100 - i * 10, failureWearPercent: 5,
  }));
  await page.route('**/*', async route => {
    const { pathname } = new URL(route.request().url());
    if (pathname === '/') return route.fulfill({ path: path.join(webRoot, 'index.html') });
    if (pathname.startsWith('/app/')) return route.fulfill({ path: path.join(webRoot, pathname.slice(1)) });
    if (pathname === '/api/enhancement-rules') return route.fulfill({ json: rules });
    if (pathname === '/api/enhancement-rule' && route.request().method() === 'POST') {
      const rule = route.request().postDataJSON();
      rules[rule.targetLevel - 1] = rule;
      posts.push(rule);
      return route.fulfill({ json: rule });
    }
    return route.fulfill({ json: pathname === '/api/me' ? { username: 'admin' } : {} });
  });
  await page.goto('http://enhancement.test/#tuning/enhancement');
  const card = page.locator('#pg-enhancement');
  const save = card.getByRole('button', { name: '保存修改' });
  const silver = card.getByRole('textbox', { name: '银币' });
  const wear = card.getByRole('textbox', { name: '失败增加磨损' });
  assert.equal(await silver.inputValue(), '100');
  await silver.fill('12.345');
  await save.click();
  assert.equal(await silver.getAttribute('aria-invalid'), 'true');
  await silver.fill('12.34');
  await wear.fill('0');
  await save.click();
  assert.equal(await wear.getAttribute('aria-invalid'), 'true');
  assert.equal(posts.length, 0);
  await card.getByRole('textbox', { name: /^成功率/ }).fill('100');
  await Promise.all([page.waitForResponse(res => res.request().method() === 'POST'), save.click()]);
  assert.deepEqual(posts, [{ targetLevel: 1, stones: 3, silverCents: 1234, successPercent: 100, failureWearPercent: 0 }]);
  await page.reload();
  assert.equal(await silver.inputValue(), '12.34');
  assert.equal(await wear.inputValue(), '0');
  assert.equal(await page.locator('section[id^="pg-enhancement"]').count(), 10);
  const high = page.locator('#pg-enhancement-10');
  assert.equal(await high.locator('.ptitle > b').textContent(), '+9 → +10');
  const highSilver = high.getByRole('textbox', { name: '银币' });
  assert.equal(await highSilver.inputValue(), '700000');
  await highSilver.fill('789.12');
  await Promise.all([page.waitForResponse(res => res.request().method() === 'POST'), high.getByRole('button', { name: '保存修改' }).click()]);
  assert.deepEqual(posts[1], { targetLevel: 10, stones: 90, silverCents: 78912, successPercent: 10, failureWearPercent: 5 });
  await page.reload();
  assert.equal(await highSilver.inputValue(), '789.12');
  assert.equal(await silver.inputValue(), '12.34');
});
