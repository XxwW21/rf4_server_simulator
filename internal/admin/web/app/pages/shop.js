import { t } from '../i18n.js';
// 商店：货架价格 / 库存。结构照演示页——hero + 二级页签 + 两栏（左表格右信息块）。
import { h, apiList, post, errText, pageHead, work, ib, h2s, h3s, hint, kv, pill, empty, btn, confirmDialog, replaceHash, pushHash, setCrumbTail } from '../core.js';
import gameStorePrices from './game-store.js';

const plain = (c) => String(c / 100);
const effective = (x) => t('admin.shop.effective_values', { v0: plain(x.silver), v1: plain(x.gold), v2: x.stock });

const STORE_KIND = [
  [/^fishing_?store/, t('admin.shop.t940')], [/^food_?store/, t('admin.shop.t941')], [/^tool_store/, t('admin.shop.t942')], [/^workshop/, t('admin.shop.t943')], [/^boatstation/, t('admin.shop.t944')],
  [/^atm/, t('admin.shop.t945')], [/^admin/, t('admin.shop.waters')], [/^monkeycola/, t('admin.shop.t947')], [/^ny_?ba+za+r/i, t('admin.shop.t948')], [/^cafestore/, t('admin.shop.t949')],
  [/^bakery/, t('admin.shop.t950')], [/^craft_baits/, t('admin.shop.t951')], [/^craft_lures/, t('admin.shop.t952')], [/^farmstore/, t('admin.shop.shop')], [/^fishstore/, t('admin.shop.t954')],
  [/^housestore/, t('admin.shop.shop_2')], [/^milkstore/, t('admin.shop.t956')], [/^sawmill/, t('admin.shop.t957')], [/^mill/, t('admin.shop.t958')], [/^paseka/, t('admin.shop.t959')],
  [/^rentbike/, t('admin.shop.t960')], [/^tours/, t('admin.shop.t961')], [/^arbuz/, t('admin.shop.t962')],
];
const storeKind = (id) => (STORE_KIND.find(([re]) => re.test(id)) || [null, id])[1];

// 物品类别：真服 item_id 前缀本身就带品类，按前缀读，不猜。
const ITEM_KIND = [
  [/^rod_/, t('admin.shop.t963')], [/^reel_/, t('admin.shop.t964')], [/^line_/, t('admin.shop.t965')], [/^bait_boil/, t('admin.shop.t966')], [/^bait_/, t('admin.shop.t966')],
  [/^lure_/, t('admin.shop.t968')], [/^hook_/, t('admin.shop.t969')], [/^float_/, t('admin.shop.t970')], [/^feeder/, t('admin.shop.t971')], [/^container/, t('admin.shop.t972')], [/^food_/, t('admin.shop.t973')],
  [/^papermap|^map_/, t('admin.shop.t974')], [/^spare_/, t('admin.shop.t975')], [/^tool_/, t('admin.shop.t976')],
];
const itemKind = (id) => (ITEM_KIND.find(([re]) => re.test(id || '')) || [null, ''])[1];

const tabs = { price: t('admin.shop.price'), stock: t('admin.shop.stock') };
const units = { silver: t('admin.shop.t979'), gold: t('admin.shop.t980'), stock: t('admin.shop.t981') };
const fieldName = { silver: t('admin.shop.t982'), gold: t('admin.shop.gold'), stock: t('admin.shop.stock') };
const LIMIT = 2000; // ListAdminStoreItems 先按 q 过滤，再截取 limit；没有 offset。
const storeLabel = (s) => (s.map_key || s.store_id).replace(/^level_\d+_?/, '') || s.map_key;
const label = (x) => t('admin.common.named_id', { name: x.name || x.item_id, id: x.item_id });

export default function shop(params, scope) {
  if (params[0] === 'game-currency') return gameStorePrices(scope);
  // 旧控件曾把「店/页签」当成一个参数编码。
  if (params.length === 1 && /\/(price|stock)$/.test(params[0])) params = params[0].split('/');
  const tabOnly = params.length === 1 && Object.hasOwn(tabs, params[0]);
  let tab = (tabOnly ? params[0] : params[1]) === 'stock' ? 'stock' : 'price';
  let storeId = tabOnly ? '' : params[0]; // 默认店一旦选定，就不能在刷新时换成另一家。
  setCrumbTail(tabs[tab]);
  let stores = [], cur, items = [], query = '', water = params[2] || '', changedOnly = false, shown = 50;
  const hash = (id, tabKey) => '#shop/' + [id, tabKey, water].filter(Boolean).map(encodeURIComponent).join('/');
  let active = true, busy = false, loading = true, error = '';
  let generation = 0;
  // 每份草稿绑定本页的店和商品，不从当前表格位置或可见行反推写入目标。
  const drafts = new Map();
  const body = h('div'), aside = h('div'), tabBar = h('div', { id: 'tabs' });
  const report = h('p', { role: 'status', 'aria-live': 'polite' });
  scope.setLeaveGuard(() => busy || drafts.size > 0);
  scope.setPageCleanup(() => { active = false; body.inert = true; });

  const readItems = (q, filtered = false) => apiList('/api/stores/items?' + new URLSearchParams({ store_id: cur.store_id, q, limit: LIMIT, ...(filtered ? {overrides_only:'1'} : {}) }));
  const readItem = async (id) => {
    const x = (await readItems(id)).find(x => x.store_id === cur.store_id && x.item_id === id);
    if (!x) throw new Error(t('admin.shop.t985'));
    return x;
  };
  function follow(e, action) {
    if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey || e.button !== 0) return;
    e.preventDefault(); action();
  }
  function selectStore(id) {
    if (busy || !id || id === storeId) return;
    if (drafts.size && !window.confirm(t('admin.shop.switch'))) return;
    drafts.clear(); storeId = id; cur = stores.find(s => s.store_id === id);
    report.textContent = ''; shown = 50;
    pushHash(hash(id, tab)); syncNavigation(); drawAside(); reload();
  }
  const waterSelect = h('select', { 'aria-label': t('admin.shop.waters_2'), onchange: e => {
    water = e.target.value;
    if (storeId) replaceHash(hash(storeId, tab));
    syncStores(); syncNavigation();
  } });
  const storeSelect = h('select', { id: 'storeSel', onchange: e => {
    const id = e.target.value; e.target.value = cur?.store_id || ''; selectStore(id);
  } });
  const picker = h('div', { class:'storebar' }, h('label', {}, t('admin.shop.waters_3'), waterSelect), h('label', {}, t('admin.shop.shop_3'), storeSelect));
  function syncStores() {
    const options = stores.filter(s => !water || s.map_key === water);
    waterSelect.replaceChildren(h('option', {value:''}, t('admin.shop.all')), ...[...new Set(stores.map(s => s.map_key).filter(Boolean))].sort().map(k => h('option', {value:k}, k)));
    waterSelect.value = water;
    storeSelect.replaceChildren(h('option', {value:''}, t('admin.shop.select')),
      ...(cur && !options.includes(cur) ? [h('option', {value:cur.store_id}, t('admin.shop.editing_other_water', { v0: cur.store_id }))] : []),
      ...options.map(s => h('option', {value:s.store_id}, `${storeKind(s.store_id)} · ${storeLabel(s)} · ${s.store_id}`)));
    listSlot.replaceChildren(storesBlock());
  }
  function storesBlock() {
    const rows = stores.filter(s => !water || s.map_key === water);
    return h('div', {}, h3s(t('admin.shop.store_count', { v0: rows.length })), h('div', { class: 'tbl shops' }, h('table', {},
      h('thead', {}, h('tr', {}, [t('admin.shop.t994'), t('admin.shop.waters_4'), t('admin.shop.t1004'), t('admin.shop.t1012')].map(t => h('th', {}, t)))),
      h('tbody', {}, rows.map(s => h('tr', { dataset:{store:s.store_id}, onclick: e => { if (!e.target.closest('a')) selectStore(s.store_id); } },
        h('td', {}, h('a', { href: hash(s.store_id, tab), onclick:e => follow(e, () => selectStore(s.store_id)) }, s.store_id)),
        h('td', {}, storeLabel(s)), h('td', {}, s.item_count), h('td', {}, s.override_count)))))));
  }

  const save = btn(t('admin.shop.save'), () => write(), 'primary');
  function syncSave() {
    save.disabled = busy || loading || !!error || !drafts.size;
    save.textContent = drafts.size ? t('admin.shop.save_count', { v0: drafts.size }) : t('admin.shop.save');
  }
  const display = (field, n) => field === 'stock' ? String(n) : plain(n);
  function cell(x, field) {
    const id = x.item_id, original = x.has_override ? display(field, x[field]) : '';
    const input = h('input', { class: 'input num', type: 'number', min: 0, step: field === 'stock' ? 1 : '0.01',
      'aria-label': t('admin.shop.override_field', { v0: x.name || id, v1: fieldName[field] }), value: drafts.get(id)?.fields[field]?.raw ?? original,
      placeholder: display(field, x['base_' + field]), oninput: () => {
        const draft = drafts.get(id) || { name: label(x), fields: {} };
        if (input.validity.valid && input.value === original) delete draft.fields[field];
        else draft.fields[field] = { raw: input.value, valid: input.validity.valid };
        if (Object.keys(draft.fields).length) drafts.set(id, draft); else drafts.delete(id);
        syncSave();
      } });
    return h('span', { class: 'unit' }, input, h('i', {}, units[field]));
  }
  function table() {
    const rows = items, price = tab === 'price';
    return h('div', {}, hint(t('admin.shop.visible_items', { v0: Math.min(shown, rows.length), v1: rows.length }) + (items.length === LIMIT ? t('admin.shop.query_limit', { v0: LIMIT }) : '')),
      h('div', { class: 'tbl shop' }, h('table', {},
        h('thead', {}, h('tr', {}, [t('admin.shop.t1004'), t('admin.shop.base'), price ? t('admin.shop.price_2') : t('admin.shop.stock_3'), t('admin.shop.t1008'), t('admin.shop.t1009')].map(t => h('th', {}, t)))),
        h('tbody', {}, rows.slice(0, shown).map(x => h('tr', {},
          h('td', {}, h('b', {}, x.name || x.item_id), h('div', { class: 'mono' }, x.item_id), itemKind(x.item_id)),
          h('td', { class: 'num' }, price ? t('admin.shop.base_price', { v0: plain(x.base_silver), v1: plain(x.base_gold) }) : t('admin.shop.stock_count', { v0: x.base_stock })),
          h('td', { class: 'num' }, price ? [cell(x, 'silver'), cell(x, 'gold')] : cell(x, 'stock')),
          h('td', {}, pill(x.has_override ? t('admin.shop.t1012') : t('admin.shop.t1013'), x.has_override ? 'ok' : ''), h('div', {}, effective(x))),
          h('td', {}, x.has_override ? btn(t('admin.shop.t1014'), () => write(x), 'ghost') : '—')))))),
      !rows.length ? empty(t('admin.shop.none')) : null,
      rows.length > shown ? btn(t('admin.shop.t1016'), () => { shown += 50; drawShelf(); }, 'ghost') : null);
  }

  async function write(resetItem) {
    if (!active || busy || loading || error) return;
    const batch = resetItem ? [[resetItem.item_id, { name: label(resetItem) }]] : [...drafts];
    if (!batch.length) return;
    if (!resetItem && batch.some(([,d]) => Object.entries(d.fields).some(([k,v]) => !v.valid || (v.raw !== '' && !Number.isSafeInteger(Math.round(Number(v.raw) * (k === 'stock' ? 1 : 100))))))) {
      report.textContent = t('admin.shop.stock_4'); return;
    }
    busy = true; body.inert = true;
    try {
      const ok = await confirmDialog({ title: resetItem ? t('admin.shop.restore_item', { v0: label(resetItem) }) : t('admin.shop.save_confirm', { v0: batch.length }),
        desc: cur.store_id + t('admin.common.colon') + (resetItem ? t('admin.shop.gold_2')
          : batch.map(([,d]) => d.name + t('admin.common.colon') + Object.entries(d.fields).map(([k,v]) => `${fieldName[k]} ${v.raw === '' ? t('admin.shop.use_base_value') : v.raw + units[k]}`).join(t('admin.common.list_separator'))).join(t('admin.common.semicolon')) + t('admin.shop.save_5')),
        confirm: resetItem ? t('admin.shop.t1023') : t('admin.shop.save_6') });
      if (!ok || !active) return;
      const saved = [], failed = [];
      for (const [id, draft] of batch) {
        if (!active) break;
        const target = { store_id: cur.store_id, item_id: id };
        try {
          if (resetItem) await post('/api/stores/items/reset', target);
          else {
            // 接口只能写整行。核对同店同 ID 的最新生效值，不能从可见表格补 0。
            const x = await readItem(id);
            if (!active) break;
            for (const field of Object.keys(units)) {
              const edit = draft.fields[field];
              target[field] = !edit ? x[field] : edit.raw === '' ? x['base_' + field] : Math.round(Number(edit.raw) * (field === 'stock' ? 1 : 100));
            }
            await post('/api/stores/items/update', target);
          }
          drafts.delete(id);
          try { const x = await readItem(id); saved.push(draft.name + t('admin.common.colon') + effective(x) + t('admin.common.open_parenthesis') + (x.has_override ? t('admin.shop.t1012') : t('admin.shop.t1013')) + t('admin.common.close_parenthesis')); }
          catch (e) { saved.push(t('admin.shop.written_read_failed', { v0: draft.name, v1: errText(e) })); }
        } catch (e) { failed.push(draft.name + t('admin.common.colon') + errText(e)); }
      }
      report.textContent = [saved.length && t('admin.shop.success') + saved.join(t('admin.common.semicolon')) + t('admin.shop.t1028'), failed.length && t('admin.shop.t1029') + failed.join(t('admin.common.semicolon'))].filter(Boolean).join(t('admin.common.period'));
      if (active) await reload(true);
    } finally { busy = false; body.inert = !active; syncSave(); }
  }

  const heading = h2s(tabs[tab]), shelf = h('div'), listSlot = h('div');
  const progress = h('span', {class:'hint', role:'status'});
  const search = h('input', {type:'search', 'aria-label':t('admin.shop.search'), placeholder:t('admin.shop.name')});
  const form = h('form', {class:'actions shop-filters', onsubmit:e => {
    e.preventDefault(); if (busy || !cur) return;
    query = search.value.trim(); shown = 50; reload();
  }}, search, h('button', {class:'ghost', type:'submit'}, t('admin.shop.t1032')),
    h('label', {}, h('input', {type:'checkbox', onchange:e => { changedOnly = e.target.checked; shown = 50; reload(); }}), t('admin.shop.t1033')),
    btn(t('admin.shop.refresh'), () => { if (!busy && !loading) reload(true); }, 'ghost'), progress);
  const footer = h('footer', {class:'actions'}, hint(t('admin.shop.price_3')),
    btn(t('admin.shop.discard'), () => { drafts.clear(); report.textContent = ''; drawShelf(); }, 'ghost'), save);
  const links = Object.entries(tabs).map(([k,title]) => h('a', {href:hash(storeId,k), dataset:{tab:k}, onclick:e => follow(e, () => {
    if (busy || k === tab) return;
    tab = k; pushHash(hash(storeId,tab)); setCrumbTail(title); syncNavigation();
    if (!loading) drawShelf();
  })}, title));
  tabBar.append(h('nav', {class:'tabs','aria-label':t('admin.shop.t1037')}, links));
  body.append(heading, picker, form, report, shelf, footer, listSlot);
  function syncNavigation() {
    heading.textContent = tabs[tab]; storeSelect.value = cur?.store_id || '';
    for (const link of links) {
      link.href = hash(storeId,link.dataset.tab);
      if (link.dataset.tab === tab) link.setAttribute('aria-current','page'); else link.removeAttribute('aria-current');
    }
    for (const row of listSlot.querySelectorAll('tr[data-store]')) {
      row.classList.toggle('on', row.dataset.store === storeId); row.querySelector('a').href = hash(row.dataset.store,tab);
    }
    form.hidden = footer.hidden = !cur;
  }
  function drawShelf() {
    if (!active || loading) return;
    shelf.replaceChildren(error ? h('div', {role:'alert'}, empty(t('admin.shop.fail_2'), error), btn(t('admin.shop.t1039'), () => reload(true), 'ghost')) : cur ? table() : empty(t('admin.shop.select_2'), storeId ? t('admin.shop.store_not_found', { v0: storeId }) : t('admin.shop.t1042')));
    syncSave();
  }
  function drawAside() {
    aside.replaceChildren(ib(t('admin.shop.edit_2'), cur ? `${storeKind(cur.store_id)} · ${storeLabel(cur)}` : t('admin.shop.select_3'), kv([[t('admin.shop.t1045'), cur?.store_id || '—'], [t('admin.shop.t1046'), cur?.item_count ?? '—'], [t('admin.shop.t1047'), cur?.override_count ?? '—']]),
      hint(t('admin.m3.t035')),
      hint(t('admin.shop.stock_5'))));
  }

  async function reload(refreshStores = false) {
    const id = ++generation;
    loading = true; error = ''; shelf.inert = true; shelf.setAttribute('aria-busy','true');
    progress.textContent = t('admin.shop.t1050'); syncSave();
    try {
      if (refreshStores || !stores.length) {
        const list = await apiList('/api/stores');
        if (!active || id !== generation) return;
        storeId ||= list[0]?.store_id;
        stores = list; cur = stores.find(s => s.store_id === storeId);
        if (water && !stores.some(s => s.map_key === water)) water = '';
        if (cur && location.hash !== hash(storeId, tab)) replaceHash(hash(storeId, tab));
        syncStores(); syncNavigation(); drawAside();
      }
      const result = cur ? await readItems(query, changedOnly) : [];
      if (active && id === generation) items = result;
    } catch (e) { if (active && id === generation) error = errText(e); }
    finally {
      if (active && id === generation) {
        loading = false; progress.textContent = ''; shelf.inert = false; shelf.removeAttribute('aria-busy'); drawShelf();
      }
    }
  }
  syncNavigation(); shelf.append(empty(t('admin.shop.t1051')));
  reload();
  return [pageHead(t('admin.shop.shop_4'), t('admin.shop.shop_5'), { facts: [[t('admin.shop.t1054'), t('admin.shop.shop_6')], [t('admin.shop.t1056'), t('admin.shop.t1057')]] }), h('p', {}, h('a', { href: '#shop/game-currency' }, t('admin.shop.game_currency'))), tabBar, work(body, aside)];
}
