/* global Memory, NativeFunction, ptr */

const presenceVisualComponents = new Set(['Transform', 'SkinnedMeshRenderer', 'MeshRenderer', 'MeshFilter', 'LODGroup']);
const presenceHandRoot = 'ex_UpGroup/ex_reference/ex_Hips/ex_Spine/ex_Spine1/ex_Spine2/ex_Spine3/';
const presenceHandPath = side => presenceHandRoot + 'ex_comp' + side + 'Shoulder/' +
  ['Shoulder', 'Arm', 'ForeArm', 'ForeArmRoll', 'Hand'].map(bone => 'ex_' + side + bone).join('/');

function initializePresenceVisuals(bind, klass, core, unity, dataPath) {
  const classType = bind('class_get_type', 'pointer', ['pointer']);
  const typeObject = bind('type_get_object', 'pointer', ['pointer']);
  const newObject = bind('object_new', 'pointer', ['pointer']);
  const stringNew = bind('string_new', 'pointer', ['pointer']);
  const objectClass = bind('object_get_class', 'pointer', ['pointer']);
  const className = bind('class_get_name', 'pointer', ['pointer']);
  const resolveICall = bind('resolve_icall', 'pointer', ['pointer']);
  const gameObjectClass = klass(core, 'UnityEngine', 'GameObject');
  const typeOf = type => typeObject(classType(type));
  const gameObjectType = typeOf(gameObjectClass);
  const componentType = typeOf(klass(core, 'UnityEngine', 'Component'));
  const localString = text => stringNew(Memory.allocUtf8String(text));

  function engine(name, ret, args) {
    const address = resolveICall(Memory.allocUtf8String('UnityEngine.' + name));
    if (address.isNull()) throw Error('Unity method is unavailable: ' + name);
    return new NativeFunction(address, ret, args);
  }

  const getName = engine('Object::GetName', 'pointer', ['pointer']);
  const findAll = engine('ResourcesAPIInternal::FindObjectsOfTypeAll', 'pointer', ['pointer']);
  const findObject = engine('GameObject::Find', 'pointer', ['pointer']);
  const active = engine('GameObject::get_activeInHierarchy', 'bool', ['pointer']);
  const activeSelf = engine('GameObject::get_activeSelf', 'bool', ['pointer']);
  const components = engine('GameObject::GetComponentsInternal', 'pointer', ['pointer', 'pointer', 'bool', 'bool', 'bool', 'bool', 'pointer']);
  const createGameObject = engine('GameObject::Internal_CreateGameObject', 'void', ['pointer', 'pointer']);
  const cloneUnder = engine('Object::Internal_CloneSingleWithParent', 'pointer', ['pointer', 'pointer', 'bool']);
  const goTransform = engine('GameObject::get_transform', 'pointer', ['pointer']);
  const setActive = engine('GameObject::SetActive', 'void', ['pointer', 'bool']);
  const setParent = engine('Transform::SetParent', 'void', ['pointer', 'pointer', 'bool']);
  const findChild = engine('Transform::FindRelativeTransformWithPath', 'pointer', ['pointer', 'pointer', 'bool']);
  const inversePoint = engine('Transform::InverseTransformPoint_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const readLocalPosition = engine('Transform::get_localPosition_Injected', 'void', ['pointer', 'pointer']);
  const readLocalRotation = engine('Transform::get_localRotation_Injected', 'void', ['pointer', 'pointer']);
  const readLocalScale = engine('Transform::get_localScale_Injected', 'void', ['pointer', 'pointer']);
  const writeLocalPosition = engine('Transform::set_localPosition_Injected', 'void', ['pointer', 'pointer']);
  const writeLocalRotation = engine('Transform::set_localRotation_Injected', 'void', ['pointer', 'pointer']);
  const writeLocalScale = engine('Transform::set_localScale_Injected', 'void', ['pointer', 'pointer']);
  const setLocalPose = engine('Transform::SetLocalPositionAndRotation_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const loadedBundles = engine('AssetBundle::GetAllLoadedAssetBundles_Native', 'pointer', []);
  const loadBundle = engine('AssetBundle::LoadFromFileAsync_Internal', 'pointer', ['pointer', 'uint', 'uint64']);
  const loadAsset = engine('AssetBundle::LoadAssetAsync_Internal', 'pointer', ['pointer', 'pointer', 'pointer']);
  const operationDone = engine('AsyncOperation::get_isDone', 'bool', ['pointer']);
  const bundleResult = engine('AssetBundleCreateRequest::get_assetBundle', 'pointer', ['pointer']);
  const assetResult = engine('AssetBundleRequest::GetResult', 'pointer', ['pointer']);
  const unloadBundle = engine('AssetBundle::Unload', 'void', ['pointer', 'bool']);
  const position = Memory.alloc(12), rotation = Memory.alloc(16), handRotation = Memory.alloc(16);

  function handOf(owner, left) {
    return findChild(unity.transform(owner), localString(presenceHandPath(left ? 'Left' : 'Right')), 0);
  }

  function poseInHand(transform, hand, reach = 1.5) {
    unity.getPosition(transform, position);
    inversePoint(hand, position, handRotation);
    const offset = [0, 4, 8].map(i => handRotation.add(i).readFloat());
    if (!offset.every(Number.isFinite) || Math.hypot(...offset) > reach) return null;
    unity.getRotation(transform, rotation);
    unity.getRotation(hand, handRotation);
    const [x, y, z, w] = [0, 4, 8, 12].map(i => rotation.add(i).readFloat());
    const [a, b, c, d] = [0, 4, 8, 12].map(i => handRotation.add(i).readFloat());
    const relative = [d*x-a*w-b*z+c*y, d*y+a*z-b*w-c*x, d*z-a*y+b*x-c*w, d*w+a*x+b*y+c*z];
    const length = Math.hypot(...relative);
    if (!Number.isFinite(length) || length < .5) return null;
    return { position: offset, rotation: relative.map(q => q / length) };
  }

  function arrayObjects(array, limit) {
    if (array.isNull()) return [];
    const count = array.add(24).readU64().toNumber();
    if (count > limit) throw Error('Unity object list exceeds limit');
    return Array.from({ length: count }, (_, i) => array.add(32 + i * 8).readPointer()).filter(object => !object.isNull());
  }

  function nameOf(object) {
    const name = getName(object);
    if (name.isNull()) return '';
    const length = name.add(16).readS32();
    return length ? name.add(20).readUtf16String(length) : '';
  }

  const assets = new Map(), loadFailures = new Map();
  let nextLoad = 0, nextClone = 0, loading;

  function prefab(entry, now) {
    const key = entry.asset;
    const cached = assets.get(key);
    if (cached && unity.alive(cached.object)) return cached.object;
    if (loading || now < nextLoad || now < (loadFailures.get(key) || 0)) return null;
    nextLoad = now + 250;
    const loaded = arrayObjects(loadedBundles(), 2048).find(bundle => nameOf(bundle) === entry.bundle);
    const request = loaded ? loadAsset(loaded, localString(key), gameObjectType) :
      loadBundle(localString(dataPath + '/' + entry.bundle), 0, 0);
    if (request.isNull()) {
      markFailure(key, now);
    } else {
      loading = { key, request, handle: unity.retain(request), kind: loaded ? 'asset' : 'bundle' };
    }
    return null;
  }

  function markFailure(key, now) {
    if (loadFailures.size >= 48) loadFailures.delete(loadFailures.keys().next().value);
    loadFailures.set(key, now + 5000);
  }

  function advanceAssets(now) {
    if (!loading || !operationDone(loading.request)) return;
    const { key, kind, request, handle, ownedBundle, bundleHandle } = loading;
    loading = null;
    try {
      if (kind === 'bundle') {
        const bundle = bundleResult(request);
        if (bundle.isNull()) {
          markFailure(key, now);
          return;
        }
        try {
          const assetRequest = loadAsset(bundle, localString(key), gameObjectType);
          if (assetRequest.isNull()) {
            markFailure(key, now);
          } else {
            loading = { key, kind: 'asset', request: assetRequest, handle: unity.retain(assetRequest), ownedBundle: bundle, bundleHandle: unity.retain(bundle) };
          }
        } finally {
          if (!loading) unloadBundle(bundle, 0);
        }
        return;
      }
      cacheAsset(key, assetResult(request), now);
    } catch (error) {
      markFailure(key, now);
      console.error('同图资源加载失败: ' + error.message);
    } finally {
      unity.release(handle);
      if (ownedBundle) {
        unloadBundle(ownedBundle, 0);
        unity.release(bundleHandle);
      }
    }
  }

  function cacheAsset(key, object, now) {
    if (object.isNull()) {
      markFailure(key, now);
      return;
    }
    const cached = assets.get(key);
    if (cached) {
      unity.release(cached.handle);
      assets.delete(key);
    }
    if (assets.size >= 16) {
      const oldest = assets.keys().next().value;
      unity.release(assets.get(oldest).handle);
      assets.delete(oldest);
    }
    assets.set(key, { object, handle: unity.retain(object) });
  }

  function cloneDisplay(asset, parent, label, hiddenNames, now, keepAnimation = false, prepare) {
    if (now < nextClone) return null;
    nextClone = now + 33;
    const holder = newObject(gameObjectClass);
    if (holder.isNull()) return null;
    createGameObject(holder, localString(label));
    const removed = [];
    try {
      setActive(holder, 0);
      if (parent) setParent(goTransform(holder), parent, 0);
      const clone = cloneUnder(asset, goTransform(holder), 0);
      if (clone.isNull()) throw Error('Unable to create remote visual');
      prepare?.(clone);
      // Keep the inactive hierarchy until Unity has removed scripts and physics.
      const all = components(clone, componentType, 0, 1, 1, 0, ptr(0));
      for (const part of arrayObjects(all, 2048)) {
        const componentName = className(objectClass(part)).readCString();
        if (presenceVisualComponents.has(componentName) || keepAnimation && componentName === 'Animation') {
          if (hiddenNames) {
            const child = unity.gameObject(part);
            if (hiddenNames.has(nameOf(child).toLowerCase())) setActive(child, 0);
          }
          continue;
        }
        // Unity refuses to remove the rack's Rigidbody while its HingeJoint
        // still exists. Destroy the joints with the other components first.
        const deferred = componentName === 'Rigidbody';
        removed.push({ object: part, handle: unity.retain(part), deferred });
        if (!deferred) unity.destroy(part);
      }
      setActive(clone, 1);
      return { holder, handle: unity.retain(holder), clone, transform: goTransform(clone), removed };
    } catch (error) {
      unity.destroy(holder);
      for (const part of removed) unity.release(part.handle);
      throw error;
    }
  }

  function cloneMeshBranches(asset, branchGroups, label, now) {
    if (now < nextClone) return null;
    nextClone = now + 33;
    const root = goTransform(asset);
    if (root.isNull()) return null;
    const sourceAt = path => findChild(root, localString(path), 0);
    const branches = [];
    for (const paths of branchGroups) {
      const candidates = paths.map(path => ({ path, transform: sourceAt(path) })).filter(item => !item.transform.isNull());
      const branch = candidates.find(item => activeSelf(unity.gameObject(item.transform))) || candidates[0];
      if (!branch) {
        if (branches.length === 0) return null;
        continue;
      }
      const object = unity.gameObject(branch.transform);
      const parts = arrayObjects(components(object, componentType, 0, 1, 1, 0, ptr(0)), 512);
      const names = parts.map(part => className(objectClass(part)).readCString());
      if (!names.includes('MeshRenderer') || names.some(name => !presenceVisualComponents.has(name))) {
        if (branches.length === 0) return null;
        continue;
      }
      branches.push({ path: branch.path, object });
    }
    if (branches.length === 0) return null;

    const holder = newObject(gameObjectClass);
    if (holder.isNull()) return null;
    createGameObject(holder, localString(label));
    const localValue = Memory.alloc(16);
    try {
      setActive(holder, 0);
      const transform = goTransform(holder);
      const parents = new Map([['', transform]]);
      for (const branch of branches) {
        const nodes = branch.path.split('/');
        nodes.pop();
        let path = '', parent = transform;
        for (const name of nodes) {
          path += (path ? '/' : '') + name;
          let target = parents.get(path);
          if (!target) {
            const source = sourceAt(path);
            const empty = newObject(gameObjectClass);
            if (source.isNull() || empty.isNull()) throw Error('Unable to build remote boat hierarchy');
            createGameObject(empty, localString(name));
            target = goTransform(empty);
            setParent(target, parent, 0);
            readLocalPosition(source, localValue);
            writeLocalPosition(target, localValue);
            readLocalRotation(source, localValue);
            writeLocalRotation(target, localValue);
            readLocalScale(source, localValue);
            writeLocalScale(target, localValue);
            parents.set(path, target);
          }
          parent = target;
        }
        const copy = cloneUnder(branch.object, parent, 0);
        if (copy.isNull()) throw Error('Unable to copy remote boat mesh');
        setActive(copy, 1);
      }
      return { holder, handle: unity.retain(holder), transform, removed: [] };
    } catch (error) {
      unity.destroy(holder);
      throw error;
    }
  }

  function activate(display) {
    if (display.visible || display.removed.some(part => !part.deferred && unity.alive(part.object))) return;
    let waiting = false;
    for (const part of display.removed) {
      if (!part.deferred) continue;
      part.deferred = false;
      if (unity.alive(part.object)) {
        unity.destroy(part.object);
        waiting = true;
      }
    }
    if (waiting) return;
    for (const part of display.removed) unity.release(part.handle);
    display.removed = [];
    setActive(display.holder, 1);
    display.visible = true;
  }

  function dispose(display) {
    if (unity.alive(display.holder)) unity.destroy(display.holder);
    for (const part of display.removed) unity.release(part.handle);
    unity.release(display.handle);
  }

  return { engine, typeOf, localString, arrayObjects, nameOf, findAll, findObject: name => findObject(localString(name)), active,
    components, goTransform, setLocalPose, handOf, poseInHand, prefab,
    assetLoadFailed: (entry, now) => (loadFailures.get(entry.asset) ?? 0) > now,
    advanceAssets, cloneDisplay, cloneMeshBranches, activate, dispose };
}
