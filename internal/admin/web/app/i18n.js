// RF4 管理后台 · 轻量 i18n：字典 + 取文案 + 回退，不引任何依赖。
// 口径：zh 原文是「用户看得到的字」，其余语言按 key 对齐；缺值时按 FALLBACK 往前回退
// （各语言 → en → zh 原文），永远不空白、不露 key。
// 资源文件：locales/zh.json（原文）、locales/en.json、locales/ru.json、locales/ja.json、locales/fr.json（校验用），
// locales.data.js（生成物，浏览器加载用，源 tools/gen_admin_i18n.py）。
import { ZH, EN, RU, JA, FR, TEMPLATES } from './locales.data.js';

// 受支持语言，顺序即回退顺序（前面的缺值得往后借）。必须与 Go 侧 langSpecs 一致：
// internal/admin/lang_page.go 与 internal/admin/lang_page_test.go 会核对这张表。
export const LANGS = ['zh', 'en', 'ru', 'ja', 'fr'];

// 前端默认语言与未知取值的兜底，与 Go 侧 defaultLang 同值。
export const DEFAULT_LANG = 'zh';

export const LANG = LANGS.includes(window.__LANG__) ? window.__LANG__ : DEFAULT_LANG;

// 每种语言一份 key → 值。zh 是原文（值为中文），其余是译文。
const BY_LANG = { zh: ZH, en: EN, ru: RU, ja: JA, fr: FR };

// 各语言的回退链：自己 → 兜底语言 → zh 原文。
//
// 为什么不按 LANGS 顺序反推：那样 ja 会借到 ru（ja→ru→en→zh），
// 但日文用户读不懂西里尔字母，借俄文等于把「没翻译」换成「看不懂的另一种外语」。
// 回退链是「用户能看懂」的排序，不是语言在切换控件里的展示顺序，所以显式列出。
const FALLBACK = {
  zh: ['zh'],
  en: ['en', 'zh'],
  ru: ['ru', 'en', 'zh'],
  ja: ['ja', 'en', 'zh'],
  fr: ['fr', 'en', 'zh'],
};
const CHAIN = FALLBACK[LANG] || [LANG, 'zh'];

// 取某个 key 在当前语言下的值；沿回退链找不到返回 undefined。
function pick(key) {
  for (const l of CHAIN) {
    const d = BY_LANG[l];
    if (d && Object.prototype.hasOwnProperty.call(d, key)) {
      const v = d[key];
      if (v !== undefined && v !== null && String(v) !== '') return v;
    }
  }
  return undefined;
}

// zh 原文 → key（用于「源码里写的是中文」的既有页面按文本替换；同一原文取第一个有译文的 key）。
// 同一句中文可能对应多个 key（例如「总览」同时是导航项和页面标题）；
// 一个 key 缺译文时不该拖着别的 key 一起回退，所以存列表，取第一个「有译文」的 key。
const KEYS_BY_ZH = new Map();
for (const [k, v] of Object.entries(ZH)) {
  for (const key of [v, String(v).trim()]) {
    if (!key) continue;
    const list = KEYS_BY_ZH.get(key);
    if (list) { if (!list.includes(k)) list.push(k); } else KEYS_BY_ZH.set(key, [k]);
  }
}

// t('admin.shell.save') → 当前语言的值；缺值沿回退链借；全都没有 → key 本身（便于发现漏配）。
export function t(key, vars) {
  const v = pick(key);
  if (v === undefined || v === null) return key;
  return vars ? fill(v, vars) : v;
}
function fill(s, vars) {
  return String(s).replace(/\{(\w+)\}/g, (m, n) => (vars[n] === undefined ? m : String(vars[n])));
}

// 带插值的文案：zh 正则 → 各语言模板（en/ru）。整句匹配才替换，避免把数据（玩家名、日志正文）误翻。
// TEMPLATES 元素形如 [regex, en, ru, ja, fr]，按 LANGS 中 languages（除 zh 外）的顺序对齐。
const TEMPLATE_LANGS = LANGS.filter((l) => l !== 'zh');
const TEMPLATE_RULES = TEMPLATES.map((row) => {
  const [re, ...tpls] = row;
  const byLang = {};
  TEMPLATE_LANGS.forEach((l, i) => { byLang[l] = tpls[i]; });
  // 为当前语言挑一条：自己缺就沿回退链借。
  let tpl;
  for (const l of CHAIN) { if (l !== 'zh' && byLang[l]) { tpl = byLang[l]; break; } }
  return [new RegExp(re), tpl];
}).filter(([, tpl]) => !!tpl);

// 纯标点片段（模板里 "。" / "、" 单独成节点）：按目标语言标点输出，避免非中文页出现 CJK 标点
const PUNCT = { '。': '.', '、': ', ', '，': ', ', '：': ': ', '；': '; ', '！': '!', '？': '?',
  '（': ' (', '）': ')', '「': '"', '」': '"' };

const CJK_RE = /[\u3000-\u303f\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff\uff00-\uffef]/;

// 简体字形抽样集：用来区分「日文里的合法汉字」与「没翻译的简体原文」。
// 不是完整简繁映射，只收本仓库 UI 里真实会出现的字，宁漏不误伤——
// 误伤会把正确的日文判成残留，那比漏检更糟（见 SIMPLIFIED 的两处用法）。
export const SIMPLIFIED_RE = /[页设开这个们时后发经过说对问题还门车头长见觉边变单显线网关选编读据库储认证权录审签图鱼捞挂罗软键盘务员应态试验检传缓冲节纪录输]/;

// 「翻译后仍算残留」的判据按语言取：
// en/ru 用拉丁/西里尔字母，出现任何 CJK 都是残留；
// ja 本身写汉字，只能判简体字形。
export const RESIDUE_RE = LANG === 'ja' ? SIMPLIFIED_RE : CJK_RE;

// 是否处于「需要翻译」的语言（非 zh）。
const NEEDS_TR = LANG !== 'zh';

function leadTail(s) { return [s.match(/^\s*/)[0], s.match(/\s*$/)[0]]; }

// 单个「段」的翻译：整段命中字典 → 整段命中模板 → 纯标点。不做分段、不改数据。
function trPart(text, depth) {
  const s = String(text);
  const trimmed = s.trim();
  if (!trimmed) return null;
  const [lead, tail] = leadTail(s);
  const keys = KEYS_BY_ZH.get(trimmed) || [];
  for (const key of keys) {
    const v = pick(key);
    if (v !== undefined) return lead + v + tail;
  }
  for (const [re, tpl] of TEMPLATE_RULES) {
    const m = re.exec(trimmed);
    if (m) {
      // 捕获组里也可能是中文片段（「默认 1 倍」「吃 A 等 6 种」），深度 2 以内再翻一层。
      const vars = {};
      for (const [k, v] of Object.entries(m.groups || {})) {
        vars[k] = v === undefined ? '' : (depth < 3 ? (trPart(v, depth + 1) ?? v) : v);
      }
      return lead + fill(tpl, vars) + tail;
    }
  }
  if (Object.prototype.hasOwnProperty.call(PUNCT, trimmed)) return lead + PUNCT[trimmed] + tail;
  return null;
}

// 页面上很多整句是 JS 拼出来的：「说明 · 范围 0 – 1 · 默认 1」。
// 这种按 " · " 分段各翻一次再拼回去；分段翻译只作用于整段命中，所以玩家名、ID 不受影响。
export function tr(text) {
  if (!NEEDS_TR || !text) return text;
  const s = String(text);
  const trimmed = s.trim();
  if (!trimmed) return s;
  // 先按整句找（字典里的复合文案、整句模板都在这层），命中就结束；
  // 整句不认识再按 " · " 分段各翻一次拼回去。
  const whole = trPart(s, 0);
  // 整句命中了模板，但如果模板的贪婪捕获把 " · " 后面的段一起吞进去、结果里还留着未译文字，
  // 就退回分段翻译（典型：「范围 0 – 0.01 %/秒 · 默认 0.0004 %/秒」）。
  //
  // 这里的判据必须用 RESIDUE_RE 而不是 CJK_RE：日文译文本来就含汉字，
  // 用 CJK_RE 会把「已经翻好的日文整句」当成残留，拆回去逐段翻，反而漏出中文原文
  // （admin.shell.server_3 就是这样被打回「本地管理后台 · 数据来自…」的）。
  if (whole !== null && !(RESIDUE_RE.test(whole) && whole.includes(' · '))) return whole;
  if (trimmed.includes(' · ')) {
    const [lead, tail] = leadTail(s);
    return lead + trimmed.split(' · ').map((p) => trPart(p, 0) ?? p).join(' · ') + tail;
  }
  return s;
}

const ATTRS = ['title', 'placeholder', 'aria-label', 'alt'];
const SKIP = new Set(['SCRIPT', 'STYLE', 'TEXTAREA', 'CODE', 'PRE']);

// translateDom：把一棵子树上「用户看得见的字」换成当前语言。
// 只对整段文本做字典命中，幂等（第二次跑已译文本不再命中中文）。
export function translateDom(root) {
  if (!NEEDS_TR || !root) return;
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      if (!node.nodeValue || !node.nodeValue.trim()) return NodeFilter.FILTER_REJECT;
      const p = node.parentElement;
      if (!p || SKIP.has(p.tagName)) return NodeFilter.FILTER_REJECT;
      return NodeFilter.FILTER_ACCEPT;
    },
  });
  const nodes = [];
  while (walker.nextNode()) nodes.push(walker.currentNode);
  for (const n of nodes) {
    const next = tr(n.nodeValue);
    if (next !== n.nodeValue) n.nodeValue = next;
  }
  for (const el of root.querySelectorAll ? root.querySelectorAll('*') : []) {
    for (const a of ATTRS) {
      if (el.hasAttribute(a)) {
        const v = el.getAttribute(a);
        const next = tr(v);
        if (next !== v) el.setAttribute(a, next);
      }
    }
  }
}

// 动态内容（日志行、提示、弹窗）插入后也要翻；用一个节流的 observer 兜住。
let started = false;
export function startLangObserver() {
  if (started || !NEEDS_TR || typeof MutationObserver !== 'function') return;
  started = true;
  let queued = false;
  const obs = new MutationObserver(() => {
    if (queued) return;
    queued = true;
    requestAnimationFrame(() => { queued = false; translateDom(document.body); });
  });
  obs.observe(document.body, { childList: true, subtree: true, characterData: true });
  window.__rf4LangObserver = obs;
}
