const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const code = fs.readFileSync(path.join(__dirname, 'player_presence_fishing.js'), 'utf8');
const { simplify, receive, pose, attach } = vm.runInNewContext(code + `
  ({simplify: simplifyPresenceLine, receive: receivePresenceLine,
    pose: presenceLinePose, attach: attachPresenceLine})
`, {});

test('adaptive selection keeps endpoints and narrow bends within either point limit', () => {
  const points = Array.from({length: 64}, (_, i) => [i, 0, 0]);
  assert.equal(simplify(points, 16).length, 2);
  points[13][1] = 5;
  const reduced = simplify(points, 8);
  assert.equal(reduced[0], points[0]);
  assert.equal(reduced.at(-1), points.at(-1));
  assert.ok(reduced.includes(points[13]));
  const rough = points.map(([x]) => [x, x % 2, 0]);
  assert.equal(simplify(rough, 8).length, 8);
  assert.equal(simplify(rough, 16).length, 16);
});

test('transition retains sharp bends when the next packet has fewer vertices', () => {
  const curled = [[0, 0, 0], [1, 3, 0], [3, 0, 0]];
  const straight = [[0, 0, 0], [3, 0, 0]];
  const first = receive(null, curled, 100);
  first.shown = pose(first, 100);
  const second = receive(first, straight, 225);
  assert.equal(pose(second, 225)[1][1], 3);
  assert.equal(pose(second, 287.5)[1][1], 1.5);
  assert.equal(pose(second, 350), straight);
  assert.equal(receive(second, straight, 350), second);
});

test('detailed paths settle exactly on their transmitted geometry', () => {
  const points = Array.from({length: 16}, (_, i) => [i, Math.sin(i), 0]);
  const first = receive(null, points, 0);
  assert.equal(pose(first, 0), points);
  assert.equal(receive(first, points.concat([[16, 0, 0]]), 125), null);
  const firstLine = [[0, 0, 0], [30, 0, 0]];
  const moved = [0, 1, 0];
  const attached = attach(firstLine, moved);
  assert.equal(attached[0], moved);
  assert.equal(attached.at(-1), firstLine.at(-1));
  assert.ok(attached[1][0] < 3);
  assert.ok(attached[1][1] < 1);
});


test('a valid held line renders from its sampled tip when the remote rod has no tip', () => {
  const start = code.indexOf('  function lineFrame(');
  const end = code.indexOf('  function frameLines(', start);
  assert.ok(start >= 0 && end > start);
  const create = vm.runInNewContext(code + '\n(unity, lines) => {\n' +
    code.slice(start, end) + '\nreturn lineFrame; }', {});
  const transmitted = [[1, 2, 3], [3, 1, 2], [6, 0, 1]];
  const drawn = [];
  const frame = create({}, { create: () => ({}), widths() {}, render: (_, path) => drawn.push(path) });
  const actor = { remoteLine: receive(null, transmitted, 0) };
  frame(actor, 0, { state: 'remoteLine', display: 'fishingLine' }, null, null, false);
  assert.deepEqual(drawn, [transmitted]);
});

function fishingSourceHarness() {
  const source = fs.readFileSync(path.join(__dirname, 'player_presence_fishing_source.js'), 'utf8');
  // Leave the scene sampling logic intact. Supply the native readers with small in-memory objects.
  const start = source.indexOf("  const sceneNS");
  const end = source.indexOf("  function clearFish");
  assert.ok(start >= 0 && end > start);
  const mocked = source.slice(0, start) + `
    const {
      heldSet, fishOwner, fishBody, fishState, fishDescription, fishProp,
      active, goTransform, arrayObjects, findAll, nameOf, getChild, lossyScale,
      setClass, objectClass, isAssignable, fishType, assetType, fishGUIDOffset,
      position, rotation, transformed,
    } = visual;
    let found, searchAt = 0, previousSet, previousTarget, lastFishPose;
  ` + source.slice(end);

  const address = fields => ({
    ...fields, isNull: () => false, equals(other) { return this === other; },
  });
  const nil = { isNull: () => true };
  const buffer = () => ({ add(i) { return { readFloat: () => this.values[i / 4] }; } });
  const position = buffer(), rotation = buffer(), transformed = buffer();
  let held = address({}), objects = [];
  const fisher = {};
  const origin = { x: 1, y: 2, z: 3 };
  const visual = {
    heldSet: () => held, fishOwner: fish => fish.owner, fishBody: fish => fish.body,
    fishState: fish => fish, fishDescription: fish => fish.description, fishProp: () => nil,
    active: body => body.active, goTransform: body => body, arrayObjects: items => items,
    findAll: () => objects, nameOf: body => body.name, getChild: () => address({}),
    lossyScale(_, buffer) { buffer.values = [1, 1, 1]; },
    objectClass: object => object, isAssignable: () => true, fishGUIDOffset: 0,
    position, rotation, transformed,
  };
  const unity = {
    alive: () => true, retain: object => object, release() {},
    getPosition(body, buffer) { buffer.values = body.position; },
    getRotation(_, buffer) { buffer.values = [0, 0, 0, 1]; },
  };
  const initialize = vm.runInNewContext(code + '\n' + mocked + '\ninitializePresenceFishingSource', {});
  const sampler = initialize(null, null, null, null, unity, visual);
  return {
    addFish(hex) {
      const bytes = Uint8Array.from({length: 16}, () => parseInt(hex, 16));
      const body = address({ active: true, position: [1, 2, 3], name: 'perch_m(Clone)' });
      const description = address({ add: () => ({readByteArray: () => bytes.buffer}) });
      objects.push(address({ owner: held, body, description }));
      return { id: hex.repeat(16), body };
    },
    unslotRod() { held = nil; },
    sample(time, fishTarget, activeFight = false) {
      return sampler.sample(fisher, origin, time, { fishTarget, activeFight, lineVisible: false })?.fish;
    },
  };
}

test('sampler switches to the exact new ordinary fish before the old model leaves', () => {
  const s = fishingSourceHarness();
  const old = s.addFish('11');
  assert.equal(s.sample(1, {id: old.id}).id, old.id);
  const next = s.addFish('22');
  assert.equal(s.sample(2, {id: next.id}).id, next.id);
  assert.equal(s.sample(3, {id: '33'.repeat(16)}), undefined);
});

test('landed fish remains visible without a held set until the target clears', () => {
  const s = fishingSourceHarness();
  const {id, body} = s.addFish('11');
  assert.equal(s.sample(1, {id}).id, id);
  s.unslotRod();
  body.position = [2, 4, 6];
  const landed = {id, landed: true};
  const sample = s.sample(2, landed);
  assert.deepEqual(Array.from(sample.position), [2, 4, 6]);
  body.active = false;
  assert.equal(s.sample(3, landed), sample);
  assert.equal(s.sample(4, null), undefined);
  assert.equal(s.sample(5, landed), undefined);
});

test('only servers without a fish target field use the original held-set fallback', () => {
  const s = fishingSourceHarness();
  const {id} = s.addFish('11');
  assert.equal(s.sample(1, undefined, true).id, id);
  assert.equal(s.sample(2, null, true), undefined);
});
