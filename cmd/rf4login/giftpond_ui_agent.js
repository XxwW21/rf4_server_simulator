"use strict";

// Injected by frida-inject after the game process starts. The agent only draws
// the purchase dialog; all pricing, deductions, ticket expiry and idempotency
// stay on the server.

const controlDir = Process.getCurrentDir() + "\\rf4_giftpond_ui";

const controlFile = controlDir + "\\control.json";
const choiceFile = controlDir + "\\choice.json";
const notifyFile = controlDir + "\\notify.json";
const logFile = controlDir + "\\agent.log";

let api = null;
let state = null;
let mainThreadId = -1;
let pending = null;
let dialog = null;
let dialogRequestId = "";
let lastRequestId = "";
let pendingNotification = null;
let lastNotificationID = "";
let pinnedHandles = [];

function log(message) {
  try {
    const file = new File(logFile, "a");
    file.write(new Date().toISOString() + " " + message + "\n");
    file.flush();
    file.close();
  } catch (_) {
  }
}

function readJson(path) {
  try {
    const file = new File(path, "r");
    const text = file.readText(4096);
    file.close();
    return JSON.parse(text);
  } catch (error) {
    if (!/unable to open file|No such file or directory/i.test(String(error))) {
      log("readJson failed: " + String(error));
    }
    return null;
  }
}

function writeJson(path, value) {
  const file = new File(path, "w");
  file.write(JSON.stringify(value));
  file.flush();
  file.close();
}

function bind(moduleName, name, returnType, argumentTypes) {
  return new NativeFunction(
    Process.getModuleByName(moduleName).getExportByName(name),
    returnType,
    argumentTypes,
    { scheduling: "exclusive" },
  );
}

function makeApi() {
  return {
    domainGet: bind("GameAssembly.dll", "il2cpp_domain_get", "pointer", []),
    domainGetAssemblies: bind(
      "GameAssembly.dll",
      "il2cpp_domain_get_assemblies",
      "pointer",
      ["pointer", "pointer"],
    ),
    assemblyGetImage: bind(
      "GameAssembly.dll",
      "il2cpp_assembly_get_image",
      "pointer",
      ["pointer"],
    ),
    imageGetName: bind(
      "GameAssembly.dll",
      "il2cpp_image_get_name",
      "pointer",
      ["pointer"],
    ),
    classFromName: bind(
      "GameAssembly.dll",
      "il2cpp_class_from_name",
      "pointer",
      ["pointer", "pointer", "pointer"],
    ),
    classGetMethodFromName: bind(
      "GameAssembly.dll",
      "il2cpp_class_get_method_from_name",
      "pointer",
      ["pointer", "pointer", "int"],
    ),
    classGetNestedTypes: bind(
      "GameAssembly.dll",
      "il2cpp_class_get_nested_types",
      "pointer",
      ["pointer", "pointer"],
    ),
    classGetName: bind(
      "GameAssembly.dll",
      "il2cpp_class_get_name",
      "pointer",
      ["pointer"],
    ),
    arrayNew: bind(
      "GameAssembly.dll",
      "il2cpp_array_new",
      "pointer",
      ["pointer", "ulong"],
    ),
    stringNew: bind(
      "GameAssembly.dll",
      "il2cpp_string_new",
      "pointer",
      ["pointer"],
    ),
    gchandleNew: bind(
      "GameAssembly.dll",
      "il2cpp_gchandle_new",
      "uint32",
      ["pointer", "uint8"],
    ),
    gchandleFree: bind(
      "GameAssembly.dll",
      "il2cpp_gchandle_free",
      "void",
      ["uint32"],
    ),
  };
}

function pin(pointer) {
  if (pointer.isNull()) {
    return pointer;
  }
  pinnedHandles.push(api.gchandleNew(pointer, 0));
  return pointer;
}

function releasePins() {
  for (const handle of pinnedHandles) {
    try {
      api.gchandleFree(handle);
    } catch (_) {
    }
  }
  pinnedHandles = [];
}

function classInImage(image, namespace, name) {
  const klass = api.classFromName(
    image,
    Memory.allocUtf8String(namespace),
    Memory.allocUtf8String(name),
  );
  if (klass.isNull()) {
    throw new Error("class not found: " + namespace + "." + name);
  }
  return klass;
}

function methodInClass(klass, name, parameterCount) {
  const method = api.classGetMethodFromName(
    klass,
    Memory.allocUtf8String(name),
    parameterCount,
  );
  if (method.isNull()) {
    throw new Error("method not found: " + name + "/" + parameterCount);
  }
  return method;
}

function nestedClass(klass, name) {
  const iterator = Memory.alloc(Process.pointerSize);
  iterator.writePointer(ptr(0));
  for (;;) {
    const current = api.classGetNestedTypes(klass, iterator);
    if (current.isNull()) {
      break;
    }
    const currentName = api.classGetName(current);
    if (!currentName.isNull() && currentName.readCString() === name) {
      return current;
    }
  }
  throw new Error("nested class not found: " + name);
}

function makeString(value) {
  const string = api.stringNew(Memory.allocUtf8String(value));
  if (string.isNull()) {
    throw new Error("il2cpp_string_new failed");
  }
  return pin(string);
}

function resolveAssemblyImage(domain) {
  const count = Memory.alloc(Process.pointerSize);
  const assemblies = api.domainGetAssemblies(domain, count);
  if (assemblies.isNull()) {
    return null;
  }
  const total = count.readU64().toNumber();
  for (let index = 0; index < total; index++) {
    const assembly = assemblies.add(index * Process.pointerSize).readPointer();
    const image = api.assemblyGetImage(assembly);
    const imageName = api.imageGetName(image);
    if (!imageName.isNull() && imageName.readCString() === "Assembly-CSharp.dll") {
      return image;
    }
  }
  return null;
}

function init() {
  api = makeApi();
  const domain = api.domainGet();
  if (domain.isNull()) {
    return false;
  }
  const image = resolveAssemblyImage(domain);
  if (image === null) {
    return false;
  }

  const uiRoot = classInImage(image, "", "UIRoot");
  const messageBox = classInImage(image, "RF4.Client.UI", "RUIMessageBox");
  const notification = classInImage(image, "", "clllmakjgcg");
  const buttonType = nestedClass(messageBox, "pgdlfmnleaj");
  const messageBoxMethod = methodInClass(messageBox, "abnpfjldhld", 6);
  const setButtonMethod = methodInClass(messageBox, "kmblcgmpied", 2);
  const buttonMethod = methodInClass(messageBox, "jkabnnjfobj", 1);
  const notifyMethod = methodInClass(notification, "nnfagicdine", 3);
  const updateMethod = methodInClass(uiRoot, "Update", 0);

  state = {
    buttonType,
    showDialog: new NativeFunction(
      messageBoxMethod.readPointer(),
      "pointer",
      ["int", "pointer", "pointer", "int", "pointer", "pointer"],
      { scheduling: "exclusive" },
    ),
    setButtonLabel: new NativeFunction(
      setButtonMethod.readPointer(),
      "void",
      ["pointer", "int", "pointer"],
      { scheduling: "exclusive" },
    ),
    notify: new NativeFunction(
      notifyMethod.readPointer(),
      "void",
      ["pointer", "float", "int"],
      { scheduling: "exclusive" },
    ),
    buttonMethod,
  };

  Interceptor.attach(updateMethod.readPointer(), {
    onEnter() {
      if (mainThreadId < 0) {
        mainThreadId = Process.getCurrentThreadId();
      }
    },
    onLeave() {
      if (Process.getCurrentThreadId() !== mainThreadId) {
        return;
      }
      if (pendingNotification) {
        const command = pendingNotification;
        pendingNotification = null;
        lastNotificationID = command.id;
        try {
          state.notify(
            api.stringNew(Memory.allocUtf8String(command.text)),
            5,
            0,
          );
          log("notification shown " + command.id + " text=" + command.text);
        } catch (error) {
          log("notification failed: " + String(error) + "\n" + error.stack);
        } finally {
          writeJson(notifyFile, {});
        }
      }
      if (!dialog && pending) {
        try {
          renderDialog(pending);
        } catch (error) {
          log("render failed: " + String(error) + "\n" + error.stack);
          send({ kind: "giftpond_ui_error", error: String(error) });
          pending = null;
        }
      }
    },
  });

  Interceptor.attach(buttonMethod.readPointer(), {
    onEnter(args) {
      if (!dialog || !args[0].equals(dialog)) {
        return;
      }
      const id = args[1].toInt32();
      const currency = id === 1 ? "silver" : id === 2 ? "gold" : "cancel";
      writeJson(choiceFile, {
        requestID: dialogRequestId,
        currency,
      });
      send({ kind: "giftpond_ui_choice", currency });
      lastRequestId = dialogRequestId;
      dialog = null;
      dialogRequestId = "";
      pending = null;
      releasePins();
    },
  });

  writeJson(controlDir + "\\ready.json", {
    ready: true,
    pid: Process.id,
  });
  send({ kind: "giftpond_ui_ready" });
  log("agent ready controlDir=" + controlDir);
  return true;
}

function renderDialog(command) {
  const buttonIds = [1, 2, 3];
  const labels = [
    "银币 " + command.silver,
    "金币 " + command.gold,
    "取消",
  ];
  const buttons = pin(api.arrayNew(state.buttonType, buttonIds.length));
  for (let index = 0; index < buttonIds.length; index++) {
    buttons.add(32 + index * 4).writeS32(buttonIds[index]);
  }

  const title = makeString("福袋池塘机票");
  const text = makeString(
    "进入福袋钓场需要购买飞机票。\n\n" +
      "银币：" + command.silver + "\n金币：" + command.gold + "\n\n" +
      "机票有效期为 30 分钟，期间可继续垂钓福袋。",
  );
  const result = state.showDialog(0, title, text, 0, ptr(0), buttons);
  if (result.isNull()) {
    throw new Error("native message box was not created");
  }
  dialog = pin(result);
  dialogRequestId = command.requestID;
  for (let index = 0; index < buttonIds.length; index++) {
    state.setButtonLabel(dialog, buttonIds[index], makeString(labels[index]));
  }
  log("dialog shown " + command.requestID);
}

let pollCount = 0;
setInterval(() => {
  try {
    if (!state && !init()) {
      return;
    }
    pollCount++;
    if (pollCount === 1) {
      log("polling " + controlFile);
    }
    const notification = readJson(notifyFile);
    if (
      notification &&
      typeof notification.id === "string" &&
      notification.id &&
      typeof notification.text === "string" &&
      notification.text &&
      notification.id !== lastNotificationID
    ) {
      pendingNotification = notification;
    }
    if (pollCount % 4 !== 0 || dialog) {
      return;
    }
    const command = readJson(controlFile);
    if (
      command &&
      command.show === true &&
      typeof command.requestID === "string" &&
      command.requestID &&
      command.requestID !== lastRequestId
    ) {
      pending = command;
    }
  } catch (error) {
    log("poll failed: " + String(error) + "\n" + error.stack);
  }
}, 250);
