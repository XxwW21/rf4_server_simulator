import { api, btn, errText, h, hint, pblock, post } from '../core.js';

const key = 'lucky_junction_wheel';
const maxAmount = 1_000_000;
const maxPrizes = 24;

function silverMinor(value) {
  if (!/^\d{1,7}(?:\.\d{1,2})?$/.test(value) || Number(value) > maxAmount) {
    throw Error('银币金额须为 0 至 1,000,000，最多两位小数。');
  }
  return Math.round(Number(value) * 100);
}

export async function luckyJunctionView() {
  const config = await api('/api/lucky-junction');
  let dirty = false;
  let busy = false;
  const status = h('p', { class: 'hint', role: 'status' });
  const error = h('p', { class: 'hint', role: 'alert' });
  const changed = () => { dirty = true; save.disabled = busy; error.textContent = ''; };
  const enabled = h('input', { type: 'checkbox', checked: config.enabled, onchange: changed });
  const price = money(config.costMinor);
  const rows = h('tbody');
  const prizes = [];

  function money(minor) {
    return h('input', { class: 'input', type: 'text', inputmode: 'decimal',
      required: true, value: String(minor / 100), oninput: changed });
  }

  function drawRows() {
    rows.replaceChildren(...prizes.map(({ name, award, remove }, i) => {
      name.setAttribute('aria-label', '第 ' + (i + 1) + ' 格名称');
      award.setAttribute('aria-label', '第 ' + (i + 1) + ' 格银币奖金');
      remove.disabled = busy || prizes.length <= 2;
      remove.setAttribute('aria-label', '删除第 ' + (i + 1) + ' 格');
      return h('tr', {}, h('td', {}, String(i + 1)), h('td', {}, name), h('td', {}, award), h('td', {}, remove));
    }));
    add.disabled = busy || prizes.length >= maxPrizes;
  }

  function addPrize(prize, edit = false) {
    const name = h('input', { class: 'input', type: 'text', required: true, maxlength: 20, value: prize.label, oninput: changed });
    const award = money(prize.silverMinor);
    const remove = btn('移除', () => {
      const index = prizes.findIndex(row => row.name === name);
      if (prizes.length <= 2 || index < 0) return;
      prizes.splice(index, 1);
      drawRows();
      changed();
      (prizes[index]?.name || prizes[index - 1]?.name)?.focus();
    });
    prizes.push({ name, award, remove });
    if (edit) { drawRows(); changed(); name.focus(); }
  }
  const add = btn('添加奖格', () => addPrize({ label: '', silverMinor: 0 }, true));
  const save = btn('保存抽奖配置', async () => {
    if (busy) return;
    error.textContent = '';
    status.textContent = '';
    let settings;
    try {
      settings = { enabled: enabled.checked, costMinor: silverMinor(price.value.trim()), prizes: prizes.map(({ name, award }, i) => {
        const label = name.value.trim();
        if (!label || [...label].length > 10) throw Error('第 ' + (i + 1) + ' 格名称须为 1 至 10 个字符。');
        return { label, silverMinor: silverMinor(award.value.trim()) };
      }) };
    } catch (err) {
      error.textContent = errText(err);
      return;
    }
    busy = true;
    fieldset.disabled = true;
    try {
      await post('/api/tunables', { key, value: JSON.stringify(settings) });
      dirty = false;
      status.textContent = settings.enabled ? '已保存，挪威海的老虎机已启用。' : '已保存，老虎机抽奖已停用。';
    } catch (err) {
      error.textContent = errText(err);
    } finally {
      busy = false;
      fieldset.disabled = false;
      save.disabled = !dirty;
    }
  }, 'primary');
  save.disabled = true;
  config.prizes.forEach(prize => addPrize(prize));
  drawRows();
  const fieldset = h('fieldset', { class: 'stack', style: { border: '0', margin: '0', padding: '0', minWidth: '0' } },
    h('div', { class: 'two gapped' },
      h('label', {}, enabled, ' 启用老虎机抽奖'),
      h('label', { class: 'stack' }, '单抽金额（银币）', price)),
    h('div', { class: 'tbl' }, h('table', {},
      h('thead', {}, h('tr', {}, ...['顺序', '奖格名称', '奖金（银币）', '操作'].map(value => h('th', { scope: 'col' }, value)))),
      rows)),
    h('div', { class: 'actions' }, add, save));
  return {
    blocks: [pblock(1, '老虎机抽奖', '挪威海咖啡馆', [
      h('div', { class: 'stack', style: { gridColumn: '1 / -1' } },
        hint('最多配置 24 格，满 24 格时按列表顺序沿边框顺时针排列。奖金填 0 表示空奖，单抽金额填 0 表示免费抽奖。'),
        fieldset, status, error),
    ], { id: 'pg-lucky-junction' })],
    isDirty: () => dirty || busy,
    busy: () => busy,
  };
}
