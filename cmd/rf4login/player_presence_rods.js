/* global Memory, ptr, presenceRodAssets */

const presenceRodInHand = 1;
const presenceRodLeftHand = 1 << 7;

let presenceRodPrefabs;
function presenceRodEntries() {
  if (!presenceRodPrefabs) {
    presenceRodPrefabs = new Map();
    for (const [bundle, paths] of Object.entries(presenceRodAssets)) {
      for (const path of paths) presenceRodPrefabs.set(path.split('/').pop(), { bundle, asset: 'assets/gfx/rods/' + path + '.prefab' });
    }
  }
  return presenceRodPrefabs;
}

function initializePresenceRods(klass, assembly, core, unity, visual) {
  const { engine, typeOf, arrayObjects, nameOf, findAll, active, components, goTransform,
    handOf, poseInHand, setLocalPose } = visual;
  const skinnedRendererType = typeOf(klass(core, 'UnityEngine', 'SkinnedMeshRenderer'));
  const transformType = typeOf(klass(core, 'UnityEngine', 'Transform'));
  const rodAssetType = typeOf(klass(assembly, 'RF4.Client.Assets', 'RodAsset'));

  const entries = presenceRodEntries();

  const isChildOf = engine('Transform::IsChildOf', 'bool', ['pointer', 'pointer']);
  const meshBones = engine('SkinnedMeshRenderer::get_bones', 'pointer', ['pointer']);
  const getLocalRotation = engine('Transform::get_localRotation_Injected', 'void', ['pointer', 'pointer']);
  const setLocalRotation = engine('Transform::set_localRotation_Injected', 'void', ['pointer', 'pointer']);
  const position = Memory.alloc(12), rotation = Memory.alloc(16);
  let nextSearch = 0, heldSource, handSource;

  function readVector(buffer, length) {
    return Array.from({ length }, (_, i) => buffer.add(4 * i).readFloat());
  }

  function clearSource() {
    if (heldSource) unity.release(heldSource.handle);
    heldSource = null;
  }

  function findHeld(model, hand, owner) {
    let closest = 1.5, result, ambiguous = false;
    const ownerTransform = unity.transform(owner);
    for (const candidate of arrayObjects(findAll(rodAssetType), 8192)) {
      const object = unity.gameObject(candidate);
      if (object.isNull() || !active(object) || nameOf(object).replace(/\(Clone\)$/i, '').toLowerCase() !== model) continue;
      const transform = goTransform(object);
      const pose = poseInHand(transform, hand);
      if (!pose) continue;
      const parented = isChildOf(transform, ownerTransform);
      const match = { object, transform, pose, parented };
      if (parented) return match;
      const distance = Math.hypot(...pose.position);
      if (distance < closest) {
        ambiguous = !!result && closest - distance < 0.1;
        result = match;
        closest = distance;
      } else if (distance - closest < 0.1) {
        ambiguous = true;
      }
    }
    return ambiguous ? null : result;
  }

  function skeletonOf(object) {
    let chain = [];
    const renderers = components(object, skinnedRendererType, 0, 1, 1, 0, ptr(0));
    for (const mesh of arrayObjects(renderers, 128)) {
      const byIndex = new Map();
      for (const bone of arrayObjects(meshBones(mesh), 256)) {
        const name = nameOf(bone).toLowerCase();
        const joint = /(?:^|_)joint_(\d+)(?:_|$)/.exec(name);
        if (joint) byIndex.set(Number(joint[1]), { bone, name });
      }
      if (byIndex.size > chain.length && byIndex.size <= 48) {
        chain = [...byIndex.entries()].sort((a, b) => a[0] - b[0]).map(entry => entry[1]);
      }
    }
    if (chain.length < 4) return null;
    let hash = 2166136261;
    for (const ch of chain.map(entry => entry.name).join('/')) hash = Math.imul(hash ^ ch.charCodeAt(0), 16777619);
    return { id: (hash >>> 0) || 1, bones: chain.map(entry => entry.bone) };
  }

  function tipOf(object, skeleton) {
    // The terminal ring can be a guide transform outside the skin's bind
    // poses. Prefer the guide in the actual prefab over the last skin bone.
    const transforms = arrayObjects(components(object, transformType, 0, 1, 1, 0, ptr(0)), 512);
    let blank;
    for (const transform of transforms) {
      const name = nameOf(transform).toLowerCase();
      if (/(?:^|_)joint_\d+_ring_end$/.test(name)) return transform;
      if (/(?:^|_)blanc_end$/.test(name)) blank = transform;
    }
    return blank || skeleton?.bones.at(-1);
  }

  function tipPosition(tip) {
    if (!tip || !unity.alive(tip)) return null;
    unity.getPosition(tip, position);
    return readVector(position, 3);
  }

  function boneRotation(bone) {
    getLocalRotation(bone, rotation);
    return readVector(rotation, 4);
  }

  function sampleBend(source, now) {
    const skeleton = source.skeleton;
    if (!skeleton) return {};
    if (!source.bendAt || now - source.bendAt >= 125) {
      source.bendAt = now;
      source.bend = skeleton.bones.map(bone => boneRotation(bone).map(q => {
        const value = Math.round(Math.max(-1, Math.min(1, q)) * 32767);
        return (value & 0xffff).toString(16).padStart(4, '0');
      }).join('')).join('');
    }
    return { skeleton: skeleton.id, bend: source.bend };
  }

  function applyBend(rod, sample) {
    if (!rod.skeleton) return;
    const { id, bones } = rod.skeleton;
    const bend = sample.skeleton === id && sample.bend?.length === bones.length * 16 ? sample.bend : '';
    if ((rod.lastBend || '') === bend) return;
    bones.forEach((bone, i) => {
      let values = rod.rest[i];
      if (bend) {
        const decoded = Array.from({ length: 4 }, (_, k) => {
          const offset = i * 16 + k * 4;
          const value = parseInt(bend.slice(offset, offset + 4), 16);
          return ((value << 16) >> 16) / 32767;
        });
        const norm = Math.hypot(...decoded);
        if (norm > 0.95 && norm < 1.05) values = decoded.map(q => q / norm);
      }
      values.forEach((q, k) => rotation.add(k * 4).writeFloat(q));
      setLocalRotation(bone, rotation);
    });
    rod.lastBend = bend;
  }

  function display(actor, asset, model, flags, now) {
    const hand = handOf(actor.object, (flags & presenceRodLeftHand) !== 0);
    if (hand.isNull()) return null;
    const object = visual.cloneDisplay(asset, hand, 'Remote rod', undefined, now);
    if (!object) return null;
    try {
      const skeleton = skeletonOf(object.clone);
      return {
        ...object, model, side: flags & presenceRodLeftHand, skeleton, tip: tipOf(object.clone, skeleton),
        rest: skeleton ? skeleton.bones.map(boneRotation) : [],
      };
    } catch (error) {
      visual.dispose(object);
      throw error;
    }
  }

  function dispose(actor) {
    if (!actor.rod) return;
    visual.dispose(actor.rod);
    actor.rod = null;
  }

  return {
    sample(owner, model, animation, now, withBend) {
      const flags = animation?.parameters.flags || 0;
      if (!(flags & presenceRodInHand) || !entries.has(model)) {
        clearSource();
        return;
      }
      const side = flags & presenceRodLeftHand;
      if (!handSource || !handSource.owner.equals(owner) || handSource.side !== side || handSource.hand.isNull()) {
        clearSource();
        handSource = { owner, side, hand: handOf(owner, side !== 0), root: unity.transform(owner) };
        nextSearch = 0;
      }
      if (handSource.hand.isNull()) return;
      if (heldSource) {
        if (heldSource.model === model && unity.alive(heldSource.object) && active(heldSource.object)) {
          const current = heldSource.parented ? isChildOf(heldSource.transform, handSource.root) : now < nextSearch;
          if (current) {
            const pose = poseInHand(heldSource.transform, handSource.hand);
            if (pose) return { model, ...pose, ...(withBend ? sampleBend(heldSource, now) : {}) };
          }
        }
        clearSource();
      }
      if (now < nextSearch) return;
      nextSearch = now + 350;
      const found = findHeld(model, handSource.hand, owner);
      if (found) {
        const skeleton = skeletonOf(found.object);
        heldSource = {
          model, object: found.object, transform: found.transform, parented: found.parented, skeleton, tip: tipOf(found.object, skeleton),
          handle: unity.retain(found.object),
        };
        return { model, ...found.pose, ...(withBend ? sampleBend(heldSource, now) : {}) };
      }
    },

    apply(actor, sample, animation, now) {
      const flags = animation?.parameters.flags || 0;
      if (!sample || !(flags & presenceRodInHand) || !entries.has(sample.model)) {
        dispose(actor);
        return;
      }
      if (actor.rod && (actor.rod.model !== sample.model || actor.rod.side !== (flags & presenceRodLeftHand) || !unity.alive(actor.rod.holder))) dispose(actor);
      if (!actor.rod) {
        const asset = visual.prefab(entries.get(sample.model), now);
        if (!asset) return;
        actor.rod = display(actor, asset, sample.model, flags, now);
        if (!actor.rod) return;
      }
      sample.position.forEach((v, i) => position.add(i * 4).writeFloat(v));
      sample.rotation.forEach((v, i) => rotation.add(i * 4).writeFloat(v));
      setLocalPose(actor.rod.transform, position, rotation);
      applyBend(actor.rod, sample);
      visual.activate(actor.rod);
    },

    tip(actor) {
      return actor.rod?.visible ? tipPosition(actor.rod.tip) : null;
    },
    sourceTip() {
      return tipPosition(heldSource?.tip);
    },
    sourceTransform() {
      return heldSource && unity.alive(heldSource.object) ? heldSource.transform : null;
    },
    clearSource,
    dispose,
  };
}
