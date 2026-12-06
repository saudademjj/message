import {
  __resetResyncRecoveryStoreForTests,
  clearResyncRequest,
  rememberResyncRequest,
  shouldCooldownResyncRequest,
} from './resyncRecoveryStore';

describe('resyncRecoveryStore', () => {
  beforeEach(() => {
    __resetResyncRecoveryStoreForTests();
    vi.restoreAllMocks();
  });

  afterEach(() => {
    __resetResyncRecoveryStoreForTests();
    vi.restoreAllMocks();
  });

  it('enforces the base cooldown for duplicate requests', () => {
    const nowSpy = vi.spyOn(Date, 'now');
    nowSpy.mockReturnValue(2_000_000_000_000);

    rememberResyncRequest(100, 7, 200, 'device-a', 300);
    expect(shouldCooldownResyncRequest(100, 7, 200, 'device-a', 300)).toBe(true);

    // After the base cooldown (30s) a single-attempt entry is eligible again.
    nowSpy.mockReturnValue(2_000_000_000_000 + 31 * 1000);
    expect(shouldCooldownResyncRequest(100, 7, 200, 'device-a', 300)).toBe(false);
  });

  it('keys the cooldown by sender device (different devices are independent)', () => {
    const nowSpy = vi.spyOn(Date, 'now');
    nowSpy.mockReturnValue(1_700_000_000_000);

    rememberResyncRequest(100, 7, 200, 'device-a', 300);
    expect(shouldCooldownResyncRequest(100, 7, 200, 'device-a', 300)).toBe(true);
    // A different sender device for the same message is not cooled down.
    expect(shouldCooldownResyncRequest(100, 7, 200, 'device-b', 300)).toBe(false);
  });

  it('applies exponential backoff after repeated attempts', () => {
    const nowSpy = vi.spyOn(Date, 'now');
    let now = 1_600_000_000_000;
    nowSpy.mockImplementation(() => now);

    // Attempt 1
    rememberResyncRequest(1, 2, 3, 'd', 4);
    // Attempt 2 (still within tracking) escalates the cooldown beyond the base.
    now += 31 * 1000;
    rememberResyncRequest(1, 2, 3, 'd', 4);

    // 31s after the second attempt: base cooldown would have expired, but the
    // escalated backoff keeps it cooling down.
    now += 31 * 1000;
    expect(shouldCooldownResyncRequest(1, 2, 3, 'd', 4)).toBe(true);
  });

  it('clears request cooldown explicitly', () => {
    rememberResyncRequest(101, 8, 201, 'device-x', 301);
    expect(shouldCooldownResyncRequest(101, 8, 201, 'device-x', 301)).toBe(true);

    clearResyncRequest(101, 8, 201, 'device-x', 301);
    expect(shouldCooldownResyncRequest(101, 8, 201, 'device-x', 301)).toBe(false);
  });

  it('drops cooldown entries when reset is requested', () => {
    rememberResyncRequest(102, 9, 202, 'device-y', 302);
    __resetResyncRecoveryStoreForTests();

    expect(shouldCooldownResyncRequest(102, 9, 202, 'device-y', 302)).toBe(false);
  });
});
