import { t } from '../i18n.js';
// 操作记录：后台每一次修改，可按类型筛选。
import { h, apiList, pageHead, work, ib, h2s, hint, note, kv, bullets, pill, badge, empty, searchBox, timeText, relTime, btn, getToken, loginDialog } from '../core.js';
import { auditLabel, AUDIT_LABELS } from '../labels.js';

const KINDS = [
  ['all', t('admin.audit.all'), null],
  ['player', t('admin.audit.player'), /^(player_update|grant_item|item_delete|keepnet_|skill_|kick|ban|mail_|delete_player|happy_hour_reset)/],
  ['play', t('admin.audit.t147'), /^(tunable|fish_|bite_mode|spawn_mode|hook_profile|bait_rule)/],
  ['shop', t('admin.audit.shop'), /^shop_/],
  ['login', t('admin.audit.login'), /^login$/],
];

export default async function audit() {
  // 审计记录含管理员账号和操作明细，未登录时后端直接 401；这里先给登录入口，避免空白表格。
  if (!getToken()) {
    return [
      pageHead(t('admin.audit.audit'), t('admin.audit.heading_description')),
      work([
        h2s(t('admin.players.login')),
        hint(t('admin.audit.login_explanation')),
        h('div', { style: { marginTop: '14px' } }, btn(t('admin.mail.login_3'), () => loginDialog(), 'primary')),
      ], ib(t('admin.players.t622'), null, hint(t('admin.audit.access_explanation')))),
    ];
  }
  const list = await apiList('/api/audit?limit=200');
  let kind = 'all', q = '';
  const tbody = h('tbody');
  const count = h('span', { class: 'muted small' });
  const draw = () => {
    const re = KINDS.find(([k]) => k === kind)[2];
    const rows = list.filter((e) => {
      const a = e.Action ?? e.action;
      if (re && !re.test(a)) return false;
      if (!q) return true;
      return [auditLabel(a), a, e.Target ?? e.target, e.Detail ?? e.detail, e.Admin ?? e.admin].join(' ').toLowerCase().includes(q);
    });
    count.textContent = t('admin.audit.row_count', { v0: rows.length });
    tbody.replaceChildren(...(rows.length ? rows.map((e) => {
      const ts = e.TS ?? e.ts, a = e.Action ?? e.action;
      return h('tr', {},
        h('td', { class: 'nowrap' }, h('span', { text: relTime(ts) }), h('span', { class: 'sub', text: timeText(ts) })),
        h('td', {}, h('b', { text: auditLabel(a) }), AUDIT_LABELS[a] ? null : h('span', { class: 'sub mono', text: a })),
        h('td', { class: 'mono small', text: (e.Target ?? e.target) || '—' }),
        h('td', { class: 'small text-2', style: { whiteSpace: 'normal', maxWidth: '520px', wordBreak: 'break-all' }, text: (e.Detail ?? e.detail) || '' }),
        h('td', { class: 'muted small', text: e.Admin ?? e.admin ?? '' }));
    }) : [h('tr', {}, h('td', { colspan: 5 }, empty(t('admin.audit.none'))))]));
  };
  draw();
  const filters = h('div', { class: 'seg audit-kind-options' }, KINDS.map(([k, l]) => h('button', { type: 'button', class: k === kind ? 'on' : '', onclick: (ev) => { kind = k; [...filters.children].forEach((b) => b.classList.toggle('on', b === ev.currentTarget)); draw(); } }, l)));
  const statDl = h('dl');
  const refreshStat = () => {
    const byKind = KINDS.slice(1).map(([k, l, re]) => [l, String(list.filter((e) => re.test(e.Action ?? e.action)).length)]);
    statDl.replaceChildren(
      h('div', {}, h('dt', { text: t('admin.audit.t152') }), h('dd', { text: String(list.length) })),
      ...byKind.map(([l, n]) => h('div', {}, h('dt', { text: l }), h('dd', { text: n }))));
  };
  refreshStat();
  const aside = [
    ib(t('admin.audit.t153'), t('admin.audit.type'), statDl, hint(t('admin.audit.t155'))),
    ib(t('admin.audit.t156'), null, bullets([
      t('admin.audit.update'),
      t('admin.audit.player_2'),
      t('admin.audit.t159'),
    ])),
  ];
  return [
    pageHead(t('admin.audit.audit'), t('admin.audit.admin')),
    work([
      h2s(t('admin.audit.t162')),
      hint(t('admin.audit.type_2')),
      h('div', { class: 'audit-toolbar', style: { display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap', margin: '0 0 12px' } },
        filters,
        h('div', { style: { flex: '1 1 180px', minWidth: '140px', maxWidth: '280px' } }, searchBox(t('admin.audit.search'), (v) => { q = v.toLowerCase(); draw(); })),
        h('span', { style: { flex: '1 1 auto' } }), count),
      h('div', { class: 'tbl', style: { maxHeight: 'calc(100vh - 330px)', overflow: 'auto' } }, h('table', {},
        h('thead', {}, h('tr', {}, h('th', { text: t('admin.audit.time') }), h('th', { text: t('admin.audit.t166') }), h('th', { text: t('admin.audit.t167') }), h('th', { text: t('admin.audit.t168') }), h('th', { text: t('admin.audit.t169') }))), tbody)),
    ], aside),
  ];
}
