package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	deviceIDBytes             = 18
	deviceNameMaxLen          = 64
	deviceCookieTTL           = 365 * 24 * time.Hour
	deviceRecoverySessionName = "Recovered Device"
	deviceTouchInterval       = 60 * time.Second
)

var (
	deviceIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
)

func normalizeDeviceID(value string) string {
	trimmed := strings.TrimSpace(value)
	if !deviceIDPattern.MatchString(trimmed) {
		return ""
	}
	return trimmed
}

func normalizeDeviceName(value string, fallback string) string {
	candidate := strings.TrimSpace(value)
	if candidate == "" {
		candidate = strings.TrimSpace(fallback)
	}
	if candidate == "" {
		candidate = defaultDeviceName
	}
	runes := []rune(candidate)
	if len(runes) > deviceNameMaxLen {
		candidate = string(runes[:deviceNameMaxLen])
	}
	return candidate
}

func buildDefaultDeviceName(r *http.Request) string {
	ua := strings.ToLower(strings.TrimSpace(r.UserAgent()))
	switch {
	case strings.Contains(ua, "iphone"), strings.Contains(ua, "ipad"), strings.Contains(ua, "ios"):
		return "iOS Device"
	case strings.Contains(ua, "android"):
		return "Android Device"
	case strings.Contains(ua, "windows"):
		return "Windows Device"
	case strings.Contains(ua, "macintosh"), strings.Contains(ua, "mac os"):
		return "Mac Device"
	case strings.Contains(ua, "linux"):
		return "Linux Device"
	default:
		return defaultDeviceName
	}
}

func generateDeviceID() (string, error) {
	raw := make([]byte, deviceIDBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func deviceIDFromRequest(r *http.Request) string {
	cookie, err := r.Cookie(deviceCookieName)
	if err != nil {
		return ""
	}
	return normalizeDeviceID(cookie.Value)
}

// deviceIDFromLogin resolves the device id at login time. It prefers the
// client-reported X-Device-Id header — a persistent fingerprint stored in the
// browser's localStorage — and falls back to the device cookie for older
// clients that don't send the header yet. Anchoring on the localStorage
// fingerprint prevents minting duplicate "ghost" devices when the HttpOnly
// cookie is lost (privacy clearing, Safari ITP, SameSite/Secure mismatches
// behind proxies) while the browser profile — and thus its E2EE identity — is
// in fact the same. It also lets a browser whose cookie still points at a stale
// ghost device converge back onto its stable fingerprint.
func deviceIDFromLogin(r *http.Request) string {
	if headerDeviceID := normalizeDeviceID(r.Header.Get("X-Device-Id")); headerDeviceID != "" {
		return headerDeviceID
	}
	return deviceIDFromRequest(r)
}

func setDeviceCookie(w http.ResponseWriter, deviceID string, secure bool) {
	if normalizeDeviceID(deviceID) == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     deviceCookieName,
		Value:    deviceID,
		Path:     "/",
		MaxAge:   int(deviceCookieTTL.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	})
}

type deviceRecord struct {
	UserID         int64
	DeviceID       string
	DeviceName     string
	SessionVersion int
	CreatedAt      time.Time
	LastSeenAt     time.Time
	TrustStatus    string
	PendingSince   sql.NullTime
	ApprovedAt     sql.NullTime
	RevokedAt      sql.NullTime
}

func (a *App) listUserDevices(ctx context.Context, userID int64) ([]deviceRecord, error) {
	rows, err := a.db.QueryContext(ctx, `
SELECT user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at
FROM user_devices
WHERE user_id = $1
ORDER BY (revoked_at IS NULL) DESC, (trust_status = 'pending') DESC, last_seen_at DESC, created_at DESC
`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	devices := make([]deviceRecord, 0, 8)
	for rows.Next() {
		var item deviceRecord
		if err := rows.Scan(
			&item.UserID,
			&item.DeviceID,
			&item.DeviceName,
			&item.SessionVersion,
			&item.CreatedAt,
			&item.LastSeenAt,
			&item.TrustStatus,
			&item.PendingSince,
			&item.ApprovedAt,
			&item.RevokedAt,
		); err != nil {
			return nil, err
		}
		devices = append(devices, item)
	}
	return devices, rows.Err()
}

// countApprovedDevicesExcept returns how many non-revoked, approved devices the
// user has other than the given device id. Used to gate single-device
// self-approval recovery.
func (a *App) countApprovedDevicesExcept(ctx context.Context, userID int64, deviceID string) (int64, error) {
	var count int64
	err := a.db.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM user_devices
WHERE user_id = $1
  AND revoked_at IS NULL
  AND trust_status = 'approved'
  AND device_id <> $2
`, userID, normalizeDeviceID(deviceID)).Scan(&count)
	if err != nil {
		return 0, err
	}
	return count, nil
}

func (a *App) loadActiveDevice(ctx context.Context, userID int64, deviceID string) (deviceRecord, error) {
	var device deviceRecord
	err := a.db.QueryRowContext(ctx, `
SELECT user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at
FROM user_devices
WHERE user_id = $1
  AND device_id = $2
  AND revoked_at IS NULL
`, userID, deviceID).Scan(
		&device.UserID,
		&device.DeviceID,
		&device.DeviceName,
		&device.SessionVersion,
		&device.CreatedAt,
		&device.LastSeenAt,
		&device.TrustStatus,
		&device.PendingSince,
		&device.ApprovedAt,
		&device.RevokedAt,
	)
	if err != nil {
		return deviceRecord{}, err
	}
	return device, nil
}

func (a *App) touchDevice(ctx context.Context, userID int64, deviceID string) (deviceRecord, error) {
	var device deviceRecord
	err := a.db.QueryRowContext(ctx, `
UPDATE user_devices
SET last_seen_at = NOW()
WHERE user_id = $1
  AND device_id = $2
  AND revoked_at IS NULL
RETURNING user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at
`, userID, deviceID).Scan(
		&device.UserID,
		&device.DeviceID,
		&device.DeviceName,
		&device.SessionVersion,
		&device.CreatedAt,
		&device.LastSeenAt,
		&device.TrustStatus,
		&device.PendingSince,
		&device.ApprovedAt,
		&device.RevokedAt,
	)
	if err != nil {
		return deviceRecord{}, err
	}
	return device, nil
}

func (a *App) upsertLoginDevice(
	ctx context.Context,
	userID int64,
	incomingDeviceID string,
	incomingDeviceName string,
) (deviceRecord, error) {
	deviceID := normalizeDeviceID(incomingDeviceID)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return deviceRecord{}, err
	}
	defer tx.Rollback()

	// Lock the user row so concurrent logins serialize when deciding whether
	// this account has any existing approved device.
	var lockedUserID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&lockedUserID); err != nil {
		return deviceRecord{}, err
	}

	// Count only APPROVED devices other than the one currently logging in. A
	// device is auto-approved when the account has no other approved device yet
	// (first device, or self-healing when prior approved devices were revoked).
	existingApprovedDevices := int64(0)
	if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM user_devices
WHERE user_id = $1
  AND revoked_at IS NULL
  AND trust_status = 'approved'
  AND device_id <> $2
`, userID, deviceID).Scan(&existingApprovedDevices); err != nil {
		return deviceRecord{}, err
	}
	if deviceID == "" {
		nextDeviceID, err := generateDeviceID()
		if err != nil {
			return deviceRecord{}, err
		}
		deviceID = nextDeviceID
	}
	deviceName := normalizeDeviceName(incomingDeviceName, defaultDeviceName)

	var device deviceRecord
	err = tx.QueryRowContext(ctx, `
INSERT INTO user_devices(user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at)
VALUES (
    $1,
    $2,
    $3,
    1,
    NOW(),
    NOW(),
    CASE WHEN $4::BIGINT = 0 THEN 'approved' ELSE 'pending' END,
    CASE WHEN $4::BIGINT = 0 THEN NULL ELSE NOW() END,
    CASE WHEN $4::BIGINT = 0 THEN NOW() ELSE NULL END,
    NULL
)
ON CONFLICT (user_id, device_id) DO UPDATE
SET device_name = CASE
        WHEN user_devices.revoked_at IS NULL THEN EXCLUDED.device_name
        ELSE user_devices.device_name
    END,
    last_seen_at = CASE
        WHEN user_devices.revoked_at IS NULL THEN NOW()
        ELSE user_devices.last_seen_at
    END,
    trust_status = CASE
        WHEN user_devices.revoked_at IS NULL
             AND user_devices.trust_status = 'pending'
             AND $4::BIGINT = 0 THEN 'approved'
        ELSE user_devices.trust_status
    END,
    approved_at = CASE
        WHEN user_devices.revoked_at IS NULL
             AND user_devices.trust_status = 'pending'
             AND $4::BIGINT = 0 THEN NOW()
        ELSE user_devices.approved_at
    END,
    pending_since = CASE
        WHEN user_devices.revoked_at IS NULL
             AND user_devices.trust_status = 'pending'
             AND $4::BIGINT = 0 THEN NULL
        ELSE user_devices.pending_since
    END
RETURNING user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at
`, userID, deviceID, deviceName, existingApprovedDevices).Scan(
		&device.UserID,
		&device.DeviceID,
		&device.DeviceName,
		&device.SessionVersion,
		&device.CreatedAt,
		&device.LastSeenAt,
		&device.TrustStatus,
		&device.PendingSince,
		&device.ApprovedAt,
		&device.RevokedAt,
	)
	if err != nil {
		return deviceRecord{}, err
	}

	// Reuse of a revoked device id should transparently create a fresh device id.
	// If no other approved device exists on the account, auto-approve the
	// recovery device just like a first login.
	if device.RevokedAt.Valid {
		recoveryDeviceID, idErr := generateDeviceID()
		if idErr != nil {
			return deviceRecord{}, idErr
		}
		recoveryName := normalizeDeviceName(deviceRecoverySessionName, deviceName)
		err = tx.QueryRowContext(ctx, `
INSERT INTO user_devices(user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at)
VALUES (
    $1,
    $2,
    $3,
    1,
    NOW(),
    NOW(),
    CASE WHEN $4::BIGINT = 0 THEN 'approved' ELSE 'pending' END,
    CASE WHEN $4::BIGINT = 0 THEN NULL ELSE NOW() END,
    CASE WHEN $4::BIGINT = 0 THEN NOW() ELSE NULL END,
    NULL
)
RETURNING user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at
`, userID, recoveryDeviceID, recoveryName, existingApprovedDevices).Scan(
			&device.UserID,
			&device.DeviceID,
			&device.DeviceName,
			&device.SessionVersion,
			&device.CreatedAt,
			&device.LastSeenAt,
			&device.TrustStatus,
			&device.PendingSince,
			&device.ApprovedAt,
			&device.RevokedAt,
		)
		if err != nil {
			return deviceRecord{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return deviceRecord{}, err
	}

	return device, nil
}

func (a *App) shouldTouchDevice(userID int64, deviceID string, now time.Time) bool {
	key := fmt.Sprintf("%d:%s", userID, deviceID)
	a.deviceTouchMu.Lock()
	defer a.deviceTouchMu.Unlock()
	if a.deviceTouchAt == nil {
		a.deviceTouchAt = make(map[string]time.Time)
	}
	if last, ok := a.deviceTouchAt[key]; ok && now.Sub(last) < deviceTouchInterval {
		return false
	}
	// Periodically prune stale touch cache entries to bound memory.
	if len(a.deviceTouchAt) > 4096 {
		for existingKey, ts := range a.deviceTouchAt {
			if now.Sub(ts) > 10*deviceTouchInterval {
				delete(a.deviceTouchAt, existingKey)
			}
		}
	}
	a.deviceTouchAt[key] = now
	return true
}

func (a *App) validateDeviceClaim(
	ctx context.Context,
	userID int64,
	deviceID string,
	deviceSessionVersion int,
) (deviceRecord, error) {
	normalizedDeviceID := normalizeDeviceID(deviceID)
	if normalizedDeviceID == "" || deviceSessionVersion <= 0 {
		return deviceRecord{}, errInvalidIdentity
	}
	device, err := a.loadActiveDevice(ctx, userID, normalizedDeviceID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return deviceRecord{}, errInvalidIdentity
		}
		return deviceRecord{}, err
	}
	if device.SessionVersion != deviceSessionVersion {
		return deviceRecord{}, errInvalidIdentity
	}
	if a.shouldTouchDevice(userID, normalizedDeviceID, time.Now().UTC()) {
		if updated, touchErr := a.touchDevice(ctx, userID, normalizedDeviceID); touchErr == nil {
			device = updated
		}
	}
	return device, nil
}

func (a *App) bumpDeviceSessionVersion(ctx context.Context, userID int64, deviceID string) error {
	normalizedDeviceID := normalizeDeviceID(deviceID)
	if userID <= 0 || normalizedDeviceID == "" {
		return nil
	}
	_, err := a.db.ExecContext(ctx, `
UPDATE user_devices
SET session_version = session_version + 1,
    last_seen_at = NOW()
WHERE user_id = $1
  AND device_id = $2
  AND revoked_at IS NULL
`, userID, normalizedDeviceID)
	return err
}

var errOtherApprovedDevicesExist = errors.New("other approved devices exist")

func (a *App) approveUserDeviceIfOnlyDevice(ctx context.Context, userID int64, deviceID string) (deviceRecord, error) {
	normalizedDeviceID := normalizeDeviceID(deviceID)
	if userID <= 0 || normalizedDeviceID == "" {
		return deviceRecord{}, errInvalidIdentity
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return deviceRecord{}, err
	}
	defer tx.Rollback()

	var lockedUserID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&lockedUserID); err != nil {
		return deviceRecord{}, err
	}

	var otherApproved int64
	if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM user_devices
WHERE user_id = $1
  AND revoked_at IS NULL
  AND trust_status = 'approved'
  AND device_id <> $2
`, userID, normalizedDeviceID).Scan(&otherApproved); err != nil {
		return deviceRecord{}, err
	}
	if otherApproved > 0 {
		return deviceRecord{}, errOtherApprovedDevicesExist
	}

	var device deviceRecord
	err = tx.QueryRowContext(ctx, `
UPDATE user_devices
SET trust_status = 'approved',
    approved_at = NOW(),
    approved_by_user_id = $1,
    pending_since = NULL,
    last_seen_at = NOW()
WHERE user_id = $1
  AND device_id = $2
  AND revoked_at IS NULL
RETURNING user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at
`, userID, normalizedDeviceID).Scan(
		&device.UserID,
		&device.DeviceID,
		&device.DeviceName,
		&device.SessionVersion,
		&device.CreatedAt,
		&device.LastSeenAt,
		&device.TrustStatus,
		&device.PendingSince,
		&device.ApprovedAt,
		&device.RevokedAt,
	)
	if err != nil {
		return deviceRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return deviceRecord{}, err
	}
	return device, nil
}

func (a *App) renameUserDevice(
	ctx context.Context,
	userID int64,
	deviceID string,
	deviceName string,
) (deviceRecord, error) {
	normalizedDeviceID := normalizeDeviceID(deviceID)
	if normalizedDeviceID == "" {
		return deviceRecord{}, errInvalidIdentity
	}
	nextName := normalizeDeviceName(deviceName, defaultDeviceName)
	var device deviceRecord
	err := a.db.QueryRowContext(ctx, `
UPDATE user_devices
SET device_name = $3, last_seen_at = NOW()
WHERE user_id = $1
  AND device_id = $2
  AND revoked_at IS NULL
RETURNING user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at
`, userID, normalizedDeviceID, nextName).Scan(
		&device.UserID,
		&device.DeviceID,
		&device.DeviceName,
		&device.SessionVersion,
		&device.CreatedAt,
		&device.LastSeenAt,
		&device.TrustStatus,
		&device.PendingSince,
		&device.ApprovedAt,
		&device.RevokedAt,
	)
	if err != nil {
		return deviceRecord{}, err
	}
	return device, nil
}

func (a *App) revokeUserDevice(ctx context.Context, userID int64, deviceID string) (deviceRecord, error) {
	normalizedDeviceID := normalizeDeviceID(deviceID)
	if normalizedDeviceID == "" {
		return deviceRecord{}, errInvalidIdentity
	}
	var device deviceRecord
	err := a.db.QueryRowContext(ctx, `
UPDATE user_devices
SET revoked_at = COALESCE(revoked_at, NOW()),
    session_version = session_version + 1,
    last_seen_at = NOW()
WHERE user_id = $1
  AND device_id = $2
RETURNING user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at
`, userID, normalizedDeviceID).Scan(
		&device.UserID,
		&device.DeviceID,
		&device.DeviceName,
		&device.SessionVersion,
		&device.CreatedAt,
		&device.LastSeenAt,
		&device.TrustStatus,
		&device.PendingSince,
		&device.ApprovedAt,
		&device.RevokedAt,
	)
	if err != nil {
		return deviceRecord{}, err
	}
	return device, nil
}

func toDeviceSnapshot(record deviceRecord, currentDeviceID string) DeviceSnapshot {
	var revokedAt *string
	if record.RevokedAt.Valid {
		value := record.RevokedAt.Time.UTC().Format(time.RFC3339Nano)
		revokedAt = &value
	}
	var pendingSince *string
	if record.PendingSince.Valid {
		value := record.PendingSince.Time.UTC().Format(time.RFC3339Nano)
		pendingSince = &value
	}
	var approvedAt *string
	if record.ApprovedAt.Valid {
		value := record.ApprovedAt.Time.UTC().Format(time.RFC3339Nano)
		approvedAt = &value
	}
	trustStatus := strings.TrimSpace(record.TrustStatus)
	if trustStatus == "" {
		trustStatus = "approved"
	}
	return DeviceSnapshot{
		DeviceID:       record.DeviceID,
		DeviceName:     record.DeviceName,
		SessionVersion: record.SessionVersion,
		CreatedAt:      record.CreatedAt.UTC().Format(time.RFC3339Nano),
		LastSeenAt:     record.LastSeenAt.UTC().Format(time.RFC3339Nano),
		TrustStatus:    trustStatus,
		PendingSince:   pendingSince,
		ApprovedAt:     approvedAt,
		RevokedAt:      revokedAt,
		Current:        record.DeviceID == currentDeviceID,
	}
}

func (a *App) approveUserDevice(ctx context.Context, userID int64, deviceID string, approvedBy int64) (deviceRecord, error) {
	normalizedDeviceID := normalizeDeviceID(deviceID)
	if normalizedDeviceID == "" || approvedBy <= 0 {
		return deviceRecord{}, errInvalidIdentity
	}
	var device deviceRecord
	err := a.db.QueryRowContext(ctx, `
UPDATE user_devices
SET trust_status = 'approved',
    approved_at = NOW(),
    approved_by_user_id = $3,
    pending_since = NULL,
    last_seen_at = NOW()
WHERE user_id = $1
  AND device_id = $2
  AND revoked_at IS NULL
RETURNING user_id, device_id, device_name, session_version, created_at, last_seen_at, trust_status, pending_since, approved_at, revoked_at
`, userID, normalizedDeviceID, approvedBy).Scan(
		&device.UserID,
		&device.DeviceID,
		&device.DeviceName,
		&device.SessionVersion,
		&device.CreatedAt,
		&device.LastSeenAt,
		&device.TrustStatus,
		&device.PendingSince,
		&device.ApprovedAt,
		&device.RevokedAt,
	)
	if err != nil {
		return deviceRecord{}, err
	}
	return device, nil
}
