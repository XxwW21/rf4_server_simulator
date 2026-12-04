/* global Interceptor, NativeCallback, NativeFunction, Memory, Process, ptr, presenceBoatWalkableDeck */

const presenceIdleState = 376969373;
// Full-path state IDs and parameter IDs in the pinned stock pers_m1 controller.
const presenceFishingStates = new Set([
  presenceIdleState, 738318546, 1365720253, 1207365957, 2266520295, 2888564140, 867609385, 1737109693,
  556834799, 3785709517, 1257598250, 441399152, 2148487208, 1915900843, 3670765231, 595286119,
  3424922882, 2814622671, 335481325, 1085311354, 3128035805, 1434486061, 3856985299, 3151019800,
  1316613496, 247079525, 1740338491, 2832111714, 4077908961, 4012226998, 388940192, 3102486500,
  1828742808, 2101082683, 3376610840, 3556448375, 4023234446, 4074069799, 2433271473, 4005376343,
  163995760, 2416514969, 1009763215, 2706674261, 2935711787, 4283024318, 1049702356, 2694763720,
  1461076106, 2993500163, 411242977, 2599564460, 599230736, 2221495344, 4140266817, 551606583,
  3401679215, 4041301269, 3212776769, 2426650043, 2440791985, 594824352, 1101633730, 3264352246,
  4072448498, 3422035060, 1405111482, 2982779204, 41637105, 618885396, 399276128, 2313814950,
  712783843, 138235240, 3754821971, 1350926150, 2600069205, 2970836285, 3535066703, 1120334112,
  3687817370, 1657622470, 2313841306, 2898825228, 4183424636, 573033765, 3134820198, 959417203,
  417266467, 3313034681, 2253711013, 1575810933, 1272438473, 2387190931, 4289225051, 682767804,
]);
const presenceLegsIdle = 2655992850;
const presenceTillerLegs = 127329403;
const presenceTillerUpper = 3313034681;
const presenceWheelLegs = 3805880933;
const presenceWheelUpper = 417266467;
const presenceDriveLegs = 461107039;
const presenceDriveUpper = 2253711013;
const presenceArmIdle = 787236911;
const presenceGroundGaits = new Set([1462203210, 2261216171, 3379399232, 2025144225]);
const presencePrimaryStates = [
  new Set([presenceLegsIdle, ...presenceGroundGaits, presenceWheelLegs, presenceDriveLegs, presenceTillerLegs]),
  presenceFishingStates,
  new Set([presenceArmIdle, 3309266943, 2431187796, 2415478388, 2073141964, 12021983, 3643639509, 2184937722]),
];
const presenceExtraFlags = [3631121226, 2492322545, 3803995338, 1189245682, 4148137787, 2078782559, 96064322];
const presenceAnimatorFloats = [
  2645204317, 3447111687, 1162851305, 265205667, 2984089485, 2199793885, 502694666, 1022366942,
  2932822446, 1936012763, 3265673574, 1730310932, 204783008, 2649258392, 1252062169, 4288964357,
];
const presenceDefaultFloats = [0, 0, .5, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0];
const presenceDefaultWeights = [1, 1, 1, 0];
const presenceDampedFloats = new Set([0, 1, 2, 11, 12, 13]); // Movement, steering and directional inputs.
const presenceBoatPoseParam = 2333658212;
const presenceBoxingParam = 1058144537;

function isPresenceAnimatorState(sample, slot) {
  return !!sample && presencePrimaryStates[slot].has(sample.state) && Number.isFinite(sample.phase) && sample.phase >= 0 && sample.phase <= 1;
}

function isPresenceNativeAnimation(sample) {
  return !!sample && Array.isArray(sample.layers) && sample.layers.length === 3 &&
    !!sample.layers[0] && !!sample.layers[1] && sample.layers.every((state, i) => !state ||
      (isPresenceAnimatorState(state, i) && (!state.next || isPresenceAnimatorState(state.next, i)))) &&
    Array.isArray(sample.floats) && sample.floats.length === presenceAnimatorFloats.length &&
    sample.floats.every(value => Number.isFinite(value) && Math.abs(value) <= 64) &&
    Array.isArray(sample.weights) && sample.weights.length === presenceDefaultWeights.length &&
    sample.weights.every(weight => Number.isFinite(weight) && weight >= 0 && weight <= 1) &&
    Number.isInteger(sample.flags) && sample.flags >= 0 && sample.flags < 128 &&
    [sample.boatPose, sample.boxingAction].every(value => Number.isInteger(value) && value >= -128 && value <= 127);
}

function presenceBoatLegs(layer, stance, walkableDeck) {
  const idle = { state: presenceLegsIdle, phase: 0 };
  const tiller = { state: presenceTillerLegs, phase: 0 };
  const desired = layer?.next || layer;
  if (stance === 'driving') return desired?.state === presenceDriveLegs ? layer : { state: presenceDriveLegs, phase: 0 };
  if (stance === 'wheel') return desired?.state === presenceWheelLegs ? layer : { state: presenceWheelLegs, phase: 0 };
  if (stance === 'seated') return desired?.state === presenceTillerLegs ? layer : tiller;
  if (stance === 'standing' && (desired?.state === presenceTillerLegs || desired?.state === presenceWheelLegs)) return idle;
  if (walkableDeck) return layer || idle;
  if (!layer) return stance === 'standing' ? idle : tiller;
  if (presenceGroundGaits.has(layer.state)) {
    return layer.next && !presenceGroundGaits.has(layer.next.state) ? layer.next : idle;
  }
  if (presenceGroundGaits.has(layer.next?.state)) return { state: layer.state, phase: layer.phase };
  return layer;
}

function presenceBoatUpper(sample, native, aboard, stance) {
  const upper = native?.layers[1] || sample;
  if (!aboard || sample?.parameters?.flags & 1) return upper;
  const desired = upper?.next || upper;
  if (stance === 'driving') return desired?.state === presenceDriveUpper ? upper : { state: presenceDriveUpper, phase: 0 };
  if (stance === 'wheel') return desired?.state === presenceWheelUpper ? upper : { state: presenceWheelUpper, phase: 0 };
  if (stance === 'seated' || !native && !stance) {
    return desired?.state === presenceTillerUpper ? upper : { state: presenceTillerUpper, phase: 0 };
  }
  if (stance === 'standing' && (desired?.state === presenceTillerUpper || desired?.state === presenceWheelUpper)) return null;
  return upper;
}

// Animator parameters that keep held and cast poses from taking their empty
// hand transitions. Transient triggers still come from the sampled state.
const presenceAnimationFlags = [
  1087825229, 3540700852, 1229178536, 3972953066, 3508255312, // Held, cast, prepare, throw, baitcast.
  1325092127, 1560407436, 1325633850, 2093771941, // Telescopic, ready, left hand, change item.
];
const presenceAnimationInts = {
  itemType: 1156453330,
  source: 3648195260,
  destination: 1079405928,
  throwMode: 1928476957,
};
const presenceEmptyParameters = { flags: 0, itemType: 0, source: 0, destination: 0, throwMode: 0 };

function initializePresenceAnimation(bind, klass, assembly, animationImage, unity) {
  const animator = klass(animationImage, 'UnityEngine', 'Animator');
  const stateSync = klass(assembly, 'RF4.Client.FishingScene', 'FisherAnimatorStateSync');
  const classType = bind('class_get_type', 'pointer', ['pointer']);
  const typeObject = bind('type_get_object', 'pointer', ['pointer']);
  const stringNew = bind('string_new', 'pointer', ['pointer']);
  const classMethods = bind('class_get_methods', 'pointer', ['pointer', 'pointer']);
  const methodName = bind('method_get_name', 'pointer', ['pointer']);
  const paramCount = bind('method_get_param_count', 'uint', ['pointer']);
  const resolveICall = bind('resolve_icall', 'pointer', ['pointer']);
  const animatorType = typeObject(classType(animator));
  if (animatorType.isNull()) throw Error('Animator type is unavailable');

  // The pinned UnityPlayer provides these calls even when IL2CPP stripped the
  // managed wrapper. All animation calls here use the receiver's Animator.
  function engine(name, ret, args) {
    const address = resolveICall(Memory.allocUtf8String('UnityEngine.' + name));
    if (address.isNull()) throw Error('Unity method is unavailable: ' + name);
    return new NativeFunction(address, ret, args);
  }

  const getComponent = engine('GameObject::GetComponent', 'pointer', ['pointer', 'pointer']);
  const getChildComponent = engine('GameObject::GetComponentInChildren', 'pointer', ['pointer', 'pointer', 'bool']);
  const getLayer = engine('Animator::GetLayerIndex', 'int', ['pointer', 'pointer']);
  const hasState = engine('Animator::HasState', 'bool', ['pointer', 'int', 'int']);
  const setFireEvents = engine('Animator::set_fireEvents', 'void', ['pointer', 'bool']);
  const stateInfo = engine('Animator::GetAnimatorStateInfo', 'void', ['pointer', 'int', 'int', 'pointer']);
  const inTransition = engine('Animator::IsInTransition', 'bool', ['pointer', 'int']);
  const crossFade = engine('Animator::CrossFade', 'void', ['pointer', 'int', 'float', 'int', 'float', 'float']);
  const getBool = engine('Animator::GetBoolID', 'bool', ['pointer', 'int']);
  const setBool = engine('Animator::SetBoolID', 'void', ['pointer', 'int', 'bool']);
  const getInt = engine('Animator::GetIntegerID', 'int', ['pointer', 'int']);
  const setInt = engine('Animator::SetIntegerID', 'void', ['pointer', 'int', 'int']);
  const getFloat = engine('Animator::GetFloatID', 'float', ['pointer', 'int']);
  const setFloat = engine('Animator::SetFloatID', 'void', ['pointer', 'int', 'float']);
  const dampFloat = engine('Animator::SetFloatIDDamp', 'void', ['pointer', 'int', 'float', 'float', 'float']);
  const getWeight = engine('Animator::GetLayerWeight', 'float', ['pointer', 'int']);
  const setWeight = engine('Animator::SetLayerWeight', 'void', ['pointer', 'int', 'float']);
  const layerNames = ['Legs', 'UpperBody', 'UpperBodyOverride', 'LeftArm', 'RightArm'].map(name => Memory.allocUtf8String(name));
  // The two synchronized layers follow the native machines of UpperBody and LeftArm.
  const primaryIndices = [0, 1, 3];
  const infoBuffer = Memory.alloc(64);

  function methods(type) {
    const cursor = Memory.alloc(Process.pointerSize);
    cursor.writePointer(ptr(0));
    const result = [];
    for (let info = classMethods(type, cursor); !info.isNull(); info = classMethods(type, cursor)) {
      result.push({ info, name: methodName(info).readCString(), argc: paramCount(info) });
    }
    return result;
  }

  const displayAnimators = new Set();
  const retiring = new Map();
  let source, sourceAnimator;

  function bindAnimator(owner) {
    const gameObject = unity.gameObject(owner);
    if (gameObject.isNull()) return null;
    let object = getComponent(gameObject, animatorType);
    if (object.isNull()) object = getChildComponent(gameObject, animatorType, 0);
    if (object.isNull()) return null;
    const layers = layerNames.map(name => getLayer(object, stringNew(name)));
    if (layers[1] !== 1 || !hasState(object, layers[1], presenceIdleState)) return null;
    return { object, full: layers.every((layer, i) => layer === i), requested: [] };
  }

  function readState(binding, slot, next = false) {
    // AnimatorStateInfo in Unity 2022.3: full-path hash, normalized time and loop.
    infoBuffer.add(8).writeU32(0);
    stateInfo(binding.object, primaryIndices[slot], next ? 1 : 0, infoBuffer);
    const state = infoBuffer.add(8).readU32();
    const time = infoBuffer.add(12).readFloat();
    if (!presencePrimaryStates[slot].has(state) || !Number.isFinite(time)) return null;
    const loop = infoBuffer.add(32).readS32() !== 0;
    const phase = loop ? time - Math.floor(time) : Math.max(0, Math.min(time, 1));
    return { state, phase: Math.round(phase * 1000) / 1000, loop };
  }

  const boundedInt = value => value >= -128 && value <= 127 ? value : 0;

  function readParameters(object) {
    const parameters = { flags: 0 };
    for (const [i, hash] of presenceAnimationFlags.entries()) {
      if (getBool(object, hash | 0)) parameters.flags |= 1 << i;
    }
    for (const [name, hash] of Object.entries(presenceAnimationInts)) {
      parameters[name] = boundedInt(getInt(object, hash | 0));
    }
    return parameters;
  }

  function applyParameters(binding, next) {
    const previous = binding.parameters;
    const changed = previous ? previous.flags ^ next.flags : (1 << presenceAnimationFlags.length) - 1;
    for (const [i, hash] of presenceAnimationFlags.entries()) {
      if (changed & (1 << i)) setBool(binding.object, hash | 0, (next.flags >> i) & 1);
    }
    for (const [name, hash] of Object.entries(presenceAnimationInts)) {
      if (!previous || next[name] !== previous[name]) setInt(binding.object, hash | 0, next[name]);
    }
    binding.parameters = next;
  }

  function sampleLayer(binding, slot, current = readState(binding, slot)) {
    if (!current) return null;
    const result = { state: current.state, phase: current.phase };
    if (inTransition(binding.object, primaryIndices[slot])) {
      const upcoming = readState(binding, slot, true);
      if (upcoming && upcoming.state !== current.state) result.next = { state: upcoming.state, phase: upcoming.phase };
    }
    return result;
  }

  function sampleNative(binding, upper) {
    const layers = [sampleLayer(binding, 0), sampleLayer(binding, 1, upper), sampleLayer(binding, 2)];
    if (!layers[0]) return;
    const flags = presenceExtraFlags.reduce((bits, hash, i) => bits | ((getBool(binding.object, hash | 0) ? 1 : 0) << i), 0);
    const floats = presenceAnimatorFloats.map((hash, i) => {
      const value = getFloat(binding.object, hash | 0);
      return Number.isFinite(value) ? Math.round(Math.max(-64, Math.min(64, value)) * 1000) / 1000 : presenceDefaultFloats[i];
    });
    const weights = presenceDefaultWeights.map((fallback, i) => {
      const value = getWeight(binding.object, i + 1);
      return Number.isFinite(value) ? Math.round(Math.max(0, Math.min(1, value)) * 1000) / 1000 : fallback;
    });
    return { layers, floats, weights, flags,
      boatPose: boundedInt(getInt(binding.object, presenceBoatPoseParam | 0)),
      boxingAction: boundedInt(getInt(binding.object, presenceBoxingParam | 0)) };
  }

  function applyControls(binding, native, aboard, stance, walkableDeck, walkSpeed, now) {
    if (!native && !aboard && !binding.controls) return;
    const floats = native?.floats || presenceDefaultFloats;
    const weights = native?.weights || presenceDefaultWeights;
    const flags = (native?.flags || 0) | (aboard ? 1 : 0);
    // The replica's pers_m1 controller uses 1 for wheel. A local cabin place may use 4.
    const boatPose = stance === 'driving' ? 2 : stance === 'wheel' ? 1 : stance === 'seated' ? 3 : stance === 'standing' ? 0 : native?.boatPose ?? (aboard ? 3 : 0);
    const boxingAction = native?.boxingAction ?? -1;
    // A fixed seat stays still through hull movement. A deck rider can walk
    // relative to the hull. The outer renderer handles movement without native data.
    let moveSpeed = aboard ? 0 : floats[0];
    if (walkableDeck) moveSpeed = native ? (floats[0] > .02 ? floats[0] : walkSpeed) : undefined;
    const previous = binding.controls;
    const dt = Math.min(.3, Math.max(.032, (now - (previous?.at ?? now)) / 1000));

    for (const [i, hash] of presenceExtraFlags.entries()) {
      if (!previous || (previous.flags ^ flags) & (1 << i)) setBool(binding.object, hash | 0, (flags >> i) & 1);
    }
    if (!previous || previous.boatPose !== boatPose) setInt(binding.object, presenceBoatPoseParam | 0, boatPose);
    if (!previous || previous.boxingAction !== boxingAction) setInt(binding.object, presenceBoxingParam | 0, boxingAction);
    for (const [i, weight] of weights.entries()) {
      if (!previous || previous.weights[i] !== weight) setWeight(binding.object, i + 1, weight);
    }
    for (const [i, hash] of presenceAnimatorFloats.entries()) {
      const value = i === 0 ? moveSpeed : floats[i];
      if (value === undefined) continue;
      const previousValue = i === 0 ? previous?.moveSpeed : previous?.floats[i];
      if (native && previous && presenceDampedFloats.has(i) && !(i === 0 && value === 0)) {
        if (Math.abs(getFloat(binding.object, hash | 0) - value) > .02) dampFloat(binding.object, hash | 0, value, .085, dt);
      } else if (previousValue !== value) {
        setFloat(binding.object, hash | 0, value);
      }
    }
    binding.controls = native || aboard ? { floats, weights, flags, boatPose, boxingAction, moveSpeed, at: now } : null;
  }

  function driveLayer(binding, slot, sample, now) {
    if (!sample) return;
    const desired = sample.next || sample;
    const layer = primaryIndices[slot];
    if (inTransition(binding.object, layer) && readState(binding, slot, true)?.state === desired.state) return;
    const current = readState(binding, slot);
    const wanted = binding.requested[slot];
    if (wanted?.state === desired.state && now - wanted.at < 260) return;
    if (current?.state === desired.state) {
      const drift = Math.abs(current.phase - desired.phase);
      if (drift <= .23 || current.loop && 1 - drift <= .23) return;
    }
    if (hasState(binding.object, layer, desired.state | 0)) {
      crossFade(binding.object, desired.state | 0, .10, layer, desired.phase, 0);
      binding.requested[slot] = { state: desired.state, at: now };
    }
  }

  const callbacks = methods(stateSync).filter(m => /^OnState(?:MachineEnter|MachineExit|Enter|Exit|Update|Move|IK)$/.test(m.name));
  if (!callbacks.some(m => m.name === 'OnStateEnter' && m.argc === 3)) throw Error('Fishing animation callback is unavailable');
  const installed = [];
  try {
    for (const callback of callbacks) {
      const target = callback.info.readPointer();
      const machine = callback.name.startsWith('OnStateMachine');
      if (target.isNull() || callback.argc !== (machine ? 2 : 3)) throw Error('Unexpected fishing animation callback');
      const opcode = target.readU8();
      // The stock build shares both RET encodings across empty overrides.
      if (opcode === 0xc3 || (opcode === 0xc2 && target.add(1).readU16() === 0)) continue;
      if (installed.some(entry => entry.target.equals(target) && entry.machine === machine)) continue;
      // MS x64 passes AnimatorStateInfo by reference. Preserve the original ABI
      // and only suppress gameplay callbacks for our remote renderers.
      const signature = machine ? ['pointer', 'pointer', 'int', 'pointer'] : ['pointer', 'pointer', 'pointer', 'int', 'pointer'];
      const original = new NativeFunction(target, 'void', signature);
      Interceptor.replace(target, new NativeCallback((...args) => {
        if (!displayAnimators.has(args[1].toString())) original(...args);
      }, 'void', signature));
      installed.push({ target, machine });
    }
  } catch (error) {
    for (const { target } of installed) Interceptor.revert(target);
    throw error;
  }

  return {
    sample(owner, includeNative) {
      if (!source || !source.equals(owner) || !sourceAnimator || !unity.alive(sourceAnimator.object)) {
        source = owner;
        sourceAnimator = bindAnimator(owner);
      }
      const current = sourceAnimator && readState(sourceAnimator, 1);
      if (!current) return;
      return {
        animation: { state: current.state, phase: current.phase, parameters: readParameters(sourceAnimator.object) },
        nativeAnimation: includeNative && sourceAnimator.full ? sampleNative(sourceAnimator, current) : undefined,
      };
    },

    apply(actor, sample, nativeSample, aboard, now) {
      if (sample && !isPresenceAnimatorState(sample, 1)) sample = null;
      if (!sample && !aboard && !actor.animation) return false;
      if (!actor.animation) {
        const binding = bindAnimator(actor.object);
        if (!binding) return false;
        binding.handle = unity.retain(binding.object);
        displayAnimators.add(binding.object.toString());
        actor.animation = binding;
        setFireEvents(binding.object, 0);
      }
      const binding = actor.animation;
      if (!sample && !aboard && !binding.active) return false;
      const native = sample && binding.full && isPresenceNativeAnimation(nativeSample) ? nativeSample : null;
      const active = !!sample || aboard;
      const stance = actor.boatStance;
      const walkableDeck = presenceBoatWalkableDeck(actor.boat, stance);
      const walkSpeed = walkableDeck ? actor.motion?.speed || 0 : 0;
      const resetLayers = binding.controls && !native && !aboard;
      binding.active = active;
      applyParameters(binding, sample?.parameters || presenceEmptyParameters);
      if (binding.full) {
        applyControls(binding, native, aboard, stance, walkableDeck, walkSpeed, now);
        const lower = native?.layers[0];
        const arm = native?.layers[2];
        const useDeckGait = walkableDeck && (presenceGroundGaits.has(lower?.state) || presenceGroundGaits.has(lower?.next?.state));
        const deckWalkFallback = walkableDeck && (!lower || walkSpeed > .02 && !useDeckGait);
        if (!deckWalkFallback && (lower || aboard || resetLayers)) {
          driveLayer(binding, 0, aboard ? presenceBoatLegs(lower, stance, walkableDeck) : lower || { state: presenceLegsIdle, phase: 0 }, now);
        }
        if (arm || resetLayers) driveLayer(binding, 2, arm || { state: presenceArmIdle, phase: 0 }, now);
      }
      const upper = presenceBoatUpper(sample, native, aboard, stance);
      driveLayer(binding, 1, upper || { state: presenceIdleState, phase: 0 }, now);
      return !!native;
    },

    retire(actor) {
      if (actor.animation) retiring.set(actor.animation.object.toString(), actor.animation);
    },

    reap() {
      // Unity destroys the GameObject at the end of the frame. Keep suppressing
      // callbacks until the native Animator is actually gone.
      for (const [key, binding] of retiring) {
        if (unity.alive(binding.object)) continue;
        displayAnimators.delete(key);
        retiring.delete(key);
        unity.release(binding.handle);
      }
    },
  };
}
