/* global Memory, ptr, presenceTerminalAssets, blendPresenceQuaternion */

const presenceTerminalLimit = 8;
const presenceLegacyLureBranchSlots = new Set(['rootRing', 'spinnerBlade', 'swivelSpoon']);
const presenceHookRingSlots = ['hookRing1', 'hookRing2', 'hookRing3'];
const presenceLureBranchSlots = new Set([...presenceLegacyLureBranchSlots, 'spoonPointBlade', 'swivelConnector', ...presenceHookRingSlots]);
const presenceLureRingAsset = { bundle: 'props', asset: 'assets/gfx/lures/split_rings/splitring_02.prefab' };
const presenceLureBranchAssets = new Map([
  ['rootRing', presenceLureRingAsset],
  ['swivelConnector', { bundle: 'props', asset: 'assets/gfx/accessories/swivel_double/swivel_double.prefab' }],
  ...presenceHookRingSlots.map(slot => [slot, presenceLureRingAsset]),
]);

function initializePresenceTerminalTackle(bind, klass, assembly, core, unity, visual) {
  const scene = name => klass(assembly, 'RF4.Client.FishingScene', name);
  const engine = visual.engine;
  const kindByBundle = new Map([
    ['hooks', 'hook'], ['baits', 'bait'], ['sinkers', 'sinker'],
    ['feeders', 'feeder'], ['sbirolino', 'sbirolino'], ['props', 'rocket'],
  ]);
  const entries = new Map();
  for (const [bundle, assets] of Object.entries(presenceTerminalAssets)) {
    const kind = bundle.startsWith('lures') ? 'lure' : kindByBundle.get(bundle);
    for (const asset of assets) entries.set(asset.split('/').at(-1).slice(0, -7), { bundle, asset, kind });
  }

  const rendererType = visual.typeOf(klass(core, 'UnityEngine', 'Renderer'));
  const gameAssetType = visual.typeOf(klass(assembly, 'RF4.Client.Assets', 'GameAsset'));
  const baitAssetClass = klass(assembly, 'RF4.Client.Assets', 'BaitAsset');
  const baitAssetType = visual.typeOf(baitAssetClass);
  const lureAssetClass = klass(assembly, 'RF4.Client.Assets', 'LureAsset');
  const lureAssetType = visual.typeOf(lureAssetClass);
  const spinnerAssetClass = klass(assembly, 'RF4.Client.Assets', 'SpinnerLureAsset');
  const spinnerAssetType = visual.typeOf(spinnerAssetClass);
  const transformType = visual.typeOf(klass(core, 'UnityEngine', 'Transform'));
  const objectClass = bind('object_get_class', 'pointer', ['pointer']);
  const isAssignable = bind('class_is_assignable_from', 'bool', ['pointer', 'pointer']);
  const fromType = bind('class_from_type', 'pointer', ['pointer']);
  const elementClass = bind('class_get_element_class', 'pointer', ['pointer']);
  const valueSize = bind('class_value_size', 'int', ['pointer', 'pointer']);
  const classField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const classFields = bind('class_get_fields', 'pointer', ['pointer', 'pointer']);
  const classParent = bind('class_get_parent', 'pointer', ['pointer']);
  const fieldFlags = bind('field_get_flags', 'int', ['pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const fieldType = bind('field_get_type', 'pointer', ['pointer']);
  const typeName = bind('type_get_name', 'pointer', ['pointer']);
  const releaseName = bind('free', 'void', ['pointer']);
  const renderEnabled = engine('Renderer::get_enabled', 'bool', ['pointer']);
  const setActive = engine('GameObject::SetActive', 'void', ['pointer', 'bool']);
  const isChildOf = engine('Transform::IsChildOf', 'bool', ['pointer', 'pointer']);
  const findChild = engine('Transform::FindRelativeTransformWithPath', 'pointer', ['pointer', 'pointer', 'bool']);
  const inversePoint = engine('Transform::InverseTransformPoint_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const cloneUnder = engine('Object::Internal_CloneSingleWithParent', 'pointer', ['pointer', 'pointer', 'bool']);
  const getChild = engine('Transform::GetChild', 'pointer', ['pointer', 'int']);
  const childCount = engine('Transform::get_childCount', 'int', ['pointer']);
  const setParent = engine('Transform::SetParent', 'void', ['pointer', 'pointer', 'bool']);
  const localPosition = engine('Transform::get_localPosition_Injected', 'void', ['pointer', 'pointer']);
  const localRotation = engine('Transform::get_localRotation_Injected', 'void', ['pointer', 'pointer']);
  const localScale = engine('Transform::get_localScale_Injected', 'void', ['pointer', 'pointer']);
  const newObject = bind('object_new', 'pointer', ['pointer']);
  const gameObjectClass = klass(core, 'UnityEngine', 'GameObject');
  const createObject = engine('GameObject::Internal_CreateGameObject', 'void', ['pointer', 'pointer']);
  const getComponent = engine('GameObject::GetComponent', 'pointer', ['pointer', 'pointer']);
  const readScale = engine('Transform::get_lossyScale_Injected', 'void', ['pointer', 'pointer']);
  const setScale = engine('Transform::set_localScale_Injected', 'void', ['pointer', 'pointer']);
  const setPose = engine('Transform::SetPositionAndRotation_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const position = Memory.alloc(12), rotation = Memory.alloc(16), scale = Memory.alloc(12);
  const iterator = Memory.alloc(8), nil = ptr(0), one = [1, 1, 1];
  const bodyPaths = new Map([['lure', 'lure_asset'], ['hook', 'hook_asset']]);
  const setType = scene('FishingSet'), rigType = scene('Rig');

  function nativeField(type, name, expected) {
    const field = classField(type, Memory.allocUtf8String(name));
    if (field.isNull() || fieldOffset(field).toNumber() !== expected) throw Error('原版钓组末端字段变更 ' + name);
    return field;
  }

  function pointerField(type, name, expected) {
    nativeField(type, name, expected);
    return object => object.add(expected).readPointer();
  }

  const heldSet = pointerField(scene('Fisher'), 'jfmipmgioae', 224);
  const currentRig = pointerField(setType, 'bgjdabgkbla', 72);
  const hookClass = scene('Hook');
  const hookAttachment = pointerField(hookClass, 'oklbopaaigd', 328);
  const hookHairMount = pointerField(hookClass, 'hadjaffcmek', 304);
  const hookItem = pointerField(hookClass, 'coffdfkgfaa', 248);
  const itemData = pointerField(klass(assembly, '', 'fbankbpbdbf'), 'canpbkiogjm', 88);
  nativeField(klass(assembly, '', 'onobdmohahp'), 'cahhdnicmbn', 24);
  const hookBaitsField = nativeField(hookClass, 'klgjkfppfdd', 288);
  const baitDictionary = fromType(fieldType(hookBaitsField));
  const baitEntriesField = nativeField(baitDictionary, '_entries', 24);
  const baitEntry = elementClass(fromType(fieldType(baitEntriesField)));
  nativeField(baitDictionary, '_count', 32);
  nativeField(baitEntry, 'hashCode', 16);
  nativeField(baitEntry, 'key', 24);
  const baitEntrySize = valueSize(baitEntry, Memory.alloc(4));
  if (baitEntrySize !== 24) throw Error('原版鱼钩挂饵字典布局变更');
  const baitPreview = pointerField(baitAssetClass, 'bait', 56);
  const baitOnHook = pointerField(baitAssetClass, 'bait_hook', 64);
  const spinnerBody = pointerField(spinnerAssetClass, 'spinnerBody', 80);
  nativeField(lureAssetClass, 'lureType', 76);
  const complexAsset = pointerField(scene('LureComplex'), 'ojpccnjbebl', 72);
  const complexHooks = pointerField(scene('LureComplex'), 'blhhkllmbei', 112);
  const complexAssistHook = pointerField(scene('LureComplex'), 'ihbdojlgffo', 128);
  const complexSwivels = pointerField(scene('LureComplex'), 'bepicolmnpb', 160);
  const complexBodies = pointerField(scene('LureComplex'), 'kjjighogekd', 168);
  const jigAsset = pointerField(scene('LureJigHead'), 'ojpccnjbebl', 72);
  const jigLure = pointerField(scene('LureJigHead'), 'oklbopaaigd', 80);
  const jigHooks = pointerField(scene('LureJigHead'), 'blhhkllmbei', 144);
  const hairBaits = pointerField(scene('BaitHairMount'), 'klgjkfppfdd', 32);
  const hairBodies = pointerField(scene('BaitHairMount'), 'kfpljcdihgc', 80);
  const hairTransform = pointerField(klass(assembly, '', 'ifchcpkojcl'), 'cmjcbaheigb', 16);
  const jointBodyType = klass(assembly, '', 'lnfbfgaohni');
  const jointBody = pointerField(jointBodyType, '<hgokpeallac>k__BackingField', 16);
  const componentKinds = new Map([
    ['LureSimple', 'lure'], ['LureComplex', 'lure'], ['LureJigHead', 'lure'], ['LureJigHeadStick', 'lure'],
    ['Sinker', 'sinker'], ['BobberSinker', 'sinker'], ['Feeder', 'feeder'],
    ['Hook', 'hook'], ['Bait', 'bait'], ['Sbirolino', 'sbirolino'], ['FeedRocket', 'rocket'],
  ]);
  const componentTypes = new Map([...componentKinds].map(([type, kind]) => [scene(type).toString(), { type, kind }]));
  const branchType = klass(assembly, '', 'pailnnnimgc');
  const hairType = scene('BaitHairMount');
  const classLayouts = new Map();
  const preferred = ['lure', 'feeder', 'sinker', 'sbirolino', 'rocket', 'hook', 'bait'];

  function layout(type, rig) {
    const key = type.toString();
    if (classLayouts.has(key)) return classLayouts.get(key);
    const offsets = [];
    // Enumerate only stock rig or typed branch fields, once per class. This
    // covers both main and auxiliary lure, hook, sinker and feeder slots.
    for (let owner = type; !owner.isNull(); owner = classParent(owner)) {
      iterator.writePointer(nil);
      for (let field = classFields(owner, iterator); !field.isNull(); field = classFields(owner, iterator)) {
        if (fieldFlags(field) & 0x10) continue;
        const namePointer = typeName(fieldType(field));
        if (namePointer.isNull()) continue;
        const name = namePointer.readCString();
        releaseName(namePointer);
        const plainName = name.replace(/^RF4\.Client\.FishingScene\./, '');
        if (componentKinds.has(plainName) || ['BaitHairMount', 'lnfbfgaohni', 'fobjjdhmgjc', 'bgkoinlahnn'].includes(plainName)) {
          offsets.push({ offset: fieldOffset(field).toNumber() });
        } else if (name === 'pailnnnimgc[]') {
          offsets.push({ offset: fieldOffset(field).toNumber(), collection: 'branches' });
        } else if (name === 'System.Collections.Generic.List<fobjjdhmgjc>' || name === 'System.Collections.Generic.List<bgkoinlahnn>') {
          offsets.push({ offset: fieldOffset(field).toNumber(), collection: 'list' });
        }
      }
      if (!rig || owner.equals(rigType)) break;
    }
    classLayouts.set(key, offsets);
    return offsets;
  }

  function arrayObjects(array) {
    if (array.isNull()) return [];
    const count = array.add(24).readU32();
    if (count > 32) return [];
    return Array.from({ length: count }, (_, index) => array.add(32 + index * 8).readPointer());
  }

  function listObjects(list) {
    if (list.isNull()) return [];
    const count = list.add(24).readS32();
    if (count <= 0 || count > 16) return [];
    return arrayObjects(list.add(16).readPointer()).slice(0, count);
  }

  function visitHookBaits(hook, visit) {
    const dictionary = hook.add(288).readPointer();
    if (dictionary.isNull()) return;
    const items = dictionary.add(24).readPointer();
    const count = dictionary.add(32).readS32();
    if (items.isNull() || count < 1 || count > 32 || count > items.add(24).readU32()) return;
    for (let index = 0; index < count; index++) {
      const entry = items.add(32 + index * baitEntrySize);
      if (entry.readS32() >= 0) visit(entry.add(8).readPointer());
    }
  }

  function stockComponents(object, type, limit) {
    const array = visual.components(object, type, 0, 1, 1, 0, nil);
    if (array.isNull() || array.add(24).readU32() > limit) return [];
    return visual.arrayObjects(array, limit);
  }

  const modelOf = object => visual.nameOf(object).replace(/(?:\s*\(Clone\))+$/i, '').toLowerCase();
  const read = (buffer, length) => Array.from({ length }, (_, i) => Math.round(buffer.add(i * 4).readFloat() * 100000) / 100000);
  const vector = (value, n, check) => Array.isArray(value) && value.length === n && value.every(check);
  const validPosition = value => vector(value, 3, n => Number.isFinite(n) && Math.abs(n) <= 100000);
  const validRotation = value => vector(value, 4, Number.isFinite) && Math.abs(Math.hypot(...value) - 1) <= .019;
  const validScale = value => vector(value, 3, n => Number.isFinite(n) && n >= .01 && n <= 12);
  const validBranchPosition = value => validPosition(value) && Math.hypot(...value) <= 1;

  function activeObject(object) {
    return !object.isNull() && unity.alive(object) && visual.active(object);
  }

  function assetRoot(object, kinds) {
    if (!activeObject(object)) return;
    const model = modelOf(object);
    const kind = entries.get(model)?.kind;
    if (kinds.includes(kind)) return visibleAsset(object, model, kind);
    for (const asset of stockComponents(object, gameAssetType, 32)) {
      const child = unity.gameObject(asset);
      if (!activeObject(child)) continue;
      const name = modelOf(child);
      const childKind = entries.get(name)?.kind;
      if (kinds.includes(childKind)) return visibleAsset(child, name, childKind);
    }
  }

  function visibleAsset(object, model, kind) {
    // The gameplay factories name the wrapper after the product. The nested
    // raw prefab keeps the visible body's offset, rotation and scale.
    const path = bodyPaths.get(kind);
    if (path) {
      const transform = findChild(visual.goTransform(object), visual.localString(path), 0);
      if (!transform.isNull()) {
        const body = unity.gameObject(transform);
        return activeObject(body) ? { object: body, model, kind, wrapper: object } : undefined;
      }
    }
    return { object, model, kind };
  }

  function hookIdentity(hook) {
    if (hook.isNull() || !unity.alive(hook) || !isAssignable(hookClass, objectClass(hook))) return;
    const item = hookItem(hook);
    if (item.isNull()) return;
    const data = itemData(item);
    if (data.isNull()) return;
    const guid = data.add(24);
    const tail = new Uint8Array(guid.add(8).readByteArray(8));
    if (!guid.readU32() && !guid.add(4).readU32() && !tail.some(Boolean)) return;
    const hex = (n, length) => n.toString(16).padStart(length, '0');
    const end = Array.from(tail, n => hex(n, 2)).join('');
    return [hex(guid.readU32(), 8), hex(guid.add(4).readU16(), 4), hex(guid.add(6).readU16(), 4), end.slice(0, 4), end.slice(4)].join('-');
  }

  function sampleLureBranches(stock, pose, component, extraSlots) {
    if (!stock.wrapper) return;
    const branches = [];
    const base = visual.goTransform(stock.object);
    function add(slot, transform) {
      if (transform.isNull() || !unity.alive(transform) || !activeObject(unity.gameObject(transform))) return;
      unity.getPosition(transform, position);
      inversePoint(base, position, scale);
      const local = read(scale, 3);
      unity.getRotation(transform, rotation);
      const relative = multiplyRotation(inverseRotation(pose.rotation), read(rotation, 4));
      readScale(transform, scale);
      const size = read(scale, 3).map((n, axis) => n / (pose.scale ?? one)[axis]);
      if (!validBranchPosition(local) || !validRotation(relative) || !validScale(size)) return;
      branches.push({ slot, position: local, rotation: relative, scale: size.every(n => n === 1) ? undefined : size });
    }
    const wrapper = visual.goTransform(stock.wrapper);
    add('rootRing', findChild(wrapper, visual.localString('splitring_02/splitring_asset'), 0));
    if (component) {
      const carriers = listObjects(complexBodies(component)).filter(body => !body.isNull() && unity.alive(body));
      const bodies = [['spinnerBlade', stock.model + '_spoon'], ['swivelSpoon', 'swspoon']];
      if (extraSlots?.has('spoonPointBlade')) bodies.push(['spoonPointBlade', 'rspoon']);
      for (const [slot, name] of bodies) {
        const matches = carriers.filter(body => modelOf(unity.gameObject(body)) === name);
        if (matches.length !== 1) continue;
        const mount = unity.transform(matches[0]);
        if (!mount.isNull() && childCount(mount) === 1) add(slot, getChild(mount, 0));
      }
      if (extraSlots?.has('swivelConnector')) {
        const connectors = listObjects(complexSwivels(component)).filter(swivel => !swivel.isNull() && unity.alive(swivel) &&
          modelOf(unity.gameObject(swivel)) === 'swivel_double');
        if (connectors.length === 1) {
          const swivel = unity.transform(connectors[0]);
          add('swivelConnector', findChild(swivel, visual.localString('swivel_asset'), 0));
        }
      }
      if (extraSlots && presenceHookRingSlots.some(slot => extraSlots.has(slot))) {
        // The game names the independently articulated ring after its hook's
        // instance GUID. The authored line-side ring is handled separately.
        const hooks = listObjects(complexHooks(component)).slice(0, presenceHookRingSlots.length);
        const identities = hooks.map(hookIdentity);
        for (const [index, id] of identities.entries()) {
          const slot = presenceHookRingSlots[index];
          if (!id || !extraSlots.has(slot) || identities.indexOf(id) !== identities.lastIndexOf(id)) continue;
          add(slot, findChild(wrapper, visual.localString(id + '/splitring_asset'), 0));
        }
      }
    }
    return branches.length ? branches : undefined;
  }

  function sampleSet(set, lureBranchesAllowed = false, extraSlots) {
    if (set.isNull() || !unity.alive(set) || !isAssignable(setType, objectClass(set))) return [];
    const rig = currentRig(set);
    if (rig.isNull() || !unity.alive(rig)) return [];
    const type = objectClass(rig);
    if (!isAssignable(rigType, type)) return [];
    const seen = new Set(), shown = new Set(), parts = [];

    function add(object, ...kinds) {
      const stock = assetRoot(object, kinds);
      if (!stock) return false;
      if (shown.has(stock.object.toString())) return true;
      const visible = stockComponents(stock.object, rendererType, 96).some(renderer =>
        renderEnabled(renderer) && activeObject(unity.gameObject(renderer)));
      if (!visible) return false;
      const transform = visual.goTransform(stock.object);
      if (transform.isNull()) return false;
      unity.getPosition(transform, position);
      unity.getRotation(transform, rotation);
      readScale(transform, scale);
      const xyz = read(position, 3), q = read(rotation, 4), size = read(scale, 3);
      if (!validPosition(xyz) || !validRotation(q) || !validScale(size)) return false;
      shown.add(stock.object.toString());
      const part = { kind: stock.kind, model: stock.model, position: xyz, rotation: q, scale: size.every(n => n === 1) ? undefined : size };
      parts.push(part);
      return { part, stock };
    }

    function visit(component) {
      if (component.isNull() || seen.has(component.toString()) || seen.size >= 48) return;
      seen.add(component.toString());
      const componentClass = objectClass(component);
      if (componentClass.equals(jointBodyType)) {
        const body = jointBody(component);
        if (!body.isNull() && unity.alive(body)) add(unity.gameObject(body), 'sinker', 'feeder', 'bait');
        return;
      }
      if (componentClass.equals(hairType)) {
        if (!unity.alive(component)) return;
        const baits = arrayObjects(hairBaits(component));
        if (baits.length) {
          for (const bait of baits) visit(bait);
          return;
        }
        for (const hair of arrayObjects(hairBodies(component))) {
          if (hair.isNull()) continue;
          const transform = hairTransform(hair);
          if (!transform.isNull() && unity.alive(transform)) add(unity.gameObject(transform), 'bait');
        }
        return;
      }
      const render = componentTypes.get(componentClass.toString());
      if (!render || !unity.alive(component)) return;
      if (render.type === 'LureJigHead') {
        const asset = jigAsset(component);
        if (!asset.isNull() && unity.alive(asset)) add(unity.gameObject(asset), 'lure', 'hook');
        add(unity.gameObject(component), 'hook', 'lure');
        visit(jigLure(component));
        for (const hook of listObjects(jigHooks(component))) visit(hook);
      } else if (render.type === 'LureComplex') {
        const asset = complexAsset(component);
        const selected = add(unity.gameObject(component), 'lure') ||
          (!asset.isNull() && unity.alive(asset) && add(unity.gameObject(asset), 'lure'));
        if (lureBranchesAllowed && selected?.part) {
          selected.part.branches = sampleLureBranches(selected.stock, selected.part, component, extraSlots);
        }
        for (const hook of listObjects(complexHooks(component))) visit(hook);
        visit(complexAssistHook(component));
      } else {
        const selected = add(unity.gameObject(component), render.kind);
        if (lureBranchesAllowed && render.kind === 'lure' && selected?.part) {
          selected.part.branches = sampleLureBranches(selected.stock, selected.part);
        }
        if (render.type === 'Hook') {
          visitHookBaits(component, visit);
          visit(hookHairMount(component));
          visit(hookAttachment(component));
        }
      }
    }

    for (const { offset, collection } of layout(type, true)) {
      const field = rig.add(offset).readPointer();
      if (collection === 'branches') {
        for (const branch of arrayObjects(field)) {
          if (branch.isNull()) continue;
          for (const child of layout(branchType, false)) visit(branch.add(child.offset).readPointer());
        }
      } else if (collection === 'list') {
        for (const component of listObjects(field)) visit(component);
      } else {
        visit(field);
      }
    }
    // Placed rods can send fewer parts than held rods. Keep one hook and one
    // bait ahead of the other models and auxiliary hooks when either is present.
    const primary = ['hook', 'bait'].map(kind => parts.find(part => part.kind === kind)).filter(Boolean);
    const others = parts.filter(part => !primary.includes(part));
    others.sort((a, b) => preferred.indexOf(a.kind) - preferred.indexOf(b.kind));
    return primary.concat(others).slice(0, presenceTerminalLimit);
  }

  function sample(fisher, gearDetails, lureBranchesAllowed = false, extraSlots) {
    return sampleSet(heldSet(fisher), lureBranchesAllowed, extraSlots);
  }

  function disposePart(state) {
    for (const branch of state.branches?.values() ?? []) {
      if (branch.display) visual.dispose(branch.display);
    }
    if (state.display) visual.dispose(state.display);
  }

  function dispose(actor) {
    for (const state of actor.terminal?.values() ?? []) disposePart(state);
    actor.terminal = null;
  }

  function apply(actor, parts, now) {
    if (!Array.isArray(parts) || !parts.length) {
      dispose(actor);
      return;
    }
    const active = actor.terminal ??= new Map();
    const updated = new Set();
    const ordinal = new Map();
    for (const part of parts.slice(0, presenceTerminalLimit)) {
      const entry = part && entries.get(part.model);
      if (!entry || entry.kind !== part.kind || !validPosition(part.position) || !validRotation(part.rotation) ||
          (part.scale !== undefined && !validScale(part.scale))) continue;
      const index = ordinal.get(part.kind) ?? 0;
      ordinal.set(part.kind, index + 1);
      const key = part.kind + '/' + index;
      updated.add(key);
      const pose = { position: part.position, rotation: part.rotation, scale: part.scale ?? one };
      const state = active.get(key);
      if (state?.entry !== entry) {
        if (state) disposePart(state);
        active.set(key, { entry, pose, at: now, duration: 0 });
      } else if (['position', 'rotation', 'scale'].some(channel => pose[channel].some((value, i) => value !== state.pose[channel][i]))) {
        state.from = state.shown;
        state.pose = pose;
        state.duration = Math.min(250, Math.max(100, now - state.at));
        state.at = now;
      }
      if (part.kind === 'lure') applyLureBranches(active.get(key), part.branches, now);
    }
    for (const [key, state] of active) {
      if (updated.has(key)) continue;
      disposePart(state);
      active.delete(key);
    }
  }

  function applyLureBranches(state, parts, now) {
    const incoming = Array.isArray(parts) ? parts : [];
    if (!incoming.length && !state.branches?.size) return;
    const active = state.branches ??= new Map();
    const updated = new Set();
    for (const part of incoming.slice(0, presenceLureBranchSlots.size)) {
      if (!part || !presenceLureBranchSlots.has(part.slot) || updated.has(part.slot) ||
          !validBranchPosition(part.position) || !validRotation(part.rotation) ||
          (part.scale !== undefined && !validScale(part.scale))) continue;
      updated.add(part.slot);
      const pose = { position: part.position, rotation: part.rotation, scale: part.scale ?? one };
      const branch = active.get(part.slot);
      if (!branch) {
        active.set(part.slot, { pose, at: now, duration: 0 });
      } else if (['position', 'rotation', 'scale'].some(key => pose[key].some((value, i) => value !== branch.pose[key][i]))) {
        branch.from = branch.shown;
        branch.pose = pose;
        branch.duration = Math.min(250, Math.max(100, now - branch.at));
        branch.at = now;
      }
    }
    for (const [slot, branch] of active) {
      if (updated.has(slot)) continue;
      if (branch.display) visual.dispose(branch.display);
      const binding = state.display?.lureNodes?.get(slot);
      if (binding) applyLocalTransform(binding.transform, binding.rest);
      active.delete(slot);
    }
  }

  function write(buffer, value) {
    value.forEach((n, index) => buffer.add(index * 4).writeFloat(n));
  }

  function prepareBait(clone) {
    const [asset] = stockComponents(clone, baitAssetType, 1);
    if (!asset) return;
    // The stock gameplay factory disables the preview branch and enables
    // bait_hook. Apply it to our inactive clone before removing its scripts.
    const preview = baitPreview(asset), onHook = baitOnHook(asset);
    const root = visual.goTransform(clone);
    const insideClone = object => !object.isNull() && unity.alive(object) && isChildOf(visual.goTransform(object), root);
    if (insideClone(preview)) setActive(preview, 0);
    if (insideClone(onHook)) setActive(onHook, 1);
  }

  function spinnerCore(prefab) {
    const [asset] = stockComponents(prefab, spinnerAssetType, 1);
    if (!asset) return;
    const core = spinnerBody(asset);
    if (!core.isNull() && unity.alive(core)) return core;
  }

  function prepareLure(clone, nodes) {
    const core = spinnerCore(clone);
    const root = visual.goTransform(clone);
    if (core && !isChildOf(visual.goTransform(core), root)) {
      // The catalog prefab is the blade. The factory inserts the referenced
      // shaft and collar at the lure body's origin, separately from the blade.
      if (getComponent(clone, rendererType).isNull()) {
        const blade = newObject(gameObjectClass);
        createObject(blade, visual.localString('Spinner blade'));
        const bladeRoot = visual.goTransform(blade);
        const children = Array.from({ length: childCount(root) }, (_, index) => getChild(root, index));
        setParent(bladeRoot, root, 0);
        for (const child of children) setParent(child, bladeRoot, 0);
        bindLureNode(nodes, 'spinnerBlade', bladeRoot);
      }
      const shaft = cloneUnder(core, root, 0);
      if (shaft.isNull()) return;
      applyLocalTransform(visual.goTransform(shaft), { position: [0, 0, 0], rotation: [0, 0, 0, 1], scale: one });
      setActive(shaft, 1);
      return;
    }
    const [asset] = stockComponents(clone, lureAssetType, 1);
    const type = asset?.add(76).readS32();
    if (type !== 1 && type !== 20) return;
    const transforms = stockComponents(clone, transformType, 96);
    const name = transform => modelOf(unity.gameObject(transform));
    const bindings = type === 1 ? [['spinnerBlade', /^spoon(?:_\d+)?$/]] :
      [['swivelSpoon', /^swivel_point$/], ['spoonPointBlade', /^spoon_point(?:_\d+)?$/]];
    for (const [slot, pattern] of bindings) {
      const matches = transforms.filter(t => pattern.test(name(t)) && (type === 1 || childCount(t) === 1));
      if (matches.length !== 1) continue;
      const transform = type === 1 ? matches[0] : getChild(matches[0], 0);
      if (transform.equals(root)) continue;
      setParent(transform, root, 1);
      bindLureNode(nodes, slot, transform);
    }
  }

  function bindLureNode(nodes, slot, transform) {
    localPosition(transform, position);
    localRotation(transform, rotation);
    localScale(transform, scale);
    nodes.set(slot, { transform, rest: { position: read(position, 3), rotation: read(rotation, 4), scale: read(scale, 3) } });
  }

  function applyLocalTransform(transform, pose) {
    write(position, pose.position);
    write(rotation, pose.rotation);
    write(scale, pose.scale);
    visual.setLocalPose(transform, position, rotation);
    setScale(transform, scale);
  }

  function frameLureBranches(state, now) {
    for (const [slot, branch] of state.branches?.entries() ?? []) {
      const entry = presenceLureBranchAssets.get(slot);
      if (entry && !branch.display) {
        const prefab = visual.prefab(entry, now);
        if (!prefab) continue;
        branch.display = visual.cloneDisplay(prefab, state.display.transform, 'Remote lure connector', undefined, now);
        if (!branch.display) continue;
        applyLocalTransform(branch.display.transform, { position: [0, 0, 0], rotation: [0, 0, 0, 1], scale: one });
        branch.shown = null;
      }
      const transform = branch.display ? visual.goTransform(branch.display.holder) : state.display.lureNodes?.get(slot)?.transform;
      if (!transform) continue;
      const pose = poseAt(branch, now);
      if (pose !== branch.shown) {
        applyLocalTransform(transform, pose);
        branch.shown = pose;
      }
      if (branch.display) visual.activate(branch.display);
    }
  }

  function singleSpoonMount(prefab) {
    const [asset] = stockComponents(prefab, lureAssetType, 1);
    if (!asset) return [];
    const core = spinnerCore(prefab);
    if (!core && ![2, 6].includes(asset.add(76).readS32())) return [];
    const body = core || prefab;
    const transforms = stockComponents(body, transformType, 64);
    const name = transform => visual.nameOf(unity.gameObject(transform));
    const mounts = transforms.filter(transform => /^hook_\d+$/.test(name(transform)));
    if (mounts.length !== 1) return [];
    const [mount] = mounts;
    const end = transforms.find(transform => name(transform) === name(mount) + '_end' && isChildOf(transform, mount));
    const root = visual.goTransform(body);
    return (end ? [mount, end] : mounts).map(transform => {
      unity.getPosition(transform, position);
      inversePoint(root, position, scale);
      return read(scale, 3);
    });
  }

  const progress = (state, now) => state.from && state.duration ?
    Math.max(0, Math.min(1, (now - state.at) / state.duration)) : 1;
  const blend = (a, b, t) => b.map((value, i) => a[i] + (value - a[i]) * t);

  function poseAt(state, now) {
    const { from, pose } = state;
    const t = progress(state, now);
    return t >= 1 ? pose : {
      position: blend(from.position, pose.position, t),
      rotation: blendPresenceQuaternion(from.rotation, pose.rotation, t),
      scale: blend(from.scale, pose.scale, t),
    };
  }

  function multiplyRotation([x, y, z, w], [a, b, c, d]) {
    return [w*a+x*d+y*c-z*b, w*b-x*c+y*d+z*a, w*c+x*b-y*a+z*d, w*d-x*a-y*b-z*c];
  }

  const inverseRotation = ([x, y, z, w]) => [-x, -y, -z, w];
  const rotateOffset = (rotation, value) =>
    multiplyRotation(multiplyRotation(rotation, [...value, 0]), inverseRotation(rotation)).slice(0, 3);

  function relativeHook(lure, hook) {
    const inverse = inverseRotation(lure.rotation);
    const delta = hook.position.map((value, i) => value - lure.position[i]);
    return {
      position: rotateOffset(inverse, delta).map((value, i) => value / lure.scale[i]),
      rotation: multiplyRotation(inverse, hook.rotation),
    };
  }

  function mountedHookAt(lure, hook, now, shown) {
    const mounts = lure.entry.mounts;
    if (!mounts?.length) return shown;
    const at = Math.max(lure.at, hook.at);
    const previousLure = lure.at === at ? lure.from ?? lure.pose : lure.pose;
    const previousHook = hook.at === at ? hook.from ?? hook.pose : hook.pose;
    const source = lure.at === at && lure.from ? lure : hook;
    const t = progress(source, now);
    if (t >= 1) return shown;
    const from = relativeHook(previousLure, previousHook), to = relativeHook(lure.pose, hook.pose);
    const nearMount = (part, body) => mounts.some(mount =>
      Math.hypot(...part.position.map((value, i) => (value - mount[i]) * body.scale[i])) <= .025);
    if (!nearMount(from, previousLure) || !nearMount(to, lure.pose)) return shown;
    // Keep the measured eye/ring offset and swing in the same reference frame
    // as the spoon. Independent world lerps cut across a rapidly turning lure.
    const body = poseAt(lure, now);
    const relative = blend(from.position, to.position, t).map((value, i) => value * body.scale[i]);
    return {
      position: rotateOffset(body.rotation, relative).map((value, i) => value + body.position[i]),
      rotation: multiplyRotation(body.rotation, blendPresenceQuaternion(from.rotation, to.rotation, t)),
      scale: shown.scale,
    };
  }

  function frame(actor, now) {
    const states = [...(actor.terminal?.values() ?? [])];
    const lures = states.filter(state => state.entry.kind === 'lure');
    const hooks = states.filter(state => state.entry.kind === 'hook');
    const paired = lures.length === 1 && hooks.length === 1;
    const lure = paired ? lures[0] : undefined;
    const renderOrder = paired ? [lure, ...states.filter(state => state !== lure)] : states;
    for (const state of renderOrder) {
      if (state.display && !unity.alive(state.display.holder)) {
        disposePart(state);
        state.display = state.shown = null;
        for (const branch of state.branches?.values() ?? []) branch.display = branch.shown = null;
      }
      if (!state.display) {
        const prefab = visual.prefab(state.entry, now);
        if (!prefab) continue;
        if (state.entry.kind === 'lure') state.entry.mounts ??= singleSpoonMount(prefab);
        const lureNodes = state.entry.kind === 'lure' ? new Map() : undefined;
        const prepare = state.entry.kind === 'bait' ? prepareBait : lureNodes && (clone => prepareLure(clone, lureNodes));
        state.display = visual.cloneDisplay(prefab, null, 'Remote terminal tackle', undefined, now, false, prepare);
        if (!state.display) continue;
        state.display.lureNodes = lureNodes;
        write(position, [0, 0, 0]);
        write(rotation, [0, 0, 0, 1]);
        write(scale, one);
        visual.setLocalPose(state.display.transform, position, rotation);
        setScale(state.display.transform, scale);
        state.display.transform = visual.goTransform(state.display.holder);
      }
      const pose = poseAt(state, now);
      const shown = paired && state === hooks[0] ? mountedHookAt(lure, state, now, pose) : pose;
      const revision = unity.worldRevision?.() ?? 0;
      if (shown !== state.shown || state.revision !== revision) {
        write(position, unity.localPosition?.(shown.position) ?? shown.position);
        write(rotation, shown.rotation);
        write(scale, shown.scale);
        setPose(state.display.transform, position, rotation);
        setScale(state.display.transform, scale);
        state.shown = shown;
        state.revision = revision;
      }
      visual.activate(state.display);
      frameLureBranches(state, now);
    }
  }

  return { sample, sampleSet, apply, frame, dispose };
}
