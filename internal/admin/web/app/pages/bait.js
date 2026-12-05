import { t, sourceText, tr } from '../i18n.js';
// 鱼饵偏好：每种鱼吃什么、不吃什么，可以按时间轮换。
import { h, api, toast, errText, pageHead, work, ib, h2s, h3s, hint, note, kv, bullets, brief, pill, callout, btn, empty, loading, searchBox, debounce, sidePage, confirmDialog, segmented, toggleEl, icon } from '../core.js';

const DIET = [['lure', t('admin.bait.t170')], ['worm', t('admin.bait.t171')], ['fish', t('admin.bait.t172')], ['boilie', t('admin.bait.t173')], ['plant', t('admin.bait.t174')], ['crustacean', t('admin.bait.t175')]];
const WILDCARD = [[sourceText('admin.bait.t176'), t('admin.bait.t177')], [sourceText('admin.bait.t170'), t('admin.bait.t179')], [sourceText('admin.bait.t180'), t('admin.bait.t181')], [sourceText('admin.bait.t182'), t('admin.bait.t183')]];
let Q = '', LOC = '', FILTER = 'all';
const PAGE = 30;
let SHOWN = PAGE;

const put = (path, body) => api(path, { method: 'PUT', body: JSON.stringify(body) });

// 一句话概括这条鱼现在的规则（演示页的「现在 吃 …」那一行）
function nowLine(r) {
  if (!r.has_rule) return t('admin.bait.none');
  const bits = [];
  if ((r.allow || []).length) bits.push(t('admin.bait.t185') + r.allow.slice(0, 2).map(tr).join(t('admin.common.list_separator')) + (r.allow.length > 2 ? t('admin.bait.other_types', { v0: r.allow.length }) : ''));
  if ((r.bottom_only || []).length) bits.push(t('admin.bait.t187') + r.bottom_only.slice(0, 2).map(tr).join(t('admin.common.list_separator')));
  if ((r.deny || []).length) bits.push(t('admin.bait.t188') + r.deny.slice(0, 2).map(tr).join(t('admin.common.list_separator')));
  if (r.rotation && r.rotation.enabled) bits.push(t('admin.bait.t189') + r.rotation.total + t('admin.bait.t190'));
  if (r.condition && r.condition !== sourceText('admin.bait.t191')) bits.push(r.condition);
  if (r.source === 'override' && r.enabled === false) bits.push(t('admin.bait.off'));
  const line = bits.slice(0, 3).join(t('admin.common.semicolon'));
  return line ? (line.length > 64 ? line.slice(0, 62) + '…' : line) : t('admin.bait.none_2');
}

export default async function bait() {
  const areas = await api('/api/fish/areas').catch(() => []);
  const listWrap = h('div', { class: 'fishlist' });
  const count = h('span', { class: 'hint', style: { margin: '0 0 0 6px' } });
  const banner = h('div');
  let rows = [];
  async function load() {
    listWrap.replaceChildren(h('div', { style: { padding: '18px' } }, loading(4)));
    try {
      const d = await api('/api/bait/prefs?limit=2000&q=' + encodeURIComponent(Q) + '&loc=' + encodeURIComponent(LOC));
      rows = d.rows || [];
      banner.replaceChildren(d.rules_enabled === false ? h('div', { class: 'note' }, t('admin.bait.close'), h('a', { href: '#rules/switches', text: t('admin.bait.t195') })) : '');
      draw();
    } catch (e) { listWrap.replaceChildren(empty(t('admin.bait.fail'), errText(e))); }
  }
  function draw() {
    const list = rows.filter((r) => FILTER === 'all' || (FILTER === 'tier3' && r.tier3 > 0) || (FILTER === 'rule' && r.has_rule) || (FILTER === 'none' && !r.has_rule) || (FILTER === 'edited' && r.source === 'override'));
    const page = list.slice(0, SHOWN);
    count.textContent = list.length > page.length ? t('admin.bait.visible_species', { v0: list.length, v1: page.length }) : t('admin.bait.species_count', { v0: list.length });
    const more = list.length > page.length
      ? h('div', { style: { display: 'flex', justifyContent: 'center', padding: '14px 0 4px' } },
        btn(t('admin.bait.show_more_count', { v0: Math.min(PAGE, list.length - page.length), v1: list.length - page.length }), () => { SHOWN += PAGE; draw(); }, 'ghost'))
      : null;
    listWrap.replaceChildren(...(page.length ? page.map((r) => {
      const locs = (r.locs || []).slice(0, 2).map(tr).join(' · ');
      return h('section', { class: 'fishcard' },
        h('div', { class: 'fishcard-head' },
          h('span', { class: 'fi' }, h('b', { class: 'fname', text: r.name_zh }), locs ? h('span', { class: 'fkey', text: locs }) : null),
          h('span', { class: 'now' }, h('em', { text: t('admin.bait.t200') }), h('span', { text: nowLine(r) })),
          h('button', { type: 'button', class: 'edit', text: t('admin.bait.update'), onclick: () => editFish(r, load) })));
    }) : [empty(t('admin.bait.none_3'), t('admin.bait.filter'))]), more);
  }
  load();
  const locSel = h('select', { class: 'select', style: { width: '112px', flex: '0 0 auto' }, onchange: (e) => { LOC = e.target.value; SHOWN = PAGE; load(); } },
    h('option', { value: '', text: t('admin.bait.waters') }), (Array.isArray(areas) ? areas : []).map((a) => h('option', { value: a.loc, text: tr(a.loc), selected: a.loc === LOC })));
  const aside = [
    ib(t('admin.bait.t205'), t('admin.bait.t206'), bullets([
      t('admin.bait.t207'),
      t('admin.bait.t208'),
      t('admin.bait.t209'),
      t('admin.bait.t210'),
      t('admin.bait.temperature'),
      t('admin.bait.rule'),
    ])),
    ib(t('admin.bait.t213'), t('admin.bait.rule_2'), bullets([
      t('admin.bait.fish'),
      t('admin.bait.save'),
      t('admin.bait.rule_3'),
    ])),
    ib(t('admin.bait.t218'), null, hint(t('admin.bait.save_2'))),
  ];
  const filterSel = h('select', { class: 'select', style: { width: '104px', flex: '0 0 auto' }, onchange: (e) => { FILTER = e.target.value; SHOWN = PAGE; draw(); } },
    [['all', t('admin.bait.all')], ['tier3', t('admin.bait.t221')], ['rule', t('admin.bait.t222')], ['none', t('admin.bait.t223')], ['edited', t('admin.bait.t224')]].map(([v, l]) => h('option', { value: v, text: l, selected: v === FILTER })));
  const body = [
    banner,
    h('div', { class: 'row baitfilters', style: { gap: '8px', margin: '0 0 14px', flexWrap: 'nowrap' } },
      h('div', { style: { flex: '1 1 100%', minWidth: '0' } }, searchBox(t('admin.bait.search'), debounce((v) => { Q = v; SHOWN = PAGE; load(); }, 300), Q)),
      locSel, filterSel, h('span', { class: 'spacer' }), count),
    listWrap,
  ];
  return [pageHead(t('admin.bait.bait'), t('admin.bait.update_2')), work(body, aside)];
}

function chipsInline(list) {
  const l = list || [];
  if (!l.length) return h('span', { class: 'muted', text: '—' });
  return h('span', { text: l.slice(0, 6).map(tr).join(t('admin.common.list_separator')) + (l.length > 6 ? t('admin.bait.other_types', { v0: l.length }) : '') });
}
// 水层条：左水面右水底，色块是活动范围，竖线是最爱的深度
function layerBar(layer, width = 200) {
  if (!layer || !(layer[0] || layer[2])) return h('span', { class: 'muted', text: '—' });
  const [lo, best, hi] = layer;
  return h('div', { title: t('admin.bait.depth_range', { v0: (lo * 100).toFixed(0), v1: (hi * 100).toFixed(0), v2: (best * 100).toFixed(0) }), style: { position: 'relative', width: width + 'px', height: '10px', borderRadius: '5px', background: 'var(--surface-4)' } },
    h('div', { style: { position: 'absolute', left: Math.max(0, lo * 100) + '%', width: Math.max(2, (Math.min(1, hi) - Math.max(0, lo)) * 100) + '%', top: 0, bottom: 0, borderRadius: '5px', background: 'var(--accent)', opacity: 0.55 } }),
    h('div', { style: { position: 'absolute', left: `calc(${Math.max(0, Math.min(1, best)) * 100}% - 1px)`, top: '-2px', bottom: '-2px', width: '2px', background: '#fff' } }));
}

function editFish(r, reload) {
  const st = {
    allow: [...(r.allow || [])], deny: [...(r.deny || [])], bottom: [...(r.bottom_only || [])],
    groups: (r.groups || []).map((g) => [...g]), sec: r.rotate_sec || 0, mode: r.rotate_mode || 'soft',
    enabled: r.source === 'override' ? !!r.enabled : true, cond: r.condition && r.condition !== sourceText('admin.bait.t191') ? r.condition : '',
  };
  const snapshot = () => JSON.stringify(st);
  const initial = snapshot();
  const body = h('div');
  const chipList = (arr) => h('div', { class: 'chips' }, arr.length ? arr.map((v, i) => h('span', { class: 'chip' }, h('span', { text: tr(v) }),
    h('button', { type: 'button', 'aria-label': t('admin.bait.t231') + tr(v), onclick: () => { arr.splice(i, 1); draw(); } }, icon('x', 11))))
    : h('span', { class: 'muted small', text: t('admin.bait.empty') }));
  const bucket = (title, help, arr) => h('div', { style: { padding: '12px 0', borderTop: '1px solid var(--line)' } },
    h('div', { class: 'row', style: { justifyContent: 'space-between', marginBottom: '6px' } }, h('div', {}, h('b', { text: title }), help ? h('div', { class: 'muted small', text: help }) : null),
      btn(t('admin.bait.t233'), () => pickBait(title, (name) => { if (!arr.includes(name)) arr.push(name); draw(); }), 'ghost sm', { icon: 'plus' })),
    chipList(arr));
  function draw() {
    const rot = r.rotation || {};
    body.replaceChildren(...[
      h('h3', { style: { fontSize: '14px', margin: '0 0 2px' }, text: t('admin.bait.t234') }),
      bucket(t('admin.bait.t235'), t('admin.bait.t236'), st.allow),
      bucket(t('admin.bait.t237'), t('admin.bait.t238'), st.deny),
      bucket(t('admin.bait.t239'), t('admin.bait.empty_2'), st.bottom),
      h('h3', { style: { fontSize: '14px', margin: '22px 0 2px' }, text: t('admin.bait.t241') }),
      h('p', { class: 'muted small', style: { marginBottom: '8px' }, text: t('admin.bait.t242') }),
      rot.enabled ? callout('info', t('admin.bait.rotation_active', { v0: rot.active + 1, v1: rot.total, v2: (rot.active_baits || []).map(tr).join(t('admin.common.list_separator')) })) : null,
      ...st.groups.map((g, i) => h('div', { style: { padding: '10px 0', borderTop: '1px solid var(--line)' } },
        h('div', { class: 'row', style: { justifyContent: 'space-between', marginBottom: '6px' } }, h('b', { class: 'small', text: t('admin.bait.t244') + (i + 1) + t('admin.bait.t190') }),
          h('div', { class: 'row' }, btn(t('admin.bait.t233'), () => pickBait(t('admin.bait.t244') + (i + 1) + t('admin.bait.t190'), (name) => { if (!g.includes(name)) g.push(name); draw(); }), 'ghost sm', { icon: 'plus' }),
            btn('', () => { st.groups.splice(i, 1); draw(); }, 'ghost icon sm', { icon: 'trash', 'aria-label': t('admin.bait.delete') }))),
        chipList(g))),
      h('div', { class: 'row', style: { padding: '8px 0' } }, btn(t('admin.bait.add'), () => { if (st.groups.length >= 20) return toast(t('admin.bait.t251'), 'bad'); st.groups.push([]); draw(); }, 'ghost sm', { icon: 'plus' })),
      h('div', { class: 'form-grid' },
        h('div', { class: 'field' }, h('label', { text: t('admin.bait.t252') }), h('div', { class: 'input-wrap has-unit', style: { '--unit-w': '2em' } },
          h('input', { class: 'input num', value: st.sec ? Math.round(st.sec / 60) : 0, oninput: (e) => { st.sec = Math.max(0, Math.round(Number(e.target.value || 0) * 60)); } }), h('span', { class: 'unit', text: t('admin.bait.min') })), h('div', { class: 'help', text: t('admin.bait.t254') })),
        h('div', { class: 'field' }, h('span', { class: 'label', text: t('admin.bait.t255') }), segmented([['soft', t('admin.bait.t256')], ['strict', t('admin.bait.t257')]], st.mode, (v) => { st.mode = v; }),
          h('div', { class: 'help', text: t('admin.bait.t258') }))),
      h('h3', { style: { fontSize: '14px', margin: '22px 0 8px' }, text: t('admin.bait.t259') }),
      h('div', { class: 'field' }, h('label', { text: t('admin.bait.t260') }), h('input', { class: 'input', value: st.cond, placeholder: t('admin.bait.t261'), oninput: (e) => { st.cond = e.target.value.trim(); } }),
        h('div', { class: 'help', text: t('admin.bait.t262') })),
      h('div', { style: { marginTop: '12px' } }, toggleEl({ checked: st.enabled, label: t('admin.bait.close_2'), onChange: (v) => { st.enabled = v; } })),
      habits(r)].filter(Boolean));
  }
  draw();
  const save = async () => {
    try {
      await put('/api/bait/rules', { fish_zh: r.name_zh, allow: st.allow, deny: st.deny, bottom_only: st.bottom, condition: st.cond,
        groups: st.groups.map((g) => g.filter(Boolean)).filter((g) => g.length), rotate_sec: st.sec, rotate_mode: st.mode, enabled: st.enabled });
      toast(t('admin.bait.save_3'));
      saved = true; d.close(); reload();
    } catch (e) { toast(errText(e), 'bad'); }
  };
  let saved = false;
  const d = sidePage({
    title: r.name_zh, sub: r.fish_key, body, effect:t('admin.bait.save_4'),
    foot: [r.source === 'override' ? btn(t('admin.bait.t266'), async () => {
      if (!(await confirmDialog({ title: t('admin.common.restore_named', { v0: r.name_zh }), desc: t('admin.bait.delete_2'), confirm: t('admin.bait.t266') }))) return;
      try { await api('/api/bait/rules/reset', { method: 'POST', body: JSON.stringify({ fish_zh: r.name_zh }) }); toast(t('admin.bait.sec')); saved = true; d.close(); reload(); } catch (e) { toast(errText(e), 'bad'); }
    }, 'ghost') : null, h('span', { class: 'spacer' }), btn(t('admin.bait.save_5'), save, 'primary')],
    beforeClose: () => saved || snapshot() === initial || window.confirm(t('admin.bait.discard')),
    isDirty: () => !saved && snapshot() !== initial,
  });
}

// 只读：这条鱼的习性数据，帮助判断该怎么设置
function habits(r) {
  if (!r.diet && !r.layer && !r.official?.length && !r.baits?.length && !r.bite_verdict) return null;
  const bars = DIET.map(([k, label]) => {
    const v = (r.diet && r.diet[k]) || 0, gate = k === 'lure' ? 0.3 : 0.25, likes = v >= gate;
    return h('div', { class: 'row', style: { flexWrap: 'nowrap', fontSize: '12.5px' } },
      h('span', { class: 'muted', style: { width: '52px' }, text: label }),
      h('div', { style: { flex: 1, height: '8px', borderRadius: '4px', background: 'var(--surface-4)', position: 'relative', overflow: 'hidden' } },
        h('div', { style: { position: 'absolute', inset: '0 auto 0 0', width: Math.min(100, v / 2.2 * 100) + '%', background: likes ? 'var(--ok)' : 'var(--faint)', borderRadius: '4px' } })),
      h('span', { class: likes ? '' : 'muted', style: { width: '56px', textAlign: 'right' }, text: likes ? t('admin.bait.t273') : t('admin.bait.t274') }));
  });
  return h('details', { class: 'advanced', style: { marginTop: '22px' } }, h('summary', {}, t('admin.bait.t275'), h('small', { text: t('admin.bait.t276') })),
    h('div', { class: 'stack', style: { paddingTop: '12px' } },
      h('div', {}, h('div', { class: 'small text-2', style: { marginBottom: '6px' }, text: r.lure_ok ? t('admin.bait.t277') : t('admin.bait.t278') }), h('div', { class: 'stack', style: { gap: '5px' } }, bars)),
      h('div', {}, h('div', { class: 'small text-2', style: { marginBottom: '6px' }, text: t('admin.bait.event_2') }), layerBar(r.layer, 320)),
      r.bite_verdict ? h('p', { text: t('admin.bait.verdict_counts', { v0: r.bite_verdict_key ? t(r.bite_verdict_key, r.bite_verdict_vars) : tr(r.bite_verdict), v1: r.bite_ready ?? '—', v2: r.bite_fallback ?? '—', v3: r.bite_blocked ?? '—' }) }) : null,
      r.official?.length ? h('p', { text: t('admin.bait.t281') + r.official.map(b => `${b.bait_id} ${b.pct}%`).join(t('admin.common.list_separator')) }) : null,
      r.baits?.length ? h('p', { text: t('admin.bait.t282') + r.baits.map(b => t('admin.bait.evidence_entry', { id: b.bait_id, tier: b.tier, evidence: b.evidence })).join(t('admin.common.list_separator')) }) : null,
      r.qual_g ? h('div', { class: 'small muted', text: t('admin.bait.qualified_weight', { v0: r.qual_g, v1: r.trophy_g ? t('admin.bait.trophy_weight_suffix', { v0: r.trophy_g }) : '' }) }) : null));
}

// 选饵：先选类别，再搜具体的饵
let CATS = null;
function pickBait(target, onPick) {
  let cat = 0, sub = 0, q = '', generation = 0;
  const results = h('div', { class: 'card', style: { maxHeight: '380px', overflow: 'auto' } });
  const subSel = h('select', { class: 'select', style: { width: '220px' }, onchange: (e) => { sub = Number(e.target.value); load(); } });
  const input = h('input', { class: 'input', placeholder: t('admin.bait.search_2'), oninput: debounce((e) => { q = input.value; load(); }, 250) });
  const fillSub = () => {
    const node = (CATS || []).find((c) => c.key === cat);
    subSel.replaceChildren(h('option', { value: 0, text: t('admin.bait.all_2') }), ...((node && node.children) || []).map((s) => h('option', { value: s.sub, text: t('admin.common.label_count', { label: s.label_key ? t(s.label_key) : s.label, count: s.count }) })));
    subSel.disabled = cat <= 0;
  };
  async function load() {
    const id = ++generation;
    if (cat === -1) {
      results.replaceChildren(h('div', { class: 'list' }, WILDCARD.map(([name, desc]) => h('button', { type: 'button', class: 'list-item clickable', onclick: () => { close(); onPick(name); } }, h('span', { class: 'grow' }, h('b', { text: tr(name) }), h('small', { class: 'sub', text: desc }))))));
      return;
    }
    results.replaceChildren(h('div', { style: { padding: '12px' } }, loading(3)));
    try {
      const d = await api(`/api/bait/items?limit=200&cat=${cat}&sub=${sub}&q=${encodeURIComponent(q)}`);
      if (id !== generation) return;
      const rows = d.rows || [];
      results.replaceChildren(rows.length ? h('div', { class: 'list' }, rows.map((x) => h('button', { type: 'button', class: 'list-item clickable', onclick: () => { close(); onPick(x.name_zh || x.item_id); } },
        h('span', { class: 'grow' }, h('b', { text: x.name_zh || x.item_id }), h('small', { class: 'sub mono', text: x.item_id })), h('span', { class: 'muted small', text: x.sub_label_key ? t(x.sub_label_key) : x.sub_label || '' })))) : empty(t('admin.bait.none_4')));
    } catch (e) { if (id === generation) results.replaceChildren(empty(t('admin.bait.fail'), errText(e))); }
  }
  const seg = segmented([['0', t('admin.bait.all_2')], ['27', t('admin.bait.t289')], ['17', t('admin.bait.t170')], ['-1', t('admin.bait.t291')]], '0', (v) => { cat = Number(v); sub = 0; input.hidden = cat === -1; subSel.hidden = cat === -1; fillSub(); load(); });
  const { close } = sidePage({ title: t('admin.bait.add_to_bucket', { v0: target }), nested: true, body: h('div', { class: 'stack' }, h('div', { class: 'row' }, seg, subSel), input, results) });
  (CATS ? Promise.resolve() : api('/api/bait/categories').then((d) => { CATS = d.categories || []; }).catch(() => { CATS = []; })).then(() => { fillSub(); load(); });
}
