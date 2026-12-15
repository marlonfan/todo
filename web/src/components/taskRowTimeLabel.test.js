import test from 'node:test';
import assert from 'node:assert/strict';
import { formatTaskRowTimeLabel } from './taskRowTimeLabel.js';

const opts = { timezoneName: 'Asia/Shanghai', todayLabel: '今天', tomorrowLabel: '明天', reference: '2026-12-15T10:00:00+08:00' };

test('row time label shows relative day with clock like the macOS client', () => {
  assert.equal(formatTaskRowTimeLabel('2026-12-15T13:00:00Z', opts), '今天 21:00');
  assert.equal(formatTaskRowTimeLabel('2026-12-16T02:00:00Z', opts), '明天 10:00');
  assert.equal(formatTaskRowTimeLabel('2026-12-13T01:00:00Z', opts), '12/13 09:00');
  assert.equal(formatTaskRowTimeLabel('2027-01-03T01:00:00Z', opts), '2027/01/03');
});

test('row time label drops the clock for all-day tasks and handles empty values', () => {
  assert.equal(formatTaskRowTimeLabel('2026-12-15T00:00:00+08:00', { ...opts, allDay: true }), '今天');
  assert.equal(formatTaskRowTimeLabel('2026-12-20T00:00:00+08:00', { ...opts, allDay: true }), '12/20');
  assert.equal(formatTaskRowTimeLabel('', opts), '');
  assert.equal(formatTaskRowTimeLabel('not a date', opts), '');
});
