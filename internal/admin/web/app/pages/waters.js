import { t, sourceText, tr } from '../i18n.js';
// 水域与鱼种：每个水域出哪些鱼、各占多少、咬钩快慢。
// 鱼群区域（格子版）已屏蔽；活动区/热点区/水域统一在「生态编辑器」里编辑。
let paintEditorModule;
const loadPaintEditor = async () => {
  if (!paintEditorModule) paintEditorModule = await import('./paint.js');
  return paintEditorModule.paintEditor;
};
import {
  h, api, apiList, post, toast, errText, pageHead, pageTabs, work, ib, h2s, h3s, hint, note, kv, bullets, pill, badge, btn, empty, loading,
  searchBox, debounce, sidePage, confirmDialog, navigate, Form, savebar, render, webURL, fmt, setCrumbTail, svg,
} from '../core.js';

const ORDER = [sourceText('admin.waters.t1312'), sourceText('admin.waters.t1313'), sourceText('admin.waters.t1314'), sourceText('admin.waters.t1315'), sourceText('admin.waters.t1316'), sourceText('admin.waters.t1317'), sourceText('admin.waters.t1318'), sourceText('admin.waters.t1319'), sourceText('admin.waters.t1320'), sourceText('admin.waters.t1321'), sourceText('admin.waters.t1322'), sourceText('admin.waters.t1323'), sourceText('admin.waters.t1324'), sourceText('admin.waters.t1325'), sourceText('admin.waters.t1326'), sourceText('admin.waters.t1327'), sourceText('admin.waters.t1328'), sourceText('admin.waters.t1329')];

export function fishIcon(key, w = 64) {
  const img = h('img', { src: webURL('/icons/fish/' + encodeURIComponent(String(key || '').toLowerCase().replace(/\./g, '_')) + '.png'), alt: '', loading: 'lazy', style: { width: w + 'px', height: (w / 2) + 'px', objectFit: 'contain', flex: 'none' } });
  img.onerror = () => { img.style.display = 'none'; };
  return img;
}

export default async function waters(params, scope) {
  const routeHash = location.hash;
  const head = pageHead(t('admin.waters.waters'), t('admin.waters.waters_2'));
  let areas;
  try {
    areas = await api('/api/fish/areas');
    if (!Array.isArray(areas)) throw new Error(t('admin.waters.waters_3'));
  } catch (e) { return [head, work([empty(t('admin.waters.waters_4'), errText(e)), btn(t('admin.waters.t1334'), render)])]; }
  if (!scope.isCurrent()) return [];
  const list = areas.slice().sort((a, b) => {
    const ia = ORDER.indexOf(a.loc), ib = ORDER.indexOf(b.loc);
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib);
  });
  const loc = params[0] || list[0]?.loc;
  // 旧链接 /paint、/water 仍可用，当作生态编辑器的初始视图。
  const tab = params[1] === 'paint' || params[1] === 'water' || params[1] === 'eco' ? 'eco' : 'fish';
  const initView = params[1] === 'water' ? 'water' : (params[2] === 'water' || params[2] === 'hotspot' ? params[2] : 'activity');
  const TABS = [['fish', t('admin.waters.fish')], ['eco', t('admin.ecology.title')]];
  setCrumbTail((TABS.find(([k]) => k === tab) || [])[1]);
  const tabsEl = pageTabs(TABS, tab, k => { if (k !== tab) navigate('waters', loc, k); });
  const area = list.find(a => a.loc === loc);
  const seg = h('div', { class: 'seg areas' }, list.map(a => h('button', {
    type: 'button', class: a.loc === loc ? 'on' : '', onclick: () => { if (a.loc !== loc) navigate('waters', a.loc, tab); },
  }, tr(a.loc))));
  if (!area) return [head, work([empty(params[0] ? t('admin.waters.invalid_area', { v0: tr(loc) }) : t('admin.waters.waters_6')), seg, btn(t('admin.waters.t1339'), render)])];
  const query = encodeURIComponent(loc);
  const [cfg, prefs] = await Promise.all([
    api('/api/fish/config?loc=' + query).catch(() => null),
    tab === 'fish' ? api('/api/bait/prefs?limit=2000&loc=' + query).catch(() => null) : null,
  ]);
  if (!scope.isCurrent() || location.hash !== routeHash) return [];
  const settingKeys = ['bite_probability', 'bite_delay_fixed', 'bite_delay_scale', 'bite_delay_max', 'bite_delay_lure_max'];
  const validRoster = Array.isArray(cfg?.fish) && cfg.fish.every(f => typeof f?.fish_key === 'string' && f.fish_key.trim() && Number.isFinite(f.weight) && typeof f.enabled === 'boolean');
  if (cfg?.area !== loc || !validRoster || (tab === 'fish' && !settingKeys.every(k => Number.isFinite(cfg.setting?.[k])))) {
    return [head, tabsEl, work([h2s(tr(loc)), seg, empty(t('admin.waters.waters_7'), t('admin.waters.waters_8')), btn(t('admin.waters.t1334'), render)])];
  }
  if (tab === 'eco') {
    const paintEditor = await loadPaintEditor();
    const picker = waterPicker({ list, loc, onPick: next => navigate('waters', next, tab) });
    return [
      pageHead(t('admin.ecology.title'), t('admin.ecology.description')),
      tabsEl,
      work([picker, await paintEditor({ area, roster: cfg.fish || [], mode: 'eco', view: initView, scope })]),
    ];
  }
  const baitByKey = Object.fromEntries((prefs?.rows || []).map(r => [r.fish_key, r]));
  const saved = cfg.fish.filter(f => f.enabled && Number(f.weight) > 0);
  const sum = saved.reduce((n, f) => n + Number(f.weight), 0);

  const aside = [
    ib(t('admin.waters.save'), saved.length ? null : cfg.fish.length ? t('admin.waters.none') : t('admin.waters.fish_2'), saved.length ? h('dl', {},
      ...saved.slice(0, 10).map((f) => h('div', {}, h('dt', { text: f.name_zh || f.fish_key }), h('dd', { text: `${fmt(f.weight)} · ${(Number(f.weight) / sum * 100).toFixed(1)}%` })))) : null,
      h3s(t('admin.waters.waters_9')), h('div', { class: 'pills' }, ...list.slice(0, 8).map((a) => h('span', { class: 'pill', text: tr(a.loc) + (Number.isInteger(a.fish_count) ? t('admin.waters.species_suffix', { v0: a.fish_count }) : '') })))),
    ib(t('admin.waters.t1350'), t('admin.waters.waters_10'), bullets([
      t('admin.waters.cancel'),
      t('admin.waters.weight'),
      t('admin.waters.bait'),
    ]), hint(t('admin.ecology.managed_here'))),
  ];

  return [
    pageHead(t('admin.waters.waters'), t('admin.ecology.waters_description')),
    tabsEl,
    work([h2s(tr(loc)), hint(t('admin.waters.species_count', { v0: cfg.fish.length })), seg, !prefs ? hint(t('admin.waters.bait_2')) : null, fishView(cfg, baitByKey, scope)], aside),
  ];
}

// ---------- 鱼种名册 ----------
// 爱吃的饵：静态规则来自鱼饵偏好；轮换只认名册行里后端给的 bait_groups / bait_rotate_sec
function baitLine(row, pref) {
  const allow = (pref && pref.allow) || [];
  const groups = (row.bait_groups || []).filter((g) => g && g.length);
  const state = pref?.rotation;
  const txt = allow.length
    ? t('admin.waters.t1361') + allow.slice(0, 3).map(tr).join(t('admin.common.list_separator')) + (allow.length > 3 ? t('admin.bait.other_types', { v0: allow.length }) : '')
    : '';
  if (!groups.length) return txt ? hint(txt) : null;
  const mode = { strict: t('admin.waters.t1363'), soft: t('admin.waters.t1364') }[row.bait_rotate_mode] || t('admin.waters.t1365');
  const stateText = !row.bait_enabled ? t('admin.waters.rule') : state?.enabled ? t('admin.waters.rotation_snapshot', { v0: state.active + 1, v1: new Date(state.next_switch * 1000).toLocaleString() }) : state ? t('admin.waters.t1368') : t('admin.waters.switch_2');
  return h('details', {}, h('summary', {}, t('admin.waters.rotation_summary', { v0: groups.length, v1: mode, v2: stateText })), hint(txt),
    hint(t('admin.waters.rotation_interval', { v0: row.bait_rotate_sec })), ...groups.map((g, i) => hint(t('admin.waters.group_baits', { v0: i + 1, v1: g.map(tr).join(t('admin.common.list_separator')) }))));
}

function fishView(cfg, baitByKey, scope) {
  const fish = cfg.fish.map((f) => ({ ...f }));
  const s = cfg.setting || {};
  const form = new Form();
  const original = new Map(cfg.fish.map(f => [f.fish_key, f]));
  const changed = f => { const old = original.get(f.fish_key); return !old || old.enabled !== f.enabled || old.weight !== f.weight; };
  const isDirty = () => form.isDirty();
  const bar = h('div', { class: 'savebar', role: 'status' });
  savebar(form, { inline: bar, effect:t('admin.waters.waters_14'),
    onSave: async () => {
      if (!form.validate([...form.fields.keys()])) throw new Error(t('admin.waters.tuning'));
      const setting = { ...s,
        bite_probability: +form.value('bite_probability'), bite_delay_fixed: +form.value('bite_delay_fixed'), bite_delay_scale: +form.value('bite_delay_scale'),
        bite_delay_max: +form.value('bite_delay_max'), bite_delay_lure_max: +form.value('bite_delay_lure_max') };
      editor.inert = true;
      try {
        await post('/api/fish/config', { area: cfg.area, setting, fish: fish.filter(changed).map(({ fish_key, weight, enabled }) => ({ fish_key, weight, enabled })) });
        if (editor.isConnected) render();
      } finally { editor.inert = false; }
    },
  });
  // 鱼种表的改动不经过 Form 字段，手动把它算进「未保存」
  const origDirty = form.dirtyKeys.bind(form);
  form.dirtyKeys = () => [...origDirty(), ...(fish.some(changed) ? ['_fish'] : [])];
  const origValues = form.values.bind(form);
  form.values = (keys) => origValues((keys || form.dirtyKeys()).filter((k) => k !== '_fish'));
  const origReset = form.reset.bind(form);
  form.reset = () => { fish.splice(0, fish.length, ...cfg.fish.map(f => ({ ...f }))); origReset(); draw(); };
  scope.setLeaveGuard(isDirty);
  const touch = () => form.refresh();

  let q = '';
  const tbody = h('tbody');
  const total = () => fish.filter((f) => f.enabled && Number(f.weight) > 0).reduce((n, f) => n + Number(f.weight), 0) || 1;
  const matching = () => fish.filter(f => !q || `${f.fish_key} ${f.name_zh}`.toLowerCase().includes(q));
  const bulk = [true, false].map(enabled => btn('', () => { matching().forEach(f => { f.enabled = enabled; }); touch(); draw(); }, 'ghost sm'));
  const draw = () => {
    const sum = total();
    const rows = matching();
    bulk.forEach((b, i) => { b.textContent = t('admin.waters.roster_count', { v0: i ? t('admin.zones.off_2') : t('admin.zones.t1507'), v1: q ? t('admin.waters.matching') : t('admin.audit.all'), v2: rows.length }); b.disabled = !rows.length; });
    tbody.replaceChildren(...(rows.length ? rows.map((f) => {
      const on = h('input', { type: 'checkbox', 'aria-label': t('admin.waters.t1376') + f.name_zh, onchange: (e) => { f.enabled = e.target.checked; touch(); draw(); } });
      on.checked = !!f.enabled;
      const w = h('input', { class: 'input num', 'aria-label': f.name_zh + t('admin.waters.weight_2'), style: { width: '90px', height: '30px' }, value: f.weight, onchange: (e) => {
        const raw = e.target.value.trim(), n = Number(raw);
        if (!raw || !Number.isFinite(n) || n < 0) { e.target.value = f.weight; toast(t('admin.waters.weight_3'), 'bad'); return; }
        f.weight = n; touch(); draw();
      } });
      const pct = f.enabled && Number(f.weight) > 0 ? (Number(f.weight) / sum * 100) : 0;
      return h('tr', { style: { opacity: f.enabled ? 1 : 0.5 } },
        h('td', {}, on),
        h('td', {}, h('div', { style: { display: 'flex', alignItems: 'center', gap: '10px' } }, fishIcon(f.fish_key, 42),
          h('div', { style: { minWidth: 0 } }, h('b', { text: f.name_zh }), h('div', { class: 'mono', style: { fontSize: '11.6px', color: 'var(--muted)' }, text: f.fish_key }),
            baitLine(f, baitByKey[f.fish_key])))),
        h('td', {}, w, h('span', { class: 'sub', text: t('admin.waters.t1379') + f.base_weight })),
        h('td', { style: { width: '148px' } }, h('div', { style: { display: 'flex', alignItems: 'center', gap: '10px', flexWrap: 'nowrap' } },
          h('div', { style: { flex: '0 0 84px', height: '6px', borderRadius: '3px', background: 'var(--line-soft)', overflow: 'hidden' } }, h('div', { style: { width: Math.min(100, pct) + '%', height: '100%', background: 'var(--accent)' } })),
          h('span', { class: 'hint', style: { width: '46px', textAlign: 'right', fontVariantNumeric: 'tabular-nums' }, text: pct ? pct.toFixed(1) + '%' : '—' }))),
        h('td', {}, badge(({ official: t('admin.waters.t1380'), manual: t('admin.waters.t1381'), static: t('admin.waters.t1382') })[f.weight_source] || (original.has(f.fish_key) ? t('admin.waters.t1383') : t('admin.waters.add'))), changed(f) ? badge(t('admin.waters.save_2'), 'warn') : null));
    }) : [h('tr', {}, h('td', { colspan: 5 }, empty(fish.length ? t('admin.waters.none_2') : t('admin.waters.fish_2'))))]));
  };
  draw();

  const params = h('div', {},
    form.row({ key: 'bite_probability', label: t('admin.waters.times'), help: t('admin.waters.t1389'), kind: 'float', min: 0, max: 1, def: '1' }, s.bite_probability),
    form.row({ key: 'bite_delay_scale', label: t('admin.waters.t1390'), help: t('admin.waters.t1391'), kind: 'float', min: 0, unit: t('admin.waters.t1392'), def: '1' }, s.bite_delay_scale),
    form.row({ key: 'bite_delay_max', label: t('admin.waters.t1393'), help: t('admin.waters.t1394'), kind: 'float', min: 1, unit: t('admin.waters.sec_2'), def: '20' }, s.bite_delay_max),
    form.row({ key: 'bite_delay_lure_max', label: t('admin.waters.t1396'), kind: 'float', min: 0.5, unit: t('admin.waters.sec_2'), def: '6' }, s.bite_delay_lure_max),
    form.row({ key: 'bite_delay_fixed', label: t('admin.waters.time'), help: t('admin.waters.time_2'), kind: 'float', min: 0, unit: t('admin.waters.sec_2'), def: '0' }, s.bite_delay_fixed));

  const editor = h('div', { class: 'stack' }, bar,
    h('details', { class: 'advanced', style: { borderTop: 0, marginTop: '-6px' } }, h('summary', {}, t('admin.waters.waters_15'), h('small', { text: t('admin.waters.current_value', { v0: Number(s.bite_delay_fixed) > 0 ? t('admin.waters.fixed_prefix') + s.bite_delay_fixed + t('admin.waters.seconds_suffix') : t('admin.waters.maximum_prefix') + s.bite_delay_max + t('admin.waters.seconds_suffix') }) })), params),
    h('div', { style: { display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap', margin: '0 0 10px' } },
      h('div', { style: { flex: '1 1 200px', minWidth: '150px', maxWidth: '320px' } }, searchBox(t('admin.waters.filter'), (v) => { q = v.toLowerCase(); draw(); })),
      ...bulk,
      btn(t('admin.waters.t1404'), async () => {
        if (!(await confirmDialog({ title: t('admin.common.restore_named', { v0: tr(cfg.area) }), desc: t('admin.m3.t046'), confirm: t('admin.waters.t1404'), danger: true }))) return;
        try { await post('/api/fish/config/reset', { area: cfg.area }); toast(t('admin.waters.t1408')); if (tbody.isConnected) render(); } catch (e) { toast(errText(e), 'bad'); }
      }, 'ghost sm'),
      btn(t('admin.waters.fish_4'), () => addFish(fish, () => { touch(); draw(); }), 'sm', { icon: 'plus' })),
    h('p', { class: 'muted small', text: t('admin.m3.t006') }),
    h('div', { class: 'tbl', style: { maxHeight: 'calc(100vh - 360px)', overflow: 'auto' } }, h('table', {},
      h('thead', {}, h('tr', {}, h('th', { text: t('admin.waters.t1411') }), h('th', { text: t('admin.waters.t1412') }), h('th', { class: 'num', text: t('admin.waters.weight_2') }), h('th', { class: 'num', text: t('admin.waters.t1414') }), h('th', { text: t('admin.waters.save_3') }))), tbody)));
  return editor;
}

function addFish(fish, done) {
  const results = h('div', { class: 'card', style: { maxHeight: '400px', overflow: 'auto' } }, empty(t('admin.waters.start')));
  const search = debounce(async (q) => {
    const list = await apiList('/api/fish/pool?limit=80&q=' + encodeURIComponent(q)).catch(() => []);
    results.replaceChildren(list.length ? h('div', { class: 'list' }, list.map((x) => {
      const has = fish.some((f) => f.fish_key === x.fish_key);
      return h('div', { class: 'list-item' + (has ? '' : ' clickable'), style: { opacity: has ? 0.5 : 1 }, onclick: has ? null : () => {
        fish.push({ fish_key: x.fish_key, name_zh: x.name_zh, base_weight: 0, weight: 1, enabled: true, has_override: true });
        close(); done(); toast(t('admin.waters.added_fish', { v0: x.name_zh }));
      } }, fishIcon(x.fish_key), h('div', { class: 'grow' }, h('div', { class: 'title', text: x.name_zh }), h('div', { class: 'sub mono', text: x.fish_key })),
      has ? badge(t('admin.waters.t1418')) : h('span', { class: 'muted small', text: `${fmt(x.min_g)}–${fmt(x.max_g)} g` }));
    })) : empty(t('admin.waters.none_3')));
  }, 250);
  const { close } = sidePage({ title: t('admin.waters.fish_4'), body: h('div', { class: 'stack' }, searchBox(t('admin.waters.t1421'), search), results) });
}

// ---------- 水域地图选择器 ----------
// 原生 <select> 的下拉由系统绘制，层级、尺寸、定位都不可控：一展开就把地图和
// 右侧面板整块盖住，也没法加遮罩和筛选。这里换成受控弹层。
const SHEET_MAX = 640;

export function waterPicker({ list, loc, onPick }) {
  const cur = list.find((a) => a.loc === loc) || list[0];
  const trigger = h('button', {
    type: 'button', class: 'btn map-pick', 'aria-haspopup': 'dialog', 'aria-expanded': 'false',
    'aria-label': t('admin.waters.select'), title: t('admin.waters.select'), onclick: () => open(),
  },
    h('span', { class: 'map-pick-cap', text: t('admin.shop.t974') }),
    h('b', { class: 'map-pick-name', text: cur ? tr(cur.loc) : '' }),
    cur && cur.map_kind === 'sea' ? h('span', { class: 'map-pick-tag', text: t('admin.waters.t1344') }) : null,
    svg('<path d="m6 9 6 6 6-6"/>', 16));
  let layer = null;
  let detach = null;

  function open() {
    if (layer && !layer.isConnected) { detach?.(); detach = null; layer = null; }
    if (layer) return;
    const search = h('input', {
      class: 'input map-pick-search', placeholder: t('admin.waters.pick_search'), 'aria-label': t('admin.waters.pick_search'),
      autocomplete: 'off', spellcheck: 'false',
    });
    const emptyBox = h('div', { class: 'map-pick-empty', text: t('admin.waters.pick_empty'), hidden: true });
    const rows = list.map((a) => {
      const on = a.loc === loc;
      return {
        a,
        el: h('div', {
          class: 'map-pick-opt' + (on ? ' on' : ''), role: 'option', tabindex: '-1',
          'aria-selected': String(on), dataset: { loc: a.loc }, onclick: () => pick(a),
        },
          h('span', { class: 'grow', text: tr(a.loc) }),
          a.map_kind === 'sea' ? h('span', { class: 'map-pick-tag', text: t('admin.waters.t1344') }) : null,
          on ? svg('<path d="m5 13 4 4L19 7"/>', 16) : null),
      };
    });
    const byLoc = new Map(rows.map((r) => [r.a.loc, r]));
    const box = h('div', { class: 'map-pick-list', role: 'listbox', 'aria-label': t('admin.waters.select') }, ...rows.map((r) => r.el));
    const panel = h('div', { class: 'map-pick-panel', role: 'dialog', 'aria-modal': 'true', 'aria-label': t('admin.waters.select') },
      h('div', { class: 'map-pick-head' },
        h('b', { class: 'grow', text: t('admin.waters.select') }),
        h('button', { type: 'button', class: 'btn ghost icon sm', 'aria-label': t('admin.shell.close'), title: t('admin.shell.close'), onclick: () => close() },
          svg('<path d="M18 6 6 18M6 6l12 12"/>', 14))),
      h('div', { class: 'map-pick-search-row' }, search),
      box, emptyBox);
    layer = h('div', { class: 'map-pick-layer', dataset: { mode: 'popover', side: 'down' } },
      h('div', { class: 'map-pick-scrim', onclick: () => close() }), panel);
    document.body.append(layer);

    function place() {
      const ev = panel;
      if (window.matchMedia('(max-width:' + SHEET_MAX + 'px)').matches) {
        layer.dataset.mode = 'sheet';
        ev.style.cssText = '';
        return;
      }
      const r = trigger.getBoundingClientRect();
      const gap = 8, pad = 12, cap = 440;
      const w = Math.min(380, Math.max(280, Math.round(r.width)));
      const below = innerHeight - r.bottom - gap - pad;
      const above = r.top - gap - pad;
      const side = below >= 240 || above <= below ? 'down' : 'up';
      const avail = side === 'up' ? above : below;
      if (avail < 200) { layer.dataset.mode = 'sheet'; ev.style.cssText = ''; return; }
      layer.dataset.mode = 'popover';
      layer.dataset.side = side;
      ev.style.cssText = 'width:' + w + 'px;left:' + Math.max(pad, Math.min(Math.round(r.left), innerWidth - w - pad)) +
        'px;max-height:' + Math.min(cap, avail) + 'px;';
      if (side === 'up') ev.style.cssText += 'top:auto;bottom:' + Math.round(innerHeight - r.top + gap) + 'px;';
      else ev.style.cssText += 'bottom:auto;top:' + Math.round(r.bottom + gap) + 'px;';
    }

    const visible = () => rows.filter((r) => !r.el.hidden);
    search.addEventListener('input', () => {
      const q = search.value.trim().toLowerCase();
      for (const r of rows) r.el.hidden = !!q && ![r.a.loc, tr(r.a.loc)].some(value => value.toLowerCase().includes(q));
      const n = visible().length;
      box.hidden = n === 0;
      emptyBox.hidden = n > 0;
    });
    search.addEventListener('keydown', (e) => {
      if (e.isComposing) return;
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        visible()[0]?.el.focus({ preventScroll: true });
        return;
      }
      if (e.key !== 'Enter') return;
      e.preventDefault();
      const first = visible()[0];
      if (first) pick(first.a);
    });
    panel.addEventListener('keydown', (e) => {
      const items = visible().map((r) => r.el);
      if (!items.length) return;
      const at = items.indexOf(document.activeElement);
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault();
        const step = e.key === 'ArrowDown' ? 1 : -1;
        const next = at < 0 ? items[0] : items[(at + step + items.length) % items.length];
        next.focus({ preventScroll: true });
        next.scrollIntoView({ block: 'nearest' });
        return;
      }
      if (e.key === 'Home' || e.key === 'End') {
        e.preventDefault();
        const next = e.key === 'Home' ? items[0] : items[items.length - 1];
        next.focus({ preventScroll: true });
        next.scrollIntoView({ block: 'nearest' });
        return;
      }
      if (at >= 0 && (e.key === 'Enter' || e.key === ' ')) {
        e.preventDefault();
        const hit = byLoc.get(items[at].dataset.loc);
        if (hit) pick(hit.a);
      }
    });

    const onKey = (e) => {
      if (!layer) return;
      if (e.key === 'Escape') { e.preventDefault(); close(); return; }
      if (e.key !== 'Tab') return;
      const focusable = [...panel.querySelectorAll('button:not(:disabled), input:not(:disabled)')]
        .filter((el) => el.getClientRects().length);
      if (!focusable.length) return;
      const first = focusable[0], last = focusable[focusable.length - 1];
      if (e.shiftKey && (document.activeElement === first || !panel.contains(document.activeElement))) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && (document.activeElement === last || !panel.contains(document.activeElement))) {
        e.preventDefault();
        first.focus();
      }
    };
    const onViewport = () => place();
    document.addEventListener('keydown', onKey);
    window.addEventListener('scroll', onViewport, true);
    window.addEventListener('resize', onViewport);
    detach = () => {
      document.removeEventListener('keydown', onKey);
      window.removeEventListener('scroll', onViewport, true);
      window.removeEventListener('resize', onViewport);
    };

    place();
    if (layer.dataset.mode === 'sheet') {
      const sel = rows.find((r) => r.a.loc === loc) || rows[0];
      if (sel) { sel.el.focus({ preventScroll: true }); sel.el.scrollIntoView({ block: 'center' }); }
    } else {
      search.focus({ preventScroll: true });
    }
    getComputedStyle(panel).transform;
    layer.classList.add('is-open');
    trigger.setAttribute('aria-expanded', 'true');
  }

  function close() {
    const el = layer;
    if (!el) return;
    layer = null;
    detach?.();
    detach = null;
    el.classList.remove('is-open');
    el.classList.add('is-closing');
    trigger.setAttribute('aria-expanded', 'false');
    Promise.allSettled(el.getAnimations({ subtree: true }).map((a) => a.finished)).then(() => {
      el.remove();
      if (trigger.isConnected) trigger.focus({ preventScroll: true });
    });
  }

  function pick(a) {
    if (!a) return;
    close();
    if (a.loc !== loc) onPick(a.loc);
  }

  return trigger;
}
