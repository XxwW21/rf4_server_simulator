/* global Memory, ptr, presenceRodAssets, presenceRodGuideAssets */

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

function initializePresenceRods(bind, klass, assembly, core, unity, visual) {
  const { engine, typeOf, arrayObjects, nameOf, findAll, active, components, goTransform,
    handOf, poseInHand, setLocalPose } = visual;
  const skinnedRendererType = typeOf(klass(core, 'UnityEngine', 'SkinnedMeshRenderer'));
  const transformType = typeOf(klass(core, 'UnityEngine', 'Transform'));
  const rodClass = klass(assembly, 'RF4.Client.Assets', 'RodAsset');
  const rodAssetType = typeOf(rodClass);
  const guideAssetType = typeOf(klass(assembly, 'RF4.Client.Assets', 'RodRingSetAsset'));

  const entries = presenceRodEntries();

  const isChildOf = engine('Transform::IsChildOf', 'bool', ['pointer', 'pointer']);
  const getComponent = engine('GameObject::GetComponent', 'pointer', ['pointer', 'pointer']);
  const meshBones = engine('SkinnedMeshRenderer::get_bones', 'pointer', ['pointer']);
  const inversePoint = engine('Transform::InverseTransformPoint_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const transformPoint = engine('Transform::TransformPoint_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const getLocalRotation = engine('Transform::get_localRotation_Injected', 'void', ['pointer', 'pointer']);
  const setLocalRotation = engine('Transform::set_localRotation_Injected', 'void', ['pointer', 'pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const kitSetter = findMethod(rodClass, Memory.allocUtf8String('anbipnklmja'), 1);
  const buildGuides = findMethod(rodClass, Memory.allocUtf8String('gfinmhlbdka'), 0);
  const guideTransforms = findMethod(rodClass, Memory.allocUtf8String('ppohfebiagk'), 1);
  const guideRadii = findMethod(rodClass, Memory.allocUtf8String('khejffkmhba'), 0);
  const reelMount = findMethod(rodClass, Memory.allocUtf8String('chdjhnepeci'), 1);
  const stockGuideFactory = !kitSetter.isNull() && !kitSetter.readPointer().isNull() &&
    !buildGuides.isNull() && !buildGuides.readPointer().isNull();
  const kits = new Map(Object.entries(presenceRodGuideAssets.kits));
  const defaults = new Map(Object.entries(presenceRodGuideAssets.defaults));
  const failedGuides = new Set();
  const failedGuideLines = new Set();
  const position = Memory.alloc(12), rotation = Memory.alloc(16);
  const pointBuffer = Memory.alloc(12);
  const exception = Memory.alloc(8), params = Memory.alloc(8), nil = ptr(0);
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

  function guideOf(model, guide) {
    return kits.has(guide) ? guide : defaults.get(model);
  }

  function invokeGuide(method, rod, args) {
    exception.writePointer(nil);
    const result = invoke(method, rod, args, exception);
    if (!exception.readPointer().isNull()) throw Error('原版导环装配异常');
    return result;
  }

  function guideLineLayout(clone, rod) {
    if ([guideTransforms, guideRadii, reelMount].some(method => method.isNull() || method.readPointer().isNull())) return;
    params.writePointer(goTransform(clone));
    // The stock Rod uses this ordered transform lookup. Its indices match
    // the aperture radii RodAsset saved while fitting the guides.
    const list = invokeGuide(guideTransforms, nil, params);
    const radii = invokeGuide(guideRadii, rod, nil);
    const count = list.isNull() ? 0 : list.add(24).readU32();
    if (count < 1 || count > 48 || radii.isNull() || radii.add(24).readU32() !== count) return;
    const guides = Array.from({ length: count }, (_, index) => ({
      anchor: list.add(32 + index * 8).readPointer(),
      radius: radii.add(32 + index * 4).readFloat(),
    }));
    if (guides.some(({ anchor, radius }) => anchor.isNull() || !Number.isFinite(radius) || radius < 0)) return;
    return { guides, mount: invokeGuide(reelMount, nil, params) };
  }

  const validPoint = point => Array.isArray(point) && point.length === 3 && point.every(Number.isFinite);

  function projectGuide(anchor, radius, previous, next) {
    if (radius === 0) return tipPosition(anchor);
    previous.forEach((value, index) => position.add(index * 4).writeFloat(value));
    inversePoint(anchor, position, pointBuffer);
    const start = readVector(pointBuffer, 3);
    next.forEach((value, index) => position.add(index * 4).writeFloat(value));
    inversePoint(anchor, position, pointBuffer);
    const end = readVector(pointBuffer, 3);
    const depth = end[2] - start[2];
    if (!validPoint(start) || !validPoint(end) || Math.abs(depth) < .000001) return tipPosition(anchor);
    const t = -start[2] / depth;
    const x = start[0] + (end[0] - start[0]) * t;
    const y = start[1] + (end[1] - start[1]) * t;
    const radiusScale = Math.min(1, radius / Math.hypot(x, y));
    position.writeFloat(x * radiusScale);
    position.add(4).writeFloat(y * radiusScale);
    position.add(8).writeFloat(0);
    transformPoint(anchor, position, pointBuffer);
    return readVector(pointBuffer, 3);
  }

  function guideLinePoints(display, start, end) {
    const layout = display?.guideLine;
    if (!display?.visible || !layout) return [];
    const { guides, mount } = layout;
    const first = validPoint(start) ? start : tipPosition(mount);
    const tip = tipPosition(guides.at(-1).anchor);
    if (!validPoint(first) || !validPoint(tip)) return [];
    const points = [first];
    for (const [index, { anchor, radius }] of guides.entries()) {
      if (!unity.alive(anchor)) return [];
      // For an unobstructed rod the stock line aims at the terminal guide
      // from each previous solved point, then follows the outgoing line.
      const target = index === guides.length - 1 && validPoint(end) ? end : tip;
      const point = projectGuide(anchor, radius, points.at(-1), target);
      if (!validPoint(point)) return [];
      points.push(point);
    }
    return points;
  }

  function reelLineStart(reel) {
    if (!reel?.visible || !unity.alive(reel.clone)) return null;
    if (reel.lineConnector === undefined) {
      const transforms = arrayObjects(components(reel.clone, transformType, 0, 1, 1, 0, nil), 512);
      reel.lineConnector = transforms.find(transform => /(?:^|_)line_connector$/i.test(nameOf(transform))) ?? null;
    }
    return tipPosition(reel.lineConnector);
  }

  function cloneRod(model, parent, label, now, guide) {
    const entry = entries.get(model);
    const asset = entry && visual.prefab(entry, now);
    if (!asset) return null;
    const key = model + '/' + guide;
    let prepare;
    let guideLine;
    if (stockGuideFactory && guide && !failedGuides.has(key)) {
      const ringPrefab = { bundle: 'rod_rings', asset: kits.get(guide) };
      const kit = visual.prefab(ringPrefab, now);
      if (kit) {
        prepare = clone => {
          const rod = getComponent(clone, rodAssetType);
          const rings = getComponent(kit, guideAssetType);
          if (rod.isNull() || rings.isNull()) throw Error('原版鱼竿或导环资源组件缺失');
          params.writePointer(rings);
          invokeGuide(kitSetter, rod, params);
          // Assemble the kit before stripping scripts so its meshes follow the rod bones.
          invokeGuide(buildGuides, rod, nil);
          if (!failedGuideLines.has(key)) {
            try {
              guideLine = guideLineLayout(clone, rod);
            } catch (error) {
              failedGuideLines.add(key);
              console.error('同图导环鱼线路径不可用 ' + key + ' ' + error.message);
            }
          }
        };
      } else if (!visual.assetLoadFailed(ringPrefab, now)) {
        return null;
      }
    }
    try {
      const display = visual.cloneDisplay(asset, parent, label, undefined, now, false, prepare);
      return display && { ...display, guide, guideLine };
    } catch (error) {
      if (!prepare) throw error;
      failedGuides.add(key);
      console.error('同图鱼竿导环装配失败 ' + key + ' ' + error.message);
      return null;
    }
  }

  function display(actor, model, flags, now, guide) {
    const hand = handOf(actor.object, (flags & presenceRodLeftHand) !== 0);
    if (hand.isNull()) return null;
    const object = cloneRod(model, hand, 'Remote rod', now, guide);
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
      const guide = guideOf(sample.model, sample.guide);
      if (actor.rod && (actor.rod.model !== sample.model || actor.rod.guide !== guide ||
          actor.rod.side !== (flags & presenceRodLeftHand) || !unity.alive(actor.rod.holder))) dispose(actor);
      if (!actor.rod) {
        actor.rod = display(actor, sample.model, flags, now, guide);
        if (!actor.rod) return;
      }
      sample.position.forEach((v, i) => position.add(i * 4).writeFloat(v));
      sample.rotation.forEach((v, i) => rotation.add(i * 4).writeFloat(v));
      setLocalPose(actor.rod.transform, position, rotation);
      applyBend(actor.rod, sample);
      visual.activate(actor.rod);
    },

    createPlacedDisplay(model, now, guide) {
      return cloneRod(model, null, 'Remote rested rod', now, guideOf(model, guide));
    },

    tip(actor) {
      return actor.rod?.visible ? tipPosition(actor.rod.tip) : null;
    },
    tipTransform(object) {
      if (!object || !unity.alive(object)) return null;
      return tipOf(object) ?? skeletonOf(object)?.bones.at(-1) ?? null;
    },
    tipPosition,
    guideLinePoints,
    reelLineStart,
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
