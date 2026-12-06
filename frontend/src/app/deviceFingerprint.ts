// Persistent, client-owned device fingerprint.
//
// The backend's device identity used to be anchored ONLY in an HttpOnly cookie
// (`e2ee-chat.device`). When that cookie was lost (privacy clearing, Safari ITP
// 7-day cap, SameSite/Secure mismatches behind proxies, etc.) the server would
// unconditionally mint a brand-new device row on the next login — so the same
// physical device, logging in at different times, accumulated many "ghost"
// devices. That broke E2EE because each ghost device needs its own approved
// prekey bundle / ratchet session.
//
// To give the device a stable anchor that survives cookie loss, we persist a
// fingerprint in localStorage and report it on login via the X-Device-Id
// header. The backend prefers this (validated) value, so repeat logins from the
// same browser profile reuse the same device row.

const DEVICE_ID_STORAGE_KEY = 'e2ee-chat.device-id';

// Must satisfy the backend's normalizeDeviceID pattern: ^[A-Za-z0-9_-]{8,128}$
const DEVICE_ID_PATTERN = /^[A-Za-z0-9_-]{8,128}$/;

function generateDeviceID(): string {
  const bytes = new Uint8Array(18);
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i += 1) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  // base64url without padding -> matches [A-Za-z0-9_-].
  let binary = '';
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function readStoredDeviceID(): string | null {
  try {
    const stored = localStorage.getItem(DEVICE_ID_STORAGE_KEY);
    if (stored && DEVICE_ID_PATTERN.test(stored)) {
      return stored;
    }
  } catch {
    // localStorage may be unavailable (private mode, disabled storage).
  }
  return null;
}

function writeStoredDeviceID(deviceID: string): void {
  try {
    localStorage.setItem(DEVICE_ID_STORAGE_KEY, deviceID);
  } catch {
    // Best-effort; if storage is unavailable we fall back to a session value.
  }
}

/**
 * Returns a stable device fingerprint for this browser profile, creating and
 * persisting one on first use. Reported to the backend on login so the same
 * device is reused across sessions even if the device cookie is lost.
 */
export function getPersistentDeviceID(): string {
  const existing = readStoredDeviceID();
  if (existing) {
    return existing;
  }
  const created = generateDeviceID();
  writeStoredDeviceID(created);
  return created;
}

/**
 * Aligns the persisted fingerprint with the authoritative device id returned by
 * the backend after login/session, so future logins keep reporting the value
 * the server actually settled on.
 */
export function syncPersistentDeviceID(deviceID: string | null | undefined): void {
  if (typeof deviceID !== 'string') {
    return;
  }
  const trimmed = deviceID.trim();
  if (!DEVICE_ID_PATTERN.test(trimmed)) {
    return;
  }
  if (trimmed !== readStoredDeviceID()) {
    writeStoredDeviceID(trimmed);
  }
}
