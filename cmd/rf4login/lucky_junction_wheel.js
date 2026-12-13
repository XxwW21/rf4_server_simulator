/* global Process, Interceptor, NativeFunction, Memory, ptr */
'use strict';

const luckyBoardSize = 24;
const luckyWheelTitle = '挪威海老虎机*幸运转盘';
const luckyBoardLoop = [
  ...Array.from({ length: 7 }, (_, column) => [column, 0]),
  ...Array.from({ length: 5 }, (_, row) => [6, row + 1]),
  ...Array.from({ length: 7 }, (_, column) => [6 - column, 6]),
  ...Array.from({ length: 5 }, (_, row) => [0, 5 - row]),
];
function luckyMoney(amount) {
  const minor = BigInt(amount);
  const absolute = minor < 0n ? -minor : minor;
  return (minor < 0n ? '-' : '') + (absolute / 100n) + '.' + String(absolute % 100n).padStart(2, '0');
}

function luckyCanAfford(view) {
  return BigInt(view.goldBalanceMinor) >= BigInt(view.goldCostMinor);
}

function luckyPrizeMoney(prize) {
  const rewards = [];
  if (prize.silverMinor > 0) rewards.push(luckyMoney(prize.silverMinor) + ' 银币');
  if (prize.goldMinor > 0) rewards.push(luckyMoney(prize.goldMinor) + ' 金币');
  return rewards.join(' + ');
}

function luckyItemText(item) {
  return (item.name || item.itemId) + ' ×' + item.qty;
}

function luckyPrizeSummary(prize) {
  const items = prize.items ?? [];
  const itemText = items.length ? luckyItemText(items[0]) + (items.length > 1 ? ' 等' + items.length + '种' : '') : '';
  return [luckyPrizeMoney(prize), itemText].filter(Boolean).join(' + ') || '未中奖';
}

function luckyProbability(weight, total) {
  const percent = 100 * weight / total;
  const digits = percent > 0 && percent < .01 ? 4 : 2;
  return percent.toFixed(digits) + '%';
}

function createLuckyJunctionWheel(game, show, request) {
  let ui, page, queued, pending, sending = false, lastResult;
  let serial = Date.now() >>> 0;

  function tick() {
    if (queued) {
      const dead = queued;
      queued = null;
      dead.dispose();
    }
    page?.paint(Date.now());
  }

  async function spin(current) {
    if (sending || current.state.animation || current.state.blocked) return;
    const view = current.view;
    if (!pending && (!view.enabled || !luckyCanAfford(view))) return;
    if (!pending) pending = { call: { action: 'spin', callId: (serial = (serial + 1) >>> 0 || 1),
      revision: view.revision, currency: 'gold', mixedRewards: true, weightedOdds: true }, view };
    sending = true;
    current.state.message = '正在抽奖…';
    try {
      const call = pending.call;
      const reply = await request(call);
      if (reply.error) {
        current.state.message = reply.error;
        if (!reply.retryable) {
          pending = null;
          current.state.blocked = true;
        }
        return;
      }
      const expectedPrize = view.prizes[reply.index];
      if (!Number.isInteger(reply.index) || !expectedPrize ||
          !Number.isInteger(reply.slot) || view.slots[reply.slot] !== reply.index ||
          view.slotWeights[reply.slot] <= 0 ||
          reply.prize?.label !== expectedPrize.label || reply.prize.silverMinor !== expectedPrize.silverMinor ||
          reply.prize.goldMinor !== expectedPrize.goldMinor ||
          reply.prize.probabilityBps !== expectedPrize.probabilityBps ||
          JSON.stringify(reply.prize.items ?? []) !== JSON.stringify(expectedPrize.items ?? []) ||
          (expectedPrize.items?.length && !/^[1-9]\d*$/.test(String(reply.mailId))) ||
          reply.goldCostMinor !== view.goldCostMinor || !/^\d+$/.test(String(reply.goldBalanceMinor))) {
        throw Error('抽奖回执与当前奖池不一致');
      }
      pending = null;
      view.goldBalanceMinor = reply.goldBalanceMinor;
      const from = Math.max(0, current.state.highlight);
      const steps = 2 * luckyBoardSize + (reply.slot - from + luckyBoardSize) % luckyBoardSize;
      lastResult = reply.prize;
      current.state.animation = { at: Date.now(), from, steps, reply };
      current.state.message = '沿奖格转圈中…';
    } catch (_) {
      current.state.message = '连接中断，请重试同一笔抽奖。';
    } finally {
      sending = false;
    }
  }

  return async () => {
    let view;
    try {
      view = pending?.view ?? await request({ action: 'open', currency: 'gold', mixedRewards: true, weightedOdds: true });
    } catch (_) {
      return show({ title: luckyWheelTitle, detail: '暂时无法读取奖池，请稍后重试。' });
    }
    if (view.error || !Array.isArray(view.prizes) || view.prizes.length < 2 || view.prizes.length > luckyBoardSize ||
        !Array.isArray(view.slots) || view.slots.length !== luckyBoardSize ||
        !Number.isSafeInteger(view.goldCostMinor) || view.goldCostMinor <= 0 || !/^\d+$/.test(String(view.goldBalanceMinor))) {
      return show({ title: luckyWheelTitle, detail: view.error || '金币场暂时不可用。' });
    }
    if (!view.slotWeights && !view.prizes.some(prize => prize.probabilityBps != null)) {
      view.slotWeights = view.slots.map(index => index < 0 ? 0 : 1);
    }
    if (!Array.isArray(view.slotWeights) || view.slotWeights.length !== luckyBoardSize ||
        view.slotWeights.some((weight, index) => !Number.isInteger(weight) || weight < 0 || weight > 10000 ||
          (view.slots[index] < 0 && weight !== 0)) || !view.slotWeights.some(weight => weight > 0)) {
      return show({ title: luckyWheelTitle, detail: '暂时无法读取中奖概率，请重新打开老虎机。' });
    }
    let current;
    try {
      await show({ title: luckyWheelTitle, detail: '载入转盘…', mount(box) {
        if (!ui) {
          ui = initializeLuckyWheelUI(game);
          // UIPanel.LateUpdate runs on the Unity thread, including modal layout and queued network results.
          Interceptor.attach(game.base.add(0xa420e0), { onEnter: tick });
        }
        current = ui.mount(box, view, () => void spin(current), () => Boolean(pending),
          () => sending, lastResult);
        page = current;
      } });
    } finally {
      if (current && page === current) {
        page = null;
        queued = current;
      }
    }
  };
}

function initializeLuckyWheelUI(game) {
  const nil = ptr(0), utf8 = Memory.allocUtf8String;
  const bind = (name, ret, args) => new NativeFunction(game.getExportByName('il2cpp_' + name), ret, args);
  const domain = bind('domain_get', 'pointer', [])();
  const count = Memory.alloc(8);
  const assemblies = bind('domain_get_assemblies', 'pointer', ['pointer', 'pointer'])(domain, count);
  const imageOf = bind('assembly_get_image', 'pointer', ['pointer']);
  const imageName = bind('image_get_name', 'pointer', ['pointer']);
  const images = new Map();
  for (let i = 0; i < count.readU64().toNumber(); i++) {
    const image = imageOf(assemblies.add(i * Process.pointerSize).readPointer());
    images.set(imageName(image).readCString(), image);
  }
  const findClass = bind('class_from_name', 'pointer', ['pointer', 'pointer', 'pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const getMethods = bind('class_get_methods', 'pointer', ['pointer', 'pointer']);
  const methodName = bind('method_get_name', 'pointer', ['pointer']);
  const methodParam = bind('method_get_param', 'pointer', ['pointer', 'uint']);
  const methodArgc = bind('method_get_param_count', 'uint', ['pointer']);
  const typeName = bind('type_get_name', 'pointer', ['pointer']);
  const classType = bind('class_get_type', 'pointer', ['pointer']);
  const typeObject = bind('type_get_object', 'pointer', ['pointer']);
  const allocate = bind('object_new', 'pointer', ['pointer']);
  const stringNew = bind('string_new', 'pointer', ['pointer']);
  const resolve = bind('resolve_icall', 'pointer', ['pointer']);
  const text = value => stringNew(utf8(value));

  function klass(image, namespace, name) {
    const type = findClass(images.get(image + '.dll'), utf8(namespace), utf8(name));
    if (type.isNull()) throw Error('缺少原生转盘组件 ' + name);
    return type;
  }
  const core = name => klass('UnityEngine.CoreModule', 'UnityEngine', name);
  const ngui = name => klass('Assembly-CSharp', '', name);
  const typeOf = type => typeObject(classType(type));

  function native(info, name, ret, args) {
    if (info.isNull() || info.readPointer().isNull()) throw Error('缺少原生转盘方法 ' + name);
    const fn = new NativeFunction(info.readPointer(), ret, [...args, 'pointer']);
    return (...values) => fn(...values, info);
  }
  const method = (owner, name, count, ret, args) => native(findMethod(owner, utf8(name), count), name, ret, args);
  function overload(owner, name, signature, ret, args) {
    const cursor = Memory.alloc(8).writePointer(nil);
    for (let info = getMethods(owner, cursor); !info.isNull(); info = getMethods(owner, cursor)) {
      if (methodName(info).readCString() !== name || methodArgc(info) !== signature.length) continue;
      if (signature.every((type, index) => typeName(methodParam(info, index)).readCString() === type)) {
        return native(info, name, ret, args);
      }
    }
    throw Error('缺少原生转盘方法 ' + name);
  }
  function engine(name, ret, args) {
    const address = resolve(utf8('UnityEngine.' + name));
    if (address.isNull()) throw Error('缺少 Unity 方法 ' + name);
    return new NativeFunction(address, ret, args);
  }

  const label = ngui('UILabel'), widget = ngui('UIWidget'), panel = ngui('UIPanel');
  const textureWidget = ngui('UITexture'), listener = ngui('UIEventListener');
  const collider = klass('UnityEngine.PhysicsModule', 'UnityEngine', 'BoxCollider');
  const button = klass('Assembly-CSharp', 'RF4.Client.UI', 'RUIButton');
  const gameObject = core('GameObject'), texture = core('Texture2D');
  const labelType = typeOf(label), textureType = typeOf(textureWidget);
  const listenerType = typeOf(listener), colliderType = typeOf(collider);
  const buttonType = typeOf(button), panelType = typeOf(panel);
  const getObject = engine('Component::get_gameObject', 'pointer', ['pointer']);
  const transform = engine('GameObject::get_transform', 'pointer', ['pointer']);
  const getParent = engine('Transform::GetParent', 'pointer', ['pointer']);
  const setParent = engine('Transform::SetParent', 'void', ['pointer', 'pointer', 'bool']);
  const setPosition = engine('Transform::set_localPosition_Injected', 'void', ['pointer', 'pointer']);
  const setScale = engine('Transform::set_localScale_Injected', 'void', ['pointer', 'pointer']);
  const create = engine('GameObject::Internal_CreateGameObject', 'void', ['pointer', 'pointer']);
  const active = engine('GameObject::SetActive', 'void', ['pointer', 'bool']);
  const getActive = engine('GameObject::get_activeInHierarchy', 'bool', ['pointer']);
  const getLayer = engine('GameObject::get_layer', 'int', ['pointer']);
  const setLayer = engine('GameObject::set_layer', 'void', ['pointer', 'int']);
  const add = engine('GameObject::Internal_AddComponentWithType', 'pointer', ['pointer', 'pointer']);
  const get = engine('GameObject::GetComponent', 'pointer', ['pointer', 'pointer']);
  const setColliderSize = engine('BoxCollider::set_size_Injected', 'void', ['pointer', 'pointer']);
  const components = engine('GameObject::GetComponentsInternal', 'pointer',
    ['pointer', 'pointer', 'bool', 'bool', 'bool', 'bool', 'pointer']);
  const destroy = method(core('Object'), 'Destroy', 1, 'void', ['pointer']);
  const alive = method(core('Object'), 'op_Implicit', 1, 'bool', ['pointer']);
  const construct = overload(texture, '.ctor', ['System.Int32', 'System.Int32', 'UnityEngine.TextureFormat', 'System.Boolean'],
    'void', ['pointer', 'int', 'int', 'int', 'bool']);
  const raw = overload(texture, 'LoadRawTextureData', ['System.IntPtr', 'System.Int32'],
    'void', ['pointer', 'pointer', 'int']);
  const apply = method(texture, 'Apply', 2, 'void', ['pointer', 'bool', 'bool']);
  const loadResource = overload(core('Resources'), 'Load', ['System.String', 'System.Type'],
    'pointer', ['pointer', 'pointer']);
  const textureWidth = method(texture, 'get_width', 0, 'int', ['pointer']);
  const textureHeight = method(texture, 'get_height', 0, 'int', ['pointer']);
  const getSides = method(panel, 'GetSides', 1, 'pointer', ['pointer', 'pointer']);
  const frameCount = method(core('Time'), 'get_frameCount', 0, 'int', []);
  const setter = (owner, name, type = 'int') => method(owner, 'set_' + name, 1, 'void', ['pointer', type]);
  const mainTexture = setter(textureWidget, 'mainTexture', 'pointer');
  const widthHeight = method(widget, 'SetDimensions', 2, 'void', ['pointer', 'int', 'int']);
  const depth = setter(widget, 'depth'), color = setter(widget, 'color', 'pointer');
  const pivot = setter(widget, 'pivot');
  const alpha = setter(widget, 'alpha', 'float');
  const widgetType = typeOf(widget);
  const font = method(label, 'get_ambigiousFont', 0, 'pointer', ['pointer']);
  const setFont = setter(label, 'ambigiousFont', 'pointer');
  const size = setter(label, 'fontSize'), encoding = setter(label, 'supportEncoding', 'bool');
  const overflow = setter(label, 'overflowMethod'), align = setter(label, 'alignment');
  const setText = setter(label, 'text', 'pointer');
  const trigger = method(button, 'Trigger', 0, 'void', ['pointer']);
  const click = findMethod(listener, utf8('OnClick'), 0);
  const clicks = new Map();
  if (click.isNull() || click.readPointer().isNull()) throw Error('缺少原生按钮事件');
  // Keep the original NGUI event dispatch and add the two actions for this view.
  const savedClick = Interceptor.replaceFast(click.readPointer(), new NativeCallback((self, info) => {
    originalClick(self, info);
    clicks.get(self.toString())?.();
  }, 'void', ['pointer', 'pointer']));
  const originalClick = new NativeFunction(savedClick, 'void', ['pointer', 'pointer']);

  const vec = Memory.alloc(16);
  function vector(x, y, z) {
    vec.writeFloat(x).add(4).writeFloat(y).add(4).writeFloat(z);
    return vec;
  }
  function tint(values) {
    const rgba = Memory.alloc(16);
    values.forEach((value, i) => rgba.add(i * 4).writeFloat(value));
    return rgba;
  }
  const white = tint([.97, .96, .92, 1]);
  const warm = tint([.95, .81, .49, 1]);
  const muted = tint([.73, .78, .8, 1]);
  const background = tint([.105, .105, .092, 1]);
  const inner = tint([.105, .143, .136, 1]);
  const gold = tint([.74, .56, .27, 1]);
  const green = tint([.58, .73, .26, 1]);
  const disabled = tint([.24, .27, .28, 1]);
  const dark = tint([.08, .11, .04, 1]);
  const tileBackground = tint([.122, .156, .18, 1]);
  const tileLine = tint([.27, .34, .39, 1]);
  const tileWin = tint([.9, .72, .31, 1]);
  const tileHot = tint([.26, .37, .31, 1]);
  const corner = tint([.22, .18, .11, 1]);
  const resultBackground = tint([.18, .147, .1, 1]);
  const faded = tint([.52, .6, .61, .55]);
  const previewType = typeOf(texture);
  const silverCoin = loadResource(text('previews/s_coin'), previewType);

  function makeObject(name, parent, layer, x, y) {
    const obj = allocate(gameObject);
    if (obj.isNull()) throw Error('无法创建转盘节点');
    create(obj, text(name));
    active(obj, 0);
    setLayer(obj, layer);
    setParent(transform(obj), parent, 0);
    setPosition(transform(obj), vector(x, y, 0));
    return obj;
  }
  function makeTexture(w, h, pixels) {
    const result = allocate(texture), buffer = Memory.alloc(pixels.length);
    construct(result, w, h, 4, 0); // RGBA32
    buffer.writeByteArray(pixels);
    raw(result, buffer, pixels.length);
    apply(result, 0, 1);
    return result;
  }

  return { mount(box, view, spin, retry, isSending, previous) {
    const parent = getObject(box);
    const face = font(box.add(120).readPointer());
    if (face.isNull()) throw Error('游戏尚未加载界面字体');
    const layer = getLayer(parent);
    const root = makeObject('Lucky Junction Wheel', transform(parent), layer, 0, 0);
    const rootTransform = transform(root);
    const whites = makeTexture(8, 8, new Uint8Array(8 * 8 * 4).fill(255));
    const totalWeight = view.slotWeights.reduce((total, weight) => total + weight, 0);
    const boardWidth = 1140, boardHeight = 770;
    const keys = [];
    const itemPreviews = new Map();

    function itemPreview(id) {
      if (itemPreviews.has(id)) return itemPreviews.get(id);
      const surface = loadResource(text('previews/' + id), previewType);
      let preview = null;
      if (!surface.isNull()) {
        const width = textureWidth(surface), height = textureHeight(surface);
        if (width > 0 && height > 0) {
          const scale = Math.min(92 / width, 36 / height);
          preview = { surface, width: Math.max(1, Math.round(width * scale)), height: Math.max(1, Math.round(height * scale)) };
        }
      }
      itemPreviews.set(id, preview);
      return preview;
    }

    function rectangle(name, parent, x, y, w, h, z, surface, paint) {
      const obj = makeObject(name, parent, layer, x, y);
      const element = add(obj, textureType);
      mainTexture(element, surface);
      pivot(element, 4); // Center
      widthHeight(element, w, h);
      depth(element, z);
      color(element, paint);
      active(obj, 1);
      return { obj, element };
    }
    function words(parent, value, x, y, w, h, pixels, paint, alignment = 2) {
      const obj = makeObject('Text', parent, layer, x, y);
      const element = add(obj, labelType);
      setFont(element, face);
      encoding(element, 0);
      size(element, pixels);
      overflow(element, 0); // ShrinkContent
      align(element, alignment);
      pivot(element, 4);
      widthHeight(element, w, h);
      depth(element, 94);
      color(element, paint);
      setText(element, text(value));
      active(obj, 1);
      return element;
    }
    function hotspot(obj, w, h, action) {
      const hit = add(obj, colliderType);
      setColliderSize(hit, vector(w, h, 1));
      const callback = add(obj, listenerType);
      const key = callback.toString();
      clicks.set(key, action);
      keys.push(key);
    }
    function framed(name, x, y, w, h, border, paint) {
      const shell = rectangle(name, rootTransform, x, y, w, h, 84, whites, border);
      const inset = rectangle(name + ' fill', transform(shell.obj), 0, 0, w - 4, h - 4, 85, whites, paint);
      return { obj: shell.obj, edge: shell.element, fill: inset.element };
    }
    function control(name, caption, x, y, w, h, paint, ink, pixels, action) {
      const button = rectangle(name, rootTransform, x, y, w, h, 90, whites, paint);
      const label = words(transform(button.obj), caption, 0, 0, w - 10, h - 4, pixels, ink);
      hotspot(button.obj, w, h, action);
      return { ...button, caption: label };
    }

    const frame = rectangle('Board outline', rootTransform, 0, 0, boardWidth, boardHeight, 79, whites, gold);
    hotspot(frame.obj, boardWidth, boardHeight, () => {});
    rectangle('Board background', rootTransform, 0, 0, boardWidth - 5, boardHeight - 5, 80, whites, background);
    rectangle('Center outline', rootTransform, 0, 0, 756, 501, 81, whites, green);
    rectangle('Center background', rootTransform, 0, 0, 752, 497, 82, whites, inner);
    framed('Heading', 0, 213, 728, 50, gold, tileBackground);
    words(rootTransform, luckyWheelTitle, -39, 213, 617, 42, 29, white, 1);
    framed('Currency', -282, 151, 164, 44, gold, corner);
    words(rootTransform, '金币场', -282, 151, 150, 38, 22, warm);
    framed('Account', 188, 151, 352, 44, tileLine, tileBackground);
    const balance = words(rootTransform, '', 188, 151, 322, 38, 22, warm, 3);
    framed('Result', 0, 11, 728, 190, gold, resultBackground);
    const status = words(rootTransform, '', 0, 50, 676, 66, 27, warm);
    const detail = words(rootTransform, '', 0, -12, 676, 38, 17, muted);
    const mailDetail = words(rootTransform, '', 0, -53, 676, 42, 17, muted);
    const tiles = luckyBoardLoop.map(([column, row], index) => {
      const prize = view.prizes[view.slots[index]];
      const isCorner = index % 6 === 0;
      const border = isCorner && prize ? gold : tileLine;
      const base = isCorner && prize ? corner : tileBackground;
      const tile = framed('Prize tile ' + (index + 1), (column - 3) * 155, (3 - row) * 102, 150, 97, border, base);
      const at = transform(tile.obj);
      const number = words(at, String(index + 1).padStart(2, '0'), -53, 33, 27, 23, 13, muted);
      const items = prize?.items ?? [];
      const money = prize ? luckyPrizeMoney(prize) : '';
      const preview = items.length === 1 ? itemPreview(items[0].itemId) : null;
      if (preview) {
        rectangle('Item preview', at, 0, 22, preview.width, preview.height, 86, preview.surface, white);
      } else if (prize && !items.length && !silverCoin.isNull()) {
        rectangle('Coin', at, 0, 18, 41, 41, 86, silverCoin, prize.goldMinor > 0 ? warm : money ? white : faded);
      }
      const itemText = items.length ? luckyItemText(items[0]) + (items.length > 1 ? ' 等' + items.length + '种' : '') : '';
      const rewardY = preview ? (money ? -6 : -15) : (items.length ? 9 : -15);
      const reward = words(at, prize ? (itemText || money || '未中奖') : '—',
        0, rewardY, 132, preview ? 17 : items.length ? 40 : 27, preview ? 15 : 17, prize ? white : muted);
      const payment = words(at, itemText ? money : '', 0, preview ? -20 : -18, 138, preview ? 14 : 18, 12, muted);
      const chance = words(at, prize ? luckyProbability(view.slotWeights[index], totalWeight) : '', 0, -36, 137, 18, 14, warm);
      return { ...tile, border, base, reward, payment, number, chance, available: Boolean(prize) };
    });
    const message = !view.enabled ? '抽奖暂未开放。'
      : !luckyCanAfford(view) && !retry() ? '金币不足。'
      : previous ? '上次结果 · ' + luckyPrizeSummary(previous)
      : '等待抽奖';
    const state = {
      message,
      highlight: -1, animation: null, blocked: !view.enabled && !retry(),
    };
    const spinControl = control('抽一次', '开始转圈', 0, -155, 384, 56, green, dark, 27, spin);
    let closeRequested = false;
    control('关闭', '×', 337, 213, 45, 43, disabled, white, 28, () => { closeRequested = true; });
    const originalBackground = box.add(112).readPointer();
    const container = getParent(transform(getObject(originalBackground)));
    const containerWidget = get(getObject(container), widgetType);
    if (!containerWidget.isNull()) alpha(containerWidget, 0);
    alpha(box.add(136).readPointer(), 0);
    active(root, 1);

    let screenPanel = nil;
    for (let node = transform(parent); !node.isNull(); node = getParent(node)) {
      screenPanel = get(getObject(node), panelType);
      if (!screenPanel.isNull()) break;
    }
    let lastKey, lastFrame, painted = -1, marked = false, fittedScale, fitAt = 0;
    let resultText = '', mailText = '';
    function fit(now) {
      if (screenPanel.isNull() || now < fitAt) return;
      fitAt = now + 250;
      const bounds = getSides(screenPanel, transform(parent));
      if (bounds.isNull() || bounds.add(24).readU32() < 4) return;
      const width = bounds.add(56).readFloat() - bounds.add(32).readFloat();
      const height = bounds.add(48).readFloat() - bounds.add(72).readFloat();
      const scale = Math.min(1.16, .92 * width / boardWidth, .84 * height / boardHeight);
      if (Number.isFinite(scale) && scale > 0 && scale !== fittedScale) {
        fittedScale = scale;
        setScale(rootTransform, vector(scale, scale, 1));
      }
    }
    function mark(index, winner) {
      if (painted === index && marked === winner) return;
      if (painted >= 0) {
        const old = tiles[painted];
        color(old.edge, old.border);
        color(old.fill, old.base);
        color(old.reward, old.available ? white : muted);
        color(old.payment, muted);
        color(old.number, muted);
        color(old.chance, warm);
      }
      const tile = tiles[index];
      color(tile.edge, winner ? warm : green);
      color(tile.fill, winner ? tileWin : tileHot);
      color(tile.reward, winner ? dark : white);
      color(tile.payment, winner ? dark : muted);
      color(tile.number, winner ? dark : white);
      color(tile.chance, winner ? dark : warm);
      painted = index;
      marked = winner;
    }

    return { view, state,
      paint(now) {
        if (!alive(root) || !getActive(root)) return;
        const frame = frameCount();
        if (lastFrame === frame) return;
        lastFrame = frame;
        fit(now);
        if (closeRequested) {
          const stockButtons = components(parent, buttonType, 0, 1, 0, 0, nil);
          if (!stockButtons.isNull() && stockButtons.add(24).readU32() > 0) {
            closeRequested = false;
            trigger(stockButtons.add(32).readPointer());
            return;
          }
        }
        const turning = state.animation;
        if (turning) {
          const fraction = Math.min(1, (now - turning.at) / 2800);
          const passed = Math.floor(turning.steps * (1 - (1 - fraction) ** 2));
          state.highlight = (turning.from + passed) % luckyBoardSize;
          mark(state.highlight, fraction >= 1);
          if (fraction >= 1) {
            const { prize } = turning.reply;
            const money = luckyPrizeMoney(prize);
            const items = prize.items ?? [];
            state.message = '第 ' + (state.highlight + 1) + ' 格 · ' + (money || items.length ? '已中奖' : '未中奖');
            resultText = money ? '+' + money + '已到账' : '';
            mailText = items.length ? '请到游戏邮箱领取：' + items.map(luckyItemText).join('、') : '';
            state.animation = null;
          }
        }
        const canSpin = !state.blocked && !isSending() && !state.animation && (retry() || luckyCanAfford(view));
        const goldCost = view.goldCostMinor % 100 === 0 ? String(view.goldCostMinor / 100) : luckyMoney(view.goldCostMinor);
        const caption = retry() && !isSending() ? '重试本次抽奖' : '开始转圈（' + goldCost + ' 金币）';
        const displayedDetail = isSending() || state.animation ? '' : resultText;
        const displayedMail = isSending() || state.animation ? '' : mailText;
        const key = [canSpin, caption, state.message, view.goldBalanceMinor, displayedDetail, displayedMail].join('|');
        if (key === lastKey) return;
        lastKey = key;
        setText(spinControl.caption, text(caption));
        color(spinControl.element, canSpin ? green : disabled);
        color(spinControl.caption, canSpin ? dark : muted);
        setText(balance, text('金币余额  ' + luckyMoney(view.goldBalanceMinor)));
        setText(status, text(state.message));
        setText(detail, text(displayedDetail));
        setText(mailDetail, text(displayedMail));
      },
      dispose() {
        keys.forEach(key => clicks.delete(key));
        if (alive(root)) destroy(root);
        if (alive(whites)) destroy(whites);
      },
    };
  } };
}
