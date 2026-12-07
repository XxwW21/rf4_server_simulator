/* global Memory, presenceGiftBagKey, simplifyPresenceLine, presenceLineLimit */

const presenceLineCandidateLimit = 64;

function initializePresenceFishingSource(bind, klass, assembly, core, unity, visual) {
  const sceneNS = 'RF4.Client.FishingScene';
  const gameClass = name => klass(assembly, sceneNS, name);
  const fishClass = gameClass('Fish');
  const setClass = gameClass('FishingSet');
  const objectClass = bind('object_get_class', 'pointer', ['pointer']);
  const isAssignable = bind('class_is_assignable_from', 'bool', ['pointer', 'pointer']);
  const classField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const { engine, typeOf, active, goTransform, findAll, arrayObjects, nameOf } = visual;
  const fishType = typeOf(fishClass);
  const assetType = typeOf(klass(assembly, 'RF4.Client.Assets', 'FishAsset'));
  const getChild = engine('GameObject::GetComponent', 'pointer', ['pointer', 'pointer']);
  const countPoints = engine('LineRenderer::get_positionCount', 'int', ['pointer']);
  const worldSpace = engine('LineRenderer::get_useWorldSpace', 'bool', ['pointer']);
  const getPoint = engine('LineRenderer::GetPosition_Injected', 'void', ['pointer', 'int', 'pointer']);
  const rendererEnabled = engine('Renderer::get_enabled', 'bool', ['pointer']);
  const transformPoint = engine('Transform::TransformPoint_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const lossyScale = engine('Transform::get_lossyScale_Injected', 'void', ['pointer', 'pointer']);

  function checkedOffset(type, name, expected) {
    const info = classField(type, Memory.allocUtf8String(name));
    if (info.isNull() || fieldOffset(info).toNumber() !== expected) throw Error('鱼线或鱼的字段变更');
    return expected;
  }
  const field = (type, name, expected) => {
    const offset = checkedOffset(type, name, expected);
    return object => object.add(offset).readPointer();
  };

  // Stock 4.0.25034: this is the main line on the selected set, separate
  // from the branch lines that belong to its tackle.
  const heldSet = field(gameClass('Fisher'), 'jfmipmgioae', 224);
  const rigConnector = field(setClass, 'imdaclihign', 144);
  const mainRope = field(gameClass('RigConnector'), 'hpcdhapdomc', 176);
  const ropeRenderer = field(gameClass('RopeRenderer'), 'hpcdhapdomc', 56);
  const reelSet = gameClass('RodReelRigFishingSet');
  // The stock ready-to-cast renderer is updated separately from the cast rope.
  const readyLine = field(reelSet, 'cdclcibllhf', 752);
  const leader = field(gameClass('RopeRenderer'), 'bdnpimldlpn', 32);
  const leaderRenderer = field(gameClass('FishingLeaderRenderer'), 'bflgkicccjk', 80);
  const activeRig = field(setClass, 'bgjdabgkbla', 72);
  const floatRig = gameClass('RigBobberBase'), markerRig = gameClass('RigBottomMarker');
  const floatChain = field(floatRig, 'ilfdfbdajnf', 224);
  const markerChain = field(markerRig, 'ilfdfbdajnf', 200);
  const floatBody = field(floatRig, 'hipfoefjnop', 216);
  const markerBody = field(markerRig, 'hipfoefjnop', 216);
  const chainClass = gameClass('RopeChainRenderer');
  const chainLine = field(chainClass, 'nnklcldocde', 120);
  const chainExtra = field(chainClass, 'pohnokienfk', 96);
  const chainLeader = field(chainClass, 'bdnpimldlpn', 56);
  const bottomHook = field(gameClass('RigBottomBase'), 'jcaicghmlon', 216);
  const bottomLayouts = [
    ['RigBottomSimple', [['dkoobmhhckf', 256]], [], [['hjlkkblllgn', 248], ['onkgdmakkil', 272]]],
    ['RigBottomPaternoster', [], [['ilfdfbdajnf', 272]], [['onkgdmakkil', 256], ['hjlkkblllgn', 312]]],
    ['RigBottomInline', [], [['ilfdfbdajnf', 272]], [['hjlkkblllgn', 256], ['onkgdmakkil', 296]]],
    ['RigBottomCarpBase', [['eilfaceiagd', 280]], [['ilfdfbdajnf', 248]], []],
    ['RigBottomLiveFish', [['dkoobmhhckf', 312], ['eiolcpbbhmp', 328]], [], []],
  ].map(([name, ropes, chains, weights]) => {
    const type = gameClass(name);
    const readers = entries => entries.map(([key, offset]) => field(type, key, offset));
    return { type, ropes: readers(ropes), chains: readers(chains), weights: readers(weights) };
  });
  const fishOwner = field(fishClass, '<nidcmfmejjm>k__BackingField', 224);
  const fishBody = field(fishClass, 'fkelgllngpj', 96);
  const fishState = field(fishClass, 'coffdfkgfaa', 80);
  const fishDescription = field(klass(assembly, '', 'nmhcohgdjon'), 'nbhppkkldpm', 48);
  const descriptionClass = klass(assembly, '', 'gkfghccolil');
  const fishGUIDOffset = checkedOffset(descriptionClass, 'cahhdnicmbn', 100);
  const fishProp = field(descriptionClass, 'aebkednfafb', 128);
  const propKey = field(klass(assembly, '', 'nmdlghkombp'), 'nhjofmmmngl', 16);
  const position = Memory.alloc(12), rotation = Memory.alloc(16), transformed = Memory.alloc(12);
  let found, searchAt = 0, previousSet, previousTarget, lastFishPose;

  function clearFish() {
    if (found) unity.release(found.handle);
    found = lastFishPose = null;
    searchAt = 0;
  }

  function clear() {
    clearFish();
    previousSet = previousTarget = undefined;
  }

  const read = (buffer, size) => Array.from({ length: size }, (_, i) => Math.round(buffer.add(i * 4).readFloat() * 10000) / 10000);
  const distance = (point, origin) => Math.hypot(point[0] - origin.x, point[1] - origin.y, point[2] - origin.z);
  const separation = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);

  function readLine(line, origin) {
    if (line.isNull() || !unity.alive(line) || !rendererEnabled(line)) return;
    const holder = unity.gameObject(line);
    if (holder.isNull() || !active(holder)) return;
    const count = countPoints(line);
    if (count < 2 || count > 32768) return;
    const transform = worldSpace(line) ? null : goTransform(holder);
    const points = [];
    const size = Math.min(presenceLineCandidateLimit, count);
    for (let i = 0; i < size; ++i) {
      getPoint(line, Math.round(i * (count - 1) / (size - 1)), position);
      if (transform) transformPoint(transform, position, transformed);
      const point = read(transform ? transformed : position, 3);
      if (!point.every(v => Number.isFinite(v) && Math.abs(v) <= 100000) || distance(point, origin) > 500) return;
      points.push(point);
    }
    return points;
  }

  function sampleLine(set, origin, tip) {
    const connector = rigConnector(set);
    if (connector.isNull() || !unity.alive(connector)) return;
    const rope = mainRope(connector);
    if (rope.isNull() || !unity.alive(rope)) return;
    const points = readLine(ropeRenderer(rope), origin);
    if (!points) return;
    if (tip && Math.min(separation(points[0], tip), separation(points.at(-1), tip)) < 2) {
      if (separation(points.at(-1), tip) < separation(points[0], tip)) points.reverse();
    } else if (distance(points[0], origin) > 24 && distance(points.at(-1), origin) <= 24) {
      points.reverse();
    }
    if (distance(points[0], origin) > 24 || !points.some(point => separation(point, points[0]) > .13)) return;
    const tail = leader(rope);
    if (!tail.isNull() && unity.alive(tail)) {
      const section = readLine(leaderRenderer(tail), origin);
      if (section) {
        const end = points.at(-1);
        if (separation(end, section.at(-1)) < separation(end, section[0])) section.reverse();
        if (separation(end, section[0]) < .5 && separation(section.at(-1), section[0]) > .04) {
          points.push(...section.slice(1));
        }
      }
    }
    return points;
  }

  function sampleReadyLine(set, origin, tip, terminal) {
    const pointNearTip = tip && distance(tip, origin) <= 24 ? tip : null;
    let endpoint, nearest = 8;
    for (const part of terminal ?? []) {
      if (!pointNearTip) break;
      const meters = separation(part.position, pointNearTip);
      if (meters >= .05 && meters < nearest && distance(part.position, origin) <= 500) {
        nearest = meters;
        endpoint = part.position;
      }
    }
    if (isAssignable(reelSet, objectClass(set))) {
      const points = readLine(readyLine(set), origin);
      if (points) {
        const from = point => pointNearTip ? separation(point, pointNearTip) : distance(point, origin);
        if (from(points.at(-1)) < from(points[0])) points.reverse();
        if (from(points[0]) <= (pointNearTip ? 2 : 24) && (!endpoint || separation(points.at(-1), endpoint) < .4) &&
            points.some(point => separation(point, points[0]) > .04)) return points;
      }
    }
    // A visible hanging part supplies the endpoint when only the guides
    // render locally. Keep this fallback short and tied to the rod tip.
    if (endpoint) return [pointNearTip, endpoint];
  }

  function sampleBelowFloat(set, origin) {
    const rig = activeRig(set);
    if (rig.isNull() || !unity.alive(rig)) return;
    const type = objectClass(rig);
    const isFloat = isAssignable(floatRig, type);
    if (!isFloat && !isAssignable(markerRig, type)) return;
    const bobber = (isFloat ? floatBody : markerBody)(rig);
    const chain = (isFloat ? floatChain : markerChain)(rig);
    if (bobber.isNull() || !unity.alive(bobber) || chain.isNull() || !unity.alive(chain)) return;
    unity.getPosition(unity.transform(bobber), position);
    const anchor = read(position, 3);
    const tail = chainLeader(chain);
    const sections = [
      readLine(chainLine(chain), origin),
      readLine(chainExtra(chain), origin),
      !tail.isNull() && unity.alive(tail) ? readLine(leaderRenderer(tail), origin) : undefined,
    ].filter(points => points && points.some(point => separation(point, points[0]) > .005));
    const result = [];
    let end = anchor;
    while (sections.length) {
      for (const section of sections) {
        if (separation(end, section.at(-1)) < separation(end, section[0])) section.reverse();
      }
      sections.sort((a, b) => separation(a[0], end) - separation(b[0], end));
      const next = sections.shift();
      if (separation(next[0], end) > (result.length ? .2 : 2)) break;
      if (result.length && separation(end, next[0]) < .005) next.shift();
      result.push(...next);
      end = result.at(-1);
    }
    if (result.length < 2 || result.some(point => separation(point, anchor) > 50)) return;
    return result;
  }

  function componentPosition(component) {
    if (component.isNull() || !unity.alive(component)) return;
    const object = unity.gameObject(component);
    if (object.isNull() || !active(object)) return;
    unity.getPosition(goTransform(object), position);
    const xyz = read(position, 3);
    if (xyz.every(Number.isFinite)) return xyz;
  }

  function startOnPolyline(points, anchors, reach) {
    let start;
    for (let i = 0; i < points.length - 1; ++i) {
      const a = points[i], b = points[i + 1];
      const direction = b.map((value, axis) => value - a[axis]);
      const lengthSquared = direction.reduce((sum, value) => sum + value * value, 0);
      if (lengthSquared <= .000025) continue;
      for (const anchor of anchors) {
        const projection = direction.reduce((sum, value, axis) => sum + value * (anchor[axis] - a[axis]), 0);
        const amount = Math.min(1, Math.max(0, projection / lengthSquared));
        const point = a.map((value, axis) => value + amount * direction[axis]);
        const gap = separation(point, anchor);
        if (gap > reach || gap >= (start?.gap ?? Infinity) || separation(point, points.at(-1)) < .02) continue;
        start = { index: i + 1, point, gap };
      }
    }
    if (!start) return;
    const result = points.slice(start.index);
    if (separation(start.point, result[0]) > .005) result.unshift(start.point);
    if (result.length < 2 || result.some(point => separation(point, result[0]) > 50)) return;
    return result;
  }

  function sampleBottomLeader(set, origin, line, terminal) {
    const rig = activeRig(set);
    if (rig.isNull() || !unity.alive(rig)) return;
    const type = objectClass(rig);
    const layout = bottomLayouts.find(layout => isAssignable(layout.type, type));
    if (!layout) return;
    const hook = componentPosition(bottomHook(rig));
    if (!hook) return;

    const sections = [];
    const add = renderer => {
      const points = readLine(renderer, origin);
      if (points?.some(point => separation(point, points[0]) > .005)) sections.push(points);
    };
    const addLeader = component => {
      if (!component.isNull() && unity.alive(component)) add(leaderRenderer(component));
    };
    for (const get of layout.ropes) {
      const rope = get(rig);
      if (rope.isNull() || !unity.alive(rope)) continue;
      add(ropeRenderer(rope));
      addLeader(leader(rope));
    }
    for (const get of layout.chains) {
      const chain = get(rig);
      if (chain.isNull() || !unity.alive(chain)) continue;
      add(chainLine(chain));
      add(chainExtra(chain));
      addLeader(chainLeader(chain));
    }

    // Follow the stock sections back from the hook. Some chain renderers
    // split the line at the knot or at the boundary of the leader material.
    const points = [];
    let end = hook;
    while (sections.length) {
      for (const section of sections) {
        if (separation(end, section[0]) < separation(end, section.at(-1))) section.reverse();
      }
      sections.sort((a, b) => separation(a.at(-1), end) - separation(b.at(-1), end));
      const next = sections.shift();
      const gap = separation(next.at(-1), end);
      if (gap > (points.length ? .12 : .45)) break;
      if (points.length && gap < .005) next.pop();
      points.unshift(...next);
      end = points[0];
    }
    if (points.length < 2) return;
    const anchors = layout.weights.map(get => componentPosition(get(rig))).filter(Boolean);
    for (const part of terminal ?? []) {
      if (part.kind === 'sinker' || part.kind === 'feeder') anchors.push(part.position);
    }
    return startOnPolyline(points, anchors, .4) || (line && startOnPolyline(points, [line.at(-1)], .35));
  }

  function catchOf(fish, set, target) {
    if (!unity.alive(fish) || (!target && !fishOwner(fish).equals(set))) return null;
    const body = fishBody(fish);
    if (body.isNull() || !unity.alive(body) || !active(body)) return null;
    const state = fishState(fish);
    if (state.isNull()) return null;
    const description = fishDescription(state);
    if (description.isNull()) return null;
    const bytes = new Uint8Array(description.add(fishGUIDOffset).readByteArray(16));
    if (!bytes.some(byte => byte !== 0)) return null;
    // The native System.Guid layout matches the game's wire GUID.
    const id = Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('');
    if (target && id !== target) return null;
    const prop = fishProp(description);
    let bag;
    if (!prop.isNull()) {
      const key = propKey(prop);
      if (!key.isNull()) {
        const length = key.add(16).readS32();
        if (length >= 10 && length <= 18) {
          const nativeKey = key.add(20).readUtf16String(length);
          if (presenceGiftBagKey.test(nativeKey)) bag = nativeKey;
        }
      }
    }
    if (!bag && getChild(body, assetType).isNull()) return null;
    return { body, id, bag };
  }

  function sampleFish(set, origin, now, target) {
    let hooked = found && catchOf(found.object, set, target);
    if (!hooked && now >= searchAt) {
      if (found) unity.release(found.handle);
      found = null;
      searchAt = now + 500;
      let selected;
      for (const object of arrayObjects(findAll(fishType), 512)) {
        const candidate = catchOf(object, set, target);
        if (!candidate) continue;
        if (selected) {
          // On older gateways the selected set must have a single candidate.
          selected = null;
          break;
        }
        selected = { object, candidate };
        if (target) break;
      }
      if (selected) {
        found = { object: selected.object, handle: unity.retain(selected.object) };
        hooked = selected.candidate;
      }
    }
    if (!hooked) return;
    const { body, id, bag } = hooked;
    const transform = goTransform(body);
    if (transform.isNull()) return;
    unity.getPosition(transform, position);
    unity.getRotation(transform, rotation);
    lossyScale(transform, transformed);
    const xyz = read(position, 3), quaternion = read(rotation, 4), scale = read(transformed, 3);
    const model = bag || nameOf(body).replace(/\s*\(Clone\)$/i, '').toLowerCase();
    if (!xyz.every(v => Number.isFinite(v) && Math.abs(v) <= 100000) || distance(xyz, origin) > 500 ||
        !quaternion.every(Number.isFinite) || !scale.every(v => Number.isFinite(v) && v >= .02 && v <= 24) ||
        !/^[a-z0-9][a-z0-9_-]{0,63}$/.test(model)) return;
    return { id, position: xyz, rotation: quaternion, scale: scale[0], body: model };
  }

  function sampleLines(set, origin, tip, gearDetails, terminal, bottomLeaderAllowed) {
    const simplify = points => points && simplifyPresenceLine(points, presenceLineLimit);
    const main = sampleLine(set, origin, tip) || sampleReadyLine(set, origin, tip, terminal);
    const line = simplify(main);
    const belowFloat = gearDetails ? simplify(sampleBelowFloat(set, origin)) : undefined;
    const bottomLeader = bottomLeaderAllowed ? simplify(sampleBottomLeader(set, origin, main, terminal)) : undefined;
    if (line || belowFloat || bottomLeader) return { line, belowFloat, bottomLeader };
  }

  return {
    sample(fisher, origin, now, { activeFight, fishTarget, gearDetails, terminal, bottomLeaderAllowed, lineVisible }) {
      const held = heldSet(fisher);
      const set = !held.isNull() && isAssignable(setClass, objectClass(held)) ? held : null;
      const target = fishTarget?.id;
      const searchFish = fishTarget === undefined ? activeFight && set : Boolean(target);
      if (!searchFish || previousTarget !== target || (!target && set && !previousSet?.equals(set))) clearFish();
      previousSet = set;
      previousTarget = target;
      const lines = set && lineVisible ?
        sampleLines(set, origin, unity.rods?.sourceTip(), gearDetails, terminal, bottomLeaderAllowed) : undefined;
      let fish = searchFish ? sampleFish(set, origin, now, target) : undefined;
      if (fish) lastFishPose = fish;
      if (!fish && fishTarget?.landed && lastFishPose?.id === target && distance(lastFishPose.position, origin) <= 500) {
        // A caught model can be briefly absent while the native catch card takes over.
        fish = lastFishPose;
      }
      if (lines || fish) return { ...lines, fish };
    },
    samplePlaced(set, position, tip, terminal, bottomLeaderAllowed = false) {
      const [x, y, z] = position;
      return sampleLines(set, { x, y, z }, tip, true, terminal, bottomLeaderAllowed);
    },
    clear,
  };
}
