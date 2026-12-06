package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDeviceIDFromLogin(t *testing.T) {
	t.Parallel()

	const validCookieID = "Cookie_Device_Id_123456"
	const validHeaderID = "Header_Device_Id_654321"

	t.Run("prefers header when present", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/login", nil)
		req.AddCookie(&http.Cookie{Name: deviceCookieName, Value: validCookieID})
		req.Header.Set("X-Device-Id", validHeaderID)

		if got := deviceIDFromLogin(req); got != validHeaderID {
			t.Fatalf("expected header id %q, got %q", validHeaderID, got)
		}
	})

	t.Run("falls back to cookie when header absent", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/login", nil)
		req.AddCookie(&http.Cookie{Name: deviceCookieName, Value: validCookieID})

		if got := deviceIDFromLogin(req); got != validCookieID {
			t.Fatalf("expected cookie id %q, got %q", validCookieID, got)
		}
	})

	t.Run("falls back to cookie when header malformed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/login", nil)
		req.AddCookie(&http.Cookie{Name: deviceCookieName, Value: validCookieID})
		req.Header.Set("X-Device-Id", "bad id!")

		if got := deviceIDFromLogin(req); got != validCookieID {
			t.Fatalf("expected cookie id %q when header malformed, got %q", validCookieID, got)
		}
	})

	t.Run("empty when neither present", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/login", nil)
		if got := deviceIDFromLogin(req); got != "" {
			t.Fatalf("expected empty id, got %q", got)
		}
	})
}
