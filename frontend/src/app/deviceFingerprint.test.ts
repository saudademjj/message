import { beforeEach, describe, expect, it } from 'vitest';
import { getPersistentDeviceID, syncPersistentDeviceID } from './deviceFingerprint';

const DEVICE_ID_STORAGE_KEY = 'e2ee-chat.device-id';
const DEVICE_ID_PATTERN = /^[A-Za-z0-9_-]{8,128}$/;

describe('deviceFingerprint', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('generates a backend-compatible id on first use', () => {
    const id = getPersistentDeviceID();
    expect(DEVICE_ID_PATTERN.test(id)).toBe(true);
    expect(localStorage.getItem(DEVICE_ID_STORAGE_KEY)).toBe(id);
  });

  it('returns a stable id across repeated calls (same device across logins)', () => {
    const first = getPersistentDeviceID();
    const second = getPersistentDeviceID();
    expect(second).toBe(first);
  });

  it('reuses a previously persisted id', () => {
    const first = getPersistentDeviceID();
    // Simulate a brand-new module session reading existing storage.
    const second = getPersistentDeviceID();
    expect(second).toBe(first);
    expect(localStorage.getItem(DEVICE_ID_STORAGE_KEY)).toBe(first);
  });

  it('adopts the backend authoritative device id via sync', () => {
    getPersistentDeviceID();
    const serverID = 'Server_Device_Id_123456';
    syncPersistentDeviceID(serverID);
    expect(localStorage.getItem(DEVICE_ID_STORAGE_KEY)).toBe(serverID);
    expect(getPersistentDeviceID()).toBe(serverID);
  });

  it('ignores invalid server-provided ids', () => {
    const original = getPersistentDeviceID();
    syncPersistentDeviceID('bad id with spaces!');
    syncPersistentDeviceID('');
    syncPersistentDeviceID(null);
    syncPersistentDeviceID(undefined);
    expect(localStorage.getItem(DEVICE_ID_STORAGE_KEY)).toBe(original);
  });
});
