// Stock 4.0.25034. The launcher verifies the assembly before installing this hook.
function installLuckyBagResult() {
  const game = Process.getModuleByName('GameAssembly.dll');
  const user32 = Process.getModuleByName('user32.dll');
  const bind = (name, result, args) => new NativeFunction(game.getExportByName('il2cpp_' + name), result, args);
  const className = bind('class_get_name', 'pointer', ['pointer']);
  const newObject = bind('object_new', 'pointer', ['pointer']);
  const retain = bind('gchandle_new', 'uint', ['pointer', 'uint8']);
  const retained = bind('gchandle_get_target', 'pointer', ['uint']);
  const release = bind('gchandle_free', 'void', ['uint']);
  const resolve = bind('resolve_icall', 'pointer', ['pointer']);
  const resultCtor = new NativeFunction(game.base.add(0xd494f0), 'void', ['pointer', 'pointer', 'pointer', 'pointer']);
  const openDialog = new NativeFunction(game.base.add(0xcdeb30), 'pointer', ['pointer', 'uint8', 'pointer']);
  const use = game.base.add(0x60c200); // bbpmdcodcee.ljbipgaecel, 4/8
  const empty = ptr(0);
  let resultClass = empty;
  let dialog = 0;
  let dialogThread = 0;
  let nextDialogCheck = 0;
  let gameObject, active;
  let opening = false;
  const callbacks = new Set();
  const calls = new Map();
  const displayed = new Set();
  const queue = [];

  function guidAt(address) {
    return address.readU64().toString(16).padStart(16, '0') + address.add(8).readU64().toString(16).padStart(16, '0');
  }

  function isDialogOpen() {
    const window = retained(dialog);
    if (window.isNull() || window.add(0x10).readPointer().isNull()) return false;
    // Unity's internal call table may still be initializing when the launcher attaches.
    if (!gameObject) {
      gameObject = new NativeFunction(resolve(Memory.allocUtf8String('UnityEngine.Component::get_gameObject')), 'pointer', ['pointer']);
      active = new NativeFunction(resolve(Memory.allocUtf8String('UnityEngine.GameObject::get_activeInHierarchy')), 'uint8', ['pointer']);
    }
    const object = gameObject(window);
    return !object.isNull() && active(object);
  }

  function observeReply(method) {
    Interceptor.attach(method, {
      onEnter(args) {
        if (!calls.size) return;
        const reply = args[2];
        if (reply.compare(ptr(0x10000)) < 0 || className(reply.readPointer()).readCString() !== 'emifcdomieb') return;
        const removed = reply.add(0x10).readPointer(); // pcnefbpgdhl.iaimladeglm
        const preview = reply.add(0x28).readPointer(); // emifcdomieb.nbkhfhenbag
        if (removed.isNull() || removed.add(0x18).readU64().toNumber() !== 1 ||
            preview.isNull() || preview.add(0x18).readU64().toNumber() === 0) return;
        const guid = guidAt(removed.add(0x20));
        const thread = calls.get(guid);
        if (!thread || displayed.has(guid)) return;
        calls.delete(guid);
        displayed.add(guid);
        if (displayed.size > 128) displayed.delete(displayed.values().next().value);
        this.reward = { handle: retain(reply, 0), thread };
      },
      onLeave() {
        // The base inventory delta and native success callback complete first.
        if (this.reward) queue.push(this.reward);
      },
    });
  }

  Interceptor.attach(use, {
    onEnter(args) {
      if (args[1].toInt32() !== 0 || args[2].isNull() || args[3].isNull()) return;
      const method = args[3].add(24).readPointer();
      if (method.isNull()) return;
      if (!callbacks.has(method.toString())) {
        observeReply(method);
        callbacks.add(method.toString());
      }
      calls.set(guidAt(args[2]), this.threadId);
      if (calls.size > 128) calls.delete(calls.keys().next().value);
    },
  });

  Interceptor.attach(user32.getExportByName('PeekMessageW'), {
    onLeave() {
      if (opening || this.threadId !== (dialog ? dialogThread : queue[0]?.thread)) return;
      if (dialog) {
        const now = Date.now();
        if (now < nextDialogCheck) return;
        nextDialogCheck = now + 100;
        if (isDialogOpen()) return;
        release(dialog);
        dialog = 0;
      }
      if (!queue.length || queue[0].thread !== this.threadId) return;
      const {handle} = queue.shift();
      opening = true;
      try {
        if (resultClass.isNull()) resultClass = findLuckyBagClientClass(bind, 'blehdkolhfl');
        const response = retained(handle);
        if (resultClass.isNull() || response.isNull()) return;
        const model = newObject(resultClass);
        if (model.isNull()) return;
        const modelHandle = retain(model, 0);
        try {
          resultCtor(model, empty, response, empty);
          const window = openDialog(model, 1, empty);
          if (!window.isNull()) {
            dialog = retain(window, 0);
            dialogThread = this.threadId;
          }
        } finally {
          release(modelHandle);
        }
      } finally {
        release(handle);
        opening = false;
      }
    },
  });
  Interceptor.flush();
}
