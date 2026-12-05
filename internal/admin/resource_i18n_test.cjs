const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { languages, catalog } = require('./i18n_test_helpers.cjs');

const root = path.join(__dirname, 'web/app');
const variables = text => [...new Set(text.match(/\{\w+\}/g) || [])].sort();
function sources(directory) {
  return fs.readdirSync(directory, { withFileTypes: true }).flatMap(entry => {
    const file = path.join(directory, entry.name);
    return entry.isDirectory() ? sources(file) : entry.name.endsWith('.js') && entry.name !== 'locales.data.js' ? [file] : [];
  });
}

test('locale resources cover explicit frontend keys and preserve message variables', () => {
  const base = catalog('zh');
  const files = [...sources(root), ...sources(path.join(__dirname, '../ecology/paint/web'))];
  const keys = new Set(files.flatMap(file => [...fs.readFileSync(file, 'utf8').matchAll(/['"](admin\.[\w.]+)['"]/g)].map(match => match[1])).filter(key => !key.endsWith('.')));
  for (const language of languages) {
    const translations = catalog(language);
    assert.deepEqual(Object.keys(translations).sort(), Object.keys(base).sort(), language);
    for (const key of keys) assert.ok(translations[key], `${language}: missing ${key}`);
    for (const [key, value] of Object.entries(translations)) {
      assert.deepEqual(variables(value), variables(base[key]), `${language}: ${key}`);
    }
  }
});
