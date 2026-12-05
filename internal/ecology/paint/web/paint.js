import { t, tr } from '../app/i18n.js';
// 鱼群画笔编辑器：以鱼为中心，在纸地图上涂 8m 细格设置出鱼分布。
// 每条鱼三种模式：global 全域 / deep 深水 / area 区域涂色。
// 只有基础权重/格权重固定上限 199（2026-12-02 拍板），输入框直接填数、不再用滑条。
// 热点倍率无固定上限，但已有热点区时动态封顶：非热点格折算后不得低于 1
// （2026-12-03 拍板）；热点权重 = 基础权重 × 生效倍率，只读展示。
// 坐标换算与 zones.js 同源：图像像素 = (世界-原点)*scale+offset，Z 轴翻转。
import { h, api, post, toast, errText, btn, svg, callout, badge, segmented, tabs, dialog, webURL } from '../app/core.js';

// 离开守卫/页面清理的注册方式在两版 core 不同：
//   - 官方 v0.1.12：由 render() 的 scope 提供 scope.setLeaveGuard / scope.setPageCleanup（不是顶层导出）；
//   - 1.11 分支：core.js 顶层导出 setLeaveGuard / setPageCleanup。
// 静态 import 顶层名字会在 v0.1.12 触发 "does not provide an export named" 使整个模块加载失败，
// 所以这里改为动态解析：优先用调用方传入的 scope，缺省时再动态探测顶层导出（兼容 1.11）。
let _coreHooks = null;
async function coreHooks(scope) {
  if (scope && (scope.setLeaveGuard || scope.setPageCleanup)) {
    return {
      setLeaveGuard: scope.setLeaveGuard || (() => {}),
      setPageCleanup: scope.setPageCleanup || (() => {}),
    };
  }
  if (!_coreHooks) {
    const core = await import('../app/core.js');
    _coreHooks = {
      setLeaveGuard: core.setLeaveGuard || (() => {}),
      setPageCleanup: core.setPageCleanup || (() => {}),
    };
  }
  return _coreHooks;
}

const CELL = 8;             // 8 米细格
// 格坐标绝对护栏（±8192 格 = ±65536 米），与后端 store.FishCellAbsMax 一致。
// 纸地图原点可为负（如 Kirzah River -500,-500），大图跨度可达 3000 米，
// 所以不能用 fish_active_zone_span（0..127）当地图边界来过滤涂色格。
const CELL_ABS_MAX = 8192;
const SIZE = 2048;
const PALETTE = ['#ff6b6b', '#ff9f43', '#ffd93d', '#6bcB77', '#4d96ff', '#9b59b6', '#00d2d3', '#f368e0', '#a3e635', '#fd7e14', '#20c997', '#e83e8c'];
const PALETTE_LABEL = [t('admin.ecology.text_000'), t('admin.ecology.text_001'), t('admin.ecology.text_002'), t('admin.ecology.text_003'), t('admin.ecology.text_004'), t('admin.ecology.text_005'), t('admin.ecology.text_006'), t('admin.ecology.text_007'), t('admin.ecology.text_008'), t('admin.ecology.text_009'), t('admin.ecology.text_010'), t('admin.ecology.text_011')];
const MODE_NAME = { global: t('admin.ecology.text_012'), deep: t('admin.ecology.text_013'), area: t('admin.ecology.text_014') };
// 水域标记：固定四种颜色；alpha 通道 = 水深（0~255，1 单位 = 1 米）。
const WATER = [
  { key: 'river', label: t('admin.ecology.text_015'), color: '#34c759' },
  { key: 'sea', label: t('admin.ecology.text_016'), color: '#3f7bff' },
  { key: 'pond', label: t('admin.ecology.text_017'), color: '#9b6b3f' },
  { key: 'dead', label: t('admin.ecology.text_018'), color: '#e3c53f' },
  { key: 'erase', label: t('admin.ecology.text_019'), color: '#888888' },
];
const WATER_COLOR = Object.fromEntries(WATER.map((w) => [w.key, w.color]));
// 鱼群与水域共用同一套画笔大小；0 = 单格，适合描窄河沟或逐格微调。
const RADII = [0, 4, 8, 16, 24, 40, 80, 160];
// 模块级：切换「鱼群画笔 / 水域画笔」页时保留上次选中的画笔大小。
let LAST_RADIUS = 8;
const SVG = {
  brush: '<path d="M18.4 2.6a2 2 0 0 1 3 3L12 15l-4-4Z"/><path d="M7 14c-2 0-3.5 1.5-3.5 3.5 0 1.4-.5 2.5-1.5 3 3 .5 7-1 7-4.5"/>',
  erase: '<path d="M3 15l6-6 6 6-3 3H6zM9 9l6-6 6 6-6 6"/>',
  pan: '<path d="M18 11V6a2 2 0 0 0-4 0v5M14 10V4a2 2 0 0 0-4 0v6M10 10.5V6a2 2 0 0 0-4 0v8"/>',
  hotspot: '<path d="M12 2s6 7 6 11a6 6 0 0 1-12 0c0-4 6-11 6-11z"/><path d="M12 8v8M8 12h8"/>',
  pin: '<path d="M12 21s7-6.2 7-12a7 7 0 1 0-14 0c0 5.8 7 12 7 12z"/><circle cx="12" cy="9" r="2.5"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  minus: '<path d="M5 12h14"/>',
  fit: '<path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5"/>',
  trash: '<path d="M3 6h18M8 6V4h8v2M6 6l1 14h10l1-14"/>',
  eye: '<path d="M1 12s4-7 11-7 11 7 11 7-4 7-11 7S1 12 1 12z"/><circle cx="12" cy="12" r="3"/>',
  inspect: '<circle cx="10.5" cy="10.5" r="6.5"/><path d="M15.5 15.5 21 21M10.5 7.5v6M7.5 10.5h6"/>',
  // 查询/点击工具（工具名 select）：toolBtn('select') 用 SVG['select'] 取图标，键名必须与工具名一致，
  // 否则 svg(undefined) 画出空按钮（此前键名叫 cursor，导致第一个按钮只剩纯色方块）。
  // 实心箭头：svg() 统一 fill=none，这里显式 fill，保证小尺寸下清晰可见。
  select: '<path d="M4.5 2.5 4.5 19.5 9.1 15.1 12.4 21.6 15.4 20.2 12.1 13.9 18.5 13.9Z" fill="currentColor" stroke="currentColor" stroke-width="1.6"/>',
  cursor: '<path d="M4.5 2.5 4.5 19.5 9.1 15.1 12.4 21.6 15.4 20.2 12.1 13.9 18.5 13.9Z" fill="currentColor" stroke="currentColor" stroke-width="1.6"/>',
  close: '<path d="M6 6l12 12M18 6 6 18"/>',
  water: '<path d="M12 2s6 7 6 11a6 6 0 0 1-12 0c0-4 6-11 6-11z"/>',
  // 活动区＝一条描边的鱼；热点区＝两条重叠的描边的鱼。与工具栏其它图标同尺寸。
  fishSingle: '<path d="M6.6 12c1.2-3.3 4.3-5.5 7.5-5.5 3.4 0 5.9 2.4 6.9 5.5-1 3.1-3.5 5.5-6.9 5.5-3.2 0-6.3-2.2-7.5-5.5Z"/><path d="M17.4 10.9v.02"/><path d="M6.6 12 3 9v6l3.6-3Z"/>',
  fishDouble: '<g transform="translate(-2.2,2.2)"><path d="M6.6 12c1.2-3.3 4.3-5.5 7.5-5.5 3.4 0 5.9 2.4 6.9 5.5-1 3.1-3.5 5.5-6.9 5.5-3.2 0-6.3-2.2-7.5-5.5Z"/><path d="M6.6 12 3 9v6l3.6-3Z"/></g><g transform="translate(2,-2.2)"><path d="M6.6 12c1.2-3.3 4.3-5.5 7.5-5.5 3.4 0 5.9 2.4 6.9 5.5-1 3.1-3.5 5.5-6.9 5.5-3.2 0-6.3-2.2-7.5-5.5Z"/><path d="M6.6 12 3 9v6l3.6-3Z"/></g>',
  bait: '<path d="M12 3c3 4 5.5 7.4 5.5 10a5.5 5.5 0 0 1-11 0C6.5 10.4 9 7 12 3Z"/><path d="M10 14.3c.6.9 1.7 1.3 2.7 1.1"/>',
};

// 稳定配色：鱼 key 哈希到调色板，保证每种鱼颜色始终一致
function autoColor(key) {
  let hash = 0;
  for (let i = 0; i < key.length; i++) hash = (hash * 31 + key.charCodeAt(i)) >>> 0;
  return PALETTE[hash % PALETTE.length];
}
const hexToRgb = (hex) => { const n = parseInt((hex || '#888').slice(1), 16); return [(n >> 16) & 255, (n >> 8) & 255, n & 255]; };
// 基础权重上限固定 199（画笔页输入框口径）；热点倍率按冷格≥1动态封顶，预设只决定新配置初值。
const W_MAX = 199;
const clampW = (w) => Math.max(1, Math.min(W_MAX, Math.round(Number(w) || 1)));
// fish_active_boost.source 的默认导入前缀；无热点区时对默认分档显示倍率 1，
// 后台手改过（source 不是默认前缀）的值照常显示、照常参与热点权重计算。
const AUTO_BOOST_SOURCE = 'fish_config_all';
// alpha 从 21 起，到上限时 150；不同地图上限不同但视觉刻度一致。
const alphaOf = (w) => Math.round(21 + (clampW(w) - 1) / Math.max(1, W_MAX - 1) * 129);
const r2n = (v) => Math.round((Number(v) || 0) * 100) / 100;
// 与后端 baitfirst.ClusterMaxBoost 同一口径：保证冷格折算后权重 >=1 的最大倍率。
// needCold 先向上取两位，倍率再向下取两位，避免浮点误差把冷格压到 1 以下。
function hotspotCap(total, hotSum, minCold) {
  if (!(total > 0) || !(hotSum > 0) || !(hotSum < total) || !(minCold > 0)) return Infinity;
  const needCold = Math.ceil((1 / minCold) * 100) / 100;
  const cap = Math.floor(((total - needCold * (total - hotSum)) / hotSum) * 100 + 1e-6) / 100;
  return Math.max(1, cap);
}

export async function paintEditor({ area, roster, mode = 'fish', view, scope }) {
  const { setLeaveGuard, setPageCleanup } = await coreHooks(scope);
  const loc = area.loc;
  // 生态编辑器：活动区 / 热点区 / 水域 三种工作视图。
  // 旧入口 mode='water' 仍落到水域；paint/fish 落到活动区。view 可显式指定。
  const initialView = view === 'water' || view === 'hotspot' || view === 'activity'
    ? view : (mode === 'water' ? 'water' : 'activity');
  const kind = area.map_kind || 'none';
  const cal = area.calibration && area.calibration.paper ? area.calibration : null;
  const canDraw = kind === 'grid' && !!cal && !!area.texture;
  const P = cal ? cal.paper : null;
  const fishName = new Map((roster || []).map((f) => [f.fish_key, f.name_zh || f.fish_key]));
  // 预设初值表由后台的修复权重表下发（reload 时填入），不再取 roster 的 base_weight。
  const fishPresetW = new Map();

  // cfg: fish_key -> { mode, weight, color, deep_min_m, cells: Map<"gx,gz",weight>,
  //                    zoneCells: Set<"gx,gz">, points: Set<"gx,gz"> }
  // 生态化口径：热点区（原活跃区）唯一来源是手涂格 zoneCells，不再有自动方块、
  // 3 天重掷、随机/固定/混合模式；固定点位退化为每条鱼自身的视觉证据标记。
  const S = {
    cfg: new Map(), sel: new Set(), active: null, dirty: false,
    // 每条鱼的热点倍率真源（fish_active_boost），用于涂热点/改倍率时即时算下限。
    boosts: {}, lastFloorToast: -Infinity,
    showZones: true,
    // ecoView: 'activity' 活动区 / 'hotspot' 热点区 / 'water' 水域；顶部工具栏切换。
    // brushScope 仍表示鱼群画笔当前作用对象，活动区视图=activity、热点区视图=hotspot。
    ecoView: initialView,
    brushScope: initialView === 'hotspot' ? 'hotspot' : 'activity',
    water: new Map(), waterKind: 'river', waterDepth: 20, waterDirty: false, waterVisible: false,
    mode: initialView === 'water' ? 'water' : 'fish', tool: 'select', radius: LAST_RADIUS, erase: false,
    view: { tx: 0, ty: 0, k: 1 }, fitted: false, imgOk: false,
    stroke: null, filter: '', pointListOpen: false, hoverPoint: null,
    // 右侧栏页签：鱼种 / 鱼饵。鱼饵页筛选后可拖到地图或点选后点格子查询。
    rightTab: 'fish',
    baitPage: { cat: 0, sub: 0, q: '', items: [], categories: [], loading: false, selected: null },
    // 鱼情浮框：view=cell 点位全部鱼 / bait 该饵的鱼 / fish 该鱼的适口饵排名。
    inspect: { open: false, gx: 0, gz: 0, view: 'cell', bait: '', baitName: '', fishKey: '', fishName: '',
      cat: 0, sub: 0, rows: [], loading: false, hour: 0, zoneOn: false, denomFloor: 0, denom: 0, denomBase: 0,
      presentWeight: 0, totalWeight: 0, pointWeight: 0, total: 0, active: false,
      expect: null, expectSeq: 0, expectOpen: false, helpOpen: false,
      pos: null, drag: null },
  };
  setLeaveGuard(() => S.dirty || S.waterDirty);

  // 参数联动：编辑器里任何改动都自动写库并让落饵详情重算，
  // 「保存」降级为离开页面时的最终兜底。用 debounce 聚合连续涂色，
  // 避免每次 pointermove 都触发一次写库。
  let autoSaveTimer = null;
  let autoSaving = false;
  let autoSaveAgain = false;
  const AUTO_SAVE_MS = 700;
  // 涂热点格后重画属性栏：无热点区时倍率显示 1，一旦有热点格要立刻回读
  // fish_active_boost 的真实分档（普通鱼 12），避免界面还停在 1 造成误解。
  let boostRefreshTimer = null;
  function scheduleBoostRefresh() {
    if (boostRefreshTimer) clearTimeout(boostRefreshTimer);
    boostRefreshTimer = setTimeout(() => { boostRefreshTimer = null; refreshProps(); }, 200);
  }
  // 若落饵详情视图正开着，任何写库/参数变化后都重算当前格权重。
  function refreshInspectIfOpen() {
    const ins = S.inspect;
    if (!ins.open) return;
    if (ins.view === 'bait' && !ins.bait) return;
    if (ins.view === 'fish' && !ins.fishKey) return;
    fetchInspectWeights();
  }
  function markDirty() {
    S.changeSeq = (S.changeSeq || 0) + 1;
    S.dirty = true;
    if (autoSaveTimer) clearTimeout(autoSaveTimer);
    autoSaveTimer = setTimeout(() => { autoSaveTimer = null; flushAutoSave(); }, AUTO_SAVE_MS);
  }
  const splitCK = (ck) => ck.split(',').map(Number);
  function cfgBody(key, cfg) {
    const cells = [...cfg.cells.entries()].map(([ck, w]) => { const [gx, gz] = splitCK(ck); return [gx, gz, w]; });
    const zone_points = [...cfg.points].map(splitCK);
    const zone_cells = [...cfg.zoneCells].map(splitCK);
    return { loc, fish_key: key, mode: cfg.mode, weight: cfg.weight, color: cfg.color, deep_min_m: cfg.deep_min_m,
      enabled: true, cells, group: cfg.group || '', zone_enabled: cfg.zoneEnabled !== false,
      zone_mode: cfg.zoneMode || 'random', zone_points, zone_cells };
  }
  async function flushAutoSave() {
    if (autoSaving) { autoSaveAgain = true; return; }
    const saveSeq = S.changeSeq || 0;
    const toSave = [], toDelete = [];
    for (const [key, cfg] of S.cfg) {
      if (!cfg.touched) continue;
      if (cfg.mode === 'area' && !cfg.cells.size) {
        if (cfg.group) { cfg.mode = 'global'; toSave.push([key, cfg]); }
        else if (cfg.persisted) toDelete.push(key);
        else S.cfg.delete(key);
        continue;
      }
      toSave.push([key, cfg]);
    }
    if (!toSave.length && !toDelete.length) { S.dirty = false; return; }
    autoSaving = true;
    try {
      for (const [key, cfg] of toSave) {
        await post('/api/fish/paint', cfgBody(key, cfg));
        cfg.persisted = true;
      }
      for (const key of toDelete) {
        await post('/api/fish/paint/delete', { loc, fish_key: key });
        S.cfg.delete(key);
      }
      // 热点区恒按手涂格生效，配置写库即生效：落饵详情按新权重重算。
      S.dirty = saveSeq !== (S.changeSeq || 0);
      drawActive(); updateSideStats();
      refreshInspectIfOpen();
    } catch (e) {
      // 自动保存失败保留脏标记，交给「保存」兜底，不静默吞错。
      S.dirty = true;
      toast(t('admin.ecology.text_020') + errText(e), 'bad');
    } finally {
      autoSaving = false;
      if (autoSaveAgain) { autoSaveAgain = false; markDirty(); }
    }
  }

  const toImg = (wx, wz) => [(wx - cal.origin_x) * P.scale + P.offset_x, P.height - ((wz - cal.origin_z) * P.scale + P.offset_z)];
  const toWorld = (px, pz) => [cal.origin_x + (px - P.offset_x) / P.scale, cal.origin_z + ((P.height - pz) - P.offset_z) / P.scale];
  const hud = (wx, wz) => [(wx - (cal.display_origin_x ?? cal.origin_x)) / 5, (wz - (cal.display_origin_z ?? cal.origin_z)) / 5];
  const r0 = (v) => String(Math.round(v));
  const cellKey = (gx, gz) => gx + ',' + gz;
  // spot_fish 记的是 HUD 显示坐标（1 显示单位 = 5 世界单位），反算后落到 8m 细格。
  function hotspotCells(spot, catches) {
    const p = String(spot || '').split(':');
    if (p.length < 2) return []; // 海图区号（单个数字）不参与内陆画笔
    const hx = Number(p[0]), hz = Number(p[1]);
    if (!Number.isFinite(hx) || !Number.isFinite(hz)) return [];
    const ox = cal.display_origin_x ?? cal.origin_x, oz = cal.display_origin_z ?? cal.origin_z;
    const gx = Math.floor((hx * 5 + ox) / CELL), gz = Math.floor((hz * 5 + oz) / CELL);
    const rad = catches >= 8 ? 1 : 0;
    const out = [];
    for (let dx = -rad; dx <= rad; dx++) for (let dz = -rad; dz <= rad; dz++) {
      const x = gx + dx, z = gz + dz;
      if (Math.abs(x) > CELL_ABS_MAX || Math.abs(z) > CELL_ABS_MAX) continue;
      out.push(cellKey(x, z));
    }
    return out;
  }

  // ---------- DOM ----------
  const cvGrid = h('canvas', { width: SIZE, height: SIZE });
  const cvWater = h('canvas', { width: SIZE, height: SIZE });
  const cvPaint = h('canvas', { width: SIZE, height: SIZE });
  const cvActive = h('canvas', { width: SIZE, height: SIZE });
  const cvTop = h('canvas', { width: SIZE, height: SIZE });
  const img = h('img', { alt: '', draggable: 'false' });
  const inner = h('div', { class: 'zmap-inner' }, img, cvWater, cvGrid, cvPaint, cvActive, cvTop);
  const stage = h('div', { class: 'zmap-stage' }, inner);
  const readout = h('span', { class: 'grow' });
  // 顶部工具栏切换生态视图：活动区 / 热点区 / 水域；isWater 随之动态变化，
  // 左侧工具条、右侧配置区与操作按钮都会重建，功能与拆分前一致。
  let isWater = S.ecoView === 'water';
  // 左侧工具条：鱼群视图画笔分「活动区 / 热点区」两种作用对象，用顶部工具栏切换；
  // 橡皮擦除对象随当前作用对象走。水域视图只有查询/画笔/橡皮/缩放。
  // 生态化后已移除：移活跃区、通用点位、随机/固定/混合模式（热点改手涂）。
  const toolButtons = {};
  const toolBtn = (key, label, title, onclick) => (toolButtons[key] = h('button', { type: 'button', title, 'aria-label': label, onclick }, svg(SVG[key], 18)));
  const toolbar = h('div', { class: 'zmap-tools' });
  function renderToolbar() {
    for (const k of Object.keys(toolButtons)) delete toolButtons[k];
    toolbar.replaceChildren(
      toolBtn('select', t('admin.shop.t1032'), t('admin.ecology.text_022'), () => setTool('select')),
      toolBtn('brush', t('admin.ecology.text_023'), t('admin.ecology.text_024'), () => setTool('brush')),
      toolBtn('erase', t('admin.ecology.text_025'), t('admin.ecology.text_026'), () => setTool('erase')),
      !isWater ? toolBtn('pan', t('admin.ecology.text_027'), t('admin.ecology.text_028'), () => setTool('pan')) : null,
      !isWater ? toolBtn('pin', t('admin.ecology.text_029'), t('admin.ecology.text_030'), () => setTool('pin')) : null,
      !isWater ? toolBtn('inspect', t('admin.ecology.text_031'), t('admin.ecology.text_032'), () => setTool('inspect')) : null,
      h('hr'),
      !isWater ? h('button', { type: 'button', title: t('admin.ecology.text_033'), 'aria-label': t('admin.ecology.text_033'), class: S.showZones ? 'on' : '', onclick: (e) => {
        S.showZones = !S.showZones; e.currentTarget.classList.toggle('on', S.showZones); drawActive();
      } }, svg(SVG.eye, 18)) : null,
      h('button', { type: 'button', title: t('admin.zones.t1448'), 'aria-label': t('admin.zones.t1448'), onclick: () => zoomBy(1.35) }, svg(SVG.plus, 18)),
      h('button', { type: 'button', title: t('admin.zones.t1450'), 'aria-label': t('admin.zones.t1450'), onclick: () => zoomBy(1 / 1.35) }, svg(SVG.minus, 18)),
      h('button', { type: 'button', title: t('admin.zones.t1452'), 'aria-label': t('admin.zones.t1452'), onclick: fit }, svg(SVG.fit, 18)));
    for (const [k, b] of Object.entries(toolButtons)) b.classList.toggle('on', k === S.tool);
  }
  renderToolbar();
  // 画笔大小紧贴工具栏下方，两页共用同一组笔刷；切换页面时保留上次选择。
  const sizeButtons = {};
  const brushBox = h('div', { class: 'zmap-brush' },
    h('div', { class: 'zmap-brush-label', text: t('admin.ecology.text_037') }),
    h('div', { class: 'zmap-brush-grid' }, ...RADII.map((r) => (
      sizeButtons[r] = h('button', {
        type: 'button', class: r === S.radius ? 'on' : '',
        title: r === 0 ? t('admin.ecology.text_038') : t('admin.ecology.text_039', { v0: r }),
        'aria-label': r === 0 ? t('admin.ecology.text_040') : t('admin.ecology.text_041', { v0: r }),
        onclick: () => setRadius(r),
      }, r === 0 ? t('admin.ecology.text_040') : String(r))
    ))));
  const leftBar = h('div', { class: 'zmap-left' }, toolbar, brushBox);
  const status = h('div', { class: 'zmap-status' }, readout);
  // 右侧操作栏：保存/清空等按钮与左侧工具栏对称，不占详情面板空间。
  const actions = h('div', { class: 'zmap-actions' });
  const mapBox = h('div', { class: 'zmap-canvas' }, stage, leftBar, actions, status);
  // 主视图顶部工具栏：活动区 / 热点区 / 水域，切换各自的左工具栏、右配置区与操作按钮。
  const viewBtns = {};
  const VIEW_DEFS = [
    ['activity', t('admin.ecology.text_042'), SVG.fishSingle, t('admin.ecology.text_043')],
    ['hotspot', t('admin.ecology.text_044'), SVG.fishDouble, t('admin.ecology.text_045')],
    ['water', t('admin.shop.waters_4'), SVG.water, t('admin.ecology.text_047')],
  ];
  const viewBar = h('div', { class: 'zmap-viewbar' },
    h('span', { class: 'zmap-viewbar-title', text: t('admin.ecology.text_048') }),
    ...VIEW_DEFS.map(([k, label, icon, title]) =>
      (viewBtns[k] = h('button', { type: 'button', title, 'aria-label': label, onclick: () => switchView(k, true) }, svg(icon, 16), h('span', { text: label })))),
    h('span', { class: 'grow' }),
    h('span', { class: 'muted small', text: t('admin.ecology.text_049') }));
  function paintViewBar() {
    for (const [k, b] of Object.entries(viewBtns)) b.classList.toggle('on', k === S.ecoView);
  }
  // 鱼情浮框：浮在地图上方，可任意拖动、可关闭，不再切换主视图。
  const inspectBox = h('div', {
    class: 'card zmap-float',
    style: { display: 'none', position: 'fixed', zIndex: '9999', width: 'min(430px, calc(100vw - 32px))', maxHeight: 'min(70vh, 720px)',
      left: 'auto', right: '20px', top: '88px', boxShadow: '0 12px 36px rgba(0,0,0,.35)', overflow: 'hidden' },
  });
  function setRadius(r) {
    S.radius = LAST_RADIUS = Number(r);
    for (const [k, b] of Object.entries(sizeButtons)) b.classList.toggle('on', Number(k) === S.radius);
    drawAll();
  }

  // ---------- 视图 ----------
  function applyView() {
    const v = S.view, w = stage.clientWidth || 1, hh = stage.clientHeight || 1;
    v.k = Math.min(12, Math.max(Math.min(w, hh) / SIZE, v.k));
    const sw = SIZE * v.k;
    v.tx = sw <= w ? (w - sw) / 2 : Math.min(0, Math.max(w - sw, v.tx));
    v.ty = sw <= hh ? (hh - sw) / 2 : Math.min(0, Math.max(hh - sw, v.ty));
    inner.style.transform = `translate(${v.tx}px,${v.ty}px) scale(${v.k})`;
  }
  function fit() { S.view = { tx: 0, ty: 0, k: 0 }; applyView(); }
  function zoomAt(sx, sy, f) {
    const v = S.view, px = (sx - v.tx) / v.k, py = (sy - v.ty) / v.k;
    v.k *= f; applyView(); v.tx = sx - px * v.k; v.ty = sy - py * v.k; applyView();
  }
  function zoomBy(f) { zoomAt(stage.clientWidth / 2, stage.clientHeight / 2, f); }
  const stagePos = (e) => { const r = stage.getBoundingClientRect(), v = S.view; return [(e.clientX - r.left - v.tx) / v.k, (e.clientY - r.top - v.ty) / v.k]; };
  new ResizeObserver(() => { if (!stage.clientWidth) return; if (!S.fitted) { S.fitted = true; fit(); } else applyView(); }).observe(stage);

  // ---------- 绘制 ----------
  const ctx = (cv) => { const g = cv.getContext('2d'); g.clearRect(0, 0, SIZE, SIZE); return g; };
  function cellRect(gx, gz) {
    const [ax, az] = toImg(gx * CELL, gz * CELL);
    const [bx, bz] = toImg((gx + 1) * CELL, (gz + 1) * CELL);
    return [Math.min(ax, bx), Math.min(az, bz), Math.abs(bx - ax), Math.abs(bz - az)];
  }
  function drawGridLines() {
    const g = ctx(cvGrid);
    if (!S.imgOk) return;
    const [ax, az] = toWorld(0, 0), [bx, bz] = toWorld(SIZE, SIZE);
    const gx0 = Math.floor(Math.min(ax, bx) / 40), gx1 = Math.ceil(Math.max(ax, bx) / 40);
    const gz0 = Math.floor(Math.min(az, bz) / 40), gz1 = Math.ceil(Math.max(az, bz) / 40);
    g.font = 'bold 30px Consolas,monospace';
    for (let gx = gx0; gx <= gx1; gx++) {
      const x = toImg(gx * 40, 0)[0], major = gx % 5 === 0;
      g.strokeStyle = major ? 'rgba(66,184,255,.35)' : 'rgba(66,184,255,.10)'; g.lineWidth = major ? 2 : 1;
      g.beginPath(); g.moveTo(x, 0); g.lineTo(x, SIZE); g.stroke();
      if (major) { g.fillStyle = 'rgba(170,215,245,.85)'; g.fillText(r0(hud(gx * 40, 0)[0]), Math.min(x + 6, SIZE - 80), 34); }
    }
    for (let gz = gz0; gz <= gz1; gz++) {
      const y = toImg(0, gz * 40)[1], major = gz % 5 === 0;
      g.strokeStyle = major ? 'rgba(66,184,255,.35)' : 'rgba(66,184,255,.10)'; g.lineWidth = major ? 2 : 1;
      g.beginPath(); g.moveTo(0, y); g.lineTo(SIZE, y); g.stroke();
      if (major) { g.fillStyle = 'rgba(170,215,245,.85)'; g.fillText(r0(hud(0, gz * 40)[1]), 8, Math.min(y - 6, SIZE - 8)); }
    }
  }
  function drawPaint() {
    const g = ctx(cvPaint);
    if (!S.imgOk || isWater) return; // 水域画笔页不叠鱼群涂色，避免互相干扰
    for (const key of S.sel) {
      const cfg = S.cfg.get(key);
      if (!cfg || cfg.mode !== 'area') continue;
      const [r, gg, b] = hexToRgb(cfg.color);
      for (const [ck, w] of cfg.cells) {
        const [gx, gz] = ck.split(',').map(Number);
        const [x, y, wpx, hpx] = cellRect(gx, gz);
        g.fillStyle = `rgba(${r},${gg},${b},${alphaOf(w) / 255})`;
        g.fillRect(x, y, Math.max(wpx, 1), Math.max(hpx, 1));
        // 区域边框高亮：低权重鱼填充几乎透明，给每个涂色格描边，让整块区域轮廓可见。
        // 只描外边界（相邻格不重复描），线宽随缩放保持可读。
        g.strokeStyle = `rgba(${r},${gg},${b},0.9)`;
        g.lineWidth = Math.max(1, Math.min(3, wpx / 24));
        // cellRect 已按屏幕方向取 min/max；世界 Z 翻转，gz+1 在屏幕上方。
        const has = (dx, dz) => cfg.cells.has((gx + dx) + ',' + (gz + dz));
        const x2 = x + Math.max(wpx, 1), y2 = y + Math.max(hpx, 1);
        g.beginPath();
        if (!has(0, 1)) { g.moveTo(x, y); g.lineTo(x2, y); }       // 上边
        if (!has(0, -1)) { g.moveTo(x, y2); g.lineTo(x2, y2); }   // 下边
        if (!has(-1, 0)) { g.moveTo(x, y); g.lineTo(x, y2); }     // 左边
        if (!has(1, 0)) { g.moveTo(x2, y); g.lineTo(x2, y2); }    // 右边
        g.stroke();
      }
    }
  }
  // 水域标记：固定四色；水域页用实色+水深 alpha（0~255，1 单位=1米）加细边，
  // 鱼群页则用斜线纹理叠加，避免和鱼群涂色混淆。
  let waterHatch = null;
  function hatchOf(g) {
    if (waterHatch) return waterHatch;
    const c = document.createElement('canvas');
    c.width = c.height = 8;
    const h = c.getContext('2d');
    h.strokeStyle = 'rgba(255,255,255,.42)';
    h.lineWidth = 1.2;
    h.beginPath(); h.moveTo(-2, 6); h.lineTo(6, -2); h.moveTo(2, 10); h.lineTo(10, 2); h.stroke();
    waterHatch = g.createPattern(c, 'repeat');
    return waterHatch;
  }
  function drawWater() {
    const g = ctx(cvWater);
    // 水域页始终显示水域；鱼群页由右侧「显示水域」按钮控制。
    if (!S.imgOk || (!isWater && !S.waterVisible)) return;
    const hatch = isWater ? null : hatchOf(g);
    for (const [ck, v] of S.water) {
      const [gx, gz] = ck.split(',').map(Number);
      const [x, y, wpx, hpx] = cellRect(gx, gz);
      const [r, gg, b] = hexToRgb(WATER_COLOR[v.kind] || WATER_COLOR.river);
      const a = Math.max(0, Math.min(255, Number(v.depth) || 0));
      g.fillStyle = `rgba(${r},${gg},${b},${(isWater ? a : Math.round(a * 0.4)) / 255})`;
      g.fillRect(x, y, Math.max(wpx, 1), Math.max(hpx, 1));
      if (hatch) { g.fillStyle = hatch; g.fillRect(x, y, Math.max(wpx, 1), Math.max(hpx, 1)); }
    }
    // 水域范围边框：只描整片水域的外轮廓，而不是逐格 strokeRect（那样内部
    // 会形成网格线，反而看不出整块范围）。同种水域相邻不描；异种水域交界
    // 只从 key 较小的一侧描一次，避免两条边叠色。鱼群页纹理模式下边框稍淡。
    g.lineJoin = 'round';
    for (const [ck, v] of S.water) {
      const [gx, gz] = ck.split(',').map(Number);
      const [x, y, wpx, hpx] = cellRect(gx, gz);
      const x2 = x + Math.max(wpx, 1), y2 = y + Math.max(hpx, 1);
      const [r, gg, b] = hexToRgb(WATER_COLOR[v.kind] || WATER_COLOR.river);
      const edge = (dx, dz) => {
        const nk = (gx + dx) + ',' + (gz + dz), nv = S.water.get(nk);
        return !nv || (nv.kind !== v.kind && ck < nk);
      };
      g.strokeStyle = `rgba(${r},${gg},${b},${isWater ? 0.95 : 0.7})`;
      g.lineWidth = Math.max(2, Math.min(5, Math.max(wpx, 1) / 8));
      g.beginPath();
      if (edge(0, 1)) { g.moveTo(x, y); g.lineTo(x2, y); }       // 上边（世界 Z 翻转）
      if (edge(0, -1)) { g.moveTo(x, y2); g.lineTo(x2, y2); }   // 下边
      if (edge(-1, 0)) { g.moveTo(x, y); g.lineTo(x, y2); }     // 左边
      if (edge(1, 0)) { g.moveTo(x2, y); g.lineTo(x2, y2); }    // 右边
      g.stroke();
    }
  }
  // 热点区：只画当前选中鱼的手涂格 zoneCells。颜色用该鱼自身颜色，
  // 实线描边 + 中等填充，与半透明的活动区涂色区分开。不再有自动方块/重掷快照。
  const zoneColor = (key) => (S.cfg.get(key)?.color || autoColor(key));
  function drawActive() {
    const g = ctx(cvActive);
    if (!S.imgOk || !S.showZones || !S.sel.size || isWater) return;
    for (const key of S.sel) {
      const cfg = S.cfg.get(key);
      if (!cfg || !cfg.zoneCells || !cfg.zoneCells.size || cfg.zoneEnabled === false) continue;
      const [r, gg, b] = hexToRgb(zoneColor(key));
      g.fillStyle = `rgba(${r},${gg},${b},0.34)`;
      g.strokeStyle = `rgba(${r},${gg},${b},0.98)`;
      g.lineWidth = 3;
      for (const ck of cfg.zoneCells) {
        const [gx, gz] = splitCK(ck);
        const [x, y, wpx, hpx] = cellRect(gx, gz);
        g.fillRect(x, y, Math.max(wpx, 1), Math.max(hpx, 1));
        g.strokeRect(x + 1, y + 1, Math.max(wpx - 2, 1), Math.max(hpx - 2, 1));
      }
    }
    // 证据点位：每条鱼自身的视觉标记（白心黑环），只画当前选中鱼，不再按组共享，
    // 也不再有全域鱼通用点位（绿色）。不承载任何排队/选块逻辑。
    const pins = new Set();
    for (const key of S.sel) for (const ck of (S.cfg.get(key)?.points || [])) pins.add(ck);
    for (const ck of pins) {
      const [gx, gz] = splitCK(ck);
      const [x, y, wpx, hpx] = cellRect(gx, gz);
      const cx = x + wpx / 2, cy = y + hpx / 2;
      const rad = Math.max(5, Math.min(wpx, hpx) * 0.32);
      g.beginPath(); g.arc(cx, cy, rad, 0, Math.PI * 2);
      g.fillStyle = '#ffffff'; g.fill();
      g.lineWidth = 3; g.strokeStyle = '#111827'; g.stroke();
    }
  }
  function drawTop(pos) {
    const g = ctx(cvTop);
    if (!S.imgOk) return;
    // 当前画笔圆圈（米→像素）；鱼群/水域共用 S.radius。
    if (pos && (S.tool === 'brush' || S.tool === 'erase')) {
      const [wx, wz] = toWorld(pos[0], pos[1]);
      const [px, py] = toImg(wx, wz);
      const cfg = S.active ? S.cfg.get(S.active) : null;
      const col = S.tool === 'erase' ? '#ffffff' : isWater
        ? WATER_COLOR[S.waterKind === 'erase' ? 'river' : S.waterKind] : (cfg ? cfg.color : '#ffbb55');
      g.strokeStyle = col; g.lineWidth = 3; g.setLineDash([8, 5]);
      if (S.radius <= 0) {
        // 单格模式：光标下的 8m 格轮廓，方便贴着河岸一格一格描。
        const [x, y, wpx, hpx] = cellRect(Math.floor(wx / CELL), Math.floor(wz / CELL));
        g.strokeRect(x + 1, y + 1, Math.max(wpx - 2, 1), Math.max(hpx - 2, 1));
      } else {
        g.beginPath(); g.arc(px, py, S.radius * P.scale, 0, Math.PI * 2); g.stroke();
      }
      g.setLineDash([]);
    }
    // 点位列表联动：鼠标停在某一行时，在地图上给对应格画高亮指示框 + 十字准星。
    if (S.hoverPoint) {
      const [gx, gz] = S.hoverPoint.split(',').map(Number);
      const [x, y, wpx, hpx] = cellRect(gx, gz);
      const cx = x + wpx / 2, cy = y + hpx / 2;
      g.save();
      g.shadowColor = '#ffe14d'; g.shadowBlur = 12;
      g.strokeStyle = '#ffe14d'; g.lineWidth = Math.max(2, Math.min(4, wpx / 16));
      g.strokeRect(x - 1, y - 1, Math.max(wpx, 1) + 2, Math.max(hpx, 1) + 2);
      g.setLineDash([6, 5]); g.lineWidth = 1.5;
      g.beginPath(); g.moveTo(0, cy); g.lineTo(SIZE, cy); g.moveTo(cx, 0); g.lineTo(cx, SIZE); g.stroke();
      g.restore();
    }
  }
  const drawAll = (pos) => { drawGridLines(); drawWater(); drawPaint(); drawActive(); drawTop(pos); };

  // ---------- 涂色 ----------
  // 画笔命中格子只算一次，再同步写到所有选中的鱼；擦除只作用于已涂过的区域鱼。
  // 每条鱼用「自己的默认权重」cfg.weight 落格，绝不用全局统一值——多选时各鱼权重不同。
  // touched=false 的配置只是选中查看属性时生成的占位，保存时会跳过。
  let refreshProps = () => {};
  let refreshList = () => {};
  let refreshZoneSec = () => {};

  // 分组：同组区域鱼视为同一"科"，共用涂色格与热点格。空组 = 独立鱼。
  // 拆组时只清组归属、不清该鱼已有数据；加入已有组时自动继承组内数据。
  function groupOf(key) { return ((S.cfg.get(key)?.group || '') + '').trim(); }
  function fishInGroup(name) {
    return (roster || []).filter((f) => ((S.cfg.get(f.fish_key)?.group || '') + '').trim() === name).map((f) => f.fish_key);
  }
  function groupPeers(keys) {
    const out = [...new Set(keys)];
    const groups = new Set(out.map(groupOf).filter(Boolean));
    for (const g of groups) for (const k of fishInGroup(g)) out.push(k);
    return [...new Set(out)];
  }
  // 热点开关即时写库（zone_enabled），不做重掷：热点恒按手涂格生效。
  async function setZoneEnabled(key, enabled) {
    const cfg = S.cfg.get(key) || freshCfg(key);
    cfg.zoneEnabled = enabled; cfg.touched = true; S.cfg.set(key, cfg);
    markDirty(); drawProps(); drawActive(); updateSideStats();
    refreshInspectIfOpen();
    toast(enabled ? t('admin.ecology.text_050') : t('admin.ecology.text_051'));
  }
  // 单鱼热点倍率：写 fish_active_boost 真源（保留稀有度分档），只丢缓存不重掷。
  async function saveBoost(key, value) {
    let v = Math.max(1, Number(value) || 1);
    const cfg = S.cfg.get(key);
    if (cfg && cfg.zoneCells.size && cfg.zoneEnabled !== false) {
      const floor = hotspotFloorInfo(cfg, cfg.zoneCells, v);
      if (!floor.ok) {
        v = Math.max(1, floor.cap);
        warnHotspotFloor('boost', floor.cap);
      }
    }
    try {
      await post('/api/fish/paint/boost', { loc, fish_key: key, boost: v });
      S.boosts[key] = { boost: v, source: String(((S.boosts || {})[key] || {}).source || 'manual') };
      refreshInspectIfOpen();
      toast(t('admin.ecology.text_052'));
      return v;
    } catch (e) { toast(errText(e), 'bad'); return null; }
  }
  // 热点格合法性：区域鱼只能落在自己活动区内，且不能覆盖整块活动区（至少留 1 格）；
  // 全域/深水鱼只能落在已涂水域格（未涂水域视为全图水域，不限制）。
  function hotspotCellAllowed(cfg, ck) {
    if (cfg.mode === 'area') return cfg.cells.has(ck);
    if (S.water.size > 0) {
      const water = S.water.get(ck);
      if (!water || Number(water.depth) <= 0) return false;
      if (cfg.mode === 'deep' && Number(water.depth) < Number(cfg.deep_min_m || 8)) return false;
      return true;
    }
    return true; // 未涂水域 → 全图皆水域
  }
  // 倍率真源（不做「无热点显示 1」的展示修正），校验一律用这个值。
  function rawBoostOf(key) {
    const d = (S.boosts || {})[key];
    const b = Number(d && d.boost);
    return Number.isFinite(b) && b > 0 ? b : 1;
  }
  // 活动区 S / 热点 Sh / 非热点最低基础权重 minCold，及对应的倍率上限。
  function hotspotFloorInfo(cfg, zoneSet, boost) {
    const set = zoneSet || cfg.zoneCells;
    const b = Math.max(1, Number(boost) || 1);
    let total = 0, hot = 0, minCold = 0, sampleHot = 0;
    if (cfg.mode === 'area' && cfg.cells.size) {
      for (const [ck, w0] of cfg.cells) {
        const w = Number(w0) || 0;
        total += w;
        if (set.has(ck)) { hot += w; if (!sampleHot) sampleHot = w; }
        else if (!minCold || w < minCold) minCold = w;
      }
    } else {
      minCold = sampleHot = clampW(cfg.weight);
      const eligible = new Set([...S.water.entries()]
        .filter(([, water]) => Number(water.depth) > 0 && (cfg.mode !== 'deep' || Number(water.depth) >= Number(cfg.deep_min_m || 8)))
        .map(([ck]) => ck));
      const waterCount = eligible.size || (!S.water.size ? 128 * 128 : 0);
      let hotCount = 0;
      for (const ck of set) if (eligible.has(ck)) hotCount++;
      total = minCold * waterCount;
      hot = minCold * hotCount;
    }
    if (!(hot > 0) || !(total > hot) || !(minCold > 0)) {
      return { ok: true, set: b, cap: Infinity, eff: b, total, hot, minCold, sampleHot, cold: 1, hotWeight: r2n(sampleHot * b), coldWeight: r2n(minCold) };
    }
    const cap = hotspotCap(total, hot, minCold);
    const eff = Math.max(1, Math.min(b, cap));
    const cold = r2n(Math.max(0, (total - eff * hot) / (total - hot)));
    return { ok: b <= cap + 1e-9, set: b, cap, eff, total, hot, minCold, sampleHot, cold,
      hotWeight: r2n(sampleHot * eff), coldWeight: r2n(minCold * cold) };
  }
  // 同一笔画里可能命中多格，提示节流以免刷屏。
  function warnHotspotFloor(kind, cap) {
    const now = (typeof performance !== 'undefined' && performance.now) ? performance.now() : Date.now();
    if (now - (S.lastFloorToast || 0) < 1600) return;
    S.lastFloorToast = now;
    if (kind === 'boost') toast(t('admin.ecology.text_053', { v0: r2n(cap), v1: r2n(cap) }), 'bad');
    else toast(t('admin.ecology.text_054', { v0: r2n(cap) }), 'bad');
  }

  function hitsAt(pos, radius = S.radius) {
    const [wx, wz] = toWorld(pos[0], pos[1]);
    if (radius <= 0) return [cellKey(Math.floor(wx / CELL), Math.floor(wz / CELL))];
    const gx0 = Math.floor((wx - radius) / CELL), gx1 = Math.floor((wx + radius) / CELL);
    const gz0 = Math.floor((wz - radius) / CELL), gz1 = Math.floor((wz + radius) / CELL);
    const r2 = radius * radius;
    const hits = [];
    for (let gx = gx0; gx <= gx1; gx++) {
      for (let gz = gz0; gz <= gz1; gz++) {
        const cx = (gx + 0.5) * CELL, cz = (gz + 0.5) * CELL;
        if ((cx - wx) ** 2 + (cz - wz) ** 2 <= r2) hits.push(cellKey(gx, gz));
      }
    }
    return hits;
  }
  // 水域涂色与鱼画笔共用笔画命中格；颜色固定四选一，alpha 即水深（米）。
  function paintWater(pos, erase) {
    const kind = S.waterKind === 'erase' || erase ? 'erase' : S.waterKind;
    let changed = false;
    for (const ck of hitsAt(pos, S.radius)) {
      const [gx, gz] = ck.split(',').map(Number);
      if (Math.abs(gx) > CELL_ABS_MAX || Math.abs(gz) > CELL_ABS_MAX) continue;
      if (kind === 'erase') {
        if (S.water.delete(ck)) changed = true;
      } else {
        const prev = S.water.get(ck);
        const depth = Math.max(1, Math.min(255, Math.round(S.waterDepth)));
        if (!prev || prev.kind !== kind || prev.depth !== depth) {
          S.water.set(ck, { kind, depth });
          changed = true;
        }
      }
    }
    if (changed) { S.waterDirty = true; updateSideStats(); }
  }
  // 证据点位标注：每条鱼自身的纯视觉标记（白心黑环），左键加、右键/Alt 减。
  // 不再限制区域模式、不再同科共享；所有鱼（全域/深水/区域）都能标。
  function paintPin(pos, erase) {
    const selected = S.sel.size ? [...S.sel] : (S.active ? [S.active] : []);
    const keys = selected.filter((k) => S.cfg.has(k));
    if (!keys.length) { toast(t('admin.ecology.text_055'), 'bad'); return; }
    let changed = false;
    for (const ck of hitsAt(pos, 0)) {
      const [gx, gz] = splitCK(ck);
      if (Math.abs(gx) > CELL_ABS_MAX || Math.abs(gz) > CELL_ABS_MAX) continue;
      for (const key of keys) {
        const cfg = S.cfg.get(key);
        if (erase) {
          if (cfg.points.delete(ck)) { cfg.touched = true; changed = true; }
        } else if (!cfg.points.has(ck)) {
          cfg.points.add(ck); cfg.touched = true; changed = true;
        }
      }
    }
    if (changed) { markDirty(); drawActive(); refreshProps(); updateSideStats(); }
  }
  function paintAt(pos, erase) {
    const selected = S.sel.size ? [...S.sel] : (S.active ? [S.active] : []);
    // 选了分组的鱼共用绘制区域：涂其中一条会同步写到同组所有鱼。
    const keys = groupPeers(selected);
    if (!keys.length) return;
    const srcGroup = groupOf(selected[0] || keys[0]);
    const hits = hitsAt(pos);
    let changed = false;
    let blockedCap = Infinity;
    for (const key of keys) {
      let cfg = S.cfg.get(key);
      if (!cfg) {
        if (erase) continue;
        cfg = freshCfg(key);
        if (srcGroup) cfg.group = srcGroup;
        S.cfg.set(key, cfg);
      }
      let fishChanged = false;
      if (S.brushScope === 'hotspot') {
        // 热点区画笔：写/擦 zoneCells，带水域与活动区约束。
        for (const ck of hits) {
          if (erase) {
            if (cfg.zoneCells.delete(ck)) fishChanged = true;
          } else {
            if (!hotspotCellAllowed(cfg, ck)) continue;
            // 区域鱼 hotspot 不得覆盖整块活动区：涂满前至少留 1 格。
            if (cfg.mode === 'area' && !cfg.zoneCells.has(ck) && cfg.zoneCells.size + 1 >= cfg.cells.size) continue;
            if (!cfg.zoneCells.has(ck)) {
              // 最低权重硬约束：按这条鱼的真实倍率试算，冷格会低于 1 就不让涂。
              const trial = new Set(cfg.zoneCells); trial.add(ck);
              const floor = hotspotFloorInfo(cfg, trial, rawBoostOf(key));
              if (!floor.ok) { blockedCap = Math.min(blockedCap, floor.cap); continue; }
              cfg.zoneCells.add(ck);
              // 涂热点即启用热点区，和涂活动区自动切区域模式一致；
              // 否则新建配置默认 zone_enabled=false，涂了格也不生效。
              cfg.zoneEnabled = true;
              fishChanged = true;
            }
          }
        }
      } else {
        // 活动区画笔：写/擦分布格；涂色自动切到区域模式。
        if (!erase && cfg.mode !== 'area') { cfg.mode = 'area'; cfg.zoneEnabled = true; fishChanged = true; }
        if (cfg.mode !== 'area') continue;
        const w = clampW(cfg.weight);
        for (const ck of hits) {
          if (erase) {
            // 擦活动区时同步擦掉落在被删格上的热点，避免区域鱼热点越界。
            if (cfg.cells.delete(ck)) { cfg.zoneCells.delete(ck); fishChanged = true; }
          } else if (cfg.cells.get(ck) !== w) { cfg.cells.set(ck, w); fishChanged = true; }
        }
      }
      if (fishChanged) { cfg.touched = true; changed = true; }
    }
    if (changed) {
      markDirty(); drawActive(); updateSideStats();
      if (S.brushScope === 'hotspot') scheduleBoostRefresh();
    }
    if (Number.isFinite(blockedCap)) warnHotspotFloor('cell', blockedCap);
  }

  function freshCfg(key) {
    const preset = fishPresetW.get(key);
    const init = preset ? preset : Math.max(1, Math.round(W_MAX / 2));
    return { mode: 'global', weight: clampW(init), color: autoColor(key), deep_min_m: 8, cells: new Map(), zoneCells: new Set(), touched: false, persisted: false, group: '', zoneEnabled: false, points: new Set() };
  }

  // ---------- 交互 ----------
  if (canDraw) {
    stage.addEventListener('contextmenu', (e) => e.preventDefault());
    // 右侧鱼饵页的饵条目可直接拖到地图格：放开即查该饵在此格的鱼情。
    stage.addEventListener('dragover', (e) => { if (!isWater) e.preventDefault(); });
    stage.addEventListener('drop', (e) => {
      e.preventDefault();
      if (isWater || !S.imgOk) return;
      const bait = readDragBait(e);
      if (!bait) return;
      const pos = stagePos(e);
      const [wx, wz] = toWorld(pos[0], pos[1]);
      queryCell(Math.floor(wx / CELL), Math.floor(wz / CELL), bait);
    });
    stage.addEventListener('wheel', (e) => { e.preventDefault(); const r = stage.getBoundingClientRect(); zoomAt(e.clientX - r.left, e.clientY - r.top, Math.pow(1.0015, -e.deltaY)); }, { passive: false });
    stage.addEventListener('pointerdown', (e) => {
      if (!S.imgOk) return;
      e.preventDefault();
      try { stage.setPointerCapture(e.pointerId); } catch (err) { /* 忽略失效指针 */ }
      const pos = stagePos(e);
      // 水域画笔页只有画笔/橡皮：左/右键一律画水域，只有中键平移。
      // 把水域判断放在最前，杜绝残留工具状态把水域点击拦成鱼群选鱼提示。
      if (isWater) {
        if (e.button === 1) { S.stroke = { pan: true, sx: e.clientX, sy: e.clientY, tx: S.view.tx, ty: S.view.ty }; return; }
        S.stroke = { water: true, erase: e.button === 2 || e.altKey || S.tool === 'erase' || S.waterKind === 'erase' };
        paintWater(pos, S.stroke.erase);
        drawAll(pos);
        const kind = WATER.find((w) => w.key === S.waterKind);
        readout.textContent = t('admin.ecology.text_056', { v0: S.stroke.erase ? t('admin.ecology.text_019') : t('admin.ecology.text_057'), v1: S.water.size, v2: S.stroke.erase ? t('admin.event_gifts.t455') : (kind ? kind.label + t('admin.ecology.text_059') + t('admin.ecology.depth_alpha_suffix', { depth: S.waterDepth }) : '') });
        return;
      }
      if (e.button === 1 || S.tool === 'pan') { S.stroke = { pan: true, sx: e.clientX, sy: e.clientY, tx: S.view.tx, ty: S.view.ty }; return; }
      if (S.tool === 'inspect' || S.tool === 'select') {
        if (e.button === 2 || e.altKey) return;
        const [wx, wz] = toWorld(pos[0], pos[1]);
        queryCell(Math.floor(wx / CELL), Math.floor(wz / CELL));
        return;
      }
      if (S.tool === 'pin') {
        S.stroke = { pin: true, erase: e.button === 2 || e.altKey };
        paintPin(pos, S.stroke.erase);
        const n = (S.sel.size ? [...S.sel] : (S.active ? [S.active] : []))
          .reduce((a, k) => a + (S.cfg.get(k)?.points.size || 0), 0);
        readout.textContent = t('admin.ecology.text_060', { v0: S.stroke.erase ? t('admin.event_gifts.t455') : t('admin.ecology.text_061'), v1: n, v2: S.stroke.erase ? t('admin.ecology.text_062') : t('admin.ecology.text_063') });
        drawAll(pos);
        return;
      }
      S.stroke = { paint: true, erase: S.tool === 'erase' || e.altKey };
      paintAt(pos, S.stroke.erase);
      refreshProps(); refreshList();
      drawAll(pos);
    });
    stage.addEventListener('pointermove', (e) => {
      if (!S.imgOk) return;
      const pos = stagePos(e);
      const st = S.stroke;
      if (st && st.pan) { S.view.tx = st.tx + (e.clientX - st.sx); S.view.ty = st.ty + (e.clientY - st.sy); applyView(); return; }
      if (st && st.water) {
        paintWater(pos, st.erase);
        drawAll(pos);
        const kind = WATER.find((w) => w.key === S.waterKind);
        readout.textContent = t('admin.ecology.text_056', { v0: st.erase ? t('admin.ecology.text_019') : t('admin.ecology.text_057'), v1: S.water.size, v2: st.erase ? t('admin.event_gifts.t455') : (kind ? kind.label + t('admin.ecology.text_059') + t('admin.ecology.depth_alpha_suffix', { depth: S.waterDepth }) : '') });
        return;
      }
      if (st && st.pin) {
        paintPin(pos, st.erase);
        const n = (S.sel.size ? [...S.sel] : (S.active ? [S.active] : []))
          .reduce((a, k) => a + (S.cfg.get(k)?.points.size || 0), 0);
        readout.textContent = t('admin.ecology.text_064', { v0: st.erase ? t('admin.event_gifts.t455') : t('admin.ecology.text_061'), v1: n });
        drawAll(pos);
        return;
      }
      if (st && st.paint) {
        paintAt(pos, st.erase);
        drawAll(pos);
        const keys = groupPeers(S.sel.size ? [...S.sel] : (S.active ? [S.active] : []));
        if (S.brushScope === 'hotspot') {
          const zones = keys.reduce((n, k) => n + (S.cfg.get(k)?.zoneCells.size || 0), 0);
          readout.textContent = t('admin.ecology.text_065', { v0: st.erase ? t('admin.ecology.text_066') : t('admin.ecology.text_067'), v1: zones, v2: keys.length });
        } else {
          const cells = keys.reduce((n, k) => n + (S.cfg.get(k)?.cells.size || 0), 0);
          const ws = [...new Set(keys.map((k) => clampW(S.cfg.get(k)?.weight ?? 1)))].sort((a, b) => a - b);
          const weightText = ws.length === 1 ? t('admin.ecology.weight_alpha', { weight: ws[0], alpha: alphaOf(ws[0]) }) : t('admin.ecology.text_068', { v0: ws.map((v) => 'w' + v).join('/') });
          readout.textContent = t('admin.ecology.text_069', { v0: st.erase ? t('admin.ecology.text_066') : t('admin.ecology.text_067'), v1: cells, v2: weightText, v3: keys.length });
        }
        return;
      }
      drawAll(pos);
      if (isWater) {
        // 水域画笔不依赖选鱼；状态栏只报水域格数，绝不显示鱼群页的选鱼提示。
        const kind = WATER.find((w) => w.key === S.waterKind);
        readout.textContent = t('admin.ecology.text_070', { v0: S.water.size, v1: S.tool === 'erase' || S.waterKind === 'erase' ? t('admin.ecology.text_071') : (kind ? kind.label + t('admin.ecology.text_059') + S.waterDepth + 'm' : t('admin.ecology.text_072')) });
      } else {
        const [wx, wz] = toWorld(pos[0], pos[1]);
        const [hx, hz] = hud(wx, wz);
        if (S.tool === 'select' || S.tool === 'inspect') {
          const focus = S.rightTab === 'bait'
            ? (S.baitPage.selected ? t('admin.ecology.text_073', { v0: S.baitPage.selected.name_zh || S.baitPage.selected.item_id }) : t('admin.ecology.text_074'))
            : (S.active ? t('admin.ecology.text_075', { v0: fishName.get(S.active) || S.active }) : t('admin.ecology.text_076'));
          readout.textContent = t('admin.ecology.text_077', { v0: r0(hx), v1: r0(hz), v2: focus });
        } else {
          readout.textContent = S.active ? t('admin.ecology.text_078', { v0: fishName.get(S.active) || S.active, v1: r0(hx), v2: r0(hz) }) : t('admin.ecology.text_079');
        }
      }
    });
    const finish = () => {
      S.stroke = null;
      drawAll();
    };
    stage.addEventListener('pointerup', finish);
    stage.addEventListener('pointercancel', finish);
    stage.addEventListener('pointerleave', () => { if (!S.stroke) drawAll(); });
    const onKey = (e) => {
      if (document.querySelector('.overlay')) return;
      const tag = (document.activeElement && document.activeElement.tagName) || '';
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || e.ctrlKey || e.metaKey) return;
      const k = e.key.toLowerCase();
      const t = { v: 'select', i: 'inspect', b: 'brush', e: 'erase', h: 'pan', p: 'pin' }[k];
      // 水域画笔只有画笔/橡皮/移动；不再有移活跃区/通用点位工具。
      if (t && !(isWater && t === 'pan')) { setTool(t); e.preventDefault(); }
    };
    document.addEventListener('keydown', onKey);
    // 离开页面时立即摘掉全局快捷键，避免旧实例在切页后继续改工具状态。
    setPageCleanup(() => document.removeEventListener('keydown', onKey));
    img.onload = () => { S.imgOk = true; drawAll(); };
    img.onerror = () => { S.imgOk = false; mapBox.replaceChildren(callout('warn', t('admin.ecology.text_080'))); };
    img.src = webURL('/' + area.texture);
  }

  function setTool(t) {
    S.tool = t;
    for (const [k, b] of Object.entries(toolButtons)) b.classList.toggle('on', k === t);
    stage.style.cursor = t === 'select' ? 'default' : t === 'pan' ? 'grab' : t === 'erase' ? 'cell' : 'crosshair';
    drawAll();
  }

  // 切换生态编辑器视图：活动区 / 热点区 / 水域。
  // 三者共用一张地图与同一份数据（S.cfg、S.water 常驻内存），只是切换左侧工具、
  // 右侧配置区、操作按钮与默认工具；不销毁实例、不丢未保存的改动。
  function switchView(v, byUser) {
    if (v !== 'activity' && v !== 'hotspot' && v !== 'water') return;
    S.ecoView = v;
    isWater = v === 'water';
    S.mode = isWater ? 'water' : 'fish';
    S.brushScope = v === 'hotspot' ? 'hotspot' : 'activity';
    closeInspect();
    paintViewBar();
    renderToolbar();
    renderSide();
    // 默认工具：初始化/水域=鼠标箭头或画笔按各自视图；用户主动切换时一律给画笔，
    // 因为切视图通常就是要开始涂（活动区涂分布、热点区涂聚团、水域涂水面）。
    setTool(byUser ? 'brush' : (isWater ? 'brush' : 'select'));
    readout.textContent = isWater ? t('admin.ecology.text_081')
      : (v === 'hotspot' ? t('admin.ecology.text_082') : t('admin.ecology.text_083'));
    updateSideStats();
    refreshInspectIfOpen();
  }

  // ---------- 鱼情浮框：点位鱼 / 该饵的鱼 / 该鱼的适口饵 ----------
  const inspectTierNames = [t('admin.ecology.text_084'), t('admin.ecology.text_085'), t('admin.ecology.text_086'), t('admin.ecology.text_087'), t('admin.ecology.text_088')];
  const inspectTierColors = ['#2ecc71', '#f1c40f', '#ff9f43', '#9ca3af', '#4d96ff'];
  const fmtW = (v) => {
    const n = Number(v);
    return Number.isFinite(n) ? n.toFixed(2) : '0.00';
  };
  const n1 = (v) => (Number.isFinite(Number(v)) ? Number(v).toFixed(1) : '0.0');
  const DRAG_BAIT = 'application/x-rf4-bait';
  function readDragBait(e) {
    try {
      const raw = e.dataTransfer && e.dataTransfer.getData(DRAG_BAIT);
      if (!raw) return null;
      const o = JSON.parse(raw);
      if (!o || !o.item_id) return null;
      return o;
    } catch (_) { return null; }
  }
  let inspectCatalogPromise = null;
  function inspectCellLabel() {
    const gx = S.inspect.gx, gz = S.inspect.gz;
    const [hx, hz] = hud((gx + 0.5) * CELL, (gz + 0.5) * CELL);
    return t('admin.ecology.text_089', { v0: gx, v1: gz, v2: r0(hx), v3: r0(hz) });
  }
  function ensureInspectCatalog() {
    if (S.baitPage.categories.length) return Promise.resolve();
    if (!inspectCatalogPromise) {
      inspectCatalogPromise = api('/api/bait/categories').then((d) => {
        S.baitPage.categories = d.categories || [];
      }).finally(() => { inspectCatalogPromise = null; });
    }
    return inspectCatalogPromise;
  }
  async function fetchInspectWeights() {
    const ins = S.inspect;
    ins.loading = true;
    // 一昼夜鱼获预期按「当前查询格」算，鱼种/鱼饵两视角都要取；序号避免切格/切视角后旧结果覆盖。
    const expectSeq = ++ins.expectSeq;
    ins.expect = null;
    renderInspect();
    try {
      const q = new URLSearchParams({ loc, gx: String(ins.gx), gz: String(ins.gz) });
      let url = '/api/fish/bait-drop-weights?';
      const eq = new URLSearchParams({ loc, gx: String(ins.gx), gz: String(ins.gz) });
      if (ins.view === 'fish') {
        url = '/api/fish/fish-bait-ranks?';
        q.set('fish_key', ins.fishKey);
        eq.set('fish_key', ins.fishKey);
      } else if (ins.view === 'bait' && ins.bait) {
        q.set('bait', ins.bait);
        q.set('cat', String(ins.cat));
        q.set('sub', String(ins.sub));
        eq.set('bait', ins.bait);
      }
      if (eq.has('fish_key') || eq.has('bait')) {
        api('/api/fish/hotspot-catch-expect?' + eq.toString())
          .then((d) => { if (expectSeq === ins.expectSeq) { ins.expect = d; renderInspect(); } })
          .catch(() => { if (expectSeq === ins.expectSeq) { ins.expect = null; renderInspect(); } });
      }
      const d = await api(url + q.toString());
      ins.rows = d.rows || [];
      ins.hour = Number(d.hour) || 0;
      ins.zoneOn = !!d.zone_on;
      ins.active = !!d.active;
      ins.denomFloor = Number(d.denom_floor) || 0;
      ins.denom = Number(d.denom) || 0;
      ins.denomBase = Number(d.denom_base) || 0;
      ins.presentWeight = Number(d.present_weight) || 0;
      ins.totalWeight = Number(d.total_weight) || 0;
      ins.pointWeight = Number(d.point_weight) || 0;
      ins.total = Number(d.total) || 0;
      if (ins.view === 'bait') ins.baitName = d.bait_name || ins.baitName;
      if (ins.view === 'fish') ins.fishName = d.fish_name || ins.fishName;
    } catch (e) {
      toast(errText(e), 'bad');
      ins.rows = [];
    } finally {
      ins.loading = false;
      renderInspect();
    }
  }
  // 浮框拖动：只抓标题栏，内容区照常点击/滚动。
  function startInspectDrag(e) {
    if (e.target && e.target.closest && e.target.closest('button')) return;
    const box = inspectBox, ins = S.inspect;
    const rect = box.getBoundingClientRect();
    ins.drag = { sx: e.clientX, sy: e.clientY, left: rect.left, top: rect.top };
    box.style.left = rect.left + 'px';
    box.style.top = rect.top + 'px';
    box.style.right = 'auto';
    try { box.setPointerCapture(e.pointerId); } catch (_) { /* 忽略失效指针 */ }
    const move = (ev) => {
      if (!ins.drag) return;
      const l = Math.max(0, Math.min(window.innerWidth - 80, ins.drag.left + ev.clientX - ins.drag.sx));
      const t = Math.max(0, Math.min(window.innerHeight - 60, ins.drag.top + ev.clientY - ins.drag.sy));
      box.style.left = l + 'px';
      box.style.top = t + 'px';
    };
    const up = () => {
      ins.drag = null;
      box.removeEventListener('pointermove', move);
      box.removeEventListener('pointerup', up);
      box.removeEventListener('pointercancel', up);
    };
    box.addEventListener('pointermove', move);
    box.addEventListener('pointerup', up);
    box.addEventListener('pointercancel', up);
    e.preventDefault();
  }
  // 拖饵到浮框：直接换成该饵的鱼情，格子不变。
  inspectBox.addEventListener('dragover', (e) => e.preventDefault());
  inspectBox.addEventListener('drop', (e) => {
    e.preventDefault();
    const bait = readDragBait(e);
    if (!bait || !S.inspect.open) return;
    S.inspect.view = 'bait';
    S.inspect.bait = bait.item_id;
    S.inspect.baitName = bait.name_zh || bait.item_id;
    fetchInspectWeights();
    toast(t('admin.ecology.text_090', { v0: S.inspect.baitName }));
  });
  function tierHead(tier, n, unit) {
    return h('div', { style: { marginTop: tier === 0 ? '4px' : '12px' } },
      h('div', { style: { display: 'flex', justifyContent: 'space-between', alignItems: 'center' } },
        h('b', { style: { color: inspectTierColors[tier] }, text: inspectTierNames[tier] }),
        h('span', { class: 'muted small', text: `${n} ${unit}` })),
      h('div', { style: { height: '3px', background: inspectTierColors[tier], borderRadius: '2px', margin: '6px 0 8px' } }));
  }
  function foldBlock(title, openKey, body) {
    const details = h('details', {
      style: { margin: '6px 12px 0', border: '1px solid var(--line)', borderRadius: '8px', background: 'var(--surface-2)' },
      open: S.inspect[openKey] || null,
      ontoggle: (e) => { S.inspect[openKey] = e.currentTarget.open; },
    });
    details.append(h('summary', { style: { cursor: 'pointer', padding: '7px 10px', fontSize: '12px', color: 'var(--muted)' } }, title));
    details.append(h('div', { style: { padding: '0 10px 8px' } }, body));
    return details;
  }
  function renderInspect() {
    const ins = S.inspect;
    const title = ins.view === 'fish'
      ? t('admin.ecology.text_091', { v0: ins.fishName || ins.fishKey })
      : ins.view === 'bait'
        ? t('admin.ecology.text_092', { v0: ins.baitName || ins.bait })
        : t('admin.ecology.text_093');
    // 标题栏是唯一拖拽把手；关闭按钮不触发拖动。
    const head = h('div', { class: 'zside-head', style: { gap: '8px', cursor: 'move', touchAction: 'none', userSelect: 'none' }, onpointerdown: startInspectDrag },
      h('b', { class: 'grow', text: title }),
      h('button', { type: 'button', class: 'btn ghost sm', title: t('admin.ecology.text_094'), 'aria-label': t('admin.ecology.text_094'), style: { padding: '0 8px' },
        onpointerdown: (e) => e.stopPropagation(), onclick: closeInspect }, svg(SVG.close, 15)));
    // 常驻信息：格子坐标 + 判鱼概率分母 + 诊断用真实权重和。
    const info = h('div', { class: 'row', style: { gap: '6px', flexWrap: 'wrap', padding: '6px 12px', borderBottom: '1px solid var(--line)' } },
      badge(inspectCellLabel()),
      badge(t('admin.ecology.probability_denominator', { v0: fmtW(ins.denom) })),
      badge(t('admin.ecology.text_095', { v0: fmtW(ins.presentWeight) })),
      ins.view === 'fish' ? badge(t('admin.ecology.text_096', { v0: fmtW(ins.pointWeight) })) : null,
      badge(t('admin.ecology.text_097', { v0: ins.hour })));
    // 查询上下文：删掉鱼饵即可回到「本格全部鱼」。
    const ctxChildren = [];
    if (ins.view === 'bait') {
      ctxChildren.push(h('span', { class: 'muted small', text: t('admin.ecology.text_098') }), badge(ins.baitName || ins.bait));
    } else if (ins.view === 'fish') {
      ctxChildren.push(h('span', { class: 'muted small', text: t('admin.ecology.text_099') }), badge(ins.fishName || ins.fishKey));
    } else {
      ctxChildren.push(h('span', { class: 'muted small', text: t('admin.ecology.text_100') }));
    }
    if (ins.view !== 'cell') {
      ctxChildren.push(h('button', { type: 'button', class: 'btn ghost sm', title: t('admin.ecology.text_101'), style: { padding: '0 8px', marginLeft: 'auto' }, onclick: () => {
        ins.view = 'cell'; ins.bait = ''; ins.baitName = ''; ins.fishKey = ''; ins.fishName = '';
        fetchInspectWeights();
      } }, t('admin.ecology.text_102')));
    }
    const ctx = h('div', { class: 'row', style: { gap: '6px', alignItems: 'center', padding: '6px 12px', flexWrap: 'wrap', background: 'var(--surface-2)' } }, ...ctxChildren);

    // 一昼夜鱼获预期与口径说明默认收起，让饵效统计优先占满浮框。
    // 逐格独立计算，不列杂鱼；点热点格、非热点格、活动区外格会得到各自的数值。
    let expectFold = null;
    if (ins.view === 'fish' || ins.view === 'bait') {
      const isFish = ins.view === 'fish';
      const exp = ins.expect;
      if (!exp) {
        expectFold = foldBlock(t('admin.ecology.text_112'), 'expectOpen',
          h('div', { class: 'muted small', style: { padding: '4px 0 0' },
            text: isFish ? t('admin.ecology.text_103') : t('admin.ecology.text_104') }));
      } else if (exp.ok) {
        const segLine = (label, seg) => h('div', { style: { flex: '1', minWidth: '126px' } },
          h('div', { class: 'muted small', text: `${label} ${seg.hours}h` }),
          h('div', { class: 'mono', text: t('admin.ecology.text_105', { v0: n1(seg.target), v1: n1(seg.share_pct) }) }));
        const targetName = isFish ? (exp.fish_name || exp.fish_key) : (exp.bait_name || exp.bait);
        const detail = isFish
          ? t('admin.ecology.text_106', { v0: exp.cell_in_hotspot ? t('admin.ecology.text_107', { v0: exp.zone_cells, v1: exp.effective_boost, v2: exp.cell_factor }) : t('admin.ecology.text_108'), v1: exp.bait_name || exp.bait })
          : t('admin.ecology.text_109', { v0: exp.cell_in_hotspot ? t('admin.ecology.text_110', { v0: exp.zone_cells }) : t('admin.ecology.text_111') });
        expectFold = foldBlock(t('admin.ecology.text_112'), 'expectOpen',
          h('div', { style: { paddingTop: '6px' } },
            h('span', { class: 'muted small', text: t('admin.ecology.text_113', { v0: targetName, v1: tr(exp.method), v2: exp.rods, v3: n1(exp.cycle_sec) }) })),
          h('div', { class: 'row', style: { gap: '8px', flexWrap: 'wrap', marginTop: '6px' } },
            segLine(t('admin.ecology.text_114'), exp.day), segLine(t('admin.ecology.text_115'), exp.night),
            h('div', { style: { flex: '1', minWidth: '126px' } },
              h('div', { class: 'muted small', text: t('admin.ecology.text_116') }),
              h('div', { class: 'mono', text: t('admin.ecology.text_117', { v0: n1(exp.all.target), v1: n1(exp.all.total), v2: n1(exp.all.share_pct) }) }))),
          h('div', { class: 'muted', style: { fontSize: '11px', marginTop: '5px' },
            text: t('admin.ecology.text_118', { v0: exp.cell[0], v1: exp.cell[1], v2: detail, v3: tr(exp.note || '') }) }));
      }
    }

    const items = [];
    if (ins.loading) {
      items.push(callout('info', t('admin.ecology.text_119')));
    } else if (!ins.rows.length) {
      items.push(callout('warn', ins.view === 'fish' ? t('admin.ecology.text_120') : ins.view === 'bait' ? t('admin.ecology.text_121') : t('admin.ecology.text_122')));
    } else if (ins.view === 'fish') {
      // 鱼种视角：这条鱼会吃的全部鱼饵，按好/中/差三档排名，附饵效参数。
      if (ins.pointWeight <= 0) items.push(callout('warn', t('admin.ecology.text_123')));
      for (let tier = 0; tier < 3; tier++) {
        const group = ins.rows.filter((r) => r.tier === tier);
        if (!group.length) continue;
        items.push(tierHead(tier, group.length, t('admin.ecology.text_124')));
        for (const row of group) {
          items.push(h('div', { class: 'list-item', style: { padding: '8px 10px', gap: '10px', alignItems: 'center', borderBottom: '1px solid var(--line)' } },
            h('div', { class: 'grow', style: { minWidth: 0 } },
              h('div', { class: 'small', text: `${row.name_zh || row.item_id} · ${tr(row.category_name)}${row.sub_label && row.sub_label !== '其他' ? '/' + tr(row.sub_label) : ''}` }),
              h('div', { class: 'muted', style: { fontSize: '11px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
                text: t('admin.ecology.text_125', { v0: row.item_id, v1: row.evidence_tier, v2: Number(row.official_pct).toFixed(1), v3: row.strength, v4: tr(row.reason || '') }) })),
            h('div', { style: { textAlign: 'right', flex: 'none' } },
              h('div', { class: 'mono small', title: t('admin.ecology.text_126'),
                text: t('admin.ecology.text_127', { v0: row.diet_strength !== undefined ? Number(row.diet_strength).toFixed(2) : '—', v1: row.diet_label ? t('admin.common.parenthesized_label', { label: tr(row.diet_label) }) : '' }) }),
              h('div', { class: 'muted small', text: t('admin.ecology.text_128', { v0: fmtW(row.weight), v1: Number(row.share).toFixed(1) }) }))));
        }
      }
      if (ins.total > ins.rows.length) items.push(callout('info', t('admin.ecology.text_129', { v0: ins.total })));
    } else {
      // 点位鱼 / 鱼饵视角：按好/中/差/不吃/在场分组列鱼。
      const tierCount = ins.view === 'bait' ? 4 : 5;
      for (let tier = 0; tier < tierCount; tier++) {
        const group = ins.rows.filter((r) => r.tier === tier);
        if (!group.length) continue;
        items.push(tierHead(tier, group.length, t('admin.ecology.text_130')));
        for (const row of group) {
          items.push(h('div', { class: 'list-item', style: { padding: '8px 10px', gap: '10px', alignItems: 'center', borderBottom: '1px solid var(--line)' } },
            h('div', { class: 'grow', style: { minWidth: 0 } },
              h('div', { class: 'small', text: `${row.fish_name || row.fish_key}${row.active ? t('admin.ecology.text_131') : ''}` }),
              h('div', { class: 'muted', style: { fontSize: '11px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }, text: `${row.fish_key} · ${tr(row.reason || '')}` })),
            h('div', { style: { textAlign: 'right', flex: 'none' } },
              h('div', { class: 'mono small', text: t('admin.ecology.text_132', { v0: fmtW(row.weight) }) }),
              h('div', { class: 'muted small', text: t('admin.ecology.text_133', { v0: Number(row.share).toFixed(1), v1: row.base_weight !== undefined && Math.abs(Number(row.base_weight) - Number(row.weight)) > 1e-9 ? t('admin.ecology.text_134', { v0: fmtW(row.base_weight) }) : '' }) }))));
        }
      }
    }
    const list = h('div', { style: { overflow: 'auto', flex: '1', minHeight: 0, margin: '8px 12px' } }, ...items);
    let helpText;
    if (ins.view === 'fish') {
      helpText = t('admin.ecology.text_135', { v0: fmtW(ins.denom), v1: fmtW(ins.denomBase) });
    } else if (ins.view === 'bait') {
      helpText = t('admin.ecology.text_136', { v0: fmtW(ins.denom), v1: fmtW(ins.denomBase), v2: fmtW(ins.totalWeight), v3: fmtW(ins.presentWeight) });
    } else {
      helpText = t('admin.ecology.text_137', { v0: fmtW(ins.denom), v1: fmtW(ins.denomBase), v2: ins.denomFloor > 0 ? t('admin.ecology.text_138', { v0: fmtW(ins.denomFloor) }) : t('admin.ecology.text_139'), v3: ins.rows.some((r) => r.active) ? t('admin.ecology.text_140') : '', v4: fmtW(ins.presentWeight) });
    }
    const help = foldBlock(t('admin.ecology.probability_method'), 'helpOpen', h('div', { class: 'help', text: helpText }));
    inspectBox.replaceChildren(...[head, info, ctx, list, expectFold, help].filter(Boolean));
  }
  // 用鼠标箭头 / 鱼情工具点格，或从右侧拖饵到地图格：打开同一个浮框。
  async function queryCell(gx, gz, baitOverride) {
    if (S.water.size > 0 && !S.water.has(cellKey(gx, gz))) { toast(t('admin.ecology.text_141'), 'bad'); return; }
    if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; await flushAutoSave(); }
    const ins = S.inspect;
    ins.gx = gx; ins.gz = gz; ins.open = true; ins.rows = [];
    ins.cat = S.baitPage.cat; ins.sub = S.baitPage.sub;
    if (baitOverride) {
      ins.view = 'bait'; ins.bait = baitOverride.item_id; ins.baitName = baitOverride.name_zh || baitOverride.item_id;
    } else if (S.rightTab === 'bait' && S.baitPage.selected) {
      const b = S.baitPage.selected;
      ins.view = 'bait'; ins.bait = b.item_id; ins.baitName = b.name_zh || b.item_id;
    } else if (S.rightTab === 'fish' && S.active) {
      ins.view = 'fish'; ins.fishKey = S.active; ins.fishName = fishName.get(S.active) || S.active;
    } else {
      ins.view = 'cell'; ins.bait = ''; ins.baitName = ''; ins.fishKey = ''; ins.fishName = '';
    }
    inspectBox.style.display = 'flex';
    inspectBox.style.flexDirection = 'column';
    renderInspect();
    await fetchInspectWeights();
  }
  function closeInspect() {
    S.inspect.open = false;
    inspectBox.style.display = 'none';
  }

  // ---------- 右侧面板 ----------
  const side = h('div', { class: 'card zmap-side' });
  let statsEl;
  let drawWaterPanel = () => {};
  function updateSideStats() {
    if (!statsEl) return;
    const n = S.cfg.size;
    const cells = [...S.cfg.values()].reduce((a, c) => a + (c.mode === 'area' ? c.cells.size : 0), 0);
    const zones = [...S.cfg.values()].reduce((a, c) => a + (c.zoneCells ? c.zoneCells.size : 0), 0);
    statsEl.textContent = t('admin.ecology.text_142', { v0: n, v1: cells, v2: zones, v3: S.water.size });
  }
  async function loadWater() {
    try {
      const d = await api('/api/fish/water?loc=' + encodeURIComponent(loc));
      S.water.clear();
      for (const c of (d.rows || [])) S.water.set(cellKey(c.gx, c.gz), { kind: c.kind, depth: c.depth });
    } catch (e) { /* 未涂水域按全图兜底 */ }
    S.waterDirty = false;
    drawWater(); updateSideStats(); drawWaterPanel();
  }
  async function saveWater() {
    const cells = [...S.water.entries()].map(([ck, v]) => { const [gx, gz] = splitCK(ck); return { gx, gz, kind: v.kind, depth: v.depth }; });
    try {
      const res = await post('/api/fish/water', { loc, cells });
      S.waterDirty = false;
      drawWaterPanel();
      // 水域更新后后端会裁剪全域鱼落在水外的热点格，需要重新读回配置。
      const trimmed = Number(res.trim_cells) || 0;
      if (trimmed > 0) await reload();
      drawActive(); refreshProps && refreshProps(); updateSideStats();
      refreshInspectIfOpen();
      toast(t('admin.ecology.text_143', { v0: res.cells ?? cells.length, v1: trimmed ? t('admin.ecology.text_144', { v0: trimmed }) : '' }));
    } catch (e) { toast(errText(e), 'bad'); }
  }
  function renderSide() {
    const list = h('div', { class: 'list', style: { maxHeight: '340px', overflow: 'auto' } });
    const drawList = () => {
      const q = S.filter.trim().toLowerCase();
      const groups = [...new Set([...S.cfg.values()].map((c) => ((c.group || '') + '').trim()).filter(Boolean))].sort();
      const applyGroup = (key, name) => {
        let cfg = S.cfg.get(key);
        if (!cfg) { cfg = freshCfg(key); S.cfg.set(key, cfg); }
        const oldGroup = cfg.group;
        cfg.group = name; cfg.touched = true;
        // 加入已有分组：自动继承组内已有鱼的分布格/热点格/证据点位/模式，
        // 让新组员立刻套用组内数据。拆组（name 为空）时什么都不清，只清组归属。
        if (name && name !== oldGroup) {
          const source = fishInGroup(name).map((k) => S.cfg.get(k)).find((c) => c && c.touched &&
            (c.cells.size || c.zoneCells.size || c.points.size));
          if (source && source !== cfg) {
            cfg.mode = source.mode; cfg.weight = source.weight; cfg.color = source.color;
            cfg.zoneEnabled = source.zoneEnabled;
            cfg.cells = new Map(source.cells); cfg.zoneCells = new Set(source.zoneCells);
            cfg.points = new Set(source.points);
          }
        }
        // 同组已有配置一并标脏，保证保存时整组都带上分组字段。
        for (const k of fishInGroup(name)) {
          const peer = S.cfg.get(k);
          if (peer) peer.touched = true;
        }
        markDirty(); drawList(); drawActive(); drawProps(); updateSideStats();
        toast(name ? t('admin.ecology.text_145', { v0: name }) : t('admin.ecology.text_146'));
      };
      const rows = (roster || []).filter((f) => !q || `${f.fish_key} ${f.name_zh}`.toLowerCase().includes(q));
      list.replaceChildren(...rows.map((f) => {
        const key = f.fish_key;
        const cfg = S.cfg.get(key);
        const on = S.sel.has(key);
        const g = groupOf(key);
        const sw = h('span', { style: { width: '12px', height: '12px', borderRadius: '3px', background: cfg ? cfg.color : autoColor(key), display: 'inline-block', flex: 'none' } });
        const groupSel = h('select', {
          class: 'select', title: t('admin.ecology.text_147'),
          style: { width: '84px', fontSize: '11px', padding: '2px 4px', flex: 'none' },
          onclick: (e) => e.stopPropagation(),
          onchange: (e) => {
            const v = e.target.value;
            if (v !== '__new') { applyGroup(key, v); return; }
            const input = h('input', { class: 'input', placeholder: t('admin.ecology.text_148') });
            dialog({ title: t('admin.ecology.text_149'), desc: t('admin.ecology.text_150'), body: input, actions: [
              { label: t('admin.hooks.cancel'), kind: 'ghost' },
              { label: t('admin.ecology.text_152'), kind: 'primary', onClick: () => {
                const name = (input.value || '').trim();
                if (!name) return true;
                applyGroup(key, name);
              } },
            ] });
          },
        },
          h('option', { value: '', text: t('admin.ecology.text_153'), selected: !g }),
          ...groups.map((name) => h('option', { value: name, text: name, selected: g === name })),
          h('option', { value: '__new', text: t('admin.ecology.text_154') }));
        return h('div', {
          class: 'list-item clickable' + (on ? ' on' : ''), style: { padding: '6px 9px', gap: '8px' },
          onclick: () => toggleFish(key),
        }, sw, groupSel,
          h('div', { class: 'grow', style: { minWidth: 0 } },
            h('div', { class: 'small', style: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }, text: f.name_zh || key }),
            cfg ? h('div', { class: 'muted', style: { fontSize: '11px' }, text: `${MODE_NAME[cfg.mode]} · w${cfg.weight}${cfg.mode === 'area' ? ' · ' + cfg.cells.size + t('admin.ecology.text_155') : ''}${g ? ' · ' + fishInGroup(g).length + t('admin.ecology.text_156') : ''}` }) : h('div', { class: 'muted', style: { fontSize: '11px' }, text: t('admin.ecology.text_157') })),
          h('span', { class: 'muted small', text: on ? '✓' : '' }));
      }));
    };
    const search = h('input', { class: 'input', placeholder: t('admin.ecology.text_158'), oninput: (e) => { S.filter = e.target.value; drawList(); } });

    // 鱼饵页：筛选出的饵可拖到地图格，或点选后用鼠标箭头点格子查询。
    const baitList = h('div', { class: 'list', style: { maxHeight: 'calc(100vh - 380px)', overflow: 'auto' } });
    let baitFilterEls = null;
    function drawBaitList() {
      const bp = S.baitPage;
      const cat = bp.categories.find((c) => c.key === bp.cat);
      const catSel = h('select', { class: 'select', style: { minWidth: '112px' }, onchange: async (e) => {
        bp.cat = Number(e.target.value) || 0; bp.sub = 0;
        try { await loadBaitItems(); } catch (err) { toast(errText(err), 'bad'); }
      } },
        h('option', { value: '0', text: t('admin.ecology.text_159'), selected: !bp.cat }),
        ...bp.categories.map((c) => h('option', { value: String(c.key), text: t('admin.common.label_count', { label: c.label_key ? t(c.label_key) : tr(c.label), count: c.count }), selected: bp.cat === c.key })));
      const subSel = h('select', { class: 'select', style: { minWidth: '132px' }, onchange: async (e) => {
        bp.sub = Number(e.target.value) || 0;
        try { await loadBaitItems(); } catch (err) { toast(errText(err), 'bad'); }
      } },
        h('option', { value: '0', text: t('admin.ecology.text_160'), selected: !bp.sub }),
        ...((cat && cat.children) || []).map((s) => h('option', { value: String(s.sub), text: t('admin.common.label_count', { label: s.label_key ? t(s.label_key) : tr(s.label), count: s.count }), selected: bp.sub === s.sub })));
      const qInput = h('input', { class: 'input', placeholder: t('admin.ecology.text_161'), value: bp.q, style: { width: '100%' }, onchange: async (e) => {
        bp.q = e.target.value.trim();
        try { await loadBaitItems(); } catch (err) { toast(errText(err), 'bad'); }
      } });
      baitFilterEls.replaceChildren(
        h('div', { class: 'row', style: { gap: '8px', flexWrap: 'wrap', alignItems: 'center' } }, catSel, subSel),
        qInput);
      const rows = bp.items.slice(0, 200).map((b) => {
        const on = bp.selected && bp.selected.item_id === b.item_id;
        return h('div', {
          class: 'list-item clickable' + (on ? ' on' : ''), draggable: 'true',
          title: t('admin.ecology.text_162'),
          style: { padding: '6px 9px', gap: '8px', alignItems: 'center', cursor: 'grab' },
          onclick: () => {
            bp.selected = on ? null : b;
            drawBaitList();
            toast(on ? t('admin.ecology.text_163') : t('admin.ecology.text_164', { v0: b.name_zh || b.item_id }));
          },
          ondragstart: (e) => {
            e.dataTransfer.setData(DRAG_BAIT, JSON.stringify({ item_id: b.item_id, name_zh: b.name_zh || b.item_id }));
            e.dataTransfer.effectAllowed = 'copy';
            bp.selected = b;
            drawBaitList();
          },
        },
          h('span', { style: { width: '10px', height: '10px', borderRadius: '3px', background: b.category === 17 ? '#4d96ff' : '#ff9f43', display: 'inline-block', flex: 'none' } }),
          h('div', { class: 'grow', style: { minWidth: 0 } },
            h('div', { class: 'small', style: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }, text: b.name_zh || b.item_id }),
            h('div', { class: 'muted', style: { fontSize: '11px' }, text: `${tr(b.category_name) || (b.category === 17 ? t('admin.bait.t170') : t('admin.bait.t289'))} · ${tr(b.sub_label || '')}${on ? t('admin.ecology.text_167') : ''}` })),
          h('span', { class: 'muted small', text: on ? '✓' : '⠿' }));
      });
      if (bp.loading) rows.unshift(h('div', { class: 'muted small', style: { padding: '8px' }, text: t('admin.ecology.text_168') }));
      else if (!rows.length) rows.push(h('div', { class: 'muted small', style: { padding: '8px' }, text: t('admin.ecology.text_169') }));
      if (bp.items.length > 200) rows.push(h('div', { class: 'muted small', style: { padding: '8px' }, text: t('admin.ecology.text_170', { v0: bp.items.length }) }));
      baitList.replaceChildren(...rows);
    }
    async function loadBaitItems() {
      const bp = S.baitPage;
      const q = new URLSearchParams({ limit: '500' });
      if (bp.cat) q.set('cat', String(bp.cat));
      if (bp.sub) q.set('sub', String(bp.sub));
      if (bp.q) q.set('q', bp.q);
      bp.loading = true; drawBaitList();
      try {
        const d = await api('/api/bait/items?' + q.toString());
        bp.items = d.rows || [];
      } catch (e) { toast(errText(e), 'bad'); bp.items = []; }
      bp.loading = false; drawBaitList();
    }
    baitFilterEls = h('div', { class: 'zsec', style: { gap: '8px' } }, h('div', { class: 'zsec-title', text: t('admin.ecology.text_171') }));
    drawBaitList();
    ensureInspectCatalog().then(drawBaitList).catch(() => {});
    const baitPane = h('div', { class: 'zside-body', style: { display: S.rightTab === 'bait' ? '' : 'none' } },
      h('div', { class: 'help', text: t('admin.ecology.text_172') }),
      baitFilterEls,
      h('div', { class: 'card' }, baitList));

    // 水域属性：只在「水域画笔」页显示；画笔大小在左侧工具栏，与鱼群共用。
    const waterPanel = h('div', { class: 'zsec' });
    drawWaterPanel = () => {
      const seg = segmented(WATER.map((w) => [w.key, w.label]), S.waterKind, (v) => { S.waterKind = v; drawWaterPanel(); });
      const depthVal = h('span', { class: 'muted small', text: t('admin.ecology.text_173', { v0: S.waterDepth, v1: S.waterDepth }) });
      const depth = h('input', { type: 'range', min: '1', max: '255', value: String(S.waterDepth), style: { width: '100%' }, oninput: (e) => {
        S.waterDepth = Number(e.target.value);
        depthVal.textContent = t('admin.ecology.text_173', { v0: S.waterDepth, v1: S.waterDepth });
      } });
      waterPanel.replaceChildren(
        h('div', { class: 'zsec-title' }, t('admin.ecology.text_174'), h('span', { class: 'muted small', style: { marginLeft: '8px' }, text: t('admin.ecology.text_175', { v0: S.water.size, v1: S.waterDirty ? t('admin.ecology.text_176') : '' }) })),
        h('div', { class: 'help', text: t('admin.ecology.text_177') }),
        h('div', { class: 'field' }, h('label', {}, t('admin.ecology.text_178')), seg),
        h('div', { class: 'field' }, h('label', {}, t('admin.ecology.text_179')), depth, depthVal));
    };

    // 当前选中鱼的属性面板
    const props = h('div', { class: 'zsec' });
    const drawProps = () => {
      if (!S.active) { props.replaceChildren(h('div', { class: 'muted small', text: t('admin.ecology.text_180') })); return; }
      const key = S.active;
      let cfg = S.cfg.get(key);
      if (!cfg) { cfg = freshCfg(key); S.cfg.set(key, cfg); }
      const modeSeg = segmented([['global', t('admin.ecology.text_012')], ['deep', t('admin.ecology.text_013')], ['area', t('admin.ecology.text_014')]], cfg.mode, (v) => {
        cfg.mode = v;
        // 切模式后原热点格可能不再合法（区域鱼热点须在活动区内）：切到区域时
        // 裁掉活动区外的热点；全域/深水时热点须在水域内，水域为空则全图皆水域。
        if (v === 'area' && cfg.zoneCells.size) {
          for (const ck of [...cfg.zoneCells]) if (!cfg.cells.has(ck)) cfg.zoneCells.delete(ck);
        }
        cfg.touched = true; markDirty(); drawProps(); drawPaint(); drawActive();
      });
      // 基础权重 × 生效倍率 = 热点权重（只读）；生效倍率会被「冷格 ≥1」上限截断。
      const hotWeightInput = h('input', { class: 'input num', readonly: true, tabindex: -1, value: String(cfg.weight) });
      // 零和有两条上限：①热点不得拿走超过整块活动区；②非热点格折算后不得低于 1。
      // 后者优先，宁可截低实际倍率也不让这条鱼在某格绝迹。
      const clampHelp = h('div', { class: 'help', style: { marginTop: '6px' }, text: '' });
      const clampInfo = () => hotspotFloorInfo(cfg, cfg.zoneCells, Math.max(1, Number(boostInput.value) || 1));
      const refreshHotWeight = () => {
        const base = clampW(Number(baseInput.value));
        const info = clampInfo();
        // 有热点格时显示真正生效的热点权重；没有热点格时按「基础权重×设定倍率」预览。
        hotWeightInput.value = String(info && Number.isFinite(info.cap) ? info.hotWeight : r2n(base * Math.max(1, Number(boostInput.value) || 1)));
        clampHelp.textContent = !info || !Number.isFinite(info.cap) ? ''
          : info.eff >= info.set - 1e-9
            ? t('admin.ecology.text_181', { v0: info.eff, v1: info.cap, v2: info.hotWeight, v3: info.coldWeight })
            : t('admin.ecology.text_182', { v0: info.cap, v1: info.set, v2: info.eff, v3: info.hotWeight, v4: info.sampleHot, v5: info.eff, v6: info.coldWeight, v7: info.set });
      };
      const baseInput = h('input', { class: 'input num', type: 'number', min: '1', max: String(W_MAX), step: '1', value: String(cfg.weight),
        oninput: refreshHotWeight, onchange: (e) => {
          const v = clampW(e.target.value);
          e.target.value = String(v);
          cfg.weight = v; cfg.touched = true; markDirty();
          // 区域模式真正生效的是格权重：改默认权重时同步已有格，避免看起来改了实际未生效。
          if (cfg.mode === 'area') for (const ck of cfg.cells.keys()) cfg.cells.set(ck, v);
          refreshHotWeight();
          if (cfg.mode === 'area') { drawPaint(); updateSideStats(); }
          drawActive();
        } });
      const deepInput = h('input', { class: 'input num', value: String(cfg.deep_min_m), onchange: (e) => {
        cfg.deep_min_m = Math.max(0, Number(e.target.value) || 8);
        for (const ck of [...cfg.zoneCells]) if (!hotspotCellAllowed(cfg, ck)) cfg.zoneCells.delete(ck);
        cfg.touched = true; markDirty(); drawActive(); refreshProps();
      } });
      const colorRow = h('div', { class: 'row', style: { gap: '6px', flexWrap: 'wrap' } },
        ...PALETTE.map((c, i) => h('button', {
          type: 'button', title: PALETTE_LABEL[i], 'aria-label': t('admin.ecology.text_183') + PALETTE_LABEL[i],
          style: { width: '22px', height: '22px', borderRadius: '5px', border: cfg.color.toLowerCase() === c.toLowerCase() ? '2px solid #fff' : '1px solid var(--line)', background: c, cursor: 'pointer' },
          onclick: () => { cfg.color = c; cfg.touched = true; markDirty(); drawProps(); drawPaint(); drawActive(); drawList(); },
        })));
      const zoneCount = cfg.zoneCells ? cfg.zoneCells.size : 0;
      const zoneToggle = h('input', { type: 'checkbox', checked: cfg.zoneEnabled !== false, onchange: (e) => setZoneEnabled(key, e.target.checked) });
      // 热点倍率真源是 fish_active_boost（默认分档 3/6/12，手改保留分档）。
      const boostInput = h('input', { class: 'input num', type: 'number', min: '1', step: '0.1', value: '1',
        oninput: refreshHotWeight, onchange: (e) => {
          const v = Math.round(Math.max(1, Number(e.target.value) || 1) * 100) / 100;
          saveBoost(key, v).then((applied) => {
            if (applied != null) e.target.value = String(applied);
            refreshHotWeight();
          });
        } });
      // 无热点区时默认倍率显示 1；一旦涂了热点格就回读真源显示真实分档（普通鱼 12）。
      // 手改过的值（source 不是默认导入前缀）始终照常显示、照常参与计算。
      const syncBoostValue = () => {
        api('/api/fish/paint/boost?loc=' + encodeURIComponent(loc) + '&fish_key=' + encodeURIComponent(key))
          .then((d) => {
            let m = Number(d && d.boost);
            const src = String((d && d.source) || '');
            if (!Number.isFinite(m) || m <= 0) m = 1;
            S.boosts[key] = { boost: m, source: src };
            if (cfg.zoneCells.size === 0 && src.startsWith(AUTO_BOOST_SOURCE)) m = 1;
            boostInput.value = String(Math.round(m * 100) / 100);
            refreshHotWeight();
          })
          .catch(() => { boostInput.value = '1'; refreshHotWeight(); });
      };
      syncBoostValue();
      refreshHotWeight();
      // 证据点位列表：这条鱼自身的视觉标记，单鱼独立，不与同科共享。
      const pointSorted = [...(cfg.points || [])].sort((a, b) => {
        const [ax, az] = splitCK(a), [bx, bz] = splitCK(b);
        return ax - bx || az - bz;
      });
      const removePoint = (ck) => {
        if (cfg.points.delete(ck)) {
          if (S.hoverPoint === ck) S.hoverPoint = null;
          cfg.touched = true; markDirty(); drawActive(); drawTop(); refreshProps(); updateSideStats();
          toast(t('admin.ecology.text_184'));
        }
      };
      const pointRows = pointSorted.length
        ? pointSorted.map((ck) => {
          const [gx, gz] = splitCK(ck);
          const row = h('div', { class: 'row', style: { justifyContent: 'space-between', gap: '8px', padding: '3px 0', borderTop: '1px solid var(--line)', cursor: 'default' },
            onmouseenter: () => { S.hoverPoint = ck; row.style.background = 'var(--accent-soft)'; drawTop(); },
            onmouseleave: () => { if (S.hoverPoint === ck) S.hoverPoint = null; row.style.background = ''; drawTop(); } },
            h('span', { class: 'mono small', text: t('admin.ecology.text_185', { v0: gx, v1: gz }) }),
            h('button', { type: 'button', class: 'btn ghost sm', title: t('admin.ecology.text_186'), 'aria-label': t('admin.ecology.text_187') + ck, style: { padding: '0 8px', color: '#f08a97' }, onclick: () => removePoint(ck) }, '×'));
          return row;
        })
        : [h('div', { class: 'muted small', text: t('admin.ecology.text_188') })];
      const pointDropdown = h('details', { class: 'advanced', style: { marginTop: '8px' }, open: S.pointListOpen || null,
        ontoggle: (e) => { S.pointListOpen = e.currentTarget.open; if (!e.currentTarget.open && S.hoverPoint) { S.hoverPoint = null; drawTop(); } } },
        h('summary', {}, t('admin.ecology.text_189'), h('small', { text: t('admin.ecology.text_190', { v0: pointSorted.length }) })),
        h('div', { style: { paddingTop: '6px' } }, ...pointRows));
      props.replaceChildren(
        h('div', { class: 'zsec-title', text: fishName.get(key) || key }),
        h('div', { class: 'muted small', style: { marginBottom: '8px' }, text: t('admin.ecology.text_191', { v0: S.sel.size }) }),
        h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: t('admin.ecology.text_192') }), modeSeg,
          h('div', { class: 'help', text: cfg.mode === 'global' ? t('admin.ecology.text_193') : cfg.mode === 'deep' ? t('admin.ecology.text_194') : t('admin.ecology.text_195') })),
        cfg.mode === 'deep' ? h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: t('admin.ecology.text_196') }), deepInput,
          h('div', { class: 'help', text: t('admin.ecology.text_197') })) : null,
        h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: t('admin.ecology.text_198', { v0: W_MAX }) }),
          h('div', { class: 'row', style: { gap: '6px', alignItems: 'flex-end', flexWrap: 'wrap' } },
            h('div', { style: { width: '76px' } }, h('div', { class: 'muted small', text: t('admin.ecology.text_199') }), baseInput),
            h('span', { class: 'mono', style: { paddingBottom: '6px' }, text: '×' }),
            h('div', { style: { width: '76px' } }, h('div', { class: 'muted small', text: t('admin.ecology.text_200') }), boostInput),
            h('span', { class: 'mono', style: { paddingBottom: '6px' }, text: '=' }),
            h('div', { style: { width: '92px' } }, h('div', { class: 'muted small', text: t('admin.ecology.text_201') }), hotWeightInput),
          ),
          h('div', { class: 'help', text: t('admin.ecology.text_202', { v0: W_MAX }) }),
          clampHelp,
        ),
        h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: t('admin.ecology.text_203') }), colorRow),
        h('div', { class: 'field' }, h('label', { text: t('admin.ecology.text_204') }),
          h('div', { class: 'row', style: { gap: '8px', alignItems: 'center', marginBottom: '6px' } }, zoneToggle, h('span', { class: 'muted small', text: cfg.zoneEnabled !== false ? t('admin.ecology.text_205') : t('admin.ecology.text_206') })),
          h('div', { class: 'help', text: t('admin.ecology.text_207', { v0: zoneCount }) }),
          pointDropdown,
        ),
      );
    };

    // 生态化热点区全局参数：只保留总开关、兜底倍率与分母下限开关。
    // suppress/inhibit/activation/自动重掷已在生态化发鱼里废弃，不再暴露。
    const zoneSec = h('div', { class: 'zsec' });
    let zoneTunables = {};
    let zoneTunablesLoaded = false;
    let zoneTunablesError = false;
    let loadZoneTunables;
    const setZoneTunable = async (key, value) => {
      try {
        await post('/api/tunables', { key, value: String(value) });
        zoneTunables[key] = String(value);
        refreshInspectIfOpen();
        toast(t('admin.ecology.text_208'));
      } catch (e) {
        toast(errText(e), 'bad');
        drawZoneSec();
      }
    };
    const drawZoneSec = () => {
      if (!zoneTunablesLoaded) {
        zoneSec.replaceChildren(
          h('div', { class: 'zsec-title' }, t('admin.ecology.text_209')),
          h('div', { class: 'help', text: zoneTunablesError ? t('admin.ecology.text_210') : t('admin.ecology.text_211') }),
          zoneTunablesError ? btn(t('admin.hooks.t495'), () => loadZoneTunables(), 'sm') : null);
        return;
      }
      const on = (key, def) => String(zoneTunables[key] ?? def) === '1';
      const numRow = (key, label, min, max, step, def) => h('div', { class: 'field' },
        h('label', { class: 'muted small', text: label }),
        h('input', { class: 'input num', type: 'number', min: String(min), max: String(max), step: String(step), value: String(zoneTunables[key] ?? def ?? ''), onchange: async (e) => {
          const cur = Number(zoneTunables[key] ?? def ?? 0);
          const v = Math.min(max, Math.max(min, Number(e.target.value) || cur));
          e.target.value = String(v);
          await setZoneTunable(key, v);
        } }));
      zoneSec.replaceChildren(
        h('div', { class: 'zsec-title' }, t('admin.ecology.text_209')),
        h('div', { class: 'help', text: t('admin.ecology.text_213') }),
        h('div', { class: 'field' }, h('label', { class: 'muted small' },
          h('input', { type: 'checkbox', checked: on('bait_first_roll_enabled', 0), onchange: (e) => setZoneTunable('bait_first_roll_enabled', e.target.checked ? '1' : '0') }), t('admin.ecology.text_214'))),
        h('div', { class: 'field' }, h('label', { class: 'muted small' },
          h('input', { type: 'checkbox', checked: on('fish_active_zone_enabled', 0), onchange: (e) => setZoneTunable('fish_active_zone_enabled', e.target.checked ? '1' : '0') }), t('admin.ecology.text_215'))),
        numRow('fish_active_zone_boost', t('admin.ecology.text_216'), 1, 1000000, 0.1, 12),
        h('div', { class: 'field', style: { marginTop: '8px' } }, h('label', { class: 'muted small' },
          h('input', { type: 'checkbox', checked: on('bait_first_denom_floor_enabled', 0), onchange: (e) => setZoneTunable('bait_first_denom_floor_enabled', e.target.checked ? '1' : '0') }), t('admin.ecology.text_217'))),
        numRow('bait_first_denom_floor', t('admin.ecology.text_218'), 1, 100000, 1, 124),
        h('div', { class: 'help', text: t('admin.ecology.text_219') }));
    };
    refreshZoneSec = drawZoneSec;
    loadZoneTunables = () => {
      zoneTunablesError = false;
      drawZoneSec();
      api('/api/tunables').then((t) => {
        zoneTunables = t || {};
        zoneTunablesLoaded = true;
        drawZoneSec();
      }).catch(() => {
        zoneTunablesError = true;
        drawZoneSec();
      });
    };
    loadZoneTunables();

    function toggleFish(key) {
      if (S.sel.has(key)) { S.sel.delete(key); if (S.active === key) S.active = S.sel.size ? [...S.sel][S.sel.size - 1] : null; }
      else { S.sel.add(key); S.active = key; }
      if (S.hoverPoint) { S.hoverPoint = null; drawTop(); }
      drawList(); drawProps(); drawPaint(); drawActive();
      updateSideStats();
    }

    refreshProps = drawProps;
    refreshList = drawList;
    statsEl = h('span', { class: 'muted small' });
    updateSideStats();
    drawList(); drawProps(); drawZoneSec(); drawWaterPanel();

    const resetBtn = btn(t('admin.ecology.text_220'), async () => {
      const ok = await confirmClear();
      if (!ok) return;
      try {
        await post('/api/fish/paint/clear', { loc });
        S.cfg.clear(); S.dirty = false; renderSide(); drawPaint(); updateSideStats();
        refreshInspectIfOpen();
        toast(t('admin.ecology.text_221'));
      } catch (e) { toast(errText(e), 'bad'); }
    }, 'danger sm', { icon: 'trash' });
    const syncBtn = btn(t('admin.ecology.text_222'), () => {
      let fishes = 0, cells = 0;
      for (const cfg of S.cfg.values()) {
        if (cfg.mode !== 'area' || !cfg.cells.size) continue;
        let changed = false;
        const w = clampW(cfg.weight);
        for (const ck of cfg.cells.keys()) {
          if (cfg.cells.get(ck) !== w) { cfg.cells.set(ck, w); cells++; changed = true; }
        }
        if (changed) { cfg.touched = true; fishes++; }
      }
      if (!fishes) { toast(t('admin.ecology.text_223'), 'bad'); return; }
      markDirty(); drawPaint(); updateSideStats();
      toast(t('admin.ecology.text_224', { v0: fishes, v1: cells }));
    }, 'sm', { title: t('admin.ecology.text_225') });
    const hotBtn = btn(t('admin.ecology.text_226'), async () => {
      const keys = S.sel.size ? [...S.sel] : (S.active ? [S.active] : []);
      if (!keys.length) { toast(t('admin.ecology.text_227'), 'bad'); return; }
      const ok = await new Promise((resolve) => {
        dialog({ title: t('admin.ecology.text_228'), desc: t('admin.ecology.text_229'), actions: [
          { label: t('admin.hooks.cancel'), kind: 'ghost', onClick: () => resolve(false) },
          { label: t('admin.ecology.text_230'), kind: 'primary', onClick: () => resolve(true) },
        ], onClose: () => resolve(false) });
      });
      if (!ok) return;
      try {
        const data = await api('/api/fish/hotspots?loc=' + encodeURIComponent(loc));
        let fishes = 0, cells = 0;
        for (const row of (data.rows || [])) {
          if (!keys.includes(row.fish_key)) continue;
          let cfg = S.cfg.get(row.fish_key);
          if (!cfg) { cfg = freshCfg(row.fish_key); S.cfg.set(row.fish_key, cfg); }
          if (cfg.mode !== 'area') cfg.mode = 'area';
          const w = clampW(cfg.weight);
          let changed = false;
          for (const sp of (row.spots || [])) {
            for (const ck of hotspotCells(sp.spot, sp.catches)) {
              if (cfg.cells.get(ck) !== w) { cfg.cells.set(ck, w); cells++; changed = true; }
            }
          }
          if (changed) { cfg.touched = true; fishes++; }
        }
        if (!fishes) { toast(t('admin.ecology.text_231'), 'bad'); return; }
        markDirty(); drawPaint(); if (refreshProps) refreshProps(); updateSideStats();
        toast(t('admin.ecology.text_232', { v0: fishes, v1: cells }));
      } catch (e) { toast(errText(e), 'bad'); }
    }, 'sm', { title: t('admin.ecology.text_233') });
    const saveBtn = btn(t('admin.bait.save_5'), saveAll, 'primary');
    const clearWaterBtn = btn(t('admin.ecology.text_235'), async () => {
      const ok = await new Promise((resolve) => dialog({ title: t('admin.ecology.text_236'), desc: t('admin.ecology.text_237'), actions: [
        { label: t('admin.hooks.cancel'), kind: 'ghost', onClick: () => resolve(false) },
        { label: t('admin.ecology.text_238'), kind: 'danger', onClick: () => resolve(true) },
      ], onClose: () => resolve(false) }));
      if (!ok) return;
      try {
        await post('/api/fish/water', { loc, cells: [] });
        await loadWater();
        toast(t('admin.ecology.text_239'));
      } catch (e) { toast(errText(e), 'bad'); }
    }, 'danger sm', { icon: 'trash' });
    const waterSaveBtn = btn(t('admin.ecology.text_240'), saveWater, 'primary sm');
    const waterVisBtn = btn(S.waterVisible ? t('admin.ecology.text_241') : t('admin.ecology.text_242'), () => {
      S.waterVisible = !S.waterVisible;
      waterVisBtn.textContent = S.waterVisible ? t('admin.ecology.text_241') : t('admin.ecology.text_242');
      waterVisBtn.classList.toggle('primary', S.waterVisible);
      drawWater();
    }, S.waterVisible ? 'sm primary' : 'sm', { title: t('admin.ecology.text_243') });

    // 整图配置导入/导出：导出写到地图贴图同级的 ref/fish_paint 或 ref/water_paint，
    // 导入读本地 JSON 并覆盖当前地图；两种画笔共用这组按钮，按 format 分流。
    const fileInput = h('input', { type: 'file', accept: '.json,application/json', style: { display: 'none' } });
    fileInput.addEventListener('change', async (e) => {
      const f = e.target.files && e.target.files[0];
      if (!f) return;
      let payload;
      try {
        payload = JSON.parse(await f.text());
      } catch (err) { toast(t('admin.ecology.text_244') + errText(err), 'bad'); e.target.value = ''; return; }
      const fishFile = payload && payload.format === 'rf4-fish-paint';
      const waterFile = payload && payload.format === 'rf4-water-paint';
      if (!fishFile && !waterFile) { toast(t('admin.ecology.text_245'), 'bad'); e.target.value = ''; return; }
      const ok = await new Promise((resolve) => dialog({
        title: t('admin.ecology.text_246'),
        desc: t('admin.ecology.text_247', { v0: f.name, v1: fishFile ? t('admin.ecology.text_248') : t('admin.shop.waters_4'), v2: loc }),
        actions: [
          { label: t('admin.hooks.cancel'), kind: 'ghost', onClick: () => resolve(false) },
          { label: t('admin.ecology.text_249'), kind: 'danger', onClick: () => resolve(true) },
        ],
        onClose: () => resolve(false),
      }));
      e.target.value = '';
      if (!ok) return;
      try {
        const res = await post(fishFile ? '/api/fish/paint/import' : '/api/fish/water/import', { loc, bundle: payload });
        if (fishFile) {
          if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; }
          S.dirty = false;
          await reload();
          refreshProps(); refreshList(); drawPaint(); drawActive(); updateSideStats();
          toast(t('admin.ecology.text_250', { v0: res.rows ?? 0 }));
        } else {
          S.waterDirty = false;
          await loadWater();
          await reload();
          toast(t('admin.ecology.text_251', { v0: res.cells ?? 0, v1: Number(res.trim_cells) ? t('admin.ecology.text_252', { v0: res.trim_cells }) : '' }));
        }
        refreshInspectIfOpen();
      } catch (err) { toast(errText(err), 'bad'); }
    });
    const exportBtn = btn(t('admin.ecology.text_253'), async () => {
      try {
        const url = (isWater ? '/api/fish/water/export?loc=' : '/api/fish/paint/export?loc=') + encodeURIComponent(loc);
        const res = await api(url);
        toast(t('admin.ecology.text_254', { v0: res.file, v1: res.path }));
      } catch (err) { toast(errText(err), 'bad'); }
    }, 'sm', { title: t('admin.ecology.text_255') });
    const importBtn = btn(t('admin.ecology.text_256'), () => fileInput.click(), 'sm', { title: t('admin.ecology.text_257') });
    if (isWater) {
      actions.replaceChildren(waterSaveBtn, clearWaterBtn, exportBtn, importBtn, fileInput);
      side.replaceChildren(
        h('div', { class: 'zside-head' }, h('b', { class: 'grow', text: t('admin.ecology.text_258') }), badge(tr(loc))),
        h('div', { class: 'zside-body' }, waterPanel,
          callout('info', t('admin.ecology.text_259'))));
    } else {
      actions.replaceChildren(saveBtn, resetBtn, syncBtn, hotBtn,
        h('div', { class: 'zmap-action-sep' }), exportBtn, importBtn, fileInput, waterVisBtn);
      const fishPane = h('div', { class: 'zside-body', style: { display: S.rightTab === 'fish' ? '' : 'none' } },
          h('div', { class: 'zsec' }, h('div', { class: 'zsec-title', text: t('admin.ecology.text_260') }, statsEl), search, h('div', { class: 'card' }, list)),
          props,
          zoneSec,
          callout('info', h('div', { style: { display: 'grid', gap: '6px' } },
            h('div', { text: t('admin.ecology.text_261', { v0: W_MAX, v1: W_MAX }) }),
            h('div', { text: t('admin.ecology.text_262') }),
            h('div', { text: t('admin.ecology.text_263') }),
            h('div', { text: t('admin.ecology.text_264') }),
            h('div', { text: t('admin.ecology.text_265') }),
            h('div', { text: t('admin.ecology.text_266') }),
            h('div', { text: t('admin.ecology.text_267') }),
          )));
      // 页签直接在右侧栏顶部自绘：不依赖通用 .tabs 样式，保证「鱼饵」始终可见可点。
      const rightTabBtns = {};
      const paintRightTabs = () => {
        for (const [k, btnEl] of Object.entries(rightTabBtns)) {
          const on = k === S.rightTab;
          btnEl.classList.toggle('on', on);
          btnEl.setAttribute('aria-selected', String(on));
          btnEl.style.background = on ? 'var(--accent)' : 'var(--surface-3)';
          btnEl.style.color = on ? 'var(--accent-ink)' : 'var(--text-2)';
        }
      };
      const switchRightTab = (v) => {
        S.rightTab = v;
        fishPane.style.display = v === 'fish' ? '' : 'none';
        baitPane.style.display = v === 'bait' ? '' : 'none';
        paintRightTabs();
        if (v === 'bait') loadBaitItems();
      };
      const rightTabBtn = (key, label, iconPath, title) => (rightTabBtns[key] = h('button', {
        type: 'button', role: 'tab', class: 'on', title, 'aria-selected': 'true',
        style: { flex: '1', height: '34px', display: 'flex', gap: '7px', alignItems: 'center', justifyContent: 'center',
          border: '0', borderRadius: '7px', fontWeight: '600', cursor: 'pointer' },
        onclick: () => switchRightTab(key),
      }, svg(iconPath, 16), h('span', { text: label })));
      const rightTabs = h('div', {
        class: 'zmap-right-tabs', role: 'tablist',
        style: { flex: 'none', display: 'flex', gap: '6px', padding: '8px 12px', borderBottom: '1px solid var(--line)', background: 'var(--surface-2)' },
      },
        rightTabBtn('fish', t('admin.players.fish_2'), SVG.fishSingle, t('admin.ecology.text_269')),
        rightTabBtn('bait', t('admin.ecology.text_270'), SVG.bait, t('admin.ecology.text_271')));
      paintRightTabs();
      side.replaceChildren(
        h('div', { class: 'zside-head' }, h('b', { class: 'grow', text: t('admin.ecology.text_272') }), badge(tr(loc))),
        rightTabs, fishPane, baitPane);
    }
  }

  function confirmClear() {
    return new Promise((resolve) => {
      let settled = false;
      const done = (v) => { if (!settled) { settled = true; resolve(v); } };
      dialog({ title: t('admin.ecology.text_273'), desc: t('admin.ecology.text_274'), actions: [
        { label: t('admin.hooks.cancel'), kind: 'ghost', onClick: () => done(false) },
        { label: t('admin.zones.empty'), kind: 'danger', onClick: () => done(true) },
      ], onClose: () => done(false) });
    });
  }

  async function saveAll() {
    // 兜底保存：正常改动已由 markDirty 自动写库，这里处理自动保存尚未完成的尾部改动。
    if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; }
    const saveSeq = S.changeSeq || 0;
    // 只保存真正改过的鱼。只选中查看属性生成的占位配置（touched=false）不发；
    // 切成区域却没涂格子的配置后端会拒绝（至少要涂一个格子），必须跳过或改删。
    const toSave = [], toDelete = [];
    for (const [key, cfg] of S.cfg) {
      if (!cfg.touched) continue;
      if (cfg.mode === 'area' && !cfg.cells.size) {
        // 分了组但还没涂格子的鱼：退回全域保存，保住分组字段，下次涂色会自动切回区域。
        if (cfg.group) { cfg.mode = 'global'; toSave.push([key, cfg]); }
        else if (cfg.persisted) toDelete.push(key);
        else S.cfg.delete(key);
        continue;
      }
      toSave.push([key, cfg]);
    }
    if (!toSave.length && !toDelete.length) { toast(t('admin.ecology.text_276'), 'bad'); return; }
    try {
      for (const [key, cfg] of toSave) {
        await post('/api/fish/paint', cfgBody(key, cfg));
        cfg.persisted = true;
      }
      for (const key of toDelete) {
        await post('/api/fish/paint/delete', { loc, fish_key: key });
        S.cfg.delete(key);
      }
      if (saveSeq !== (S.changeSeq || 0)) {
        S.dirty = true;
        toast(t('admin.ecology.text_277'), 'warn');
        return;
      }
      S.dirty = false;
      refreshProps(); refreshList(); drawPaint(); drawActive(); updateSideStats();
      refreshInspectIfOpen();
      toast(t('admin.ecology.text_278', { v0: toSave.length, v1: toDelete.length ? t('admin.ecology.text_279') + toDelete.length + t('admin.ecology.text_280') : '' }));
    } catch (e) { toast(errText(e), 'bad'); }
  }

  async function reload() {
    const [data, boostData] = await Promise.all([
      api('/api/fish/paint?loc=' + encodeURIComponent(loc)).catch(() => ({ rows: [] })),
      api('/api/fish/paint/boosts?loc=' + encodeURIComponent(loc)).catch(() => ({ rows: {} })),
    ]);
    S.boosts = boostData && boostData.rows ? boostData.rows : {};
    fishPresetW.clear();
    for (const [key, w] of Object.entries(data.presets || {})) fishPresetW.set(key, Number(w));
    S.cfg.clear();
    for (const p of (data.rows || [])) {
      const cells = new Map();
      for (const c of (p.cells || [])) cells.set(cellKey(c[0], c[1]), clampW(c[2]));
      const points = new Set();
      for (const c of (p.zone_points || [])) points.add(cellKey(c[0], c[1]));
      const zoneCells = new Set();
      for (const c of (p.zone_cells || [])) zoneCells.add(cellKey(c[0], c[1]));
      const zoneEnabled = typeof p.zone_enabled === 'boolean' ? p.zone_enabled : (p.mode === 'area');
      S.cfg.set(p.fish_key, { mode: p.mode, weight: clampW(p.weight), color: p.color || autoColor(p.fish_key),
        deep_min_m: p.deep_min_m, cells, zoneCells, touched: true, persisted: true,
        group: p.group || '', zoneEnabled, points });
    }
    if (S.active && !S.cfg.has(S.active)) { /* 仍可编辑新鱼 */ }
  }

  paintViewBar();
  // 先按当前视图渲染右侧配置区与操作按钮，再设默认工具（活动区/热点区=箭头，水域=画笔）。
  switchView(S.ecoView);
  await reload();
  await loadWater();
  drawPaint();

  let mapArea;
  if (canDraw) mapArea = h('div', { class: 'zmap-main' }, viewBar, mapBox);
  else mapArea = h('div', { class: 'zmap-main' }, viewBar,
    callout('info', kind === 'sea' ? t('admin.ecology.text_281') : t('admin.ecology.text_282')));
  // VS 官方 theme-aerial.css 把 .zmap 强制改成单列，右侧详情栏会掉到底部；
  // 用专用 eco-zmap 类配合 app.css 末尾的兼容覆盖层，保证地图+右侧详情始终两列。
  return h('div', { class: 'zmap eco-zmap' + (canDraw ? '' : ' no-map') }, mapArea, inspectBox, side);
}
