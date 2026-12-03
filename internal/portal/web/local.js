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
    member: byId('local-member-message'),
    login: byId('local-auth-message'),
  };
  const formatMoney = new Intl.NumberFormat('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  const formatInteger = new Intl.NumberFormat('zh-CN');
  const formatTime = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
  const regions = { CN: '中国', RU: '俄罗斯', EU: '欧洲', US: '美国' };
  const orders = new Map();
  const missing = '—';
  const money = value => Number.isSafeInteger(value) ? formatMoney.format(value / 100) : missing;
  const integer = value => Number.isSafeInteger(value) ? formatInteger.format(value) : missing;
  let token = '';
  let profile = null;
  let busy = false;
  let epoch = 0;
  let dialogRevision = 0;
  let refreshRequest = null;

  // An unconfirmed order belongs to the character, so a new session can recover its receipt.
  function pendingOrder() {
    const uid = profile?.userId;
    if (!uid) return null;
    if (!orders.has(uid)) {
      try { orders.set(uid, JSON.parse(sessionStorage.getItem('portal.order.' + uid))); } catch {}
    }
    return orders.get(uid);
  }

  function setOrder(order) {
    const uid = profile.userId;
    const key = 'portal.order.' + uid;
    orders.set(uid, order);
    try {
      if (order) sessionStorage.setItem(key, JSON.stringify(order));
      else sessionStorage.removeItem(key);
    } catch {}
  }

  function clearSession(message) {
    token = '';
    epoch++;
    busy = false;
    refreshRequest = null;
    renderProfile(null);
    messages.account.textContent = message;
    messages.member.textContent = '';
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
    if (response.status === 401 && own === epoch && token) {
      const message = '会话已过期，请重新进入个人中心。';
      clearSession(message);
      throw Error(message);
    }
    if (!response.ok) {
      const body = await response.json().catch(() => ({}));
      const error = Error(body.error || '请求失败，请稍后重试。');
      error.status = response.status;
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
    byId('local-member-login').hidden = signedIn;
    byId('login_button').textContent = signedIn ? '退出' : '进入个人中心';
    byId('session-status').textContent = signedIn ? '账户已连接' : '未登录';
    byId('session-status').dataset.active = String(signedIn);
    byId('overview-updated').textContent = signedIn ? '已更新 ' + formatTime.format(new Date()) : '登录后同步游戏资料';
    byId('local-refresh').disabled = !signedIn || busy;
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
    if (!signedIn) byId('local-plans').replaceChildren();
  }

  function renderPlans(state) {
    const pending = pendingOrder();
    const list = byId('local-plans');
    const focusedPlan = list.contains(document.activeElement) ? document.activeElement.dataset.plan : undefined;
    const cards = document.createDocumentFragment();
    let nextFocus;
    for (const plan of state.plans) {
      const card = document.createElement('article');
      card.className = 'local-plan';
      const title = document.createElement('h3');
      title.textContent = plan.name;
      const price = document.createElement('p');
      price.textContent = money(plan.priceGold) + ' 金币';
      const button = document.createElement('button');
      button.className = 'button button-small button-primary';
      button.dataset.plan = plan.id;
      const retry = pending?.planID === plan.id;
      const short = state.balance.gold < plan.priceGold;
      button.textContent = retry ? '确认原单回执' : state.membership.permanent ? '已有永久会员' : short ? '金币不足' : state.membership.active ? '购买并续期' : '购买会员';
      button.disabled = busy || (!retry && (Boolean(pending) || state.membership.permanent || short));
      if (focusedPlan === plan.id && !button.disabled) nextFocus = button;
      button.addEventListener('click', () => buy(plan.id, state));
      card.append(title, price, button);
      cards.append(card);
    }
    list.replaceChildren(cards);
    nextFocus?.focus({ preventScroll: true });
  }

  async function refresh() {
    if (!token) return;
    if (refreshRequest) return refreshRequest.promise;
    const request = { epoch };
    refreshRequest = request;
    request.promise = Promise.all([api('profile'), api('membership')]).then(([player, member]) => {
      if (request.epoch !== epoch || request !== refreshRequest) return;
      renderProfile(player);
      renderPlans(member);
      return member;
    }).finally(() => {
      if (refreshRequest === request) refreshRequest = null;
    });
    return request.promise;
  }

  async function buy(planID, state) {
    if (!token) { requestLogin(); return; }
    if (busy) return;
    const own = epoch;
    const order = pendingOrder() || { planID, requestID: crypto.randomUUID() };
    if (order.planID !== planID) return;
    setOrder(order);
    busy = true;
    refreshRequest = null;
    byId('local-refresh').disabled = true;
    renderPlans(state);
    messages.member.textContent = '正在确认购买…';
    try {
      const result = await api('membership/purchase', 'POST', order);
      if (own !== epoch) return;
      setOrder(null);
      state = result;
      renderProfile({
        ...profile,
        premium: result.membership.active,
        premiumUntil: result.membership.expiresAt ? result.membership.expiresAt * 1000 : null,
        goldMinor: result.balance.gold,
        silverMinor: result.balance.silver,
      });
      try {
        state = await refresh() || result;
        if (own === epoch) messages.member.textContent = result.purchase?.replayed
          ? '购买已处理，未重复扣款。' : '购买成功，游戏内会员状态将自动刷新。';
      } catch {
        if (own === epoch) messages.member.textContent = '购买已保存，账户刷新暂不可用。';
      }
    } catch (error) {
      if (own !== epoch) return;
      if (error.status === 400) setOrder(null);
      messages.member.textContent = error.message + (pendingOrder() ? ' 请确认原单回执。' : '');
      try { state = await api('membership'); } catch {}
    } finally {
      if (own === epoch) {
        busy = false;
        byId('local-refresh').disabled = false;
        renderPlans(state);
      }
    }
  }

  async function requestLogin() {
    if (token || auth.open || loginSubmit.dataset.pending) return;
    const own = ++dialogRevision;
    loginSubmit.disabled = true;
    credentials.hidden = credentials.disabled = true;
    messages.login.textContent = '';
    auth.showModal();
    try {
      const mode = await api('session');
      if (own !== dialogRevision || !auth.open) return;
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
        messages.member.textContent = pendingOrder() ? '上一次购买尚未确认，请查询原单回执。' : '';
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
    if (!token) { requestLogin(); return; }
    const own = epoch;
    try {
      await api('session', 'DELETE');
      if (own === epoch) clearSession('已退出个人中心。');
    } catch (error) {
      if (own === epoch) messages.account.textContent = error.message;
    }
  });
  byId('hero-login').addEventListener('click', requestLogin);
  byId('local-member-login').addEventListener('click', requestLogin);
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

  const navigation = [...byId('main_menu').querySelectorAll('a')];
  function updateNavigation() {
    const selected = navigation.find(link => link.hash === location.hash) || navigation[0];
    for (const link of navigation) link.removeAttribute('aria-current');
    selected.setAttribute('aria-current', 'page');
    byId('current-section').textContent = selected.textContent.trim();
  }
  window.addEventListener('hashchange', updateNavigation);
  window.setInterval(() => {
    if (profile && !busy && !document.hidden) refresh().catch(() => {});
  }, 30_000);
  renderProfile(null);
  updateNavigation();
})();
