/* global Memory, NativeFunction, ptr */

const presenceToolAssets = new Map([
  ['tool_shovel', 'assets/gfx/craft_tools/shovel_base/tool_shovel.prefab'],
  ['shovel_ny25', 'assets/gfx/craft_tools/shovel_base/shovel_ny25.prefab'],
  ['tool_scoop', 'assets/gfx/craft_tools/scoop/tool_scoop.prefab'],
]);

function initializePresenceTools(bind, klass, assembly, unity, visual) {
  const ns = 'RF4.Client.FishingScene';
  const fisherClass = klass(assembly, ns, 'Fisher');
  const toolClass = klass(assembly, ns, 'HandTool');
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const classOf = bind('object_get_class', 'pointer', ['pointer']);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const unbox = bind('object_unbox', 'pointer', ['pointer']);
  const heldInfo = findMethod(fisherClass, Memory.allocUtf8String('enbliimmaod'), 0);
  const equippedInfo = findMethod(toolClass, Memory.allocUtf8String('hkpcgmchofj'), 0);
  const guidInfo = findMethod(toolClass, Memory.allocUtf8String('pchlpdepaai'), 0);
  const itemInfo = findField(toolClass, Memory.allocUtf8String('<nfjcgaalamm>k__BackingField'));
  if (heldInfo.isNull() || heldInfo.readPointer().isNull() || equippedInfo.isNull() ||
      equippedInfo.readPointer().isNull() || guidInfo.isNull() || itemInfo.isNull()) {
    throw Error('原版手持工具接口不可用');
  }
  // Use Fisher's active-hand selector so a previously equipped tool cannot
  // leak into the snapshot after the player switches back to a fishing set.
  const heldTool = new NativeFunction(heldInfo.readPointer(), 'pointer', ['pointer', 'pointer']);
  const equipped = new NativeFunction(equippedInfo.readPointer(), 'bool', ['pointer', 'pointer']);
  const itemOffset = fieldOffset(itemInfo).toNumber();
  const isChildOf = visual.engine('Transform::IsChildOf', 'bool', ['pointer', 'pointer']);
  const position = Memory.alloc(12), rotation = Memory.alloc(16);
  const exception = Memory.alloc(8);
  let hands, source;

  function clearSource() {
    hands = source = null;
  }

  function instanceGUID(component) {
    exception.writePointer(ptr(0));
    const value = invoke(guidInfo, component, ptr(0), exception);
    if (value.isNull() || !exception.readPointer().isNull()) return null;
    const data = unbox(value);
    if (data.isNull()) return null;
    const bytes = new Uint8Array(data.readByteArray(16));
    return bytes.some(byte => byte !== 0) ? Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('') : null;
  }

  function sample(fisher) {
    const component = heldTool(fisher, heldInfo);
    if (component.isNull() || !classOf(component).equals(toolClass) || !unity.alive(component) ||
        !equipped(component, equippedInfo)) {
      source = null;
      return;
    }
    const object = unity.gameObject(component);
    if (object.isNull() || !visual.active(object)) {
      source = null;
      return;
    }
    const item = component.add(itemOffset).readPointer();
    if (item.isNull()) {
      source = null;
      return;
    }
    if (!source?.component.equals(component) || !source.item.equals(item)) {
      const model = visual.nameOf(object).replace(/(?:\s*\(Clone\))+$/i, '').toLowerCase();
      if (!presenceToolAssets.has(model)) return;
      const guid = instanceGUID(component);
      if (!guid) return;
      source = { component, item, model, guid };
    }
    if (!hands?.fisher.equals(fisher) || !unity.alive(hands.right)) {
      hands = { fisher, right: visual.handOf(fisher, false), left: visual.handOf(fisher, true) };
    }
    const transform = unity.transform(component);
    if (transform.isNull()) return;
    const left = !hands.left.isNull() && unity.alive(hands.left);
    const right = !hands.right.isNull() && unity.alive(hands.right);
    const leftBound = left && isChildOf(transform, hands.left);
    const rightBound = right && isChildOf(transform, hands.right);
    const rightPose = right && !leftBound && visual.poseInHand(transform, hands.right);
    const leftPose = left && !rightBound && visual.poseInHand(transform, hands.left);
    const useLeft = leftPose && (!rightPose || Math.hypot(...leftPose.position) < Math.hypot(...rightPose.position));
    const pose = useLeft ? leftPose : rightPose;
    if (pose) return { model: source.model, guid: source.guid, hand: useLeft ? 'left' : 'right', ...pose };
  }

  function dispose(actor) {
    if (!actor.tool) return;
    visual.dispose(actor.tool);
    actor.tool = null;
  }

  function apply(actor, sample, now) {
    const asset = sample && presenceToolAssets.get(sample.model);
    if (!asset || (sample.hand !== 'right' && sample.hand !== 'left')) {
      dispose(actor);
      return;
    }
    if (actor.tool && (actor.tool.model !== sample.model || actor.tool.hand !== sample.hand ||
        !unity.alive(actor.tool.holder))) dispose(actor);
    if (!actor.tool) {
      const prefab = visual.prefab({ bundle: 'props', asset }, now);
      if (!prefab) return;
      const hand = visual.handOf(actor.object, sample.hand === 'left');
      if (hand.isNull()) return;
      const display = visual.cloneDisplay(prefab, hand, 'Remote hand tool', undefined, now);
      if (!display) return;
      actor.tool = { ...display, model: sample.model, hand: sample.hand };
    }
    sample.position.forEach((v, i) => position.add(i * 4).writeFloat(v));
    sample.rotation.forEach((v, i) => rotation.add(i * 4).writeFloat(v));
    visual.setLocalPose(actor.tool.transform, position, rotation);
    visual.activate(actor.tool);
  }

  return { sample, clearSource, apply, dispose };
}
