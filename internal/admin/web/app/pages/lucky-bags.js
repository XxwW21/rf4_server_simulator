import { apiList, btn, empty, errText, h, hint, pblock, post, svg, toast } from '../core.js';
import { itemIcon, pickItem } from '../widgets.js';

const key = 'fishing_lucky_bags';
const priceKey = 'gift_pond_gold_cents';
const percent = (bp) => `${bp / 100}%`;

function basisPoints(value) {
  if (!/^\d{1,3}(\.\d{1,2})?$/.test(value)) return NaN;
  const [whole, fraction = ''] = value.split('.');
  return Number(whole) * 100 + Number(fraction.padEnd(2, '0'));
}

function bagThumbnail(itemID) {
  const img = itemIcon(itemID, 64);
  const thumbnail = h('span', { class: 'lucky-bag-thumbnail', 'aria-hidden': 'true' }, img);
  img.onerror = () => thumbnail.replaceChildren(svg(
    '<path d="M8 9 5.5 3h13L16 9m-8 0h8l4 6.5a3.5 3.5 0 0 1-3 5.5H7a3.5 3.5 0 0 1-3-5.5L8 9Zm4 0-2.5 4M12 9l2.5 4"/>', 30));
  return thumbnail;
}

export async function luckyBagView(tunables) {
  const source = tunables[key];
  const config = source ? JSON.parse(source) : [];
  const catalog = await apiList('/api/catalog/items?q=gift_bag&limit=100');
  const bagItems = catalog.filter((item) => item.category === 73);
  const bagNames = new Map(bagItems.map((item) => [item.item_id, item.name]));
  const rewardNames = new Map();
  const draft = config.map((bag) => ({ ...bag, drop: String(bag.drop_bp / 100),
    rewards: (bag.rewards || []).map((reward) => ({ ...reward, chance: String(reward.chance_bp / 100) })) }));
  let dirty = false;
  let busy = false;
  let configured = Boolean(source);
  const status = h('p', { class: 'hint', role: 'status' });
  const failure = h('p', { class: 'hint', role: 'alert', tabindex: '-1', hidden: true });
  const cards = h('div', { class: 'stack' });
  const total = h('p', { class: 'hint', 'aria-live': 'polite' });
  const picker = h('select', { class: 'select', 'aria-label': '添加福袋类型' });

  function markEdited() {
    dirty = true;
    failure.hidden = true;
    updateStatus();
  }

  function updateStatus() {
    const sum = draft.reduce((acc, bag) => acc + basisPoints(bag.drop), 0);
    total.textContent = Number.isNaN(sum) ? '掉率须为最多两位小数的百分比' : `总掉率 ${percent(sum)}，上限 100%`;
    status.textContent = '福袋地图上，单钩手竿每次有效鱼讯抽取一次。已钓到的福袋保留原奖池。';
    save.disabled = busy || (configured && !dirty);
    add.disabled = busy || !picker.value;
  }

  function numberField(label, value, min, max, step, onEdit) {
    const input = h('input', { class: 'input', type: 'number', min, max, step, value, required: true,
      oninput: (e) => { onEdit(e.target.value); markEdited(); } });
    return h('label', { class: 'stack', style: { flex: '1', minWidth: '115px', gap: '4px' } }, label, input);
  }

  function lookupRewardName(itemID) {
    if (!rewardNames.has(itemID)) {
      const query = new URLSearchParams({ q: itemID, limit: '1' });
      rewardNames.set(itemID, apiList('/api/catalog/items?' + query, { preserveSession: true })
        .catch(() => [])
        .then((items) => items.find((item) => item.item_id === itemID)?.name?.trim() || '未知物品'));
    }
    return rewardNames.get(itemID);
  }

  function rewardRow(bag, reward, index, updatePoolTotal) {
    const itemID = reward.item_id;
    const change = btn('', () => pickItem({ title: '选择奖励物品', onPick: (item) => {
      Object.assign(reward, item); markEdited(); draw();
    } }), 'ghost lucky-bag-reward-name', { title: itemID });
    const remove = btn('移除奖励', () => { bag.rewards.splice(index, 1); markEdited(); draw(); }, 'ghost');
    const showName = (name) => {
      if (name === itemID) name = '未知物品';
      change.textContent = name;
      change.setAttribute('aria-label', `更换第 ${index + 1} 行奖励物品，当前 ${name}`);
      remove.setAttribute('aria-label', `移除第 ${index + 1} 行奖励 ${name}`);
    };
    showName(reward.name || '读取物品名称…');
    if (!reward.name) lookupRewardName(itemID).then((name) => {
      if (reward.item_id !== itemID) return;
      reward.name = name;
      showName(name);
    });
    return h('div', { class: 'row', style: { flexWrap: 'wrap', alignItems: 'end' } },
      h('div', { class: 'grow', style: { flexBasis: '175px' } }, change),
      numberField('数量', reward.quantity, 1, 10000, 1, (value) => { reward.quantity = value; }),
      numberField('开出概率（%）', reward.chance, 0.01, 100, 0.01, (value) => { reward.chance = value; updatePoolTotal(); }),
      remove);
  }

  function bagCard(bag, index) {
    const pool = h('p', { class: 'hint', 'aria-live': 'polite' });
    const updatePoolTotal = () => {
      const sum = bag.rewards.reduce((acc, reward) => acc + basisPoints(reward.chance), 0);
      pool.textContent = Number.isNaN(sum) ? '开出概率须为最多两位小数的百分比' : `奖励概率合计 ${percent(sum)}，有奖励时须等于 100%`;
    };
    updatePoolTotal();
    return h('section', { class: 'card stack', style: { padding: '14px' }, 'aria-label': bag.item_id },
      h('div', { class: 'row', style: { flexWrap: 'wrap', alignItems: 'end' } },
        h('div', { class: 'lucky-bag-identity' }, h('div', {},
          h('strong', {}, bagNames.get(bag.item_id) || bag.item_id), h('div', { class: 'hint mono' }, bag.item_id)),
        bagThumbnail(bag.item_id)),
        numberField('掉率（%）', bag.drop, 0, 100, 0.01, (value) => { bag.drop = value; }),
        btn('移除福袋', () => { draft.splice(index, 1); markEdited(); draw(); }, 'ghost', { 'aria-label': `移除福袋 ${bag.item_id}` })),
      h('div', { class: 'stack' }, bag.rewards.map((reward, i) => rewardRow(bag, reward, i, updatePoolTotal))),
      h('div', { class: 'row', style: { flexWrap: 'wrap' } }, pool,
        btn('添加奖励', () => pickItem({ title: '选择奖励物品', onPick: (item) => {
          bag.rewards.push({ ...item, quantity: 1, chance: bag.rewards.length ? '' : '100' }); markEdited(); draw();
        } }), 'ghost')));
  }

  function draw() {
    const picked = new Set(draft.map((bag) => bag.item_id));
    picker.replaceChildren(h('option', { value: '', text: '请选择福袋' }), ...bagItems.filter((item) => !picked.has(item.item_id))
      .map((item) => h('option', { value: item.item_id, text: item.name ? `${item.name} · ${item.item_id}` : item.item_id })));
    cards.replaceChildren(...(draft.length ? draft.map(bagCard) : [empty('暂无福袋掉落配置')]));
    updateStatus();
  }

  function addBag() {
    if (!picker.value || draft.some((bag) => bag.item_id === picker.value)) return;
    draft.push({ item_id: picker.value, drop: '0', rewards: [] });
    markEdited(); draw();
  }

  const add = btn('添加福袋', addBag, 'ghost');
  const save = h('button', { type: 'submit', class: 'btn primary' }, '保存福袋配置');
  const form = h('form', { class: 'stack', style: { gridColumn: '1 / -1' }, onsubmit: async (e) => {
    e.preventDefault();
    if (busy) return;
    const value = draft.map((bag) => ({ item_id: bag.item_id, drop_bp: basisPoints(bag.drop),
      rewards: bag.rewards.map((reward) => ({ item_id: reward.item_id, quantity: Number(reward.quantity), chance_bp: basisPoints(reward.chance) })) }));
    busy = true;
    form.querySelector('fieldset').disabled = true;
    failure.hidden = true;
    updateStatus();
    try {
      if (value.some((bag) => !Number.isFinite(bag.drop_bp) || bag.rewards.some((reward) => !Number.isFinite(reward.chance_bp)))) {
        throw new Error('掉率和开出概率最多保留两位小数');
      }
      await post('/api/tunables', { key, value: JSON.stringify(value) });
      configured = true;
      dirty = false;
      toast('福袋配置已保存');
    } catch (error) {
      failure.textContent = errText(error);
      failure.hidden = false;
      failure.focus();
    } finally {
      busy = false;
      form.querySelector('fieldset').disabled = false;
      updateStatus();
    }
  } }, status, failure,
    h('fieldset', { class: 'stack', style: { margin: '0', padding: '0', border: '0', minWidth: '0' } },
      h('div', { class: 'row', style: { flexWrap: 'wrap' } }, picker, add), total, cards, h('div', { class: 'row' }, save)));
  picker.addEventListener('change', updateStatus);
  draw();

  let savedPrice = Number(tunables[priceKey] || 0);
  let savingPrice = false;
  const price = h('input', { class: 'input', type: 'number', min: 0, max: 1000000, step: 0.01,
    value: savedPrice / 100, required: true });
  const priceStatus = h('p', { class: 'hint', role: 'status' });
  const priceButton = h('button', { type: 'submit', class: 'btn primary' }, '保存票价');
  const ticketForm = h('form', { class: 'stack', onsubmit: async (e) => {
    e.preventDefault();
    if (savingPrice) return;
    const [whole, fraction = ''] = price.value.split('.');
    const cents = Number(whole) * 100 + Number(fraction.padEnd(2, '0'));
    savingPrice = true;
    priceButton.disabled = true;
    priceStatus.textContent = '';
    try {
      await post('/api/tunables', { key: priceKey, value: String(cents) });
      savedPrice = cents;
      toast('福袋地图票价已保存');
    } catch (error) {
      priceStatus.textContent = errText(error);
    } finally {
      savingPrice = false;
      priceButton.disabled = false;
    }
  } }, h('label', { class: 'stack' }, '入场票价（金币）', price),
  hint('每张票限时 30 分钟。设为 0 暂停新购票。玩家重新登录后会看到新票价。'), priceStatus, priceButton);

  return { blocks: [pblock(1, '福袋地图门票', '', [ticketForm]),
    pblock(2, '福袋掉落与奖励', '每个福袋独立设置掉率。每次打开抽取一行奖励。', [form], { id: 'pg-lucky-bags' })],
    isDirty: () => dirty || busy || savingPrice || price.value === '' || Number(price.value) !== savedPrice / 100,
    busy: () => busy || savingPrice };
}
