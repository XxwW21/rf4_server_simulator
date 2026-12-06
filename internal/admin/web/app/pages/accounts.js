// 账号管理：公网账号模式下开号、重置密码、启停。
// 账号认证发生在游戏客户端之外（Portal/登陆器），这里只管生命周期。
import { h, api, post, pageHead, work, ib, h2s, hint, note, bullets, empty, btn, getToken, loginDialog, toast, errText, timeText } from '../core.js';
import { t } from '../i18n.js';

export default async function accounts() {
  if (!getToken()) {
    return [
      pageHead('账号管理', '公网账号的开通与停用'),
      work([
        h2s('这一页需要登录'),
        hint('账号管理只对已登录的管理员会话开放。登录后本页自动加载。'),
        h('div', { style: { marginTop: '14px' } }, btn('登录管理后台', () => loginDialog(), 'primary')),
      ]),
    ];
  }

  const tbody = h('tbody');
  const load = async () => {
    // 后端返回 {accounts:[...]} 信封；apiList 会把非数组响应兜底成空数组，
    // 这里必须用裸 api 取信封。
    const data = await api('/api/accounts');
    const rows = (data && Array.isArray(data.accounts)) ? data.accounts : [];
    tbody.replaceChildren(...(rows.length ? rows.map((a) => {
      const statusBtn = a.status === 'active'
        ? btn('禁用', async () => {
            try { await post('/api/accounts/status', { id: a.id, status: 'disabled' }); toast(t('admin.accounts.disabled_user', { username: a.username })); load(); }
            catch (e) { toast(errText(e), 'err'); }
          })
        : btn('启用', async () => {
            try { await post('/api/accounts/status', { id: a.id, status: 'active' }); toast(t('admin.accounts.enabled_user', { username: a.username })); load(); }
            catch (e) { toast(errText(e), 'err'); }
          }, 'primary');
      return h('tr', {},
        h('td', {}, h('b', { text: a.username })),
        h('td', { class: 'mono small', text: String(a.userid) }),
        h('td', {}, a.status === 'active' ? '正常' : '已禁用'),
        h('td', { class: 'muted small nowrap', text: timeText(a.createdTs) }),
        h('td', { class: 'nowrap' },
          btn('重置密码', async () => {
            const pw = prompt(t('admin.accounts.reset_prompt', { username: a.username }));
            if (!pw) return;
            try { await post('/api/accounts/password', { id: a.id, password: pw }); toast('密码已重置'); }
            catch (e) { toast(errText(e), 'err'); }
          }),
          statusBtn));
    }) : [h('tr', {}, h('td', { colspan: 5 }, empty('还没有账号')))]));
  };
  await load();

  const nameInput = h('input', { class: 'input', placeholder: '用户名（3-32 位字母数字._-）', autocomplete: 'off' });
  const passInput = h('input', { class: 'input', type: 'password', placeholder: '初始密码（至少 8 位）', autocomplete: 'new-password' });
  const create = async () => {
    try {
      await post('/api/accounts', { username: nameInput.value.trim(), password: passInput.value });
      toast(t('admin.accounts.created_user', { username: nameInput.value.trim() }));
      nameInput.value = ''; passInput.value = '';
      load();
    } catch (e) { toast(errText(e), 'err'); }
  };

  const codeInput = h('input', {
    class: 'input mono', readonly: true, autocomplete: 'off',
    'aria-label': t('admin.accounts.registration_code'),
  });
  const copyCode = async () => {
    try {
      await navigator.clipboard.writeText(codeInput.value);
      toast(t('admin.accounts.registration_copied'));
    } catch {
      codeInput.focus();
      codeInput.select();
      toast(t('admin.accounts.registration_selected'));
    }
  };
  const generated = h('div', { hidden: true },
    h('div', { class: 'row', style: { gap: '8px', flexWrap: 'wrap', marginTop: '10px' } },
      codeInput, btn(t('admin.accounts.registration_copy'), copyCode)));
  const issue = btn(t('admin.accounts.registration_generate'), async () => {
    issue.disabled = true;
    try {
      const result = await post('/api/accounts/registration-codes', {});
      codeInput.value = result.code;
      generated.hidden = false;
      codeInput.focus();
      codeInput.select();
    } catch (e) {
      toast(errText(e), 'err');
    } finally {
      issue.disabled = false;
    }
  }, 'primary');

  return [
    pageHead('账号管理', '给朋友开号、重置密码、停用。每个账号对应一份独立的玩家存档。'),
    work([
      h2s('账号列表'),
      hint('禁用立即生效。该账号的 IP 绑定失效，无法登录。现有会话可继续使用至令牌过期。'),
      h('div', { class: 'tbl' }, h('table', {},
        h('thead', {}, h('tr', {}, h('th', { text: '用户名' }), h('th', { text: '玩家 UID' }), h('th', { text: '状态' }), h('th', { text: '创建时间' }), h('th', { text: '操作' }))),
        tbody)),
      h2s(t('admin.accounts.registration_code')),
      hint(t('admin.accounts.registration_hint')),
      issue,
      generated,
      h2s('开新号'),
      h('div', { style: { display: 'flex', gap: '8px', flexWrap: 'wrap', alignItems: 'center' } },
        nameInput, passInput, btn('创建账号', create, 'primary')),
    ], [
      ib('说明', null, bullets([
        '朋友侧用登陆器填服务器地址、账号、密码即可进游戏。',
        '建号即建存档。可以禁用需要停用的账号。',
      ])),
      note('创建和重置密码都会记入审计日志。'),
    ]),
  ];
}
