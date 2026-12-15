import test from 'node:test';
import assert from 'node:assert/strict';
import { authErrorMessage } from './authErrors.js';

const t = (key, vars) => (vars ? `${key}:${JSON.stringify(vars)}` : key);

test('maps known server errors to i18n keys', () => {
  assert.equal(authErrorMessage({ response: { status: 401, data: { error: 'invalid credentials' } } }, t, 'x'), 'auth.errors.invalidCredentials');
  assert.equal(authErrorMessage({ response: { status: 400, data: { error: 'username already exists' } } }, t, 'x'), 'auth.errors.usernameTaken');
});

test('rate limit reports minutes to wait', () => {
  const err = { response: { status: 429, data: { retry_after_seconds: 125 } } };
  assert.equal(authErrorMessage(err, t, 'x'), 'auth.errors.tooManyAttempts:{"minutes":3}');
});

test('network failure and unknown errors', () => {
  assert.equal(authErrorMessage(new Error('boom'), t, 'x'), 'auth.errors.network');
  assert.equal(authErrorMessage({ response: { status: 500, data: {} } }, t, 'auth.errors.loginFailed'), 'auth.errors.loginFailed');
  assert.equal(authErrorMessage({ response: { status: 400, data: { error: 'Key: x' } } }, t, 'f'), 'Key: x');
});
