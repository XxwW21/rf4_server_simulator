/* global Memory, NativeFunction, Process, presenceMarineBoatAssets */

function initializePresenceMarineBoats(bind, klass, assembly, core, unity, visual) {
  const { engine, typeOf, localString, nameOf, active, goTransform, arrayObjects, findAll } = visual;
  const sceneNS = 'RF4.Client.FishingScene';
  const type = name => klass(assembly, sceneNS, name);
  const legacy = type('BoatController');
  const modern = type('BoatController2');
  const place = type('BoatPlaceController');
  const objectClass = bind('object_get_class', 'pointer', ['pointer']);
  const isAssignable = bind('class_is_assignable_from', 'bool', ['pointer', 'pointer']);
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);

  function offset(klass, name, expected) {
    const field = findField(klass, Memory.allocUtf8String(name));
    if (field.isNull() || fieldOffset(field).toNumber() !== expected) throw Error('载具字段变更: ' + name);
    return expected;
  }

  const vehicle = offset(type('Fisher'), 'fkijcofaebj', 184);
  const legacyDriver = offset(legacy, 'jfmehkecolg', 176);
  const legacyHull = offset(legacy, 'cicmhgacljm', 328);
  const legacyTicket = offset(legacy, 'ticketType', 92);
  const legacyStanding = offset(legacy, '<dfbjdfnkhmm>k__BackingField', 260);
  const legacySit = offset(legacy, 'imeflnedpjo', 416);
  const legacyStand = offset(legacy, 'mmgolhoeaci', 432);
  const modernDriver = offset(modern, 'jfmehkecolg', 496);
  const modernHull = offset(modern, 'cicmhgacljm', 552);
  const modernTicket = offset(modern, 'ticketType', 168);
  const modernPlaces = offset(modern, 'boatPlaces', 80);
  const modernPlaceIndex = offset(modern, 'ndebagfmadm', 448);
  const placeFisher = offset(place, 'fisher', 40);
  const placeControl = offset(place, 'allowBoatControl', 48);
  const placeWheel = offset(place, 'rotatingWheelObject', 112);
  const placeFPS = offset(place, 'boatFPS', 120);
  const placePose = offset(place, 'boatPose', 168);
  const fpsDomain = offset(type('BoatFPS'), 'oiikafedega', 56);
  const seatAnchorInfo = findMethod(place, Memory.allocUtf8String('mdggjjgblej'), 0);
  const seatAnchor = seatAnchorInfo.isNull() || seatAnchorInfo.readPointer().isNull() ? null :
    new NativeFunction(seatAnchorInfo.readPointer(), 'void', ['pointer', 'pointer', 'pointer']);

  const legacyType = typeOf(legacy), modernType = typeOf(modern);
  const position = Memory.alloc(12), rotation = Memory.alloc(16);
  const scale = Memory.alloc(12);
  const gameObjectClass = klass(core, 'UnityEngine', 'GameObject');
  const meshFilter = typeOf(klass(core, 'UnityEngine', 'MeshFilter'));
  const meshRenderer = typeOf(klass(core, 'UnityEngine', 'MeshRenderer'));
  const newObject = bind('object_new', 'pointer', ['pointer']);
  const createObject = engine('GameObject::Internal_CreateGameObject', 'void', ['pointer', 'pointer']);
  const addComponent = engine('GameObject::Internal_AddComponentWithType', 'pointer', ['pointer', 'pointer']);
  const getComponent = engine('GameObject::GetComponent', 'pointer', ['pointer', 'pointer']);
  const findChild = engine('Transform::FindRelativeTransformWithPath', 'pointer', ['pointer', 'pointer', 'bool']);
  const setParent = engine('Transform::SetParent', 'void', ['pointer', 'pointer', 'bool']);
  const getLocalPosition = engine('Transform::get_localPosition_Injected', 'void', ['pointer', 'pointer']);
  const getLocalRotation = engine('Transform::get_localRotation_Injected', 'void', ['pointer', 'pointer']);
  const getLocalScale = engine('Transform::get_localScale_Injected', 'void', ['pointer', 'pointer']);
  const setLocalScale = engine('Transform::set_localScale_Injected', 'void', ['pointer', 'pointer']);
  const getMesh = engine('MeshFilter::get_sharedMesh', 'pointer', ['pointer']);
  const setMesh = engine('MeshFilter::set_sharedMesh', 'void', ['pointer', 'pointer']);
  const getMaterials = engine('Renderer::GetSharedMaterialArray', 'pointer', ['pointer']);
  const setMaterials = engine('Renderer::SetMaterialArray', 'void', ['pointer', 'pointer', 'int']);
  const templates = new Map();
  let nextTemplateSearch = 0;

  function modelOf(object) {
    return nameOf(object).replace(/(?:\s*\((?:Clone|\d+)\))+$/i, '').toLowerCase();
  }

  function readPosition() {
    const values = [0, 4, 8].map(i => position.add(i).readFloat());
    if (values.every(Number.isFinite)) return values;
  }

  function positionOf(transform) {
    if (!unity.alive(transform)) return;
    unity.getPosition(transform, position);
    return readPosition();
  }

  function rotationOf(transform) {
    unity.getRotation(transform, rotation);
    const values = [0, 4, 8, 12].map(i => rotation.add(i).readFloat());
    const norm = Math.hypot(...values);
    if (Number.isFinite(norm) && norm > 0.5) return values.map(v => v / norm);
  }

  function hullOf(controller, layout) {
    const transform = controller.add(layout === 'modern' ? modernHull : legacyHull).readPointer();
    if (transform.isNull() || !unity.alive(transform)) return;
    const object = unity.gameObject(transform);
    if (object.isNull() || !unity.alive(object)) return;
    const model = modelOf(object);
    if (Object.hasOwn(presenceMarineBoatAssets, model) && presenceMarineBoatAssets[model].controller === layout) {
      return { model, transform, object };
    }
  }

  function riderPlace(seat) {
    if (seat.isNull() || !unity.alive(seat)) return;
    const object = unity.gameObject(seat);
    if (object.isNull() || !active(object)) return;
    const wheel = seat.add(placeWheel).readPointer();
    const controlsWheel = seat.add(placeControl).readU8() === 1 && !wheel.isNull() && unity.alive(wheel);
    const stance = controlsWheel ? 'wheel' : seat.add(placePose).readS32() === 0 ? 'standing' : 'seated';
    const fps = seat.add(placeFPS).readPointer();
    if (!fps.isNull() && unity.alive(fps) && !unity.alive(fps.add(fpsDomain).readPointer())) {
      // Use Fisher's own position while the new walking domain initializes.
      return { stance };
    }
    let anchor;
    if (seatAnchor) {
      // The stock accessor includes BoatFPS's moving deck position. IL2CPP
      // on Win64 writes the Vector3 through a hidden result pointer.
      seatAnchor(position, seat, seatAnchorInfo);
      anchor = readPosition();
    }
    return { anchor: anchor || positionOf(goTransform(object)), stance };
  }

  function modernRider(controller, fisher) {
    const seats = controller.add(modernPlaces).readPointer();
    if (seats.isNull()) return;
    if (controller.add(modernDriver).readPointer().equals(fisher)) {
      // The controller keeps its rider through a station change, and the old
      // place can retain the same Fisher. Use the current native array index.
      const index = controller.add(modernPlaceIndex).readS32();
      if (index >= 0 && index < seats.add(24).readU64().toNumber()) {
        return riderPlace(seats.add(32 + index * Process.pointerSize).readPointer());
      }
      return;
    }
    for (const seat of arrayObjects(seats, 16)) {
      if (!unity.alive(seat) || !seat.add(placeFisher).readPointer().equals(fisher)) continue;
      const rider = riderPlace(seat);
      if (rider) return rider;
    }
  }

  function legacyRider(controller, fisher) {
    if (!controller.add(legacyDriver).readPointer().equals(fisher)) return;
    const standing = controller.add(legacyStanding).readU8() === 1;
    const seat = controller.add(standing ? legacyStand : legacySit).readPointer();
    const stance = standing ? 'standing' : 'seated';
    return { anchor: positionOf(seat), stance };
  }

  function sample(fisher) {
    const controller = fisher.add(vehicle).readPointer();
    if (controller.isNull()) return;
    const klass = objectClass(controller);
    const isModern = isAssignable(modern, klass);
    if (!isModern && !isAssignable(legacy, klass) || !unity.alive(controller)) return;
    const rider = isModern ? modernRider(controller, fisher) : legacyRider(controller, fisher);
    if (!rider) return;
    const hull = hullOf(controller, isModern ? 'modern' : 'legacy');
    if (!hull || !active(hull.object)) return;
    const coords = positionOf(hull.transform), quat = rotationOf(hull.transform);
    if (!coords || !quat) return;
    const ticket = controller.add(isModern ? modernTicket : legacyTicket).readS32();
    return { model: hull.model, position: coords, rotation: quat, anchor: rider.anchor, stance: rider.stance,
      seated: rider.stance === undefined ? undefined : rider.stance !== 'standing',
      station: ticket >= 0 && ticket <= 5 ? ticket : undefined };
  }

  function findTemplate(model, layout, now) {
    const previous = templates.get(model);
    if (previous && unity.alive(previous.object)) return previous.object;
    if (now < nextTemplateSearch) return null;
    nextTemplateSearch = now + 500;
    if (previous) {
      unity.release(previous.handle);
      templates.delete(model);
    }
    for (const controller of arrayObjects(findAll(layout === 'modern' ? modernType : legacyType), 128)) {
      if (!unity.alive(controller)) continue;
      const hull = hullOf(controller, layout);
      if (hull?.model !== model) continue;
      templates.set(model, { object: hull.object, handle: unity.retain(hull.object) });
      return hull.object;
    }
    return null;
  }

  // Some authored hull surfaces also own a weather script or stencil child.
  // Copy that surface alone so the remote primitive has neither dependency.
  function copySurface(source, target, path) {
    const node = findChild(source, localString(path), 0);
    if (node.isNull()) return false;
    const separator = path.lastIndexOf('/');
    const parent = separator < 0 ? target : findChild(target, localString(path.slice(0, separator)), 0);
    if (parent.isNull()) return false;
    const original = unity.gameObject(node);
    const filter = getComponent(original, meshFilter), renderer = getComponent(original, meshRenderer);
    if (filter.isNull() || renderer.isNull()) return false;
    const mesh = getMesh(filter), materials = getMaterials(renderer);
    if (mesh.isNull() || materials.isNull()) return false;
    const count = materials.add(24).readU64().toNumber();
    if (count < 1 || count > 64) return false;

    const object = newObject(gameObjectClass);
    if (object.isNull()) return false;
    createObject(object, localString(path.slice(separator + 1)));
    const transform = goTransform(object);
    setParent(transform, parent, 0);
    const copyFilter = addComponent(object, meshFilter), copyRenderer = addComponent(object, meshRenderer);
    if (copyFilter.isNull() || copyRenderer.isNull()) return false;
    getLocalPosition(node, position);
    getLocalRotation(node, rotation);
    getLocalScale(node, scale);
    visual.setLocalPose(transform, position, rotation);
    setLocalScale(transform, scale);
    setMesh(copyFilter, mesh);
    setMaterials(copyRenderer, materials, count);
    return true;
  }

  function createDisplay(sample, now) {
    if (!Object.hasOwn(presenceMarineBoatAssets, sample.model)) return null;
    const entry = presenceMarineBoatAssets[sample.model];
    const object = findTemplate(sample.model, entry.controller, now);
    if (!object) return null;
    const display = visual.cloneMeshBranches(object, entry.branches, 'Remote boat', now);
    if (!display) return null;
    if (entry.surfaces?.some(path => !copySurface(goTransform(object), display.transform, path))) {
      visual.dispose(display);
      return null;
    }
    return display;
  }

  function clearSources() {
    for (const template of templates.values()) unity.release(template.handle);
    templates.clear();
    nextTemplateSearch = 0;
  }

  return { sample, createDisplay, clearSources };
}
