const assert = require('node:assert/strict');
const { test } = require('node:test');
const { fishHUDRows } = require('./fish_display_hud.js');

test('one rod in hand and no rows when nothing is in use', () => {
  assert.deepEqual(fishHUDRows([]), []);
  assert.deepEqual(fishHUDRows([{ held: true, state: 'idle', fish: [] }]), [
    { label: '1 号竿', state: '待抛投' },
  ]);
});

test('per-hook catch details stay on the right rod and follow the catch state', () => {
  const rows = fishHUDRows([
    { slot: 1, fish: [
      { state: 'hooked', name: '大西洋鳕', weightG: 12345, stamina: 0, grade: 4 },
      { state: 'landed', name: '葛氏鲈塘鳢', weightG: 364, stamina: 29, grade: 3 },
      { state: 'hooked', name: '欧洲鲤', weightG: 1200, grade: 2 },
      { state: 'hooked', name: '欧鳊', weightG: 210, grade: 1 },
    ] },
    { slot: 3, state: 'waiting', fish: [] },
    { fish: [{ state: 'bite', name: '欧洲鲤', weightG: 4800, stamina: 100, grade: 4 }] },
    { fish: [{ state: 'hooked', name: '福袋' }] },
  ]);
  assert.deepEqual(rows, [
    { label: '1 号竿', state: '中鱼', name: '大西洋鳕', weight: '12.345 kg', stamina: '耐力 0%', grade: 4 },
    { label: '', state: '已钓获', name: '葛氏鲈塘鳢', weight: '364 g', grade: 3 },
    { label: '', state: '中鱼', name: '欧洲鲤', weight: '1.200 kg', grade: 2 },
    { label: '', state: '中鱼', name: '欧鳊', weight: '210 g' },
    { label: '3 号竿', state: '等口' },
    { label: '2 号竿', state: '咬口' },
    { label: '4 号竿', state: '中鱼', name: '福袋' },
  ]);
});
