import { t, tr } from '../i18n.js';
import { h, api, apiList, fmt, tsNum, timeText, clockText, icon, navigate, empty, pageHead, work, ib, h2s, h3s, hint, note, kv, bullets, pill, brief, tbl, logsBlock, startGrid, searchBox, btn, callout, render, getToken, loginDialog } from '../core.js';
import { auditLabel } from '../labels.js';
import { updateBanner, buildLabel, themeMenu } from '../main.js';

// 演示页的「从这里开始」是一条一条完整流程：看现状 → 改 → 核对。
const STARTS = [
  ['rules', 'hook', t('admin.dashboard.t293'), t('admin.dashboard.t294')],
  ['waters', 'water', t('admin.dashboard.admin'), t('admin.dashboard.waters')],
  ['bait', 'bait', t('admin.dashboard.bait'), t('admin.dashboard.refresh')],
  ['shop', 'store', t('admin.dashboard.price'), t('admin.dashboard.price_2')],
  ['players', 'users', t('admin.dashboard.admin_2'), t('admin.dashboard.keepnet')],
];
const RULES = [
  ['fish_bait_rules_enabled', t('admin.dashboard.t303')], ['fish_distribution_enabled', t('admin.dashboard.t304')], ['fish_weather_enabled', t('admin.dashboard.weather')],
  ['fish_ecology_enabled', t('admin.dashboard.fish')], ['bite_gate_enabled', t('admin.dashboard.t307')], ['happy_hour_enabled', t('admin.dashboard.t308')],
];

export default async function dashboard() {
  // 未登录时后端只回数据库可用状态，审计日志则要求登录：这一页照常渲染，
  // 运行态数字和日志只对已登录的会话出现，不把 401 当成加载失败。
  const signedIn = !!getToken();
  const [d, audits, tuns, mode, stores] = await Promise.all([
    api('/api/dashboard'),
    signedIn ? apiList('/api/audit?limit=24').catch(() => []) : [],
    api('/api/tunables').catch(() => ({})),
    api('/api/fish/bite_mode').catch(() => ({})),
    apiList('/api/stores').catch(() => []),
  ]);

  const modeName = { realistic: t('admin.dashboard.t309'), legacy: t('admin.dashboard.t310'), mixed: t('admin.dashboard.t311') }[mode.mode] || t('admin.dashboard.t312');
  const on = (k) => (tuns[k] === undefined ? k === 'happy_hour_enabled' : tuns[k] === '1');
  const enabled = RULES.filter(([k]) => on(k)).map(([, n]) => n);
  const overrideCount = stores.reduce((n, s) => n + (s.override_count || 0), 0);
  const pg = d.pg || '';
  const warnings = Array.isArray(d.warnings) ? d.warnings : [];
  const port = location.port || '9500';

  const updates = [...audits]
    .sort((a, b) => tsNum(b.TS ?? b.ts) - tsNum(a.TS ?? a.ts))
    .map((e) => ({
      ts: e.TS ?? e.ts,
      admin: e.Admin ?? e.admin ?? '',
      what: tr(auditLabel(e.Action ?? e.action)),
      target: (e.Target ?? e.target) || '',
      detail: (e.Detail ?? e.detail) || '',
    }));

  // 关键口径：只写能从接口读出来的东西，读不到就不出现。
  const canons = [];
  canons.push([t('admin.dashboard.t313'), mode.spawn_mode === 'tier' ? t('admin.dashboard.t314') : (mode.spawn_mode || modeName), 'rules']);
  if (tuns.grade_pct_qualified !== undefined) {
    canons.push([t('admin.dashboard.t315'), t('admin.dashboard.grade_split', { below: tuns.grade_pct_below || '0', qualified: tuns.grade_pct_qualified, trophy: tuns.grade_pct_trophy || '0', super: tuns.grade_pct_super || '0' }), 'rules']);
  }
  if (tuns.bite_delay_max !== undefined) {
    canons.push([t('admin.dashboard.t317'), t(tuns.bite_delay_lure_max ? 'admin.dashboard.bite_lure_limit' : 'admin.dashboard.bite_limit', { seconds: tuns.bite_delay_max, lure: tuns.bite_delay_lure_max }), 'rules']);
  }
  canons.push([t('admin.dashboard.t319'), enabled.length ? enabled.join(' · ') : t('admin.dashboard.all'), 'rules']);
  if (stores.length) canons.push([t('admin.dashboard.shop'), overrideCount ? t('admin.dashboard.override_count', { count: overrideCount }) : t('admin.dashboard.none'), 'shop']);
  canons.push([t('admin.dashboard.t307'), on('bite_gate_enabled') ? t('admin.dashboard.t325') : t('admin.dashboard.t326'), 'bait']);

  const search = { q: '' };
  const logsBox = h('div', {});
  const drawLogs = () => {
    const q = search.q.trim().toLowerCase();
    const rows = updates.filter((u) => !q || (u.what + u.target + u.admin + u.detail).toLowerCase().includes(q)).slice(0, 12);
    logsBox.replaceChildren(rows.length
      ? logsBlock(rows.map((u) => ({ time: clockText(u.ts), who: u.admin || 'system', text: `${u.what} ${u.target}` })))
      : empty(t('admin.dashboard.none_2'), t('admin.dashboard.refresh_2')));
  };
  drawLogs();

  const updSlot = h('div', {});
  updateBanner(d.update, updSlot);

  return [
    pageHead(t('admin.dashboard.overview'), t('admin.dashboard.server'),
      h('a', {
        class: 'btn primary home-link',
        href: '/',
        target: '_top',
        title: t('admin.dashboard.control'),
      }, t('admin.dashboard.control_2')),
      themeMenu()),
    work([
      updSlot,
      warnings.length
        ? h('div', { class: 'alert' }, h('b', { text: t('admin.dashboard.credentials_warning') }), h('ul', { class: 'bullets' }, ...warnings.map((w) => h('li', { text: w }))))
        : null,
      signedIn ? brief([
        [fmt(d.sessions), t('admin.dashboard.online')],
        [fmt(d.players), t('admin.dashboard.t334')],
        [fmt(d.tunables), t('admin.dashboard.tuning')],
        [fmt(d.items), t('admin.dashboard.t336')],
      ]) : null,
      signedIn ? null : callout('info', [t('admin.dashboard.guest_only'),
        t('admin.dashboard.guest_detail'),
        ' ', btn(t('admin.shell.login_2'), () => loginDialog(), 'primary')]),
      h2s(t('admin.dashboard.start')),
      hint(t('admin.dashboard.save')),
      startGrid(STARTS.map(([r, ic, t, s]) => ({
        icon: ic, title: t, sub: s, href: '#' + r,
        onClick: (e) => { e.preventDefault(); navigate(r); },
      }))),
      // 审计日志要求登录，未登录时不画这块，也不去请求它。
      signedIn ? [
        h3s(t('admin.dashboard.runtime')),
        hint(t('admin.dashboard.audit'), { margin: '0 0 8px' }),
        h('div', { class: 'search logs-toolbar' },
          searchBox(t('admin.dashboard.admin_3'), (v) => { search.q = v; drawLogs(); }),
          btn(t('admin.dashboard.refresh_3'), () => render(), 'ghost')),
        logsBox,
        note(t('admin.dashboard.log'), t('admin.m2.t001')),
      ] : null,
      h3s(t('admin.dashboard.t345')),
      tbl([t('admin.dashboard.t346'), t('admin.dashboard.t347'), t('admin.dashboard.t348')], canons.map(([k, v, r]) => [
        k,
        v,
        h('a', { class: 'pill', href: '#' + r, text: t('admin.dashboard.t349'), onclick: (e) => { e.preventDefault(); navigate(r); } }),
      ]), { cls: 'canon' }),
    ], [
      ib(t('admin.dashboard.server_2'), t('admin.dashboard.t351'), [
        kv([
          [t('admin.dashboard.t352'), location.host || '127.0.0.1:' + port],
          [t('admin.dashboard.db'), pg === 'up' ? t('admin.dashboard.t354') : (pg || t('admin.dashboard.t312'))],
          signedIn ? [t('admin.dashboard.online'), fmt(d.sessions)] : null,
          signedIn ? [t('admin.dashboard.t357'), fmt(d.players)] : null,
          signedIn ? [t('admin.dashboard.t358'), fmt(d.items)] : null,
          signedIn ? [t('admin.dashboard.tuning'), t('admin.dashboard.parameter_count', { count: fmt(d.tunables) })] : null,
          signedIn ? [t('admin.dashboard.audit_3'), t('admin.dashboard.audit_count', { count: fmt(d.audits) })] : null,
          [t('admin.dashboard.version'), buildLabel()],
        ]),
      ]),
      signedIn ? ib(t('admin.dashboard.update'), t('admin.dashboard.time'), [
        updates.length
          ? kv(updates.slice(0, 5).map((u) => [clockText(u.ts), h('span', {}, h('b', { text: u.what }), u.target ? h('span', { class: 'mono', text: ' · ' + u.target }) : null)]))
          : empty(t('admin.dashboard.none_3')),
        h('p', { class: 'hint' }, h('a', { href: '#audit', text: t('admin.dashboard.all_2'), onclick: (e) => { e.preventDefault(); navigate('audit'); } })),
      ]) : null,
      ib(t('admin.dashboard.t368'), t('admin.dashboard.none_4'), bullets([
        h('span', {}, t('admin.dashboard.online_3'), h('b', { text: '/api/dashboard' }), tr('。')),
        h('span', {}, t('admin.dashboard.t371'), h('b', { text: '/api/tunables' }), t('admin.dashboard.t372'), h('b', { text: '/api/fish/bite_mode' }), tr('。')),
        h('span', {}, t('admin.dashboard.log_2'), h('b', { text: '/api/audit' }), t('admin.dashboard.proc')),
      ])),
    ]),
  ];
}
