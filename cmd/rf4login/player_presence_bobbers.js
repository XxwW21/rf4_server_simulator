/* global Memory, blendPresenceQuaternion, presenceVector, presenceLineDistance */

// Prefab paths from the stock 4.0.25034 Data/bobbers bundle.
const presenceBobberAssets = (() => {
  const assets = new Map();
  const add = (folder, model) => assets.set(model, {
    bundle: 'bobbers',
    asset: 'assets/gfx/bobbers/' + folder + '/' + model + '.prefab',
  });

  for (const [brand, first, last] of [
    ['expressfishing', 25001, 25004],
    ['syberia', 25005, 25023],
    ['simmons', 25149, 25149],
    ['pomor', 25178, 25179],
  ]) {
    for (let id = first; id <= last; id++) add(brand + '/bob_' + id, 'bob_' + id);
  }

  for (const [brand, groups] of [
    ['ataman', [[25195, 25201, 'bob_25195']]],
    ['expressfishing', [[25162, 25163], [25164, 25165], [25166, 25167]]],
    ['pomor', [[25175, 25177], [25186, 25194]]],
    ['rykk', [[25154, 25157], [25158, 25161]]],
    ['silverfish', [
      [25024, 25027], [25028, 25031], [25032, 25034], [25035, 25038],
      [25039, 25041], [25042, 25044], [25045, 25047], [25048, 25050],
      [25051, 25053], [25054, 25056], [25057, 25059], [25060, 25062],
      [25063, 25065], [25066, 25068], [25069, 25071], [25072, 25075],
      [25076, 25079], [25080, 25084], [25085, 25088], [25089, 25092],
      [25093, 25096], [25097, 25099], [25100, 25105], [25106, 25112],
      [25113, 25117], [25118, 25122], [25123, 25127], [25128, 25132],
      [25133, 25136], [25137, 25141], [25142, 25146],
    ]],
    ['simmons', [[25147, 25148], [25150, 25151], [25152, 25153]]],
    ['syberia', [[25169, 25172]]],
  ]) {
    for (const [first, last, folder = 'bob_' + first + '_' + last] of groups) {
      for (let id = first; id <= last; id++) add(brand + '/' + folder, 'bob_' + id);
    }
  }

  for (const [folder, models] of [
    ['expressfishing/float_ny_1', ['float_ny_1', 'float_ny25_1', 'float_ny25_2', 'float_ny25_3']],
    ['hvz/hvz_waggler', ['hvz_waggler_gl', 'hvz_waggler_pl', 'hvz_waggler_yl',
      'waggler_ny25_1', 'waggler_ny25_2', 'waggler_ny25_3']],
    ['simmons/m_float_25180', ['m_float_25180', 'm_float_25181', 'm_float_25182',
      'm_float_25183', 'm_float_25184', 'm_float_25185']],
    ['syberia/bob_25168', ['bob_25168', 'bob_25173', 'bob_25174']],
    ['surv_bob', ['surv_bob']],
  ]) {
    for (const model of models) add(folder, model);
  }
  return assets;
})();

function initializePresenceBobbers(bind, klass, assembly, _core, unity, visual) {
  const scene = name => klass(assembly, 'RF4.Client.FishingScene', name);
  const fisherType = scene('Fisher');
  const setType = scene('FishingSet');
  const floatRigType = scene('RigBobberBase');
  const markerRigType = scene('RigBottomMarker');
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const classOf = bind('object_get_class', 'pointer', ['pointer']);
  const isAssignable = bind('class_is_assignable_from', 'bool', ['pointer', 'pointer']);
  const setPose = visual.engine('Transform::SetPositionAndRotation_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const setScale = visual.engine('Transform::set_localScale_Injected', 'void', ['pointer', 'pointer']);
  const readScale = visual.engine('Transform::get_lossyScale_Injected', 'void', ['pointer', 'pointer']);
  const position = Memory.alloc(12), rotation = Memory.alloc(16), scale = Memory.alloc(12);

  function pointerField(type, name, expected) {
    const field = findField(type, Memory.allocUtf8String(name));
    if (field.isNull() || fieldOffset(field).toNumber() !== expected) throw Error('原版浮漂字段变更');
    return object => object.add(expected).readPointer();
  }

  const heldSet = pointerField(fisherType, 'jfmipmgioae', 224);
  const currentRig = pointerField(setType, 'bgjdabgkbla', 72);
  const floatBobber = pointerField(floatRigType, 'hipfoefjnop', 216);
  const markerBobber = pointerField(markerRigType, 'hipfoefjnop', 216);
  const waterDisplay = pointerField(scene('Bobber'), 'idkimhcmaaa', 384);
  const read = (buffer, size) => Array.from({ length: size }, (_, i) => Math.round(buffer.add(i * 4).readFloat() * 100000) / 100000);
  const validPosition = value => presenceVector(value, 3) && value.every(v => Math.abs(v) <= 100000);
  const validRotation = value => presenceVector(value, 4) && Math.abs(Math.hypot(...value) - 1) <= .019;
  const validScale = value => Number.isFinite(value) && value >= .05 && value <= 8;

  function readPose(transform) {
    if (transform.isNull() || !unity.alive(transform)) return;
    unity.getPosition(transform, position);
    unity.getRotation(transform, rotation);
    const xyz = read(position, 3), quaternion = read(rotation, 4);
    if (validPosition(xyz) && validRotation(quaternion)) return { position: xyz, rotation: quaternion };
  }

  function sample(fisher, gearDetails) {
    const set = heldSet(fisher);
    if (set.isNull() || !isAssignable(setType, classOf(set)) || !unity.alive(set)) return;
    const rig = currentRig(set);
    if (rig.isNull()) return;
    const type = classOf(rig);
    const field = isAssignable(floatRigType, type) ? floatBobber : isAssignable(markerRigType, type) ? markerBobber : null;
    if (!field || !unity.alive(rig)) return;
    const bobber = field(rig);
    if (bobber.isNull() || !unity.alive(bobber)) return;

    // The physical Bobber component is attached to the named model root.
    const object = unity.gameObject(bobber);
    if (object.isNull() || !visual.active(object)) return;
    const model = visual.nameOf(object).replace(/(?:\s*\(Clone\))+$/i, '').toLowerCase();
    if (!presenceBobberAssets.has(model)) return;
    const main = readPose(unity.transform(bobber));
    if (!main) return;
    let render;
    if (gearDetails) {
      // Bobber.LateUpdate positions and scales this display clone using the water surface.
      const transform = waterDisplay(bobber);
      const clone = !transform.isNull() && unity.alive(transform) ? unity.gameObject(transform) : null;
      if (clone && !clone.isNull() && visual.active(clone)) {
        const shown = readPose(transform);
        readScale(transform, scale);
        const factor = read(scale, 3)[0];
        if (shown && validScale(factor) && presenceLineDistance(main.position, shown.position) <= 5) {
          render = { ...shown, scale: factor };
        }
      }
    }
    return { model, ...main, render };
  }

  function dispose(actor) {
    if (actor.bobber?.display) visual.dispose(actor.bobber.display);
    actor.bobber = null;
  }

  function apply(actor, sample, now) {
    const entry = sample && presenceBobberAssets.get(sample.model);
    if (!entry || !validPosition(sample.position) || !validRotation(sample.rotation)) {
      dispose(actor);
      return;
    }
    const render = sample.render;
    const display = render && validPosition(render.position) && validRotation(render.rotation) && validScale(render.scale) ? render : sample;
    const pose = { model: sample.model, position: display.position, rotation: display.rotation, scale: display.scale ?? 1 };
    const state = actor.bobber;
    if (state?.pose.model !== sample.model) {
      dispose(actor);
      actor.bobber = { pose, entry, at: now, duration: 0 };
      return;
    }
    if (pose.position.every((value, i) => value === state.pose.position[i]) &&
        pose.rotation.every((value, i) => value === state.pose.rotation[i]) && pose.scale === state.pose.scale) return;
    state.from = state.shown;
    state.pose = pose;
    state.duration = Math.min(200, Math.max(100, now - state.at));
    state.at = now;
  }

  function frame(actor, now) {
    const state = actor.bobber;
    if (!state) return;
    if (state.display && !unity.alive(state.display.holder)) {
      visual.dispose(state.display);
      state.display = null;
      state.shown = null;
    }
    if (!state.display) {
      const prefab = visual.prefab(state.entry, now);
      if (!prefab) return;
      state.display = visual.cloneDisplay(prefab, null, 'Remote bobber', undefined, now);
      if (!state.display) return;
      // Match the stock wrapper plus its normalized `asset` child.
      for (let i = 0; i < 3; i++) {
        position.add(i * 4).writeFloat(0);
        scale.add(i * 4).writeFloat(1);
      }
      for (let i = 0; i < 4; i++) rotation.add(i * 4).writeFloat(i === 3 ? 1 : 0);
      visual.setLocalPose(state.display.transform, position, rotation);
      setScale(state.display.transform, scale);
      state.display.transform = visual.goTransform(state.display.holder);
    }
    const { pose, from, at, duration } = state;
    const t = duration ? Math.min(1, Math.max(0, (now - at) / duration)) : 1;
    const shown = !from || t >= 1 ? pose : {
      position: pose.position.map((value, i) => from.position[i] + (value - from.position[i]) * t),
      rotation: blendPresenceQuaternion(from.rotation, pose.rotation, t),
      scale: from.scale + (pose.scale - from.scale) * t,
    };
    const revision = unity.worldRevision?.() ?? 0;
    if (shown !== state.shown || state.revision !== revision) {
      const local = unity.localPosition?.(shown.position) ?? shown.position;
      local.forEach((value, i) => position.add(i * 4).writeFloat(value));
      shown.rotation.forEach((value, i) => rotation.add(i * 4).writeFloat(value));
      setPose(state.display.transform, position, rotation);
      for (let i = 0; i < 3; i++) scale.add(i * 4).writeFloat(shown.scale);
      setScale(state.display.transform, scale);
      state.shown = shown;
      state.revision = revision;
    }
    visual.activate(state.display);
  }

  return { sample, apply, frame, dispose };
}
