import { h, apiList, post, pageHead, hint, errText, btn, setCrumbTail } from '../core.js';

const url = '/api/game-store/prices';

export default function gameStorePrices(scope) {
  setCrumbTail('金币与会员价格');
  const body = h('div');
  const status = h('p', { role: 'status', 'aria-live': 'polite' }, '读取价格中…');
  function priceRow(product) {
    const original = () => String(product.priceMinor / 100);
    const input = h('input', {
      type: 'text', inputmode: 'decimal', value: original(), 'aria-label': product.name + '售价',
    });
    const save = btn('保存', async () => {
      const price = input.value.trim();
      if (!/^\d+(?:\.\d{1,2})?$/.test(price) || Number(price) > 1000000) {
        status.textContent = '售价范围为 0 至 1,000,000，最多两位小数。';
        return;
      }
      const priceMinor = Math.round(Number(price) * 100);
      save.disabled = true;
      input.disabled = true;
      try {
        await post(url, { sku: product.sku, priceMinor });
        product.priceMinor = priceMinor;
        input.value = original();
        status.textContent = product.name + (priceMinor ? '售价已保存。' : '已下架。');
      } catch (error) {
        status.textContent = errText(error);
      } finally {
        save.disabled = false;
        input.disabled = false;
      }
    });
    return h('tr', {}, h('td', {}, product.name), h('td', {}, product.currency),
      h('td', {}, input), h('td', {}, save));
  }
  apiList(url).then(products => {
    if (!scope.isCurrent()) return;
    body.replaceChildren(h('div', { class: 'tbl' }, h('table', {},
      h('thead', {}, h('tr', {}, ['商品', '支付货币', '售价', '操作'].map(title => h('th', {}, title)))),
      h('tbody', {}, products.map(priceRow)))));
    status.textContent = '';
  }).catch(error => { status.textContent = errText(error); });
  return [
    pageHead('金币与会员价格', '设置个人资料页游戏商店的商品售价。'),
    h('p', {}, h('a', { href: '#shop' }, '返回商店与库存')),
    hint('价格填写游戏币数量，填 0 下架。任意币数填写每枚金币的银币售价。'),
    status, body,
  ];
}
