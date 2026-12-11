import { api, post, h, Form, pblock, savebar } from '../core.js';
import { t } from '../i18n.js';

const url = '/api/enhancement-rule';

export async function enhancementView() {
  const rules = await api('/api/enhancement-rules');
  const editors = rules.map(ruleEditor);
  return {
    blocks: editors.map(editor => editor.block),
    isDirty: () => editors.some(editor => editor.isDirty()),
    busy: () => editors.some(editor => editor.busy()),
  };
}

function ruleEditor(rule) {
  const level = rule.targetLevel;
  const form = new Form();
  const rows = [
    form.row({ key: 'stones', label: t('admin.enhancement.stones'), kind: 'int', min: 1, max: 2147483647 }, rule.stones),
    form.row({ key: 'silver', label: t('admin.players.silver'), kind: 'float', min: 0.01, max: 1000000 }, rule.silverCents / 100),
    form.row({ key: 'successPercent', label: t('admin.enhancement.chance'), kind: 'int', min: 0, max: 100, unit: '%' }, rule.successPercent),
    form.row({ key: 'failureWearPercent', label: t('admin.enhancement.wear'), kind: 'int', min: 0, max: 99, help: t('admin.enhancement.wear_error') }, rule.failureWearPercent),
  ];
  const controls = h('div', { class: 'savebar-inline', style: { gridColumn: '1 / -1' } });
  const title = level === 1 ? t('admin.enhancement.level') : '+' + (level - 1) + ' → +' + level;
  const block = pblock(level, title, null, [...rows, controls], { id: level === 1 ? 'pg-enhancement' : 'pg-enhancement-' + level });
  let saving = false;
  function markInvalid(key, message) {
    const field = form.fields.get(key);
    field.input.setAttribute('aria-invalid', 'true');
    field.errEl.textContent = message;
    field.errEl.hidden = false;
    field.input.focus();
    throw new Error(message);
  }
  savebar(form, {
    inline: controls,
    onSave: async () => {
      const values = form.values(form.fields.keys());
      if (!/^\d+(?:\.\d{1,2})?$/.test(values.silver)) markInvalid('silver', t('admin.enhancement.silver_error'));
      if (Number(values.successPercent) < 100 && Number(values.failureWearPercent) === 0) {
        markInvalid('failureWearPercent', t('admin.enhancement.wear_error'));
      }
      saving = true;
      try {
        await post(url, {
          targetLevel: rule.targetLevel, stones: Number(values.stones), silverCents: Math.round(Number(values.silver) * 100),
          successPercent: Number(values.successPercent), failureWearPercent: Number(values.failureWearPercent),
        });
      } finally { saving = false; }
    },
  });
  return { block, isDirty: () => form.isDirty(), busy: () => saving };
}
