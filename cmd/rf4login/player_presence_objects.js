/* global Memory, ptr, presenceRodEntries */

const presenceRackAssets = new Map([
  ['rod_pod', 'rod_pod/rod_pod.prefab'],
  ['rod_pod_03al', 'rod_pod_03/rod_pod_03al.prefab'],
  ['rod_pod_03b', 'rod_pod_03/rod_pod_03b.prefab'],
  ['rod_pod_03bm', 'rod_pod_03/rod_pod_03bm.prefab'],
  ['rod_pod_03c', 'rod_pod_03/rod_pod_03c.prefab'],
  ['rod_pod_03dg', 'rod_pod_03/rod_pod_03dg.prefab'],
  ['rod_pod_03g', 'rod_pod_03/rod_pod_03g.prefab'],
  ['rod_pod_03r', 'rod_pod_03/rod_pod_03r.prefab'],
]);
const presenceLakeBoat = 'wood_boat_rent';
const presenceRackHidden = new Set(['fakerod']);
const presenceBoatMeshes = [
  ['p_wood_boat/wood_boat_separated', 'p_wood_boat/wood_boat'],
  ['motor_place/dtk_omotor_ob/dtk_omotor_ob_rig'],
  ['p_wood_boat/group1/rail_b1'],
  ['p_wood_boat/group2/rail_b'],
  ['p_wood_boat/group1/spinholder_b_aluboat/spinholder_b_handle'],
  ['p_wood_boat/group2/spinholder_b_aluboat 1/spinholder_b_handle 1'],
];

function initializePresenceObjects(bind, klass, assembly, unity, visual) {
  const { engine, typeOf, arrayObjects, findAll, goTransform, nameOf, active } = visual;
  const ns = 'RF4.Client.FishingScene';
  const rodPod = klass(assembly, ns, 'RodPod');
  const rackType = typeOf(rodPod);
  const boatType = typeOf(klass(assembly, ns, 'Boat'));
  const boatController = klass(assembly, ns, 'BoatController');
  const fisherClass = klass(assembly, ns, 'Fisher');
  const objectClass = bind('object_get_class', 'pointer', ['pointer']);
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const setPose = engine('Transform::SetPositionAndRotation_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const position = Memory.alloc(12), rotation = Memory.alloc(16);
  const racks = new Map(), displays = new Map();
  let boat, boatTemplate, vehicle, nextID = 0, rackScanAt = 0, templateScanAt = 0;

  function offset(type, field, expected) {
    const info = findField(type, Memory.allocUtf8String(field));
    if (info.isNull() || fieldOffset(info).toNumber() !== expected) throw Error('场景物件字段与客户端基线不匹配: ' + field);
    return expected;
  }

  const rackModeOffset = offset(rodPod, 'mode', 160);
  const rackItemOffset = offset(rodPod, '<nfjcgaalamm>k__BackingField', 168);

  // The legacy rental BoatController owns both the occupied hull and its
  // native rider anchors. Other Boat classes must not be read with this layout.
  const vehicleOffset = offset(fisherClass, 'fkijcofaebj', 184);
  const driverOffset = offset(boatController, 'jfmehkecolg', 176);
  const hullOffset = offset(boatController, 'cicmhgacljm', 328);
  const seatedOffset = offset(boatController, 'imeflnedpjo', 416);
  const standingOffset = offset(boatController, 'mmgolhoeaci', 432);
  const isStandingOffset = offset(boatController, '<dfbjdfnkhmm>k__BackingField', 260);

  function modelOf(object) {
    return nameOf(object).replace(/(?:\s*\(Clone\))+$/i, '').replace(/^_PREVIEW_/i, '').toLowerCase();
  }

  function placed(component) {
    // Unity keeps the placement helper on the preview prefab. RodPod enters
    // mode 1 after placement and uses modes 2 and 3 while adjusting it.
    const mode = component.add(rackModeOffset).readS32();
    return mode >= 1 && mode <= 3 && !component.add(rackItemOffset).readPointer().isNull();
  }

  function clearSources() {
    for (const rack of racks.values()) unity.release(rack.handle);
    racks.clear();
    if (boat) unity.release(boat.handle);
    if (boatTemplate) unity.release(boatTemplate.handle);
    boat = null;
    boatTemplate = null;
    vehicle = null;
    rackScanAt = 0;
    templateScanAt = 0;
  }

  function lakeBoats() {
    const candidates = [];
    for (const component of arrayObjects(findAll(boatType), 128)) {
      const object = unity.gameObject(component);
      if (!object.isNull() && modelOf(object) === presenceLakeBoat) candidates.push(object);
    }
    if (candidates.length === 0) {
      const placed = visual.findObject(presenceLakeBoat);
      if (!placed.isNull()) candidates.push(placed);
    }
    return candidates;
  }

  function lakeBoatModel(now) {
    if (boatTemplate && unity.alive(boatTemplate.object)) return boatTemplate.object;
    if (now < templateScanAt) return null;
    templateScanAt = now + 750;
    if (boatTemplate) unity.release(boatTemplate.handle);
    const [object] = lakeBoats();
    boatTemplate = object ? { object, handle: unity.retain(object) } : null;
    return object;
  }

  function occupiedBoat(fisher) {
    const controller = fisher.add(vehicleOffset).readPointer();
    if (controller.isNull() || !objectClass(controller).equals(boatController) ||
        !unity.alive(controller) || !controller.add(driverOffset).readPointer().equals(fisher)) return null;
    const root = controller.add(hullOffset).readPointer();
    if (root.isNull() || !unity.alive(root)) return null;
    const object = unity.gameObject(root);
    if (object.isNull() || !active(object)) return null;
    if (!boat || !boat.object.equals(object)) {
      if (modelOf(object) !== presenceLakeBoat) return null;
      if (boat) unity.release(boat.handle);
      boat = { object, handle: unity.retain(object), id: ++nextID, kind: 'boat', model: presenceLakeBoat };
    }
    const pose = readPose(boat);
    if (!pose) return null;
    const standing = controller.add(isStandingOffset).readU8() === 1;
    const seat = controller.add(standing ? standingOffset : seatedOffset).readPointer();
    if (seat.isNull() || !unity.alive(seat)) return { pose };
    unity.getPosition(seat, position);
    const anchor = [0, 4, 8].map(i => position.add(i).readFloat());
    return { pose, anchor: anchor.every(Number.isFinite) ? anchor : undefined };
  }

  function scanRacks() {
    const seen = new Set();
    for (const component of arrayObjects(findAll(rackType), 256)) {
      if (seen.size >= 5) break;
      const object = unity.gameObject(component);
      if (object.isNull() || !active(object) || !placed(component)) continue;
      const model = modelOf(object);
      if (!presenceRackAssets.has(model)) continue;
      const key = component.toString();
      seen.add(key);
      if (!racks.has(key)) {
        racks.set(key, { id: ++nextID, model, kind: 'rodPod', object, component, handle: unity.retain(component) });
      }
    }
    for (const [key, rack] of racks) {
      if (seen.has(key)) continue;
      unity.release(rack.handle);
      racks.delete(key);
    }
  }

  function worldPose(transform) {
    if (transform.isNull()) return null;
    unity.getPosition(transform, position);
    unity.getRotation(transform, rotation);
    const coords = [0, 4, 8].map(offset => Math.round(position.add(offset).readFloat() * 10000) / 10000);
    const quat = [0, 4, 8, 12].map(offset => rotation.add(offset).readFloat());
    const length = Math.hypot(...quat);
    if (!coords.every(Number.isFinite) || !Number.isFinite(length) || length < 0.5) return null;
    return { position: coords, rotation: quat.map(v => Math.round(v / length * 100000) / 100000) };
  }

  function readPose(source) {
    const pose = worldPose(goTransform(source.object));
    return pose && { id: source.id, kind: source.kind, model: source.model, ...pose };
  }

  function canRender(object) {
    return (object.kind === 'rodPod' && presenceRackAssets.has(object.model)) ||
      (object.kind === 'setRod' && presenceRodEntries().has(object.model)) ||
      (object.kind === 'vehicle' && !!(unity.marineBoats || unity.landVehicles)) ||
      (object.kind === 'boat' && object.model === presenceLakeBoat);
  }

  function createDisplay(sample, now) {
    if (sample.kind === 'boat') {
      const source = lakeBoatModel(now);
      return source && visual.cloneMeshBranches(source, presenceBoatMeshes, 'Remote wooden boat', now);
    }
    if (sample.kind === 'setRod') {
      const source = visual.prefab(presenceRodEntries().get(sample.model), now);
      return source && visual.cloneDisplay(source, null, 'Remote rested rod', undefined, now);
    }
    if (sample.kind === 'vehicle') {
      return unity.marineBoats?.createDisplay(sample, now) || unity.landVehicles?.createDisplay(sample, now);
    }
    const asset = 'assets/gfx/rod_pods/' + presenceRackAssets.get(sample.model);
    const source = visual.prefab({ bundle: 'props', asset }, now);
    return source && visual.cloneDisplay(source, null, 'Remote rodPod', presenceRackHidden, now);
  }

  function applyPose(display, pose) {
    const localPosition = unity.localPosition?.(pose.position) ?? pose.position;
    localPosition.forEach((value, i) => position.add(i * 4).writeFloat(value));
    pose.rotation.forEach((value, i) => rotation.add(i * 4).writeFloat(value));
    setPose(display.transform, position, rotation);
    visual.activate(display);
  }

  function receive(objects, now) {
    const seen = new Set();
    for (const sample of objects) {
      if (!canRender(sample)) continue;
      const key = sample.ownerUid + ':' + sample.id;
      seen.add(key);
      let display = displays.get(key);
      if (display && (display.last.model !== sample.model || !unity.alive(display.holder))) {
        visual.dispose(display);
        displays.delete(key);
        display = null;
      }
      if (!display) {
        display = createDisplay(sample, now);
        if (!display) continue;
        display.shown = sample;
        displays.set(key, display);
      } else if (sample.position.every((v, i) => v === display.source.position[i]) &&
          sample.rotation.every((v, i) => v === display.source.rotation[i])) {
        continue;
      }
      display.last = sample;
      display.source = sample;
      display.from = display.shown;
      display.at = now;
    }
    for (const [key, display] of displays) {
      if (seen.has(key)) continue;
      visual.dispose(display);
      displays.delete(key);
    }
  }

  function frame(now) {
    const revision = unity.worldRevision?.() ?? 0;
    for (const display of displays.values()) {
      const { from, last, at } = display;
      if (!unity.alive(display.holder)) continue;
      let pose = last;
      if ((last.kind === 'boat' || last.kind === 'vehicle') && now - at < 125 && from !== last) {
        const delta = last.position.map((v, i) => v - from.position[i]);
        const t = Math.max(0, (now - at) / 125);
        const dot = from.rotation.reduce((sum, q, i) => sum + q * last.rotation[i], 0);
        const sign = dot < 0 ? -1 : 1;
        const q = from.rotation.map((v, i) => v * (1 - t) + sign * last.rotation[i] * t);
        const norm = Math.hypot(...q);
        if (Math.hypot(...delta) <= 10) {
          pose = { position: from.position.map((v, i) => v + delta[i] * t), rotation: q.map(v => v / norm) };
        }
      }
      if (pose !== display.shown || !display.visible || display.revision !== revision) applyPose(display, pose);
      display.revision = revision;
      display.shown = pose;
    }
  }

  return {
    sample(aboard, fisher, now, withVehicles) {
      if (now - rackScanAt >= 750) {
        rackScanAt = now;
        scanRacks();
      }
      const objects = [];
      for (const rack of racks.values()) {
        if (!unity.alive(rack.component) || !active(rack.object) || !placed(rack.component)) continue;
        const pose = readPose(rack);
        if (pose) objects.push(pose);
      }
      const rider = aboard ? occupiedBoat(fisher) : null;
      if (rider) {
        objects.push(rider.pose);
        vehicle = null;
        return { objects, boatAnchor: rider.anchor };
      }
      const marine = withVehicles && aboard ? unity.marineBoats?.sample(fisher, now) : null;
      const land = withVehicles && !marine ? unity.landVehicles?.sample(fisher, now) : null;
      const occupied = marine || land;
      if (!occupied) {
        vehicle = null;
        return { objects };
      }
      if (vehicle?.model !== occupied.model) vehicle = { id: ++nextID, kind: 'vehicle', model: occupied.model };
      const stance = marine ? occupied.stance || (occupied.seated === false ? 'standing' : 'seated') : 'driving';
      const { position, rotation, anchor } = occupied;
      objects.push({ ...vehicle, position, rotation, stance });
      return { objects, boatAnchor: anchor };
    },
    boatPose(owner, id) {
      return displays.get(owner + ':' + id)?.shown;
    },
    worldPose,
    nextObjectID: () => ++nextID,
    clearSources, receive, frame,
  };
}
