/* global Memory, ptr, presenceRodEntries */

function initializePresenceRodSets(bind, scene, alive) {
  const fields = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const classOf = bind('object_get_class', 'pointer', ['pointer']);
  const assignable = bind('class_is_assignable_from', 'bool', ['pointer', 'pointer']);
  const methods = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const unbox = bind('object_unbox', 'pointer', ['pointer']);
  const setClass = scene('FishingSet');
  const restClass = scene('RodRestController');

  function field(type, name, expected) {
    const info = fields(type, Memory.allocUtf8String(name));
    if (info.isNull() || fieldOffset(info).toNumber() !== expected) throw Error('摆放钓竿字段变更: ' + name);
    return expected;
  }

  const setsOffset = field(scene('Fisher'), 'ncjnbngjkmg', 320);
  const heldOffset = field(scene('Fisher'), 'jfmipmgioae', 224);
  const restOffset = field(setClass, 'phjkbmcbmim', 48);
  const mountedOffset = field(restClass, 'manndckkhde', 32);
  const guidMethod = methods(setClass, Memory.allocUtf8String('pchlpdepaai'), 0);
  if (guidMethod.isNull()) throw Error('摆放钓竿物品编号接口变更');
  const exception = Memory.alloc(8);
  let listClass;

  function guidOf(set) {
    exception.writePointer(ptr(0));
    const value = invoke(guidMethod, set, ptr(0), exception);
    if (value.isNull() || !exception.readPointer().isNull()) return null;
    const bytes = unbox(value);
    if (bytes.isNull()) return null;
    const guid = Array.from(new Uint8Array(bytes.readByteArray(16)), n => n.toString(16).padStart(2, '0')).join('');
    return /^0{32}$/.test(guid) ? null : guid;
  }

  const isType = (object, type) => !object.isNull() && assignable(type, classOf(object)) && alive(object);

  function* mounted(fisher) {
    const list = fisher.add(setsOffset).readPointer();
    if (list.isNull()) return;
    const type = classOf(list);
    if (!listClass?.equals(type)) {
      field(type, '_items', 16);
      field(type, '_size', 24);
      listClass = type;
    }
    const items = list.add(16).readPointer();
    const size = list.add(24).readS32();
    if (items.isNull() || size <= 0 || size > items.add(24).readU64().toNumber()) return;
    for (let i = 0; i < Math.min(size, 16); i++) {
      const set = items.add(32 + i * Process.pointerSize).readPointer();
      if (!isType(set, setClass)) continue;
      const rest = set.add(restOffset).readPointer();
      if (isType(rest, restClass) && rest.add(mountedOffset).readPointer().equals(set)) yield { set, rest };
    }
  }

  function heldGUID(fisher) {
    const held = fisher.add(heldOffset).readPointer();
    if (held.isNull()) return '';
    return isType(held, setClass) ? guidOf(held) ?? undefined : undefined;
  }

  function deployed(fisher) {
    const rods = new Set();
    const held = fisher.add(heldOffset).readPointer();
    if (isType(held, setClass)) rods.add(guidOf(held));
    for (const { set } of mounted(fisher)) {
      if (!set.equals(held)) rods.add(guidOf(set));
    }
    rods.delete(null);
    return [...rods].sort();
  }

  return { classOf, field, guidOf, heldGUID, isType, mounted, deployed, setClass, restClass };
}

function initializePresencePlacedRods(bind, klass, assembly, unity, visual) {
  const scene = name => klass(assembly, 'RF4.Client.FishingScene', name);
  const { classOf, field, guidOf, heldGUID, isType, mounted, setClass, restClass } = initializePresenceRodSets(bind, scene, unity.alive);
  const objectIDs = new Map();
  const rodClass = scene('Rod');
  const rodOffset = field(setClass, 'okncibgkfdd', 56);
  const restTransformOffset = field(restClass, 'cicmhgacljm', 80);
  const deleteOnPickupOffset = field(restClass, 'deleteAfterDisconnect', 96);
  const assetOffset = field(rodClass, 'ojpccnjbebl', 40);

  function groundRestPose(rest) {
    // The stock ground rest is a disposable base controller. Rack slots and
    // boat mounts are separate subclasses and already have their own meshes.
    if (!classOf(rest).equals(restClass) || rest.add(deleteOnPickupOffset).readU8() !== 1) return;
    const object = unity.gameObject(rest);
    if (object.isNull() || !visual.active(object)) return;
    const model = visual.nameOf(object).replace(/^_PREVIEW_/i, '').replace(/(?:\s*\(Clone\))+$/i, '');
    if (model !== 'prefab_rogatulya_01') return;
    const transform = rest.add(restTransformOffset).readPointer();
    if (!transform.isNull() && unity.alive(transform)) return unity.objects.worldPose(transform);
  }

  function sample(fisher, options = {}) {
    const { groundRest: showGroundRest, reel: showReel, terminal: showTerminal, fishing: showFishing,
      bottomLeader, lureBranches, lureBranchSlots } = options;
    const result = [];
    const seen = new Set();
    for (const { set, rest } of mounted(fisher)) {
      const rod = set.add(rodOffset).readPointer();
      if (!isType(rod, rodClass)) continue;
      const asset = rod.add(assetOffset).readPointer();
      if (asset.isNull() || !unity.alive(asset)) continue;
      const object = unity.gameObject(asset);
      if (object.isNull() || !visual.active(object)) continue;
      const model = [object, unity.gameObject(rod)].filter(candidate => !candidate.isNull())
        .map(candidate => visual.nameOf(candidate).replace(/(?:\s*\(Clone\))+$/i, '').toLowerCase())
        .find(candidate => presenceRodEntries().has(candidate));
      if (!model) continue;
      const transform = visual.goTransform(object);
      const pose = unity.objects.worldPose(transform);
      if (!pose) continue;
      const key = set.toString();
      let source = objectIDs.get(key);
      if (!source || source.published.model !== model || !source.object.equals(object)) {
        const guid = guidOf(set);
        if (!guid) continue;
        source = { object, published: { id: unity.objects.nextObjectID(), kind: 'setRod', model, guid } };
        objectIDs.set(key, source);
      }
      seen.add(key);
      const groundRest = showGroundRest ? groundRestPose(rest) : undefined;
      const reel = showReel ? unity.reels?.sampleMounted(set, transform) : undefined;
      const terminal = showTerminal ? unity.terminal?.sampleSet(set, lureBranches, lureBranchSlots) : undefined;
      let fishing;
      if (showFishing && unity.fishing && !source.fishingFailed) {
        try {
          if (unity.rods && source.tip === undefined) source.tip = unity.rods.tipTransform(object) ?? null;
          fishing = unity.fishing.samplePlaced(set, pose.position, unity.rods?.tipPosition(source.tip), terminal, bottomLeader);
        } catch (error) {
          source.fishingFailed = true;
          console.error('同图摆放竿鱼线采集失败: ' + error.message);
        }
      }
      result.push({ ...source.published, ...pose, groundRest: groundRest || undefined, reel, fishing,
        terminal: terminal?.length ? terminal.slice(0, 4) : undefined });
      if (result.length === 3) break;
    }
    for (const key of objectIDs.keys()) {
      if (!seen.has(key)) objectIDs.delete(key);
    }
    return result;
  }

  return { sample, heldGUID, clear: () => objectIDs.clear() };
}
