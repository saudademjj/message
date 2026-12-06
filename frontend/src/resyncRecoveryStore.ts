type ResyncDedupeSnapshot = Record<string, number>;
type ResyncAttemptSnapshot = Record<string, number>;

const STORAGE_KEY = 'e2ee-chat:resync-recovery-dedupe:v2';
const ATTEMPT_STORAGE_KEY = 'e2ee-chat:resync-recovery-attempts:v1';
// Exponential backoff caps so an unrecoverable message stops being re-requested
// forever (prevents a slow infinite retry / request storm). After this many
// attempts the message is only retried on a long interval.
const MAX_TRACKED_ATTEMPTS = 6;
const BACKOFF_BASE_MS = 30 * 1000;
const BACKOFF_MAX_MS = 15 * 60 * 1000;
const MAX_ENTRIES = 3000;

const dedupeCache = new Map<string, number>();
const attemptCache = new Map<string, number>();
let loaded = false;

function canUseStorage(): boolean {
  return typeof window !== 'undefined' && typeof window.localStorage !== 'undefined';
}

// Key now includes the sender DEVICE dimension so it is consistent with the
// in-flight pending-request key (which is keyed per sender device). Previously
// the cooldown ignored the device while the pending map ignored the user, so
// the two guards disagreed and per-device recovery could not be distinguished.
function buildKey(
  userID: number,
  roomID: number,
  senderUserID: number,
  senderDeviceID: string,
  messageID: number,
): string {
  const device = senderDeviceID.trim() || '*';
  return `${userID}:${roomID}:${senderUserID}:${device}:${messageID}`;
}

function loadFromStorage(): void {
  if (loaded || !canUseStorage()) {
    loaded = true;
    return;
  }
  loaded = true;
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw) as ResyncDedupeSnapshot;
      if (parsed && typeof parsed === 'object') {
        for (const [key, value] of Object.entries(parsed)) {
          if (Number.isFinite(value) && value > 0) {
            dedupeCache.set(key, Number(value));
          }
        }
      }
    }
  } catch {
    // Ignore storage read failures.
  }
  try {
    const rawAttempts = window.localStorage.getItem(ATTEMPT_STORAGE_KEY);
    if (rawAttempts) {
      const parsed = JSON.parse(rawAttempts) as ResyncAttemptSnapshot;
      if (parsed && typeof parsed === 'object') {
        for (const [key, value] of Object.entries(parsed)) {
          if (Number.isFinite(value) && value > 0) {
            attemptCache.set(key, Number(value));
          }
        }
      }
    }
  } catch {
    // Ignore storage read failures.
  }
}

function persistToStorage(): void {
  if (!canUseStorage()) {
    return;
  }
  try {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(Object.fromEntries(dedupeCache.entries())));
    window.localStorage.setItem(ATTEMPT_STORAGE_KEY, JSON.stringify(Object.fromEntries(attemptCache.entries())));
  } catch {
    // Ignore storage write failures.
  }
}

function effectiveCooldownMs(attempts: number): number {
  const normalized = Math.max(1, Math.min(attempts, MAX_TRACKED_ATTEMPTS));
  return Math.min(BACKOFF_MAX_MS, BACKOFF_BASE_MS * Math.pow(2, normalized - 1));
}

function prune(nowMs: number): void {
  for (const [key, timestamp] of dedupeCache.entries()) {
    if (nowMs - timestamp > BACKOFF_MAX_MS) {
      dedupeCache.delete(key);
      attemptCache.delete(key);
    }
  }
  if (dedupeCache.size <= MAX_ENTRIES) {
    return;
  }
  const ordered = [...dedupeCache.entries()].sort((left, right) => left[1] - right[1]);
  const removeCount = dedupeCache.size - MAX_ENTRIES;
  for (let index = 0; index < removeCount; index += 1) {
    dedupeCache.delete(ordered[index][0]);
    attemptCache.delete(ordered[index][0]);
  }
}

function isValidTuple(userID: number, roomID: number, senderUserID: number, messageID: number): boolean {
  return (
    Number.isFinite(userID)
    && userID > 0
    && Number.isFinite(roomID)
    && roomID > 0
    && Number.isFinite(senderUserID)
    && senderUserID > 0
    && Number.isFinite(messageID)
    && messageID > 0
  );
}

export function shouldCooldownResyncRequest(
  userID: number,
  roomID: number,
  senderUserID: number,
  senderDeviceID: string,
  messageID: number,
): boolean {
  if (!isValidTuple(userID, roomID, senderUserID, messageID)) {
    return false;
  }
  loadFromStorage();
  const nowMs = Date.now();
  prune(nowMs);
  const key = buildKey(userID, roomID, senderUserID, senderDeviceID, messageID);
  const lastRequestedAt = dedupeCache.get(key);
  if (!lastRequestedAt) {
    return false;
  }
  const attempts = attemptCache.get(key) ?? 1;
  return nowMs - lastRequestedAt < effectiveCooldownMs(attempts);
}

export function rememberResyncRequest(
  userID: number,
  roomID: number,
  senderUserID: number,
  senderDeviceID: string,
  messageID: number,
): void {
  if (!isValidTuple(userID, roomID, senderUserID, messageID)) {
    return;
  }
  loadFromStorage();
  const nowMs = Date.now();
  const key = buildKey(userID, roomID, senderUserID, senderDeviceID, messageID);
  dedupeCache.set(key, nowMs);
  attemptCache.set(key, (attemptCache.get(key) ?? 0) + 1);
  prune(nowMs);
  persistToStorage();
}

export function clearResyncRequest(
  userID: number,
  roomID: number,
  senderUserID: number,
  senderDeviceID: string,
  messageID: number,
): void {
  if (!isValidTuple(userID, roomID, senderUserID, messageID)) {
    return;
  }
  loadFromStorage();
  const key = buildKey(userID, roomID, senderUserID, senderDeviceID, messageID);
  dedupeCache.delete(key);
  attemptCache.delete(key);
  persistToStorage();
}

export function __resetResyncRecoveryStoreForTests(): void {
  dedupeCache.clear();
  attemptCache.clear();
  loaded = false;
  if (!canUseStorage()) {
    return;
  }
  try {
    window.localStorage.removeItem(STORAGE_KEY);
    window.localStorage.removeItem(ATTEMPT_STORAGE_KEY);
  } catch {
    // Ignore storage delete failures.
  }
}
