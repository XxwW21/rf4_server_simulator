/* global Memory */

const presenceNorthSea = 'level_012_north_sea';

function initializePresenceWorld(bind, klass, assembly) {
  const findField = bind('class_get_field_from_name', 'pointer', ['pointer', 'pointer']);
  const staticValue = bind('field_static_get_value', 'void', ['pointer', 'pointer']);
  const worldValue = Memory.alloc(12);
  let worldField, offset = [0, 0, 0], shifted = false, revision = 0;

  return {
    updateWorld(level) {
      if (level !== presenceNorthSea && !shifted) return;
      let next = [0, 0, 0];
      if (level === presenceNorthSea) {
        if (!worldField) {
          const shifter = klass(assembly, 'RF4.Client.FishingScene', 'WorldShifter');
          worldField = findField(shifter, Memory.allocUtf8String('worldOffset'));
          if (worldField.isNull()) throw Error('挪威海坐标原点不可用');
        }
        staticValue(worldField, worldValue);
        next = [0, 4, 8].map(i => worldValue.add(i).readFloat());
        if (!next.every(v => Number.isFinite(v) && Math.abs(v) < 20000)) throw Error('挪威海坐标原点异常');
      }
      if (next.some((v, i) => v !== offset[i])) {
        offset = next;
        shifted = next.some(v => v !== 0);
        revision++;
      }
    },
    worldRevision: () => revision,
    // The stock shifter applies this same signed offset to scene objects.
    canonicalPosition: position => shifted ? position.map((v, i) => v - offset[i]) : position,
    localPosition: position => shifted ? position.map((v, i) => v + offset[i]) : position,
  };
}

function presenceYaw([x, y, z, w]) {
  return Math.atan2(2 * (w * y + x * z), 1 - 2 * (y * y + z * z)) * 180 / Math.PI;
}

function presenceMapPose(pose, toCanonical) {
  [pose.x, pose.y, pose.z] = toCanonical([pose.x, pose.y, pose.z]);
  for (const object of pose.objects ?? []) {
    object.position = toCanonical(object.position);
    if (object.groundRest) object.groundRest.position = toCanonical(object.groundRest.position);
    if (object.fishing?.line) object.fishing.line = object.fishing.line.map(toCanonical);
    if (object.fishing?.belowFloat) object.fishing.belowFloat = object.fishing.belowFloat.map(toCanonical);
    if (object.fishing?.bottomLeader) object.fishing.bottomLeader = object.fishing.bottomLeader.map(toCanonical);
    for (const part of object.terminal ?? []) part.position = toCanonical(part.position);
  }
  const fishing = pose.fishing;
  if (fishing?.line) fishing.line = fishing.line.map(toCanonical);
  if (fishing?.belowFloat) fishing.belowFloat = fishing.belowFloat.map(toCanonical);
  if (fishing?.bottomLeader) fishing.bottomLeader = fishing.bottomLeader.map(toCanonical);
  if (fishing?.fish) fishing.fish.position = toCanonical(fishing.fish.position);
  const bobber = pose.tackle?.bobber;
  if (bobber) {
    bobber.position = toCanonical(bobber.position);
    if (bobber.render) bobber.render.position = toCanonical(bobber.render.position);
  }
  for (const part of pose.tackle?.terminal ?? []) part.position = toCanonical(part.position);
  return pose;
}

function rotatePresenceVector([x, y, z], [qx, qy, qz, qw]) {
  const tx = 2 * (qy * z - qz * y);
  const ty = 2 * (qz * x - qx * z);
  const tz = 2 * (qx * y - qy * x);
  return [x + qw * tx + qy * tz - qz * ty, y + qw * ty + qz * tx - qx * tz,
    z + qw * tz + qx * ty - qy * tx];
}

function presenceBoatLocalPose(peer, boat) {
  const [bx, by, bz] = boat.position;
  const [qx, qy, qz, qw] = boat.rotation;
  const [x, y, z] = rotatePresenceVector([peer.x - bx, peer.y - by, peer.z - bz], [-qx, -qy, -qz, qw]);
  return { x, y, z, yaw: (peer.yaw - presenceYaw(boat.rotation) + 360) % 360 };
}

function presenceBoatWorldPose(peer, boat) {
  const [bx, by, bz] = boat.position;
  const [x, y, z] = rotatePresenceVector([peer.x, peer.y, peer.z], boat.rotation);
  return { x: x + bx, y: y + by, z: z + bz, yaw: (peer.yaw + presenceYaw(boat.rotation) + 360) % 360 };
}

function presenceRentalBoatStance(pose, model) {
  if (model !== 'wood_boat_rent') return null;
  // level5 / wood_boat_rent: the original fisher_place and fisher_place_stand.
  if (Math.hypot(pose.x - .035, pose.y + .730645, pose.z + 1.616) < .6) return 'seated';
  if (Math.hypot(pose.x - .001, pose.y + .093, pose.z + .231) < .6) return 'standing';
  return null;
}

function presenceBoatWalkableDeck(boat, stance) {
  return stance === 'standing' && (boat?.model === 'sb_tour25_ticket' || boat?.model === 'altea_ab_520_ticket');
}

function updatePresenceMotion(actor, peer, now) {
  const previous = actor.motion;
  let next = { x: peer.x, y: peer.y, z: peer.z, yaw: peer.yaw };
  if (!previous) {
    actor.motion = { from: next, destination: next, at: now, duration: 0, speed: 0 };
    return;
  }

  const { destination } = previous;
  const dx = next.x - destination.x, dz = next.z - destination.z;
  const distance = Math.hypot(dx, dz);
  const turn = Math.abs((next.yaw - destination.yaw + 540) % 360 - 180);
  if (distance < .015 && Math.abs(next.y - destination.y) < .015 && turn < .25) {
    // Stationary samples should not restart the interpolation or walk cycle.
    if (previous.speed === 0) return;
    next = destination;
  }

  const elapsed = (now - actor.at) / 1000;
  const from = presenceMotionPose(previous, now);
  const catchUp = elapsed > 0 && elapsed < .7 && Math.hypot(next.x - from.x, next.y - from.y, next.z - from.z) <= 3;
  const speed = distance >= .015 && elapsed > 0 && elapsed < .7 ? distance / elapsed : 0;
  actor.motion = { from, destination: next, at: now, duration: catchUp ? Math.min(140, elapsed * 1000) : 0,
    speed: catchUp && speed <= 7 ? speed : 0 };
}

function presenceMotionPose(motion, now) {
  const { from, destination, at, duration } = motion;
  if (duration === 0 || now >= at + duration) return destination;
  const t = Math.max(0, (now - at) / duration);
  const turn = (destination.yaw - from.yaw + 540) % 360 - 180;
  return {
    x: from.x + (destination.x - from.x) * t,
    y: from.y + (destination.y - from.y) * t,
    z: from.z + (destination.z - from.z) * t,
    yaw: (from.yaw + turn * t + 360) % 360,
  };
}
