// The launcher only installs this module on the verified stock assembly.
function installGiftPond(readStatus) {
  const game = Process.getModuleByName('GameAssembly.dll');
  const user32 = Process.getModuleByName('user32.dll');
  const bind = (name, ret, args) => new NativeFunction(game.getExportByName('il2cpp_' + name), ret, args);
  const domain = bind('domain_get', 'pointer', []);
  const assemblies = bind('domain_get_assemblies', 'pointer', ['pointer', 'pointer']);
  const imageOf = bind('assembly_get_image', 'pointer', ['pointer']);
  const imageName = bind('image_get_name', 'pointer', ['pointer']);
  const className = bind('class_get_name', 'pointer', ['pointer']);
  const findClass = bind('class_from_name', 'pointer', ['pointer', 'pointer', 'pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const classType = bind('class_get_type', 'pointer', ['pointer']);
  const typeObject = bind('type_get_object', 'pointer', ['pointer']);
  const objectNew = bind('object_new', 'pointer', ['pointer']);
  const arrayNew = bind('array_new', 'pointer', ['pointer', 'uint64']);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const makeString = bind('string_new_utf16', 'pointer', ['pointer', 'int']);
  const resolve = bind('resolve_icall', 'pointer', ['pointer']);
  const empty = ptr(0);
  const str = value => makeString(Memory.allocUtf16String(value), value.length);
  const pond = 'level_ban';
  const mapOne = 'level_001_lake';
  const value = [0, 0, 0, 0].map(() => Memory.alloc(16));
  const args = Memory.alloc(4 * Process.pointerSize);
  const exception = Memory.alloc(Process.pointerSize);
  const readString = raw => raw.isNull() ? '' : raw.add(20).readUtf16String(raw.add(16).readS32());
  function placeKey(model) {
    const locator = model.isNull() ? empty : model.add(0x80).readPointer();
    return locator.isNull() ? '' : readString(locator.add(0x18).readPointer());
  }
  const image = name => {
    const count = Memory.alloc(8);
    const list = assemblies(domain(), count);
    for (let i = 0; i < count.readU64().toNumber(); i++) {
      const candidate = imageOf(list.add(i * Process.pointerSize).readPointer());
      if (imageName(candidate).readCString() === name + '.dll') return candidate;
    }
    throw Error('Unity 组件尚未加载 ' + name);
  };
  const klass = (library, ns, name) => {
    const result = findClass(library, Memory.allocUtf8String(ns), Memory.allocUtf8String(name));
    if (result.isNull()) throw Error('缺少 Unity 类 ' + name);
    return result;
  };
  const method = (type, name, count) => {
    const result = findMethod(type, Memory.allocUtf8String(name), count);
    if (result.isNull()) throw Error('缺少 Unity 方法 ' + name);
    return result;
  };
  function call(info, self, ...parameters) {
    parameters.forEach((arg, i) => {
      let p = arg;
      if (typeof arg === 'number') p = value[i].writeS32(arg);
      if (Array.isArray(arg)) {
        p = value[i];
        arg.forEach((part, j) => p.add(j * 4).writeFloat(part));
      }
      args.add(i * Process.pointerSize).writePointer(p);
    });
    const result = invoke(info, self, parameters.length ? args : empty, exception.writePointer(empty));
    if (!exception.readPointer().isNull()) throw Error('Unity UI 调用失败');
    return result;
  }

  function localize() {
    // UnityEngine.TextAsset.get_text. Update recognized locale texts in memory.
    Interceptor.attach(game.base.add(0x3060f80), {
      onLeave(result) {
        if (result.isNull()) return;
        const length = result.add(16).readS32();
        if (length < 200000 || length > 6500000) return;
        const header = result.add(20).readUtf16String(256);
        const locale = /"localeId"\s*:\s*"(zh_CN|en_US)"/.exec(header)?.[1];
        if (!locale) return;
        try {
          const original = readString(result);
          const data = JSON.parse(original.replace(/^\uFEFF/, ''));
          if (!data.items?.level_ban || !data.brands) return;
          const zh = locale === 'zh_CN';
          const name = zh ? '福袋地图' : 'Gift Pond';
          data.items.level_ban.name = name;
          data.items.tour_gift_pond_30 = {
            systemId: 'tour_gift_pond_30', name: zh ? '福袋钓鱼游' : 'Gift Pond Fishing Tour',
            description: zh ? '限时钓鱼游 · 仅限手竿单钩 · 使用金币购票' : 'Timed tour · Single-hook telescopic rods · Gold ticket',
            hidden: false,
          };
          data.brands.admin_gift_pond = { systemId: 'admin_gift_pond', name, description: '', itemFamilies: [], hidden: false };
          result.replace(str(JSON.stringify(data)));
        } catch (error) {
          console.error('福袋地图本地化: ' + error);
        }
      },
    });
  }

  function exposeGiftPondOffer() {
    const configs = new NativeFunction(game.base.add(0x501bc0), 'pointer', ['pointer']);
    const findPlace = new NativeFunction(game.base.add(0xe0e040), 'bool', ['pointer', 'pointer', 'pointer', 'pointer']);
    let placeClass, placeCtor;

    function goldOffer(key) {
      const catalog = configs(empty);
      if (catalog.isNull()) return empty;
      const found = Memory.alloc(Process.pointerSize).writePointer(empty);
      if (!findPlace(catalog, key, found, empty)) return empty;
      const place = found.readPointer();
      // cgfegllkfea.lpkbemddkik holds the 1505 tour offer. Gold is at +0x18.
      const offer = place.isNull() ? empty : place.add(0x60).readPointer();
      return !offer.isNull() && offer.add(0x18).readU64().toNumber() > 0 ? offer : empty;
    }

    // The travel card and tour panel consult the stock public-place predicate.
    const publicPlace = game.base.add(0xa366b0);
    const original = new NativeFunction(publicPlace, 'uint8', ['pointer', 'pointer']);
    Interceptor.replace(publicPlace, new NativeCallback(function (key, info) {
      if (!key.isNull() && key.add(16).readS32() === 9 && readString(key) === pond && !goldOffer(key).isNull()) return 1;
      return original(key, info);
    }, 'uint8', ['pointer', 'pointer']));

    function appendPond(model) {
      if (model.isNull() || className(model.readPointer()).readCString() !== 'ejbcnpjooik') return;
      const list = model.add(0x78).readPointer(); // choamcghfgo.dodebooapfn, List<fnnjdejhppp>
      if (list.isNull()) return;
      const entries = list.add(0x10).readPointer();
      const count = list.add(0x18).readS32();
      if (entries.isNull() || count < 0 || count > entries.add(0x18).readU32()) return;
      for (let i = 0; i < count; i++) {
        const entry = entries.add(0x20 + i * Process.pointerSize).readPointer();
        if (placeKey(entry) === pond) return;
      }

      const key = str(pond);
      if (goldOffer(key).isNull()) return;
      placeClass ??= klass(image('Assembly-CSharp'), '', 'fnnjdejhppp');
      placeCtor ??= method(placeClass, '.ctor', 1);
      const entry = objectNew(placeClass);
      call(placeCtor, entry, key);
      if (placeKey(entry) !== pond) return;
      call(method(list.readPointer(), 'Add', 1), list, entry);
    }

    // The stock picker builds a separate list that omits the penalty pond.
    // Add the native location model just before the table renders its rows.
    Interceptor.attach(game.base.add(0x7226a0), {
      onEnter(args) {
        try {
          appendPond(args[0].add(0x80).readPointer());
        } catch (error) {
          console.error('福袋地图入口: ' + error);
        }
      },
    });
    return () => goldOffer(str(pond));
  }

  function requirePondTicket() {
    const getVoucher = new NativeFunction(game.base.add(0x5738d0), 'pointer', ['pointer', 'pointer']);
    const isExpired = new NativeFunction(game.base.add(0xd6cd40), 'bool', ['pointer', 'pointer']);

    // fnnjdejhppp.deeklaogmfl supplies the map details' native Enter action.
    // The separate tour button uses the gold offer and stays available.
    Interceptor.attach(game.base.add(0x5725e0), {
      onEnter(args) {
        if (placeKey(args[0]) === pond) this.pond = args[0];
      },
      onLeave(allowed) {
        const canEnter = (allowed.toInt32() & 0xff) !== 0;
        if (this.pond && canEnter && isExpired(getVoucher(this.pond, empty), empty)) {
          allowed.replace(0);
        }
      },
    });
  }

  function installGiftPondDialogs(getOffer, isGiftPond, ownsExpiry, onPurchased) {
    const setText = new NativeFunction(game.base.add(0x888340), 'void', ['pointer', 'pointer', 'pointer']);
    const setBackdrop = new NativeFunction(game.base.add(0xbf6f40), 'void', ['pointer', 'pointer', 'pointer']);
    const getAction = new NativeFunction(game.base.add(0x58f740), 'pointer', ['pointer', 'pointer']);
    const setEnabled = new NativeFunction(game.base.add(0x117fb50), 'pointer', ['pointer', 'bool', 'pointer']);
    const setCaption = new NativeFunction(game.base.add(0x1180fc0), 'pointer', ['pointer', 'pointer', 'pointer']);
    let layers;

    function raiseVoucherHeader(panel) {
      if (!layers) {
        const core = image('UnityEngine.CoreModule');
        const assembly = image('Assembly-CSharp');
        const component = klass(core, 'UnityEngine', 'Component');
        const transform = klass(core, 'UnityEngine', 'Transform');
        const gameObject = klass(core, 'UnityEngine', 'GameObject');
        const panelType = klass(assembly, '', 'UIPanel');
        const widgetType = klass(assembly, '', 'UIWidget');
        layers = {
          getTransform: method(component, 'get_transform', 0),
          getGameObject: method(component, 'get_gameObject', 0),
          getParent: method(transform, 'get_parent', 0),
          find: method(transform, 'Find', 1),
          get: method(component, 'GetComponent', 1),
          add: method(gameObject, 'AddComponent', 1),
          getDepth: method(panelType, 'get_depth', 0),
          setDepth: method(panelType, 'set_depth', 1),
          panel: typeObject(classType(panelType)),
          widget: typeObject(classType(widgetType)),
          removeFromPanel: method(widgetType, 'RemoveFromPanel', 0),
          createPanel: method(widgetType, 'CreatePanel', 0),
        };
      }
      const panelTransform = call(layers.getTransform, panel);
      const container = call(layers.getParent, panelTransform);
      if (container.isNull()) return;
      const dialog = call(layers.getParent, container);
      if (dialog.isNull()) return;
      const header = call(layers.find, dialog, str('panel_header'));
      const backdropPanel = call(layers.get, panel, layers.panel);
      if (header.isNull() || backdropPanel.isNull()) return;

      // NGUI sorts UIPanels before it sorts the widgets within each one.
      // Give the stock close control a panel immediately above the backdrop.
      const existing = call(layers.get, header, layers.panel);
      const headerPanel = existing.isNull()
        ? call(layers.add, call(layers.getGameObject, header), layers.panel)
        : existing;
      const depth = call(layers.getDepth, backdropPanel).add(16).readS32();
      call(layers.setDepth, headerPanel, depth + 1);

      const close = call(layers.find, header, str('close'));
      if (close.isNull()) return;
      const icon = call(layers.find, close, str('x'));
      for (const node of [header, close, icon]) {
        if (node.isNull()) continue;
        const widget = call(layers.get, node, layers.widget);
        if (widget.isNull() || widget.add(0xf0).readPointer().equals(headerPanel)) continue; // UIWidget.panel
        call(layers.removeFromPanel, widget);
        call(layers.createPanel, widget);
      }
    }

    // Reuse the full-resolution pond panorama that the stock map details load.
    // The voucher panel's RUIAsyncTextureWidget renders it behind its content.
    Interceptor.attach(game.base.add(0xff3560), {
      onEnter(args) {
        if (placeKey(args[0].add(0xb0).readPointer()) === pond) this.panel = args[0];
      },
      onLeave() {
        if (!this.panel) return;
        try {
          const backdrop = this.panel.add(0xd0).readPointer();
          if (backdrop.isNull()) return;
          setBackdrop(backdrop, str('UI/textures/level_ban_0'), empty);
          raiseVoucherHeader(this.panel);
        } catch (error) {
          console.error('福袋钓鱼游背景: ' + error);
        }
      },
    });

    // RUIPlaceVoucherExplorerPanel.ifgjmdchckd fills both currency buttons.
    // Slot 0xb0 holds the original location model selected by the player.
    Interceptor.attach(game.base.add(0xff2c20), {
      onEnter(args) {
        if (placeKey(args[0].add(0xb0).readPointer()) === pond) this.panel = args[0];
      },
      onLeave() {
        if (!this.panel) return;
        try {
          const label = (offset, text) => {
            const widget = this.panel.add(offset).readPointer();
            if (!widget.isNull()) setText(widget, str(text), empty);
          };
          const offer = getOffer();
          // ioogkpngiik.ecdgbohiooi stores game minutes. 24 game minutes = one real minute.
          const duration = offer.isNull() ? '限时开放' : `限时 ${offer.add(0x20).readS32() / 24} 分钟（现实时间）`;
          label(0xd8, '福袋钓鱼游');
          label(0xb8, `前往福袋地图，迎接下一竿的惊喜！\n\n• ${duration}\n• 仅限手竿单钩，只能钓到福袋\n• 时间结束后自动返回图一`);
          label(0xe8, '使用金币购票，购票成功后直接进入。');
          const silver = this.panel.add(0xc0).readPointer();
          if (silver.isNull()) return;
          // RUICoinsButton renders its own disabled style from the action model.
          const action = getAction(silver, empty);
          if (!action.isNull()) {
            setEnabled(action, 0, empty);
            setCaption(action, str('不可用'), empty);
          }
        } catch (error) {
          console.error('福袋钓鱼游购票面板: ' + error);
        }
      },
    });

    // RUIPlaceVoucherExplorerPanel.kgalghebleb is the purchase success
    // delegate. The frame callback runs after the original panel update.
    Interceptor.attach(game.base.add(0xff3310), {
      onEnter(args) {
        if (placeKey(args[0].add(0xb0).readPointer()) === pond) onPurchased();
      },
    });

    // BanWelcome builds the stock notice at this call site. Keep its native
    // modal, confirmation callback and close behaviour.
    Interceptor.attach(game.base.add(0x70dce0), {
      onEnter(args) {
        if (!this.returnAddress.equals(game.base.add(0xde88a1)) || !isGiftPond()) return;
        args[1] = str('欢迎来到福袋地图！');
        args[2] = str('本次钓鱼游仅限手竿单钩。这里的鱼获只有福袋。\n\n剩余时间请看屏幕顶部，到期会自动返回图一。\n\n祝你好运，期待你下一竿的惊喜！');
      },
    });

    // The stock voucher watchdog asks the player to leave at this call site.
    // Gift Pond has its own server-authorized automatic return.
    const showHint = game.base.add(0x579820);
    const show = new NativeFunction(showHint, 'pointer', ['pointer', 'int', 'bool', 'int', 'pointer']);
    Interceptor.replace(showHint, new NativeCallback(function (text, style, visible, reason, info) {
      if (this.returnAddress.equals(game.base.add(0x7e1db0)) && ownsExpiry() && isGiftPond()) return empty;
      return show(text, style, visible, reason, info);
    }, 'pointer', ['pointer', 'int', 'bool', 'int', 'pointer']));
  }

  function initHUD() {
    const core = image('UnityEngine.CoreModule');
    const go = klass(core, 'UnityEngine', 'GameObject');
    const rect = klass(core, 'UnityEngine', 'RectTransform');
    const object = klass(core, 'UnityEngine', 'Object');
    const canvasType = klass(image('UnityEngine.UIModule'), 'UnityEngine', 'Canvas');
    const ui = image('UnityEngine.UI');
    const textType = klass(ui, 'UnityEngine.UI', 'Text');
    const graphic = klass(ui, 'UnityEngine.UI', 'Graphic');
    const fontType = klass(image('UnityEngine.TextRenderingModule'), 'UnityEngine', 'Font');
    const resources = klass(core, 'UnityEngine', 'Resources');
    const systemType = klass(image('mscorlib'), 'System', 'Type');
    const runtimeType = type => typeObject(classType(type));
    const add = method(go, 'AddComponent', 1);
    const ctor = method(go, '.ctor', 2);

    function make(name, type) {
      const types = arrayNew(systemType, 1);
      types.add(32).writePointer(runtimeType(type));
      const obj = objectNew(go);
      call(ctor, obj, str(name), types);
      return obj;
    }
    const setActive = method(go, 'SetActive', 1);
    const root = make('Gift Pond Timer', rect);
    const destroy = method(object, 'Destroy', 1);
    try {
      call(method(object, 'DontDestroyOnLoad', 1), empty, root);
      const canvas = call(add, root, runtimeType(canvasType));
      call(method(canvasType, 'set_renderMode', 1), canvas, 0); // ScreenSpaceOverlay
      call(method(canvasType, 'set_sortingOrder', 1), canvas, 28000);
      const textObject = make('Remaining time', rect);
      const transform = method(go, 'get_transform', 0);
      const t = call(transform, textObject);
      call(method(rect, 'SetParent', 2), t, call(transform, root), 0);
      call(method(rect, 'set_anchorMin', 1), t, [0.5, 1]);
      call(method(rect, 'set_anchorMax', 1), t, [0.5, 1]);
      call(method(rect, 'set_pivot', 1), t, [0.5, 1]);
      call(method(rect, 'set_anchoredPosition', 1), t, [0, -15]);
      call(method(rect, 'set_sizeDelta', 1), t, [260, 35]);
      const label = call(add, textObject, runtimeType(textType));
      const font = call(method(resources, 'GetBuiltinResource', 2), empty, runtimeType(fontType), str('LegacyRuntime.ttf'));
      if (font.isNull()) throw Error('游戏未返回内置字体');
      call(method(textType, 'set_font', 1), label, font);
      call(method(textType, 'set_fontSize', 1), label, 22);
      call(method(textType, 'set_alignment', 1), label, 4); // MiddleCenter
      call(method(graphic, 'set_raycastTarget', 1), label, 0);
      const setText = method(textType, 'set_text', 1);
      const outlineType = klass(ui, 'UnityEngine.UI', 'Outline');
      call(add, textObject, runtimeType(outlineType));
      return {
        show(text) {
          if (text) call(setText, label, str(text));
          call(setActive, root, text ? 1 : 0);
        },
      };
    } catch (error) {
      call(destroy, empty, root);
      throw error;
    }
  }

  function sceneCalls() {
    const active = resolve(Memory.allocUtf8String('UnityEngine.SceneManagement.SceneManager::GetActiveScene_Injected'));
    const lookup = resolve(Memory.allocUtf8String('UnityEngine.SceneManagement.Scene::GetNameInternal'));
    if (active.isNull() || lookup.isNull()) return null;
    return {
      active: new NativeFunction(active, 'void', ['pointer']),
      lookup: new NativeFunction(lookup, 'pointer', ['int']),
    };
  }
  const handle = Memory.alloc(4);
  let hud, deadline = 0, nextRender = 0, nextPoll = 0, polling = false, displayed = '';
  let enterPond = false, expired = false, nextReturnAttempt = 0;
  let mainThread, scenes, travelMethods;
  function activeScene() {
    scenes ||= sceneCalls();
    if (!scenes) return '';
    scenes.active(handle);
    const sceneID = handle.readS32();
    return sceneID !== 0 ? readString(scenes.lookup(sceneID)) : '';
  }
  function travelTo(key) {
    if (!travelMethods) {
      const place = klass(image('Assembly-CSharp'), '', 'fnnjdejhppp');
      travelMethods = {
        place,
        ctor: method(place, '.ctor', 1),
        useVoucher: method(place, 'fbdkgoclcpk', 0),
        travel: method(place, 'jmbcjfdcdjn', 3),
      };
    }
    const model = objectNew(travelMethods.place);
    call(travelMethods.ctor, model, str(key));
    if (placeKey(model) !== key) throw Error('缺少切图地点 ' + key);
    // The native confirmation handler invokes this same transition. Let the
    // location model select the destination type used by the map picker.
    const voucher = call(travelMethods.useVoucher, model).add(0x10).readU8();
    call(travelMethods.travel, model, voucher, 0, empty);
  }

  localize();
  const getOffer = exposeGiftPondOffer();
  requirePondTicket();
  installGiftPondDialogs(getOffer, () => activeScene() === pond && !getOffer().isNull(), () => deadline !== 0,
    () => { enterPond = true; });
  // A native route may already be in progress when the purchase panel closes.
  Interceptor.attach(game.base.add(0x572b50), {
    onEnter(args) { if (enterPond && placeKey(args[0]) === pond) enterPond = false; },
  });
  // Fisher.Update first runs after the game has initialized the Unity scene API.
  Interceptor.attach(game.base.add(0x756350), {
    onEnter() { mainThread = this.threadId; },
  });
  Interceptor.attach(user32.getExportByName('PeekMessageW'), {
    onLeave() {
      if (this.threadId !== mainThread) return;
      const now = Date.now();
      if (now < nextRender) return;
      nextRender = now + 200;
      try {
        const scene = activeScene();
        const inside = scene === pond;
        if (enterPond) {
          enterPond = false;
          if (!inside && scene.startsWith('level_')) travelTo(pond);
        }
        if (inside && !polling && now >= nextPoll) {
          polling = true;
          nextPoll = now + 2000;
          void readStatus().then(state => {
            const remainingMs = state.remainingMs ?? state.remaining * 1000;
            if (!state.inPond) {
              expired = false;
              return;
            }
            if (!Number.isInteger(remainingMs) || remainingMs < 0) return;
            const received = Date.now();
            deadline = received + remainingMs;
            expired = remainingMs === 0;
            if (!expired) nextPoll = received + Math.min(2000, remainingMs);
          }).catch(() => {}).finally(() => { polling = false; });
        }
        if (!inside) {
          deadline = nextPoll = nextReturnAttempt = 0;
          expired = false;
        } else if (expired && now >= nextReturnAttempt) {
          nextReturnAttempt = now + 10000;
          travelTo(mapOne);
        }
        const seconds = Math.max(0, Math.ceil((deadline - now) / 1000));
        const label = deadline ? `福袋钓鱼游  ${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}` : '';
        if (label !== displayed) {
          hud ??= initHUD();
          hud.show(label);
          displayed = label;
        }
      } catch (error) {
        console.error('福袋钓鱼游计时: ' + error);
      }
    },
  });
}
