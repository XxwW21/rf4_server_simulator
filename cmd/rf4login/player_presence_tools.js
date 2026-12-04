/* global Memory, NativeFunction, ptr */

const presenceToolAssets = new Map([
  ['tool_shovel', 'assets/gfx/craft_tools/shovel_base/tool_shovel.prefab'],
  ['shovel_ny25', 'assets/gfx/craft_tools/shovel_base/shovel_ny25.prefab'],
  ['tool_scoop', 'assets/gfx/craft_tools/scoop/tool_scoop.prefab'],
]);
const presenceGroundbaitBall = 'groundbait_ball';
const presenceGroundbaitBallAsset = {
  bundle: 'props', asset: 'assets/gfx/feed/groundbait_ball_01/groundbait_ball_01.prefab',
};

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
  let hands, source, groundbaitSource, groundbaitUnavailable;
  const handGear = [
    { initialize: initializePresenceHeldRack, label: '手持竿架' },
    { initialize: initializePresenceLandingTools, label: '起鱼工具' },
  ];

  function clearSource() {
    hands = source = null;
    for (const gear of handGear) gear.source?.clearSource?.();
  }

  function instanceGUID(component, getter) {
    exception.writePointer(ptr(0));
    const value = invoke(getter, component, ptr(0), exception);
    if (value.isNull() || !exception.readPointer().isNull()) return null;
    const data = unbox(value);
    if (data.isNull()) return null;
    const bytes = new Uint8Array(data.readByteArray(16));
    return bytes.some(byte => byte !== 0) ? Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('') : null;
  }

  function groundbaitBindings() {
    if (groundbaitSource || groundbaitUnavailable) return groundbaitSource;
    try {
      const type = klass(assembly, ns, 'FeedBall');
      const equippedInfo = findMethod(type, Memory.allocUtf8String('hkpcgmchofj'), 0);
      const guid = findMethod(type, Memory.allocUtf8String('pchlpdepaai'), 0);
      const item = findField(type, Memory.allocUtf8String('<nfjcgaalamm>k__BackingField'));
      if (equippedInfo.isNull() || equippedInfo.readPointer().isNull() || guid.isNull() || item.isNull()) {
        throw Error('原版诱饵球接口不可用');
      }
      groundbaitSource = { type, guid, item: fieldOffset(item).toNumber(), equippedInfo,
        equipped: new NativeFunction(equippedInfo.readPointer(), 'bool', ['pointer', 'pointer']) };
      return groundbaitSource;
    } catch (error) {
      groundbaitUnavailable = true;
      console.error('同图手持诱饵球采集失败: ' + error.message);
    }
  }

  function sampleSelected(fisher, groundbaitBall) {
    const component = heldTool(fisher, heldInfo);
    if (component.isNull() || !unity.alive(component)) {
      source = null;
      return;
    }
    const type = classOf(component);
    const shovelOrScoop = type.equals(toolClass);
    const ball = !shovelOrScoop && groundbaitBall ? groundbaitBindings() : undefined;
    const isBall = ball && type.equals(ball.type);
    if (!(shovelOrScoop && equipped(component, equippedInfo) || isBall && ball.equipped(component, ball.equippedInfo))) {
      source = null;
      return;
    }
    const object = unity.gameObject(component);
    if (object.isNull() || !visual.active(object)) {
      source = null;
      return;
    }
    const item = component.add(isBall ? ball.item : itemOffset).readPointer();
    const transform = unity.transform(component);
    const owner = isBall ? unity.transform(fisher) : null;
    // A released FeedBall remains in the scene while the throwing animation finishes.
    if (item.isNull() || transform.isNull() || (owner && (owner.isNull() || !isChildOf(transform, owner)))) {
      source = null;
      return;
    }
    if (!source?.component.equals(component) || !source.item.equals(item)) {
      const model = isBall ? presenceGroundbaitBall : visual.nameOf(object).replace(/(?:\s*\(Clone\))+$/i, '').toLowerCase();
      if (!isBall && !presenceToolAssets.has(model)) return;
      const guid = instanceGUID(component, isBall ? ball.guid : guidInfo);
      if (!guid) return;
      source = { component, item, model, guid };
    }
    return { model: source.model, guid: source.guid, transform };
  }

  function sample(fisher, extended, slidingGrip, rentalGaff, groundbaitBall) {
    let item;
    if (extended) {
      for (const gear of handGear) {
        if (gear.failed) continue;
        try {
          gear.source ??= gear.initialize(bind, klass, assembly, unity, visual);
          item = gear.source.sample(fisher, rentalGaff);
          if (item) break;
        } catch (error) {
          gear.failed = true;
          gear.source?.clearSource?.();
          console.error('同图' + gear.label + '采集失败: ' + error.message);
        }
      }
    }
    item ??= sampleSelected(fisher, groundbaitBall);
    if (!item) return;
    const { model, guid, transform, hand } = item;
    if (transform.isNull()) return;
    if (!hands?.fisher.equals(fisher) || !unity.alive(hands.right) || !unity.alive(hands.left)) {
      hands = { fisher, right: visual.handOf(fisher, false), left: visual.handOf(fisher, true) };
    }
    const left = !hands.left.isNull() && unity.alive(hands.left);
    const right = !hands.right.isNull() && unity.alive(hands.right);
    if (hand === 'left' || hand === 'right') {
      if (hand === 'left' ? !left : !right) return;
      const reach = slidingGrip ? presenceLandingToolAssets.get(model)?.gripReach : undefined;
      const pose = visual.poseInHand(transform, hands[hand], reach);
      if (pose) return { model, guid, hand, ...pose };
      return;
    }
    const leftBound = left && isChildOf(transform, hands.left);
    const rightBound = right && isChildOf(transform, hands.right);
    const rightPose = right && !leftBound && visual.poseInHand(transform, hands.right);
    const leftPose = left && !rightBound && visual.poseInHand(transform, hands.left);
    const useLeft = leftPose && (!rightPose || Math.hypot(...leftPose.position) < Math.hypot(...rightPose.position));
    const pose = useLeft ? leftPose : rightPose;
    if (pose) return { model, guid, hand: useLeft ? 'left' : 'right', ...pose };
  }

  function assetOf(model) {
    if (model === presenceGroundbaitBall) return presenceGroundbaitBallAsset;
    const asset = presenceToolAssets.get(model);
    if (asset) return { bundle: 'props', asset };
    const rack = presenceRackAssets.get(model);
    if (rack) return { bundle: 'props', asset: 'assets/gfx/rod_pods/' + rack, hidden: presenceRackHidden };
    return presenceLandingToolAssets.get(model);
  }

  function accepts(sample, extended, slidingGrip, rentalGaff, groundbaitBall) {
    if (sample?.model === presenceGroundbaitBall) return groundbaitBall && !!sample.guid;
    if (!sample || (!extended && !presenceToolAssets.has(sample.model)) ||
        (!sample.guid && !(rentalGaff && sample.model === 'sf_gaff'))) return false;
    return slidingGrip || !presenceLandingToolAssets.get(sample.model)?.gripReach || Math.hypot(...sample.position) <= 1.5;
  }

  function disposeDisplay(actor) {
    if (!actor.tool) return;
    visual.dispose(actor.tool);
    actor.tool = null;
  }

  function dispose(actor) {
    actor.toolSample = null;
    disposeDisplay(actor);
  }

  function apply(actor, sample) {
    if (!sample || !assetOf(sample.model) || (sample.hand !== 'right' && sample.hand !== 'left')) {
      dispose(actor);
      return;
    }
    actor.toolSample = sample;
  }

  function frame(actor, now) {
    const sample = actor.toolSample;
    if (!sample || (actor.tool?.sample === sample && actor.tool.visible)) return;
    if (actor.tool && (actor.tool.model !== sample.model || actor.tool.hand !== sample.hand ||
        !unity.alive(actor.tool.holder))) disposeDisplay(actor);
    if (!actor.tool) {
      const asset = assetOf(sample.model);
      const prefab = visual.prefab(asset, now);
      if (!prefab) return;
      const hand = visual.handOf(actor.object, sample.hand === 'left');
      if (hand.isNull()) return;
      const display = visual.cloneDisplay(prefab, hand, 'Remote hand tool', asset.hidden, now);
      if (!display) return;
      actor.tool = { ...display, model: sample.model, hand: sample.hand };
    }
    const display = actor.tool;
    if (display.sample !== sample) {
      sample.position.forEach((v, i) => position.add(i * 4).writeFloat(v));
      sample.rotation.forEach((v, i) => rotation.add(i * 4).writeFloat(v));
      visual.setLocalPose(display.transform, position, rotation);
      display.sample = sample;
    }
    // Loading the asset and removing stock Unity components can span render frames.
    if (!display.visible) visual.activate(display);
  }

  return { sample, clearSource, apply, frame, dispose, accepts };
}
