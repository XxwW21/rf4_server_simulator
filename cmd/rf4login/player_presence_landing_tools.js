/* global Memory, ptr */

// The two landing nets and the sea gaff all use the stock FishNet component.
const presenceLandingToolAssets = new Map([
  ['ef_land_net_2m', { bundle: 'props', asset: 'assets/gfx/accessories/ef_land_net_01/ef_land_net_2m.prefab' }],
  // FishNet slides these model roots up to 2 m behind their stock hand mount.
  ['ef_land_net_3m', { bundle: 'props', asset: 'assets/gfx/accessories/ef_land_net_01/ef_land_net_3m.prefab', gripReach: 2.25 }],
  ['sf_gaff', { bundle: 'props', asset: 'assets/gfx/accessories/sf_gaff/sf_gaff.prefab', gripReach: 2.25 }],
]);

function initializePresenceLandingTools(bind, klass, assembly, unity, visual) {
  const scene = name => klass(assembly, 'RF4.Client.FishingScene', name);
  const fisherType = scene('Fisher');
  const netType = scene('FishNet');
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const classOf = bind('object_get_class', 'pointer', ['pointer']);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const unbox = bind('object_unbox', 'pointer', ['pointer']);
  const getParent = visual.engine('Transform::GetParent', 'pointer', ['pointer']);
  const exception = Memory.alloc(8);
  let source;

  function checkedOffset(type, name, expected) {
    const field = findField(type, Memory.allocUtf8String(name));
    if (field.isNull() || fieldOffset(field).toNumber() !== expected) throw Error('原版抄网字段变更: ' + name);
    return expected;
  }

  const heldOffset = checkedOffset(fisherType, 'kklcnangfcg', 336);
  const itemOffset = checkedOffset(netType, '<nfjcgaalamm>k__BackingField', 176);
  const guidInfo = findMethod(netType, Memory.allocUtf8String('pchlpdepaai'), 0);
  if (guidInfo.isNull() || guidInfo.readPointer().isNull()) throw Error('原版抄网物品接口不可用');

  function instanceGUID(net) {
    exception.writePointer(ptr(0));
    const value = invoke(guidInfo, net, ptr(0), exception);
    if (value.isNull() || !exception.readPointer().isNull()) return;
    const data = unbox(value);
    if (data.isNull()) return;
    const bytes = new Uint8Array(data.readByteArray(16));
    if (bytes.some(byte => byte !== 0)) return Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('');
  }

  function sample(fisher, rentalGaff) {
    const previous = source;
    source = null;
    const net = fisher.add(heldOffset).readPointer();
    if (net.isNull() || !classOf(net).equals(netType) || !unity.alive(net)) return;
    const object = unity.gameObject(net);
    if (object.isNull() || !visual.active(object)) return;
    const item = net.add(itemOffset).readPointer();

    // Fisher parents the model root to one of its named weapon anchors while
    // drawing it. The animation-state callback sets the catching flag later.
    const transform = unity.transform(net);
    if (transform.isNull()) return;
    const parent = getParent(transform);
    if (parent.isNull()) return;
    const mount = unity.gameObject(parent);
    if (mount.isNull()) return;
    const name = visual.nameOf(mount);
    const hand = name === 'DTF_L_GUN_out' ? 'left' : name === 'DTF_R_GUN_out' ? 'right' : undefined;
    if (!hand) return;

    if (previous?.net.equals(net) && previous.item.equals(item)) {
      source = previous;
      if (!source.guid && !item.isNull()) source.guid = instanceGUID(net);
    } else {
      const model = visual.nameOf(object).replace(/(?:\s*\(Clone\))+$/i, '').toLowerCase();
      if (!presenceLandingToolAssets.has(model)) return;
      const guid = item.isNull() ? undefined : instanceGUID(net);
      source = { net, item, model, guid };
    }
    if (!source.guid && !(rentalGaff && source.model === 'sf_gaff')) return;
    return { model: source.model, guid: source.guid, hand, transform };
  }

  return { sample, clearSource() { source = null; } };
}
