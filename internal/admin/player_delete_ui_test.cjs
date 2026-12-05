// 玩家详情页删除档案按钮：权限可见性、二次确认、加载态、成功回列表、失败留在原页。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright');

const WEB = path.join(__dirname, 'web');
const PLAYER = {
  uid: 42, name: '夹具角色', level: 3, xp: 200, silver: 5100, gold: 0, bank: 0,
  membership: 0, membership_exp: 0, membership_active: false, stars: 0, email: '',
  role: 0, banned: false, item_count: 0, keepnet_count: 0, mail_count: 0,
  items: [], keepnet: [], mails: [], skills: [], skill_total: 0, skill_spent: 0,
  skill_bonus: 0, available_points: 0, happy_hour: {},
};

async function openPlayers(browser, { deleteStatus = 200, deleteDelay = 0 } = {}) {
  const page = await browser.newPage({ reducedMotion: 'reduce' });
  page.setDefaultTimeout(5000);
  await page.addInitScript(() => localStorage.setItem('rf4_admin_token', 'fixture'));
  let deleted = false;
  const writes = [];
  await page.route('**/*', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const p = url.pathname;
    if (p === '/' || p.startsWith('/app/')) {
      return route.fulfill({ path: path.join(WEB, p === '/' ? 'index.html' : p.slice(1)) });
    }
    if (p === '/api/players/delete') {
      writes.push(req.postDataJSON());
      if (deleteDelay) await new Promise((r) => setTimeout(r, deleteDelay));
      deleted = true;
      return deleteStatus === 200
        ? route.fulfill({ json: { ok: true } })
        : route.fulfill({ status: deleteStatus, json: { error: '模拟删除失败' } });
    }
    const json = {
      '/api/me': { username: 'test' },
      '/api/dashboard': {},
      '/api/tunables': {},
      '/api/players': deleted ? [] : [{ uid: 42, name: '夹具角色', level: 3, online: false, online_known: true, banned: false }],
      '/api/players/detail': PLAYER,
    }[p] ?? {};
    return route.fulfill({ json });
  });
  await page.goto('http://player-delete.test/#players/42/profile');
  await page.getByRole('heading', { name: `${PLAYER.name}（UID ${PLAYER.uid}）`, exact: true }).waitFor();
  return { page, writes };
}

test('登录后的玩家详情页确认删除、显示加载态并回到列表', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());

  const { page, writes } = await openPlayers(browser, { deleteDelay: 400 });
  const button = page.getByRole('button', { name: '删除玩家档案' });
  await button.waitFor();
  await button.click();
  const dialog = page.getByRole('dialog', { name: '删除玩家档案？' });
  await dialog.waitFor();
  assert.ok(await dialog.getByText('确定要永久删除当前玩家的全部档案信息吗？此操作不可撤销', { exact: true }).isVisible());
  assert.equal(await dialog.getByRole('button', { name: '取消' }).count(), 1);
  await dialog.getByRole('button', { name: '确认删除' }).click();

  // 请求期间按钮必须进入禁用加载态，避免重复提交。
  await page.locator('button.is-loading[aria-busy="true"]').waitFor();
  assert.equal(await page.getByRole('button', { name: '删除玩家档案' }).count(), 0);

  await page.getByText('删除成功', { exact: true }).waitFor();
  assert.deepEqual(writes, [{ uid: 42 }]);
  await page.waitForFunction(() => location.hash === '#players');
  await page.getByText('先在上面选一个玩家。', { exact: false }).waitFor();
});

test('删除失败保留当前玩家页并恢复按钮', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page } = await openPlayers(browser, { deleteStatus: 500 });
  await page.getByRole('button', { name: '删除玩家档案' }).click();
  await page.getByRole('dialog', { name: '删除玩家档案？' }).getByRole('button', { name: '确认删除' }).click();
  await page.getByText('模拟删除失败', { exact: true }).waitFor();
  assert.equal(await locationHash(page), '#players/42/profile');
  const button = page.getByRole('button', { name: '删除玩家档案' });
  await button.waitFor();
  assert.equal(await button.isEnabled(), true);
  assert.equal(await page.locator('button.is-loading').count(), 0);
});

async function locationHash(page) {
  return page.evaluate(() => location.hash);
}

test('窄屏下删除按钮仍在视口内可点击', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page } = await openPlayers(browser);
  for (const width of [1280, 320]) {
    await page.setViewportSize({ width, height: 800 });
    const button = page.getByRole('button', { name: '删除玩家档案' });
    await button.scrollIntoViewIfNeeded();
    const box = await button.boundingBox();
    assert.ok(box, `${width}px 下按钮不可见`);
    assert.ok(box.x >= 0 && box.x + box.width <= width + 1, `${width}px 下按钮超出视口: ${JSON.stringify(box)}`);
    assert.ok(box.height >= 24, `${width}px 下按钮高度异常: ${box.height}`);
    await button.click();
    const dialog = page.getByRole('dialog', { name: '删除玩家档案？' });
    await dialog.waitFor();
    await dialog.getByRole('button', { name: '取消' }).click();
  }
});
