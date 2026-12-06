import type { CipherPayload } from '../types';
import { DR_MAX_SKIPPED_CACHE } from './constants';

export function requireCryptoSupport(): void {
  if (!window.isSecureContext || !crypto?.subtle) {
    throw new Error('Web Crypto requires HTTPS secure context');
  }
  if (!window.indexedDB) {
    throw new Error('IndexedDB is required for secure key storage');
  }
}

export function toBase64(input: ArrayBuffer | Uint8Array): string {
  const bytes = input instanceof Uint8Array ? input : new Uint8Array(input);
  const chunkSize = 0x8000;
  const parts: string[] = [];
  for (let i = 0; i < bytes.length; i += chunkSize) {
    parts.push(String.fromCharCode(...bytes.subarray(i, i + chunkSize)));
  }
  return btoa(parts.join(''));
}

export function fromBase64(input: string): ArrayBuffer {
  const binary = atob(input);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) {
    bytes[i] = binary.charCodeAt(i);
  }
  return bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
}

export function concatBuffers(...buffers: ArrayBuffer[]): ArrayBuffer {
  const total = buffers.reduce((sum, current) => sum + current.byteLength, 0);
  const merged = new Uint8Array(total);
  let offset = 0;
  for (const buffer of buffers) {
    merged.set(new Uint8Array(buffer), offset);
    offset += buffer.byteLength;
  }
  return merged.buffer;
}

export function createKeyID(): string {
  if (typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  const random = Math.random().toString(16).slice(2, 10);
  return `key-${Date.now()}-${random}`;
}

export function buildRecipientAddress(userID: number, deviceID: string): string {
  return `${Math.floor(userID)}:${deviceID}`;
}

export function parseRecipientAddress(address: string): { userID: number; deviceID: string } | null {
  const parts = address.split(':');
  if (parts.length < 2) {
    return null;
  }
  const userID = Number(parts[0]);
  const deviceID = parts.slice(1).join(':').trim();
  if (!Number.isFinite(userID) || userID <= 0 || !deviceID) {
    return null;
  }
  return { userID: Math.floor(userID), deviceID };
}

export function buildSessionID(
  userID: number,
  localDeviceID: string,
  peerUserID: number,
  peerDeviceID: string,
): string {
  return `${Math.floor(userID)}:${localDeviceID}:${Math.floor(peerUserID)}:${peerDeviceID}`;
}

export function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

export function isCryptoKey(value: unknown): value is CryptoKey {
  return typeof CryptoKey !== 'undefined' && value instanceof CryptoKey;
}

function sortJSON(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map((item) => sortJSON(item));
  }
  if (value && typeof value === 'object') {
    const entries = Object.entries(value as Record<string, unknown>)
      .sort(([left], [right]) => left.localeCompare(right))
      .map(([key, current]) => [key, sortJSON(current)]);
    return Object.fromEntries(entries);
  }
  return value;
}

export function stableJSONStringify(value: unknown): string {
  return JSON.stringify(sortJSON(value));
}

export function normalizeCounter(value: unknown): number {
  const parsed = Number(value);
  if (!Number.isFinite(parsed) || parsed < 0) {
    return 0;
  }
  return Math.floor(parsed);
}

export function sanitizePositiveInt(value: number, fallback: number): number {
  if (!Number.isFinite(value) || value <= 0) {
    return fallback;
  }
  return Math.floor(value);
}

export function activeKeyAgeMs(createdAt: string): number {
  const parsed = Date.parse(createdAt);
  if (!Number.isFinite(parsed)) {
    return Number.MAX_SAFE_INTEGER;
  }
  return Math.max(0, Date.now() - parsed);
}

export function signingKeyFingerprint(jwk: JsonWebKey | null | undefined): string {
  if (!jwk) {
    return '';
  }
  return stableJSONStringify(jwk);
}

export function ratchetKeyFingerprint(jwk: JsonWebKey | null | undefined): string {
  if (!jwk) {
    return '';
  }
  const kty = typeof jwk.kty === 'string' ? jwk.kty : '';
  const crv = typeof jwk.crv === 'string' ? jwk.crv : '';
  const x = typeof jwk.x === 'string' ? jwk.x : '';
  const y = typeof jwk.y === 'string' ? jwk.y : '';
  return `${kty}|${crv}|${x}|${y}`;
}

export function trimSkippedCache(skipped: Record<string, string>): Record<string, string> {
  const entries = Object.entries(skipped);
  if (entries.length <= DR_MAX_SKIPPED_CACHE) {
    return skipped;
  }
  const nextEntries = entries.slice(entries.length - DR_MAX_SKIPPED_CACHE);
  return Object.fromEntries(nextEntries);
}

export function canonicalCipherPayloadForSignature(payload: CipherPayload): string {
  const version = normalizeCounter(payload.version);
  const wrappedEntries = version >= 4
    ? []
    : Object.keys(payload.wrappedKeys)
      .sort((left, right) => left.localeCompare(right))
      .map((recipientID) => {
        const wrapped = payload.wrappedKeys[recipientID];
        const preKeyMessage = wrapped.preKeyMessage
          ? {
              identityKeyJwk: wrapped.preKeyMessage.identityKeyJwk,
              identitySigningPublicKeyJwk: wrapped.preKeyMessage.identitySigningPublicKeyJwk ?? null,
              ephemeralKeyJwk: wrapped.preKeyMessage.ephemeralKeyJwk,
              signedPreKeyId: normalizeCounter(wrapped.preKeyMessage.signedPreKeyId),
              oneTimePreKeyId: wrapped.preKeyMessage.oneTimePreKeyId == null
                ? null
                : normalizeCounter(wrapped.preKeyMessage.oneTimePreKeyId),
              preKeyBundleUpdatedAt: wrapped.preKeyMessage.preKeyBundleUpdatedAt ?? '',
            }
          : null;
        return {
          recipientId: recipientID,
          iv: wrapped.iv,
          wrappedKey: wrapped.wrappedKey,
          recipientAad: wrapped.recipientAad ?? '',
          ratchetDhPublicKeyJwk: wrapped.ratchetDhPublicKeyJwk ?? null,
          preKeyMessage,
          messageNumber: normalizeCounter(wrapped.messageNumber),
          previousChainLength: normalizeCounter(wrapped.previousChainLength),
          sessionVersion: normalizeCounter(wrapped.sessionVersion),
        };
      });

  const doc: Record<string, unknown> = {
    version,
    ciphertext: payload.ciphertext,
    messageIv: payload.messageIv,
    wrappedKeys: wrappedEntries,
    senderPublicKeyJwk: payload.senderPublicKeyJwk,
    senderSigningPublicKeyJwk: payload.senderSigningPublicKeyJwk ?? null,
    contentType: payload.contentType ?? '',
    senderDeviceId: payload.senderDeviceId ?? '',
    encryptionScheme: payload.encryptionScheme ?? '',
  };
  const normalizedRoomID = normalizeCounter(payload.roomId);
  if (normalizedRoomID > 0) {
    doc.roomId = normalizedRoomID;
  }
  const normalizedSenderUserID = normalizeCounter(payload.senderUserId);
  if (normalizedSenderUserID > 0) {
    doc.senderUserId = normalizedSenderUserID;
  }
  return stableJSONStringify(doc);
}

/**
 * Computes a 60-digit Signal-style Safety Number locally on the client from
 * the local and peer identity public keys, avoiding trust in server-computed
 * safety numbers.
 */
export async function computeSafetyNumber(
  localUserID: number,
  localIdentityKeyJwk: JsonWebKey,
  targetUserID: number,
  targetIdentityKeyJwk: JsonWebKey,
): Promise<string> {
  const leftID = Math.floor(localUserID);
  const rightID = Math.floor(targetUserID);
  const localCanonical = stableJSONStringify(localIdentityKeyJwk);
  const targetCanonical = stableJSONStringify(targetIdentityKeyJwk);
  const ordered = leftID <= rightID
    ? `${leftID}|${rightID}|${localCanonical}${targetCanonical}`
    : `${rightID}|${leftID}|${targetCanonical}${localCanonical}`;
  const digestBuf = await crypto.subtle.digest('SHA-512', new TextEncoder().encode(ordered));
  const digest = new Uint8Array(digestBuf);
  const groups: string[] = [];
  for (let i = 0; i < 12; i += 1) {
    const offset = i * 5;
    // Use BigInt so 40-bit unsigned arithmetic never overflows 32-bit JS shifts.
    const value = (
      (BigInt(digest[offset]) << 32n)
      | (BigInt(digest[offset + 1]) << 24n)
      | (BigInt(digest[offset + 2]) << 16n)
      | (BigInt(digest[offset + 3]) << 8n)
      | BigInt(digest[offset + 4])
    ) % 100000n;
    groups.push(value.toString().padStart(5, '0'));
  }
  return groups.join(' ');
}

export function canonicalSignedPreKeyPayload(publicKeyJwk: JsonWebKey): string {
  return stableJSONStringify({
    type: 'signal-signed-prekey',
    publicKeyJwk,
  });
}

export function canonicalAckPayloadForSignature(roomID: number, messageID: number, fromUserID: number): string {
  const normalizedRoomID = normalizeCounter(roomID);
  const normalizedMessageID = normalizeCounter(messageID);
  const normalizedFromUserID = normalizeCounter(fromUserID);
  if (!normalizedRoomID || !normalizedMessageID || !normalizedFromUserID) {
    throw new Error('invalid ack payload');
  }
  return stableJSONStringify({
    type: 'decrypt_ack',
    roomId: normalizedRoomID,
    messageId: normalizedMessageID,
    fromUserId: normalizedFromUserID,
  });
}
