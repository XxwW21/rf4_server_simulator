/* global Memory, presenceReelAssets */

function initializePresenceReels(bind, klass, assembly, core, unity, visual) {
  const { nameOf, active, goTransform, poseInHand, setLocalPose } = visual;
  const sceneNS = 'RF4.Client.FishingScene';
  const setClass = klass(assembly, sceneNS, 'RodReelRigFishingSet');
  const reelClass = klass(assembly, sceneNS, 'Reel');
  const objectClass = bind('object_get_class', 'pointer', ['pointer']);
  const isAssignable = bind('class_is_assignable_from', 'bool', ['pointer', 'pointer']);
  const classField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);

  function readField(type, name, offset) {
    const field = classField(type, Memory.allocUtf8String(name));
    if (field.isNull() || fieldOffset(field).toNumber() !== offset) {
      throw Error('当前钓组字段变更，无法同步渔轮');
    }
    return object => object.add(offset).readPointer();
  }

  // Stock 4.0.25034: the held set keeps its running Reel, which retains the
  // ReelAsset on the instantiated model. The inventory preview is separate.
  const heldSet = readField(klass(assembly, sceneNS, 'Fisher'), 'jfmipmgioae', 224);
  const mountedReel = readField(setClass, 'mdokjmcfnch', 728);
  const reelAsset = readField(reelClass, 'dmogepcjeph', 64);

  const entries = new Map();
  for (const [bundle, paths] of Object.entries(presenceReelAssets)) {
    for (const asset of paths) entries.set(asset.split('/').pop().slice(0, -7), { bundle, asset });
  }
  const position = Memory.alloc(12), rotation = Memory.alloc(16);

  function dispose(actor) {
    if (!actor.reel) return;
    visual.dispose(actor.reel);
    actor.reel = null;
  }

  function sample(fisher, rodSample, heldRod) {
    if (!rodSample || rodSample.model !== heldRod) return;
    const set = heldSet(fisher);
    if (set.isNull() || !isAssignable(setClass, objectClass(set))) return;
    const reel = mountedReel(set);
    if (reel.isNull() || !isAssignable(reelClass, objectClass(reel)) || !unity.alive(reel)) return;
    const asset = reelAsset(reel);
    if (asset.isNull() || !unity.alive(asset)) return;
    const rod = unity.rods?.sourceTransform();
    if (!rod || !unity.alive(rod)) return;
    const object = unity.gameObject(asset);
    if (object.isNull() || !active(object)) return;
    const model = nameOf(object).replace(/\s*\(Clone\)$/i, '').toLowerCase();
    if (!entries.has(model)) return;
    const transform = goTransform(object);
    if (transform.isNull()) return;
    const pose = poseInHand(transform, rod);
    if (pose) return { model, ...pose };
  }

  function apply(actor, sample, now) {
    const rod = actor.rod;
    const entry = sample && entries.get(sample.model);
    if (!rod?.visible || !unity.alive(rod.transform) || !entry ||
        !Array.isArray(sample.position) || sample.position.length !== 3 || !sample.position.every(Number.isFinite) ||
        !Array.isArray(sample.rotation) || sample.rotation.length !== 4 || !sample.rotation.every(Number.isFinite)) {
      dispose(actor);
      return;
    }
    if (actor.reel && (!actor.reel.parent.equals(rod.transform) || actor.reel.model !== sample.model ||
        !unity.alive(actor.reel.holder))) dispose(actor);
    if (!actor.reel) {
      const prefab = visual.prefab(entry, now);
      if (!prefab) return;
      const display = visual.cloneDisplay(prefab, rod.transform, 'Remote reel', undefined, now);
      if (!display) return;
      actor.reel = { ...display, parent: rod.transform, model: sample.model };
    }
    sample.position.forEach((value, i) => position.add(i * 4).writeFloat(value));
    sample.rotation.forEach((value, i) => rotation.add(i * 4).writeFloat(value));
    setLocalPose(actor.reel.transform, position, rotation);
    visual.activate(actor.reel);
  }

  return { sample, apply, dispose };
}
