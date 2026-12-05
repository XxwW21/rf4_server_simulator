// 发邮件：选人 → 写内容 → 加附件 → 发送。右边实时预览玩家看到的样子。
import { t } from '../i18n.js';
import { h, api, apiList, post, toast, errText, pageHead, work, ib, h2s, h3s, hint, kv, bullets, btn, empty, debounce, searchBox, badge, getToken, loginDialog, confirmDialog } from '../core.js';
import { itemIcon, pickItem } from '../widgets.js';

const TEMPLATES = [
  [t('admin.mail.t541'), t('admin.mail.server'), t('admin.mail.server_2')],
  [t('admin.mail.event'), t('admin.mail.event_2'), t('admin.mail.event_3')],
  [t('admin.mail.t547'), t('admin.mail.t548'), t('admin.mail.server_3')],
];

export default async function mail(params, scope) {
  let to = null;
  const attach = [];
  let target = params[0] || '', targetError = '', expired = false, recipientQuery = '';
  const readTarget = async () => {
    if (!target || !getToken()) return;
    try { const p = await api('/api/players/detail?uid=' + encodeURIComponent(target), {preserveSession:true}); to = { uid: p.uid, name: p.name, level: p.level }; targetError = ''; }
    catch (e) { expired = e.status === 401; targetError = t('admin.mail.fail') + errText(e); }
  };
  await readTarget();
  if (!scope.isCurrent()) return [];
  const text = h('textarea', { class: 'textarea', rows: 9, placeholder: t('admin.mail.player'), oninput: () => preview() });
  scope.setLeaveGuard(() => !!(text.value.trim() || attach.length));

  // 收件人
  const toBox = h('div');
  const drawTo = () => {
    if (expired || !getToken()) { toBox.replaceChildren(hint(expired ? t('admin.mail.mail') : target ? t('admin.mail.login_recipient', { v0: target }) : t('admin.mail.login_2')), btn(t('admin.mail.login_3'), () => loginDialog(), 'primary')); return; }
    if (to) {
      toBox.replaceChildren(h('div', { class: 'row card', style: { padding: '10px 12px', background: 'var(--surface-2)' } },
        h('div', { class: 'avatar', text: (to.name || '?').slice(0, 1) }),
        h('div', { class: 'grow' }, h('b', { text: to.name }), h('div', { class: 'muted small', text: `UID ${to.uid}` + (to.level ? t('admin.mail.level_suffix', { v0: to.level }) : '') })),
        btn(t('admin.mail.t557'), () => { target = ''; to = null; drawTo(); preview(); }, 'ghost sm')));
      return;
    }
    const results = h('div', { class: 'card', hidden: true, style: { marginTop: '6px', maxHeight: '240px', overflow: 'auto' } });
    const search = searchBox(t('admin.mail.player_2'), debounce(async (q) => {
      if (!search.isConnected) return;
      recipientQuery = q;
      if (!q.trim()) { results.hidden = true; return; }
      let list;
      try { list = await apiList('/api/players?q=' + encodeURIComponent(q.trim()), {preserveSession:true}); }
      catch (e) {
        if (!search.isConnected || search.querySelector('input').value !== q) return;
        if (e.status === 401) { expired = true; drawTo(); return; }
        results.hidden = false; results.replaceChildren(empty(t('admin.mail.fail_2'), errText(e))); return;
      }
      if (search.querySelector('input').value !== q) return;
      results.hidden = false;
      results.replaceChildren(list.length ? h('div', { class: 'list' }, list.slice(0, 20).map((p) => h('button', { type: 'button',
        class: 'list-item clickable', onclick: () => { to = { uid: p.uid, name: p.name, level: p.level }; target = String(p.uid); drawTo(); preview(); },
      }, h('div', { class: 'avatar', text: (p.name || '?').slice(0, 1) }), h('div', { class: 'grow' }, h('div', { class: 'title', text: p.name }), h('div', { class: 'sub', text: t('admin.mail.recipient_identity', { v0: p.uid, v1: p.level }) })), p.online ? badge(t('admin.mail.online'), 'ok', true) : null))) : empty(t('admin.mail.none')));
    }, 250), recipientQuery);
    toBox.replaceChildren(...(targetError ? [hint(targetError)] : []), search, results);
    if (recipientQuery) search.querySelector('input').dispatchEvent(new Event('input'));
  };
  drawTo();
  const afterLogin = async () => { if (toBox.isConnected) { expired = false; await readTarget(); if (scope.isCurrent()) { drawTo(); preview(); } } };
  document.addEventListener('rf4:login', afterLogin);
  scope.setPageCleanup(() => document.removeEventListener('rf4:login', afterLogin));

  // 附件
  const attachBox = h('div');
  const drawAttach = () => {
    attachBox.replaceChildren(attach.length ? h('div', { class: 'card' }, h('div', { class: 'list' }, attach.map((a, i) => h('div', { class: 'list-item' },
      itemIcon(a.item_id), h('div', { class: 'grow' }, h('div', { class: 'title', text: a.name }), h('div', { class: 'sub mono', text: a.item_id })),
      h('label', { class: 'row small muted' }, t('admin.mail.count'), h('input', { class: 'input num', type: 'number', min: 1, step: 1, style: { width: '80px', height: '30px' }, value: a.qty, oninput: e => { a.qty = e.target.value; preview(); } })),
      btn('', () => { attach.splice(i, 1); drawAttach(); preview(); }, 'ghost icon sm', { icon: 'x', 'aria-label': t('admin.mail.t564') }))))) : h('div', { class: 'muted small', text: t('admin.mail.none_2') }));
  };
  drawAttach();

  // 预览
  const pv = h('div');
  const recipient = h('span');
  function preview() {
    const lines = text.value.trim();
    recipient.textContent = to ? t('admin.common.name_uid', { name: to.name, uid: to.uid }) : t('admin.mail.t566');
    pv.replaceChildren(h('div', { class: 'card', style: { padding: '18px', background: 'var(--surface-2)' } },
      h('div', { class: 'muted small', text: t('admin.mail.t567') + (to ? t('admin.common.name_uid', { name: to.name, uid: to.uid }) : t('admin.mail.t566')) }),
      h('div', { style: { margin: '12px 0', whiteSpace: 'pre-wrap', minHeight: '60px', color: lines ? 'var(--text)' : 'var(--faint)' }, text: lines || t('admin.mail.none_3') }),
      attach.length ? h('div', { class: 'row', style: { gap: '10px', borderTop: '1px solid var(--line)', paddingTop: '12px' } }, attach.map((a) => h('div', { class: 'row', style: { gap: '6px' } }, itemIcon(a.item_id, 28), h('span', { class: 'small', text: `${a.name} ×${a.qty}` })))) : null));
  }
  preview();

  // 发送时会话过期：就地登录，收件人、正文和附件原样保留；登录后由管理员确认再发，不自动重放。
  const relogin = h('div', { class: 'row', role: 'alert', hidden: true, style: { gap: '8px', justifyContent: 'flex-end', margin: '14px 0 0' } },
    hint(t('admin.mail.login_4')),
    btn(t('admin.mail.login_3'), () => loginDialog({ onDone: () => { relogin.hidden = true; } }), 'ghost sm'));
  const send = btn(t('admin.mail.t572'), async () => {
    if (expired || !getToken()) { loginDialog(); return; }
    relogin.hidden = true;
    if (!to) { toast(t('admin.mail.select'), 'bad'); return; }
    if (!text.value.trim() && !attach.length) { toast(t('admin.mail.empty'), 'bad'); return; }
    if (attach.some(a => !/^\d+$/.test(String(a.qty)) || !Number.isSafeInteger(+a.qty) || +a.qty < 1)) { toast(t('admin.mail.count_2'), 'bad'); return; }
    const payload = { uid: to.uid, text: text.value.trim(), items: attach.map(a => ({ item_id: a.item_id, qty: +a.qty })) };
    send.disabled = true;
    try {
      if (!(await confirmDialog({ title: t('admin.mail.send_confirm', { v0: to.name, v1: payload.uid }), desc: attach.length ? attach.map(a => `${a.name} ×${a.qty}`).join(t('admin.common.list_separator')) + t('admin.mail.t577') : t('admin.mail.t578'), confirm: t('admin.mail.t572') }))) return;
      await post('/api/mail/send', payload);
      toast(t('admin.mail.t580'));
      if (text.value.trim() === payload.text && JSON.stringify(attach.map(a => ({ item_id: a.item_id, qty: +a.qty }))) === JSON.stringify(payload.items)) { text.value = ''; attach.length = 0; drawAttach(); preview(); }
    } catch (e) {
      if (e.status === 401) { relogin.hidden = false; relogin.querySelector('button').focus(); }
      else toast(t('admin.mail.fail_3') + errText(e), 'bad');
    }
    finally { send.disabled = false; }
  }, 'primary lg', { icon: 'mail' });

  const aside = [
    ib(t('admin.mail.t582'), null, bullets([
      t('admin.mail.t583'),
      t('admin.mail.player_3'),
      t('admin.mail.mail_2'),
      t('admin.mail.t586'),
    ])),
    ib(t('admin.mail.t587'), null, kv([[t('admin.mail.audit'), t('admin.mail.t589')], [t('admin.mail.t590'), recipient]]),
      hint(t('admin.mail.audit_2'))),
  ];
  return [
    pageHead(t('admin.mail.mail_3'), t('admin.mail.player_4')),
    work([
      h2s(t('admin.mail.t594')),
      hint(t('admin.mail.t595')),
      toBox,
      h3s(t('admin.mail.t596')),
      h('div', { style: { display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap', margin: '0 0 8px' } },
        h('span', { class: 'hint', text: t('admin.mail.t597') }),
        ...TEMPLATES.map(([label, title, body]) => btn(label, async () => { if (text.value.trim() && !(await confirmDialog({ title: t('admin.mail.t598'), confirm: t('admin.mail.t599') }))) return; text.value = title + '\n\n' + body; preview(); }, 'ghost sm'))),
      text,
      h3s(t('admin.mail.t600')),
      h('div', { style: { display: 'flex', gap: '8px', alignItems: 'center', margin: '0 0 8px' } },
        hint(t('admin.mail.mail_4')), h('span', { style: { flex: '1 1 auto' } }),
        btn(t('admin.mail.t602'), () => pickItem({ title: t('admin.mail.t603'), onPick: (x) => { if (!attach.some((a) => a.item_id === x.item_id)) attach.push({ ...x, qty: 1 }); drawAttach(); preview(); } }), 'ghost sm')),
      attachBox,
      h3s(t('admin.mail.t604')),
      pv,
      relogin,
      h('div', { style: { display: 'flex', justifyContent: 'flex-end', margin: '14px 0 0' } }, send),
    ], aside),
  ];
}
