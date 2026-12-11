import { t } from '../i18n.js';
// 数值调整：所有可调数字按主题分组。开关类玩法在「玩法规则」页。
import { h, api, post, toast, errText, pageHead, pageTabs, work, ib, pblock, h2s, h3s, hint, note, kv, bullets, pill, section, callout, badge, btn, Form, savebar, replaceHash, render, confirmDialog, segmented, empty, icon, setCrumbTail, navigate } from '../core.js';
import { eventView } from './event-gifts.js';
import { luckyBagView } from './lucky-bags.js';
import { enhancementView } from './enhancement.js';
import { luckyJunctionView } from './lucky-junction.js';

// [key, 标签, 说明, 默认值, 类型, 单位, 最小, 最大]
const G = {
  bite: {
    title: t('admin.tuning.t1058'), desc: t('admin.tuning.times'),
    main: [
      ['bite_probability', t('admin.tuning.times_2'), t('admin.tuning.empty'), 1, 'float', '', 0, 1],
      ['bite_delay_scale', t('admin.tuning.t1062'), t('admin.tuning.t1063'), 1, 'float', t('admin.tuning.t1064')],
      ['bite_delay_max', t('admin.tuning.t1065'), t('admin.m3.t048'), 20, 'float', t('admin.tuning.sec')],
      ['bite_delay_lure_max', t('admin.tuning.t1068'), t('admin.m3.t053'), 6, 'float', t('admin.tuning.sec')],
      ['pace_good_min', t('admin.tuning.min'), t('admin.tuning.min_2'), 6, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_good_max', t('admin.tuning.max'), t('admin.tuning.max_2'), 60, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_bad_min', t('admin.tuning.min_3'), t('admin.tuning.min_4'), 20, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_bad_max', t('admin.tuning.max_3'), t('admin.tuning.max_4'), 60, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_lure_min', t('admin.tuning.min_5'), t('admin.m3.t061'), 1.5, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_lure_max', t('admin.tuning.max_5'), t('admin.tuning.max_6'), 6, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_lure_mid_min', t('admin.tuning.min_7'), t('admin.m3.t062'), 10, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_lure_mid_max', t('admin.tuning.max_7'), t('admin.tuning.max_8'), 60, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_lure_bad_min', t('admin.tuning.min_9'), t('admin.tuning.min_10'), 20, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_lure_bad_max', t('admin.tuning.max_9'), t('admin.tuning.max_10'), 60, 'float', t('admin.tuning.sec'), 0, 600],
    ],
    adv: [
      ['bite_delay_fixed', t('admin.tuning.time_2'), t('admin.tuning.time_3'), 0, 'float', t('admin.tuning.sec')],
      ['bite_empty_retry_scale', t('admin.tuning.t1104'), t('admin.tuning.none'), 1, 'float', t('admin.tuning.t1064')],
      ['bite_gate_pity_rounds', t('admin.tuning.empty_2'), t('admin.tuning.close'), 0, 'int', t('admin.tuning.t1109')],
      ['pace_score_good', t('admin.tuning.t1110'), t('admin.tuning.waters'), 0.75, 'float', '', 0, 1],
      ['pace_score_mid', t('admin.tuning.t1112'), t('admin.m3.t023'), 0.45, 'float', '', 0, 1],
      ['pace_mid_min', t('admin.tuning.min_11'), t('admin.tuning.min_12'), 10, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_mid_max', t('admin.tuning.max_11'), t('admin.tuning.max_12'), 60, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_factor_mid', t('admin.tuning.t1120'), t('admin.m3.t020'), 1.6, 'float', t('admin.tuning.t1064')],
      ['pace_factor_bad', t('admin.tuning.t1123'), t('admin.tuning.t1124'), 3, 'float', t('admin.tuning.t1064')],
      ['pace_prob_good', t('admin.tuning.t1126'), t('admin.tuning.t1127'), 1, 'float', '', 0, 1],
      ['pace_prob_mid', t('admin.tuning.t1128'), '', 0.5, 'float', '', 0, 1],
      ['pace_prob_bad', t('admin.tuning.t1129'), t('admin.tuning.min_13'), 0.12, 'float', '', 0, 1],
      ['pace_lure_prob_good', t('admin.tuning.t1131'), t('admin.tuning.sec_16'), 1, 'float', '', 0, 1],
      ['pace_lure_prob_mid', t('admin.tuning.t1133'), '', 0.5, 'float', '', 0, 1],
      ['pace_lure_prob_bad', t('admin.tuning.t1134'), t('admin.tuning.times_3'), 0.12, 'float', '', 0, 1],
      ['pace_marine_min', t('admin.tuning.min_14'), t('admin.tuning.min_15'), 3, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_marine_max', t('admin.tuning.max_13'), t('admin.tuning.max_14'), 30, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_groundbait_floor', t('admin.tuning.t1142'), t('admin.tuning.sec_19'), 3, 'float', t('admin.tuning.sec'), 0, 600],
      ['pace_groundbait_gain', t('admin.tuning.t1145'), t('admin.tuning.t1146'), 0.62, 'float', '', 0, 1],
      ['pace_groundbait_min_factor', t('admin.tuning.min_16'), t('admin.tuning.t1148'), 0.35, 'float', '', 0, 1],
    ],
  },
  bait: {
    title: t('admin.tuning.t1149'), desc: t('admin.tuning.rule'),
    main: [
      ['bait_pref_scale', t('admin.tuning.t1151'), t('admin.tuning.t1152'), 1, 'float', t('admin.tuning.t1064')],
      ['bait_pref_weight_shift', t('admin.tuning.t1154'), t('admin.tuning.t1155'), 1, 'float', t('admin.tuning.t1064')],
    ],
    adv: [
      ['bite_gate_lure_diet_min', t('admin.tuning.t1157'), t('admin.m3.t063'), 0.3, 'float', '', 0, 1],
      ['bite_gate_diet_min', t('admin.tuning.day'), t('admin.tuning.on_3'), 0.25, 'float', '', 0, 1],
      ['bite_gate_diet_floor', t('admin.tuning.t1161'), t('admin.tuning.t1162'), 0.05, 'float', '', 0, 1],
      ['bite_gate_layer_floor', t('admin.tuning.weight'), t('admin.m3.t036'), 0.01, 'float', '', 0, 1],
    ],
  },
  fish: {
    title: t('admin.tuning.t1165'), desc: t('admin.tuning.t1166'),
    main: [
      ['fish_weight_scale', t('admin.tuning.t1167'), t('admin.tuning.t1168'), 1, 'float', t('admin.tuning.t1064')],
      ['fight_power_scale', t('admin.tuning.t1170'), t('admin.tuning.t1171'), 1, 'float', t('admin.tuning.t1064')],
      ['fish_weight_cap', t('admin.tuning.t1173'), t('admin.tuning.max_15'), 0, 'bool'],
      ['float_bait_min_depth_cm', t('admin.tuning.float_min_depth'), t('admin.tuning.float_min_depth_help'), 40, 'int', t('admin.tuning.depth_cm'), 0, 10000],
      ['bottom_bait_min_depth_cm', t('admin.tuning.bottom_min_depth'), t('admin.tuning.bottom_min_depth_help'), 100, 'int', t('admin.tuning.depth_cm'), 0, 10000],
      ['marine_bait_min_depth_cm', t('admin.tuning.marine_min_depth'), t('admin.tuning.marine_min_depth_help'), 2000, 'int', t('admin.tuning.depth_cm'), 0, 100000],
    ],
    adv: [
      ['fish_pull_ln_slope', t('admin.tuning.t1175'), t('admin.tuning.official'), 0.35, 'float'],
      ['fish_pull_fallback_k', t('admin.tuning.fish_2'), t('admin.tuning.none_3'), 17.5, 'float', 'N/kg'],
      ['fish_initial_stamina_ratio', t('admin.tuning.fish_3'), t('admin.tuning.none_4'), 0.5628, 'float', '', 0, 1],
    ],
  },
  happy: {
    title: t('admin.rules.t839'), desc: t('admin.happy_hour.daily_description'),
    main: [
      ['happy_hour_daily_minutes', t('admin.happy_hour.daily_label'), t('admin.happy_hour.daily_help'), 60, 'int', t('admin.bait.min'), 1, 1440],
    ],
  },
  wear: {
    title: t('admin.tuning.t1181'), desc: t('admin.tuning.t1182'),
    main: [
      ['equipment_wear_pct', t('admin.tuning.equipment_wear_pct'), t('admin.tuning.equipment_wear_pct_help'), 100, 'float', '%', 0, 100],
      ['electric_locked_multiplier', t('admin.tuning.t1183'), t('admin.tuning.t1184'), 3, 'float', t('admin.tuning.t1064')],
      ['electric_motor_kg_per_power', t('admin.tuning.t1186'), t('admin.tuning.unit'), 1, 'float'],
    ],
    adv: [
      ['reel_slip_wear', t('admin.tuning.t1188'), t('admin.tuning.t1189'), 0.0001, 'float', '', 1e-12, 1],
      ['reel_slip_calibration_seconds', t('admin.tuning.t1190'), t('admin.tuning.t1191'), 41.7, 'float', t('admin.tuning.sec'), 0.01, 3600],
      ['reel_slip_deadband_ratio', t('admin.tuning.t1193'), t('admin.tuning.t1194'), 1.05, 'float', t('admin.tuning.t1064'), 1, 10],
      ['wear_stress_oil_per_s', t('admin.tuning.t1196'), t('admin.tuning.sec_22'), 0.0004, 'float', t('admin.tuning.sec_23'), 0, 0.01],
      ['wear_stress_gear_per_s', t('admin.tuning.t1199'), '', 0.0004, 'float', t('admin.tuning.sec_23'), 0, 0.01],
      ['wear_stress_bearing_per_s', t('admin.tuning.t1201'), '', 0.00012, 'float', t('admin.tuning.sec_23'), 0, 0.01],
      ['wear_stress_spool_per_s', t('admin.tuning.t1203'), '', 0.00012, 'float', t('admin.tuning.sec_23'), 0, 0.01],
      ['wear_stress_guides_per_s', t('admin.tuning.t1205'), '', 0.0004, 'float', t('admin.tuning.sec_23'), 0, 0.01],
      ['wear_stress_rodblank_per_s', t('admin.tuning.t1207'), '', 0.00003, 'float', t('admin.tuning.sec_23'), 0, 0.01],
      ['wear_leader_per_stress_sec', t('admin.tuning.t1209'), '', 0.00005, 'float', t('admin.tuning.sec_23'), 0, 0.01],
      ['reel_load_tick_seconds', t('admin.tuning.t1211'), t('admin.tuning.none_5'), 1.9, 'float', t('admin.tuning.sec'), 0.01, 600],
      ['reel_load_max_tick_seconds', t('admin.tuning.max_16'), t('admin.tuning.times_4'), 5, 'float', t('admin.tuning.sec'), 0.01, 600],
    ],
  },
  reward: {
    title: t('admin.tuning.exp'), desc: t('admin.tuning.exp_2'),
    main: [
      ['xp_gain', t('admin.tuning.exp_3'), t('admin.tuning.exp_4'), 1, 'float', t('admin.tuning.t1064')],
      ['fish_sell_price_multiplier', t('admin.tuning.sell_price'), t('admin.tuning.sell_price_help'), 2, 'float', t('admin.tuning.t1064'), 0.01, 100],
      ['release_xp_ratio', t('admin.tuning.exp_5'), t('admin.tuning.exp_6'), 0.5, 'float', '', 0, 1],
    ],
    groups: [
      [t('admin.tuning.t1224'), t('admin.tuning.times_5'), [
        ['card_drop_normal', t('admin.tuning.t1226'), t('admin.tuning.t1227'), 0.001, 'float', '', 0, 1],
        ['card_drop_star', t('admin.tuning.t1228'), '', 0.5, 'float', '', 0, 1],
        ['card_drop_blue', t('admin.tuning.t1229'), '', 0.8, 'float', '', 0, 1],
        ['card_drop_rare_scale', t('admin.tuning.t1230'), t('admin.tuning.t1231'), 0.25, 'float', '', 0, 1],
      ]],
      [t('admin.tuning.gift'), t('admin.tuning.gift_2'), [
        ['loot_box_enabled', t('admin.tuning.on_4'), '', 0, 'bool'],
        ['loot_box_chance', t('admin.tuning.gift_3'), t('admin.tuning.gift_4'), 0.05, 'float', '', 0, 1],
        ['loot_box_trophy_guarantee', t('admin.tuning.gift_5'), t('admin.tuning.t1238'), 1, 'bool'],
      ]],
      ['渔获奖励', '钓到奖杯鱼或蓝冠鱼时发放的货币奖励，随结算直接入账并邮件通知玩家；蓝冠鱼只发蓝冠档。单位为个（1 = 1 银币/1 金币）。', [
        ['trophy_reward_enabled', '开启渔获奖励', '', 1, 'bool'],
        ['trophy_reward_silver', '奖杯鱼奖励银币', '', 5000, 'int', '银币', 0],
        ['trophy_reward_gold', '奖杯鱼奖励金币', '', 5, 'int', '金币', 0],
        ['bluecrown_reward_silver', '蓝冠鱼奖励银币', '', 5000, 'int', '银币', 0],
        ['bluecrown_reward_gold', '蓝冠鱼奖励金币', '', 5, 'int', '金币', 0],
      ]],
    ],
  },
  chat: {
    title: t('admin.tuning.hint'), desc: t('admin.tuning.hint_2'),
    main: [
      ['fish_escape_taunt', t('admin.tuning.t1241'), t('admin.tuning.close_2'), 1, 'bool'],
      ['fish_hooked_chat', t('admin.tuning.hint_3'), t('admin.tuning.fish_4'), 0, 'bool'],
    ],
  },
};
// 与演示页一致的三个二级页签；每个页签下面按主题拼多个 .pblock
const CATS = [['gameplay', t('admin.tuning.t1245')], ['enhancement', t('admin.enhancement.title')], ['reward', t('admin.tuning.t1246')], ['lucky-bags', t('admin.tuning.lucky_bags')], ['lucky-junction', '老虎机抽奖'], ['event', t('admin.tuning.event')]];
const TAB_GROUPS = { gameplay: ['bite', 'bait', 'fish', 'wear', 'happy'], reward: ['reward', 'chat'], event: ['event'] };
const TAB_DESC = {
  gameplay: t('admin.happy_hour.gameplay_description'),
  reward: t('admin.tuning.exp_7'),
  'lucky-bags': t('admin.tuning.lucky_bags_help'),
  enhancement: t('admin.enhancement.shared'),
  'lucky-junction': '配置挪威海老虎机的货币和物品奖品。',
  event: t('admin.tuning.event_2'),
};
// 旧地址兼容：#tuning/bite 之类的老链接落到对应页签
const OLD_TAB = { bite: 'gameplay', bait: 'gameplay', fish: 'gameplay', wear: 'gameplay', chat: 'reward' };
const SKILL_GAIN_KEYS = [
  ['skill_gain_pct_1', t('admin.skills.float_fishing'), t('admin.tuning.t1252')],
  ['skill_gain_pct_2', t('admin.skills.spin_fishing'), t('admin.tuning.t1254')],
  ['skill_gain_pct_3', t('admin.skills.bottom_fishing'), t('admin.tuning.t1256')],
  ['skill_gain_pct_11', t('admin.tuning.sea_fishing_label'), t('admin.tuning.t1258')],
  ['skill_gain_pct_4', t('admin.skills.bait_harvesting'), t('admin.tuning.bait')],
  ['skill_gain_pct_5', t('admin.tuning.groundbait_label'), t('admin.tuning.t1262')],
  ['skill_gain_pct_6', t('admin.skills.cooking'), t('admin.tuning.t1264')],
  ['skill_gain_pct_8', t('admin.tuning.lure_crafting_label'), t('admin.tuning.t1266')],
];
const SKILL_GAIN_MODES = [['native', t('admin.tuning.t1267')], ['fixed100', t('admin.tuning.t1268')], ['custom', t('admin.tuning.t1269')]];
// 鱼获档位对熟练度增量的倍数。1..4 对应 grade 枚举；填 1 表示该档位不加成。
const SKILL_GRADE_KEYS = [
  ['skill_grade_mult_1', t('admin.tuning.t1270'), t('admin.tuning.t1271')],
  ['skill_grade_mult_2', t('admin.tuning.t1272'), t('admin.tuning.t1273')],
  ['skill_grade_mult_3', t('admin.tuning.t1274'), t('admin.tuning.t1275')],
  ['skill_grade_mult_4', t('admin.tuning.t1229'), t('admin.tuning.t1277')],
];
let CAT = 'gameplay';

function skillGainModeOf(tunables) {
  const saved = String(tunables.skill_gain_mode ?? '');
  if (SKILL_GAIN_MODES.some(([mode]) => mode === saved)) return saved;
  const values = SKILL_GAIN_KEYS.map(([key]) => Number(tunables[key] ?? 0) || 0);
  if (values.every((v) => v === 0)) return 'native';
  if (values.every((v) => v === 100)) return 'fixed100';
  return 'custom';
}

function skillGainSection(form, tunables, val, no = 90) {
  const mode = skillGainModeOf(tunables);
  const pick = async (next) => {
    if (next === mode) return;
    if (form.isDirty() && !(await confirmDialog({ title: t('admin.tuning.update'), desc: t('admin.tuning.switch'), confirm: t('admin.tuning.discard') }))) return;
    try {
      await post('/api/skill_gain_mode', { mode: next });
      toast(t('admin.tuning.skill'));
      render();
    } catch (e) { toast(errText(e), 'bad'); }
  };
  const buttons = h('div', { class: 'seg', role: 'radiogroup', 'aria-label': t('admin.tuning.skill_2') }, SKILL_GAIN_MODES.map(([key, label]) => h('button', {
    type: 'button', role: 'radio', 'aria-checked': String(key === mode), class: key === mode ? 'on' : '', onclick: () => pick(key),
  }, label)));
  const fields = mode === 'custom' ? h('div', { class: 'stack', style: { marginTop: '14px' } }, SKILL_GAIN_KEYS.map(([key, label, help]) =>
    form.row({ key, label, help, kind: 'float', min: 0, max: 100, unit: '%', def: 0 }, val(key, 0)))) : null;
  // 鱼获档位倍数作为本区块的第二段：它同样按「涨多少」调节熟练度，
  // 和上面的「涨不涨」是同一件事的两个维度，不另起一个区块。
  const gradeFields = SKILL_GRADE_KEYS.map(([key, label, help]) =>
    form.row({ key, label, help, kind: 'float', min: 0, max: 20, unit: t('admin.tuning.t1064'), def: 1 }, val(key, 1)));
  return pblock(no, t('admin.tuning.skill_3'), t('admin.m3.t008'),
    [h('div', { class: 'span-2', style: { gridColumn: '1 / -1' } }, buttons,
      h('p', { class: 'hint', style: { margin: '8px 0 0' }, text: t('admin.m3.t044') })),
    ...(fields ? [...fields.childNodes] : []),
    h('div', { class: 'span-2', style: { gridColumn: '1 / -1', marginTop: '14px', paddingTop: '12px', borderTop: '1px solid var(--line)' } },
      h('p', { style: { margin: '0 0 2px', fontWeight: '600' }, text: t('admin.tuning.t1287') }),
      h('p', { class: 'hint', style: { margin: '0 0 8px' }, text: t('admin.m3.t057') })),
    ...gradeFields], { id: 'pg-skill' });
}

export default async function tuning(params, scope) {
  if (params[0]) {
    const want = OLD_TAB[params[0]] || params[0];
    if (CATS.some(([k]) => k === want)) CAT = want;
  }
  const tunables = await api('/api/tunables');
  if (!scope.isCurrent()) return [];
  const val = (k, d) => (tunables[k] === undefined || tunables[k] === '' ? String(d) : tunables[k]);
  const form = new Form();
  let event;
  if (CAT === 'enhancement') event = await enhancementView();
  if (CAT === 'event') event = eventView(tunables);
  if (CAT === 'lucky-bags') event = await luckyBagView(tunables);
  if (CAT === 'lucky-junction') event = await luckyJunctionView();
  if (!scope.isCurrent()) return [];
  if (!event) savebar(form, {
    effect:t('admin.tuning.sec_32'),
    onSave: async (values) => {
      for (const [key, value] of Object.entries(values)) await post('/api/tunables', { key, value: String(value) });
      render();
    },
  });
  const isDirty = event ? event.isDirty : () => form.isDirty();
  scope.setLeaveGuard(isDirty);
  const spec = ([key, label, help, def, kind, unit, min, max]) => ({ key, label, help, def: kind === 'bool' ? String(def) : def, kind, unit, min, max });
  const rows = (list) => list.map((d) => form.row(spec(d), val(d[0], d[3])));

  // 饵效控速未开启时不渲染 pace_* 行：这些参数只在开关打开后才参与计算，
  // 关闭时全部走 legacy/中性通路。
  const paceOn = String(tunables.bite_pace_enabled ?? '0') === '1';
  const paceVisible = (d) => paceOn || !d[0].startsWith('pace_');
  let body;
  if (event) body = event.blocks;
  else {
    // 一个页签 = 若干主题，每个主题一个 01/02/03… 的 .pblock，页面才不会只有一屏
    const out = [];
    let no = 0;
    for (const key of TAB_GROUPS[CAT] || []) {
      const g = G[key];
      if (!g) continue;
      const advRows = (g.adv || []).filter(paceVisible);
      const mainKids = [
        ...rows(g.main.filter(paceVisible)),
        key === 'bite' && !paceOn
          ? h('p', { class: 'hint', style: { gridColumn: '1 / -1', margin: '4px 0 0' }, text: t('admin.m3.t007') })
          : null,
        advRows.length
          ? h('div', { class: 'advanced', style: { gridColumn: '1 / -1', marginTop: '6px' } },
            h('p', { class: 'hint', style: { margin: '0 0 2px' } }, t('admin.tuning.advanced'), h('small', { text: t('admin.tuning.advanced_count', { count: advRows.length }) })),
            h('div', { class: 'two gapped' }, ...rows(advRows)))
          : null,
      ].filter(Boolean);
      out.push(pblock(++no, g.title, g.desc, mainKids, { id: 'pg-' + key }));
      for (const [title, desc, list] of (g.groups || [])) {
        if (list[0][0] === 'loot_box_enabled' && t.fishing_lucky_bags) continue;
        out.push(pblock(++no, title, desc, rows(list), { id: 'pg-' + key + '-' + (out.length + 1) }));
      }
    }
    if (CAT === 'reward') out.push(skillGainSection(form, tunables, val, ++no));
    body = out;
  }
  const blocks = Array.isArray(body) ? body : [body];
  const tabsEl = pageTabs(CATS, CAT, async (k) => {
    if (k === CAT) return;
    if (event?.busy() || (isDirty() && !(await confirmDialog({ title: t('admin.tuning.update'), desc: t('admin.tuning.switch_3'), confirm: t('admin.tuning.discard') })))) {
      // pageTabs 在点击时先高亮目标；取消后仍应标记实际页签。
      queueMicrotask(() => tabsEl.querySelectorAll('a').forEach((a) => {
        if (a.hash === '#tuning/' + CAT) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
      }));
      return;
    }
    CAT = k; replaceHash('#tuning/' + k); render();
  });
  setCrumbTail((CATS.find(([k]) => k === CAT) || [])[1] || '');
  const anchors = blocks.filter((b) => b && b.classList && b.classList.contains('pblock')).map((b) => ({
    id: b.id,
    no: (b.querySelector('.pno') || {}).textContent || '',
    title: b.querySelector('.ptitle > b') ? b.querySelector('.ptitle > b').textContent : '',
    n: b.querySelectorAll(CAT === 'lucky-junction' ? 'tbody tr' : '.row').length,
  }));
  const aside = [
    ib(t('admin.tuning.t1296'), t('admin.tuning.t1297'),
      h('div', { class: 'pills', style: { flexDirection: 'column', alignItems: 'stretch', gap: '6px' } },
        ...anchors.map((a) => h('button', {
          class: 'pill', type: 'button',
          onclick: () => { const el = document.getElementById(a.id); if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' }); },
        }, h('b', { text: a.no }), h('span', {}, h('span', { text: a.title }), h('em', { style: { display: 'block', fontStyle: 'normal', fontSize: '12.4px', color: 'var(--muted)', marginTop: '2px' }, text: t('admin.tuning.setting_count', { count: a.n }) }))))),
      hint(t('admin.tuning.save'), { margin: '10px 0 0' })),
    ib(t('admin.tuning.desc'), null,
      kv([[t('admin.tuning.t1301'), CAT === 'lucky-junction' ? '挪威海' : t('admin.tuning.t1302')], [t('admin.tuning.update_3'), CAT === 'lucky-junction' ? '保存后生效' : t('admin.tuning.sec_33')], ...(CAT === 'event' ? [[t('admin.tuning.update_4'), t('admin.tuning.restart')]] : event ? [] : [[t('admin.tuning.t1307'), String(form.dirtyKeys().length)]]), [t('admin.tuning.tuning'), String(Object.keys(tunables).length)]]),
      h3s(t('admin.tuning.t1309')),
      h('div', { class: 'pills' }, h('a', { class: 'pill', href: '#hooks/fight', text: t('admin.tuning.tuning_2') }))),
  ];
  return [
    pageHead(t('admin.tuning.tuning_3'), TAB_DESC[CAT] || TAB_DESC.gameplay),
    tabsEl,
    work(blocks, aside),
  ];
}
