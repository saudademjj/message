package server

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequiresCSRF(t *testing.T) {
	t.Parallel()

	if requiresCSRF(http.MethodGet) {
		t.Fatalf("GET should not require csrf")
	}
	if requiresCSRF(http.MethodOptions) {
		t.Fatalf("OPTIONS should not require csrf")
	}
	if !requiresCSRF(http.MethodPost) {
		t.Fatalf("POST should require csrf")
	}
	if !requiresCSRF(http.MethodDelete) {
		t.Fatalf("DELETE should require csrf")
	}
}

func TestValidateCSRFToken(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequest(http.MethodPost, "/api/rooms", nil)
	request.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "csrf-value"})
	request.Header.Set("X-CSRF-Token", "csrf-value")
	if !validateCSRFToken(request) {
		t.Fatalf("expected csrf token to be valid")
	}

	request.Header.Set("X-CSRF-Token", "other-value")
	if validateCSRFToken(request) {
		t.Fatalf("expected csrf token to be invalid")
	}
}

func TestWithCORS(t *testing.T) {
	t.Parallel()

	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	t.Run("wildcard reflects request origin", func(t *testing.T) {
		app := &App{corsOrigin: "*"}
		request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		request.Header.Set("Origin", "https://chat.example.com")
		response := httptest.NewRecorder()

		app.withCORS(next).ServeHTTP(response, request)

		if response.Header().Get("Access-Control-Allow-Origin") != "https://chat.example.com" {
			t.Fatalf("unexpected allow origin: %q", response.Header().Get("Access-Control-Allow-Origin"))
		}
	})

	t.Run("explicit origin only", func(t *testing.T) {
		app := &App{corsOrigin: "https://chat.example.com"}
		request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		request.Header.Set("Origin", "https://evil.example.com")
		response := httptest.NewRecorder()

		app.withCORS(next).ServeHTTP(response, request)

		if value := response.Header().Get("Access-Control-Allow-Origin"); value != "" {
			t.Fatalf("unexpected allow origin for mismatched origin: %q", value)
		}
		if methods := response.Header().Get("Access-Control-Allow-Methods"); !strings.Contains(methods, http.MethodPut) {
			t.Fatalf("expected PUT in Access-Control-Allow-Methods, got %q", methods)
		}
	})
}

func TestWithSecurityHeaders(t *testing.T) {
	t.Parallel()

	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	t.Run("ignores spoofed x-forwarded-proto when trustProxyHeaders is false", func(t *testing.T) {
		app := &App{trustProxyHeaders: false}
		request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		request.Header.Set("X-Forwarded-Proto", "https")
		response := httptest.NewRecorder()
		app.withSecurityHeaders(next).ServeHTTP(response, request)

		headers := response.Header()
		if headers.Get("Content-Security-Policy") == "" {
			t.Fatalf("expected content security policy header")
		}
		if headers.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("unexpected x-content-type-options header: %q", headers.Get("X-Content-Type-Options"))
		}
		if headers.Get("X-Frame-Options") != "DENY" {
			t.Fatalf("unexpected x-frame-options header: %q", headers.Get("X-Frame-Options"))
		}
		if headers.Get("Strict-Transport-Security") != "" {
			t.Fatalf("must not emit HSTS from untrusted X-Forwarded-Proto header")
		}
	})

	t.Run("emits HSTS when trustProxyHeaders is true or direct TLS", func(t *testing.T) {
		app := &App{trustProxyHeaders: true}
		request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		request.Header.Set("X-Forwarded-Proto", "https")
		response := httptest.NewRecorder()
		app.withSecurityHeaders(next).ServeHTTP(response, request)
		if response.Header().Get("Strict-Transport-Security") == "" {
			t.Fatalf("expected HSTS header when trustProxyHeaders is true")
		}

		directApp := &App{trustProxyHeaders: false}
		tlsReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		tlsReq.TLS = &tls.ConnectionState{}
		tlsResp := httptest.NewRecorder()
		directApp.withSecurityHeaders(next).ServeHTTP(tlsResp, tlsReq)
		if tlsResp.Header().Get("Strict-Transport-Security") == "" {
			t.Fatalf("expected HSTS header on direct TLS connection")
		}
	})
}

func TestClearSessionCookiesMarksRefreshHttpOnly(t *testing.T) {
	t.Parallel()

	response := httptest.NewRecorder()
	clearSessionCookies(response, true)
	cookies := response.Result().Cookies()
	found := map[string]*http.Cookie{}
	for _, c := range cookies {
		found[c.Name] = c
	}
	if !found[authCookieName].HttpOnly {
		t.Fatalf("expected auth cookie cleared with HttpOnly=true")
	}
	if !found[refreshCookieName].HttpOnly {
		t.Fatalf("expected refresh cookie cleared with HttpOnly=true")
	}
	if found[csrfCookieName].HttpOnly {
		t.Fatalf("expected csrf cookie cleared with HttpOnly=false")
	}
}

func TestPendingDeviceBlockedFromSensitiveEndpoints(t *testing.T) {
	t.Parallel()

	app := &App{adminUsername: "admin"}
	pendingAuth := AuthContext{
		UserID:            2,
		Username:          "alice",
		Role:              "user",
		DeviceID:          "device-pending-01",
		DeviceTrustStatus: "pending",
	}

	t.Run("cannot revoke another device", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/devices/device-approved-01", nil)
		rec := httptest.NewRecorder()
		app.handleDeviceSubroutes(rec, req, pendingAuth)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected %d, got %d", http.StatusForbidden, rec.Code)
		}
	})

	t.Run("cannot change password", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/account/password", strings.NewReader(`{"currentPassword":"oldpassword","newPassword":"newpassword"}`))
		rec := httptest.NewRecorder()
		app.handleAccountPassword(rec, req, pendingAuth)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected %d, got %d", http.StatusForbidden, rec.Code)
		}
	})

	t.Run("cannot create room", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/rooms", strings.NewReader(`{"name":"test"}`))
		rec := httptest.NewRecorder()
		app.handleRooms(rec, req, pendingAuth)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected %d, got %d", http.StatusForbidden, rec.Code)
		}
	})

	t.Run("cannot fetch messages", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/rooms/1/messages", nil)
		rec := httptest.NewRecorder()
		app.handleRoomMessages(rec, req, pendingAuth, 1)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected %d, got %d", http.StatusForbidden, rec.Code)
		}
	})
}

func TestDecodeJSONRejectsOversizedBody(t *testing.T) {
	t.Parallel()

	huge := `{"username":"` + strings.Repeat("a", int(defaultMaxJSONBodyBytes)+128) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(huge))
	var dst struct {
		Username string `json:"username"`
	}
	if err := decodeJSON(req, &dst); err == nil {
		t.Fatalf("expected oversized JSON body to be rejected")
	}
}

func TestWithAuthRejectsMissingOrInvalidToken(t *testing.T) {
	t.Parallel()

	app := &App{jwtSecret: []byte("0123456789abcdef0123456789abcdef")}
	handler := app.withAuth(func(w http.ResponseWriter, _ *http.Request, _ AuthContext) {
		w.WriteHeader(http.StatusNoContent)
	})

	t.Run("missing auth", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/session", nil)
		response := httptest.NewRecorder()
		handler(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("expected %d, got %d", http.StatusUnauthorized, response.Code)
		}
	})

	t.Run("invalid token", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/session", nil)
		request.Header.Set("Authorization", "Bearer invalid")
		response := httptest.NewRecorder()
		handler(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("expected %d, got %d", http.StatusUnauthorized, response.Code)
		}
	})
}

func TestWithAuthRequiresCSRFForCookieAuth(t *testing.T) {
	t.Parallel()

	app := &App{jwtSecret: []byte("0123456789abcdef0123456789abcdef")}
	token, err := app.issueToken(1, "alice", "user", "device-test-1", 1)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	handler := app.withAuth(func(w http.ResponseWriter, _ *http.Request, _ AuthContext) {
		w.WriteHeader(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodPost, "/api/rooms", nil)
	request.AddCookie(&http.Cookie{Name: authCookieName, Value: token})
	response := httptest.NewRecorder()

	handler(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("expected %d, got %d", http.StatusForbidden, response.Code)
	}
}

func TestWithAdmin(t *testing.T) {
	t.Parallel()

	app := &App{}
	handler := app.withAdmin(func(w http.ResponseWriter, _ *http.Request, _ AuthContext) {
		w.WriteHeader(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
	response := httptest.NewRecorder()
	handler(response, request, AuthContext{UserID: 2, Username: "bob", Role: "user"})
	if response.Code != http.StatusForbidden {
		t.Fatalf("expected %d, got %d", http.StatusForbidden, response.Code)
	}

	adminResponse := httptest.NewRecorder()
	handler(adminResponse, request, AuthContext{UserID: 1, Username: "admin", Role: "admin"})
	if adminResponse.Code != http.StatusNoContent {
		t.Fatalf("expected %d, got %d", http.StatusNoContent, adminResponse.Code)
	}
}
