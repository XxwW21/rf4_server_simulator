import { t } from '../i18n.js';
import { h, api, pageHead, work, ib, h2s, hint, note, kv, bullets, pill, empty, btn, errText } from '../core.js';
import { markdownHTML, ABOUT_REPO } from '../markdown.js';

function docPage(title, desc, path, emptyText, actions) {
  return async () => {
    let body;
    try {
      const d = await api(path);
      body = d.content ? h('div', { class: 'md', html: markdownHTML(d.content) }) : empty(emptyText);
    } catch (e) {
      body = empty(t('admin.docs.fail'), errText(e) + t('admin.docs.runtime'));
    }
    const aside = [
      ib(t('admin.docs.t377'), null, bullets([
        t('admin.docs.t378'),
        t('admin.docs.t379'),
        t('admin.docs.edit'),
      ])),
      ib(t('admin.docs.t381'), null, h('div', { class: 'pills' },
        h('a', { class: 'pill', href: '#about', text: t('admin.docs.about') }),
        h('a', { class: 'pill', href: '#release', text: t('admin.docs.version') }),
        h('a', { class: 'pill', href: '#audit', text: t('admin.docs.audit') }))),
    ];
    const inner = [h('div', { class: 'md-wrap' }, body)];
    if (actions) inner.push(h('div', { style: { marginTop: '18px' } }, actions));
    return [pageHead(title, desc), work(inner, aside)];
  };
}

export const changelog = docPage(t('admin.docs.update'), t('admin.docs.version_2'), '/api/release-notes', t('admin.docs.none'));
export const about = docPage(t('admin.docs.about_2'), t('admin.docs.server'), '/api/about', t('admin.docs.none_2'),
  h('a', { class: 'btn', href: ABOUT_REPO, target: '_blank', rel: 'noreferrer', text: t('admin.docs.view') }));
