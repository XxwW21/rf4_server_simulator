const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');
const { languages, catalog, assertLocalizedUI } = require('./i18n_test_helpers.cjs');

const web = path.join(__dirname, 'web');
const sourceLocation = catalog('zh')['admin.waters.t1312'];
const wildcard = catalog('zh')['admin.bait.t176'];
const settings = { bite_probability: 1, bite_delay_fixed: 0, bite_delay_scale: 1, bite_delay_max: 20, bite_delay_lure_max: 6 };
const fish = { fish_key: 'test-fish', name_zh: '原始鱼名', enabled: true, weight: 1, base_weight: 1 };
const profile = { uid: 42, name: '保存', level: 20 };
const item = { item_id: 'test-item', name: '原始物品名', store_id: 'fishing_store_test', silver: 100, gold: 0, stock: 10, base_silver: 100, base_gold: 0, base_stock: 10, has_override: false };
const zone = { id: 1, name: 'test-zone', loc: sourceLocation, kind: 'grid_rect', gx0: 0, gz0: 0, gx1: 1, gz1: 1, mode: 'boost', boost: 3, keep_others: 0.35, enabled: true, fish: [] };

const draft = '草稿保持原文 admin.user_note';
const rawText = [profile.name, profile.name.slice(0, 1), fish.name_zh, item.name, '管理员备注保持原文', draft];

async function open(browser, language, route) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 1100 }, reducedMotion: 'reduce' });
  const page = await context.newPage(), errors = [], writes = [];
  page.setDefaultTimeout(6000);
  page.on('pageerror', error => errors.push(error.message));
  await page.addInitScript(language => {
    window.__LANG__ = language;
    localStorage.setItem('rf4_admin_token', 'test-token');
  }, language);
  await page.route('**/*', requestRoute => {
    const request = requestRoute.request(), url = new URL(request.url());
    if (url.pathname === '/') return requestRoute.fulfill({ path: path.join(web, 'index.html') });
    if (url.pathname.startsWith('/paint-assets/')) {
      return requestRoute.fulfill({ path: path.join(__dirname, '../ecology/paint/web', url.pathname.split('/').pop()) });
    }
    if (url.pathname.startsWith('/app/')) {
      const file = path.join(web, url.pathname.slice(1));
      return fs.existsSync(file) ? requestRoute.fulfill({ path: file }) : requestRoute.fulfill({ status: 404, body: '' });
    }
    if (url.pathname === '/api/test-error') return requestRoute.fulfill({ status: 400, json: {
      error: catalog('zh')['admin.api.parameter_range'], error_key: 'admin.api.parameter_range', error_vars: { v0: 1, v1: 5 },
    } });
    if (request.method() !== 'GET') {
      writes.push({ path: url.pathname, body: request.postDataJSON() });
      return requestRoute.fulfill({ json: { ok: true, id: 1 } });
    }
    const data = {
      '/api/me': { username: 'test-admin' },
      '/api/dashboard': request.headers().authorization === 'Bearer test-token' ? { pg: 'up', sessions: 2, players: 3, items: 4, tunables: 1234, audits: 5678 } : { pg: 'up' },
      '/api/tunables': { grade_pct_qualified: '60', grade_pct_below: '25', grade_pct_trophy: '10', grade_pct_super: '5', bite_delay_max: '30', bite_delay_lure_max: '15' },
      '/api/fish/bite_mode': { spawn_mode: 'tier' },
      '/api/players': [profile], '/api/players/detail': profile,
      '/api/audit': [{ Action: 'tunable', Target: 'test-target', Detail: '管理员备注保持原文', Admin: 'test-admin', TS: 1700000000 }],
      '/api/fish/areas': [{ loc: sourceLocation, fish_count: 1, map_kind: 'none' }],
      '/api/fish/config': { area: sourceLocation, setting: settings, fish: [fish] },
      '/api/fish/zones': { zones: [zone] },
      '/api/bait/prefs': { rules_enabled: true, rows: [{ ...fish, has_rule: true, name_zh: 'test-fish-canonical', allow: [], deny: [], bottom_only: [], locs: [sourceLocation], source: 'override', enabled: true, diet: { lure: 1 }, layer: [0.1, 0.3, 0.8], qual_g: 100, trophy_g: 1000, bite_verdict: catalog('zh')['admin.bait_verdict.none'], bite_verdict_key: 'admin.bait_verdict.ready', bite_verdict_vars: { ready: 2 } }] },
      '/api/bait/categories': { categories: [{ key: 27, label: catalog('zh')['admin.catalog.bait'], label_key: 'admin.catalog.bait', children: [{ sub: 1, label: catalog('zh')['admin.bait_type.1'], label_key: 'admin.bait_type.1', count: 1 }] }] },
      '/api/bait/items': { rows: [] },
      '/api/hooks/profiles': { total: 1, profiles: [{ item_id: 'test-hook', name: 'Test hook', family: 'classic', size: 2, strength_kg: 3, entry_capacity_g: 100, solid_scale: 1, hold_scale: 1, small_fish_floor: 0, over_capacity_hold_floor: 0 }] },
      '/api/stores': [{ store_id: item.store_id, map_key: 'test-map', item_count: 1, override_count: 0, total_stock: 10 }],
      '/api/stores/items': [item],
      '/api/catalog/groups': [{ key: 'bait', name_key: 'admin.catalog.bait', count: 1 }],
      '/api/catalog/items': [{ ...item, group_name_key: 'admin.catalog.bait' }],
      '/api/release-notes': { content: '# Test document' }, '/api/about': { content: '# Test document' },
    };
    return requestRoute.fulfill({ json: data[url.pathname] ?? {} });
  });
  await page.goto(`http://localization.test/#${route}`);
  await page.locator('#view h1').first().waitFor();
  return { context, page, errors, writes };
}

test('localization checks allow raw player data while rejecting untranslated UI', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { context, page } = await open(browser, 'ru', 'mail/42');
  t.after(() => context.close());
  await page.getByText(profile.name, { exact: true }).first().waitFor();
  await assertLocalizedUI(page, rawText);
  await page.evaluate(() => {
    const button = document.createElement('button');
    button.id = 'untranslated-fixture';
    button.textContent = '未翻译的界面按钮';
    document.body.append(button);
  });
  await assert.rejects(() => assertLocalizedUI(page, rawText), { name: 'AssertionError' });
  await page.locator('#untranslated-fixture').evaluate(element => element.remove());
  await assertLocalizedUI(page, rawText);
});

test('raw data matching UI strings survives rendering and later DOM updates', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  for (const language of languages) await t.test(language, async () => {
    const { context, page, errors } = await open(browser, language, 'players/42');
    try {
      const name = page.locator('.player-identity strong');
      assert.equal(await name.textContent(), '保存');
      assert.equal(await name.getAttribute('title'), '保存');
      const raw = ['保存', '删除', '关闭', '5 分钟前'];
      await page.evaluate(async raw => {
        const { h } = await import('/app/core.js');
        document.body.append(h('section', { id: 'raw-values' }, raw.map(text => h('span', { text, title: text })), raw));
        // Exercise the mutation path that the old observer translated later.
        document.querySelector('#raw-values span').textContent = raw[0];
        await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      }, raw);
      assert.deepEqual(await page.locator('#raw-values span').allTextContents(), raw);
      assert.deepEqual(await page.locator('#raw-values span').evaluateAll(nodes => nodes.map(node => node.title)), raw);
      assert.equal(await page.locator('#raw-values').textContent(), raw.join('') + raw.join(''));
      assert.deepEqual(errors, []);
    } finally { await context.close(); }
  });
});

test('validation diagnostics translate without translating raw IDs', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  for (const language of languages) await t.test(language, async () => {
    const { context, page } = await open(browser, language, 'mail/42');
    try {
      const samples = [
        ['附件 保存 物品不存在', 'admin.mail_validation.missing', { item: '保存' }],
        ['附件 保存；删除 物品不存在', 'admin.mail_validation.missing', { item: '保存；删除' }],
        ['附件 test 数量 10001 超过单次领取上限 10000，玩家无法领取', 'admin.mail_validation.limit', { item: 'test', qty: 10001, limit: 10000 }],
        ['附件 box 无法展开: 内含物物品不存在: 删除', 'admin.mail_validation.expand', { item: 'box', detail: catalog(language)['admin.mail_validation.contents_missing'].replace('{item}', '删除') }],
        ['无效档位', 'admin.record_validation.grade', {}],
        ['保存：重量不在所选档位内，或该鱼种没有此档位', 'admin.record_validation.weight', { item: '保存' }],
        ['该鱼当前周期没有活跃区快照', 'admin.ecology.active_snapshot_missing', {}],
        [{ error: '本地角色不存在', error_key: 'admin.api.membership_profile_missing' }, 'admin.api.membership_profile_missing', {}],
      ].map(([source, key, vars]) => [source, catalog(language)[key].replace(/\{(\w+)\}/g, (_, name) => vars[name])]);
      samples.push([samples.slice(0, 3).map(([source]) => source), samples.slice(0, 3).map(([, expected]) => expected).join(catalog(language)['admin.common.semicolon'])]);
      for (const [source, expected] of samples) {
        const payload = Array.isArray(source) ? { error: source.join('；'), error_messages: source } : typeof source === 'object' ? source : { error: source };
        await page.route('**/api/attachment-error', route => route.fulfill({ status: 400, json: payload }));
        const result = await page.evaluate(async () => {
          const { api } = await import('/app/core.js');
          try { await api('/api/attachment-error'); } catch (error) { return error.message; }
        });
        assert.equal(result, expected);
      }
    } finally { await context.close(); }
  });
});

test('admin pages and shared controls honor every supported locale', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  for (const language of languages) {
    const translations = catalog(language);
    for (const route of ['dashboard', 'audit', 'bait', 'hooks', 'mail/42', 'shop', `waters/${encodeURIComponent(sourceLocation)}/fish`, `waters/${encodeURIComponent(sourceLocation)}/eco`, 'release', 'about']) {
      await t.test(`${language}/${route.split('/')[0]}/${route.endsWith('/eco') ? 'eco' : 'page'}`, async () => {
        const { context, page, errors, writes } = await open(browser, language, route);
        try {
          if (route === 'dashboard') {
            const notice = page.locator('.notice-bar > span');
            assert.ok((await notice.locator('b').textContent()).trim());
            const formatted = await page.evaluate(async () => (await import('/app/core.js')).fmt(1234567));
            const expected = await page.evaluate(language => new Intl.NumberFormat(language).format(1234567), language);
            assert.equal(formatted, expected);
            await page.getByRole('heading', { name: translations['admin.dashboard.overview'], exact: true }).waitFor();
            await page.evaluate(async () => (await import('/app/main.js')).logout());
            await page.locator('#view').getByText(translations['admin.dashboard.guest_only'], { exact: false }).first().waitFor();
          }
          if (route === 'bait') {
            await page.locator('.fishcard').waitFor();
            await page.locator('.fishcard .edit').click();
            await page.locator('.side-page').waitFor();
            await page.locator('.side-page details').evaluateAll(nodes => nodes.forEach(node => { node.open = true; }));
          }
          if (route === 'hooks') {
            await page.locator('#view tbody button').first().click();
            await page.locator('.side-page').waitFor();
          }
          if (route === 'shop') await page.locator('.tbl.shop').waitFor();
          if (route.endsWith('/eco')) await page.locator('.eco-zmap').waitFor();
          if (route === 'mail/42') {
            const textarea = page.locator('textarea').first();
            for (const [label, title, body] of [
              ['admin.mail.t541', 'admin.mail.server', 'admin.mail.server_2'],
              ['admin.mail.event', 'admin.mail.event_2', 'admin.mail.event_3'],
              ['admin.mail.t547', 'admin.mail.t548', 'admin.mail.server_3'],
            ]) {
              await textarea.fill('');
              await page.getByRole('button', { name: translations[label], exact: true }).click();
              assert.equal(await textarea.inputValue(), `${translations[title]}\n\n${translations[body]}`);
            }
            await textarea.fill(draft);
            await page.getByRole('button', { name: translations['admin.mail.t541'], exact: true }).click();
            await page.getByRole('dialog').getByRole('button', { name: translations['admin.shell.cancel'], exact: true }).click();
            assert.equal(await textarea.inputValue(), draft);

            await page.getByRole('button', { name: translations['admin.mail.t602'], exact: true }).click();
            await page.locator('.side-page').waitFor();
          }
          await assertLocalizedUI(page, rawText);
          const apiError = await page.evaluate(async () => {
            const { api } = await import('/app/core.js');
            try { await api('/api/test-error'); } catch (error) { return error.message; }
          });
          assert.equal(apiError, translations['admin.api.parameter_range'].replace('{v0}', '1').replace('{v1}', '5'));
          assert.deepEqual(errors, []);
          assert.deepEqual(writes, []);
        } finally { await context.close(); }
      });
    }
  }
});

test('translated bait selection preserves canonical request values', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  for (const language of languages) {
    await t.test(language, async () => {
      const { context, page, writes } = await open(browser, language, 'bait');
      try {
        const translations = catalog(language);
        await page.locator('.fishcard .edit').click();
        await page.locator('.side-page').getByRole('button', { name: translations['admin.bait.t233'], exact: true }).first().click();
        const picker = page.locator('.side-page').last();
        await picker.getByRole('radio', { name: translations['admin.bait.t291'], exact: true }).click();
        await picker.locator('.list-item').first().click();
        await assertLocalizedUI(page, rawText);
        const dialogMessage = new Promise(resolve => page.once('dialog', async dialog => {
          resolve(dialog.message());
          await dialog.dismiss();
        }));
        await page.evaluate(async () => (await import('/app/core.js')).reloadPage());
        assert.equal(await dialogMessage, translations['admin.bait.discard']);
        await page.locator('.side-page').getByRole('button', { name: translations['admin.bait.save_5'], exact: true }).click();
        await page.waitForFunction(() => document.querySelectorAll('.side-page').length === 0);
        const saved = writes.find(write => write.path === '/api/bait/rules');
        assert.ok(saved);
        assert.equal(saved.body.fish_zh, 'test-fish-canonical');
        assert.deepEqual(saved.body.allow, [wildcard]);
      } finally { await context.close(); }
    });
  }
});
