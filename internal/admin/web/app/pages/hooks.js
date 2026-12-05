import { t } from '../i18n.js';
// 鱼钩：按型号微调咬口难易。真实物理数据只读。
import { h, api, post, toast, errText, pageHead, work, ib, h2s, hint, bullets, badge, btn, empty, loading, searchBox, debounce, sidePage, Form, fmt, replaceHash, render } from '../core.js';
import { itemIcon } from '../widgets.js';

const FAMILY = [['', t('admin.hooks.t472')], ['classic', t('admin.hooks.t473')], ['carp', t('admin.hooks.t474')], ['treble', t('admin.hooks.t475')], ['jighead', t('admin.hooks.t476')], ['offset', t('admin.hooks.t477')], ['marine', t('admin.hooks.t478')], ['other', t('admin.hooks.t479')]];
const familyName = (f) => (FAMILY.find(([k]) => k === f) || [f, f])[1];
const isDefault = (p) => Number(p.solid_scale) === 1 && Number(p.hold_scale) === 1 && !Number(p.small_fish_floor) && !Number(p.over_capacity_hold_floor);
let Q = '', FAM = '', SIZE = '';

// 兼容旧的搏鱼书签；等路由替换视图后定位到真实的鱼参数分组。
function openFight() {
  const target = '#tuning/gameplay';
  const observer = new MutationObserver(() => {
    observer.disconnect();
    if (location.hash === target) document.getElementById('pg-fish')?.scrollIntoView({ block: 'start' });
  });
  observer.observe(document.getElementById('view'), { childList: true });
  replaceHash(target);
  render();
}

export default async function hooks(params = []) {
  if (params[0] === 'fight') { openFight(); return []; }
  const tbody = h('tbody');
  const count = h('span', { class: 'muted small' });
  const sizeSel = h('select', { class: 'select', 'aria-label': t('admin.hooks.t480'), style: { width: '130px' }, onchange: (e) => { SIZE = e.target.value; load(); } }, h('option', { value: '', text: t('admin.hooks.t481') }),
    Array.from({ length: 34 }, (_, size) => h('option', { value: size, text: '#' + size, selected: String(size) === SIZE })));
  const famSel = h('select', { class: 'select', style: { width: '140px' }, onchange: (e) => { FAM = e.target.value; load(); } }, FAMILY.map(([k, l]) => h('option', { value: k, text: l, selected: k === FAM })));
  let sequence = 0;
  const statDl = h('dl');
  async function load() {
    const request = ++sequence;
    count.textContent = t('admin.hooks.t482'); statDl.replaceChildren();
    tbody.replaceChildren(h('tr', {}, h('td', { colspan: 7 }, loading(4))));
    try {
      const d = await api(`/api/hooks/profiles?limit=500&q=${encodeURIComponent(Q)}&size=${encodeURIComponent(SIZE)}&family=${encodeURIComponent(FAM)}`);
      if (request !== sequence) return;
      if (!Array.isArray(d.profiles) || !Number.isInteger(d.total)) throw new Error(t('admin.hooks.t483'));
      const list = d.profiles;
      count.textContent = list.length < (d.total || 0) ? t('admin.hooks.visible_models', { v0: fmt(d.total), v1: list.length }) : t('admin.hooks.model_count', { v0: fmt(list.length) });
      statDl.replaceChildren(
        h('div', {}, h('dt', { text: t('admin.hooks.t486') }), h('dd', { text: fmt(d.total || list.length) })),
        h('div', {}, h('dt', { text: t('admin.hooks.t487') }), h('dd', { text: fmt(list.length) })),
        h('div', {}, h('dt', { text: t('admin.hooks.t488') }), h('dd', { text: fmt(list.filter((p) => !isDefault(p)).length) })));
      tbody.replaceChildren(...(list.length ? list.map((p) => h('tr', {},
        h('td', {}, h('div', { class: 'row', style: { flexWrap: 'nowrap' } }, itemIcon(p.item_id, 32), h('div', {}, h('b', { text: p.name || p.brand || p.item_id }), h('span', { class: 'sub mono', text: p.item_id })))),
        h('td', { text: familyName(p.family) }),
        h('td', { class: 'num', text: '#' + p.size }),
        h('td', { class: 'num', text: Number(p.strength_kg).toFixed(1) + ' kg' }),
        h('td', { class: 'num', text: fmt(Math.round(p.entry_capacity_g)) + ' g' }),
        h('td', {}, isDefault(p) ? badge(t('admin.hooks.t489')) : null, h('span', { class: 'sub', text: t('admin.hooks.model_factors', { v0: p.solid_scale, v1: p.hold_scale, v2: p.small_fish_floor, v3: p.over_capacity_hold_floor }) })),
        h('td', { class: 'num' }, btn(t('admin.hooks.t491'), () => edit(p, load), 'sm')))) : [h('tr', {}, h('td', { colspan: 7 }, empty(t('admin.hooks.none'))))]));
    } catch (e) {
      if (request !== sequence) return;
      count.textContent = t('admin.hooks.t493');
      tbody.replaceChildren(h('tr', {}, h('td', { colspan: 7 }, empty(t('admin.hooks.fail'), errText(e)), btn(t('admin.hooks.t495'), load))));
    }
  }
  const scheduleLoad = debounce(() => { if (tbody.isConnected) load(); }, 300);
  load();
  const aside = [
    ib(t('admin.hooks.t496'), t('admin.hooks.t497'), bullets([
      t('admin.hooks.t498'),
      t('admin.hooks.t499'),
      t('admin.hooks.t500'),
      t('admin.hooks.t501'),
    ])),
    ib(t('admin.hooks.tuning'), null, h('a', { class: 'pill', href: '#hooks/fight', text: t('admin.hooks.tuning_2') })),
    ib(t('admin.hooks.t504'), null, statDl, hint(t('admin.hooks.loading'))),
  ];
  return [
    pageHead(t('admin.hooks.hook'), t('admin.hooks.t507')),
    work([
      h2s(t('admin.hooks.t508')),
      hint(t('admin.hooks.filter')),
      h('div', { class: 'hooks-toolbar', style: { display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap', margin: '0 0 12px' } },
        h('div', { style: { flex: '1 1 200px', minWidth: '160px', maxWidth: '320px' } }, searchBox(t('admin.hooks.search'), v => { Q = v; scheduleLoad(); }, Q)),
        famSel, sizeSel, h('span', { style: { flex: '1 1 auto' } }), count),
      h('div', { class: 'tbl', style: { maxHeight: 'calc(100vh - 330px)', overflow: 'auto' } }, h('table', {},
        h('thead', {}, h('tr', {}, h('th', { text: t('admin.hooks.t511') }), h('th', { text: t('admin.hooks.t512') }), h('th', { class: 'num', text: t('admin.hooks.t513') }), h('th', { class: 'num', text: t('admin.hooks.t514') }),
          h('th', { class: 'num', title: t('admin.hooks.hook_2'), text: t('admin.hooks.t516') }), h('th', {}), h('th', { class: 'num', text: t('admin.hooks.t491') }))), tbody)),
    ], aside),
  ];

}

function edit(p, reload) {
  const form = new Form();
  const body = h('div', { class: 'stack' },
    h('dl', { class: 'kv small' },
      h('dt', { text: t('admin.hooks.t518') }), h('dd', { text: `${familyName(p.family)} · #${p.size}` }),
      h('dt', { text: t('admin.hooks.t519') }), h('dd', { text: Number(p.length_mm).toFixed(2) + ' mm' }),
      h('dt', { text: t('admin.hooks.t514') }), h('dd', { text: Number(p.strength_kg).toFixed(2) + ' kg' }),
      h('dt', { text: t('admin.hooks.t516') }), h('dd', { text: t('admin.hooks.t522') + fmt(Math.round(p.entry_capacity_g)) + t('admin.hooks.t523') })),
    h('div', {},
      form.row({ key: 'solid_scale', label: t('admin.hooks.t524'), help: t('admin.hooks.t525'), kind: 'float', min: 0, max: 3, def: '1', unit: t('admin.hooks.t526') }, p.solid_scale),
      form.row({ key: 'hold_scale', label: t('admin.hooks.t527'), help: t('admin.hooks.t528'), kind: 'float', min: 0, max: 3, def: '1', unit: t('admin.hooks.t526') }, p.hold_scale),
      h('details', { class: 'advanced' }, h('summary', {}, t('admin.hooks.advanced')), h('div', {},
        form.row({ key: 'small_fish_floor', label: t('admin.hooks.t531'), help: t('admin.hooks.hook_3'), kind: 'float', min: 0, max: 1, def: '0' }, p.small_fish_floor),
        form.row({ key: 'over_capacity_hold_floor', label: t('admin.hooks.t533'), help: t('admin.hooks.hook_4'), kind: 'float', min: 0, max: 1, def: '0' }, p.over_capacity_hold_floor)))));
  const advanced = body.querySelector('details');
  const error = h('p', { role: 'alert', hidden: true });
  body.append(error);
  sidePage({
    effect:t('admin.hooks.save'),
    title: p.name || p.item_id, beforeClose: () => !form.isDirty() || confirm(t('admin.hooks.discard')), isDirty: () => form.isDirty(), desc: p.item_id, body,
    actions: [
      { label: t('admin.hooks.t537'), kind: 'ghost', onClick: () => {
        for (const f of form.fields.values()) f.input.value = f.spec.def;
        advanced.open = true; error.hidden = true; form.validate([...form.fields.keys()]); form.refresh(); return true;
      } },
      { label: t('admin.hooks.cancel'), kind: 'ghost' },
      { label: t('admin.hooks.save_2'), kind: 'primary', onClick: async () => {
        const keys = ['solid_scale', 'hold_scale', 'small_fish_floor', 'over_capacity_hold_floor'];
        error.hidden = true;
        if (!form.validate(keys)) { advanced.open = true; body.querySelector('[aria-invalid="true"]')?.focus(); return true; }
        const v = form.values(keys);
        try {
          await post('/api/hooks/profiles', { item_id: p.item_id, solid_scale: +v.solid_scale, hold_scale: +v.hold_scale, small_fish_floor: +v.small_fish_floor, over_capacity_hold_floor: +v.over_capacity_hold_floor });
        } catch (e) { error.textContent = errText(e); error.hidden = false; return true; }
        toast(t('admin.hooks.save_3')); reload();
      } },
    ],
  });
}
