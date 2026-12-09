/* global Process, Interceptor, NativeFunction, Memory, ptr */
'use strict';

const luckyWheelColors = [
  [146, 57, 53], [36, 93, 87], [124, 89, 47], [72, 78, 115],
  [144, 65, 83], [44, 104, 116], [121, 89, 65], [71, 94, 67],
];
const luckyWheelTau = 2 * Math.PI;
const luckyWheelAngle = (index, count) => index * luckyWheelTau / count;
const luckyWheelWrap = angle => (angle % luckyWheelTau + luckyWheelTau) % luckyWheelTau;
function luckySilver(amount) {
  const minor = BigInt(amount);
  const absolute = minor < 0n ? -minor : minor;
  return (minor < 0n ? '-' : '') + (absolute / 100n) + '.' + String(absolute % 100n).padStart(2, '0');
}

function luckyWheelPixels(size, count) {
  const pixels = new Uint8Array(size * size * 4);
  const half = size / 2;
  const step = luckyWheelTau / count;
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const dx = x + .5 - half, dy = y + .5 - half;
      const radius = Math.hypot(dx, dy);
      if (radius >= half) continue;
      const angle = luckyWheelWrap(Math.atan2(dx, dy) + step / 2);
      const edge = angle % step;
      const divider = Math.min(edge, step - edge) * radius < 1.15;
      const color = radius > half - 7 ? [230, 185, 105]
        : radius > half - 11 || divider ? [83, 62, 42]
        : luckyWheelColors[Math.floor(angle / step) % count];
      pixels.set([...color, Math.round(255 * Math.min(1, half - radius))], (y * size + x) * 4);
    }
  }
  return pixels;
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
    if (!pending && (!view.enabled || view.balanceMinor < view.costMinor)) return;
    if (!pending) pending = { call: { action: 'spin', callId: (serial = (serial + 1) >>> 0 || 1), revision: view.revision }, view };
    sending = true;
    current.state.message = '正在抽奖…';
    try {
      const reply = await request(pending.call);
      if (reply.error) {
        current.state.message = reply.error;
        if (!reply.retryable) {
          pending = null;
          current.state.blocked = true;
        }
        return;
      }
      if (!Number.isInteger(reply.index) || reply.index < 0 || reply.index >= view.prizes.length ||
          reply.prize?.label !== view.prizes[reply.index].label ||
          reply.prize?.silverMinor !== view.prizes[reply.index].silverMinor ||
          reply.costMinor !== view.costMinor || !/^\d+$/.test(String(reply.balanceMinor))) {
        throw Error('抽奖回执与当前奖池不一致');
      }
      pending = null;
      view.balanceMinor = reply.balanceMinor;
      lastResult = reply;
      const from = current.state.rotation;
      const to = from + 4 * luckyWheelTau + luckyWheelWrap(luckyWheelAngle(reply.index, view.prizes.length) - from);
      current.state.animation = { at: Date.now(), from, to, reply };
      current.state.message = '转盘转动中…';
    } catch (_) {
      current.state.message = '连接中断，请重试同一笔抽奖。';
    } finally {
      sending = false;
    }
  }

  return async () => {
    let view;
    try {
      view = pending?.view ?? await request({ action: 'open' });
    } catch (_) {
      return show({ title: '老虎机抽奖', detail: '暂时无法读取奖池，请稍后重试。' });
    }
    if (view.error || !Array.isArray(view.prizes) || view.prizes.length < 2 || view.prizes.length > 8) {
      return show({ title: '老虎机抽奖', detail: view.error || '奖池暂时不可用。' });
    }
    let current;
    try {
      await show({ title: '老虎机抽奖', detail: '载入转盘…', mount(box) {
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

  const label = ngui('UILabel'), widget = ngui('UIWidget');
  const textureWidget = ngui('UITexture'), listener = ngui('UIEventListener');
  const collider = klass('UnityEngine.PhysicsModule', 'UnityEngine', 'BoxCollider');
  const button = klass('Assembly-CSharp', 'RF4.Client.UI', 'RUIButton');
  const gameObject = core('GameObject'), texture = core('Texture2D');
  const labelType = typeOf(label), textureType = typeOf(textureWidget);
  const listenerType = typeOf(listener), colliderType = typeOf(collider);
  const buttonType = typeOf(button);
  const getObject = engine('Component::get_gameObject', 'pointer', ['pointer']);
  const transform = engine('GameObject::get_transform', 'pointer', ['pointer']);
  const getParent = engine('Transform::GetParent', 'pointer', ['pointer']);
  const setParent = engine('Transform::SetParent', 'void', ['pointer', 'pointer', 'bool']);
  const setPosition = engine('Transform::set_localPosition_Injected', 'void', ['pointer', 'pointer']);
  const setRotation = engine('Transform::set_localRotation_Injected', 'void', ['pointer', 'pointer']);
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
  const white = tint([.97, .94, .87, 1]);
  const warm = tint([.92, .74, .42, 1]);
  const muted = tint([.77, .78, .74, 1]);
  const background = tint([.078, .09, .098, 1]);
  const inner = tint([.105, .119, .13, 1]);
  const gold = tint([.82, .58, .29, 1]);
  const disabled = tint([.24, .27, .28, 1]);
  const dark = tint([.13, .09, .06, 1]);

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
    const wedges = makeTexture(384, 384, luckyWheelPixels(384, view.prizes.length));
    const pin = new Uint8Array(22 * 20 * 4);
    for (let y = 0; y < 20; y++) {
      for (let x = 0; x < 22; x++) if (Math.abs(x - 10.5) <= y * .56) pin.set([255, 255, 255, 255], (y * 22 + x) * 4);
    }
    const pointer = makeTexture(22, 20, pin);
    const keys = [];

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
    function words(parent, value, x, y, w, h, pixels, paint, left = false) {
      const obj = makeObject('Text', parent, layer, x, y);
      const element = add(obj, labelType);
      setFont(element, face);
      encoding(element, 0);
      size(element, pixels);
      overflow(element, 0); // ShrinkContent
      align(element, left ? 1 : 2);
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
    function control(label, x, y, w, paint, ink, action) {
      const backgroundButton = rectangle(label, rootTransform, x, y, w, 40, 88, whites, paint);
      const caption = words(transform(backgroundButton.obj), label, 0, 0, w - 12, 36, 19, ink);
      hotspot(backgroundButton.obj, w, 40, action);
      return { ...backgroundButton, caption };
    }

    const curtain = rectangle('Wheel background', rootTransform, 0, 0, 660, 478, 80, whites, background);
    hotspot(curtain.obj, 660, 478, () => {});
    rectangle('Heading rule', rootTransform, 0, 177, 614, 1, 81, whites, gold);
    rectangle('Reward list', rootTransform, 158, 26, 278, 280, 81, whites, inner);
    words(rootTransform, '老虎机抽奖', -187, 205, 236, 39, 31, white, true);
    words(rootTransform, 'LUCKY JUNCTION', 190, 204, 220, 32, 17, warm);
    const disk = rectangle('Prize wheel', rootTransform, -148, 16, 300, 300, 83, wedges, white);
    const diskTransform = transform(disk.obj);
    const numberRadius = 97;
    const sectorLabels = view.prizes.map((prize, index) => {
      const angle = luckyWheelAngle(index, view.prizes.length);
      const number = words(diskTransform, String(index + 1), Math.round(Math.sin(angle) * numberRadius),
        Math.round(Math.cos(angle) * numberRadius), 39, 38, 28, white);
      const y = 104 - index * 26;
      words(rootTransform, (index + 1) + '  ' + prize.label, 107, y, 151, 24, 16, white, true);
      words(rootTransform, luckySilver(prize.silverMinor), 239, y, 96, 24, 15, warm);
      return transform(getObject(number));
    });
    rectangle('Wheel pointer', rootTransform, -148, 163, 27, 24, 96, pointer, warm);
    words(rootTransform, '奖格  ·  银币', 128, 141, 196, 27, 19, muted, true);
    const balance = words(rootTransform, '', -164, -177, 310, 28, 18, muted, true);
    const status = words(rootTransform, '', 0, -215, 612, 25, 17, white);
    const message = !view.enabled ? '抽奖暂未开放。'
      : view.balanceMinor < view.costMinor && !retry() ? '银币不足。'
      : previous ? '上次结果  ' + previous.prize.label + '  ·  ' + luckySilver(previous.prize.silverMinor) + ' 银币'
      : '每个奖格等概率。';
    const state = {
      message,
      rotation: 0, animation: null, blocked: !view.enabled && !retry(),
    };
    const spinControl = control('抽一次', 142, -173, 170, gold, dark, spin);
    let closeRequested = false;
    control('关闭', 260, -173, 70, inner, white, () => { closeRequested = true; });
    const originalBackground = box.add(112).readPointer();
    const container = getParent(transform(getObject(originalBackground)));
    const containerWidget = get(getObject(container), widgetType);
    if (!containerWidget.isNull()) alpha(containerWidget, 0);
    alpha(box.add(136).readPointer(), 0);
    active(root, 1);
    let lastKey;
    function rotate(angle) {
      vec.writeFloat(0).add(4).writeFloat(0).add(4).writeFloat(Math.sin(angle / 2)).add(4).writeFloat(Math.cos(angle / 2));
      setRotation(diskTransform, vec);
      vec.add(8).writeFloat(-Math.sin(angle / 2));
      sectorLabels.forEach(label => setRotation(label, vec));
    }

    return { view, state,
      paint(now) {
        if (!alive(root) || !getActive(root)) return;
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
          const fraction = Math.min(1, (now - turning.at) / 2300);
          state.rotation = turning.from + (turning.to - turning.from) * (1 - (1 - fraction) ** 4);
          rotate(state.rotation);
          if (fraction >= 1) {
            const { prize } = turning.reply;
            state.message = '抽中 ' + prize.label + '  ·  +' + luckySilver(prize.silverMinor) + ' 银币';
            state.animation = null;
          }
        }
        const canSpin = !state.blocked && !isSending() && !state.animation && (retry() || view.balanceMinor >= view.costMinor);
        const caption = retry() && !isSending() ? '重试本次抽奖' : '抽一次 · ' + luckySilver(view.costMinor);
        const key = [canSpin, caption, state.message, view.balanceMinor].join('|');
        if (key === lastKey) return;
        lastKey = key;
        setText(spinControl.caption, text(caption));
        color(spinControl.element, canSpin ? gold : disabled);
        color(spinControl.caption, canSpin ? dark : muted);
        setText(balance, text('银币余额  ' + luckySilver(view.balanceMinor)));
        setText(status, text(state.message));
      },
      dispose() {
        keys.forEach(key => clicks.delete(key));
        if (alive(root)) destroy(root);
        for (const tex of [whites, wedges, pointer]) if (alive(tex)) destroy(tex);
      },
    };
  } };
}
