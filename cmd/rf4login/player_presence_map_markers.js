/* global Memory, NativeFunction, initializePresenceMinimap, initializePresencePaperMap, presenceNickname */

const presenceMapMarkerLimit = 48;
const presenceMapMarkerInterval = 500;

function presenceMapMarkerList(input) {
  const markers = new Map();
  for (const item of input.slice(0, presenceMapMarkerLimit)) {
    if (!item || !Number.isSafeInteger(item.uid) || item.uid <= 0 ||
        ![item.x, item.z].every(v => Number.isFinite(v) && Math.abs(v) <= 100000)) continue;
    const name = presenceNickname(item.name);
    if (name) markers.set(item.uid, { uid: item.uid, name, x: item.x, z: item.z });
  }
  return markers;
}

function initializePresenceMapMarkers(bind, klass, assembly, core, unity, visual, nicknameFont) {
  const { engine, goTransform, localString, typeOf } = visual;
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const newObject = bind('object_new', 'pointer', ['pointer']);
  const objectType = klass(core, 'UnityEngine', 'GameObject');
  const labelClass = klass(assembly, '', 'UILabel');
  const labelType = typeOf(labelClass);
  const widgetClass = klass(assembly, '', 'UIWidget');
  const createObject = engine('GameObject::Internal_CreateGameObject', 'void', ['pointer', 'pointer']);
  const addComponent = engine('GameObject::Internal_AddComponentWithType', 'pointer', ['pointer', 'pointer']);
  const setActive = engine('GameObject::SetActive', 'void', ['pointer', 'bool']);
  const setLayer = engine('GameObject::set_layer', 'void', ['pointer', 'int']);
  const getLayer = engine('GameObject::get_layer', 'int', ['pointer']);
  const setParent = engine('Transform::SetParent', 'void', ['pointer', 'pointer', 'bool']);
  const setPosition = engine('Transform::set_localPosition_Injected', 'void', ['pointer', 'pointer']);
  const setScale = engine('Transform::set_localScale_Injected', 'void', ['pointer', 'pointer']);
  const vector = Memory.alloc(12);
  const green = color([.39, .96, .46, 1]);
  const white = color([.93, 1, .93, 1]);
  const outline = color([.025, .045, .025, .95]);

  function setter(type, name, arg) {
    const info = findMethod(type, Memory.allocUtf8String('set_' + name), 1);
    if (info.isNull() || info.readPointer().isNull()) throw Error('地图标记缺少 NGUI 方法 ' + name);
    const native = new NativeFunction(info.readPointer(), 'void', ['pointer', arg, 'pointer']);
    return (self, value) => native(self, value, info);
  }

  const text = setter(labelClass, 'text', 'pointer');
  const font = setter(labelClass, 'trueTypeFont', 'pointer');
  const fontSize = setter(labelClass, 'fontSize', 'int');
  const encoding = setter(labelClass, 'supportEncoding', 'bool');
  const overflow = setter(labelClass, 'overflowMethod', 'int');
  const effect = setter(labelClass, 'effectStyle', 'int');
  const effectColor = setter(labelClass, 'effectColor', 'pointer');
  const labelColor = setter(widgetClass, 'color', 'pointer');
  const pivot = setter(widgetClass, 'pivot', 'int');
  const depth = setter(widgetClass, 'depth', 'int');
  const views = [
    { label: '小地图', size: 13, showName: false, initialize: initializePresenceMinimap, markers: new Map() },
    { label: '纸地图', size: 15, showName: true, initialize: initializePresencePaperMap, markers: new Map() },
  ];
  let lastInput, markers = new Map(), nextFrame = 0;

  function color(values) {
    const value = Memory.alloc(16);
    values.forEach((channel, index) => value.add(4 * index).writeFloat(channel));
    return value;
  }

  function setVector(write, transform, x, y, z) {
    vector.writeFloat(x);
    vector.add(4).writeFloat(y);
    vector.add(8).writeFloat(z);
    write(transform, vector);
  }

  function makeObject(name, parent, layer) {
    const object = newObject(objectType);
    if (object.isNull()) throw Error('无法创建地图标记');
    createObject(object, localString(name));
    setActive(object, 0);
    setLayer(object, layer);
    setParent(goTransform(object), parent, 0);
    return object;
  }

  function makeLabel(parent, style, layer, size, order) {
    const dot = style === 'dot';
    const object = makeObject(dot ? 'Position' : 'Player name', parent, layer);
    const label = addComponent(object, labelType);
    if (label.isNull()) throw Error('无法创建地图标记文字');
    font(label, nicknameFont().asset);
    fontSize(label, size);
    pivot(label, dot ? 4 : 3); // Center, Left
    encoding(label, 0);
    overflow(label, 2); // ResizeFreely
    effect(label, 2); // Outline
    effectColor(label, outline);
    labelColor(label, dot ? green : white);
    depth(label, order);
    if (dot) text(label, localString('●'));
    else setVector(setPosition, goTransform(object), size * .55 + 4, 0, 0);
    setActive(object, 1);
    return label;
  }

  function create(view, order, size, showName) {
    const layer = getLayer(unity.gameObject(view.parent));
    const object = makeObject('Remote map marker', view.parent, layer);
    try {
      const transform = goTransform(object);
      makeLabel(transform, 'dot', layer, size + 2, order);
      const name = showName ? makeLabel(transform, 'name', layer, size, order + 1) : null;
      return { object, transform, name, handle: unity.retain(object), order, size };
    } catch (error) {
      unity.destroy(object);
      throw error;
    }
  }

  function remove(display) {
    if (unity.alive(display.object)) {
      setActive(display.object, 0);
      unity.destroy(display.object);
    }
    unity.release(display.handle);
  }

  function clearView(state) {
    for (const display of state.markers.values()) remove(display);
    state.markers.clear();
    state.parent = null;
  }

  function draw(state, view) {
    if (!view || view.parent.isNull() || !unity.alive(view.parent)) {
      if (state.parent) clearView(state);
      return;
    }
    if (!state.parent?.equals(view.parent)) {
      clearView(state);
      state.parent = view.parent;
    }
    const order = (view.baseDepth ?? 0) + 1;
    const size = view.fontSize ?? state.size;
    let created = 0;
    const sizeScale = view.scale ?? 1;
    const shown = new Set();
    for (const marker of markers.values()) {
      const spot = view.project(marker);
      if (!spot || !spot.every(Number.isFinite)) continue;
      let display = state.markers.get(marker.uid);
      if (display && (!unity.alive(display.object) || display.order !== order || display.size !== size)) {
        state.markers.delete(marker.uid);
        remove(display);
        display = null;
      }
      if (!display) {
        if (created >= 4) continue;
        created++;
        display = create(view, order, size, state.showName);
        state.markers.set(marker.uid, display);
      }
      const [x, y] = spot;
      shown.add(marker.uid);
      if (x !== display.x || y !== display.y) {
        setVector(setPosition, display.transform, x, y, 0);
        display.x = x;
        display.y = y;
      }
      if (sizeScale !== display.scale) {
        setVector(setScale, display.transform, sizeScale, sizeScale, 1);
        display.scale = sizeScale;
      }
      if (display.name && marker.name !== display.nickname) {
        display.nickname = marker.name;
        text(display.name, localString(marker.name));
      }
      if (!display.active) {
        setActive(display.object, 1);
        display.active = true;
      }
    }
    for (const [uid, display] of state.markers) {
      if (!shown.has(uid)) {
        state.markers.delete(uid);
        remove(display);
      }
    }
  }

  function frame(input, context) {
    if (context.now < nextFrame) return;
    nextFrame = context.now + 67;
    if (input !== lastInput) {
      markers = presenceMapMarkerList(input);
      lastInput = input;
    }
    for (const state of views) {
      if (state.failed) continue;
      if (!markers.size) {
        if (state.parent) clearView(state);
        continue;
      }
      try {
        state.source ??= state.initialize(bind, klass, assembly, core, unity, visual);
        draw(state, state.source.view(context));
      } catch (error) {
        state.failed = true;
        clearView(state);
        state.source?.clear?.();
        console.error('同图' + state.label + '标记不可用: ' + error.message);
      }
    }
  }

  function clear() {
    for (const state of views) {
      clearView(state);
      state.source?.clear?.();
    }
    nextFrame = 0;
    lastInput = null;
    markers.clear();
  }

  return { frame, clear };
}
