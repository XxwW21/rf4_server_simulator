/* global Memory, NativeFunction, ptr, presenceRackAssets */

function initializePresenceHeldRack(bind, klass, assembly, unity, visual) {
  const ns = 'RF4.Client.FishingScene';
  const fisherClass = klass(assembly, ns, 'Fisher');
  const rackClass = klass(assembly, ns, 'RodPod');
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const classOf = bind('object_get_class', 'pointer', ['pointer']);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const unbox = bind('object_unbox', 'pointer', ['pointer']);
  const isChildOf = visual.engine('Transform::IsChildOf', 'bool', ['pointer', 'pointer']);
  const exception = Memory.alloc(8);

  function method(type, name) {
    const info = findMethod(type, Memory.allocUtf8String(name), 0);
    if (info.isNull() || info.readPointer().isNull()) throw Error('缺少原版手持竿架方法 ' + name);
    return info;
  }

  function offset(name, expected) {
    const info = findField(rackClass, Memory.allocUtf8String(name));
    if (info.isNull() || fieldOffset(info).toNumber() !== expected) throw Error('手持竿架字段与客户端基线不匹配 ' + name);
    return expected;
  }

  const heldInfo = method(fisherClass, 'enbliimmaod');
  const equippedInfo = method(rackClass, 'hkpcgmchofj');
  const guidInfo = method(rackClass, 'pchlpdepaai');
  const selected = new NativeFunction(heldInfo.readPointer(), 'pointer', ['pointer', 'pointer']);
  const equipped = new NativeFunction(equippedInfo.readPointer(), 'bool', ['pointer', 'pointer']);
  const modeOffset = offset('mode', 160);
  const itemOffset = offset('<nfjcgaalamm>k__BackingField', 168);
  let source;

  function clearSource() {
    source = null;
  }

  function inventoryGUID(component) {
    exception.writePointer(ptr(0));
    const value = invoke(guidInfo, component, ptr(0), exception);
    if (value.isNull() || !exception.readPointer().isNull()) return null;
    const data = unbox(value);
    if (data.isNull()) return null;
    const bytes = new Uint8Array(data.readByteArray(16));
    return bytes.some(byte => byte !== 0) ? Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('') : null;
  }

  function sample(fisher) {
    const component = selected(fisher, heldInfo);
    // Stock Fisher attaches the selected item's root to a hand anchor. The
    // placement helper has its own preview, and grounded racks use modes 1–3.
    if (component.isNull() || !classOf(component).equals(rackClass) || !unity.alive(component) ||
        component.add(modeOffset).readS32() !== 0 || !equipped(component, equippedInfo)) {
      clearSource();
      return;
    }
    const item = component.add(itemOffset).readPointer();
    const object = unity.gameObject(component);
    const transform = unity.transform(component);
    const owner = unity.transform(fisher);
    if (item.isNull() || object.isNull() || !visual.active(object) || transform.isNull() || owner.isNull() ||
        !isChildOf(transform, owner)) {
      clearSource();
      return;
    }
    if (!source?.component.equals(component) || !source.item.equals(item)) {
      clearSource();
      // The stock asset factory prefixes carried and placed instances alike.
      const model = visual.nameOf(object).replace(/^_PREVIEW_/i, '').replace(/(?:\s*\(Clone\))+$/i, '').toLowerCase();
      if (!presenceRackAssets.has(model)) return;
      const guid = inventoryGUID(component);
      if (!guid) return;
      source = { component, item, model, guid };
    }
    return { model: source.model, guid: source.guid, transform };
  }

  return { sample, clearSource };
}
