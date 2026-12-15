import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { TASK_ROW_COMPLETE_EXIT_MS } from './taskListConstants.js';
import { getTaskCompletionStageDelay, prefersReducedMotion } from './taskCompletionMotion.js';

const cssPath = fileURLToPath(new URL('../index.css', import.meta.url));

test('completion staging skips the delay when reduced motion is preferred', () => {
  const previousWindow = globalThis.window;
  globalThis.window = {
    matchMedia: () => ({ matches: true }),
  };

  try {
    assert.equal(prefersReducedMotion(), true);
    assert.equal(getTaskCompletionStageDelay(), 0);
  } finally {
    if (typeof previousWindow === 'undefined') delete globalThis.window;
    else globalThis.window = previousWindow;
  }
});

test('completion staging keeps the animation duration by default', () => {
  const previousWindow = globalThis.window;
  globalThis.window = {
    matchMedia: () => ({ matches: false }),
  };

  try {
    assert.equal(prefersReducedMotion(), false);
    assert.equal(getTaskCompletionStageDelay(), TASK_ROW_COMPLETE_EXIT_MS);
  } finally {
    if (typeof previousWindow === 'undefined') delete globalThis.window;
    else globalThis.window = previousWindow;
  }
});

test('completion exit collapses the row in place, quickly and without a bounce', async () => {
  const css = await readFile(cssPath, 'utf8');
  const animationStart = css.indexOf('@keyframes task-row-complete-exit');
  const animationEnd = css.indexOf('}\n}', animationStart);
  const animation = animationStart >= 0 && animationEnd > animationStart
    ? css.slice(animationStart, animationEnd)
    : '';

  // Fades and collapses from the measured row height, so rows below close
  // the gap instead of jumping when the row is removed.
  assert.match(animation, /opacity: 0;/);
  assert.match(animation, /height: var\(--task-row-exit-h/);
  assert.match(animation, /height: 0;/);
  assert.ok(TASK_ROW_COMPLETE_EXIT_MS <= 150);
  const rule = css.slice(css.indexOf('.task-row-animate-complete-exit {'));
  assert.match(rule.slice(0, rule.indexOf('}')), /animation: task-row-complete-exit 0\.12s/);
});
