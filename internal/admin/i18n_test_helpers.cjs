const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, 'web/app/locales');
const languages = fs.readdirSync(root).filter(name => name.endsWith('.json')).map(name => path.basename(name, '.json'));
const catalog = language => JSON.parse(fs.readFileSync(path.join(root, `${language}.json`), 'utf8'));

// rawText lists fixture data that may legitimately contain any script, including
// player names and message bodies. It does not exempt other text in those nodes.
async function assertLocalizedUI(page, rawText = []) {
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  const bad = await page.evaluate(async rawText => {
    const { LANG, RESIDUE_RE } = await import('/app/i18n.js');
    const values = [...new Set(rawText.filter(Boolean))].sort((a, b) => b.length - a.length);
    const untranslated = value => {
      const ui = values.reduce((text, raw) => text.replaceAll(raw, ''), value || '');
      return /admin\.[\w.]+/.test(ui) || (LANG !== 'zh' && RESIDUE_RE.test(ui));
    };
    const bad = [], walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const node = walker.currentNode, parent = node.parentElement;
      if (!parent || ['SCRIPT', 'STYLE', 'CODE', 'PRE'].includes(parent.tagName) || !parent.getClientRects().length) continue;
      if (untranslated(node.nodeValue)) bad.push(node.nodeValue);
    }
    for (const element of document.querySelectorAll('[title], [placeholder], [aria-label], [aria-valuetext]')) {
      if (!element.getClientRects().length) continue;
      for (const attribute of ['title', 'placeholder', 'aria-label', 'aria-valuetext']) {
        const value = element.getAttribute(attribute);
        if (value && untranslated(value)) bad.push(`${attribute}: ${value}`);
      }
    }
    return bad;
  }, rawText);
  assert.deepEqual(bad, []);
}

module.exports = { languages, catalog, assertLocalizedUI };
