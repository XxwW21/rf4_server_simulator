/* global Memory, ptr, initializePresenceFishingSource, presenceFishAssets */

const presenceLegacyLineLimit = 8;
const presenceLineLimit = 16;
const presenceLineErrorSquared = .015 ** 2;
const presenceFishingBlendMs = 125;
const presenceGiftBagKey = /^gift_bag_(?:(?:ny22_|ny23_)(?:[1-9]|10)|(?:[1-9]|1[0-5]))$/;
const presenceLineSections = [
  { sample: 'line', state: 'remoteLine', display: 'fishingLine' },
  { sample: 'belowFloat', state: 'remoteBelowFloat', display: 'belowFloatLine', submerged: true },
  { sample: 'bottomLeader', state: 'remoteBottomLeader', display: 'bottomLeaderLine', submerged: true },
];

const presenceVector = (value, size) => Array.isArray(value) && value.length === size && value.every(Number.isFinite);

function presenceLineDistance(a, b) {
  return Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);
}

// Give each additional vertex to the interval with the largest visible deflection.
function simplifyPresenceLine(points, limit) {
  const selected = [0, points.length - 1];
  while (selected.length < limit) {
    let knot, insertAt, maxError = presenceLineErrorSquared;
    for (let slot = 1; slot < selected.length; ++slot) {
      const lo = selected[slot - 1], hi = selected[slot];
      const [ax, ay, az] = points[lo], [bx, by, bz] = points[hi];
      const dx = bx - ax, dy = by - ay, dz = bz - az;
      const length = dx * dx + dy * dy + dz * dz;
      for (let i = lo + 1; i < hi; ++i) {
        const [px, py, pz] = points[i];
        const x = px - ax, y = py - ay, z = pz - az;
        const t = length > 0 ? Math.min(1, Math.max(0, (x * dx + y * dy + z * dz) / length)) : 0;
        const error = (x - t * dx) ** 2 + (y - t * dy) ** 2 + (z - t * dz) ** 2;
        if (error > maxError) {
          maxError = error;
          knot = i;
          insertAt = slot;
        }
      }
    }
    if (insertAt === undefined) break;
    selected.splice(insertAt, 0, knot);
  }
  return selected.map(i => points[i]);
}

function presenceLineArc(points) {
  const lengths = [0];
  for (let i = 1; i < points.length; ++i) {
    lengths.push(lengths.at(-1) + presenceLineDistance(points[i - 1], points[i]));
  }
  const total = lengths.at(-1);
  return { total, knots: lengths.map((v, i) => total > 0 ? v / total : i / (lengths.length - 1)) };
}

function samplePresenceLineAt(points, fractions, knots = presenceLineArc(points).knots) {
  let index = 1;
  return fractions.map(fraction => {
    if (fraction === 0) return points[0];
    if (fraction === 1) return points.at(-1);
    while (index < knots.length - 1 && knots[index] < fraction) ++index;
    const span = knots[index] - knots[index - 1];
    const t = span > 0 ? (fraction - knots[index - 1]) / span : 0;
    return points[index - 1].map((v, axis) => v + (points[index][axis] - v) * t);
  });
}

function receivePresenceLine(last, points, now) {
  if (!Array.isArray(points) || points.length < 2 || points.length > presenceLineLimit ||
      !points.every(point => presenceVector(point, 3))) return null;
  if (last?.source.length === points.length &&
      points.every((point, i) => point.every((v, j) => v === last.source[i][j]))) return last;
  const state = { source: points, at: now };
  if (!last?.shown || last.guideOnly) return state;
  // Use only the current and previous network vertices to cap work after rapid updates.
  const knots = [...new Set(presenceLineArc(last.source).knots.concat(presenceLineArc(points).knots))].sort((a, b) => a - b);
  state.from = samplePresenceLineAt(last.shown, knots);
  state.to = samplePresenceLineAt(points, knots);
  state.duration = Math.min(200, Math.max(100, now - last.at));
  return state;
}

function presenceLinePose(state, now) {
  if (!state.from || now >= state.at + state.duration) return state.source;
  const t = Math.max(0, (now - state.at) / state.duration);
  return state.to.map((point, i) => point.map((v, j) => state.from[i][j] + (v - state.from[i][j]) * t));
}

function attachPresenceLine(points, tip) {
  const offset = tip.map((v, i) => v - points[0][i]);
  const displacement = Math.hypot(...offset);
  if (displacement < .0001) return points;
  const { total, knots } = presenceLineArc(points);
  const reach = Math.max(.001, Math.min(total, 3, Math.max(1.2, 2 * displacement)));
  // Keep a local transition near the tip even when a straight line supplied only two vertices.
  const correction = reach / total;
  const fractions = knots.slice();
  if (correction > 0 && correction <= 1) {
    for (const fraction of [correction / 2, correction]) {
      if (!knots.some(knot => Math.abs(knot - fraction) * total < .005)) fractions.push(fraction);
    }
    fractions.sort((a, b) => a - b);
  }
  return samplePresenceLineAt(points, fractions, knots).map((point, i) => {
    if (i === 0) return tip;
    if (i === fractions.length - 1) return point;
    const t = Math.min(1, fractions[i] * total / reach);
    const weight = 1 - t * t * (3 - 2 * t);
    return point.map((v, c) => v + weight * offset[c]);
  });
}

function presenceGuideLineOnly(points, guides) {
  const tolerance = .45;
  if (presenceLineDistance(points[0], guides.at(-1)) > tolerance ||
      presenceLineDistance(points.at(-1), guides[0]) > tolerance) return false;
  // The native ready-to-cast renderer can send the guide path from tip to reel.
  // Recognize that shape so the remote line does not turn back through the rod.
  return points.every(point => guides.some((start, i) => {
    if (i === 0) return false;
    const end = guides[i - 1];
    const delta = end.map((v, axis) => v - start[axis]);
    const lengthSquared = delta.reduce((sum, value) => sum + value * value, 0);
    if (lengthSquared < 1e-8) return presenceLineDistance(point, start) <= tolerance;
    const projection = delta.reduce((sum, v, axis) => sum + v * (point[axis] - start[axis]), 0) / lengthSquared;
    const t = Math.max(0, Math.min(1, projection));
    return presenceLineDistance(point, start.map((v, axis) => v + delta[axis] * t)) <= tolerance;
  }));
}

function presenceLineWidth(camera, endpoint) {
  // Stock LineWidthPerspectiveFix scales the nominal 2 mm line from 3 m.
  return camera ? Math.max(.0005, Math.min(.007, presenceLineDistance(camera, endpoint) * .002 / 3)) : .002;
}

function blendPresenceQuaternion(from, to, t) {
  const sign = from.reduce((dot, q, i) => dot + q * to[i], 0) < 0 ? -1 : 1;
  const result = from.map((q, i) => q + (sign * to[i] - q) * t);
  const norm = Math.hypot(...result);
  return result.map(q => q / norm);
}

function initializePresenceLineDisplay(bind, klass, assembly, core, unity, visual) {
  const { engine, typeOf, localString } = visual;
  const newObject = bind('object_new', 'pointer', ['pointer']);
  const newArray = bind('array_new', 'pointer', ['pointer', 'uint64']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const rope = klass(assembly, 'RF4.Client.FishingScene', 'RopeRenderer');
  const makeRopeMaterial = findMethod(rope, Memory.allocUtf8String('cedcjcgpooi'), 3);
  const gameObject = klass(core, 'UnityEngine', 'GameObject');
  const materialClass = klass(core, 'UnityEngine', 'Material');
  const vectorClass = klass(core, 'UnityEngine', 'Vector3');
  const lineType = typeOf(klass(core, 'UnityEngine', 'LineRenderer'));
  const createGameObject = engine('GameObject::Internal_CreateGameObject', 'void', ['pointer', 'pointer']);
  const addComponent = engine('GameObject::Internal_AddComponentWithType', 'pointer', ['pointer', 'pointer']);
  const findShader = engine('ResourcesAPIInternal::FindShaderByName', 'pointer', ['pointer']);
  const createMaterial = engine('Material::CreateWithShader', 'void', ['pointer', 'pointer']);
  const setMaterial = engine('Renderer::SetMaterial', 'void', ['pointer', 'pointer']);
  const useWorld = engine('LineRenderer::set_useWorldSpace', 'void', ['pointer', 'bool']);
  const setCount = engine('LineRenderer::set_positionCount', 'void', ['pointer', 'int']);
  const setPoints = engine('LineRenderer::SetPositions(UnityEngine.Vector3[])', 'void', ['pointer', 'pointer']);
  const setStartWidth = engine('LineRenderer::set_startWidth', 'void', ['pointer', 'float']);
  const setEndWidth = engine('LineRenderer::set_endWidth', 'void', ['pointer', 'float']);
  const setStartColor = engine('LineRenderer::set_startColor_Injected', 'void', ['pointer', 'pointer']);
  const setEndColor = engine('LineRenderer::set_endColor_Injected', 'void', ['pointer', 'pointer']);
  const setShadowMode = engine('Renderer::set_shadowCastingMode', 'void', ['pointer', 'int']);
  const receiveShadows = engine('Renderer::set_receiveShadows', 'void', ['pointer', 'bool']);
  const mainCamera = engine('Camera::get_main', 'pointer', []);
  const color = Memory.alloc(16);
  const ropeColor = Memory.alloc(16), white = Memory.alloc(16), stockArgs = Memory.alloc(24);
  const disabled = Memory.alloc(1), stockException = Memory.alloc(8);
  const cameraVector = Memory.alloc(12);
  [.86, .89, .88, .8].forEach((v, i) => color.add(i * 4).writeFloat(v));
  [.86, .89, .88, 1].forEach((v, i) => ropeColor.add(i * 4).writeFloat(v));
  for (let i = 0; i < 4; i++) white.add(i * 4).writeFloat(1);
  disabled.writeU8(0);
  stockArgs.writePointer(disabled);
  stockArgs.add(8).writePointer(disabled);
  stockArgs.add(16).writePointer(ropeColor);
  const arrays = new Map();
  let material, submergedMaterial, triedSubmergedMaterial = false, retryAt = 0, cameraAt, cameraPosition;

  function create(now, submerged) {
    if (submerged && !triedSubmergedMaterial) {
      triedSubmergedMaterial = true;
      if (!makeRopeMaterial.isNull()) {
        // The stock branch uses RF4/leska in the opaque queue, so water can
        // composite it the same way as the locally rendered line.
        stockException.writePointer(ptr(0));
        const native = invoke(makeRopeMaterial, ptr(0), stockArgs, stockException);
        if (!native.isNull() && stockException.readPointer().isNull()) {
          submergedMaterial = native;
          unity.retain(native);
        }
      }
    }
    const stock = submerged && submergedMaterial;
    if (!stock && !material) {
      if (now < retryAt) return null;
      retryAt = now + 5000;
      let shader = findShader(localString('Sprites/Default'));
      if (shader.isNull()) shader = findShader(localString('Unlit/Color'));
      if (shader.isNull()) return null;
      material = newObject(materialClass);
      if (material.isNull()) {
        material = null;
        return null;
      }
      createMaterial(material, shader);
      unity.retain(material);
    }
    const holder = newObject(gameObject);
    if (holder.isNull()) return null;
    createGameObject(holder, localString('Remote fishing line'));
    const renderer = addComponent(holder, lineType);
    if (renderer.isNull()) {
      unity.destroy(holder);
      return null;
    }
    setMaterial(renderer, stock || material);
    useWorld(renderer, 1);
    setShadowMode(renderer, 0);
    receiveShadows(renderer, 0);
    setStartColor(renderer, stock ? white : color);
    setEndColor(renderer, stock ? white : color);
    setCount(renderer, 0);
    return { holder, renderer, handle: unity.retain(holder), count: 0 };
  }

  function widths(display, first, last, now) {
    if (cameraAt !== now) {
      cameraAt = now;
      cameraPosition = null;
      const camera = mainCamera();
      if (!camera.isNull()) {
        const transform = unity.transform(camera);
        if (!transform.isNull()) {
          unity.getPosition(transform, cameraVector);
          const position = [0, 4, 8].map(offset => cameraVector.add(offset).readFloat());
          if (position.every(Number.isFinite)) cameraPosition = unity.canonicalPosition?.(position) ?? position;
        }
      }
    }
    const start = presenceLineWidth(cameraPosition, first), end = presenceLineWidth(cameraPosition, last);
    if (display.startWidth === undefined || Math.abs(display.startWidth - start) > .000025) {
      setStartWidth(display.renderer, start);
      display.startWidth = start;
    }
    if (display.endWidth === undefined || Math.abs(display.endWidth - end) > .000025) {
      setEndWidth(display.renderer, end);
      display.endWidth = end;
    }
  }

  function render(display, points) {
    const count = points.length;
    let data = arrays.get(count);
    if (!data) {
      data = newArray(vectorClass, count);
      if (data.isNull()) return;
      unity.retain(data);
      arrays.set(count, data);
    }
    points.forEach((point, i) => {
      const local = unity.localPosition?.(point) ?? point;
      local.forEach((value, j) => data.add(32 + (i * 3 + j) * 4).writeFloat(value));
    });
    if (display.count !== count) {
      setCount(display.renderer, count);
      display.count = count;
    }
    setPoints(display.renderer, data);
  }

  function dispose(display) {
    if (unity.alive(display.holder)) unity.destroy(display.holder);
    unity.release(display.handle);
  }

  return { create, render, widths, dispose };
}

function initializePresenceFishing(bind, klass, assembly, core, animation, unity, visual) {
  const source = initializePresenceFishingSource(bind, klass, assembly, core, unity, visual);
  const lines = initializePresenceLineDisplay(bind, klass, assembly, core, unity, visual);
  const setPose = visual.engine('Transform::SetPositionAndRotation_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const setScale = visual.engine('Transform::set_localScale_Injected', 'void', ['pointer', 'pointer']);
  const getComponent = visual.engine('GameObject::GetComponent', 'pointer', ['pointer', 'pointer']);
  const getChildren = visual.engine('GameObject::GetComponentsInternal', 'pointer',
    ['pointer', 'pointer', 'bool', 'bool', 'bool', 'bool', 'pointer']);
  const animationType = visual.typeOf(klass(animation, 'UnityEngine', 'Animation'));
  const assetClass = klass(assembly, 'RF4.Client.Assets', 'FishAsset');
  const assetType = visual.typeOf(assetClass);
  const classField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const swimField = classField(assetClass, Memory.allocUtf8String('swimAnimation'));
  const addClip = visual.engine('Animation::AddClip', 'void',
    ['pointer', 'pointer', 'pointer', 'int', 'int', 'bool']);
  const play = visual.engine('Animation::Play', 'bool', ['pointer', 'pointer', 'int']);
  const setWrapMode = visual.engine('Animation::set_wrapMode', 'void', ['pointer', 'int']);
  const position = Memory.alloc(12), rotation = Memory.alloc(16);

  function fishEntry(sample) {
    if (sample.prop) {
      return presenceGiftBagKey.test(sample.prop) ? {
        bundle: 'props', asset: 'assets/gfx/misc/gifts_bag/' + sample.prop + '.prefab', prop: true,
      } : null;
    }
    const families = Object.hasOwn(presenceFishAssets, sample.species) && presenceFishAssets[sample.species];
    if (!families) return null;
    const family = Object.hasOwn(families, sample.model) ? families[sample.model] : families[''];
    const matchBody = path => path && path.split('/').at(-1) === sample.body;
    const path = family.find(matchBody) || (!Object.hasOwn(families, sample.model) ?
      Object.values(families).flat().find(matchBody) : null);
    return path ? { bundle: 'fishes', asset: 'assets/gfx/fish/' + path + '.prefab' } : null;
  }

  function prepareSwim(display, asset) {
    const body = display.clone;
    const [player] = visual.arrayObjects(getChildren(body, animationType, 0, 1, 1, 0, ptr(0)), 16);
    const data = getComponent(asset, assetType);
    if (swimField.isNull() || !player || data.isNull()) return;
    const clip = data.add(fieldOffset(swimField).toNumber()).readPointer();
    if (clip.isNull()) return;
    const name = visual.localString('RemoteSwim');
    addClip(player, clip, name, -2147483648, 2147483647, 0);
    setWrapMode(player, 2); // Loop the stock swim clip on the render-only fish.
    return { player, name, handle: unity.retain(name) };
  }

  function disposeLine(actor, section) {
    if (actor[section.display]) lines.dispose(actor[section.display]);
    actor[section.display] = null;
    actor[section.state] = null;
  }

  function removeFish(actor) {
    if (actor.fishingFish) {
      if (actor.fishingFish.swim) unity.release(actor.fishingFish.swim.handle);
      visual.dispose(actor.fishingFish);
    }
    actor.fishingFish = null;
    actor.remoteFish = null;
  }

  function disposeLines(actor) {
    for (const section of presenceLineSections) disposeLine(actor, section);
  }

  function dispose(actor) {
    disposeLines(actor);
    removeFish(actor);
  }

  function applyLines(actor, sample, now) {
    for (const section of presenceLineSections) {
      actor[section.state] = receivePresenceLine(actor[section.state], sample?.[section.sample], now);
      if (!actor[section.state] && actor[section.display]) disposeLine(actor, section);
    }
  }

  function apply(actor, sample, now) {
    applyLines(actor, sample, now);
    const fish = sample?.fish;
    if (!fish || typeof fish.id !== 'string' || !presenceVector(fish.position, 3) || !presenceVector(fish.rotation, 4) ||
        !Number.isFinite(fish.scale) || fish.scale < .02 || fish.scale > 24) {
      if (actor.remoteFish) removeFish(actor);
      return;
    }
    if (actor.remoteFish?.pose.id !== fish.id || actor.remoteFish.pose.body !== fish.body ||
        actor.remoteFish.pose.prop !== fish.prop) {
      removeFish(actor);
      actor.remoteFish = { pose: fish, at: now, entry: fishEntry(fish) };
    } else {
      const last = actor.remoteFish;
      if (fish.position.every((value, i) => value === last.pose.position[i]) &&
          fish.rotation.every((value, i) => value === last.pose.rotation[i]) &&
          fish.scale === last.pose.scale) return;
      actor.remoteFish = { pose: fish, from: last.shown, at: now, entry: last.entry };
    }
  }

  function lineFrame(actor, now, section, rod, localTip, placed) {
    const state = actor[section.state];
    if (!state) return;
    const current = presenceLinePose(state, now);
    let guides, tip, guideOnly = false;
    if (!section.submerged) {
      const toCanonical = point => unity.canonicalPosition?.(point) ?? point;
      const reel = unity.rods?.reelLineStart?.(actor.reel);
      const next = current[1];
      const outgoing = state.guideOnly ? undefined : unity.localPosition?.(next) ?? next;
      const guidePoints = unity.rods?.guideLinePoints?.(rod, reel, outgoing);
      guides = guidePoints?.length ? guidePoints.map(toCanonical) : [];
      if (guides.length && presenceGuideLineOnly(state.source, guides)) {
        guideOnly = true;
        if (outgoing) {
          const ready = unity.rods.guideLinePoints(rod, reel);
          if (ready.length) guides = ready.map(toCanonical);
        }
      }
      tip = guides.at(-1) ?? (localTip ? toCanonical(localTip) : null);
      if (placed && (!presenceVector(tip, 3) || presenceLineDistance(tip, state.source[0]) > 6)) {
        guides = [];
        tip = state.source[0];
        guideOnly = false;
      }
      if (!presenceVector(tip, 3)) {
        if (actor[section.display]) lines.dispose(actor[section.display]);
        actor[section.display] = state.tip = state.shown = state.guides = null;
        return;
      }
    }
    let display = actor[section.display];
    if (!display) {
      display = actor[section.display] = lines.create(now, section.submerged);
      if (!display) return;
    }
    lines.widths(display, guides?.[0] ?? tip ?? current[0], guideOnly ? tip : current.at(-1), now);
    const revision = unity.worldRevision?.() ?? 0;
    if (state.revision === revision && state.shown === current &&
        (section.submerged || state.tip && state.guideOnly === guideOnly && presenceLineDistance(tip, state.tip) < .0001 &&
          guides.length === state.guides.length && guides.every((point, i) => presenceLineDistance(point, state.guides[i]) < .0001))) return;
    let path = current;
    if (!section.submerged) {
      if (guideOnly) path = guides;
      else {
        path = attachPresenceLine(current, tip);
        if (guides.length) path = [...guides, ...path.slice(1)];
      }
    }
    lines.render(display, path);
    state.revision = revision;
    state.tip = tip;
    state.guides = guides;
    state.guideOnly = guideOnly;
    state.shown = current;
  }

  function frameLines(actor, now, rod, tip, placed) {
    for (const section of presenceLineSections) lineFrame(actor, now, section, rod, tip, placed);
  }

  function fishFrame(actor, now) {
    const state = actor.remoteFish;
    if (!state?.entry) return;
    if (!actor.fishingFish) {
      const asset = visual.prefab(state.entry, now);
      if (!asset) return;
      actor.fishingFish = visual.cloneDisplay(asset, null, 'Remote hooked catch', undefined, now, !state.entry.prop);
      if (!actor.fishingFish) return;
      const root = actor.fishingFish.transform;
      // Asset roots contain preview placement. The display holder owns the world pose.
      for (let i = 0; i < 3; ++i) position.add(4 * i).writeFloat(0);
      for (let i = 0; i < 4; ++i) rotation.add(4 * i).writeFloat(i === 3 ? 1 : 0);
      visual.setLocalPose(root, position, rotation);
      for (let i = 0; i < 3; ++i) position.add(4 * i).writeFloat(1);
      setScale(root, position);
      if (!state.entry.prop) actor.fishingFish.swim = prepareSwim(actor.fishingFish, asset);
      actor.fishingFish.transform = visual.goTransform(actor.fishingFish.holder);
    }
    const { from, pose, at } = state;
    const t = Math.max(0, Math.min(1, (now - at) / presenceFishingBlendMs));
    const shown = !from || t >= 1 ? pose : {
      position: pose.position.map((v, i) => from.position[i] + (v - from.position[i]) * t),
      rotation: blendPresenceQuaternion(from.rotation, pose.rotation, t),
      scale: pose.scale,
    };
    const revision = unity.worldRevision?.() ?? 0;
    if (shown !== state.shown || state.revision !== revision) {
      const local = unity.localPosition?.(shown.position) ?? shown.position;
      local.forEach((v, i) => position.add(i * 4).writeFloat(v));
      shown.rotation.forEach((v, i) => rotation.add(i * 4).writeFloat(v));
      setPose(actor.fishingFish.transform, position, rotation);
      for (let i = 0; i < 3; ++i) position.add(4 * i).writeFloat(shown.scale);
      setScale(actor.fishingFish.transform, position);
      state.shown = shown;
      state.revision = revision;
    }
    visual.activate(actor.fishingFish);
    if (actor.fishingFish.visible && actor.fishingFish.swim && !actor.fishingFish.swimming) {
      actor.fishingFish.swimming = true;
      play(actor.fishingFish.swim.player, actor.fishingFish.swim.name, 0);
    }
  }

  return {
    sample: source.sample,
    samplePlaced: source.samplePlaced,
    clearSource: source.clear,
    apply,
    applyLines,
    disposeLines,
    hasLines: actor => presenceLineSections.some(section => actor[section.state]),
    framePlaced(display, now, tip) {
      frameLines(display, now, display, tip, true);
    },
    frame(actor, now) {
      frameLines(actor, now, actor.rod, unity.rods?.tip(actor), false);
      fishFrame(actor, now);
    },
    dispose,
  };
}
