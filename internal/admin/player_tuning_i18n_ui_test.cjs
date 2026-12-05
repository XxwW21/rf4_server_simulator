const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');
const { languages, catalog: dict, assertLocalizedUI } = require('./i18n_test_helpers.cjs');

const webRoot = path.join(__dirname, 'web');

test('player and tuning components use explicit, translated locale keys', () => {
  for (const name of ['players', 'tuning', 'event-gifts']) {
    const source = fs.readFileSync(path.join(webRoot, `app/pages/${name}.js`), 'utf8');
    const code = source.replace(/\/\/[^\n]*|\/\*[\s\S]*?\*\//g, '');
    assert.doesNotMatch(code, /[\u3400-\u9fff]/, `${name}: untranslated UI literal`);
    const keys = [...source.matchAll(/\bt\('([^']+)'/g)].map(m => m[1]);
    for (const lang of languages) {
      const translations = dict(lang);
      for (const key of keys) assert.ok(translations[key]?.trim(), `${name}/${lang}: ${key}`);
    }
  }
});

const player = {
  uid: 42, name: '测试玩家', level: 20, xp: 1234567, silver: 123456, gold: 7890,
  online: true, online_known: true, item_count: 1, keepnet_count: 1, mail_count: 1,
  skill_total: 24, skill_spent: 6, available_points: 18,
  happy_hour: { qualified: true, active: true, remaining_seconds: 300 },
  items: [{ guid: 'test-item-instance', item_id: 'test-item', name: '删除', container: 'bag', qty: 2, durability: 1 }],
  keepnet: [{ echo_guid: 'test-catch', species: 'test-fish', name_zh: '关闭', weight_g: 500, cat: 1 }],
  mails: [{ id: 7, text: '保存', kind: 1, read: false, created_ts: 1700000000 }],
  skills: [{ skill_id: 4, name_key: 'admin.skills.bait_harvesting', points: 10 }, { skill_id: 99, name_key: 'admin.skills.unknown', points: 0 }],
};

const rawText = [player.name, player.name.slice(0, 1), player.items[0].name, player.keepnet[0].name_zh, player.mails[0].text];

async function openPage(browser, lang, hash, { signedIn = true, pace = true, emptyMail = false, happyStarted = true } = {}) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, reducedMotion: 'reduce' });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const errors = [], writes = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.addInitScript(({ lang, signedIn }) => {
    window.__LANG__ = lang;
    if (signedIn) localStorage.setItem('rf4_admin_token', 'test-token');
  }, { lang, signedIn });
  const settings = { bite_pace_enabled: pace ? '1' : '0', skill_gain_mode: 'custom', event_newyear_enabled: '1', event_anniversary_enabled: '0', event_branches: '13', event_stage_gifts: '{"13":{"1":[{"item":"test-item","qty":1}]}}' };
  await page.route('**/*', route => {
    const request = route.request(), url = new URL(request.url());
    if (url.pathname === '/') return route.fulfill({ path: path.join(webRoot, 'index.html') });
    if (url.pathname.startsWith('/app/')) {
      const file = path.join(webRoot, url.pathname.slice(1));
      return fs.existsSync(file) ? route.fulfill({ path: file }) : route.fulfill({ status: 404, body: '' });
    }
    if (request.method() === 'POST') {
      writes.push(url.pathname);
      return route.fulfill({ json: { backup: 'test-backup', available_points: 18 } });
    }
    const data = {
      '/api/me': { username: 'test-admin' }, '/api/dashboard': {},
      '/api/players': [player], '/api/players/detail': { ...player, happy_hour: { ...player.happy_hour, started: happyStarted }, mails: emptyMail ? [{ ...player.mails[0], text: '' }] : player.mails },
      '/api/tunables': settings,
      '/api/players/records': { level: 'test-map', maps: [{ level: 'test-map', name: 'Test map' }], fish: [{ fish_key: 'test-fish', name: 'Test fish', grade: 1, weight_g: 500 }] },
      '/api/fish/pool': [{ fish_key: 'test-fish', name_zh: '关闭', min_g: 100, max_g: 1000 }],
      '/api/catalog/items': [{ item_id: 'test-item', name: '删除' }],
    };
    return route.fulfill({ json: data[url.pathname] ?? {} });
  });
  await page.goto(`http://localization.test/#${hash}`);
  await page.locator('#view h1').waitFor();
  return { context, page, errors, writes };
}

test('Chinese mail deletion keeps its original attachment-only wording', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { context, page, writes } = await openPage(browser, 'zh', 'players/42/mail', { emptyMail: true });
  t.after(() => context.close());
  await page.locator('#view tbody button').first().click();
  const dialog = page.getByRole('dialog');
  await dialog.waitFor();
  assert.ok((await dialog.innerText()).includes(`${player.name}（UID 42） · 只有附件。不能恢复。`));
  assert.deepEqual(writes, []);
});

test('happy hour activation state and reset controls honor every locale', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  for (const lang of languages) for (const started of [false, true]) {
    await t.test(`${lang}/${started ? 'active' : 'ready'}`, async () => {
      const { context, page, errors, writes } = await openPage(browser, lang, 'players/42/profile', { happyStarted: started });
      try {
        const text = dict(lang);
        const expected = started ? text['admin.happy_hour.active'].replace('{minutes}', '5') : text['admin.happy_hour.ready'];
        const status = page.locator('#view').getByText(expected, { exact: true });
        await status.first().waitFor();
        assert.equal(await status.count(), 2, 'Profile and sidebar must agree on activation state');
        if (!started) {
          await page.getByRole('button', { name: text['admin.happy_hour.reset'], exact: true }).click();
          const dialog = page.getByRole('dialog');
          assert.equal(await dialog.locator('.dialog-head h3').textContent(), text['admin.happy_hour.reset_title'].replace('{name}', player.name));
          assert.equal(await dialog.locator('.dialog-head p').textContent(), text['admin.happy_hour.reset_desc']);
          await dialog.getByRole('button', { name: text['admin.shell.cancel'], exact: true }).click();
          assert.deepEqual(writes, []);
          await page.getByRole('button', { name: text['admin.happy_hour.reset'], exact: true }).click();
          const request = page.waitForRequest(request => new URL(request.url()).pathname === '/api/players/happy-hour/reset');
          await page.getByRole('dialog').getByRole('button', { name: text['admin.happy_hour.reset'], exact: true }).click();
          assert.deepEqual((await request).postDataJSON(), { uid: player.uid });
          await page.getByText(text['admin.happy_hour.reset_saved'], { exact: true }).waitFor();
        }
        await assertLocalizedUI(page, rawText);
        assert.deepEqual(errors, []);
      } finally { await context.close(); }
    });
  }
});

test('player and tuning pages honor every supported locale', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  for (const lang of languages) {
    const text = dict(lang);
    for (const tab of ['profile', 'items', 'keepnet', 'records', 'skills', 'mail']) {
      await t.test(`${lang}/players/${tab}`, async () => {
        const { context, page, errors, writes } = await openPage(browser, lang, `players/42/${tab}`);
        try {
          if (tab === 'records') await page.locator('.records-toolbar').waitFor();
          await assertLocalizedUI(page, rawText);
          if (tab === 'profile') {
            await page.getByRole('button', { name: text['admin.players.t649'], exact: true }).click();
            await page.getByRole('dialog').waitFor();
            assert.ok((await page.getByRole('dialog').innerText()).includes(player.name));
            await assertLocalizedUI(page, rawText);
          }
          if (tab === 'skills') {
            const content = await page.locator('#view').innerText();
            assert.ok(content.includes(text['admin.skills.bait_harvesting']));
            assert.ok(content.includes(text['admin.skills.unknown'].replace('{id}', '99')));
          }
          if (['items', 'keepnet', 'mail'].includes(tab)) {
            const rawValue = tab === 'items' ? player.items[0].name : tab === 'keepnet' ? player.keepnet[0].name_zh : player.mails[0].text;
            assert.ok((await page.locator('#view tbody').textContent()).includes(rawValue));
            await page.locator('#view tbody button').first().click();
            await page.getByRole('dialog').waitFor();
            await assertLocalizedUI(page, rawText);
          }
          if (tab === 'keepnet') {
            await page.getByRole('dialog').locator('.dialog-foot button').first().click();
            await page.getByRole('button', { name: text['admin.players.t734'], exact: true }).click();
            const panel = page.locator('.side-page');
            await panel.waitFor();
            await assertLocalizedUI(page, rawText);
            await panel.getByPlaceholder(text['admin.players.search_4'], { exact: true }).fill('test-fish');
            await panel.locator('.list-item').first().click();
            await panel.locator('.help').filter({ hasText: player.keepnet[0].name_zh }).waitFor();
            await assertLocalizedUI(page, rawText);
          }
          assert.deepEqual(errors, []);
          assert.deepEqual(writes, [], 'Opening dialogs must not modify player data');
        } finally { await context.close(); }
      });
    }
    for (const tab of ['gameplay', 'reward', 'event']) {
      await t.test(`${lang}/tuning/${tab}`, async () => {
        const { context, page, errors } = await openPage(browser, lang, `tuning/${tab}`);
        try {
          await assertLocalizedUI(page, rawText);
          if (tab === 'reward') {
            const content = await page.locator('#view').innerText();
            const tuningLabels = { sea_fishing: 'admin.tuning.sea_fishing_label', groundbait_mixing: 'admin.tuning.groundbait_label', lure_crafting: 'admin.tuning.lure_crafting_label' };
            for (const key of ['float_fishing', 'spin_fishing', 'bottom_fishing', 'sea_fishing', 'bait_harvesting', 'groundbait_mixing', 'cooking', 'lure_crafting']) {
              assert.ok(content.includes(text[tuningLabels[key] || `admin.skills.${key}`]), key);
            }
            if (lang === 'zh') for (const label of ['海洋钓鱼', '配置诱饵', '制作拟饵']) assert.ok(content.includes(label), label);
          }
          assert.deepEqual(errors, []);
        } finally { await context.close(); }
      });
    }
    await t.test(`${lang}/pace-disabled`, async () => {
      const { context, page, errors } = await openPage(browser, lang, 'tuning/gameplay', { pace: false });
      try { await assertLocalizedUI(page, rawText); assert.deepEqual(errors, []); }
      finally { await context.close(); }
    });
    await t.test(`${lang}/guest`, async () => {
      const { context, page, errors } = await openPage(browser, lang, 'players/42/profile', { signedIn: false });
      try { await assertLocalizedUI(page, rawText); assert.deepEqual(errors, []); }
      finally { await context.close(); }
    });
  }
});
