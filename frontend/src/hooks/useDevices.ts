import { useCallback, useEffect, useRef, useState } from 'react';
import type { Dispatch, SetStateAction } from 'react';
import type { ApiClient } from '../api';
import type { AuthSession } from '../contexts/AuthContext';
import { toBase64 } from '../crypto/utils';
import type { DeviceSnapshot } from '../types';

const RECOVERY_KDF_ITERATIONS = 210_000;
const PENDING_DEVICE_POLL_INTERVAL_MS = 8_000;

type UseDevicesArgs = {
  api: ApiClient;
  auth: AuthSession | null;
  selectedRoomID: number | null;
  sendJSON: (frame: unknown) => boolean;
  reportError: (reason: unknown, fallback: string) => void;
  setInfo: Dispatch<SetStateAction<string>>;
  bumpHandshakeTick?: () => void;
  refreshSession?: () => Promise<void>;
};

type UseDevicesResult = {
  devices: DeviceSnapshot[];
  deviceBusy: boolean;
  deviceModalOpen: boolean;
  openDeviceModal: () => void;
  closeDeviceModal: () => void;
  refreshDevices: () => Promise<void>;
  renameDevice: (deviceID: string, deviceName: string) => Promise<void>;
  revokeDevice: (deviceID: string) => Promise<boolean>;
  approveDevice: (deviceID: string) => Promise<void>;
  saveRecoveryBackup: (phrase: string) => Promise<void>;
};

export function sortDeviceSnapshots(devices: DeviceSnapshot[]): DeviceSnapshot[] {
  return [...devices].sort((left, right) => {
    const leftRevoked = Boolean(left.revokedAt);
    const rightRevoked = Boolean(right.revokedAt);
    if (leftRevoked !== rightRevoked) {
      return leftRevoked ? 1 : -1;
    }
    const leftSeenAt = Date.parse(left.lastSeenAt);
    const rightSeenAt = Date.parse(right.lastSeenAt);
    const leftSeen = Number.isNaN(leftSeenAt) ? 0 : leftSeenAt;
    const rightSeen = Number.isNaN(rightSeenAt) ? 0 : rightSeenAt;
    if (leftSeen !== rightSeen) {
      return rightSeen - leftSeen;
    }
    return left.deviceId.localeCompare(right.deviceId);
  });
}

export function useDevices({
  api,
  auth,
  selectedRoomID,
  sendJSON,
  reportError,
  setInfo,
  bumpHandshakeTick,
  refreshSession,
}: UseDevicesArgs): UseDevicesResult {
  const [devices, setDevices] = useState<DeviceSnapshot[]>([]);
  const [deviceBusy, setDeviceBusy] = useState(false);
  const [deviceModalOpen, setDeviceModalOpen] = useState(false);
  const pendingNotifiedDeviceRef = useRef<string | null>(null);

  const authDeviceID = auth?.device.deviceId ?? null;
  const authDevicePending = auth?.device.trustStatus === 'pending';

  useEffect(() => {
    if (!authDeviceID || !authDevicePending) {
      pendingNotifiedDeviceRef.current = null;
      return;
    }
    if (pendingNotifiedDeviceRef.current !== authDeviceID) {
      pendingNotifiedDeviceRef.current = authDeviceID;
      setInfo('当前设备处于待批准状态，请在已信任设备或“设备管理”中批准后继续使用');
    }
    if (!refreshSession) {
      return;
    }
    const timer = window.setInterval(() => {
      void refreshSession();
    }, PENDING_DEVICE_POLL_INTERVAL_MS);
    return () => {
      window.clearInterval(timer);
    };
  }, [authDeviceID, authDevicePending, refreshSession, setInfo]);

  const refreshDevices = useCallback(async () => {
    if (!auth) {
      setDevices([]);
      return;
    }
    setDeviceBusy(true);
    try {
      const response = await api.listDevices();
      setDevices(sortDeviceSnapshots(response.devices));
    } catch (reason: unknown) {
      reportError(reason, '加载设备列表失败');
    } finally {
      setDeviceBusy(false);
    }
  }, [api, auth, reportError]);

  useEffect(() => {
    if (!auth) {
      setDevices([]);
      setDeviceModalOpen(false);
    }
  }, [auth]);

  useEffect(() => {
    if (!deviceModalOpen || !auth) {
      return;
    }
    void refreshDevices();
  }, [auth, deviceModalOpen, refreshDevices]);

  const openDeviceModal = useCallback(() => {
    setDeviceModalOpen(true);
  }, []);

  const closeDeviceModal = useCallback(() => {
    setDeviceModalOpen(false);
  }, []);

  const renameDevice = useCallback(async (deviceID: string, deviceName: string) => {
    const trimmedName = deviceName.trim();
    if (!trimmedName) {
      return;
    }
    setDeviceBusy(true);
    try {
      const response = await api.renameDevice(deviceID, trimmedName);
      setDevices((previous) => sortDeviceSnapshots(previous.map((device) =>
        device.deviceId === response.device.deviceId
          ? response.device
          : device,
      )));
      setInfo('设备名称已更新');
    } catch (reason: unknown) {
      reportError(reason, '更新设备名称失败');
    } finally {
      setDeviceBusy(false);
    }
  }, [api, reportError, setInfo]);

  const revokeDevice = useCallback(async (deviceID: string): Promise<boolean> => {
    setDeviceBusy(true);
    try {
      const response = await api.revokeDevice(deviceID);
      setDevices((previous) => sortDeviceSnapshots(previous.map((device) =>
        device.deviceId === response.device.deviceId
          ? response.device
          : device,
      )));
      setInfo(response.forcedLogout ? '当前设备已撤销' : '设备已撤销');
      return Boolean(response.forcedLogout);
    } catch (reason: unknown) {
      reportError(reason, '撤销设备失败');
      return false;
    } finally {
      setDeviceBusy(false);
    }
  }, [api, reportError, setInfo]);

  const approveDevice = useCallback(async (deviceID: string): Promise<void> => {
    setDeviceBusy(true);
    try {
      const response = await api.approveDevice(deviceID);
      setDevices((previous) => sortDeviceSnapshots(previous.map((device) =>
        device.deviceId === response.device.deviceId
          ? response.device
          : device,
      )));
      const approvedCurrentDevice = Boolean(auth && deviceID === auth.device.deviceId);
      if (selectedRoomID && auth && deviceID !== auth.device.deviceId) {
        void api.requestDeviceEnvelopeRefill(deviceID, selectedRoomID, [])
          .then((refill) => {
            if (refill.messageIds.length === 0) {
              return;
            }
            sendJSON({
              type: 'envelope_refill_request',
              roomId: selectedRoomID,
              toUserId: auth.user.id,
              toDeviceId: auth.device.deviceId,
              fromUserId: auth.user.id,
              fromUsername: auth.user.username,
              fromDeviceId: deviceID,
              messageIds: refill.messageIds,
            });
          })
          .catch(() => {
            // The approval itself succeeded; the user can retry refill by reopening history.
          });
      }
      if (approvedCurrentDevice) {
        // The current device just self-approved; refresh session trustStatus
        // before nudging the crypto handshake so pending-device guards unlock
        // immediately instead of waiting for the next poll.
        await refreshSession?.();
        bumpHandshakeTick?.();
        setInfo('当前设备已批准，正在初始化安全通道');
      } else {
        setInfo('新设备已批准');
      }
    } catch (reason: unknown) {
      reportError(reason, '批准设备失败');
    } finally {
      setDeviceBusy(false);
    }
  }, [api, auth, bumpHandshakeTick, refreshSession, reportError, selectedRoomID, sendJSON, setInfo]);

  const saveRecoveryBackup = useCallback(async (phrase: string): Promise<void> => {
    const trimmedPhrase = phrase.trim();
    if (!trimmedPhrase || trimmedPhrase.length < 8) {
      return;
    }
    setDeviceBusy(true);
    try {
      const salt = new Uint8Array(16);
      crypto.getRandomValues(salt);
      const iv = new Uint8Array(12);
      crypto.getRandomValues(iv);
      const saltText = Array.from(salt).map((value) => value.toString(16).padStart(2, '0')).join('');

      const keyMaterial = await crypto.subtle.importKey(
        'raw',
        new TextEncoder().encode(trimmedPhrase),
        'PBKDF2',
        false,
        ['deriveKey'],
      );
      const encryptionKey = await crypto.subtle.deriveKey(
        {
          name: 'PBKDF2',
          salt,
          iterations: RECOVERY_KDF_ITERATIONS,
          hash: 'SHA-256',
        },
        keyMaterial,
        { name: 'AES-GCM', length: 256 },
        false,
        ['encrypt'],
      );
      const backupPayload = JSON.stringify({
        kind: 'metadata-only',
        createdAt: new Date().toISOString(),
        deviceId: auth?.device.deviceId ?? '',
        note: 'Current device private keys are non-extractable and cannot be exported without a key migration.',
      });
      const encryptedBuffer = await crypto.subtle.encrypt(
        { name: 'AES-GCM', iv },
        encryptionKey,
        new TextEncoder().encode(backupPayload),
      );

      await api.saveDeviceSecretBackup({
        blobVersion: 1,
        kdfSalt: saltText,
        recoveryHint: `pbkdf2-sha256:${RECOVERY_KDF_ITERATIONS}`,
        encryptedBlob: {
          version: 1,
          kdf: 'PBKDF2-SHA256',
          iterations: RECOVERY_KDF_ITERATIONS,
          cipher: 'AES-256-GCM',
          iv: toBase64(iv),
          ciphertext: toBase64(encryptedBuffer),
        },
      });
      setInfo('恢复备份元数据已加密保存');
    } catch (reason: unknown) {
      reportError(reason, '保存恢复备份失败');
    } finally {
      setDeviceBusy(false);
    }
  }, [api, auth?.device.deviceId, reportError, setInfo]);

  return {
    devices,
    deviceBusy,
    deviceModalOpen,
    openDeviceModal,
    closeDeviceModal,
    refreshDevices,
    renameDevice,
    revokeDevice,
    approveDevice,
    saveRecoveryBackup,
  };
}
