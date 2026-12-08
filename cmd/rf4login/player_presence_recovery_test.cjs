const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const script = fs.readFileSync(path.join(__dirname, 'player_presence_patch.js'), 'utf8');
const entry = 'setInterval(poll, 125);';
assert.ok(script.includes(entry));
const instrumented = script.replace(entry, 'globalThis.seed = (api, pose) => { unity = api; local = pose; mainThread = 1; }; ' + entry);
const level = 'level_012_north_sea';

function createHarness() {
  let now = 1000, poll, calls = 0;
  const hooks = [], logs = [], responses = [], requests = [], timers = new Map();
  const address = {
    add() { return this; }, getExportByName() { return this; }, readFloat: () => 0,
    isNull: () => false, equals: () => true, writeFloat() {},
  };
  address.base = address;
  const context = vm.createContext({
    Process: { getModuleByName: () => address },
    Interceptor: { attach(_, cb) { hooks.push(cb); } },
    NativeFunction: function () { return () => {}; },
    Memory: { alloc: () => address },
    TextDecoder,
    presenceNorthSea: level,
    presenceYaw: () => 0,
    presenceMapPose: pose => pose,
    presenceMotionPose: motion => motion,
    updatePresenceMotion(actor, pose) { actor.motion = { ...pose, speed: 0 }; },
    initializePresenceReels() {}, initializePresenceBobbers() {}, initializePresenceTerminalTackle() {},
    setInterval(callback) { poll = callback; },
    setTimeout(callback, delay) { timers.set(callback, now + delay); return callback; },
    clearTimeout(callback) { timers.delete(callback); },
    Date: { now: () => now },
    Socket: {
      async connect() {
        calls++;
        const response = responses.shift();
        return {
          output: { async writeAll(data) { requests.push(JSON.parse(Buffer.from(data))); } },
          input: {
            async read() {
              if (response === 'timeout') return new Promise(() => {});
              return Buffer.from(JSON.stringify(response ?? { peers: [] }) + '\n');
            },
          },
          async close() {},
        };
      },
    },
    console: { log() {} },
    report(stage, detail) { logs.push({ stage, detail }); },
  });
  vm.runInContext(instrumented, context);
  vm.runInContext('installPlayerPresence({ port: 1, key: "" }, report)', context);
  const unity = {
    create: () => address,
    show() {}, setDisplayOnly() {}, apply() {}, moveSpeed() {}, destroy() {}, updateWorld() {},
    alive: () => true, sceneOf: () => ({ level, handle: 1 }), gameObject: () => address,
    localPosition: point => point, transform: () => address, heading: () => address,
    getPosition() {}, getRotation() {}, pose: address,
  };
  return {
    unity, logs, responses, requests, poll,
    get calls() { return calls; },
    seed() {
      context.seed(unity, { at: now, level, sceneHandle: 1, fisher: address, pose: { x: 1, y: 2, z: 3, yaw: 0 } });
    },
    sample() { hooks[0].onLeave.call({ threadId: 1, fisher: address }); },
    render() { hooks[1].onLeave.call({ threadId: 1 }); },
    advance(ms) {
      now += ms;
      for (const [callback, deadline] of timers) {
        if (now >= deadline) { timers.delete(callback); callback(); }
      }
    },
  };
}

test('the client samples again after a scene read fails', async () => {
  const h = createHarness();
  h.seed();
  const sceneOf = h.unity.sceneOf;
  h.unity.sceneOf = () => { throw Error('temporary scene failure'); };
  h.sample();
  await h.poll();
  assert.equal(h.calls, 0);
  assert.match(h.logs[0].detail, /500 ms.*temporary scene failure/);
  h.unity.sceneOf = sceneOf;
  h.advance(500);
  h.sample();
  await h.poll();
  assert.equal(h.calls, 1);
  assert.equal(h.logs[1].stage, '位置采集恢复');
});

test('a failed remote actor leaves synchronization and the next actor working', async () => {
  const h = createHarness();
  h.seed();
  let created = 0, shown = 0;
  const twoPeers = { peers: [1, 2].map(uid => ({ uid, x: 1, y: 2, z: 3, yaw: 0 })) };
  const create = h.unity.create;
  h.unity.create = () => {
    if (++created === 1) throw Error('temporary actor failure');
    return create();
  };
  h.unity.show = () => { shown++; };
  h.responses.push(twoPeers, twoPeers, twoPeers);
  await h.poll();
  h.render();
  assert.equal(shown, 0);
  assert.equal(h.logs[0].stage, '创建角色失败');
  h.advance(125);
  h.seed();
  await h.poll();
  h.render();
  assert.equal(shown, 1);
  h.advance(2000);
  h.seed();
  await h.poll();
  h.render();
  assert.equal(shown, 2);
  assert.equal(h.calls, 3);
});

test('a render-loop exception does not delay the next position request', async () => {
  const h = createHarness();
  h.seed();
  const updateWorld = h.unity.updateWorld;
  h.unity.updateWorld = () => { throw Error('temporary world failure'); };
  h.render();
  await h.poll();
  assert.equal(h.calls, 1);
  assert.equal(h.logs[0].stage, '角色显示失败');
  h.advance(500);
  h.seed();
  h.unity.updateWorld = updateWorld;
  h.render();
  assert.equal(h.logs[1].stage, '角色显示恢复');
});

test('a timed-out local exchange backs off and then polls again', async () => {
  const h = createHarness();
  h.seed();
  h.responses.push('timeout');
  const stalled = h.poll();
  h.advance(1800);
  await stalled;
  assert.match(h.logs[0].detail, /500 ms.*超时/);
  h.seed();
  await h.poll();
  assert.equal(h.calls, 1);
  h.advance(500);
  h.seed();
  await h.poll();
  assert.equal(h.calls, 2);
  assert.equal(h.logs[1].stage, '位置同步恢复');
});

test('the client reports its held fishing rod only to a gateway that advertises support', async () => {
  const h = createHarness();
  const rod = 'a'.repeat(32);
  let held = rod;
  h.unity.placedRods = { heldGUID: () => held };
  h.unity.fishing = {};
  h.seed();
  h.responses.push({ peers: [], fishingVisuals: true, fishingRodInput: true });
  await h.poll();
  assert.equal(h.requests[0].presence.fishingRod, undefined);

  h.advance(500);
  h.sample();
  h.responses.push({ syncError: '联机网关返回 HTTP 400' });
  await h.poll();
  assert.equal(h.requests[1].presence.fishingRod, rod);

  h.advance(500);
  h.sample();
  h.responses.push({ peers: [], fishingVisuals: true, fishingRodInput: true });
  await h.poll();
  assert.equal(h.requests[2].presence.fishingRod, undefined);

  held = '';
  h.advance(500);
  h.sample();
  await h.poll();
  assert.equal(h.requests[3].presence.fishingRod, '');
});

test('a live fish target keeps the held line sampling through the animation gap', async () => {
  const h = createHarness();
  const target = { id: 'a'.repeat(32) };
  const layout = { peers: [{ uid: 2 }], fishingVisuals: true, detailedFishingLines: true };
  const samples = [];
  h.unity.fishing = {
    clearSource() {},
    sample(_, _origin, _now, options) {
      samples.push(options.lineVisible);
      return options.lineVisible ? { line: [[1, 2, 3], [3, 2, 1]] } : undefined;
    },
  };
  h.seed();
  h.responses.push({ ...layout, fishTarget: target });
  await h.poll();

  h.advance(500);
  h.sample();
  h.responses.push({ ...layout, fishTarget: { ...target, landed: true } });
  await h.poll();
  assert.deepEqual(samples, [true]);
  assert.deepEqual(h.requests[1].presence.fishing.line, [[1, 2, 3], [3, 2, 1]]);

  h.advance(500);
  h.sample();
  await h.poll();
  assert.deepEqual(samples, [true, false]);
  assert.equal(h.requests[2].presence.fishing, undefined);
});

test('a disabled gateway route is checked again after a longer delay', async () => {
  const h = createHarness();
  h.seed();
  h.responses.push({ disabled: true, peers: [] });
  await h.poll();
  assert.match(h.logs[0].detail, /30000 ms/);
  h.advance(29999);
  h.seed();
  await h.poll();
  assert.equal(h.calls, 1);
  h.advance(1);
  h.seed();
  await h.poll();
  assert.equal(h.calls, 2);
  assert.equal(h.logs[1].stage, '位置同步恢复');
});
