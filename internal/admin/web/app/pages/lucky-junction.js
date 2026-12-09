import { api, btn, errText, h, hint, pblock, post } from '../core.js';
import { pickItem, itemIcon } from '../widgets.js';

const key = 'lucky_junction_wheel';
const maxAmount = 1_000_000;
const maxPrizes = 24;
const maxItems = 8;
const maxQty = 1000;
const fullProbability = 10_000;

function rewardMinor(value, currency) {
  if (!/^\d{1,7}(?:\.\d{1,2})?$/.test(value) || Number(value) > maxAmount) {
    throw Error(currency + '金额须为 0 至 1,000,000，最多两位小数。');
  }
  return Math.round(Number(value) * 100);
}

function percentageMinor(value) {
  if (!/^\d{1,3}(?:\.\d{1,2})?$/.test(value) || Number(value) > 100) return null;
  return Math.round(Number(value) * 100);
}

export async function luckyJunctionView() {
  const config = await api('/api/lucky-junction');
  let dirty = false;
  let busy = false;
  const status = h('p', { class: 'hint', role: 'status' });
  const error = h('p', { class: 'hint', role: 'alert' });
  const changed = () => { dirty = true; save.disabled = busy; error.textContent = ''; updateOddsTotal(); };
  const enabled = h('input', { type: 'checkbox', checked: config.enabled, onchange: changed });
  const rows = h('tbody');
  const prizes = [];
  const total = h('span', { class: 'hint', 'aria-live': 'polite' });
  const customOdds = h('input', { type: 'checkbox', checked: config.prizes.some(prize => prize.probabilityBps != null),
    onchange() {
      if (customOdds.checked && prizes.every(prize => prize.probability.value === '')) fillEqualOdds();
      drawRows();
      changed();
    },
  });
  const equalize = btn('平均分配', () => { fillEqualOdds(); changed(); });

  function fillEqualOdds() {
    const share = Math.floor(fullProbability / prizes.length);
    const remainder = fullProbability % prizes.length;
    prizes.forEach(({ probability }, index) => { probability.value = ((share + Number(index < remainder)) / 100).toFixed(2); });
  }

  function updateOddsTotal() {
    if (!customOdds.checked) {
      total.textContent = '等概率';
      return;
    }
    const values = prizes.map(({ probability }) => percentageMinor(probability.value.trim()));
    total.textContent = values.includes(null)
      ? '请填写每项概率'
      : '合计 ' + (values.reduce((sum, value) => sum + value, 0) / 100).toFixed(2) + '% / 100%';
  }

  function money(minor) {
    return h('input', { class: 'input', type: 'text', inputmode: 'decimal',
      required: true, value: String(minor / 100), oninput: changed });
  }

  function drawRows() {
    const equalOdds = (100 / prizes.length).toFixed(2) + '%';
    rows.replaceChildren(...prizes.map(({ name, silver, gold, probability, items, remove }, i) => {
      name.setAttribute('aria-label', '第 ' + (i + 1) + ' 格名称');
      silver.setAttribute('aria-label', '第 ' + (i + 1) + ' 格银币奖金');
      gold.setAttribute('aria-label', '第 ' + (i + 1) + ' 格金币奖金');
      probability.setAttribute('aria-label', '第 ' + (i + 1) + ' 项中奖概率');
      remove.disabled = busy || prizes.length <= 2;
      remove.setAttribute('aria-label', '删除第 ' + (i + 1) + ' 格');
      const select = btn('添加物品', () => pickItem({
        title: '选择第 ' + (i + 1) + ' 格的奖品', completeOnly: true,
        onPick: ({ item_id, name }) => {
          const duplicate = items.find(item => item.id === item_id);
          if (duplicate) { duplicate.qty.focus(); return; }
          items.push(makeItem({ itemId: item_id, name, qty: 1 }));
          drawRows();
          changed();
          items.at(-1).qty.focus();
        },
      }));
      select.disabled = items.length >= maxItems;
      select.setAttribute('aria-label', '第 ' + (i + 1) + ' 格添加物品');
      const itemFields = items.map(({ id, title, qty }, j) => {
        qty.setAttribute('aria-label', '第 ' + (i + 1) + ' 格 ' + title + ' 数量');
        const removeItem = btn('删除', () => {
          items.splice(j, 1);
          drawRows();
          changed();
        });
        removeItem.setAttribute('aria-label', '删除第 ' + (i + 1) + ' 格的 ' + title);
        return h('div', { class: 'row' }, itemIcon(id, 28), h('span', { class: 'grow' }, title), qty, removeItem);
      });
      return h('tr', {}, h('td', {}, String(i + 1)), h('td', {}, name), h('td', {}, silver), h('td', {}, gold),
        h('td', {}, customOdds.checked ? probability : h('span', { class: 'mono', text: equalOdds })),
        h('td', {}, h('div', { class: 'stack' }, ...itemFields, select)), h('td', {}, remove));
    }));
    add.disabled = busy || prizes.length >= maxPrizes;
    equalize.disabled = !customOdds.checked;
    updateOddsTotal();
  }

  function makeItem({ itemId, name, qty }) {
    return { id: itemId, title: name || itemId, qty: h('input', { class: 'input', type: 'number', min: 1, max: maxQty,
      required: true, value: qty, oninput: changed, style: { width: '76px' } }) };
  }

  function addPrize(prize, edit = false) {
    const name = h('input', { class: 'input', type: 'text', required: true, maxlength: 20, value: prize.label, oninput: changed });
    const silver = money(prize.silverMinor);
    const gold = money(prize.goldMinor ?? 0);
    const probability = h('input', { class: 'input', type: 'text', inputmode: 'decimal', oninput: changed,
      value: prize.probabilityBps == null ? '' : (prize.probabilityBps / 100).toFixed(2), style: { width: '76px' } });
    const items = (prize.items ?? []).map(makeItem);
    const remove = btn('移除', () => {
      const index = prizes.findIndex(row => row.name === name);
      if (prizes.length <= 2 || index < 0) return;
      prizes.splice(index, 1);
      drawRows();
      changed();
      (prizes[index]?.name || prizes[index - 1]?.name)?.focus();
    });
    prizes.push({ name, silver, gold, probability, items, remove });
    if (edit) { drawRows(); changed(); name.focus(); }
  }
  const add = btn('添加奖格', () => addPrize({ label: '', silverMinor: 0, probabilityBps: customOdds.checked ? 0 : undefined }, true));
  const save = btn('保存抽奖配置', async () => {
    if (busy) return;
    error.textContent = '';
    status.textContent = '';
    let settings;
    try {
      settings = { enabled: enabled.checked, prizes: prizes.map(({ name, silver, gold, probability, items }, i) => {
        const label = name.value.trim();
        if (!label || [...label].length > 10) throw Error('第 ' + (i + 1) + ' 格名称须为 1 至 10 个字符。');
        const prize = { label, silverMinor: rewardMinor(silver.value.trim(), '银币'), goldMinor: rewardMinor(gold.value.trim(), '金币'),
          items: items.map(({ id, qty }) => {
            const units = qty.valueAsNumber;
            if (!Number.isInteger(units) || units < 1 || units > maxQty) {
              throw Error('第 ' + (i + 1) + ' 格物品数量须为 1 至 ' + maxQty + ' 的整数。');
            }
            return { itemId: id, qty: units };
          }) };
        if (customOdds.checked) {
          const value = percentageMinor(probability.value.trim());
          if (value === null) throw Error('第 ' + (i + 1) + ' 项概率须在 0% 至 100% 之间，最多两位小数。');
          prize.probabilityBps = value;
        }
        return prize;
      }) };
      if (customOdds.checked && settings.prizes.reduce((sum, prize) => sum + prize.probabilityBps, 0) !== fullProbability) {
        throw Error('中奖概率总和须为 100%。');
      }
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
      h('span', {}, '金币场 · 固定 20 金币/抽')),
    h('div', { class: 'row' }, h('label', {}, customOdds, ' 自定义中奖概率'), equalize, total),
    h('div', { class: 'tbl' }, h('table', {},
      h('thead', {}, h('tr', {}, ...['顺序', '后台备注名称', '银币奖励', '金币奖励', '中奖概率（%）', '物品奖励', '操作']
        .map(value => h('th', { scope: 'col' }, value)))),
      rows)),
    h('div', { class: 'actions' }, add, save));
  return {
    blocks: [pblock(1, '老虎机抽奖', '挪威海老虎机', [
      h('div', { class: 'stack', style: { gridColumn: '1 / -1' } },
        hint('每格可同时发货币和物品。货币直接到账，物品通过游戏邮件领取。两种货币均为 0 且无物品时为未中奖。'),
        hint('自定义概率时，各项合计须为 100%，0% 的奖项抽不中。同一奖项在转盘上出现多次时，由这些格子平分该项概率。'),
        fieldset, status, error),
    ], { id: 'pg-lucky-junction' })],
    isDirty: () => dirty || busy,
    busy: () => busy,
  };
}
