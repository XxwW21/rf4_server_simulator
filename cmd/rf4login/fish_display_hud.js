/* global Process, NativeFunction, Interceptor, Memory, ptr, initializePresenceRodSets */

const fishHUDMaxRows = 12;
const fishHUDGrades = {
  2: { color: [.44, .76, 1, 1] },
  3: { color: [1, .69, .38, 1], name: '奖杯', sprite: 'icon_fish_trophy_big' },
  4: { color: [1, .45, .47, 1], name: '蓝冠', sprite: 'icon_fish_strophy_big' },
};

function fishHUDRows(rods) {
  if (!Array.isArray(rods)) return [];
  const slots = new Set(rods.map(rod => rod?.slot).filter(n => Number.isInteger(n) && n > 0));
  let next = 1;
  const lines = [];
  for (const rod of rods) {
    if (!rod || !Array.isArray(rod.fish)) continue;
    let slot = rod.slot;
    if (!Number.isInteger(slot) || slot <= 0) {
      while (slots.has(next)) next++;
      slot = next++;
    }
    let label = slot + ' 号竿';
    if (rod.fish.length === 0) {
      lines.push({ label, state: rod.state === 'waiting' ? '等口' : '待抛投' });
    }
    for (const fish of rod.fish) {
      if (!fish) continue;
      const caught = fish.state === 'landed';
      const hooked = fish.state === 'hooked';
      const row = { label, state: caught ? '已钓获' : hooked ? '中鱼' : '咬口' };
      if (hooked || caught) {
        row.name = typeof fish.name === 'string' ? fish.name.replace(/[\u0000-\u001f\u007f]/g, ' ').slice(0, 60) : '';
        const grams = fish.weightG;
        if (Number.isInteger(grams) && grams > 0) {
          row.weight = grams >= 1000 ? (grams / 1000).toFixed(3) + ' kg' : grams + ' g';
        }
        if (Number.isInteger(fish.grade) && fishHUDGrades[fish.grade]) row.grade = fish.grade;
      }
      if (hooked && Number.isInteger(fish.stamina) && fish.stamina >= 0 && fish.stamina <= 100) {
        row.stamina = '耐力 ' + fish.stamina + '%';
      }
      lines.push(row);
      label = '';
      if (lines.length === fishHUDMaxRows) break;
    }
    if (lines.length >= fishHUDMaxRows) break;
  }
  return lines;
}

function initializeFishDisplayHUD(game) {
  const nil = ptr(0);
  const bind = (name, ret, args) => new NativeFunction(game.getExportByName('il2cpp_' + name), ret, args);
  const domain = bind('domain_get', 'pointer', [])();
  if (domain.isNull()) throw Error('游戏 UI 尚未初始化');
  const images = new Map();
  const count = Memory.alloc(8);
  const assemblies = bind('domain_get_assemblies', 'pointer', ['pointer', 'pointer'])(domain, count);
  const imageOf = bind('assembly_get_image', 'pointer', ['pointer']);
  const imageName = bind('image_get_name', 'pointer', ['pointer']);
  for (let i = 0; i < count.readU64().toNumber(); i++) {
    const image = imageOf(assemblies.add(i * Process.pointerSize).readPointer());
    images.set(imageName(image).readCString(), image);
  }
  const utf8 = Memory.allocUtf8String;
  const findClass = bind('class_from_name', 'pointer', ['pointer', 'pointer', 'pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const klass = (image, namespace, name) => {
    const library = images.get(image + '.dll');
    const type = library ? findClass(library, utf8(namespace), utf8(name)) : nil;
    if (type.isNull()) throw Error('缺少 UI 类 ' + name);
    return type;
  };
  function method(type, name, argc, ret, args) {
    const info = findMethod(type, utf8(name), argc);
    if (info.isNull() || info.readPointer().isNull()) throw Error('缺少 UI 方法 ' + name);
    const fn = new NativeFunction(info.readPointer(), ret, [...args, 'pointer']);
    return (...values) => fn(...values, info);
  }
  const resolve = bind('resolve_icall', 'pointer', ['pointer']);
  const engine = (name, ret, args) => {
    const address = resolve(utf8('UnityEngine.' + name));
    if (address.isNull()) throw Error('缺少 Unity UI 调用 ' + name);
    return new NativeFunction(address, ret, args);
  };
  const str = bind('string_new', 'pointer', ['pointer']);
  const text = value => str(utf8(value));
  const readText = value => value.isNull() ? '' : value.add(20).readUtf16String(value.add(16).readS32());
  const classType = bind('class_get_type', 'pointer', ['pointer']);
  const typeObject = bind('type_get_object', 'pointer', ['pointer']);
  const typeOf = type => typeObject(classType(type));
  const createObject = bind('object_new', 'pointer', ['pointer']);
  const retain = bind('gchandle_new', 'uint', ['pointer', 'bool']);
  const freeHandle = bind('gchandle_free', 'void', ['uint']);
  // Array.forEach supplies the index and array as well as the handle.
  const release = handle => freeHandle(handle);
  const ngui = name => klass('Assembly-CSharp', '', name);
  const core = name => klass('UnityEngine.CoreModule', 'UnityEngine', name);
  const object = core('Object'), gameObject = core('GameObject');
  const panel = ngui('UIPanel'), widget = ngui('UIWidget'), label = ngui('UILabel');
  const sprite = ngui('UISprite'), atlasType = typeOf(ngui('UIAtlas'));
  const panelType = typeOf(panel), labelType = typeOf(label), spriteType = typeOf(sprite);
  const input = klass('UnityEngine.InputLegacyModule', 'UnityEngine', 'Input');
  const pressed = method(input, 'GetKeyDownInt', 1, 'bool', ['int']);
  const alive = method(object, 'op_Implicit', 1, 'bool', ['pointer']);
  const destroy = method(object, 'Destroy', 1, 'void', ['pointer']);
  const goName = engine('Object::GetName', 'pointer', ['pointer']);
  const find = engine('GameObject::Find', 'pointer', ['pointer']);
  const findAssets = engine('ResourcesAPIInternal::FindObjectsOfTypeAll', 'pointer', ['pointer']);
  const goTransform = engine('GameObject::get_transform', 'pointer', ['pointer']);
  const transformGO = method(core('Component'), 'get_gameObject', 0, 'pointer', ['pointer']);
  const getComponent = engine('GameObject::GetComponent', 'pointer', ['pointer', 'pointer']);
  const addComponent = engine('GameObject::Internal_AddComponentWithType', 'pointer', ['pointer', 'pointer']);
  const nameObject = engine('GameObject::Internal_CreateGameObject', 'void', ['pointer', 'pointer']);
  const getLayer = engine('GameObject::get_layer', 'int', ['pointer']);
  const setLayer = engine('GameObject::set_layer', 'void', ['pointer', 'int']);
  const setActive = engine('GameObject::SetActive', 'void', ['pointer', 'bool']);
  const active = engine('GameObject::get_activeInHierarchy', 'bool', ['pointer']);
  const setParent = engine('Transform::SetParent', 'void', ['pointer', 'pointer', 'bool']);
  const findChild = engine('Transform::FindRelativeTransformWithPath', 'pointer', ['pointer', 'pointer', 'bool']);
  const setPosition = engine('Transform::set_localPosition_Injected', 'void', ['pointer', 'pointer']);
  const setScale = engine('Transform::set_localScale_Injected', 'void', ['pointer', 'pointer']);
  const getSides = method(panel, 'GetSides', 1, 'pointer', ['pointer', 'pointer']);
  const readFont = method(label, 'get_ambigiousFont', 0, 'pointer', ['pointer']);
  const setter = (type, name, arg = 'int') => method(type, 'set_' + name, 1, 'void', ['pointer', arg]);
  const renderFont = setter(label, 'ambigiousFont', 'pointer');
  const renderText = setter(label, 'text', 'pointer');
  const fontSize = setter(label, 'fontSize');
  const encoding = setter(label, 'supportEncoding', 'bool');
  const overflow = setter(label, 'overflowMethod');
  const maxLines = setter(label, 'maxLineCount');
  const effect = setter(label, 'effectStyle');
  const effectColor = setter(label, 'effectColor', 'pointer');
  const color = setter(widget, 'color', 'pointer');
  const pivot = setter(widget, 'pivot');
  const depth = setter(widget, 'depth');
  const size = method(widget, 'SetDimensions', 2, 'void', ['pointer', 'int', 'int']);
  const spriteAtlas = setter(sprite, 'atlas', 'pointer');
  const spriteName = setter(sprite, 'spriteName', 'pointer');
  const vector = Memory.alloc(12);
  const rgba = values => {
    const value = Memory.alloc(16);
    values.forEach((part, i) => value.add(i * 4).writeFloat(part));
    return value;
  };
  const white = rgba([.96, .96, .94, 1]);
  const soft = rgba([.85, .87, .82, 1]);
  const gradeColors = Object.fromEntries(Object.entries(fishHUDGrades).map(([id, grade]) => [id, rgba(grade.color)]));
  const shadow = rgba([.025, .027, .022, .95]);

  function position(object, x, y) {
    vector.writeFloat(x).add(4).writeFloat(y).add(4).writeFloat(0);
    setPosition(goTransform(object), vector);
  }

  function findHUD() {
    for (const name of ['hud', 'hud(Clone)']) {
      const root = find(text(name));
      if (root.isNull()) continue;
      const transform = goTransform(root);
      const sample = findChild(transform, text('p_hud_weather/wind1'), 0);
      const hudPanel = getComponent(root, panelType);
      if (sample.isNull() || hudPanel.isNull()) continue;
      const sampleLabel = getComponent(transformGO(sample), labelType);
      if (!sampleLabel.isNull()) return { root, transform, panel: hudPanel, sampleLabel };
    }
    return null;
  }

  function findAtlas() {
    const atlases = findAssets(atlasType);
    if (atlases.isNull()) return nil;
    const count = Math.min(128, atlases.add(24).readU64().toNumber());
    for (let i = 0; i < count; i++) {
      const asset = atlases.add(32 + i * Process.pointerSize).readPointer();
      if (!asset.isNull() && readText(goName(asset)) === 'gui_default') return asset;
    }
    return nil;
  }

  function makeObject(name, parent, layer) {
    const obj = createObject(gameObject);
    if (obj.isNull()) throw Error('无法创建 HUD 节点');
    nameObject(obj, text(name));
    setActive(obj, 0);
    setLayer(obj, layer);
    setParent(goTransform(obj), parent, 0);
    return obj;
  }

  function mount(hud) {
    const face = readFont(hud.sampleLabel);
    if (face.isNull()) throw Error('HUD 字体尚未加载');
    const layer = getLayer(hud.root);
    const obj = makeObject('Rod status', hud.transform, layer);
    const handles = [retain(obj, 0)];
    const rows = [];
    const transform = goTransform(obj);
    const trophyAtlas = findAtlas();
    let previous = '', originX, originY, scaleBefore, shown = false;

    function makeRow(index) {
      const row = makeObject('Rod status row', transform, layer);
      handles.push(retain(row, 0));
      position(row, 0, -22 * index);
      const parent = goTransform(row);
      function makeLabel(x, width, tint) {
        const child = makeObject('Value', parent, layer);
        const value = addComponent(child, labelType);
        if (value.isNull()) throw Error('无法创建 HUD 标签');
        handles.push(retain(value, 0));
        renderFont(value, face);
        fontSize(value, 16);
        encoding(value, 0);
        overflow(value, 0); // ShrinkContent
        maxLines(value, 1);
        effect(value, 2); // Outline
        effectColor(value, shadow);
        pivot(value, 0); // TopLeft
        depth(value, 80);
        size(value, width, 20);
        color(value, tint);
        position(child, x, 0);
        setActive(child, 1);
        return value;
      }

      let badgeObject, badge;
      if (!trophyAtlas.isNull()) {
        badgeObject = makeObject('Catch grade', parent, layer);
        badge = addComponent(badgeObject, spriteType);
        if (badge.isNull()) throw Error('无法创建奖杯图标');
        handles.push(retain(badge, 0));
        spriteAtlas(badge, trophyAtlas);
        pivot(badge, 0);
        depth(badge, 81);
        size(badge, 16, 16);
        position(badgeObject, 260, -2);
      }
      return {
        row, badgeObject, badge,
        label: makeLabel(0, 60, white),
        state: makeLabel(65, 51, soft),
        fish: makeLabel(116, 140, white),
        weight: makeLabel(282, 74, white),
        stamina: makeLabel(360, 86, soft),
      };
    }

    function show(value) {
      if (shown === value) return;
      setActive(obj, value ? 1 : 0);
      shown = value;
    }

    return {
      update(lines) {
        if (!lines.length) return show(false);
        const sides = getSides(hud.panel, hud.transform);
        if (sides.isNull() || sides.add(24).readU64().toNumber() < 4) return show(false);
        const left = sides.add(32).readFloat();
        const top = sides.add(48).readFloat();
        const right = sides.add(56).readFloat();
        if (!Number.isFinite(left) || !Number.isFinite(top) || !(right > left + 300)) return show(false);
        const x = Math.round(left + (right - left >= 665 ? 243 : 146));
        const y = Math.round(top - 16);
        const scale = Math.min(1, (right - x - 12) / 446);
        if (x !== originX || y !== originY) {
          position(obj, x, y);
          originX = x;
          originY = y;
        }
        if (scale !== scaleBefore) {
          vector.writeFloat(scale).add(4).writeFloat(scale).add(4).writeFloat(1);
          setScale(transform, vector);
          scaleBefore = scale;
        }
        const signature = JSON.stringify(lines);
        if (signature !== previous) {
          lines.forEach((line, index) => {
            const display = rows[index] ?? (rows[index] = makeRow(index));
            const grade = fishHUDGrades[line.grade];
            const prefix = grade?.name && !display.badge ? grade.name + ' · ' : '';
            renderText(display.label, text(line.label));
            renderText(display.state, text(line.state));
            renderText(display.fish, text(prefix + (line.name ?? '')));
            color(display.fish, gradeColors[line.grade] ?? white);
            renderText(display.weight, text(line.weight ?? ''));
            renderText(display.stamina, text(line.stamina ?? ''));
            if (display.badge) {
              if (grade?.sprite) spriteName(display.badge, text(grade.sprite));
              setActive(display.badgeObject, grade?.sprite ? 1 : 0);
            }
            setActive(display.row, 1);
          });
          rows.slice(lines.length).forEach(row => setActive(row.row, 0));
          previous = signature;
        }
        show(true);
        return true;
      },
      dispose() {
        try {
          if (alive(obj)) {
            show(false);
            destroy(obj);
          }
        } finally {
          handles.forEach(release);
        }
      },
    };
  }

  const scene = name => klass('Assembly-CSharp', 'RF4.Client.FishingScene', name);
  const { deployed: deployedRods } = initializePresenceRodSets(bind, scene, alive);
  return { findHUD, mount, alive, active, retain, release, pressed, deployedRods };
}

function installFishDisplayHUD(fetch, report) {
  const game = Process.getModuleByName('GameAssembly.dll');
  let engine, hud, view, hudHandles, rows = [];
  let deployed = [], deployedKey = '', fisherKey = '';
  let nextLocate = 0, nextPaint = 0, nextFetch = 0, lastFrame = 0, validUntil = 0, revision = 0;
  let nextRodSample = 0, lastRodSample = 0;
  let status, attached = false, fetching = false, enabled = true;

  function clearFish() {
    rows = [];
    revision++;
    validUntil = nextFetch = nextPaint = 0;
  }

  function disposeHUD() {
    const oldView = view;
    const handles = hudHandles;
    view = null;
    hudHandles = null;
    hud = null;
    lastFrame = 0;
    lastRodSample = 0;
    attached = false;
    clearFish();
    try {
      oldView?.dispose();
    } finally {
      handles?.forEach(engine.release);
    }
  }

  // Fisher.Update exposes the live local set while holding or resting a rod.
  Interceptor.attach(game.base.add(0x756350), {
    onEnter(args) { this.fisher = args[0]; },
    onLeave() {
      const now = Date.now();
      if (!hud || !enabled || now >= lastFrame + 650 || now < nextRodSample) return;
      nextRodSample = now + 100;
      try {
        const rods = engine.deployedRods(this.fisher);
        const key = rods.join(',');
        const owner = this.fisher.toString();
        if (key !== deployedKey || owner !== fisherKey || now >= lastRodSample + 650) {
          deployed = rods;
          deployedKey = key;
          fisherKey = owner;
          clearFish();
        }
        lastRodSample = now;
      } catch (error) {
        lastRodSample = 0;
        nextRodSample = now + 5000;
        clearFish();
        report('取竿状态读取失败，5 秒后重试：' + error.message);
      }
    },
  });

  // Verified UIPanel.LateUpdate in 4.0.25034. Build widgets on the Unity thread
  // before NGUI updates its own geometry.
  Interceptor.attach(game.base.add(0xa420e0), {
    onEnter(args) {
      const now = Date.now();
      try {
        if (now >= nextLocate) {
          nextLocate = now + 500;
          engine ??= initializeFishDisplayHUD(game);
          if (hud && (!engine.alive(hud.root) || !engine.active(hud.root))) disposeHUD();
          if (!hud) {
            hud = engine.findHUD();
            if (hud) hudHandles = [hud.root, hud.transform, hud.panel, hud.sampleLabel].map(part => engine.retain(part, 0));
          }
        }
        if (!hud || !hud.panel.equals(args[0])) return;
        lastFrame = now;
        if (engine.pressed(288)) { // KeyCode.F7
          enabled = !enabled;
          clearFish();
        }
        if (now < nextPaint) return;
        nextPaint = now + 200;
        const visible = enabled && now < lastRodSample + 650 && now < validUntil && rows.length !== 0;
        if (visible && !view) view = engine.mount(hud);
        const drawn = view?.update(visible ? rows : []);
        if (drawn && !attached) {
          attached = true;
          report('已挂载原版 HUD');
        }
      } catch (error) {
        try {
          disposeHUD();
        } catch (cleanup) {
          report('清理失效的 HUD 节点失败：' + cleanup.message);
        }
        nextLocate = nextPaint = now + 5000;
        report('HUD 更新失败，5 秒后重试：' + error.message);
      }
    },
  });

  setInterval(async () => {
    const now = Date.now();
    if (fetching || !enabled || !deployed.length || now >= lastFrame + 650 ||
        now >= lastRodSample + 650 || now < nextFetch) return;
    fetching = true;
    const requestRevision = revision;
    let response;
    try {
      response = await fetch(deployed);
    } catch (_) {
      response = { status: 503 };
    } finally {
      fetching = false;
    }
    if (!enabled || requestRevision !== revision) return;
    const receivedAt = Date.now();
    const current = Number(response?.status) || 503;
    if (current !== status) {
      status = current;
      report(current === 200 ? '已收到会员鱼情' : '鱼情 HTTP ' + current);
    }
    rows = current === 200 ? fishHUDRows(response.rods) : [];
    validUntil = current === 200 ? receivedAt + 2600 : 0;
    nextFetch = receivedAt + (current === 200 ? 600 : current === 403 ? 6000 : 2000);
  }, 150);
}

if (typeof module !== 'undefined') module.exports = { fishHUDRows };
