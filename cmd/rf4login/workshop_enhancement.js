/* global Memory, NativeFunction, Interceptor, Process, Socket, NULL, rpc, nativeStoreDialogs */
'use strict';

function installWorkshopEnhancement(settings) {
  const game = Process.getModuleByName('GameAssembly.dll');
  const user32 = Process.getModuleByName('user32.dll');
  const bind = (name, ret, args) => new NativeFunction(game.getExportByName('il2cpp_' + name), ret, args);
  const domain = bind('domain_get', 'pointer', []);
  const assemblies = bind('domain_get_assemblies', 'pointer', ['pointer', 'pointer']);
  const assemblyImage = bind('assembly_get_image', 'pointer', ['pointer']);
  const imageName = bind('image_get_name', 'pointer', ['pointer']);
  const classFromName = bind('class_from_name', 'pointer', ['pointer', 'pointer', 'pointer']);
  const classType = bind('class_get_type', 'pointer', ['pointer']);
  const typeObject = bind('type_get_object', 'pointer', ['pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const getField = bind('field_get_value', 'void', ['pointer', 'pointer', 'pointer']);
  const getMethods = bind('class_get_methods', 'pointer', ['pointer', 'pointer']);
  const getMethodName = bind('method_get_name', 'pointer', ['pointer']);
  const getParamCount = bind('method_get_param_count', 'uint', ['pointer']);
  const getNested = bind('class_get_nested_types', 'pointer', ['pointer', 'pointer']);
  const getClassName = bind('class_get_name', 'pointer', ['pointer']);
  const stringNew = bind('string_new_utf16', 'pointer', ['pointer', 'int']);
  const stringChars = bind('string_chars', 'pointer', ['pointer']);
  const stringLength = bind('string_length', 'int', ['pointer']);
  const resolve = bind('resolve_icall', 'pointer', ['pointer']);
  const cString = text => Memory.allocUtf8String(text);
  const textValue = text => stringNew(Memory.allocUtf16String(text), text.length);
  const itemNames = new Map(Object.entries(settings.workshopItems));
  const quoteCaption = '强化';
  const quoteButtonName = 'RF4WorkshopReelQuote';
  const templatePath = 'ui/prefabs/controls/toolbar_button_general';
  const slot = Memory.alloc(Process.pointerSize);
  let initialized, mainThread, dialogThread, current, show, workshopReturn, opening = false;

  function classIn(image, scope, name) {
    const type = classFromName(image, cString(scope), cString(name));
    if (type.isNull()) throw new Error('缺少游戏界面类型 ' + name);
    return type;
  }

  function nativeMethod(type, name, count, output, args) {
    const info = findMethod(type, cString(name), count);
    if (info.isNull() || info.readPointer().isNull()) throw new Error('缺少游戏界面方法 ' + name);
    const code = info.readPointer();
    const method = new NativeFunction(code, output, ['pointer', ...args, 'pointer']);
    return { code, call: (self, ...values) => method(self, ...values, info) };
  }

  function field(type, name) {
    const info = findField(type, cString(name));
    if (info.isNull()) throw new Error('缺少游戏界面字段 ' + name);
    return info;
  }

  function reference(object, info) {
    getField(object, info, slot);
    return slot.readPointer();
  }

  function engine(name, ret, args) {
    const address = resolve(cString('UnityEngine.' + name));
    if (address.isNull()) throw new Error('缺少场景方法 ' + name);
    return new NativeFunction(address, ret, args);
  }

  function initialize() {
    const size = Memory.alloc(Process.pointerSize);
    const list = assemblies(domain(), size);
    let scripts, core;
    for (let i = 0; i < size.readU64().toNumber(); i++) {
      const image = assemblyImage(list.add(i * Process.pointerSize).readPointer());
      const label = imageName(image).readCString();
      if (label === 'Assembly-CSharp.dll') scripts = image;
      if (label === 'UnityEngine.CoreModule.dll') core = image;
    }
    if (!scripts || !core) return false;
    const ui = name => classIn(scripts, 'RF4.Client.UI', name);
    const explorer = name => classIn(scripts, 'RF4.Client.UI.Explorer', name);
    const panel = explorer('RUIWorkshopRepairItemExplorerPanel');
    const workshopList = explorer('RUIWorkshopRepairExplorerPanel');
    const content = explorer('RUIExplorerContentContainer');
    const footer = explorer('RUIRepairFooter');
    const action = ui('RUIActionButton');
    const button = ui('RUIButton');
    const toolbarItem = ui('RUIToolbarItem');
    const model = classIn(scripts, '', 'nkfihpigoil');
    const label = classIn(scripts, '', 'UILabel');
    const rect = classIn(scripts, '', 'UIRect');
    const widget = classIn(scripts, '', 'UIWidget');
    const preview = field(panel, 'm_preview');
    const panelFooter = field(panel, 'm_footer');
    const backButton = field(content, 'm_btnBack');
    const silverAction = field(footer, 'm_btnSilver');
    const detailsAction = field(footer, 'm_btnDetails');
    const readLabel = nativeMethod(label, 'get_text', 0, 'pointer', []).call;
    const writeLabel = nativeMethod(label, 'set_text', 1, 'void', ['pointer']).call;
    const bindAction = nativeMethod(action, 'kdcicanjmkh', 1, 'void', ['pointer']).call;
    const enableAction = nativeMethod(model, 'pcnoplhaffh', 1, 'pointer', ['bool']).call;
    const methods = Memory.alloc(Process.pointerSize).writePointer(NULL);
    let factoryInfo = getMethods(model, methods);
    while (!factoryInfo.isNull() &&
           (getMethodName(factoryInfo).readCString() !== 'dcekhfpjehi' || getParamCount(factoryInfo) !== 2)) {
      factoryInfo = getMethods(model, methods);
    }
    if (factoryInfo.isNull() || factoryInfo.readPointer().isNull()) throw new Error('缺少原生按钮操作工厂');
    const makeAction = new NativeFunction(factoryInfo.readPointer(), 'pointer', ['pointer', 'pointer', 'pointer']);
    const updateAnchors = nativeMethod(rect, 'ResetAndUpdateAnchors', 0, 'void', []).call;
    const nested = Memory.alloc(Process.pointerSize).writePointer(NULL);
    let anchorPoint = getNested(rect, nested);
    while (!anchorPoint.isNull() && getClassName(anchorPoint).readCString() !== 'AnchorPoint') {
      anchorPoint = getNested(rect, nested);
    }
    if (anchorPoint.isNull()) throw new Error('缺少原生布局锚点');
    const anchors = ['leftAnchor', 'rightAnchor', 'bottomAnchor', 'topAnchor'].map(name => field(rect, name));
    const moveAnchor = nativeMethod(anchorPoint, 'Set', 3, 'void', ['pointer', 'float', 'float']).call;
    const adoptCollider = nativeMethod(widget, 'ResizeCollider', 0, 'void', []).call;
    const widgetVisible = nativeMethod(widget, 'get_isVisible', 0, 'bool', []).call;
    const resources = classIn(core, 'UnityEngine', 'Resources');
    const loadInfo = findMethod(resources, cString('Load'), 2);
    if (loadInfo.isNull() || loadInfo.readPointer().isNull()) throw new Error('缺少游戏原生控件加载方法');
    const loadPrefab = new NativeFunction(loadInfo.readPointer(), 'pointer', ['pointer', 'pointer', 'pointer']);
    const objectType = classIn(core, 'UnityEngine', 'Object');
    const setName = nativeMethod(objectType, 'set_name', 1, 'void', ['pointer']).call;
    const getComponents = engine('GameObject::GetComponentsInternal', 'pointer',
      ['pointer', 'pointer', 'bool', 'bool', 'bool', 'bool', 'pointer']);
    const objectOf = engine('Component::get_gameObject', 'pointer', ['pointer']);
    const transformOf = engine('GameObject::get_transform', 'pointer', ['pointer']);
    const parentOf = engine('Transform::GetParent', 'pointer', ['pointer']);
    const find = engine('Transform::FindRelativeTransformWithPath', 'pointer', ['pointer', 'pointer', 'bool']);
    const clone = engine('Object::Internal_CloneSingleWithParent', 'pointer', ['pointer', 'pointer', 'bool']);
    const setActive = engine('GameObject::SetActive', 'void', ['pointer', 'bool']);
    const getActive = engine('GameObject::get_activeInHierarchy', 'bool', ['pointer']);
    const findAll = engine('ResourcesAPIInternal::FindObjectsOfTypeAll', 'pointer', ['pointer']);
    const activeWindow = new NativeFunction(user32.getExportByName('GetActiveWindow'), 'pointer', []);
    const toolbarItemType = typeObject(classType(toolbarItem));
    const panelType = typeObject(classType(panel));
    const workshopListType = typeObject(classType(workshopList));
    const contentType = typeObject(classType(content));
    const labelType = typeObject(classType(label));
    const widgetType = typeObject(classType(widget));
    const gameObjectType = typeObject(classType(classIn(core, 'UnityEngine', 'GameObject')));

    function items(array) {
      if (array.isNull()) return [];
      const result = [];
      const count = array.add(3 * Process.pointerSize).readU64().toNumber();
      if (count > 2048) return result;
      for (let i = 0; i < count; i++) {
        const item = array.add((4 + i) * Process.pointerSize).readPointer();
        if (!item.isNull()) result.push(item);
      }
      return result;
    }

    function children(object, type, recursive) {
      return items(getComponents(object, type, 0, recursive ? 1 : 0, 1, 0, NULL));
    }

    function labelText(component) {
      if (component.isNull()) return '';
      const text = readLabel(component);
      if (text.isNull()) return '';
      const length = stringLength(text);
      return length > 0 && length <= 512 ? stringChars(text).readUtf16String(length) : '';
    }

    function selectedName(view) {
      if (!getActive(objectOf(view))) return '';
      const equipment = reference(view, preview);
      if (equipment.isNull()) return '';
      for (const node of children(objectOf(equipment), labelType, true)) {
        const name = labelText(node).trim().toLowerCase();
        if (itemNames.has(name)) return itemNames.get(name);
      }
      return '';
    }

    function footerAnchors(view) {
      const activeFooter = reference(view, panelFooter);
      if (activeFooter.isNull()) return null;
      const silver = reference(activeFooter, silverAction);
      if (silver.isNull()) return null;
      const silverTransform = transformOf(objectOf(silver));
      if (silverTransform.isNull()) return null;
      const container = parentOf(silverTransform);
      return container.isNull() ? null : { silverTransform, container, activeFooter };
    }

    function detailsAreVisible(activeFooter) {
      const details = reference(activeFooter, detailsAction);
      if (details.isNull()) return false;
      const object = objectOf(details);
      if (!getActive(object)) return false;
      const [detailsWidget] = children(object, widgetType, false);
      return Boolean(detailsWidget && widgetVisible(detailsWidget));
    }

    function syncQuoteVisibility() {
      const visible = !detailsAreVisible(current.activeFooter);
      if (visible === current.visible) return;
      current.visible = visible;
      setActive(current.object, visible ? 1 : 0);
      if (visible) {
        updateAnchors(current.layout);
        adoptCollider(current.layout);
        writeLabel(current.caption, textValue(quoteCaption));
      }
    }

    function refresh(panels) {
      const selected = panels.find(selectedName);
      if (selected && current && selected.equals(current.panel)) {
        syncQuoteVisibility();
        return;
      }
      if (current) {
        // Unity may already have disposed the previous panel and its children.
        const previous = panels.find(view => view.equals(current.panel));
        const layout = previous && footerAnchors(previous);
        if (layout) {
          const existing = find(layout.container, textValue(quoteButtonName), 0);
          if (!existing.isNull()) setActive(objectOf(existing), 0);
        }
        current = undefined;
      }
      if (!selected) return;
      const footerLayout = footerAnchors(selected);
      if (!footerLayout) return;
      const { silverTransform, container, activeFooter } = footerLayout;
      const cached = find(container, textValue(quoteButtonName), 0);
      let object;
      if (cached.isNull()) {
        const template = loadPrefab(textValue(templatePath), gameObjectType, loadInfo);
        if (template.isNull()) throw new Error('缺少工坊原生文字按钮预制件');
        object = clone(template, container, 0);
        if (!object.isNull()) setName(object, textValue(quoteButtonName));
      } else {
        object = objectOf(cached);
      }
      if (object.isNull()) return;
      setActive(object, 0);
      const [control] = children(object, toolbarItemType, false);
      const [layout] = children(object, widgetType, false);
      if (!control || !layout) return;
      const transform = transformOf(object);
      const authoredLabel = find(transform, textValue('label'), 0);
      if (authoredLabel.isNull()) return;
      const [caption] = children(objectOf(authoredLabel), labelType, false);
      if (!caption) return;

      const quoteAction = makeAction(NULL, textValue(quoteCaption), factoryInfo);
      if (quoteAction.isNull()) return;
      enableAction(quoteAction, 1);
      bindAction(control, quoteAction);
      const icon = find(transform, textValue('icon'), 0);
      if (!icon.isNull()) setActive(objectOf(icon), 0);
      // Anchor the native border to the silver button's left edge and height.
      const offsets = [-144, -18, -2, 2];
      for (const [i, which] of anchors.entries()) {
        const anchor = reference(layout, which);
        if (anchor.isNull()) return;
        moveAnchor(anchor, silverTransform, i === 3 ? 1 : 0, offsets[i]);
      }
      current = { panel: selected, object, control, caption, layout, activeFooter };
      syncQuoteVisibility();
      console.log('WORKSHOP_FOOTER_BUTTON_READY');
    }

    const invalidate = nativeMethod(footer, 'OnInvalidate', 0, 'void', []);
    Interceptor.attach(invalidate.code, {
      onEnter(args) { this.footer = args[0]; },
      onLeave() {
        mainThread = this.threadId;
        if (current?.activeFooter.equals(this.footer)) syncQuoteVisibility();
      },
    });
    const click = nativeMethod(button, 'OnClick', 0, 'void', []);
    const triggerBack = nativeMethod(action, 'OnTrigger', 0, 'void', []).call;

    function finishWorkshopReturn(request, event) {
      workshopReturn = undefined;
      clearTimeout(request.timeout);
      console.log(event);
      request.resolve();
    }

    function returnToWorkshop(view) {
      return new Promise(resolve => {
        const request = { view, resolve, triggered: false, nextCheck: 0 };
        request.timeout = setTimeout(() => {
          if (workshopReturn === request) {
            finishWorkshopReturn(request, 'WORKSHOP_RETURN_ERROR workshop list did not appear');
          }
        }, 3000);
        workshopReturn = request;
      });
    }

    function navigateBack(request) {
      const now = Date.now();
      if (now < request.nextCheck) return;
      request.nextCheck = now + 40;
      const detail = items(findAll(panelType)).find(view => view.equals(request.view) && getActive(objectOf(view)));
      if (!detail) {
        if (items(findAll(workshopListType)).some(view => getActive(objectOf(view)))) {
          finishWorkshopReturn(request, 'WORKSHOP_RETURN_HOME');
        }
        return;
      }
      if (request.triggered || !current?.panel.equals(detail)) return;
      for (let parent = parentOf(transformOf(objectOf(detail))); !parent.isNull(); parent = parentOf(parent)) {
        const [owner] = children(objectOf(parent), contentType, false);
        if (!owner) continue;
        const back = reference(owner, backButton);
        if (back.isNull() || !getActive(objectOf(back))) return;
        // OnClick depends on NGUI pointer state. The native Back action runs the same navigation without a pointer event.
        request.triggered = true;
        triggerBack(back);
        return;
      }
    }

    let nextScan = 0;
    Interceptor.attach(user32.getExportByName('PeekMessageW'), {
      onLeave() {
        if ((mainThread && this.threadId !== mainThread) || activeWindow().isNull()) return;
        if (workshopReturn) {
          const request = workshopReturn;
          try {
            navigateBack(request);
          } catch (error) {
            finishWorkshopReturn(request, 'WORKSHOP_RETURN_ERROR ' + error.message);
          }
        }
        const now = Date.now();
        if (now < nextScan) return;
        dialogThread = this.threadId;
        nextScan = now + 600;
        try {
          refresh(items(findAll(panelType)).filter(view => getActive(objectOf(view))));
        } catch (error) {
          console.log('WORKSHOP_LAYOUT_ERROR ' + error.stack);
        }
      },
    });
    Interceptor.attach(click.code, {
      onEnter(args) {
        if (!current?.control.equals(args[0]) || !current.visible || opening || detailsAreVisible(current.activeFooter)) return;
        mainThread = this.threadId;
        const { panel: activePanel, control } = current;
        const selection = selectedName(activePanel);
        if (!selection) return;
        const stillSelected = () => current?.control.equals(control) && current.visible &&
          selectedName(activePanel) === selection && !detailsAreVisible(current.activeFooter);
        opening = true;
        requestWorkshop(settings, selection, activeWindow()).then(async quote => {
          if (!stillSelected()) return;
          if (!show) show = nativeWorkshopDialogs(game, user32, () => dialogThread || mainThread);
          const canConfirm = quote.confirm === true;
          const opened = show({ ...quote, confirm: canConfirm });
          console.log('WORKSHOP_QUOTE_REQUESTED');
          if (await opened && canConfirm && stillSelected()) {
            const result = await requestWorkshop(settings, selection, activeWindow(), quote.ticket);
            if (result.returnToWorkshop === true) await returnToWorkshop(activePanel);
            await show({ ...result, confirm: false });
          }
        }).catch(error => console.log('WORKSHOP_QUOTE_ERROR ' + error.message)).finally(() => { opening = false; });
      },
    });
    console.log('WORKSHOP_NATIVE_READY');
    return true;
  }

  const timer = setInterval(() => {
    if (initialized) return;
    try {
      initialized = initialize();
      if (initialized) clearInterval(timer);
    } catch (error) {
      clearInterval(timer);
      console.log('WORKSHOP_INITIALIZATION_ERROR ' + error.message);
    }
  }, 150);
}

async function requestWorkshop(settings, itemId, window, ticket) {
  const conn = await Socket.connect({ host: '127.0.0.1', port: settings.port });
  try {
    const body = JSON.stringify({ key: settings.key, window: window.toString(), workshop: { action: ticket ? 'confirm' : 'quote', itemId, ticket } });
    const request = encodeURIComponent(body + '\n').replace(/%([\da-f]{2})/gi, (_, hex) => String.fromCharCode(parseInt(hex, 16)));
    await conn.output.writeAll(Uint8Array.from(request, c => c.charCodeAt(0)).buffer);
    const data = [];
    while (data.length < 4096) {
      const chunk = new Uint8Array(await conn.input.read(1024));
      if (!chunk.length) break;
      data.push(...chunk);
    }
    const decoded = decodeURIComponent(data.map(byte => '%' + byte.toString(16).padStart(2, '0')).join(''));
    return JSON.parse(decoded);
  } finally {
    await conn.close();
  }
}

function nativeWorkshopDialogs(game, user32, uiThread) {
  const bind = (name, ret, args) => new NativeFunction(game.getExportByName('il2cpp_' + name), ret, args);
  const domain = bind('domain_get', 'pointer', []);
  const assemblies = bind('domain_get_assemblies', 'pointer', ['pointer', 'pointer']);
  const image = bind('assembly_get_image', 'pointer', ['pointer']);
  const imageName = bind('image_get_name', 'pointer', ['pointer']);
  const findClass = bind('class_from_name', 'pointer', ['pointer', 'pointer', 'pointer']);
  const nested = bind('class_get_nested_types', 'pointer', ['pointer', 'pointer']);
  const className = bind('class_get_name', 'pointer', ['pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const arrayNew = bind('array_new', 'pointer', ['pointer', 'uint64']);
  const stringNew = bind('string_new_utf16', 'pointer', ['pointer', 'int']);
  const method = (klass, name, count) => {
    const info = findMethod(klass, Memory.allocUtf8String(name), count);
    if (info.isNull() || info.readPointer().isNull()) throw Error('缺少原生消息框方法');
    return info.readPointer();
  };

  let factory, buttonType, active, waiting;
  function initialize() {
    const count = Memory.alloc(8);
    const list = assemblies(domain(), count);
    let gameImage = ptr(0);
    for (let i = 0; i < count.readU64().toNumber(); i++) {
      const candidate = image(list.add(i * Process.pointerSize).readPointer());
      if (imageName(candidate).readCString() === 'Assembly-CSharp.dll') {
        gameImage = candidate;
        break;
      }
    }
    if (gameImage.isNull()) throw Error('游戏 UI 尚未初始化');
    const klass = findClass(gameImage, Memory.allocUtf8String('RF4.Client.UI'), Memory.allocUtf8String('RUIMessageBox'));
    if (klass.isNull()) throw Error('缺少 RUIMessageBox');
    const iterator = Memory.alloc(8).writePointer(ptr(0));
    let type = nested(klass, iterator);
    while (!type.isNull() && className(type).readCString() !== 'pgdlfmnleaj') type = nested(klass, iterator);
    if (type.isNull()) throw Error('缺少原生按钮枚举');
    const create = method(klass, 'abnpfjldhld', 6);
    Interceptor.attach(method(klass, 'jkabnnjfobj', 1), {
      onEnter(args) {
        if (!active || !active.box.equals(args[0])) return;
        const { resolve } = active;
        active = null;
        resolve(args[1].toInt32() === 2);
      },
    });
    Interceptor.attach(method(klass, 'dmhdffhfcel', 0), {
      onEnter(args) {
        if (!active || !active.box.equals(args[0])) return;
        const { resolve } = active;
        active = null;
        resolve(false);
      },
    });
    buttonType = type;
    factory = new NativeFunction(create, 'pointer', ['int', 'pointer', 'pointer', 'int', 'pointer', 'pointer', 'pointer']);
  }

  Interceptor.attach(user32.getExportByName('PeekMessageW'), {
    onLeave() {
      if (!waiting || this.threadId !== uiThread()) return;
      const request = waiting;
      waiting = null;
      clearTimeout(request.timeout);
      try {
        if (!factory) initialize();
        const { title, detail, confirm, error } = request.message;
        const buttons = arrayNew(buttonType, confirm ? 2 : 1);
        // Original RUIMessageBox enum: 0 OK, 2 Yes, 3 No.
        buttons.add(32).writeS32(confirm ? 2 : 0);
        if (confirm) buttons.add(36).writeS32(3);
        const string = value => stringNew(Memory.allocUtf16String(value), value.length);
        // The game's exception dialog uses style 3 of khlnaplhjbe.
        const box = factory(error === true ? 3 : 0, string(title), string(detail), 0, ptr(0), buttons, ptr(0));
        if (box.isNull()) throw Error('客户端未打开原生消息框');
        active = { box, resolve: request.resolve };
      } catch (error) {
        request.reject(error);
      }
    },
  });
  return message => new Promise((resolve, reject) => {
    const request = { message, resolve, reject };
    request.timeout = setTimeout(() => {
      if (waiting === request) waiting = null;
      reject(Error('游戏主线程未响应'));
    }, 5000);
    waiting = request;
  });
}


const launchWithoutWorkshop = rpc.exports.init;
rpc.exports.init = function (stage, settings) {
  launchWithoutWorkshop(stage, settings);
  if (!settings.workshopItems) return;
  const wait = setInterval(() => {
    if (!Process.findModuleByName('GameAssembly.dll')) return;
    clearInterval(wait);
    installWorkshopEnhancement(settings);
  }, 150);
};
