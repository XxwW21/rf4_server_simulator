/* global rpc, Process, Interceptor, NativeCallback, NativeFunction, Socket, Memory, ptr */
'use strict';

// The game owns the prefab, text layout, blur, input and close animation.
function nativeStoreDialogs(game, user32, uiThread) {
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
        const { title, detail, confirm } = request.message;
        const buttons = arrayNew(buttonType, confirm ? 2 : 1);
        // Original RUIMessageBox enum: 0 OK, 2 Yes, 3 No.
        buttons.add(32).writeS32(confirm ? 2 : 0);
        if (confirm) buttons.add(36).writeS32(3);
        const string = value => stringNew(Memory.allocUtf16String(value), value.length);
        const box = factory(0, string(title), string(detail), 0, ptr(0), buttons, ptr(0));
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

function installStorePatch(settings) {
  const unity = Process.getModuleByName('UnityPlayer.dll');
  const user32 = Process.getModuleByName('user32.dll');
  const target = unity.base.add(0x60000);
  const original = new NativeFunction(target, 'void', ['pointer']);
  const activeWindow = new NativeFunction(
    user32.getExportByName('GetActiveWindow'), 'pointer', []);
  let thread, show, busy = false;

  async function connect(event) {
    const conn = await Socket.connect({ host: '127.0.0.1', port: settings.port });
    try {
      const line = JSON.stringify({ ...event, key: settings.key })
        .replace(/[\u007f-\uffff]/g, char => '\\u' + char.charCodeAt(0).toString(16).padStart(4, '0'));
      await write(conn, line + '\n');
      return conn;
    } catch (error) {
      await conn.close();
      throw error;
    }
  }

  function write(conn, value) {
    return conn.output.writeAll(Uint8Array.from(value, char => char.charCodeAt(0)).buffer);
  }

  async function read(conn, limit = 4096) {
    const bytes = [];
    for (;;) {
      const chunk = new Uint8Array(await conn.input.read(512));
      if (chunk.length === 0) throw Error('游戏商店连接已关闭');
      for (const byte of chunk) {
        if (byte === 10) {
          const text = decodeURIComponent(bytes.map(x => '%' + x.toString(16).padStart(2, '0')).join(''));
          return JSON.parse(text);
        }
        if (bytes.length === limit) throw Error('本地连接响应过长');
        bytes.push(byte);
      }
    }
  }

  async function checkout(event) {
    let conn;
    try {
      conn = await connect(event);
      const quote = await read(conn);
      const confirmed = await show(quote);
      if (!quote.confirm || !confirmed) return;
      await write(conn, 'yes\n');
      await show(await read(conn));
    } catch (error) {
      console.error(error);
      await show({ title: '游戏商店', detail: '请求中断，请先核对余额与会员状态。' }).catch(console.error);
    } finally {
      if (conn) await conn.close().catch(console.error);
      busy = false;
    }
  }

  if (settings.luckyBagConfirm) {
    try {
      installGiftPond(async () => {
        const conn = await connect({ giftPond: true });
        try {
          return await read(conn);
        } finally {
          await conn.close();
        }
      });
    } catch (error) {
      console.error('福袋地图补丁: ' + error);
    }
  }

  if (settings.fishDisplay) {
    const report = message => {
      console.log('原生鱼情 ' + message);
      void connect({ fishDisplayDiagnostic: message.slice(0, 400) })
        .then(conn => conn.close()).catch(() => {});
    };
    try {
      installFishDisplayHUD(async deployed => {
        const conn = await connect({ fishDisplay: true, fishDisplayRods: deployed });
        try {
          return await read(conn, 64 * 1024);
        } finally {
          await conn.close();
        }
      }, report);
      report('已启用原生鱼情');
    } catch (error) {
      report('初始化失败：' + error.message);
    }
  }

  Interceptor.replace(target, new NativeCallback(function (value) {
    let url = '';
    try {
      const length = value.add(16).readS32();
      if (length > 0 && length < 2048) url = value.add(20).readUtf16String(length);
    } catch (_) {}
    const match = /^https:\/\/rf4game\.com\/cn\/account\/store\/(gold|premium)\/login\/#rf4[._](gold|premium)[._]([a-z0-9]+)(?:_(\d+))?$/.exec(url);
    if (!match || match[1] !== match[2]) {
      original(value);
      return;
    }
    if (busy) return;
    if (!show) show = nativeStoreDialogs(Process.getModuleByName('GameAssembly.dll'), user32, () => thread);
    busy = true;
    thread = Process.getCurrentThreadId();
    const sku = 'rf4.' + match[2] + '.' + match[3];
    const quantity = match[4] ? Number(match[4]) : 100;
    const window = activeWindow().toString();
    void checkout({ sku, quantity, window });
  }, 'void', ['pointer']));
  Interceptor.flush();
  void connect({ ready: true }).then(conn => conn.close()).catch(console.error);
}

rpc.exports = {
  init(_stage, settings) {
    if (settings.luckyBagConfirm) {
      installLuckyBagConfirm();
      installLuckyBagResult();
      try {
        installBountyFish();
      } catch (error) {
        console.error('奖赏鱼补丁: ' + error);
      }
    }
    installStorePatch(settings);
    if (settings.profileNickname) installProfileNickname();
    if (settings.playerPresence) {
      const report = createPresenceDiagnostic(settings);
      try {
        installPlayerPresence(settings, report);
      } catch (error) {
        report('挂载失败', error.stack ?? error.message);
      }
    }
  },
};
