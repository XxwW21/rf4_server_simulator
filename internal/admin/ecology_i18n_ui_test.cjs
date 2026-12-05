const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');
const { languages, catalog, assertLocalizedUI } = require('./i18n_test_helpers.cjs');

const web = path.join(__dirname, 'web');
const loc = catalog('zh')['admin.waters.t1312'];
const calibration = { origin_x: 0, origin_z: 0, size: 400, paper: { offset_x: 0, offset_z: 0, scale: 5.12, width: 2048, height: 2048 } };
const fish = { fish_key: 'fixture_fish', name_zh: '原始鱼名', weight: 20, enabled: true };
const settings = { bite_probability: 1, bite_delay_fixed: 0, bite_delay_scale: 1, bite_delay_max: 20, bite_delay_lure_max: 6 };
const baitName = '原始饵名', groupName = '玩家原始分组';
const rawText = [fish.name_zh, baitName, groupName];

async function open(browser, language, t) {
  const context = await browser.newContext({ viewport: { width: 1600, height: 1100 }, reducedMotion: 'reduce' });
  t.after(() => context.close());
  const page = await context.newPage(), writes = [], errors = [], queries = [], unexpected = [];
  page.setDefaultTimeout(7000);
  page.on('pageerror', e => errors.push(e.message));
  t.after(() => { assert.deepEqual(errors, []); assert.deepEqual(unexpected, []); });
  await page.addInitScript(language => {
    window.__LANG__ = language;
    localStorage.setItem('rf4_admin_token', 'fixture-token');
  }, language);
  await page.route('**/*', async route => {
    const request = route.request(), url = new URL(request.url()), name = url.pathname;
    if (name === '/') return route.fulfill({ path: path.join(web, 'index.html') });
    if (name.startsWith('/app/')) return route.fulfill({ path: path.join(web, name.slice(1)) });
    if (name.startsWith('/paint-assets/')) return route.fulfill({ path: path.join(__dirname, '../ecology/paint/web', path.basename(name)) });
    if (name.startsWith('/maps/')) return route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="2048" height="2048"><rect width="2048" height="2048" fill="#234"/></svg>' });
    if (name.startsWith('/icons/')) return route.fulfill({ status: 404, body: '' });
    if (request.method() === 'POST' && ['/api/fish/paint', '/api/fish/water'].includes(name)) {
      writes.push({ path: name, body: request.postDataJSON() });
      return route.fulfill({ json: { ok: true, cells: 1 } });
    }
    if (name === '/api/fixture-error') return route.fulfill({ status: 400, json: { error: '热点倍率上限 4.25：再高会让非热点格权重低于 1，请减少热点格或扩大活动区' } });
    if (name.startsWith('/api/fish/') && url.searchParams.has('loc')) queries.push(url.searchParams.get('loc'));
    const data = {
      '/api/me': { username: 'fixture-admin' }, '/api/dashboard': {}, '/api/tunables': {},
      '/api/fish/areas': [{ loc, fish_count: 1, map_kind: 'grid', calibration, texture: 'maps/fixture.svg' }],
      '/api/fish/config': { area: loc, fish: [fish], setting: settings },
      '/api/fish/paint': { rows: [{ loc, fish_key: fish.fish_key, mode: 'area', weight: 20, color: '#ff6b6b', cells: [[0, 0, 20], [1, 0, 20], [2, 0, 20]], zone_cells: [[0, 0]], zone_points: [[1, 0]], zone_enabled: true, group: groupName }] },
      '/api/fish/paint/boosts': { rows: {} }, '/api/fish/water': { rows: [] },
      '/api/fish/paint/boost': { boost: 1, source: 'manual' },
      '/api/bait/categories': { categories: [{ key: 27, label: '饵料', label_key: 'admin.catalog.bait', count: 1, children: [{ sub: 1, label: '蠕虫', label_key: 'admin.bait_type.1', count: 1 }] }] },
      '/api/bait/items': { rows: [{ item_id: 'fixture_bait', name_zh: baitName, category: 27, category_name: '饵料', sub: 1, sub_label: '蠕虫' }] },
      '/api/fish/fish-bait-ranks': { fish_name: fish.name_zh, rows: [{ item_id: 'fixture_bait', name_zh: baitName, category_name: '饵料', sub_label: '蠕虫', tier: 0, evidence_tier: 1, official_pct: 50, strength: 1, diet_strength: 0.8, diet_label: '蠕虫', reason: '规则允许', weight: 20, share: 100 }], total: 1, denom: 20, present_weight: 20, point_weight: 20 },
      '/api/fish/hotspot-catch-expect': { ok: true, cell: [1, 1], fish_key: fish.fish_key, fish_name: fish.name_zh, bait: 'fixture_bait', bait_name: baitName, cell_in_hotspot: false, method: '浮钓/底钓', rods: 3, cycle_sec: 30, day: { hours: 12, target: 3, share_pct: 50 }, night: { hours: 12, target: 2, share_pct: 50 }, all: { target: 5, total: 10, share_pct: 50 }, note: '这条鱼没有好饵，按现有最适口饵估算。' },
    };
    if (name in data) return route.fulfill({ json: data[name] });
    if (name.startsWith('/api/')) unexpected.push(`${request.method()} ${name}`);
    return route.fulfill({ status: 404, json: { error: 'Unexpected fixture request' } });
  });
  await page.goto(`http://ecology.test/#waters/${encodeURIComponent(loc)}/eco`);
  await page.locator('.eco-zmap').waitFor();
  await page.waitForFunction(() => document.querySelector('.zmap-stage img')?.naturalWidth > 0);
  return { page, writes, queries };
}

async function clickMap(page) {
  const stage = page.locator('.zmap-stage');
  await stage.scrollIntoViewIfNeeded();
  const box = await stage.boundingBox();
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
}

test('ecology views and diagnostics translate every locale while retaining external names', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  for (const language of languages) await t.test(language, async st => {
    const { page, writes, queries } = await open(browser, language, st);
    const text = catalog(language);
    await assertLocalizedUI(page, rawText);
    await page.locator('button.map-pick').click();
    await page.locator('.map-pick-search').fill(text['admin.waters.t1312']);
    assert.equal(await page.locator('.map-pick-opt:visible').count(), 1);
    assert.equal(await page.locator('.map-pick-opt').getAttribute('data-loc'), loc);
    await assertLocalizedUI(page, rawText);
    await page.keyboard.press('Escape');

    await page.locator('.zmap-side .list-item.clickable').filter({ hasText: fish.name_zh }).click();
    for (const key of ['admin.ecology.text_044', 'admin.shop.waters_4', 'admin.ecology.text_042']) {
      await page.locator('.zmap-viewbar').getByRole('button', { name: text[key], exact: true }).click();
      await assertLocalizedUI(page, rawText);
    }
    await page.locator('.zmap-tools').getByRole('button', { name: text['admin.shop.t1032'], exact: true }).click();
    await clickMap(page);
    await page.locator('.zmap-float').getByText(baitName, { exact: false }).first().waitFor();
    await assertLocalizedUI(page, rawText);
    await page.locator('.zmap-float').getByRole('button', { name: text['admin.ecology.text_094'], exact: true }).click();
    await page.locator('.zmap-right-tabs').getByRole('tab', { name: text['admin.ecology.text_270'], exact: true }).click();
    await page.locator('.zmap-side').getByText(baitName, { exact: true }).waitFor();
    await assertLocalizedUI(page, rawText);

    const message = await page.evaluate(async () => {
      try { await (await import('/app/core.js')).api('/api/fixture-error'); } catch (error) { return error.message; }
    });
    assert.equal(message, text['admin.ecology.server_061'].replace('{v0}', '4.25'));
    assert.ok(queries.length > 3 && queries.every(value => value === loc));
    assert.deepEqual(writes, []);
  });
});

test('ecology edits preserve canonical identities and user group names in another locale', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page } = await open(browser, 'ru', t);
  const text = catalog('ru');
  await page.locator('.zmap-side .list-item.clickable').filter({ hasText: fish.name_zh }).click();
  const saved = page.waitForRequest(request => request.method() === 'POST' && new URL(request.url()).pathname === '/api/fish/paint' && request.postDataJSON().weight === 25);
  const weight = page.locator('.zmap-side').getByText(text['admin.ecology.text_199'], { exact: true }).locator('..').getByRole('spinbutton');
  await weight.fill('25');
  await weight.press('Tab');
  const body = (await saved).postDataJSON();
  assert.equal(body.loc, loc);
  assert.equal(body.fish_key, fish.fish_key);
  assert.equal(body.group, groupName);
  assert.equal(body.mode, 'area');
  assert.deepEqual(body.cells, [[0, 0, 25], [1, 0, 25], [2, 0, 25]]);
  assert.deepEqual(body.zone_cells, [[0, 0]]);

  await page.locator('.zmap-viewbar').getByRole('button', { name: text['admin.shop.waters_4'], exact: true }).click();
  await page.locator('.zmap-brush').getByRole('button', { name: text['admin.ecology.text_040'], exact: true }).click();
  await clickMap(page);
  const waterSaved = page.waitForRequest(request => request.method() === 'POST' && new URL(request.url()).pathname === '/api/fish/water');
  await page.locator('.zmap-actions').getByRole('button', { name: text['admin.ecology.text_240'], exact: true }).click();
  const water = (await waterSaved).postDataJSON();
  assert.equal(water.loc, loc);
  assert.equal(water.cells.length, 1);
  assert.equal(water.cells[0].kind, 'river');
  assert.equal(water.cells[0].depth, 20);
  await assertLocalizedUI(page, rawText);
});
