// Maps auth API failures to localized, user-facing messages. The server keeps
// stable English error strings; the UI should never show them raw.
const MESSAGE_KEYS = {
  'invalid credentials': 'auth.errors.invalidCredentials',
  'username already exists': 'auth.errors.usernameTaken',
  'email already exists': 'auth.errors.emailTaken',
};

export function authErrorMessage(err, t, fallbackKey) {
  const response = err?.response;
  if (!response) {
    return t('auth.errors.network');
  }
  if (response.status === 429) {
    const secs = Number(response.data?.retry_after_seconds) || Number(response.headers?.['retry-after']) || 0;
    const minutes = Math.max(1, Math.ceil(secs / 60));
    return t('auth.errors.tooManyAttempts', { minutes });
  }
  const raw = String(response.data?.error || '').trim();
  const key = MESSAGE_KEYS[raw.toLowerCase()];
  if (key) {
    return t(key);
  }
  return raw || t(fallbackKey);
}
