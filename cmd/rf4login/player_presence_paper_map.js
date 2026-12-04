/* global Interceptor, Memory, NativeFunction, ptr */

function initializePresencePaperMap(bind, klass, assembly, _core, unity, visual) {
  const paperWidget = klass(assembly, 'RF4.Client.UI', 'RUIPaperMapWidget');
  const paperAsset = klass(assembly, 'RF4.Client.Assets', 'PaperMapAsset');
  const textureClass = klass(assembly, '', 'UITexture');
  const widgetClass = klass(assembly, '', 'UIWidget');
  const sceneState = klass(assembly, '', 'deghjmihlcf');
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const unbox = bind('object_unbox', 'pointer', ['pointer']);
  const readScale = visual.engine('Transform::get_localScale_Injected', 'void', ['pointer', 'pointer']);
  const scaleBuffer = Memory.alloc(12), exception = Memory.alloc(8), nil = ptr(0);

  function offset(owner, name, expected) {
    const field = findField(owner, Memory.allocUtf8String(name));
    if (field.isNull() || fieldOffset(field).toNumber() !== expected) throw Error('原版大地图字段不匹配 ' + name);
    return expected;
  }

  function method(owner, name) {
    const info = findMethod(owner, Memory.allocUtf8String(name), 0);
    if (info.isNull() || info.readPointer().isNull()) throw Error('原版大地图接口不可用 ' + name);
    return info;
  }

  const textureOffset = offset(paperWidget, 'm_texture', 128);
  const assetOffset = offset(paperWidget, 'asset', 168);
  const mapOffset = offset(paperAsset, 'texturePapermapOffset', 48);
  const mapTexture = offset(paperAsset, 'texturePapermap', 64);
  const mapScale = offset(paperAsset, 'texturePapermapScale', 72);
  const imageOffset = offset(textureClass, 'mTexture', 528);
  const depthOffset = offset(widgetClass, 'mDepth', 180);
  const update = method(paperWidget, 'Update');
  const cornersInfo = method(textureClass, 'get_localCorners');
  const corners = new NativeFunction(cornersInfo.readPointer(), 'pointer', ['pointer', 'pointer']);
  const originInfo = method(sceneState, 'fcifmeeeahj');
  let observed;

  function clear() {
    if (observed) unity.release(observed.handle);
    observed = null;
  }

  // The active stock dialog updates its own widget only while the map is open.
  Interceptor.attach(update.readPointer(), {
    onEnter(args) { this.component = args[0]; },
    onLeave() {
      if (!observed?.component.equals(this.component)) {
        clear();
        observed = { component: this.component, handle: unity.retain(this.component) };
      }
      observed.at = Date.now();
    },
  });

  function active(component) {
    return !component.isNull() && unity.alive(component) && visual.active(unity.gameObject(component));
  }

  function view({ now }) {
    if (!observed) return;
    if (now - observed.at > 500 || !active(observed.component)) {
      clear();
      return;
    }
    const asset = observed.component.add(assetOffset).readPointer();
    const texture = observed.component.add(textureOffset).readPointer();
    if (asset.isNull() || !unity.alive(asset) || !active(texture)) return;
    const image = texture.add(imageOffset).readPointer();
    if (image.isNull() || !asset.add(mapTexture).readPointer().equals(image)) return;
    const parent = unity.transform(texture);
    if (parent.isNull()) return;

    const scale = asset.add(mapScale).readFloat();
    const shiftX = asset.add(mapOffset).readFloat();
    const shiftY = asset.add(mapOffset + 4).readFloat();
    if (!(scale > 0) || ![scale, shiftX, shiftY].every(Number.isFinite)) return;
    const bounds = corners(texture, cornersInfo);
    if (bounds.isNull() || bounds.add(24).readU32() < 4) return;
    const [left, bottom, right, top] = [32, 36, 56, 60].map(i => bounds.add(i).readFloat());
    if (!(right > left) || !(top > bottom) || ![left, bottom, right, top].every(Number.isFinite)) return;

    // Its pointer subtracts the current scene's terrain origin before the
    // PaperMapAsset scale and offset. Undo the sea world shift first.
    exception.writePointer(nil);
    const value = invoke(originInfo, nil, nil, exception);
    if (value.isNull() || !exception.readPointer().isNull()) return;
    const origin = unbox(value);
    if (origin.isNull()) return;
    const [worldShiftX, , worldShiftZ] = unity.localPosition([0, 0, 0]);
    const originX = origin.readFloat() - worldShiftX;
    const originZ = origin.add(8).readFloat() - worldShiftZ;
    if (![originX, originZ].every(Number.isFinite)) return;
    readScale(parent, scaleBuffer);
    const zoom = scaleBuffer.readFloat();
    if (!(zoom > 0) || !Number.isFinite(zoom)) return;

    // Texture children follow the stock scroll view's pan and zoom.
    return {
      parent,
      baseDepth: texture.add(depthOffset).readS32(),
      scale: 1 / zoom,
      project({ x, z }) {
        const px = left + (x - originX) * scale + shiftX;
        const py = bottom + (z - originZ) * scale + shiftY;
        if (!(px >= left && px < right && py >= bottom && py < top)) return;
        return [px, py];
      },
    };
  }

  return { view, clear };
}
