#!/usr/bin/env python3
"""把 9500 控制面板接进语言层：生成并注入 panel.html 的语言层 + 字典块。

做法（幂等）：
  panel.html 里有一对标记 <!--RF4-I18N-START--> / <!--RF4-I18N-END-->，
  本脚本把「引擎 + 按语言分组的字典 + 模板规则」重写在这对标记之间。
  标记不存在时，插到主 <script> 之前（一次性）。

为什么按语言分组：原来是「中文 → 英文」一张平表，加俄文时没法表达
「ru 缺这条就借 en、en 也缺就借 zh」。现在生成 MAPS = {en: {...}, ru: {...}}
再加一条 CHAIN（回退顺序），引擎按链取第一个有值的语言。

覆盖检查（不依赖脆弱的 JS 语法解析）：
  取 panel.html 里所有 CJK 词块（按标点/空白切分），排除 <style> 与注释区；
  每块都要能在「任意语言的字典值 + 规则模式」里找到，否则报缺译。
  真正的「页面渲染后还剩几个中文」由 tools/win_verify_9500.py 在浏览器里实测；
  本机没浏览器时可用 tools/check_panel_tr.py 做静态近似（纯 Python，不需要 node）。

用法（仓库根默认取本脚本所在 tools/ 的上级，不依赖当前工作目录）：
  python3 tools/gen_panel_i18n.py                    # 检查 + 写入
  python3 tools/gen_panel_i18n.py --check            # 只检查，不写文件
  python3 tools/gen_panel_i18n.py --repo /path/to/repo
  python3 tools/gen_panel_i18n.py --panel /path/to/panel.html
  python3 tools/gen_panel_i18n.py --lang ru          # 只校验某一门语言是否跟上
退出码：0 = 覆盖齐全；1 = 有缺译；2 = 结构问题（含找不到 panel.html）。
"""
import argparse
import json
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
# tools/ 的上一级就是仓库根；脚本在哪个体检目录里跑都成立，不硬编码任何盘符。
DEFAULT_REPO = os.path.dirname(HERE)

sys.path.insert(0, HERE)
from panel_en import EN_BY_ZH, RULES, RAW_CAPTURE_PATTERNS  # noqa: E402
from panel_fr import FR_BY_ZH, FR_RULES  # noqa: E402
from panel_ja import JA_BY_ZH, JA_RULES  # noqa: E402
from panel_ru import RU_BY_ZH, RU_RULES  # noqa: E402

# 语言注册：code → (字典, 规则)。新增语言 = 加一个模块 + 在这里加一行。
LANG_TABLES = {
    "en": (EN_BY_ZH, RULES),
    "ru": (RU_BY_ZH, RU_RULES),
    "ja": (JA_BY_ZH, JA_RULES),
    "fr": (FR_BY_ZH, FR_RULES),
}

# 回退链：每门语言一条，前面缺值往后借，最后一档是 zh 原文。
#
# 为什么不是一条线性 CHAIN：早期的 ["ja","ru","en","zh"] 让 ja 缺译时借到俄文，
# 但日文用户读不懂西里尔字母——那是把「没翻译」换成「看不懂的另一种外语」。
# 回退是「用户能看懂」的排序，不是切换控件里的展示顺序，所以按语言分别列。
LANG_CHAIN = {
    "en": ["en", "zh"],
    "ru": ["ru", "en", "zh"],
    "ja": ["ja", "en", "zh"],
    "fr": ["fr", "en", "zh"],
}

CJK_CLASS = "\u3000-\u303f\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff\uff00-\uffef"
CJK_RUN = re.compile(r"[%s]+" % "".join(
    c for c in [
        "\u4e00-\u9fff", "\u3400-\u4dbf", "\uf900-\ufaff",
        "\u3000-\u303f", "\uff00-\uffef",
    ]
))
START = "<!--RF4-I18N-START-->"
END = "<!--RF4-I18N-END-->"

ENGINE = r"""<script>window.RF4_LANG="zh";</script>
<script>
// 生成物：不要手改。源文件 tools/panel_en.py + tools/panel_ru.py，生成命令 tools/gen_panel_i18n.py。
// 口径：只翻「用户看得到的字」（文本节点 + title/placeholder/aria-label/alt）；
// 日志正文、玩家数据不在字典里，因而保留中文。zh 页不做任何替换。
// 回退链：每门语言一条（en→zh、ru→en→zh、ja→en→zh、fr→en→zh）。缺译不会露 key，也不会空白。
(function () {
  // CHAIN 是 lang → [自己, 兜底…, "zh"] 的表，不是线性顺序：
  // ja 缺译借 en 而不是 ru——日文用户读不懂西里尔字母。
  var CHAIN = __CHAIN__;
  var MAPS = __MAPS__;
  var RULES = __RULES__;
  var lang = Object.prototype.hasOwnProperty.call(CHAIN, window.RF4_LANG) ? window.RF4_LANG : "zh";
  if (lang === "zh") {
    window.__rf4Tr = function (s) { return s; };
    return;
  }
  // 当前语言的回退链（已含 zh 原文的最后兜底）。
  var use = CHAIN[lang];
  function pick(s) {
    for (var i = 0; i < use.length; i++) {
      var d = MAPS[use[i]];
      if (d && Object.prototype.hasOwnProperty.call(d, s)) { return d[s]; }
    }
    return undefined;
  }
  function pickRule(r) {
    var tpls = r[1];
    for (var i = 0; i < use.length; i++) {
      if (tpls[use[i]]) { return tpls[use[i]]; }
    }
    return null;
  }
  var compiled = RULES.map(function (r) { return [new RegExp(r[0]), pickRule(r), r[2]]; })
    .filter(function (r) { return !!r[1]; });
  var PUNCT = { "。": ".", "、": ", ", "，": ", ", "：": ": ", "；": "; ", "！": "!", "？": "?", "（": " (", "）": ")", "「": '"', "」": '"' };

  function fill(tpl, m) {
    return tpl.replace(/\{(\d+)\}/g, function (all, i) {
      var v = m[Number(i) + 1];
      return v === undefined ? all : v;
    });
  }
  var CJKRE = /[\u3000-\u303f\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff\uff00-\uffef]/;
  var KEYS_BY_LEN = {};
  for (var li = 0; li < use.length; li++) {
    var dd = MAPS[use[li]] || {};
    for (var kk in dd) {
      if (Object.prototype.hasOwnProperty.call(dd, kk) && !Object.prototype.hasOwnProperty.call(KEYS_BY_LEN, kk)) {
        KEYS_BY_LEN[kk] = dd[kk];
      }
    }
  }
  var KEYS = Object.keys(KEYS_BY_LEN).sort(function (a, b) { return b.length - a.length; });
  // 并列短语（「游戏逻辑」「登录与连接」）等整句里夹的 UI 片段：整条命中之后再补翻一遍，
  // 免得一句里残留中文。只对「已经被判为 UI 文案」的字符串生效，不碰日志正文与玩家数据。
  function polysh(s) {
    if (!CJKRE.test(s)) { return s; }
    for (var i = 0; i < KEYS.length; i++) {
      var k = KEYS[i];
      if (k.length > 1 && s.indexOf(k) >= 0) { s = s.split(k).join(KEYS_BY_LEN[k]); }
    }
    return s.split("」「").join(", ").split("「").join("").split("」").join("");
  }
  function tr(s) {
    if (!s) { return s; }
    var t = String(s), trimmed = t.trim();
    if (!trimmed) { return s; }
    var hit = pick(trimmed);
    if (hit !== undefined) {
      return polysh(t.replace(trimmed, function () { return hit; }));
    }
    for (var i = 0; i < compiled.length; i++) {
      var m = compiled[i][0].exec(trimmed);
      if (m) {
        var out = t.replace(trimmed, function () { return fill(compiled[i][1], m); });
        // r[2] = 捕获组是服务端原文：只翻前缀，正文逐字保留，不二次 polysh。
        return compiled[i][2] ? out : polysh(out);
      }
    }
    if (Object.prototype.hasOwnProperty.call(PUNCT, trimmed)) {
      return t.replace(trimmed, function () { return PUNCT[trimmed]; });
    }
    return s;
  }
  window.__rf4Tr = tr;

  var SKIP = { SCRIPT: 1, STYLE: 1, TEXTAREA: 1, CODE: 1, PRE: 1 };
  var ATTRS = ["title", "placeholder", "aria-label", "alt"];
  function walk(root) {
    if (!root || !document.createTreeWalker) { return; }
    var w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
      acceptNode: function (n) {
        if (!n.nodeValue || !n.nodeValue.trim()) { return NodeFilter.FILTER_REJECT; }
        var p = n.parentElement;
        if (!p || SKIP[p.tagName]) { return NodeFilter.FILTER_REJECT; }
        return NodeFilter.FILTER_ACCEPT;
      }
    });
    var nodes = [];
    while (w.nextNode()) { nodes.push(w.currentNode); }
    for (var i = 0; i < nodes.length; i++) {
      var next = tr(nodes[i].nodeValue);
      if (next !== nodes[i].nodeValue) { nodes[i].nodeValue = next; }
    }
    if (root.querySelectorAll) {
      var els = root.querySelectorAll("*");
      for (var j = 0; j < els.length; j++) {
        for (var a = 0; a < ATTRS.length; a++) {
          if (els[j].hasAttribute(ATTRS[a])) {
            var cur = els[j].getAttribute(ATTRS[a]), nx = tr(cur);
            if (nx !== cur) { els[j].setAttribute(ATTRS[a], nx); }
          }
        }
      }
    }
  }
  function kick() {
    walk(document.body);
    if (document.title) { document.title = tr(document.title); }
  }
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", kick);
  } else {
    kick();
  }
  if (typeof MutationObserver === "function") {
    var queued = false;
    var obs = new MutationObserver(function () {
      if (queued) { return; }
      queued = true;
      requestAnimationFrame(function () { queued = false; walk(document.body); });
    });
    obs.observe(document.body, { childList: true, subtree: true, characterData: true });
    window.__rf4PanelLangObserver = obs;
  }
})();
</script>"""


def masked(src):
    """去掉 <style>、HTML 注释区与「本脚本自己生成的字典块」（里面的中文不是页面文案）。

    最后一条不可省：注入块里的日文译文用汉字，而汉字本身就是 CJK 码位，
    不剥掉就会被当成「页面里还没被翻译的中文」，--check 在第二次运行时报一堆假 MISSING。
    俄文是西里尔字母，所以这个问题到加日文才暴露。
    """
    src = re.sub(re.escape(START) + r".*?" + re.escape(END), " ", src, flags=re.S)
    src = re.sub(r"<style>.*?</style>", " ", src, flags=re.S)
    src = re.sub(r"<!--.*?-->", " ", src, flags=re.S)
    src = re.sub(r"/\*.*?\*/", " ", src, flags=re.S)
    src = re.sub(r"(?m)//[^\n]*$", " ", src)
    return src


def corpus():
    parts = []
    for code, (mapping, rules) in LANG_TABLES.items():
        parts += list(mapping.keys()) + [p for p, _ in rules]
    blob = "\n".join(parts)
    runs = set()
    for m in CJK_RUN.finditer(blob):
        runs.add(m.group(0))
    return blob, runs


def rules_align():
    """各语言的规则必须与 panel_en.RULES 一一对齐：同一条中文正则、同样的列数。

    返回 (ok, 错误说明)。错位会让某条规则拿到别的语言的模板，是把数据翻错的静默 bug。
    """
    for code, (_, rules) in LANG_TABLES.items():
        if len(rules) != len(RULES):
            return False, "%s 规则数 %d != en %d" % (code, len(rules), len(RULES))
        for i, ((pa, _), (pb, _)) in enumerate(zip(rules, RULES)):
            if pa != pb:
                return False, "%s 第 %d 条规则正则与 en 不一致：%s" % (code, i, pa)
    return True, ""


def parse_args(argv):
    ap = argparse.ArgumentParser(
        description="把 9500 控制面板接进语言层：生成并注入 panel.html 的字典块（幂等）。")
    ap.add_argument("--repo", default=DEFAULT_REPO,
                    help="仓库根目录（默认：本脚本所在 tools/ 的上级）")
    ap.add_argument("--panel", default=None,
                    help="panel.html 路径（默认 <repo>/cmd/launcher/panel.html）")
    ap.add_argument("--check", action="store_true", help="只检查覆盖，不写文件")
    return ap.parse_args(argv)


def main():
    args = parse_args(sys.argv[1:])
    panel = args.panel or os.path.join(args.repo, "cmd", "launcher", "panel.html")
    if not os.path.isfile(panel):
        print("STRUCT: 找不到 panel.html：%s（用 --repo/--panel 指定仓库根）" % panel,
              file=sys.stderr)
        return 2
    ok, why = rules_align()
    if not ok:
        print("STRUCT: 规则对不齐：%s" % why, file=sys.stderr)
        return 2
    src = open(panel, encoding="utf-8").read()
    body = masked(src)
    blob, known = corpus()
    missing = []
    for m in CJK_RUN.finditer(body):
        run = m.group(0)
        if run in known or run in blob:
            continue
        # 单个汉字（如「的」）已经作为整条在字典里时不重复要求
        if len(run) == 1 and run in blob:
            continue
        if run not in missing:
            missing.append(run)

    total = sum(len(m) for m, _ in LANG_TABLES.values())
    print("dict entries: %d（%s）/ rules: %d" % (
        total, ", ".join("%s=%d" % (c, len(m)) for c, (m, _) in LANG_TABLES.items()), len(RULES)))
    print("uncovered CJK runs: %d" % len(missing))
    for m in missing:
        print("MISSING %s" % m)

    # 键集对齐：每门语言的字典键必须与 en 相同，缺键会在运行期回退（可接受），
    # 但多出来的键一定是笔误，直接拒绝。
    for code, (mapping, _) in LANG_TABLES.items():
        extra = sorted(set(mapping) - set(EN_BY_ZH))
        if extra:
            print("STRUCT: %s 多出 %d 个 en 里没有的键：%s" % (code, len(extra), extra[:5]),
                  file=sys.stderr)
            return 2

    maps = {code: mapping for code, (mapping, _) in LANG_TABLES.items()}
    rules = []
    for idx, (pat, _) in enumerate(RULES):
        tpls = {}
        for code, (_, lang_rules) in LANG_TABLES.items():
            tpls[code] = lang_rules[idx][1]
        rules.append([pat, tpls, 1 if pat in RAW_CAPTURE_PATTERNS else 0])

    data = ENGINE
    data = data.replace("__CHAIN__", json.dumps(LANG_CHAIN))
    data = data.replace("__MAPS__", json.dumps(maps, ensure_ascii=False, sort_keys=True, indent=2))
    rule_src = ",\n    ".join(
        "[%s, %s%s]" % (
            json.dumps(r[0], ensure_ascii=False),
            json.dumps(r[1], ensure_ascii=False, sort_keys=True),
            ", 1" if r[2] else "",
        )
        for r in rules
    )
    data = data.replace("__RULES__", "[\n    " + rule_src + "\n  ]")
    block = START + "\n" + data + "\n" + END

    if START in src and END in src:
        a = src.index(START)
        b = src.index(END) + len(END)
        new = src[:a] + block + src[b:]
    else:
        anchor = "<script>\nconst NAMES"
        if anchor not in src:
            print("STRUCT: 找不到注入点（主 <script>）", file=sys.stderr)
            return 2
        new = src.replace(anchor, block + "\n<script>\nconst NAMES", 1)

    for tag in ('<html lang="zh-CN">', '<nav id="lang-switch" class="lang-switch"></nav>',
                '<title>RF4 本地服务器</title>'):
        if tag not in new:
            print("STRUCT: panel.html 缺少静态接入点 %s" % tag, file=sys.stderr)
            return 2

    if missing:
        print("先补 tools/panel_en.py / tools/panel_ru.py 再生成（%d 条未覆盖）。" % len(missing))
        return 1
    if args.check:
        print("check ok（未写文件）：%s" % panel)
        return 0
    with open(panel, "w", encoding="utf-8", newline="\n") as f:
        f.write(new)
    print("wrote %s" % panel)
    return 0


if __name__ == "__main__":
    sys.exit(main())
