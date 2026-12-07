'use strict';

(() => {
  const byId = id => document.getElementById(id);
  const auth = byId('local-auth');
  const loginForm = byId('local-login');
  const credentials = byId('local-credentials');
  const loginSubmit = loginForm.querySelector('[type=submit]');
  const password = loginForm.elements.password;
  const passwordToggle = byId('password-toggle');
  const messages = {
    account: byId('local-message'),
    login: byId('local-auth-message'),
  };
  const formatMoney = new Intl.NumberFormat('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  const formatInteger = new Intl.NumberFormat('zh-CN');
  const formatTime = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
  const regions = { CN: '中国', RU: '俄罗斯', EU: '欧洲', US: '美国' };
  const missing = '—';
  const money = value => Number.isSafeInteger(value) ? formatMoney.format(value / 100) : missing;
  const integer = value => Number.isSafeInteger(value) ? formatInteger.format(value) : missing;
  let token = '';
  let cookieSession = false;
  let launchersEnabled = false;
  const signedIn = () => Boolean(token || cookieSession);
  const launcherPanel = byId('launcher');
  const launcherMessage = byId('launcher-message');
  let pair = new URLSearchParams(location.hash.slice(1)).get('launcher');
  let pairDetails;
  if (pair && pair.length <= 2048) {
    try {
      const base64 = pair.split('.')[0].replace(/-/g, '+').replace(/_/g, '/');
      const json = new TextDecoder().decode(Uint8Array.from(atob(base64), byte => byte.charCodeAt(0)));
      const data = JSON.parse(json);
      if (data.k === 'pair' && /^[A-Za-z0-9_-]{43}$/.test(data.i) && typeof data.l === 'string') {
        pairDetails = { label: data.l.slice(0, 144), code: data.i.slice(0, 8) };
      }
    } catch {}
  }
  if (!pairDetails) pair = null;
  let profile = null;
  let epoch = 0;
  let dialogRevision = 0;
  let refreshRequest = null;

  function clearSession(message) {
    token = '';
    cookieSession = false;
    epoch++;
    refreshRequest = null;
    renderProfile(null);
    messages.account.textContent = message;
  }

  async function api(path, method = 'GET', data) {
    const own = epoch;
    const headers = {};
    if (token) headers.Authorization = 'Bearer ' + token;
    if (data !== undefined) headers['Content-Type'] = 'application/json';
    let response;
    try {
      response = await fetch('/portal/api/' + path, {
        method, headers, body: data === undefined ? undefined : JSON.stringify(data), cache: 'no-store',
      });
    } catch {
      throw Error('连接失败，请检查网络后重试。');
    }
    if (response.status === 401 && own === epoch && signedIn()) {
      const message = '会话已过期，请重新进入个人中心。';
      clearSession(message);
      throw Error(message);
    }
    if (!response.ok) {
      const body = await response.json().catch(() => ({}));
      const error = Error(body.error || '请求失败，请稍后重试。');
      throw error;
    }
    return response.json();
  }

  function renderProfile(player) {
    profile = player;
    const signedIn = Boolean(player);
    byId('account_name').textContent = player?.nickname || '欢迎来到钓友港';
    byId('hero-description').textContent = signedIn ? '你的角色资料和游戏内资产。' : '查看游戏角色、货币余额与会员状态。';
    byId('hero-login').hidden = signedIn;
    byId('hero-profile').hidden = !signedIn;
    byId('login_button').textContent = signedIn ? '退出' : '进入个人中心';
    byId('session-status').textContent = signedIn ? '账户已连接' : '未登录';
    byId('session-status').dataset.active = String(signedIn);
    byId('overview-updated').textContent = signedIn ? '已更新 ' + formatTime.format(new Date()) : '登录后同步游戏资料';
    byId('local-refresh').disabled = !signedIn;
    byId('account-level').textContent = signedIn ? 'Lv.' + integer(player.level) : missing;
    byId('account_gold_score').textContent = money(player?.goldMinor);
    byId('account_silver_score').textContent = money(player?.silverMinor);
    byId('account-premium').textContent = signedIn ? (player.premium ? '已开通' : '未开通') : missing;
    byId('profile-name').textContent = player?.nickname || missing;
    byId('profile-id').textContent = player?.userId ?? missing;
    byId('profile-region').textContent = regions[player?.region] ?? player?.region ?? missing;
    byId('profile-xp').textContent = integer(player?.experience);
    byId('profile-membership').textContent = signedIn
      ? (player.premium ? (player.premiumUntil ? new Date(player.premiumUntil).toLocaleString('zh-CN', { hour12: false }) : '长期会员') : '未开通')
      : missing;
    if (!signedIn) {
      byId('launcher-devices').replaceChildren();
    }
    renderLauncherPanel();
  }

  async function refresh() {
    if (!signedIn()) return;
    if (refreshRequest) return refreshRequest.promise;
    const request = { epoch };
    refreshRequest = request;
    request.promise = api('profile').then(player => {
      if (request.epoch === epoch && request === refreshRequest) renderProfile(player);
    }).finally(() => {
      if (refreshRequest === request) refreshRequest = null;
    });
    return request.promise;
  }

  async function requestLogin() {
    if (signedIn() || auth.open || loginSubmit.dataset.pending) return;
    const own = ++dialogRevision;
    loginSubmit.disabled = true;
    credentials.hidden = credentials.disabled = true;
    messages.login.textContent = '';
    auth.showModal();
    try {
      const mode = await api('session');
      if (own !== dialogRevision || !auth.open) return;
      launchersEnabled = Boolean(mode.launcherDownloads);
      renderLauncherPanel();
      credentials.hidden = credentials.disabled = !mode.accountRequired;
      messages.login.textContent = mode.accountRequired ? '' : '将进入当前设备对应的角色。';
      loginSubmit.disabled = false;
      if (mode.accountRequired) loginForm.elements.username.focus();
    } catch (error) {
      if (own === dialogRevision && auth.open) messages.login.textContent = error.message;
    }
  }

  loginForm.addEventListener('submit', async event => {
    event.preventDefault();
    if (loginSubmit.disabled) return;
    loginSubmit.disabled = true;
    loginSubmit.dataset.pending = 'true';
    try {
      const result = credentials.disabled
        ? await api('session', 'POST', {})
        : await api('account/session', 'POST', { username: loginForm.elements.username.value.trim(), password: password.value });
      token = result.token;
      epoch++;
      await refresh();
      if (token) {
        auth.close();
        messages.account.textContent = '已进入个人中心。';
        if (launchersEnabled) refreshLauncherDevices().catch(showLauncherError);
      }
    } catch (error) {
      messages.login.textContent = error.message;
      if (token && !profile) clearSession(error.message);
    } finally {
      password.value = '';
      loginSubmit.disabled = false;
      delete loginSubmit.dataset.pending;
    }
  });

  byId('login_button').addEventListener('click', async () => {
    if (!signedIn()) { requestLogin(); return; }
    const own = epoch;
    try {
      await api('session', 'DELETE');
      if (own === epoch) clearSession('已退出个人中心。');
    } catch (error) {
      if (own === epoch) messages.account.textContent = error.message;
    }
  });
  byId('hero-login').addEventListener('click', requestLogin);
  byId('local-auth-close').addEventListener('click', () => auth.close());
  byId('local-refresh').addEventListener('click', () => refresh().catch(error => { messages.account.textContent = error.message; }));

  function showPassword(show) {
    password.type = show ? 'text' : 'password';
    passwordToggle.setAttribute('aria-pressed', String(show));
    passwordToggle.setAttribute('aria-label', show ? '隐藏密码' : '显示密码');
  }
  passwordToggle.addEventListener('click', () => showPassword(password.type === 'password'));
  auth.addEventListener('close', () => {
    dialogRevision++;
    password.value = '';
    showPassword(false);
  });

  function renderLauncherPanel() {
    launcherPanel.hidden = !launchersEnabled;
    byId('launcher-nav').hidden = !launchersEnabled;
    byId('launcher-pair').hidden = !pair;
    byId('launcher-confirm').textContent = signedIn() ? '确认授权' : '登录后确认';
    if (pair) {
      byId('launcher-pair-description').textContent = pairDetails.label + ' · 请核对启动器中的识别码 ' + pairDetails.code;
    }
  }

  function showLauncherError(error) {
    launcherMessage.textContent = error.message;
  }

  async function refreshLauncherDevices() {
    const own = epoch;
    const devices = await api('launcher/devices');
    if (own !== epoch) return;
    const list = byId('launcher-devices');
    const rows = document.createDocumentFragment();
    for (const device of devices) {
      const row = document.createElement('article');
      row.className = 'local-plan';
      const name = document.createElement('h3');
      name.textContent = device.label;
      const expiry = document.createElement('p');
      expiry.textContent = '有效至 ' + new Date(device.expires * 1000).toLocaleDateString('zh-CN');
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'button button-small button-outline';
      button.textContent = '撤销授权';
      button.setAttribute('aria-label', '撤销 ' + device.label + ' 的授权');
      button.addEventListener('click', async () => {
        if (!window.confirm('撤销 ' + device.label + ' 的下载授权？')) return;
        button.disabled = true;
        try {
          await api('launcher/devices/' + encodeURIComponent(device.id), 'DELETE');
          if (own !== epoch) return;
          await refreshLauncherDevices();
          if (own === epoch) {
            launcherMessage.textContent = '已撤销设备授权。';
            byId('launcher-download').focus();
          }
        } catch (error) {
          if (own === epoch) showLauncherError(error);
        } finally {
          button.disabled = false;
        }
      });
      row.append(name, expiry, button);
      rows.append(row);
    }
    list.replaceChildren(rows);
  }

  byId('launcher-confirm').addEventListener('click', async event => {
    if (!pair) return;
    if (!signedIn()) { requestLogin(); return; }
    const button = event.currentTarget;
    const own = epoch;
    button.disabled = true;
    try {
      await api('launcher/approve', 'POST', { pair });
      if (own !== epoch) return;
      pair = null;
      history.replaceState(null, '', '#launcher');
      renderLauncherPanel();
      launcherMessage.textContent = '设备已授权，可以返回启动器。';
      byId('launcher-download').focus();
      refreshLauncherDevices().catch(showLauncherError);
    } catch (error) {
      if (own === epoch) showLauncherError(error);
    } finally {
      button.disabled = false;
    }
  });

  byId('launcher-download').addEventListener('click', async event => {
    if (!signedIn()) { requestLogin(); return; }
    const button = event.currentTarget;
    const own = epoch;
    button.disabled = true;
    try {
      const grant = await api('launcher/download', 'POST', {});
      if (own !== epoch) return;
      const dest = new URL('https://' + grant.origin + grant.path);
      if (dest.host !== grant.origin || dest.pathname !== grant.path || !/^\/launchers\/rf4start-v[0-9.]+\.exe$/.test(dest.pathname)) {
        throw Error('下载地址无效。');
      }
      const form = document.createElement('form');
      form.method = 'POST';
      form.action = dest.href;
      form.hidden = true;
      const ticket = document.createElement('input');
      ticket.type = 'hidden';
      ticket.name = 'ticket';
      ticket.value = grant.ticket;
      form.append(ticket);
      document.body.append(form);
      form.submit();
      form.remove();
      launcherMessage.textContent = '已请求下载启动器。';
    } catch (error) {
      if (own === epoch) showLauncherError(error);
    } finally {
      button.disabled = false;
    }
  });

  async function restoreBrowserSession() {
    const own = epoch;
    const mode = await api('session');
    if (own !== epoch) return;
    launchersEnabled = Boolean(mode.launcherDownloads);
    cookieSession = Boolean(mode.browserSession);
    renderLauncherPanel();
    if (!launchersEnabled) return;
    if (pair) {
      launcherPanel.scrollIntoView();
      byId('launcher-confirm').focus({ preventScroll: true });
    }
    if (cookieSession) {
      await refresh();
      await refreshLauncherDevices();
    }
  }

  const navigation = [...byId('main_menu').querySelectorAll('a')];
  function updateNavigation() {
    const selected = navigation.find(link => link.hash === location.hash) || navigation[0];
    for (const link of navigation) link.removeAttribute('aria-current');
    selected.setAttribute('aria-current', 'page');
    byId('current-section').textContent = selected.textContent.trim();
  }
  window.addEventListener('hashchange', updateNavigation);
  window.setInterval(() => {
    if (profile && !document.hidden) refresh().catch(() => {});
  }, 30_000);
  renderProfile(null);
  updateNavigation();
  if (location.protocol === 'https:') restoreBrowserSession().catch(showLauncherError);
})();
