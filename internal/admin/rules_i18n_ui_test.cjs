const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');
const { languages, catalog, assertLocalizedUI } = require('./i18n_test_helpers.cjs');

const webRoot = path.join(__dirname, 'web');

test('rules page translates every supported locale and preset state', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  for (const language of languages) {
    for (const scenario of ['mixed', 'realistic', 'legacy', 'unknown', 'grade', 'two_stage', 'other', ...(language === 'zh' ? ['spawn_success'] : [])]) {
      await t.test(`${language}/${scenario}`, async () => {
        const context = await browser.newContext({ reducedMotion: 'reduce', viewport: { width: 1440, height: 1000 } });
        try {
          const page = await context.newPage(), errors = [], writes = [];
          page.setDefaultTimeout(6000);
          page.on('pageerror', e => errors.push(e.message));
          await page.addInitScript(language => {
            window.__LANG__ = language;
            localStorage.setItem('rf4_admin_token', 'test-token');
          }, language);
          await page.route('**/*', route => {
            const url = new URL(route.request().url());
            if (url.pathname === '/') return route.fulfill({ path: path.join(webRoot, 'index.html') });
            if (url.pathname.startsWith('/app/')) {
              const file = path.join(webRoot, url.pathname.slice(1));
              return fs.existsSync(file) ? route.fulfill({ path: file }) : route.fulfill({ status: 404, body: '' });
            }
            if (route.request().method() === 'POST') writes.push(url.pathname);
            const data = {
              '/api/me': { username: 'test-admin' }, '/api/dashboard': {},
              '/api/tunables': scenario === 'two_stage' ? { grade_ratio_enabled: '0', two_stage_hunt_enabled: '1' } : { grade_ratio_enabled: '1' },
              '/api/fish/bite_mode': { mode: scenario === 'unknown' ? undefined : scenario },
            };
            return route.fulfill({ json: data[url.pathname] ?? {} });
          });
          const tab = ['grade', 'two_stage', 'spawn_success'].includes(scenario) ? 'grade' : scenario === 'other' ? 'other' : 'switches';
          await page.goto(`http://localization.test/#rules/${tab}`);
          await page.locator('#view h1').waitFor();
          const translations = catalog(language);
          if (scenario === 'spawn_success') {
            await page.locator('#view .stylecard').nth(1).click();
            await page.getByText(`已切换到「${translations['admin.rules.t843']}」，约 30 秒内生效`, { exact: true }).waitFor();
          }
          if (scenario === 'mixed' || scenario === 'unknown') {
            assert.ok((await page.locator('#view').textContent()).includes(translations[`admin.rules.${scenario === 'mixed' ? 'custom' : 'unknown'}_summary`]));
          }
          if (scenario === 'mixed') {
            await page.locator('#view .stylecard').first().click();
            await page.getByRole('dialog').waitFor();
          }
          if (['grade', 'two_stage'].includes(scenario)) {
            await page.locator('#view .grid-4 input[type="number"]').first().fill('20');
          }
          await assertLocalizedUI(page);
          assert.deepEqual(errors, []);
          assert.deepEqual(writes, scenario === 'spawn_success' ? ['/api/fish/spawn_mode'] : [], 'Only an explicit mode switch may save settings');
        } finally { await context.close(); }
      });
    }
  }
});

test('rules UI literals use translated keys', () => {
  const source = fs.readFileSync(path.join(webRoot, 'app/pages/rules.js'), 'utf8');
  assert.doesNotMatch(source.replace(/\/\/[^\n]*|\/\*[\s\S]*?\*\//g, ''), /[\u3400-\u9fff]/);
  const keys = [...source.matchAll(/\bt\('([^']+)'/g)].map(m => m[1]);
  for (const language of languages) {
    const translations = catalog(language);
    for (const key of keys) assert.ok(translations[key]?.trim(), `${language}: ${key}`);
  }
});
