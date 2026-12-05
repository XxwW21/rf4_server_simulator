function findLuckyBagClientClass(il2cpp, name) {
  const domain = il2cpp('domain_get', 'pointer', []);
  const assemblies = il2cpp('domain_get_assemblies', 'pointer', ['pointer', 'pointer']);
  const imageFor = il2cpp('assembly_get_image', 'pointer', ['pointer']);
  const imageName = il2cpp('image_get_name', 'pointer', ['pointer']);
  const findClass = il2cpp('class_from_name', 'pointer', ['pointer', 'pointer', 'pointer']);
  const count = Memory.alloc(8);
  const list = assemblies(domain(), count);
  for (let i = 0; i < count.readU64().toNumber(); i++) {
    const image = imageFor(list.add(i * Process.pointerSize).readPointer());
    if (imageName(image).readCString() === 'Assembly-CSharp.dll') {
      return findClass(image, Memory.allocUtf8String(''), Memory.allocUtf8String(name));
    }
  }
  return ptr(0);
}

// The launcher calls this only for the matching, unmodified 4.0.25034 assembly.
function installLuckyBagConfirm() {
  const game = Process.getModuleByName('GameAssembly.dll');
  const target = game.base.add(0x97b460); // RUIGameResultWidget.ipdincfdgjp
  const reelIn = game.base.add(0x60a170); // bbpmdcodcee.lgenplaokio
  const keep = new NativeFunction(game.base.add(0x97b870), 'void', ['pointer', 'uint8', 'pointer']);
  const original = new NativeFunction(target, 'void', ['pointer', 'uint8', 'pointer']);
  const il2cpp = (name, result, args) => new NativeFunction(game.getExportByName('il2cpp_' + name), result, args);
  const className = il2cpp('class_get_name', 'pointer', ['pointer']);
  const newObject = il2cpp('object_new', 'pointer', ['pointer']);
  const assign = il2cpp('gc_wbarrier_set_field', 'void', ['pointer', 'pointer', 'pointer']);
  const empty = ptr(0);
  let fishClass = empty;

  Interceptor.replace(target, new NativeCallback((widget, showChoices, method) => {
    const result = widget.add(0x80).readPointer();
    if (result.isNull() || result.add(0x38).readS32() !== 2) {
      original(widget, showChoices, method);
      return;
    }
    const preview = result.add(0x40).readPointer(); // Items projected from 801.f0.
    if (preview.isNull() || preview.add(0x18).readU64().toNumber() !== 1) {
      original(widget, showChoices, method);
      return;
    }
    const item = preview.add(0x20).readPointer();
    if (item.isNull() || className(item.readPointer()).readCString() !== 'hahhfnnfjil') {
      original(widget, showChoices, method);
      return;
    }

    // Reuse the normal keep action's native RPC, callbacks and dialog lifecycle.
    // Its argument slot needs a fish record for the GUID. The item preview remains a bag.
    if (fishClass.isNull()) fishClass = findLuckyBagClientClass(il2cpp, 'lmeocpochih');
    const carrier = fishClass.isNull() ? empty : newObject(fishClass);
    if (carrier.isNull()) return;
    Memory.copy(carrier.add(0x18), item.add(0x18), 16);
    const slot = result.add(0x50);
    const prior = slot.readPointer();
    assign(result, slot, carrier);
    try {
      keep(widget, 0, empty);
    } finally {
      assign(result, slot, prior);
    }
  }, 'void', ['pointer', 'uint8', 'pointer']));

  // The third wire argument already exists, and the server otherwise ignores it.
  Interceptor.attach(reelIn, { onEnter(args) { args[1] = ptr(0x52463442); } });
  Interceptor.flush();
}
