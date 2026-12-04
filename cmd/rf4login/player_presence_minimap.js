/* global Memory, NativeFunction, ptr */

function initializePresenceMinimap(bind, klass, assembly, _core, unity, visual) {
  const minimapClass = klass(assembly, 'RF4.Client.UI.HUD', 'RUIMinimapWidget');
  const mapClass = klass(assembly, 'RF4.Client.Assets', 'PaperMapAsset');
  const textureClass = klass(assembly, '', 'UITexture');
  const widgetClass = klass(assembly, '', 'UIWidget');
  const sceneState = klass(assembly, '', 'deghjmihlcf');
  const type = visual.typeOf(minimapClass);
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const unbox = bind('object_unbox', 'pointer', ['pointer']);

  function offset(owner, name, expected) {
    const field = findField(owner, Memory.allocUtf8String(name));
    if (field.isNull() || fieldOffset(field).toNumber() !== expected) throw Error('原版小地图字段不匹配 ' + name);
    return expected;
  }

  const textureOffset = offset(minimapClass, 'dhjnaahddhd', 112);
  const assetOffset = offset(minimapClass, 'ojpccnjbebl', 120);
  const textureWidth = offset(minimapClass, 'eacemfholhm', 168);
  const textureHeight = offset(minimapClass, 'nmdnaogbkhj', 104);
  const mapOffset = offset(mapClass, 'texturePapermapOffset', 48);
  const mapTexture = offset(mapClass, 'texturePapermap', 64);
  const mapScale = offset(mapClass, 'texturePapermapScale', 72);
  const viewportOffset = offset(textureClass, 'mRect', 512);
  const imageOffset = offset(textureClass, 'mTexture', 528);
  const depthOffset = offset(widgetClass, 'mDepth', 180);
  const dimensionsInfo = findMethod(textureClass, Memory.allocUtf8String('get_drawingDimensions'), 0);
  if (dimensionsInfo.isNull() || dimensionsInfo.readPointer().isNull()) throw Error('原版小地图绘制边界不可用');
  const originInfo = findMethod(sceneState, Memory.allocUtf8String('fcifmeeeahj'), 0);
  if (originInfo.isNull() || originInfo.readPointer().isNull()) throw Error('原版小地图地形原点不可用');
  // Win64 returns the NGUI Vector4 through a caller-allocated buffer.
  const dimensions = new NativeFunction(dimensionsInfo.readPointer(), 'pointer', ['pointer', 'pointer', 'pointer']);
  const rectangle = Memory.alloc(16), exception = Memory.alloc(8), nil = ptr(0);
  let minimap, nextScan = 0;

  function clear() {
    if (minimap) unity.release(minimap.handle);
    minimap = null;
    nextScan = 0;
  }

  function active(component) {
    return !component.isNull() && unity.alive(component) && visual.active(unity.gameObject(component));
  }

  function locate(now) {
    if (minimap && active(minimap.component)) return minimap.component;
    if (now < nextScan) return;
    clear();
    nextScan = now + 500;
    const choices = visual.arrayObjects(visual.findAll(type), 16).filter(active);
    if (choices.length !== 1) return;
    const [component] = choices;
    minimap = { component, handle: unity.retain(component) };
    return component;
  }

  function view({ now }) {
    const component = locate(now);
    if (!component) return;
    const asset = component.add(assetOffset).readPointer();
    const texture = component.add(textureOffset).readPointer();
    if (asset.isNull() || !unity.alive(asset) || !active(texture)) return;
    const image = texture.add(imageOffset).readPointer();
    if (image.isNull() || !asset.add(mapTexture).readPointer().equals(image)) return;
    const parent = unity.transform(texture);
    if (parent.isNull()) return;

    const width = component.add(textureWidth).readS32();
    const height = component.add(textureHeight).readS32();
    const shiftX = asset.add(mapOffset).readFloat();
    const shiftY = asset.add(mapOffset + 4).readFloat();
    const scale = asset.add(mapScale).readFloat();
    const [originX, originY, spanX, spanY] = [0, 4, 8, 12].map(i => texture.add(viewportOffset + i).readFloat());
    if (width <= 0 || height <= 0 || !(scale > 0) || !(spanX > 0) || !(spanY > 0) ||
        ![shiftX, shiftY, scale, originX, originY, spanX, spanY].every(Number.isFinite)) return;
    dimensions(rectangle, texture, dimensionsInfo);
    const [left, bottom, right, top] = [0, 4, 8, 12].map(i => rectangle.add(i).readFloat());
    if (!(right > left) || !(top > bottom) || ![left, bottom, right, top].every(Number.isFinite)) return;

    // The stock UV center comes from player position relative to the terrain.
    // Use that terrain origin in the same stable coordinates as remote peers.
    exception.writePointer(nil);
    const value = invoke(originInfo, nil, nil, exception);
    if (value.isNull() || !exception.readPointer().isNull()) return;
    const origin = unbox(value);
    if (origin.isNull()) return;
    const [terrainX, , terrainZ] = unity.canonicalPosition([origin.readFloat(), 0, origin.add(8).readFloat()]);
    if (![terrainX, terrainZ].every(Number.isFinite)) return;

    return {
      parent,
      baseDepth: texture.add(depthOffset).readS32() + 1,
      project({ x, z }) {
        const u = (((x - terrainX) * scale + shiftX) / width - originX) / spanX;
        const v = (((z - terrainZ) * scale + shiftY) / height - originY) / spanY;
        if (!(u >= 0 && u <= 1 && v >= 0 && v <= 1)) return;
        return [left + u * (right - left), bottom + v * (top - bottom)];
      },
    };
  }

  return { view, clear };
}
