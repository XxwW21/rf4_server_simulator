/* global Process, Interceptor, NativeFunction, NativeCallback, Memory, ptr */

// 4.0.25034 GameAssembly, enabled only for the verified hash in the launcher.
function installBountyFish() {
  const game = Process.getModuleByName('GameAssembly.dll');
  const user32 = Process.getModuleByName('user32.dll');
  const bind = (name, ret, args) => new NativeFunction(game.getExportByName('il2cpp_' + name), ret, args);
  const native = (rva, ret, args) => new NativeFunction(game.base.add(rva), ret, args);
  const makeString = bind('string_new_utf16', 'pointer', ['pointer', 'int']);
  const str = text => makeString(Memory.allocUtf16String(text), text.length);
  const read = p => p.isNull() ? '' : p.add(0x14).readUtf16String(p.add(0x10).readS32());
  const empty = ptr(0);
  const objectNew = bind('object_new', 'pointer', ['pointer']);
  const classFromName = bind('class_from_name', 'pointer', ['pointer', 'pointer', 'pointer']);
  const methodFromName = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const imageOf = bind('assembly_get_image', 'pointer', ['pointer']);
  const imageName = bind('image_get_name', 'pointer', ['pointer']);
  const assemblies = bind('domain_get_assemblies', 'pointer', ['pointer', 'pointer']);
  const domain = bind('domain_get', 'pointer', []);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const weak = bind('gchandle_new_weakref', 'uint', ['pointer', 'int']);
  const target = bind('gchandle_get_target', 'pointer', ['uint']);
  const release = bind('gchandle_free', 'void', ['uint']);
  const setField = bind('gc_wbarrier_set_field', 'void', ['pointer', 'pointer', 'pointer']);
  const resolve = bind('resolve_icall', 'pointer', ['pointer']);
  const label = native(0x888340, 'void', ['pointer', 'pointer', 'pointer']);
  const request = native(0x11666d0, 'void', ['pointer', 'pointer']);
  const originalLatest = native(0xd25d00, 'pointer', ['pointer', 'pointer']);
  const names = {
    kDlg_NamedFishes_Caption: '奖赏鱼',
    kDlg_NamedFishes_ItemCaption: '奖赏鱼',
    kDlg_NamedFishes_EmptyList: '本水域暂无奖赏鱼',
  };
  const sizes = new Map();
  const drawing = new Map();
  let historyClass, jsonString, gameObject, isActive;
  let panel = 0, thread, wasActive, refresh = false, refreshAt = 0, checkAt = 0;

  function initializeTypes() {
    if (historyClass && jsonString) return true;
    const currentDomain = domain();
    if (currentDomain.isNull()) return false;
    const count = Memory.alloc(8);
    const list = assemblies(currentDomain, count);
    for (let i = 0; i < count.readU64().toNumber(); i++) {
      const image = imageOf(list.add(i * Process.pointerSize).readPointer());
      const name = imageName(image).readCString();
      if (name === 'Assembly-CSharp.dll') {
        historyClass = classFromName(image, Memory.allocUtf8String(''), Memory.allocUtf8String('bdffkgnamff'));
      } else if (name === 'Newtonsoft.Json.dll') {
        const object = classFromName(image, Memory.allocUtf8String('Newtonsoft.Json.Linq'), Memory.allocUtf8String('JObject'));
        if (!object.isNull()) jsonString = methodFromName(object, Memory.allocUtf8String('ToString'), 0);
      }
    }
    if (historyClass?.isNull()) historyClass = null;
    if (jsonString?.isNull()) jsonString = null;
    return Boolean(historyClass && jsonString);
  }

  function fishKey(fish) {
    return Array.from(new Uint8Array(fish.add(0x18).readByteArray(16))).join(',');
  }

  // Get the extra display fields from the JObject the native named-fish parser
  // already receives. The native history array remains empty for active targets.
  Interceptor.attach(game.base.add(0xd25790), {
    onEnter(args) { this.json = args[0]; },
    onLeave(fish) {
      if (fish.isNull() || this.json.isNull() || !initializeTypes()) return;
      const exception = Memory.alloc(Process.pointerSize).writePointer(empty);
      const json = invoke(jsonString, this.json, empty, exception);
      if (json.isNull() || !exception.readPointer().isNull()) return;
      try {
        const { bountyWeightG: weight, bountyLengthM: length } = JSON.parse(read(json));
        if (Number.isInteger(weight) && weight > 0 && weight <= 0x7fffffff && Number.isFinite(length) && length > 0) {
          const key = fishKey(fish);
          sizes.delete(key);
          sizes.set(key, { weight, length });
          if (sizes.size > 1024) sizes.delete(sizes.keys().next().value);
        }
      } catch (error) {
        console.error('奖赏鱼卡片数据: ' + error);
      }
    },
  });

  Interceptor.attach(game.base.add(0x660a10), {
    onEnter(args) {
      this.cell = args[0];
      const fish = this.cell.add(0x80).readPointer();
      const history = fish.isNull() ? empty : fish.add(0x28).readPointer();
      if (history.isNull() || history.add(0x18).readU32() !== 0 || !initializeTypes()) return;
      this.size = sizes.get(fishKey(fish)) || { weight: 0, length: 0 };
      this.previous = drawing.get(this.threadId);
      drawing.set(this.threadId, { fish, size: this.size });
    },
    onLeave() {
      if (!this.size) return;
      if (this.previous) drawing.set(this.threadId, this.previous);
      else drawing.delete(this.threadId);
      const detail = this.cell.add(0xa0).readPointer();
      if (detail.isNull()) return;
      const { weight, length } = this.size;
      const text = weight ? (weight / 1000).toFixed(3).replace(/\.?0+$/, '') +
        ' 公斤  /  ' + (length * 100).toFixed(1) + ' 厘米' : '待捕获';
      label(detail, str(text), empty);
    },
  });

  Interceptor.replace(game.base.add(0xd25d00), new NativeCallback(function (fish, info) {
    const display = drawing.get(Process.getCurrentThreadId());
    if (!display || !display.fish.equals(fish)) return originalLatest(fish, info);
    // The stock card expects a size record. This short-lived object is used
    // only while painting the card and is never added to the history list.
    const size = objectNew(historyClass);
    size.add(0x1c).writeFloat(display.size.length);
    size.add(0x2c).writeS32(display.size.weight);
    return size;
  }, 'pointer', ['pointer', 'pointer']));

  // The opt-in travels in the existing map string and cannot affect unpatched
  // clients. The panel's selected map model keeps the original game key.
  Interceptor.attach(game.base.add(0x5f63c0), {
    onEnter(args) {
      const place = read(args[1]);
      if (/^level_[\w]+$/.test(place) && initializeTypes()) {
        args[1] = str(place + '~bounty1');
        refreshAt = Date.now() + 60000;
      }
    },
  });

  Interceptor.attach(game.base.add(0xebee30), {
    onEnter(args) { this.text = names[read(args[0])]; },
    onLeave(result) {
      if (typeof this.text === 'string') result.replace(str(this.text));
    },
  });

  Interceptor.attach(game.base.add(0xe57ed0), {
    onEnter(args) {
      if (panel && target(panel).equals(args[0])) return;
      if (panel) release(panel);
      panel = weak(args[0], 0);
      thread = this.threadId;
      wasActive = undefined;
    },
  });

  Interceptor.attach(game.base.add(0x12c7470), {
    onLeave(message) {
      if (!message.isNull() && message.add(0x18).readU32() === 100 &&
          read(message.add(0x30).readPointer()).startsWith('【奖赏鱼】')) refresh = true;
    },
  });

  Interceptor.attach(user32.getExportByName('PeekMessageW'), {
    onLeave() {
      if (!panel || this.threadId !== thread) return;
      const now = Date.now();
      if (now < checkAt) return;
      checkAt = now + 250;
      const view = target(panel);
      if (view.isNull()) {
        release(panel);
        panel = 0;
        return;
      }
      if (view.add(0x10).readPointer().isNull()) return;
      if (!gameObject) {
        gameObject = new NativeFunction(resolve(Memory.allocUtf8String('UnityEngine.Component::get_gameObject')), 'pointer', ['pointer']);
        isActive = new NativeFunction(resolve(Memory.allocUtf8String('UnityEngine.GameObject::get_activeInHierarchy')), 'bool', ['pointer']);
      }
      const object = gameObject(view);
      const active = !object.isNull() && Boolean(isActive(object));
      if (active && wasActive === false) refresh = true;
      wasActive = active;
      if (!active || (!refresh && now < refreshAt)) return;
      const model = view.add(0xb0).readPointer();
      if (model.isNull() || model.add(0x81).readU8()) return;
      const placeField = model.add(0x88);
      const place = placeField.readPointer();
      const level = read(place);
      if (!/^level_[\w]+$/.test(level)) return;
      refresh = false;
      refreshAt = now + 60000;
      // The stock loader skips completed models. Reset the cached and
      // completed flags only after its in-flight request has finished.
      model.add(0x82).writeU8(0);
      model.add(0x83).writeU8(0);
      // Frida suppresses nested request hooks during this native call. The
      // loader reads the map synchronously, so set the opt-in for that call.
      setField(model, placeField, str(level + '~bounty1'));
      try {
        request(model, empty);
      } finally {
        setField(model, placeField, place);
      }
    },
  });
}
