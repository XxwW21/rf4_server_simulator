// 9500 控制面板的内嵌译文引擎回归（不依赖浏览器）：
//   服务端原文（st.last_error、日志正文）只加目标语言前缀，正文逐字保留；
//   UI 文案仍然照常翻译；en / ru 都覆盖；zh 页不做任何替换。
//   引擎从 panel.html 的 RF4-I18N 块里取出，跑的是真实代码。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const html = fs.readFileSync(path.join(__dirname, 'panel.html'), 'utf8');
const CJK = /[\u3000-\u303f\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff\uff00-\uffef]/;

function engineSource() {
  const a = html.indexOf('<!--RF4-I18N-START-->');
  const b = html.indexOf('<!--RF4-I18N-END-->');
  assert.ok(a >= 0 && b > a, 'panel.html 里没有 RF4-I18N 块');
  const block = html.slice(a, b);
  const scripts = [...block.matchAll(/<script>([\s\S]*?)<\/script>/g)].map((m) => m[1]);
  return scripts[scripts.length - 1];
}

function loadPanelTr(lang) {
  const doc = { body: {}, title: '', readyState: 'complete' };
  const win = { RF4_LANG: lang };
  new Function('window', 'document', engineSource())(win, doc);
  return win.__rf4Tr;
}

// 引擎块里抽出的字典与回退链，用来核对「ru 缺值借 en / ja 缺值借 en」真的存在。
function loadEngineState(lang) {
  const engine = engineSource();
  const chainAt = engine.indexOf('var CHAIN = ');
  const chainEnd = chainAt >= 0 ? engine.indexOf(';', chainAt) : -1;
  assert.ok(chainAt >= 0 && chainEnd > chainAt, 'engine 块里找不到 CHAIN');
  const chainSrc = engine.slice(chainAt + 'var CHAIN = '.length, chainEnd);
  // MAPS 是 JSON.stringify(indent=2) 的产物，收尾是行首的 } 再跟 ;。
  const mapAt = engine.indexOf('var MAPS = ');
  const mapEnd = engine.indexOf('\n};', mapAt);
  assert.ok(mapAt >= 0 && mapEnd > mapAt, 'engine 块里找不到 MAPS');
  const mapsSrc = engine.slice(mapAt + 'var MAPS = '.length, mapEnd + 2);
  const doc = { body: {}, title: '', readyState: 'complete' };
  const win = { RF4_LANG: lang };
  new Function('window', 'document', engine)(win, doc);
  // CHAIN 现在按语言分列（对象），取当前语言那条回退链；旧线性数组不再支持。
  return { tr: win.__rf4Tr, chain: JSON.parse(chainSrc)[lang], maps: new Function('return ' + mapsSrc)() };
}

// 用注入的缺译键跑真实引擎：ja 缺值时必须借 en，不能先借到俄文。
function loadPanelTrWithMaps(lang, overrides) {
  const engine = engineSource();
  const mapAt = engine.indexOf('var MAPS = ');
  const mapEnd = engine.indexOf('\n};', mapAt);
  assert.ok(mapAt >= 0 && mapEnd > mapAt, 'engine 块里找不到 MAPS');
  const mapsSrc = engine.slice(mapAt + 'var MAPS = '.length, mapEnd + 2);
  const maps = JSON.parse(mapsSrc);
  for (const [code, patch] of Object.entries(overrides)) {
    assert.ok(maps[code], `MAPS 缺 ${code}`);
    Object.assign(maps[code], patch);
  }
  const patched = engine.slice(0, mapAt + 'var MAPS = '.length) +
    JSON.stringify(maps) + engine.slice(mapEnd + 2);
  const doc = { body: {}, title: '', readyState: 'complete' };
  const win = { RF4_LANG: lang };
  new Function('window', 'document', patched)(win, doc);
  return win.__rf4Tr;
}

function productionLangSwitchScript() {
  const src = fs.readFileSync(path.join(__dirname, '..', '..', 'internal', 'panelui', 'panelui.go'), 'utf8');
  const m = src.match(/func langSwitchScript\(\) string \{\s*return `([\s\S]*?)`\s*\}/);
  assert.ok(m, 'panelui.go 里找不到 langSwitchScript 的生产脚本');
  return m[1];
}

test('9500 语言菜单 Esc 后焦点回到按钮', async () => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  try {
    const page = await browser.newPage();
    const items = ['zh', 'en', 'ru', 'ja', 'fr'].map((c) =>
      `<a class="ls-item" role="menuitemradio" aria-checked="${c === 'en'}" href="?lang=${c}">${c}</a>`).join('');
    await page.setContent(`${productionLangSwitchScript()}` +
      `<nav id="lang-switch"><details class="ls"><summary class="ls-btn">English</summary>` +
      `<div class="ls-menu" role="menu">${items}</div></details></nav>`);
    await page.locator('summary').focus();
    await page.keyboard.press('Enter');
    assert.equal(await page.locator('details.ls').evaluate((e) => e.open), true, 'Enter 未展开菜单');
    await page.waitForFunction(() => document.activeElement?.classList.contains('ls-item'));
    assert.equal(await page.evaluate(() => document.activeElement?.classList.contains('ls-item')), true,
      '展开后焦点未落到当前语言项');
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('details.ls').evaluate((e) => e.open), false, 'Esc 未收起菜单');
    await page.waitForFunction(() => document.activeElement?.matches('#lang-switch summary'));
    assert.equal(await page.evaluate(() => document.activeElement?.matches('#lang-switch summary')), true,
      'Esc 后焦点未回到语言按钮');
  } finally {
    await browser.close();
  }
});

for (const lang of ['en', 'ru', 'fr']) {
  test(lang + ' 下 last_error 原文逐字保留，只翻前缀标签', () => {
    const tr = loadPanelTr(lang);
    const long = '写存档失败：角色 12345 的背包数据（第 3 页）校验不通过，已经回滚到上一个快照，请检查磁盘权限';
    assert.ok(long.length >= 40);
    const out = tr('最近一次出错：' + long);
    assert.ok(out.includes(long), lang + ' 把服务器原文改写了：' + out);
    assert.equal(CJK.test(out.replace(long, '')), false, lang + ' 前缀仍是中文：' + out);
  });
}

test('en 下 UI 文案照常翻译，zh 页不做任何替换', () => {
  const en = loadPanelTr('en');
  assert.equal(en('登录失败（HTTP 500）'), 'Sign-in failed (HTTP 500)');
  assert.equal(en('管理后台'), 'Admin console');
  const zh = loadPanelTr('zh');
  assert.equal(zh('最近一次出错：游戏逻辑'), '最近一次出错：游戏逻辑');
  assert.equal(zh('管理后台'), '管理后台');
});

test('en 页面里 UI 文本零 CJK 的既有口径不变', () => {
  const tr = loadPanelTr('en');
  for (const s of ['启动服务器', '可调参数', '运行日志', '返回首页']) {
    const out = tr(s);
    assert.equal(CJK.test(out), false, s + ' → ' + out + ' 仍含 CJK');
  }
});

test('ru 下 UI 文案翻成俄文且零 CJK', () => {
  const tr = loadPanelTr('ru');
  for (const s of ['启动服务器', '可调参数', '运行日志', '返回首页', '管理后台']) {
    const out = tr(s);
    assert.equal(CJK.test(out), false, s + ' → ' + out + ' 仍含 CJK');
    assert.notEqual(out, s, s + ' 没有命中 ru 译文');
  }
  // 俄文不是英文：这两条必须与 en 的输出不同，否则等于 ru 表被 en 覆盖了。
  const en = loadPanelTr('en');
  const ru = tr('启动服务器');
  assert.notEqual(ru, en('启动服务器'), 'ru 与 en 输出相同，ru 表可能没生效：' + ru);
  assert.match(ru, /[а-яА-Я]/, 'ru 输出里没有西里尔字母：' + ru);
});

// fr 与 en/ru 同口径：法文用拉丁字母，输出零 CJK 且必须与 en 不同。
test('fr 下 UI 文案翻成法文且零 CJK，回退链 fr → en → zh', () => {
  const tr = loadPanelTr('fr');
  for (const s of ['启动服务器', '可调参数', '运行日志', '返回首页', '管理后台']) {
    const out = tr(s);
    assert.equal(CJK.test(out), false, s + ' → ' + out + ' 仍含 CJK');
    assert.notEqual(out, s, s + ' 没有命中 fr 译文');
  }
  // 法文不是英文：这几条必须与 en 的输出不同，否则等于 fr 表被 en 覆盖了。
  const en = loadPanelTr('en');
  const fr = tr('启动服务器');
  assert.notEqual(fr, en('启动服务器'), 'fr 与 en 输出相同，fr 表可能没生效：' + fr);
  const { chain, maps } = loadEngineState('fr');
  assert.deepEqual(chain, ['fr', 'en', 'zh'], '回退链不是 fr→en→zh：' + JSON.stringify(chain));
  assert.ok(maps.fr && maps.en, 'MAPS 缺 fr 或 en');
  const probe = 'zz.probe.fr.fallback';
  assert.equal(probe in maps.fr, false, '探针键不该已经在 fr 字典里');
  const probeTr = loadPanelTrWithMaps('fr', {
    en: { [probe]: 'EN_FALLBACK' },
    ru: { [probe]: 'RU_FALLBACK' },
  });
  assert.equal(probeTr(probe), 'EN_FALLBACK', 'fr 缺译必须先借 en，不能借 ru');
});

test('回退链 ru → en → zh：ru 缺的键借 en，不认识的文本原样返回', () => {
  const { chain, maps, tr } = loadEngineState('ru');
  assert.deepEqual(chain, ['ru', 'en', 'zh'], '回退链不是 ru→en→zh：' + JSON.stringify(chain));
  assert.ok(maps.ru && maps.en, 'MAPS 缺 ru 或 en');
  // 只在 en 表里的键，ru 页必须借到 en 的值。
  const enOnly = Object.keys(maps.en).filter((k) => !(k in maps.ru));
  for (const k of enOnly) {
    assert.equal(tr(k), maps.en[k], 'ru 缺 ' + k + ' 时没有回退到 en');
  }
  // 两本字典都不认识的文本原样返回，不能露 key、不能变空串。
  const unknown = '这句话不在任何字典里';
  assert.equal(tr(unknown), unknown, '不认识的文本应原样返回');
});

test('回退链 ja → en → zh：ja 缺的键借 en，不借 ru', () => {
  const { chain, maps } = loadEngineState('ja');
  assert.deepEqual(chain, ['ja', 'en', 'zh'], '回退链不是 ja→en→zh：' + JSON.stringify(chain));
  assert.ok(maps.ja && maps.en && maps.ru, 'MAPS 缺 ja / en / ru');
  const probe = 'zz.probe.ja.fallback';
  assert.equal(probe in maps.ja, false, '探针键不该已经在 ja 字典里');
  const tr = loadPanelTrWithMaps('ja', {
    en: { [probe]: 'EN_FALLBACK' },
    ru: { [probe]: 'RU_FALLBACK' },
  });
  assert.equal(tr(probe), 'EN_FALLBACK', 'ja 缺译必须先借 en，不能借 ru');
});

test('ru / ja / fr 与 en 的键集一致（缺译由回退链兜住，多出的键是笔误）', () => {
  const { maps } = loadEngineState('ru');
  for (const code of ['ru', 'ja', 'fr']) {
    assert.ok(maps[code], 'MAPS 缺 ' + code);
    const extra = Object.keys(maps[code]).filter((k) => !(k in maps.en));
    assert.deepEqual(extra, [], code + ' 多出 en 里没有的键：' + extra.slice(0, 5).join(' | '));
  }
  const ruCjk = Object.keys(maps.ru).filter((k) => CJK.test(maps.ru[k]));
  assert.deepEqual(ruCjk, [], 'ru 字典值仍含 CJK：' + ruCjk.slice(0, 5).join(' | '));
  // fr 与 ru 同判据：法文用拉丁字母，出现任何 CJK 都是残留。ja 写汉字，判据是简体字形（不在此处）。
  const frCjk = Object.keys(maps.fr).filter((k) => CJK.test(maps.fr[k]));
  assert.deepEqual(frCjk, [], 'fr 字典值仍含 CJK：' + frCjk.slice(0, 5).join(' | '));
});
