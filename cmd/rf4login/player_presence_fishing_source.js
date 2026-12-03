/* global Memory */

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
  const fishOwner = field(fishClass, '<nidcmfmejjm>k__BackingField', 224);
  const fishBody = field(fishClass, 'fkelgllngpj', 96);
  const fishState = field(fishClass, 'coffdfkgfaa', 80);
  const fishDescription = field(klass(assembly, '', 'nmhcohgdjon'), 'nbhppkkldpm', 48);
  const fishGUIDOffset = checkedOffset(klass(assembly, '', 'gkfghccolil'), 'cahhdnicmbn', 100);
  const position = Memory.alloc(12), rotation = Memory.alloc(16), transformed = Memory.alloc(12);
  let found, searchAt = 0, previousSet;

  function clear() {
    if (found) unity.release(found.handle);
    found = previousSet = null;
    searchAt = 0;
  }

  const read = (buffer, size) => Array.from({ length: size }, (_, i) => Math.round(buffer.add(i * 4).readFloat() * 10000) / 10000);
  const distance = (point, origin) => Math.hypot(point[0] - origin.x, point[1] - origin.y, point[2] - origin.z);
  const separation = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);

  function readLine(line, origin, limit) {
    if (line.isNull() || !unity.alive(line) || !rendererEnabled(line)) return;
    const holder = unity.gameObject(line);
    if (holder.isNull() || !active(holder)) return;
    const count = countPoints(line);
    if (count < 2 || count > 32768) return;
    const transform = worldSpace(line) ? null : goTransform(holder);
    const points = [];
    const size = Math.min(limit, count);
    for (let i = 0; i < size; ++i) {
      getPoint(line, Math.round(i * (count - 1) / (size - 1)), position);
      if (transform) transformPoint(transform, position, transformed);
      const point = read(transform ? transformed : position, 3);
      if (!point.every(v => Number.isFinite(v) && Math.abs(v) <= 100000) || distance(point, origin) > 500) return;
      points.push(point);
    }
    return points;
  }

  function sampleLine(set, origin) {
    const connector = rigConnector(set);
    if (connector.isNull() || !unity.alive(connector)) return;
    const rope = mainRope(connector);
    if (rope.isNull() || !unity.alive(rope)) return;
    const points = readLine(ropeRenderer(rope), origin, 8);
    if (!points) return;
    const tip = unity.rods?.sourceTip();
    if (tip && Math.min(separation(points[0], tip), separation(points.at(-1), tip)) < 2) {
      if (separation(points.at(-1), tip) < separation(points[0], tip)) points.reverse();
    } else if (distance(points[0], origin) > 24 && distance(points.at(-1), origin) <= 24) {
      points.reverse();
    }
    if (distance(points[0], origin) > 24 || !points.some(point => separation(point, points[0]) > .13)) return;
    const tail = leader(rope);
    if (!tail.isNull() && unity.alive(tail)) {
      const section = readLine(leaderRenderer(tail), origin, 3);
      if (section) {
        const end = points.at(-1);
        if (separation(end, section.at(-1)) < separation(end, section[0])) section.reverse();
        if (separation(end, section[0]) < .5 && separation(section.at(-1), section[0]) > .04) {
          // Reserve room for the actual leader without dropping the tip or the main line endpoint.
          if (points.length + section.length - 1 > 8) points.splice(2, points.length + section.length - 9);
          points.push(...section.slice(1));
        }
      }
    }
    return points;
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
      readLine(chainLine(chain), origin, 5),
      readLine(chainExtra(chain), origin, 3),
      !tail.isNull() && unity.alive(tail) ? readLine(leaderRenderer(tail), origin, 3) : undefined,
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
    if (result.length <= 8) return result;
    return Array.from({ length: 8 }, (_, i) => result[Math.round(i * (result.length - 1) / 7)]);
  }

  function bodyOf(fish, set) {
    if (!unity.alive(fish) || !fishOwner(fish).equals(set)) return null;
    const body = fishBody(fish);
    if (body.isNull() || !unity.alive(body) || !active(body) || getChild(body, assetType).isNull()) return null;
    return body;
  }

  function sampleFish(set, origin, now) {
    let body = found && bodyOf(found.object, set);
    if (!body && now >= searchAt) {
      if (found) unity.release(found.handle);
      found = null;
      searchAt = now + 500;
      const candidates = arrayObjects(findAll(fishType), 512).filter(fish => bodyOf(fish, set));
      if (candidates.length === 1) {
        const object = candidates[0];
        found = { object, handle: unity.retain(object) };
        body = bodyOf(object, set);
      }
    }
    if (!body) return;
    const transform = goTransform(body);
    if (transform.isNull()) return;
    unity.getPosition(transform, position);
    unity.getRotation(transform, rotation);
    lossyScale(transform, transformed);
    const xyz = read(position, 3), quaternion = read(rotation, 4), scale = read(transformed, 3);
    const model = nameOf(body).replace(/\s*\(Clone\)$/i, '').toLowerCase();
    if (!xyz.every(v => Number.isFinite(v) && Math.abs(v) <= 100000) || distance(xyz, origin) > 500 ||
        !quaternion.every(Number.isFinite) || !scale.every(v => Number.isFinite(v) && v >= .02 && v <= 24) ||
        !/^[a-z0-9][a-z0-9_-]{0,63}$/.test(model)) return;
    const state = fishState(found.object);
    if (state.isNull()) return;
    const description = fishDescription(state);
    if (description.isNull()) return;
    const bytes = new Uint8Array(description.add(fishGUIDOffset).readByteArray(16));
    if (!bytes.some(byte => byte !== 0)) return;
    // The game's wire GUID is the same 16 bytes written by System.Guid.
    const id = Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('');
    return { id, position: xyz, rotation: quaternion, scale: scale[0], body: model };
  }

  return {
    sample(fisher, origin, now, activeFight, gearDetails) {
      const set = heldSet(fisher);
      if (set.isNull() || !isAssignable(setClass, objectClass(set))) {
        clear();
        return;
      }
      if (!previousSet?.equals(set)) clear();
      previousSet = set;
      const line = sampleLine(set, origin);
      const belowFloat = gearDetails ? sampleBelowFloat(set, origin) : undefined;
      if (!activeFight && found) {
        unity.release(found.handle);
        found = null;
        searchAt = 0;
      }
      const fish = activeFight ? sampleFish(set, origin, now) : undefined;
      if (line || belowFloat || fish) return { line, belowFloat, fish };
    },
    clear,
  };
}
