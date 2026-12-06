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
