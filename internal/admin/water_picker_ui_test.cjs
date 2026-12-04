const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const webRoot = path.join(__dirname, 'web');
const html = `<!doctype html>
<html lang="zh"><head>
<meta charset="utf-8">
<link rel="stylesheet" href="/app/framework.css">
<link rel="stylesheet" href="/app/app.css">
<link rel="stylesheet" href="/app/theme-aerial.css">
</head><body><div id="host"></div>
<script type="module">
import { waterPicker } from '/app/pages/waters.js';
const list = [
  { loc: '拉多加湖', map_kind: 'lake' },
  { loc: '拉多加湖群岛', map_kind: 'lake' },
  { loc: '挪威海', map_kind: 'sea' },
];
const trigger = waterPicker({ list, loc: '拉多加湖', onPick: (loc) => { globalThis.__picked = loc; } });
document.querySelector('#host').append(trigger);
</script></body></html>`;

test('water picker searches, selects, closes and switches to a sheet', async () => {
  const browser = await chromium.launch({ headless: true, executablePath: process.env.RF4_TEST_BROWSER });
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', (error) => errors.push(error.message));
    await page.route('**/*', (route) => {
      const url = new URL(route.request().url());
      if (url.pathname === '/') return route.fulfill({ contentType: 'text/html; charset=utf-8', body: html });
      if (url.pathname.startsWith('/app/')) {
        const file = path.join(webRoot, url.pathname.replace(/^\//, ''));
        if (fs.existsSync(file)) {
          return route.fulfill({
            contentType: file.endsWith('.css') ? 'text/css; charset=utf-8' : 'text/javascript; charset=utf-8',
            body: fs.readFileSync(file),
          });
        }
      }
      return route.fulfill({ status: 404, body: '' });
    });

    await page.goto('http://localhost/');
    const trigger = page.locator('button.map-pick');
    await trigger.click();
    await page.locator('.map-pick-layer.is-open').waitFor();
    const search = page.getByRole('textbox', { name: '搜索水域' });
    await search.fill('拉多加');
    assert.equal(await page.locator('.map-pick-opt:visible').count(), 2);
    await page.locator('.map-pick-opt:visible').filter({ hasText: '拉多加湖群岛' }).click();
    await page.waitForFunction(() => globalThis.__picked === '拉多加湖群岛');

    await trigger.click();
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => document.querySelector('.map-pick-layer') === null);

    await page.setViewportSize({ width: 500, height: 760 });
    await trigger.click();
    await page.locator('.map-pick-layer[data-mode="sheet"].is-open').waitFor();
    assert.deepEqual(errors, []);
    await context.close();
  } finally {
    await browser.close();
  }
});
