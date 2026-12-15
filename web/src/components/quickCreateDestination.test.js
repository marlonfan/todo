import test from 'node:test';
import assert from 'node:assert/strict';
import { quickCreateDestinationView } from './quickCreateDestination.js';

const tz = 'Asia/Shanghai';
const reference = '2026-12-15T10:00:00+08:00';
const at = (iso) => ({ start_time: new Date(iso).toISOString() });

test('quick-added task that stays in the current view needs no hint', () => {
  assert.equal(quickCreateDestinationView('today', at('2026-12-15T21:00:00+08:00'), tz, reference), '');
  assert.equal(quickCreateDestinationView('inbox', at('2026-12-20T09:00:00+08:00'), tz, reference), '');
  assert.equal(quickCreateDestinationView('upcoming', at('2026-12-18T09:00:00+08:00'), tz, reference), '');
});

test('quick-added task that leaves the current view names where it went', () => {
  assert.equal(quickCreateDestinationView('today', at('2026-12-16T15:00:00+08:00'), tz, reference), 'upcoming');
  assert.equal(quickCreateDestinationView('today', at('2027-01-10T09:00:00+08:00'), tz, reference), 'allTasks');
  assert.equal(quickCreateDestinationView('upcoming', at('2027-01-10T09:00:00+08:00'), tz, reference), 'allTasks');
});
