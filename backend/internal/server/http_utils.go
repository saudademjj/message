package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

const defaultMaxJSONBodyBytes int64 = 1 << 20

func decodeJSON(r *http.Request, dst any) error {
	return decodeJSONWithLimit(nil, r, dst, defaultMaxJSONBodyBytes)
}

func decodeJSONWithLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	defer r.Body.Close()
	if maxBytes <= 0 {
		maxBytes = defaultMaxJSONBodyBytes
	}
	limitedBody := http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(limitedBody)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing json")
	}
	return nil
}

func respondJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		logger.Error("encode_response_failed", "error", err)
	}
}
