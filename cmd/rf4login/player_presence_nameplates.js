/* global Memory, ptr, Process */

const presenceNameplateHead = 'ex_UpGroup/ex_reference/ex_Hips/ex_Spine/ex_Spine1/ex_Spine2/ex_Spine3/ex_Neck/ex_Head/ex_ForeHead';
const presenceNameplateFonts = ['Microsoft YaHei', 'Microsoft JhengHei', 'DengXian', 'SimHei', 'SimSun', 'Segoe UI'];
const presenceNameplateDistance = 32;
const presenceNameplateFontSize = 48;

function presenceNickname(value) {
  if (typeof value !== 'string') return '';
  const clean = value.replace(/[\u0000-\u001f\u007f-\u009f\u2028-\u202e\u2066-\u2069]/g, ' ').trim();
  return Array.from(clean).slice(0, 24).join('');
}

function initializePresenceNicknameFont(bind, klass, unity, visual) {
  const { engine, localString } = visual;
  const domain = bind('domain_get', 'pointer', []);
  const assemblies = bind('domain_get_assemblies', 'pointer', ['pointer', 'pointer']);
  const assemblyImage = bind('assembly_get_image', 'pointer', ['pointer']);
  const imageName = bind('image_get_name', 'pointer', ['pointer']);
  const newObject = bind('object_new', 'pointer', ['pointer']);
  const classOf = bind('object_get_class', 'pointer', ['pointer']);
  const newArray = bind('array_new', 'pointer', ['pointer', 'uint64']);
  const writeReference = bind('gc_wbarrier_set_field', 'void', ['pointer', 'pointer', 'pointer']);
  const length = Memory.alloc(8);
  const images = assemblies(domain(), length);
  let textImage = ptr(0);
  for (let i = 0; i < length.readU64().toNumber(); i++) {
    const image = assemblyImage(images.add(i * Process.pointerSize).readPointer());
    if (imageName(image).readCString() === 'UnityEngine.TextRenderingModule.dll') {
      textImage = image;
      break;
    }
  }
  if (textImage.isNull()) throw Error('缺少游戏文字程序集');

  const fontClass = klass(textImage, 'UnityEngine', 'Font');
  const createFont = engine('Font::Internal_CreateDynamicFont', 'void', ['pointer', 'pointer', 'int']);
  const fontMaterial = engine('Font::get_material', 'pointer', ['pointer']);
  let font;

  function getFont() {
    if (font) {
      if (unity.alive(font.asset) && unity.alive(font.material)) return font;
      unity.release(font.fontHandle);
      unity.release(font.materialHandle);
      font = null;
    }
    const names = newArray(classOf(localString('')), presenceNameplateFonts.length);
    if (names.isNull()) throw Error('无法创建昵称字体列表');
    const namesHandle = unity.retain(names);
    try {
      presenceNameplateFonts.forEach((name, i) => {
        writeReference(names, names.add(32 + i * Process.pointerSize), localString(name));
      });
      const asset = newObject(fontClass);
      if (asset.isNull()) throw Error('无法创建昵称字体');
      const fontHandle = unity.retain(asset);
      try {
        createFont(asset, names, presenceNameplateFontSize);
        const material = fontMaterial(asset);
        if (material.isNull()) throw Error('昵称字体缺少材质');
        font = { asset, material, textImage, fontHandle, materialHandle: unity.retain(material) };
        return font;
      } catch (error) {
        if (unity.alive(asset)) unity.destroy(asset);
        unity.release(fontHandle);
        throw error;
      }
    } finally {
      unity.release(namesHandle);
    }
  }

  return getFont;
}

function initializePresenceNameplates(bind, klass, _assembly, core, unity, visual, nicknameFont) {
  const { engine, goTransform, localString, typeOf } = visual;
  const sharedFont = nicknameFont ?? initializePresenceNicknameFont(bind, klass, unity, visual);
  const newObject = bind('object_new', 'pointer', ['pointer']);
  const gameObjectClass = klass(core, 'UnityEngine', 'GameObject');
  const rendererType = typeOf(klass(core, 'UnityEngine', 'MeshRenderer'));
  const createObject = engine('GameObject::Internal_CreateGameObject', 'void', ['pointer', 'pointer']);
  const addComponent = engine('GameObject::Internal_AddComponentWithType', 'pointer', ['pointer', 'pointer']);
  const getComponent = engine('GameObject::GetComponent', 'pointer', ['pointer', 'pointer']);
  const setActive = engine('GameObject::SetActive', 'void', ['pointer', 'bool']);
  const setParent = engine('Transform::SetParent', 'void', ['pointer', 'pointer', 'bool']);
  const findChild = engine('Transform::FindRelativeTransformWithPath', 'pointer', ['pointer', 'pointer', 'bool']);
  const setPose = engine('Transform::SetPositionAndRotation_Injected', 'void', ['pointer', 'pointer', 'pointer']);
  const mainCamera = engine('Camera::get_main', 'pointer', []);
  const setMaterial = engine('Renderer::SetMaterial', 'void', ['pointer', 'pointer']);
  const setFont = engine('TextMesh::set_font', 'void', ['pointer', 'pointer']);
  const setFontSize = engine('TextMesh::set_fontSize', 'void', ['pointer', 'int']);
  const setCharacterSize = engine('TextMesh::set_characterSize', 'void', ['pointer', 'float']);
  const setAlignment = engine('TextMesh::set_alignment', 'void', ['pointer', 'int']);
  const setAnchor = engine('TextMesh::set_anchor', 'void', ['pointer', 'int']);
  const setRichText = engine('TextMesh::set_richText', 'void', ['pointer', 'bool']);
  const setText = engine('TextMesh::set_text', 'void', ['pointer', 'pointer']);
  const setColor = engine('TextMesh::set_color_Injected', 'void', ['pointer', 'pointer']);
  const position = Memory.alloc(12), rotation = Memory.alloc(16), color = Memory.alloc(16);
  [1, .32, .67, 1].forEach((value, i) => color.add(i * 4).writeFloat(value));
  let textType, nextCreate = 0, cameraAt = -1, cameraReady = false;

  function create(actor, now) {
    const { asset, material, textImage } = sharedFont();
    textType ??= typeOf(klass(textImage, 'UnityEngine', 'TextMesh'));
    const owner = unity.transform(actor.object);
    const head = findChild(owner, localString(presenceNameplateHead), 0);
    const object = newObject(gameObjectClass);
    if (object.isNull()) throw Error('无法创建昵称对象');
    createObject(object, localString('Remote player name'));
    try {
      setActive(object, 0);
      const transform = goTransform(object);
      setParent(transform, owner, 0);
      const label = addComponent(object, textType);
      const renderer = getComponent(object, rendererType);
      if (label.isNull() || renderer.isNull()) throw Error('昵称对象缺少文字组件');
      setFont(label, asset);
      setMaterial(renderer, material);
      setFontSize(label, presenceNameplateFontSize);
      setAnchor(label, 7); // TextAnchor.LowerCenter
      setAlignment(label, 1); // TextAlignment.Center
      setRichText(label, 0);
      setColor(label, color);
      nextCreate = now + 33;
      const handles = [object, transform, owner, head, label].filter(part => !part.isNull()).map(part => unity.retain(part));
      return { object, transform, owner, head, label, handles, shown: false };
    } catch (error) {
      unity.destroy(object);
      throw error;
    }
  }

  function setVisible(nameplate, shown) {
    if (!nameplate || nameplate.shown === shown) return;
    if (unity.alive(nameplate.object)) setActive(nameplate.object, shown ? 1 : 0);
    nameplate.shown = shown;
  }

  function render(actor, nickname, distance, now) {
    let nameplate = actor.nameplate;
    if (typeof nickname !== 'string' || !nickname || !Number.isFinite(distance) || distance > presenceNameplateDistance) {
      setVisible(nameplate, false);
      return;
    }
    if (cameraAt !== now) {
      cameraAt = now;
      const camera = mainCamera();
      cameraReady = !camera.isNull() && unity.alive(camera);
      if (cameraReady) unity.getRotation(unity.transform(camera), rotation);
    }
    if (!cameraReady) {
      setVisible(nameplate, false);
      return;
    }
    if (!nameplate) {
      if (now < nextCreate) return;
      nameplate = actor.nameplate = create(actor, now);
    }
    if (nameplate.nickname !== nickname) {
      nameplate.nickname = nickname;
      nameplate.text = presenceNickname(nickname);
      setText(nameplate.label, localString(nameplate.text));
    }
    if (!nameplate.text) {
      setVisible(nameplate, false);
      return;
    }
    const height = Math.max(1, Math.round(distance / 2));
    if (nameplate.height !== height) {
      nameplate.height = height;
      setCharacterSize(nameplate.label, .015 + height * .007);
    }
    const anchored = !nameplate.head.isNull() && unity.alive(nameplate.head);
    unity.getPosition(anchored ? nameplate.head : nameplate.owner, position);
    position.add(4).writeFloat(position.add(4).readFloat() + (anchored ? .13 : 2.10));
    setPose(nameplate.transform, position, rotation);
    setVisible(nameplate, true);
  }

  function dispose(actor) {
    const nameplate = actor.nameplate;
    if (!nameplate) return;
    actor.nameplate = null;
    setVisible(nameplate, false);
    if (unity.alive(nameplate.object)) unity.destroy(nameplate.object);
    nameplate.handles.forEach(handle => unity.release(handle));
  }

  return { render, dispose };
}
