/* global simplifyPresenceLine, presenceLegacyLineLimit, Process, Interceptor, NativeFunction, Socket, Memory, ptr, initializePresenceAnimation, initializePresenceRods, initializePresenceVisuals, initializePresenceObjects, initializePresencePlacedRods, initializePresenceNameplates, initializePresenceMarineBoats, initializePresenceLandVehicles, initializePresenceFishing, initializePresenceTools, initializePresenceReels, initializePresenceBobbers, updatePresenceMotion, presenceMotionPose, presenceYaw, presenceBoatLocalPose, presenceBoatWorldPose, presenceRentalBoatStance, presenceMapPose */

function createPresenceDiagnostic(settings) {
  const lastReported = new Map();
  return (stage, detail) => {
    const now = Date.now();
    if (now - (lastReported.get(stage) ?? -Infinity) < 15000) return;
    lastReported.set(stage, now);
    const message = stage + '：' + String(detail).slice(0, 800);
    const wire = JSON.stringify({ key: settings.key, presenceDiagnostic: message })
      .replace(/[\u007f-\uffff]/g, char => '\\u' + char.charCodeAt(0).toString(16).padStart(4, '0')) + '\n';
    void Socket.connect({ host: '127.0.0.1', port: settings.port }).then(async conn => {
      try {
        await conn.output.writeAll(Uint8Array.from(wire, char => char.charCodeAt(0)).buffer);
      } finally {
        await conn.close();
      }
    }).catch(() => console.error(message));
  };
}

// GameAssembly 4.0.25034, checked by the launcher before enabling this module.
function installPlayerPresence(settings, report) {
  const game = Process.getModuleByName('GameAssembly.dll');
  const user32 = Process.getModuleByName('user32.dll');
  const bind = (name, ret, args) => new NativeFunction(game.getExportByName('il2cpp_' + name), ret, args);
  const domain = bind('domain_get', 'pointer', []);
  const assemblies = bind('domain_get_assemblies', 'pointer', ['pointer', 'pointer']);
  const assemblyImage = bind('assembly_get_image', 'pointer', ['pointer']);
  const imageName = bind('image_get_name', 'pointer', ['pointer']);
  const findClass = bind('class_from_name', 'pointer', ['pointer', 'pointer', 'pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const newObject = bind('object_new', 'pointer', ['pointer']);
  const newHandle = bind('gchandle_new', 'uint', ['pointer', 'bool']);
  // Frida's native bool uses an integer at the JavaScript boundary.
  const retain = object => newHandle(object, 0);
  const release = bind('gchandle_free', 'void', ['uint']);

  let unity, local, lastFetch = 0, mainThread, pending, polling = false, rendering = false;
  let animationAllowed = false, nativeAnimationAllowed = false, animationInitialized = false, animationSamplingFailed = false;
  let rodAllowed = false, rodInitialized = false, rodSamplingFailed = false, heldModel;
  let toolsAllowed = false, handGearAllowed = false, landingGripAllowed = false, rentalGaffAllowed = false;
  let groundbaitBallAllowed = false, lureBranchesAllowed = false, lureBranchSlots;
  let toolsInitialized = false, toolSamplingFailed = false;
  let tackleAllowed = false, tackleInitialized = false, terminalAllowed = false, terminalInitialized = false;
  let gearDetails = false, groundRestAllowed = false, placedReelAllowed = false, placedLineAllowed = false;
  let rackHeightAllowed = false;
  let placedRodsInitialized = false, placedRodsFailed = false;
  let vehicleAllowed = false, vehiclesInitialized = false;
  let nameplatesInitialized = false;
  let mapMarkersAllowed = false, mapMarkersFailed = false, nextMapRequest = 0, markerScene;
  const emptyMapMarkers = [];
  let mapMarkers = emptyMapMarkers;
  let objectsAllowed = false, objectsInitialized = false, objectSamplingFailed = false, objectRenderingFailed = false;
  let fishingAllowed = false, bottomLeaderAllowed = false, fishingInitialized = false, fishingSamplingFailed = false, activeFight = false;
  let fishTarget, fishingRodInput = false;
  let aboard = false, detailedFishingLines = false;
  let nextSampleAt = 0, nextRenderAt = 0, lastSent, neighbors = false, remoteScene, sceneGeneration = 0;
  let nextTimingLog = 0;
  const samplingRetry = { after: 0, failures: 0 };
  const renderingRetry = { after: 0, failures: 0 };
  const syncRetry = { after: 0, failures: 0 };
  const actors = new Map();
  const actorRetryAt = new Map();
  const tackleParts = [
    ['reels', 'reel', '渔轮', initializePresenceReels],
    ['bobbers', 'bobber', '浮子', initializePresenceBobbers],
    ['terminal', 'terminal', '钓组末端', initializePresenceTerminalTackle],
  ];
  const position = Memory.alloc(12);
  const rotation = Memory.alloc(16);
  const responseBytes = new Uint8Array(128 * 1024);
  const utf8Decoder = typeof TextDecoder === 'function' ? new TextDecoder() : null;
  const escapedBytes = utf8Decoder ? null : Array.from({ length: 256 }, (_, n) => '%' + n.toString(16).padStart(2, '0'));

  function retry(state, stage, reason, firstDelay = 500) {
    const delay = Math.min(Math.max(8000, firstDelay), firstDelay * 2 ** Math.min(state.failures, 4));
    state.failures++;
    state.after = Date.now() + delay;
    report(stage + '失败', delay + ' ms 后重试，' + (reason?.stack ?? reason));
  }

  function recovered(state, stage) {
    if (!state.failures) return;
    report(stage + '恢复', '连续失败 ' + state.failures + ' 次后恢复');
    state.failures = state.after = 0;
  }

  function initialize() {
    const count = Memory.alloc(8);
    const list = assemblies(domain(), count);
    let assembly = ptr(0), core = ptr(0), animationImage = ptr(0);
    for (let i = 0; i < count.readU64().toNumber(); i++) {
      const image = assemblyImage(list.add(i * Process.pointerSize).readPointer());
      const name = imageName(image).readCString();
      if (name === 'Assembly-CSharp.dll') assembly = image;
      if (name === 'UnityEngine.CoreModule.dll') core = image;
      if (name === 'UnityEngine.AnimationModule.dll') animationImage = image;
    }
    if (assembly.isNull() || core.isNull()) throw Error('角色程序集未加载');
    const klass = (image, ns, name) => {
      const result = findClass(image, Memory.allocUtf8String(ns), Memory.allocUtf8String(name));
      if (result.isNull()) throw Error('缺少角色类 ' + name);
      return result;
    };
    const methodInfo = (type, name, argc) => {
      const info = findMethod(type, Memory.allocUtf8String(name), argc);
      if (info.isNull() || info.readPointer().isNull()) throw Error('缺少角色方法 ' + name);
      return info;
    };
    const method = (type, name, argc, ret, args) => {
      const info = methodInfo(type, name, argc);
      const fn = new NativeFunction(info.readPointer(), ret, [...args, 'pointer']);
      return (...values) => fn(...values, info);
    };
    const teammate = klass(assembly, 'RF4.Client.FishingScene', 'TeamMate');
    const fisherClass = klass(assembly, 'RF4.Client.FishingScene', 'Fisher');
    const getField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
    const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
    const bodyHeading = getField(fisherClass, Memory.allocUtf8String('hhhbigefpno'));
    if (bodyHeading.isNull() || fieldOffset(bodyHeading).toNumber() !== 0x98) {
      throw Error('角色朝向字段与客户端基线不匹配');
    }
    const poseClass = klass(assembly, '', 'iakjglgpndm');
    const component = klass(core, 'UnityEngine', 'Component');
    const transform = klass(core, 'UnityEngine', 'Transform');
    const object = klass(core, 'UnityEngine', 'Object');
    const renderer = klass(core, 'UnityEngine', 'SkinnedMeshRenderer');
    const classType = bind('class_get_type', 'pointer', ['pointer']);
    const typeObject = bind('type_get_object', 'pointer', ['pointer']);
    const resolveICall = bind('resolve_icall', 'pointer', ['pointer']);
    const rendererType = typeObject(classType(renderer));
    const engine = (name, ret, args) => {
      const address = resolveICall(Memory.allocUtf8String('UnityEngine.' + name));
      if (address.isNull()) throw Error('缺少场景方法 ' + name);
      return new NativeFunction(address, ret, args);
    };
    const components = engine('GameObject::GetComponentsInternal', 'pointer', ['pointer', 'pointer', 'bool', 'bool', 'bool', 'bool', 'pointer']);
    const isActive = engine('GameObject::get_activeInHierarchy', 'bool', ['pointer']);
    const showRenderer = engine('Renderer::set_enabled', 'void', ['pointer', 'bool']);
    const enableMovement = engine('Behaviour::set_enabled', 'void', ['pointer', 'bool']);
    const enableCollision = engine('Collider::set_enabled', 'void', ['pointer', 'bool']);
    // TeamMate.Update in the pinned build uses this native Animator speed setter.
    const setMoveSpeed = new NativeFunction(game.base.add(0xb79d70), 'void', ['pointer', 'float', 'pointer']);
    const gameObjectType = typeObject(classType(klass(core, 'UnityEngine', 'GameObject')));
    const createTeammate = initializePresenceTeammateFactory(bind, teammate, methodInfo, engine, gameObjectType, retain);
    const objectScene = engine('GameObject::get_scene_Injected', 'void', ['pointer', 'pointer']);
    const activeScene = engine('SceneManagement.SceneManager::GetActiveScene_Injected', 'void', ['pointer']);
    const sceneCount = engine('SceneManagement.SceneManager::get_sceneCount', 'int', []);
    const sceneAt = engine('SceneManagement.SceneManager::GetSceneAt_Injected', 'void', ['int', 'pointer']);
    const sceneName = engine('SceneManagement.Scene::GetNameInternal', 'pointer', ['int']);
    const sceneHandle = Memory.alloc(4);
    const sceneNames = new Map();
    function readScene() {
      const handle = sceneHandle.readS32();
      if (!sceneNames.has(handle)) {
        const name = handle ? sceneName(handle) : ptr(0);
        const level = name.isNull() ? '' : name.add(20).readUtf16String(name.add(16).readS32());
        if (sceneNames.size >= 4) sceneNames.delete(sceneNames.keys().next().value);
        sceneNames.set(handle, { level, handle });
      }
      return sceneNames.get(handle);
    }
    const isPersistent = level => level === 'DontDestroyOnLoad' || level === 'root_scene' || !level;
    const isWaterway = level => level === 'level_ban' ||
      (/^level_\d{3}_[a-z0-9_]+$/.test(level) && !level.startsWith('level_000_') && !level.endsWith('_house'));
    const api = {
      ...initializePresenceWorld(bind, klass, assembly),
      sceneOf(fisher) {
        const go = api.gameObject(fisher);
        if (go.isNull()) return null;
        objectScene(go, sceneHandle);
        let scene = readScene();
        if (isPersistent(scene.level)) {
          activeScene(sceneHandle);
          scene = readScene();
        }
        if (isWaterway(scene.level)) return scene;
        if (!isPersistent(scene.level)) return null;
        // Some maps can be loaded additively under the persistent root. Wait
        // during transitions if the loaded waterway is ambiguous.
        let waterway = null;
        const count = sceneCount();
        for (let i = 0; i < count; i++) {
          sceneAt(i, sceneHandle);
          const loaded = readScene();
          if (!isWaterway(loaded.level)) continue;
          if (waterway) return null;
          waterway = loaded;
        }
        return waterway;
      },
      create: createTeammate,
      show(actor) {
        // TeamMate creates the stock meshes with rendering disabled. Keep
        // inactive outfit variants hidden while enabling the selected outfit.
        const meshes = components(api.gameObject(actor), rendererType, 0, 1, 1, 0, ptr(0));
        const count = meshes.isNull() ? 0 : meshes.add(24).readU64().toNumber();
        for (let i = 0; i < Math.min(count, 128); i++) {
          const mesh = meshes.add(32 + i * 8).readPointer();
          if (!mesh.isNull() && isActive(api.gameObject(mesh))) showRenderer(mesh, 1);
        }
      },
      setDisplayOnly(actor) {
        // The stock Update applies gravity and CharacterController.Move even
        // while each network sample sets the transform directly. Give replica
        // transforms one owner and keep their Animator running independently.
        enableMovement(actor, 0);
        const controller = actor.add(0x38).readPointer();
        if (!controller.isNull()) enableCollision(controller, 0);
      },
      moveSpeed(actor, speed) {
        const locomotion = actor.add(0x30).readPointer();
        if (!locomotion.isNull()) setMoveSpeed(locomotion, speed, ptr(0));
      },
      apply: method(teammate, 'fcbakigmfec', 1, 'void', ['pointer', 'pointer']),
      transform: method(component, 'get_transform', 0, 'pointer', ['pointer']),
      heading(fisher, fallback) {
        // Fisher's native pose getter reads the body-facing transform, which
        // can rotate independently of the first-person component.
        const body = fisher.add(0x98).readPointer();
        return body.isNull() || !api.alive(body) ? fallback : body;
      },
      gameObject: method(component, 'get_gameObject', 0, 'pointer', ['pointer']),
      alive: method(object, 'op_Implicit', 1, 'bool', ['pointer']),
      destroy: method(object, 'Destroy', 1, 'void', ['pointer']),
      getPosition: method(transform, 'get_position_Injected', 1, 'void', ['pointer', 'pointer']),
      getRotation: method(transform, 'get_rotation_Injected', 1, 'void', ['pointer', 'pointer']),
      retain,
      release,
    };
    api.pose = newObject(poseClass);
    if (api.pose.isNull()) throw Error('无法创建角色姿态对象');
    method(poseClass, '.ctor', 0, 'void', ['pointer'])(api.pose);
    api.poseHandle = retain(api.pose);
    if (!animationImage.isNull()) {
      api.initializeAnimation = () => initializePresenceAnimation(bind, klass, assembly, animationImage, api);
    }
    if (settings.gameData) {
      const visuals = () => {
        if (!api.visuals) api.visuals = initializePresenceVisuals(bind, klass, core, api, settings.gameData);
        return api.visuals;
      };
      api.initializeRods = () => initializePresenceRods(bind, klass, assembly, core, api, visuals());
      api.initializeTools = () => initializePresenceTools(bind, klass, assembly, api, visuals());
      api.initializeTacklePart = initializePart => initializePart(bind, klass, assembly, core, api, visuals());
      api.initializeObjects = () => initializePresenceObjects(bind, klass, assembly, api, visuals());
      api.initializeVehicles = initializer => initializer(bind, klass, assembly, core, api, visuals());
      api.initializePlacedRods = () => initializePresencePlacedRods(bind, klass, assembly, api, visuals());
      api.initializeGroundStakes = () => initializePresenceGroundStakes(klass, core, api, visuals());
      if (!animationImage.isNull()) {
        api.initializeFishing = () => initializePresenceFishing(bind, klass, assembly, core, animationImage, api, visuals());
      }
      let getNicknameFont;
      const nicknameFont = () => {
        getNicknameFont ??= initializePresenceNicknameFont(bind, klass, api, visuals());
        return getNicknameFont();
      };
      api.initializeNameplates = () => initializePresenceNameplates(bind, klass, assembly, core, api, visuals(), nicknameFont);
      api.initializeMapMarkers = () => initializePresenceMapMarkers(bind, klass, assembly, core, api, visuals(), nicknameFont);
    }
    unity = api;
  }

  function disposeActor(uid, actor) {
    actors.delete(uid);
    try {
      try {
        for (const module of ['nameplates', 'fishing', 'reels', 'bobbers', 'terminal', 'rods', 'tools']) {
          unity[module]?.dispose(actor);
        }
      } finally {
        if (unity.alive(actor.object)) unity.destroy(unity.gameObject(actor.object));
        unity.animation?.retire(actor);
      }
    } catch (error) {
      report('清理角色失败', error.message);
    } finally {
      release(actor.handle);
    }
  }

  function draw(peers, now, objects = []) {
    if (peers.length && !nameplatesInitialized && unity.initializeNameplates) {
      nameplatesInitialized = true;
      try {
        unity.nameplates = unity.initializeNameplates();
      } catch (error) {
        console.error('同图昵称不可用: ' + error.message);
      }
    }
    const seen = new Set();
    const boats = new Map(objects.filter(object => object.kind === 'boat' || object.kind === 'vehicle').map(object => [object.ownerUid, object]));
    let createdActor = false;
    for (const peer of peers) {
      if (!Number.isInteger(peer.uid) || ![peer.x, peer.y, peer.z, peer.yaw].every(Number.isFinite)) continue;
      seen.add(peer.uid);
      let actor = actors.get(peer.uid);
      if (actor && !unity.alive(actor.object)) {
        disposeActor(peer.uid, actor);
        actor = null;
      }
      if (!actor) {
        if (createdActor || now < (actorRetryAt.get(peer.uid) ?? 0)) continue;
        createdActor = true;
        try {
          const object = unity.create(local?.level);
          if (object.isNull()) throw Error('原生角色对象为空');
          actor = { object, handle: retain(object), at: now };
          unity.setDisplayOnly(object);
          unity.show(object);
          actors.set(peer.uid, actor);
          actorRetryAt.delete(peer.uid);
        } catch (error) {
          if (actor) disposeActor(peer.uid, actor);
          actorRetryAt.set(peer.uid, now + 2000);
          report('创建角色失败', '2000 ms 后重试，' + (error.stack ?? error.message));
          continue;
        }
      }

      const boat = boats.get(peer.uid);
      if (boat?.id !== actor.boat?.id) actor.motion = null;
      actor.boat = boat;
      actor.owner = peer.uid;
      actor.nickname = peer.name;
      const pose = boat ? presenceBoatLocalPose(peer, boat) : peer;
      actor.boatStance = peer.vehicleStance || (boat?.kind === 'boat' ? presenceRentalBoatStance(pose, boat.model) : null);
      updatePresenceMotion(actor, pose, now);
      actor.aboard = peer.aboard === true || !!boat;
      actor.nativeMotion = false;
      if (unity.animation && !actor.animationFailed) {
        try {
          actor.nativeMotion = unity.animation.apply(actor, peer.animation, peer.nativeAnimation, actor.aboard, now);
        } catch (error) {
          actor.animationFailed = true;
          console.error('同图角色动作显示失败: ' + error.message);
        }
      }
      if (unity.rods && !actor.rodFailed) {
        try {
          unity.rods.apply(actor, peer.rod, peer.animation, now);
        } catch (error) {
          actor.rodFailed = true;
          unity.rods.dispose(actor);
          console.error('同图鱼竿显示失败: ' + error.message);
        }
      }
      if (unity.fishing && !actor.fishingFailed) unity.fishing.apply(actor, peer.fishing, now);
      for (const [module, part, label] of tackleParts) {
        if (!unity[module] || actor[module + 'Failed']) continue;
        try {
          unity[module].apply(actor, peer.tackle?.[part], now);
        } catch (error) {
          actor[module + 'Failed'] = true;
          unity[module].dispose(actor);
          console.error('同图' + label + '显示失败: ' + error.message);
        }
      }
      if (unity.tools && !actor.toolFailed) {
        try {
          unity.tools.apply(actor, peer.tool);
        } catch (error) {
          actor.toolFailed = true;
          unity.tools.dispose(actor);
          console.error('同图手持工具显示失败: ' + error.message);
        }
      }
      actor.at = now;
    }
    for (const [uid, actor] of actors) {
      if (seen.has(uid)) continue;
      disposeActor(uid, actor);
    }
    for (const uid of actorRetryAt.keys()) if (!seen.has(uid)) actorRetryAt.delete(uid);
  }

  function displayMotion(now) {
    for (const actor of actors.values()) {
      let next = presenceMotionPose(actor.motion, now);
      if (actor.boat) {
        const boat = unity.objects?.boatPose(actor.owner, actor.boat.id) || actor.boat;
        next = presenceBoatWorldPose(next, boat);
      }
      const canonical = next;
      const [x, y, z] = unity.localPosition([canonical.x, canonical.y, canonical.z]);
      next = { x, y, z, yaw: canonical.yaw };
      const previous = actor.shown;
      if (!previous || previous.x !== next.x || previous.y !== next.y || previous.z !== next.z || previous.yaw !== next.yaw) {
        if (!unity.alive(actor.object)) continue;
        const pose = unity.pose;
        pose.add(0x10).writeFloat(next.x);
        pose.add(0x30).writeFloat(next.y);
        pose.add(0x3c).writeFloat(next.z);
        pose.add(0x14).writeFloat(next.yaw);
        unity.apply(actor.object, pose);
        actor.shown = next;
      }
      if (unity.nameplates && local && !actor.nameplateFailed) {
        const origin = local.pose;
        const distance = Math.hypot(canonical.x - origin.x, canonical.y - origin.y, canonical.z - origin.z);
        try {
          unity.nameplates.render(actor, actor.nickname, distance, now);
        } catch (error) {
          actor.nameplateFailed = true;
          unity.nameplates.dispose(actor);
          console.error('同图昵称显示失败: ' + error.message);
        }
      }
      if (actor.nativeMotion) {
        actor.speed = undefined;
        continue;
      }
      const walking = !actor.aboard || presenceBoatWalkableDeck(actor.boat, actor.boatStance);
      const speed = walking && now - actor.at < 250 ? actor.motion.speed : 0;
      if (actor.speed !== speed && unity.alive(actor.object)) {
        unity.moveSpeed(actor.object, speed);
        actor.speed = speed;
      }
    }
  }

  function clearScene(now) {
    sceneGeneration++;
    local = pending = lastSent = null;
    syncRetry.after = syncRetry.failures = lastFetch = 0;
    remoteScene = heldModel = undefined;
    aboard = neighbors = activeFight = false;
    fishTarget = undefined;
    fishingRodInput = false;
    animationAllowed = nativeAnimationAllowed = rodAllowed = toolsAllowed = handGearAllowed = objectsAllowed = fishingAllowed = false;
    bottomLeaderAllowed = detailedFishingLines = false;
    landingGripAllowed = rentalGaffAllowed = groundbaitBallAllowed = lureBranchesAllowed = false;
    lureBranchSlots = undefined;
    tackleAllowed = terminalAllowed = false;
    gearDetails = groundRestAllowed = placedReelAllowed = placedLineAllowed = rackHeightAllowed = false;
    vehicleAllowed = false;
    mapMarkersAllowed = false;
    mapMarkers = emptyMapMarkers;
    markerScene = undefined;
    nextMapRequest = 0;
    unity.mapMarkers?.clear();
    unity.marineBoats?.clearSources();
    unity.landVehicles?.clear?.();
    if (unity.fishing) unity.fishing.clearSource();
    if (unity.rods) unity.rods.clearSource();
    if (unity.tools) unity.tools.clearSource();
    unity.reels?.clearSource?.();
    unity.bobbers?.clearSource?.();
    unity.terminal?.clearSource?.();
    unity.placedRods?.clear();
    if (unity.objects) {
      unity.objects.receive([], now);
      unity.objects.clearSources();
    }
    unity.updateWorld();
    draw([], now);
  }

  function reportSlowWork(phase, start) {
    const elapsed = Date.now() - start;
    if (elapsed <= 4 || start < nextTimingLog) return;
    nextTimingLog = start + 10000;
    console.log('同图同步主线程 ' + phase + ' ' + elapsed + ' ms');
  }

  // Fisher.Update runs on the Unity thread and provides the live local player.
  Interceptor.attach(game.base.add(0x756350), {
    onEnter(args) { this.fisher = args[0]; },
    onLeave() {
      mainThread = this.threadId;
      const now = Date.now();
      if (now < samplingRetry.after) return;
      if (now < nextSampleAt && (!local || local.fisher.equals(this.fisher))) return;
      nextSampleAt = now + 100;
      try {
        if (!unity) initialize();
        const scene = unity.sceneOf(this.fisher);
        if (local && (!local.fisher.equals(this.fisher) || local.sceneHandle !== scene?.handle)) clearScene(now);
        if (!scene) return;
        const { level } = scene;
        unity.updateWorld(level);
        if (animationAllowed && !animationInitialized) {
          animationInitialized = true;
          try {
            if (unity.initializeAnimation) unity.animation = unity.initializeAnimation();
          } catch (error) {
            console.error('同图角色动作不可用: ' + error.message);
          }
        }
        if (rodAllowed && !rodInitialized) {
          rodInitialized = true;
          try {
            if (unity.initializeRods) unity.rods = unity.initializeRods();
          } catch (error) {
            console.error('同图鱼竿同步不可用: ' + error.message);
          }
        }
        if (toolsAllowed && !toolsInitialized) {
          toolsInitialized = true;
          try {
            if (unity.initializeTools) unity.tools = unity.initializeTools();
          } catch (error) {
            console.error('同图手持工具同步不可用: ' + error.message);
          }
        }
        if (((tackleAllowed || placedReelAllowed) && !tackleInitialized || terminalAllowed && !terminalInitialized) &&
            unity.initializeTacklePart) {
          for (const [module, , label, initializePart] of tackleParts) {
            if (module === 'terminal' ? !terminalAllowed || terminalInitialized : tackleInitialized) continue;
            try {
              unity[module] = unity.initializeTacklePart(initializePart);
            } catch (error) {
              console.error('同图' + label + '同步不可用: ' + error.message);
            }
          }
          tackleInitialized ||= tackleAllowed || placedReelAllowed;
          terminalInitialized ||= terminalAllowed;
        }
        if (objectsAllowed && !objectsInitialized) {
          objectsInitialized = true;
          try {
            if (unity.initializeObjects) unity.objects = unity.initializeObjects();
          } catch (error) {
            console.error('同图场景物件不可用: ' + error.message);
          }
        }
        if (gearDetails && unity.objects && !placedRodsInitialized) {
          placedRodsInitialized = true;
          try {
            unity.placedRods = unity.initializePlacedRods();
          } catch (error) {
            console.error('同图摆放钓竿不可用: ' + error.message);
          }
        }
        if (vehicleAllowed && unity.initializeVehicles && !vehiclesInitialized) {
          vehiclesInitialized = true;
          for (const [name, initializer] of [['marineBoats', initializePresenceMarineBoats], ['landVehicles', initializePresenceLandVehicles]]) {
            try {
              unity[name] = unity.initializeVehicles(initializer);
            } catch (error) {
              console.error('同图载具同步不可用: ' + error.message);
            }
          }
        }
        if (fishingAllowed && !fishingInitialized) {
          fishingInitialized = true;
          try {
            if (unity.initializeFishing) unity.fishing = unity.initializeFishing();
          } catch (error) {
            console.error('同图搏鱼同步不可用: ' + error.message);
          }
        }
        const transform = unity.transform(this.fisher);
        if (transform.isNull()) return;
        unity.getPosition(transform, position);
        unity.getRotation(unity.heading(this.fisher, transform), rotation);
        let x = position.readFloat(), y = position.add(4).readFloat(), z = position.add(8).readFloat();
        const yaw = presenceYaw([0, 4, 8, 12].map(offset => rotation.add(offset).readFloat()));
        let animation, nativeAnimation;
        if (animationAllowed && unity.animation && !animationSamplingFailed) {
          try {
            const sample = unity.animation.sample(this.fisher, nativeAnimationAllowed);
            animation = sample?.animation;
            nativeAnimation = sample?.nativeAnimation;
          } catch (error) {
            animationSamplingFailed = true;
            console.error('同图角色动作采集失败: ' + error.message);
          }
        }
        let rod;
        if (rodAllowed && unity.rods && !rodSamplingFailed) {
          try {
            rod = unity.rods.sample(this.fisher, heldModel, animation, now, neighbors);
          } catch (error) {
            rodSamplingFailed = true;
            unity.rods.clearSource();
            console.error('同图鱼竿采集失败: ' + error.message);
          }
        }
        let objects;
        if (objectsAllowed && unity.objects && !objectSamplingFailed) {
          try {
            const sample = unity.objects.sample(aboard, this.fisher, now, vehicleAllowed, rackHeightAllowed);
            objects = sample.objects;
            if (sample.boatAnchor) [x, y, z] = sample.boatAnchor;
          } catch (error) {
            objectSamplingFailed = true;
            unity.objects.clearSources();
            console.error('同图场景物件采集失败: ' + error.message);
          }
        }
        if (gearDetails && objects && unity.placedRods && !placedRodsFailed) {
          try {
            objects.push(...unity.placedRods.sample(this.fisher, {
              groundRest: groundRestAllowed, reel: placedReelAllowed, terminal: terminalAllowed, fishing: placedLineAllowed,
              bottomLeader: bottomLeaderAllowed, lureBranches: lureBranchesAllowed, lureBranchSlots,
            }));
          } catch (error) {
            placedRodsFailed = true;
            unity.placedRods.clear();
            console.error('同图摆放钓竿采集失败: ' + error.message);
          }
        }
        let tool;
        if (toolsAllowed && unity.tools && !toolSamplingFailed) {
          try {
            const rentalGaff = rentalGaffAllowed && aboard && level === presenceNorthSea &&
              objects?.some(object => object.kind === 'vehicle' && object.model === 'sb_tour25_ticket');
            tool = unity.tools.sample(this.fisher, handGearAllowed, landingGripAllowed, rentalGaff, groundbaitBallAllowed);
          } catch (error) {
            toolSamplingFailed = true;
            console.error('同图手持工具采集失败: ' + error.message);
          }
        }
        const tackle = {};
        if (tackleAllowed) {
          for (const [module, part, label] of tackleParts) {
            const visual = unity[module];
            if (!visual || visual.samplingFailed || part === 'terminal' && !terminalAllowed) continue;
            try {
              if (!neighbors || (part !== 'terminal' && !(animation?.parameters?.flags & 1))) {
                visual.clearSource?.();
                continue;
              }
              const sample = part === 'reel' ? visual.sample(this.fisher, rod, heldModel, now) :
                visual.sample(this.fisher, gearDetails, lureBranchesAllowed, lureBranchSlots);
              if (part === 'terminal') {
                const parts = sample?.filter(piece => Math.hypot(piece.position[0] - x,
                  piece.position[1] - y, piece.position[2] - z) <= 500);
                if (parts?.length) tackle.terminal = parts.slice(0, 8);
              } else if (sample && (part !== 'bobber' ||
                  Math.hypot(sample.position[0] - x, sample.position[1] - y, sample.position[2] - z) <= 500)) tackle[part] = sample;
            } catch (error) {
              visual.samplingFailed = true;
              visual.clearSource?.();
              console.error('同图' + label + '采集失败: ' + error.message);
            }
          }
        }
        let fishing;
        const fighting = fishTarget === undefined ? activeFight : fishTarget?.id && !fishTarget.landed;
        const lineVisible = Boolean((animation?.parameters?.flags & 1) || tackle.terminal || fighting);
        if (fishingAllowed && neighbors && unity.fishing && !fishingSamplingFailed && (lineVisible || fishTarget)) {
          try {
            const terminal = tackle.bobber ? [...(tackle.terminal ?? []), tackle.bobber] : tackle.terminal;
            fishing = unity.fishing.sample(this.fisher, { x, y, z }, now, {
              activeFight, fishTarget, gearDetails, terminal, bottomLeaderAllowed, lineVisible,
            });
          } catch (error) {
            fishingSamplingFailed = true;
            unity.fishing.clearSource();
            console.error('同图鱼线采集失败: ' + error.message);
          }
        }
        const fishingRod = fishingRodInput && fishingAllowed && unity.fishing ?
          unity.placedRods?.heldGUID(this.fisher) : undefined;
        const pose = {
          scene: level === 'level_001_lake' ? 'loc1_01' : level, x, y, z, yaw,
          animation, nativeAnimation, rod, tool, objects, fishing, fishingRod,
          tackle: tackle.reel || tackle.bobber || tackle.terminal ? tackle : undefined,
        };
        local = { fisher: this.fisher, level, sceneHandle: scene.handle, at: now,
          pose: level === presenceNorthSea ? presenceMapPose(pose, unity.canonicalPosition) : pose };
        recovered(samplingRetry, '位置采集');
      } catch (error) {
        if (!samplingRetry.failures) sceneGeneration++;
        local = pending = lastSent = null;
        retry(samplingRetry, '位置采集', error);
      } finally {
        reportSlowWork('采集', now);
      }
    },
  });

  // The window pump keeps running during scene transitions. Render and clear
  // only on the Unity thread, after networking has returned a snapshot.
  Interceptor.attach(user32.getExportByName('PeekMessageW'), {
    onLeave() {
      if (!unity || rendering || this.threadId !== mainThread) return;
      const now = Date.now();
      if (now < nextRenderAt || now < renderingRetry.after) return;
      nextRenderAt = now + 16;
      rendering = true;
      try {
        unity.updateWorld(local?.level);
        if (unity.animation) unity.animation.reap();
        if (unity.visuals) unity.visuals.advanceAssets(now);
        if (local && now - local.at > 500) {
          clearScene(now);
        } else if (now - lastFetch > 1250) {
          if (actors.size) draw([], now);
          if (unity.objects) unity.objects.receive([], now);
          pending = null;
          mapMarkers = emptyMapMarkers;
        } else if (pending) {
          const snapshot = pending;
          pending = null;
          if (snapshot.scene !== remoteScene) {
            remoteScene = snapshot.scene;
            if (actors.size) draw([], now);
            if (unity.objects) unity.objects.receive([], now);
          }
          draw(snapshot.peers, now, snapshot.objects);
          if (unity.objects && !objectRenderingFailed) {
            try {
              unity.objects.receive(snapshot.objects, now);
            } catch (error) {
              objectRenderingFailed = true;
              unity.objects.receive([], now);
              console.error('同图场景物件显示失败: ' + error.message);
            }
          }
        }
        if (local && !mapMarkersFailed && unity.initializeMapMarkers && (mapMarkers.length || unity.mapMarkers)) {
          try {
            unity.mapMarkers ??= unity.initializeMapMarkers();
            unity.mapMarkers.frame(mapMarkers, { ...local, now });
          } catch (error) {
            mapMarkersFailed = true;
            unity.mapMarkers?.clear();
            console.error('同图地图标记显示失败: ' + error.message);
          }
        }
        if (unity.objects && !objectRenderingFailed) {
          try {
            unity.objects.frame(now);
          } catch (error) {
            objectRenderingFailed = true;
            unity.objects.receive([], now);
            console.error('同图场景物件更新失败: ' + error.message);
          }
        }
        if (actors.size) displayMotion(now);
        if (unity.tools) {
          for (const actor of actors.values()) {
            if (!actor.toolSample || actor.toolFailed) continue;
            try {
              unity.tools.frame(actor, now);
            } catch (error) {
              actor.toolFailed = true;
              unity.tools.dispose(actor);
              console.error('同图手持工具更新失败: ' + error.message);
            }
          }
        }
        for (const [module, , label] of tackleParts) {
          if (!unity[module]?.frame) continue;
          for (const actor of actors.values()) {
            if (actor[module + 'Failed']) continue;
            try {
              unity[module].frame(actor, now);
            } catch (error) {
              actor[module + 'Failed'] = true;
              unity[module].dispose(actor);
              console.error('同图' + label + '更新失败: ' + error.message);
            }
          }
        }
        if (unity.fishing) {
          for (const actor of actors.values()) {
            if (actor.fishingFailed) continue;
            try {
              unity.fishing.frame(actor, now);
            } catch (error) {
              actor.fishingFailed = true;
              unity.fishing.dispose(actor);
              console.error('同图搏鱼显示失败: ' + error.message);
            }
          }
        }
        recovered(renderingRetry, '角色显示');
      } catch (error) {
        retry(renderingRetry, '角色显示', error);
        for (const [uid, actor] of actors) disposeActor(uid, actor);
      } finally {
        rendering = false;
        reportSlowWork('显示', now);
      }
    },
  });

  async function readPresenceSnapshot(request) {
    let conn, timer, expired = false;
    const close = socket => { if (socket) void socket.close().catch(() => {}); };
    const read = async () => {
      conn = await Socket.connect({ host: '127.0.0.1', port: settings.port });
      if (expired) {
        close(conn);
        return;
      }
      await conn.output.writeAll(Uint8Array.from(request, char => char.charCodeAt(0)).buffer);
      let size = 0;
      while (!expired && size < responseBytes.length) {
        const chunk = new Uint8Array(await conn.input.read(4096));
        if (expired || chunk.length === 0) break;
        const end = chunk.indexOf(10);
        const data = end === -1 ? chunk : chunk.subarray(0, end);
        if (size + data.length > responseBytes.length) break;
        responseBytes.set(data, size);
        size += data.length;
        if (end === -1) continue;
        try {
          const bytes = responseBytes.subarray(0, size);
          const text = utf8Decoder ? utf8Decoder.decode(bytes) : decodeURIComponent(Array.from(bytes, byte => escapedBytes[byte]).join(''));
          return JSON.parse(text);
        } catch (_) {
          throw Error('本地启动器返回无效的联机快照');
        }
      }
      throw Error('未收到完整的联机快照');
    };
    try {
      return await Promise.race([read(), new Promise((_, reject) => {
        timer = setTimeout(() => {
          expired = true;
          reject(Error('等待本地启动器响应超时'));
        }, 1800);
      })]);
    } finally {
      clearTimeout(timer);
      close(conn);
    }
  }

  async function poll() {
    const now = Date.now();
    if (polling || !local || now < syncRetry.after || now - local.at > 400) return;
    const { level, pose } = local;
    const generation = sceneGeneration;
    if (!neighbors && lastSent && now - lastSent.at < 500) {
      const previous = lastSent.pose;
      const turn = Math.abs((pose.yaw - previous.yaw + 540) % 360 - 180);
      const sameTool = pose.tool?.model === previous.tool?.model && pose.tool?.hand === previous.tool?.hand;
      if (sameTool && Math.hypot(pose.x - previous.x, pose.y - previous.y, pose.z - previous.z) < 0.15 && turn < 2) return;
    }
    polling = true;
    try {
      lastSent = { at: now, pose };
      const tool = toolsAllowed && unity.tools?.accepts(pose.tool, handGearAllowed, landingGripAllowed, rentalGaffAllowed, groundbaitBallAllowed)
        ? pose.tool : undefined;
      const negotiatedFishing = sample => {
        if (!sample) return;
        const bounded = points => detailedFishingLines || !points || points.length <= presenceLegacyLineLimit
          ? points : simplifyPresenceLine(points, presenceLegacyLineLimit);
        const { line, belowFloat, fish } = sample;
        const bottomLeader = bottomLeaderAllowed ? bounded(sample.bottomLeader) : undefined;
        if (line || belowFloat || bottomLeader || fish) {
          return { line: bounded(line), belowFloat: bounded(belowFloat), bottomLeader, fish };
        }
      };
      const negotiatedTerminal = parts => {
        if (!terminalAllowed) return;
        const supported = branch => lureBranchesAllowed &&
          (presenceLegacyLureBranchSlots.has(branch.slot) || lureBranchSlots?.has(branch.slot));
        if (!parts?.some(part => part.branches?.some(branch => !supported(branch)))) return parts;
        return parts.map(part => {
          const branches = part.branches?.filter(supported);
          return { ...part, branches: branches?.length ? branches : undefined };
        });
      };
      const objects = pose.objects?.map(object => {
        const terminal = negotiatedTerminal(object.terminal);
        if ((!groundRestAllowed && object.groundRest) || (!placedReelAllowed && object.reel) ||
            terminal !== object.terminal || (!placedLineAllowed && object.fishing) ||
            (!detailedFishingLines && object.fishing) || (!bottomLeaderAllowed && object.fishing?.bottomLeader) || (!rackHeightAllowed && object.rackHeight)) {
          return { ...object, groundRest: groundRestAllowed ? object.groundRest : undefined,
            reel: placedReelAllowed ? object.reel : undefined, terminal,
            fishing: placedLineAllowed ? negotiatedFishing(object.fishing) : undefined,
            rackHeight: rackHeightAllowed ? object.rackHeight : undefined };
        }
        return object;
      });
      let tackle = tackleAllowed ? pose.tackle : undefined;
      if (tackle?.terminal) {
        const terminal = negotiatedTerminal(tackle.terminal);
        if (terminal !== tackle.terminal) {
          tackle = tackle.reel || tackle.bobber || terminal ? { ...tackle, terminal } : undefined;
        }
      }
      const requestMapMarkers = mapMarkersAllowed && !mapMarkersFailed && unity.initializeMapMarkers && now >= nextMapRequest;
      if (requestMapMarkers) nextMapRequest = now + presenceMapMarkerInterval;
      const presence = { ...pose, nativeAnimation: nativeAnimationAllowed ? pose.nativeAnimation : undefined,
        mapMarkers: requestMapMarkers ? true : undefined,
        toolDisplay: toolsAllowed && unity.tools ? true : undefined, tool,
        handGearDisplay: handGearAllowed && unity.tools ? true : undefined,
        groundbaitBallDisplay: groundbaitBallAllowed && unity.tools ? true : undefined,
        gearDetails: gearDetails ? true : undefined,
        groundRestDisplay: groundRestAllowed && unity.objects ? true : undefined, objects,
        rackHeightDisplay: rackHeightAllowed && unity.objects ? true : undefined,
        placedReelDisplay: placedReelAllowed && unity.reels ? true : undefined,
        placedLineDisplay: placedLineAllowed && unity.fishing ? true : undefined,
        bottomLeaderDisplay: bottomLeaderAllowed && unity.fishing ? true : undefined,
        terminalDisplay: terminalAllowed && unity.terminal ? true : undefined,
        lureBranchesDisplay: lureBranchesAllowed && unity.terminal ? true : undefined,
        vehicleDisplay: vehicleAllowed && (unity.marineBoats || unity.landVehicles) ? true : undefined,
        tackleDisplay: tackleAllowed && (unity.reels || unity.bobbers || unity.terminal) ? true : undefined, tackle,
        fishingVisuals: fishingAllowed && unity.fishing ? true : undefined,
        fishingRod: fishingRodInput ? pose.fishingRod : undefined,
        detailedFishingLines: detailedFishingLines ? true : undefined,
        fishing: fishingAllowed ? negotiatedFishing(pose.fishing) : undefined };
      const request = JSON.stringify({ key: settings.key, presenceLevel: level, presenceWorld: level === presenceNorthSea, presence }) + '\n';
      const snapshot = await readPresenceSnapshot(request);
      if (!local || sceneGeneration !== generation) return;
      if (snapshot?.disabled) {
        retry(syncRetry, '位置同步', '网关暂未开启同图联机', 30000);
        return;
      }
      if (snapshot?.unavailable) {
        retry(syncRetry, '位置同步', '当前会话或场景暂不支持同步', 1000);
        return;
      }
      if (snapshot?.syncError) {
        if (snapshot.syncError === '联机网关返回 HTTP 400') fishingRodInput = false;
        throw Error(snapshot.syncError);
      }
      if (!Array.isArray(snapshot?.peers)) throw Error('联机快照缺少玩家列表');
      if (snapshot.fishingAnimation === true) animationAllowed = true;
      nativeAnimationAllowed = snapshot.nativeAnimation === true;
      if (snapshot.rodDisplay === true) rodAllowed = true;
      toolsAllowed = snapshot.toolDisplay === true;
      handGearAllowed = toolsAllowed && snapshot.handGearDisplay === true;
      groundbaitBallAllowed = toolsAllowed && snapshot.groundbaitBallDisplay === true;
      landingGripAllowed = handGearAllowed && snapshot.landingGrip === true;
      rentalGaffAllowed = handGearAllowed && snapshot.rentalGaff === true;
      tackleAllowed = snapshot.tackleDisplay === true;
      gearDetails = snapshot.gearDetails === true;
      groundRestAllowed = gearDetails && snapshot.groundRestDisplay === true;
      placedReelAllowed = gearDetails && snapshot.placedReelDisplay === true;
      terminalAllowed = tackleAllowed && snapshot.terminalDisplay === true;
      lureBranchesAllowed = terminalAllowed && snapshot.lureBranchesDisplay === true;
      lureBranchSlots = lureBranchesAllowed && Array.isArray(snapshot.lureBranchSlots) ?
        new Set(snapshot.lureBranchSlots) : undefined;
      vehicleAllowed = snapshot.vehicleDisplay === true;
      if (snapshot.sceneObjects === true) objectsAllowed = true;
      rackHeightAllowed = snapshot.sceneObjects === true && snapshot.rackHeightDisplay === true;
      fishingAllowed = snapshot.fishingVisuals === true;
      fishingRodInput = snapshot.fishingRodInput === true;
      detailedFishingLines = fishingAllowed && snapshot.detailedFishingLines === true;
      bottomLeaderAllowed = fishingAllowed && snapshot.bottomLeaderDisplay === true;
      placedLineAllowed = gearDetails && fishingAllowed && snapshot.placedLineDisplay === true;
      activeFight = snapshot.activeFight === true;
      const target = snapshot.fishTarget;
      fishTarget = target === undefined ? undefined :
        typeof target?.id === 'string' && /^[0-9a-f]{32}$/.test(target.id) ? { id: target.id, landed: target.landed === true } : null;
      aboard = snapshot.aboard === true;
      heldModel = typeof snapshot.heldRod === 'string' ? snapshot.heldRod : undefined;
      pending = {
        peers: snapshot.peers.slice(0, 24),
        objects: Array.isArray(snapshot.objects) ? snapshot.objects.slice(0, 24) : [],
        scene: snapshot.scene,
      };
      mapMarkersAllowed = snapshot.mapMarkers === true;
      if (pending.scene !== markerScene) {
        markerScene = pending.scene;
        mapMarkers = emptyMapMarkers;
        nextMapRequest = 0;
      }
      if (!mapMarkersAllowed) mapMarkers = pending.peers;
      else if (Array.isArray(snapshot.markers)) mapMarkers = snapshot.markers;
      neighbors = pending.peers.length > 0 || pending.objects.length > 0;
      lastFetch = Date.now();
      recovered(syncRetry, '位置同步');
    } catch (error) {
      if (local && sceneGeneration === generation) retry(syncRetry, '位置同步', error);
    } finally {
      polling = false;
    }
  }

  setInterval(poll, 125);
}

function initializePresenceTeammateFactory(bind, teammate, methodInfo, engine, gameObjectType, retain) {
  const createDefault = methodInfo(teammate, 'dcekhfpjehi', 0);
  const createFromPrefab = methodInfo(teammate, 'dcekhfpjehi', 1);
  const load = engine('ResourcesAPIInternal::Load', 'pointer', ['pointer', 'pointer']);
  const newString = bind('string_new', 'pointer', ['pointer']);
  const invoke = bind('runtime_invoke', 'pointer', ['pointer', 'pointer', 'pointer', 'pointer']);
  const exception = Memory.alloc(Process.pointerSize);
  const args = Memory.alloc(Process.pointerSize);
  const seaPrefabPath = Memory.allocUtf8String('characters/pers_m_1_sea');
  const nil = ptr(0);
  let seaPrefab;

  return level => {
    if (level === presenceNorthSea && !seaPrefab) {
      seaPrefab = load(newString(seaPrefabPath), gameObjectType);
      if (seaPrefab.isNull()) throw Error('缺少挪威海原版角色模型');
      // Keep the stock prefab across scene unloads. Only its TeamMate clones are rendered.
      retain(seaPrefab);
      args.writePointer(seaPrefab);
    }
    const sea = level === presenceNorthSea;
    exception.writePointer(nil);
    const actor = invoke(sea ? createFromPrefab : createDefault, nil, sea ? args : nil, exception);
    if (!exception.readPointer().isNull()) throw Error('原生队友组件创建失败');
    return actor;
  };
}
