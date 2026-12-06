package server

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	maxOneTimePreKeysPerUpload = 512
	oneTimePreKeyLowWatermark  = 8
)

func canonicalRawJSON(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil, errors.New("invalid json")
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(decoded)
	if err != nil {
		return nil, err
	}
	return canonical, nil
}

func canonicalSignedPreKeyPayload(publicKeyJWK json.RawMessage) ([]byte, error) {
	parsed, err := parseJWKMap(publicKeyJWK)
	if err != nil {
		return nil, err
	}
	doc := map[string]any{
		"type":         "signal-signed-prekey",
		"publicKeyJwk": parsed,
	}
	return json.Marshal(doc)
}

func verifySignedPreKeySignature(signingPublicJWK, signedPreKeyPublicJWK json.RawMessage, signatureB64 string) error {
	canonical, err := canonicalSignedPreKeyPayload(signedPreKeyPublicJWK)
	if err != nil {
		return fmt.Errorf("invalid signed prekey payload: %w", err)
	}
	if err := verifyPayloadSignature(signingPublicJWK, canonical, signatureB64); err != nil {
		return fmt.Errorf("invalid signed prekey signature: %w", err)
	}
	return nil
}

func keyFingerprint(raw json.RawMessage) (string, error) {
	canonical, err := canonicalRawJSON(raw)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:]), nil
}

func formatSafetyNumber(localUserID int64, localIdentityKey json.RawMessage, targetUserID int64, targetIdentityKey json.RawMessage) (string, error) {
	localCanonical, err := canonicalRawJSON(localIdentityKey)
	if err != nil {
		return "", err
	}
	targetCanonical, err := canonicalRawJSON(targetIdentityKey)
	if err != nil {
		return "", err
	}
	leftID := localUserID
	rightID := targetUserID
	leftKey := localCanonical
	rightKey := targetCanonical
	if localUserID > targetUserID {
		leftID = targetUserID
		rightID = localUserID
		leftKey = targetCanonical
		rightKey = localCanonical
	}
	material := []byte(fmt.Sprintf("%d|%d|", leftID, rightID))
	material = append(material, leftKey...)
	material = append(material, rightKey...)
	digest := sha512.Sum512(material)
	groups := make([]string, 0, 12)
	for i := 0; i < 12; i += 1 {
		offset := i * 5
		value :=
			(uint64(digest[offset]) << 32) |
				(uint64(digest[offset+1]) << 24) |
				(uint64(digest[offset+2]) << 16) |
				(uint64(digest[offset+3]) << 8) |
				(uint64(digest[offset+4]))
		groups = append(groups, fmt.Sprintf("%05d", value%100000))
	}
	return strings.Join(groups, " "), nil
}

func (a *App) ensureSharedRoom(ctx context.Context, leftUserID, rightUserID int64) error {
	if leftUserID == rightUserID {
		return nil
	}
	var found int
	return a.db.QueryRowContext(ctx, `
SELECT 1
FROM room_members rm_left
JOIN room_members rm_right ON rm_left.room_id = rm_right.room_id
WHERE rm_left.user_id = $1 AND rm_right.user_id = $2
LIMIT 1
`, leftUserID, rightUserID).Scan(&found)
}

func (a *App) handleSignalPreKeyBundle(w http.ResponseWriter, r *http.Request, auth AuthContext) {
	switch r.Method {
	case http.MethodPut:
		a.handleSignalPreKeyBundleUpsert(w, r, auth)
	case http.MethodGet:
		a.handleSignalPreKeyBundleSelf(w, r, auth)
	default:
		respondJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
	}
}

func (a *App) handleSignalPreKeyBundleSubroutes(w http.ResponseWriter, r *http.Request, auth AuthContext) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "api" || parts[1] != "signal" || parts[2] != "prekey-bundle" {
		respondJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if r.Method != http.MethodGet {
		respondJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	targetUserID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || targetUserID <= 0 {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid user id"})
		return
	}
	a.handleSignalPreKeyBundleFetch(w, r, auth, targetUserID)
}

func (a *App) handleSignalSafetyNumberSubroutes(w http.ResponseWriter, r *http.Request, auth AuthContext) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "api" || parts[1] != "signal" || parts[2] != "safety-number" {
		respondJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if r.Method != http.MethodGet {
		respondJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	targetUserID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || targetUserID <= 0 {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid user id"})
		return
	}
	a.handleSignalSafetyNumber(w, r, auth, targetUserID)
}

func (a *App) handleSignalPreKeyBundleUpsert(w http.ResponseWriter, r *http.Request, auth AuthContext) {
	var req SignalPreKeyBundleUpload
	if err := decodeJSON(r, &req); err != nil {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if len(req.IdentityKeyJWK) == 0 || !json.Valid(req.IdentityKeyJWK) {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "identity key is required"})
		return
	}
	if len(req.IdentitySigningPubJWK) == 0 || !json.Valid(req.IdentitySigningPubJWK) {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "identity signing key is required"})
		return
	}
	if req.SignedPreKey.KeyID <= 0 || len(req.SignedPreKey.PublicKeyJWK) == 0 || !json.Valid(req.SignedPreKey.PublicKeyJWK) {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "signed prekey is required"})
		return
	}
	if strings.TrimSpace(req.SignedPreKey.Signature) == "" {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "signed prekey signature is required"})
		return
	}
	if len(req.OneTimePreKeys) > maxOneTimePreKeysPerUpload {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "too many one-time prekeys in one upload"})
		return
	}
	if err := validateECP256PublicJWK(req.IdentityKeyJWK); err != nil {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid identity key: " + err.Error()})
		return
	}
	if err := validateECP256PublicJWK(req.IdentitySigningPubJWK); err != nil {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid identity signing key: " + err.Error()})
		return
	}
	if err := validateECP256PublicJWK(req.SignedPreKey.PublicKeyJWK); err != nil {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid signed prekey: " + err.Error()})
		return
	}
	if err := verifySignedPreKeySignature(req.IdentitySigningPubJWK, req.SignedPreKey.PublicKeyJWK, req.SignedPreKey.Signature); err != nil {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	for _, entry := range req.OneTimePreKeys {
		if entry.KeyID <= 0 || len(entry.PublicKeyJWK) == 0 || !json.Valid(entry.PublicKeyJWK) {
			respondJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid one-time prekey"})
			return
		}
		if err := validateECP256PublicJWK(entry.PublicKeyJWK); err != nil {
			respondJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid one-time prekey: " + err.Error()})
			return
		}
	}
	fingerprint, err := keyFingerprint(req.IdentityKeyJWK)
	if err != nil {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid identity key format"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to begin transaction"})
		return
	}
	defer tx.Rollback()

	var trustStatus string
	if err := tx.QueryRowContext(ctx, `
SELECT trust_status
FROM user_devices
WHERE user_id = $1
  AND device_id = $2
  AND revoked_at IS NULL
`, auth.UserID, auth.DeviceID).Scan(&trustStatus); err != nil {
		respondJSON(w, http.StatusForbidden, map[string]any{"error": "device is not active"})
		return
	}
	if trustStatus != "approved" {
		respondJSON(w, http.StatusForbidden, map[string]any{
			"error": "device approval required before publishing prekey bundle",
			"code":  "device_approval_required",
		})
		return
	}

	if _, err := tx.ExecContext(ctx, `
INSERT INTO signal_device_identity_keys(user_id, device_id, identity_key_jwk, identity_signing_public_key_jwk, updated_at)
VALUES ($1, $2, $3::jsonb, $4::jsonb, NOW())
ON CONFLICT (user_id, device_id) DO UPDATE
SET identity_key_jwk = EXCLUDED.identity_key_jwk,
    identity_signing_public_key_jwk = EXCLUDED.identity_signing_public_key_jwk,
    updated_at = NOW()
`, auth.UserID, auth.DeviceID, req.IdentityKeyJWK, req.IdentitySigningPubJWK); err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to upsert identity key"})
		return
	}

	if _, err := tx.ExecContext(ctx, `
INSERT INTO signal_device_identity_key_history(user_id, device_id, fingerprint, identity_key_jwk, first_seen_at, last_seen_at)
VALUES ($1, $2, $3, $4::jsonb, NOW(), NOW())
ON CONFLICT (user_id, device_id, fingerprint) DO UPDATE
SET identity_key_jwk = EXCLUDED.identity_key_jwk,
    last_seen_at = NOW()
`, auth.UserID, auth.DeviceID, fingerprint, req.IdentityKeyJWK); err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to update identity history"})
		return
	}

	if _, err := tx.ExecContext(ctx, `
INSERT INTO signal_device_signed_prekeys(user_id, device_id, key_id, public_key_jwk, signature, updated_at)
VALUES ($1, $2, $3, $4::jsonb, $5, NOW())
ON CONFLICT (user_id, device_id) DO UPDATE
SET key_id = EXCLUDED.key_id,
    public_key_jwk = EXCLUDED.public_key_jwk,
    signature = EXCLUDED.signature,
    updated_at = NOW()
`, auth.UserID, auth.DeviceID, req.SignedPreKey.KeyID, req.SignedPreKey.PublicKeyJWK, req.SignedPreKey.Signature); err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to upsert signed prekey"})
		return
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM signal_device_one_time_prekeys WHERE user_id = $1 AND device_id = $2 AND consumed_at IS NULL`,
		auth.UserID,
		auth.DeviceID,
	); err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to reset one-time prekeys"})
		return
	}

	insertedOneTimePreKeys := 0
	if len(req.OneTimePreKeys) > 0 {
		// Batch-insert one-time prekeys in chunks to avoid N+1 SQL round-trips
		// while preserving ON CONFLICT DO NOTHING (never resurrecting consumed OPKs).
		const opkBatchSize = 128
		for start := 0; start < len(req.OneTimePreKeys); start += opkBatchSize {
			end := start + opkBatchSize
			if end > len(req.OneTimePreKeys) {
				end = len(req.OneTimePreKeys)
			}
			chunk := req.OneTimePreKeys[start:end]
			placeholders := make([]string, 0, len(chunk))
			args := make([]any, 0, 2+len(chunk)*2)
			args = append(args, auth.UserID, auth.DeviceID)
			for i, entry := range chunk {
				keyParam := 3 + i*2
				jwkParam := 4 + i*2
				placeholders = append(placeholders, fmt.Sprintf("($1, $2, $%d, $%d::jsonb, NOW(), NULL)", keyParam, jwkParam))
				args = append(args, entry.KeyID, entry.PublicKeyJWK)
			}
			query := fmt.Sprintf(`
INSERT INTO signal_device_one_time_prekeys(user_id, device_id, key_id, public_key_jwk, created_at, consumed_at)
VALUES %s
ON CONFLICT (user_id, device_id, key_id) DO NOTHING
`, strings.Join(placeholders, ", "))
			result, err := tx.ExecContext(ctx, query, args...)
			if err != nil {
				respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to upsert one-time prekeys"})
				return
			}
			if affected, affErr := result.RowsAffected(); affErr == nil && affected > 0 {
				insertedOneTimePreKeys += int(affected)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to commit prekey upload"})
		return
	}

	a.spawnBackground(func() { a.publishUserBundleChanged(auth.UserID, auth.DeviceID, fingerprint) })

	respondJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"userId":              auth.UserID,
		"signedPreKeyId":      req.SignedPreKey.KeyID,
		"uploadedOneTimeKeys": insertedOneTimePreKeys,
	})
}

// publishUserBundleChanged broadcasts a "user_bundle_changed" event to every
// room the user belongs to so that other connected peers can refresh their
// ratchet sessions and pick up newly registered devices without waiting for
// the new device to connect to the room. Best-effort: failures are logged but
// not returned to the upload caller.
func (a *App) publishUserBundleChanged(userID int64, deviceID string, fingerprint string) {
	if a.hub == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rows, err := a.db.QueryContext(ctx, `SELECT room_id FROM room_members WHERE user_id = $1`, userID)
	if err != nil {
		logger.Warn("list_user_rooms_for_bundle_event_failed", "user_id", userID, "error", err)
		return
	}
	defer rows.Close()

	roomIDs := make([]int64, 0, 8)
	for rows.Next() {
		var roomID int64
		if err := rows.Scan(&roomID); err != nil {
			logger.Warn("decode_user_room_id_for_bundle_event_failed", "user_id", userID, "error", err)
			return
		}
		roomIDs = append(roomIDs, roomID)
	}
	if err := rows.Err(); err != nil {
		logger.Warn("iterate_user_rooms_for_bundle_event_failed", "user_id", userID, "error", err)
		return
	}
	if len(roomIDs) == 0 {
		return
	}

	payload, err := json.Marshal(map[string]any{
		"type":                "user_bundle_changed",
		"userId":              userID,
		"deviceId":            deviceID,
		"identityFingerprint": fingerprint,
		"updatedAt":           time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return
	}
	a.hub.BroadcastToRooms(roomIDs, payload)
}

func (a *App) handleSignalPreKeyBundleSelf(w http.ResponseWriter, r *http.Request, auth AuthContext) {
	a.handleSignalPreKeyBundleFetchInternal(w, r, auth, auth.UserID, false)
}

func (a *App) handleSignalPreKeyBundleFetch(w http.ResponseWriter, r *http.Request, auth AuthContext, targetUserID int64) {
	a.handleSignalPreKeyBundleFetchInternal(w, r, auth, targetUserID, true)
}

func (a *App) handleSignalPreKeyBundleFetchInternal(
	w http.ResponseWriter,
	r *http.Request,
	auth AuthContext,
	targetUserID int64,
	consumeOneTimePreKey bool,
) {
	if !a.requireApprovedDevice(w, auth) {
		return
	}
	if consumeOneTimePreKey && a.bundleFetchLimiter != nil {
		key := fmt.Sprintf("%d:%s:%d", auth.UserID, auth.DeviceID, targetUserID)
		if !a.bundleFetchLimiter.Allow(key) {
			respondRateLimited(w, "too many prekey bundle requests")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	if err := a.ensureSharedRoom(ctx, auth.UserID, targetUserID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			respondJSON(w, http.StatusForbidden, map[string]any{"error": "target user is not in any shared room"})
			return
		}
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to validate room relationship"})
		return
	}

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to begin transaction"})
		return
	}
	defer tx.Rollback()

	var response SignalPreKeyBundleResponse
	if err := tx.QueryRowContext(ctx, `SELECT username FROM users WHERE id = $1`, targetUserID).Scan(&response.Username); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			respondJSON(w, http.StatusNotFound, map[string]any{"error": "target user prekey bundle is not published"})
			return
		}
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load target prekey bundle"})
		return
	}
	response.UserID = targetUserID
	if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM user_devices
WHERE user_id = $1
  AND revoked_at IS NULL
  AND trust_status = 'approved'
`, targetUserID).Scan(&response.ActiveDeviceCount); err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to count active devices"})
		return
	}

	rows, err := tx.QueryContext(ctx, `
SELECT
  d.device_id,
  ik.identity_key_jwk,
  ik.identity_signing_public_key_jwk,
  ik.updated_at,
  sp.key_id,
  sp.public_key_jwk,
  sp.signature,
  sp.updated_at
FROM user_devices d
JOIN signal_device_identity_keys ik
  ON ik.user_id = d.user_id AND ik.device_id = d.device_id
JOIN signal_device_signed_prekeys sp
  ON sp.user_id = d.user_id AND sp.device_id = d.device_id
WHERE d.user_id = $1
  AND d.revoked_at IS NULL
  AND d.trust_status = 'approved'
ORDER BY d.last_seen_at DESC, d.device_id ASC
`, targetUserID)
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load target prekey bundle"})
		return
	}
	defer rows.Close()

	maxUpdatedAt := time.Time{}
	devices := make([]SignalDevicePreKeyBundle, 0, 8)
	for rows.Next() {
		var item SignalDevicePreKeyBundle
		var identityUpdatedAt time.Time
		var signedPreKeyUpdatedAt time.Time
		if err := rows.Scan(
			&item.DeviceID,
			&item.IdentityKeyJWK,
			&item.IdentitySigningPubJWK,
			&identityUpdatedAt,
			&item.SignedPreKey.KeyID,
			&item.SignedPreKey.PublicKeyJWK,
			&item.SignedPreKey.Signature,
			&signedPreKeyUpdatedAt,
		); err != nil {
			respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to decode target prekey bundle"})
			return
		}
		if signedPreKeyUpdatedAt.After(identityUpdatedAt) {
			item.UpdatedAt = signedPreKeyUpdatedAt.UTC().Format(time.RFC3339Nano)
			if signedPreKeyUpdatedAt.After(maxUpdatedAt) {
				maxUpdatedAt = signedPreKeyUpdatedAt
			}
		} else {
			item.UpdatedAt = identityUpdatedAt.UTC().Format(time.RFC3339Nano)
			if identityUpdatedAt.After(maxUpdatedAt) {
				maxUpdatedAt = identityUpdatedAt
			}
		}
		devices = append(devices, item)
	}
	if err := rows.Err(); err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to iterate target prekey bundles"})
		return
	}
	response.ReadyDeviceCount = int64(len(devices))
	response.MissingDeviceCount = missingReadyDeviceCount(response.ActiveDeviceCount, response.ReadyDeviceCount)

	if consumeOneTimePreKey {
		for index := range devices {
			var oneTimePreKey SignalOneTimePreKey
			var createdAt time.Time
			err := tx.QueryRowContext(ctx, `
SELECT key_id, public_key_jwk, created_at
FROM signal_device_one_time_prekeys
WHERE user_id = $1 AND device_id = $2 AND consumed_at IS NULL
ORDER BY key_id ASC
LIMIT 1
FOR UPDATE SKIP LOCKED
`, targetUserID, devices[index].DeviceID).Scan(&oneTimePreKey.KeyID, &oneTimePreKey.PublicKeyJWK, &createdAt)
			if err == nil {
				now := time.Now().UTC()
				if _, execErr := tx.ExecContext(ctx, `
UPDATE signal_device_one_time_prekeys
SET consumed_at = $4
WHERE user_id = $1 AND device_id = $2 AND key_id = $3
`, targetUserID, devices[index].DeviceID, oneTimePreKey.KeyID, now); execErr != nil {
					respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to consume one-time prekey"})
					return
				}
				oneTimePreKey.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
				devices[index].OneTimePreKey = &oneTimePreKey
				devices[index].OneTimePreKeyConsumed = true
				if now.After(maxUpdatedAt) {
					maxUpdatedAt = now
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load one-time prekey"})
				return
			}

			var remaining int64
			if countErr := tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM signal_device_one_time_prekeys
WHERE user_id = $1 AND device_id = $2 AND consumed_at IS NULL
`, targetUserID, devices[index].DeviceID).Scan(&remaining); countErr != nil {
				respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to count one-time prekeys"})
				return
			}
			devices[index].OneTimePreKeysLeft = remaining
			devices[index].OneTimePreKeyLow = remaining <= oneTimePreKeyLowWatermark
		}
	}

	if err := tx.Commit(); err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to finalize prekey bundle fetch"})
		return
	}

	response.Devices = devices
	if maxUpdatedAt.IsZero() {
		maxUpdatedAt = time.Now().UTC()
	}
	response.UpdatedAt = maxUpdatedAt.UTC().Format(time.RFC3339Nano)
	respondJSON(w, http.StatusOK, response)
}

func (a *App) handleSignalSafetyNumber(w http.ResponseWriter, r *http.Request, auth AuthContext, targetUserID int64) {
	if !a.requireApprovedDevice(w, auth) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	if err := a.ensureSharedRoom(ctx, auth.UserID, targetUserID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			respondJSON(w, http.StatusForbidden, map[string]any{"error": "target user is not in any shared room"})
			return
		}
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to validate room relationship"})
		return
	}

	var localIdentityKey json.RawMessage
	var localUpdatedAt time.Time
	if err := a.db.QueryRowContext(ctx, `
SELECT identity_key_jwk, updated_at
FROM signal_device_identity_keys
WHERE user_id = $1 AND device_id = $2
`, auth.UserID, auth.DeviceID).Scan(&localIdentityKey, &localUpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			respondJSON(w, http.StatusNotFound, map[string]any{"error": "local identity key is not published"})
			return
		}
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load local identity"})
		return
	}

	targetDeviceID := normalizeDeviceID(r.URL.Query().Get("deviceId"))
	if strings.TrimSpace(r.URL.Query().Get("deviceId")) != "" && targetDeviceID == "" {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid target device id"})
		return
	}

	var targetIdentityKey json.RawMessage
	var targetDeviceName string
	var targetUpdatedAt time.Time
	query := `
SELECT d.device_id, d.device_name, ik.identity_key_jwk, ik.updated_at
FROM user_devices d
JOIN signal_device_identity_keys ik
  ON ik.user_id = d.user_id AND ik.device_id = d.device_id
WHERE d.user_id = $1
  AND d.revoked_at IS NULL
ORDER BY d.last_seen_at DESC, d.device_id ASC
LIMIT 1
`
	args := []any{targetUserID}
	if targetDeviceID != "" {
		query = `
SELECT d.device_id, d.device_name, ik.identity_key_jwk, ik.updated_at
FROM user_devices d
JOIN signal_device_identity_keys ik
  ON ik.user_id = d.user_id AND ik.device_id = d.device_id
WHERE d.user_id = $1
  AND d.device_id = $2
  AND d.revoked_at IS NULL
LIMIT 1
`
		args = append(args, targetDeviceID)
	}
	if err := a.db.QueryRowContext(ctx, query, args...).Scan(&targetDeviceID, &targetDeviceName, &targetIdentityKey, &targetUpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			respondJSON(w, http.StatusNotFound, map[string]any{"error": "target identity key is not published"})
			return
		}
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load target identity"})
		return
	}

	safetyNumber, err := formatSafetyNumber(auth.UserID, localIdentityKey, targetUserID, targetIdentityKey)
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to derive safety number"})
		return
	}
	localFingerprint, err := keyFingerprint(localIdentityKey)
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to fingerprint local identity"})
		return
	}
	targetFingerprint, err := keyFingerprint(targetIdentityKey)
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to fingerprint target identity"})
		return
	}

	type historyEntry struct {
		DeviceID    string `json:"deviceId"`
		Fingerprint string `json:"fingerprint"`
		FirstSeenAt string `json:"firstSeenAt"`
		LastSeenAt  string `json:"lastSeenAt"`
	}
	history := make([]historyEntry, 0, 8)
	rows, err := a.db.QueryContext(ctx, `
SELECT device_id, fingerprint, first_seen_at, last_seen_at
FROM signal_device_identity_key_history
WHERE user_id = $1
  AND ($2 = '' OR device_id = $2)
ORDER BY first_seen_at DESC
LIMIT 20
`, targetUserID, targetDeviceID)
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load identity history"})
		return
	}
	defer rows.Close()
	for rows.Next() {
		var item historyEntry
		var firstSeenAt time.Time
		var lastSeenAt time.Time
		if err := rows.Scan(&item.DeviceID, &item.Fingerprint, &firstSeenAt, &lastSeenAt); err != nil {
			respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to decode identity history"})
			return
		}
		item.FirstSeenAt = firstSeenAt.UTC().Format(time.RFC3339Nano)
		item.LastSeenAt = lastSeenAt.UTC().Format(time.RFC3339Nano)
		history = append(history, item)
	}
	if err := rows.Err(); err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to iterate identity history"})
		return
	}

	respondJSON(w, http.StatusOK, map[string]any{
		"localUserId":               auth.UserID,
		"localDeviceId":             auth.DeviceID,
		"targetUserId":              targetUserID,
		"targetDeviceId":            targetDeviceID,
		"targetDeviceName":          targetDeviceName,
		"localIdentityKeyJwk":       localIdentityKey,
		"targetIdentityKeyJwk":      targetIdentityKey,
		"localIdentityFingerprint":  localFingerprint,
		"targetIdentityFingerprint": targetFingerprint,
		"localIdentityUpdatedAt":    localUpdatedAt.UTC().Format(time.RFC3339Nano),
		"targetIdentityUpdatedAt":   targetUpdatedAt.UTC().Format(time.RFC3339Nano),
		"safetyNumber":              safetyNumber,
		"targetHistory":             history,
	})
}
