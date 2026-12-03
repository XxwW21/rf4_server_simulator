/* global Memory, NativeFunction */

function initializePresenceLandVehicles(bind, klass, assembly, _core, unity, visual) {
  const scene = name => klass(assembly, 'RF4.Client.FishingScene', name);
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const fieldOffset = bind('field_get_offset', 'uint64', ['pointer']);
  const objectClass = bind('object_get_class', 'pointer', ['pointer']);
  const findMethod = bind('class_get_method_from_name', 'pointer', ['pointer', 'pointer', 'int']);
  const { typeOf, arrayObjects, findAll, nameOf, active } = visual;
  const position = Memory.alloc(12), rotation = Memory.alloc(16);

  function offset(type, name, expected) {
    const field = findField(type, Memory.allocUtf8String(name));
    if (field.isNull() || fieldOffset(field).toNumber() !== expected) {
      throw Error('原版陆地载具字段变更: ' + name);
    }
    return expected;
  }

  const vehicleOffset = offset(scene('Fisher'), 'fkijcofaebj', 184);
  const seatType = scene('BoatPlaceController');
  const canDriveOffset = offset(seatType, 'allowBoatControl', 48);
  const seatDriverOffset = offset(seatType, 'fisher', 40);
  const anchorMethod = findMethod(seatType, Memory.allocUtf8String('mdggjjgblej'), 0);
  if (anchorMethod.isNull() || anchorMethod.readPointer().isNull()) throw Error('原版陆地载具座位接口不可用');
  // IL2CPP returns this 12-byte Vector3 through an output pointer on Windows x64.
  const getAnchor = new NativeFunction(anchorMethod.readPointer(), 'pointer', ['pointer', 'pointer', 'pointer']);

  const models = new Map([
    ['quad_new', { type: scene('QuadController'), root: 80, driver: 296, seats: 88, index: 152 }],
    ['pickup', { type: scene('PickupController'), root: 296, driver: 344, seats: 424, index: 416 }],
  ]);
  for (const vehicle of models.values()) {
    const { type, root, driver, seats, index } = vehicle;
    offset(type, 'cicmhgacljm', root);
    offset(type, 'jfmehkecolg', driver);
    offset(type, 'boatPlaces', seats);
    offset(type, 'ndebagfmadm', index);
    vehicle.searchType = typeOf(type);
  }

  const read = (buffer, size) => Array.from({ length: size }, (_, i) => buffer.add(i * 4).readFloat());
  const modelOf = object => nameOf(object).replace(/(?:\s*\((?:Clone|\d+)\))+$/i, '').toLowerCase();

  function seatOf(controller, vehicle, fisher) {
    const seats = controller.add(vehicle.seats).readPointer();
    const index = controller.add(vehicle.index).readS32();
    if (seats.isNull() || index < 0 || index >= seats.add(24).readU64().toNumber()) return null;
    const seat = seats.add(32 + index * 8).readPointer();
    if (seat.isNull() || !unity.alive(seat) || seat.add(canDriveOffset).readU8() !== 1) return null;
    const driver = seat.add(seatDriverOffset).readPointer();
    return driver.isNull() || driver.equals(fisher) ? seat : null;
  }

  function sample(fisher) {
    const controller = fisher.add(vehicleOffset).readPointer();
    if (controller.isNull()) return null;
    const actualType = objectClass(controller);
    for (const [model, vehicle] of models) {
      if (!actualType.equals(vehicle.type)) continue;
      if (!unity.alive(controller) || !controller.add(vehicle.driver).readPointer().equals(fisher)) return null;
      const root = controller.add(vehicle.root).readPointer();
      if (root.isNull() || !unity.alive(root)) return null;
      const object = unity.gameObject(root);
      if (object.isNull() || !active(object) || modelOf(object) !== model) return null;
      const seat = seatOf(controller, vehicle, fisher);
      if (!seat) return null;

      unity.getPosition(root, position);
      unity.getRotation(root, rotation);
      const xyz = read(position, 3), quaternion = read(rotation, 4);
      getAnchor(position, seat, anchorMethod);
      const anchor = read(position, 3);
      const length = Math.hypot(...quaternion);
      if (![...xyz, ...anchor].every(Number.isFinite) || !Number.isFinite(length) || length < .5) return null;
      return { model, position: xyz, rotation: quaternion.map(value => value / length), anchor, seated: true };
    }
    return null;
  }

  function createDisplay(sample, now) {
    const vehicle = models.get(sample.model);
    if (!vehicle) return null;
    // Load from the matching scene's typed chassis. Decorative bicycles and
    // replicated visuals have no active stock land-vehicle controller.
    for (const controller of arrayObjects(findAll(vehicle.searchType), 64)) {
      if (!unity.alive(controller)) continue;
      const object = unity.gameObject(controller);
      if (!object.isNull() && active(object) && modelOf(object) === sample.model) {
        return visual.cloneDisplay(object, null, 'Remote land vehicle', undefined, now);
      }
    }
    return null;
  }

  return { sample, createDisplay };
}
