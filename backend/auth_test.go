package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestAuthMiddlewareRejectsMissingIdentityWhenRequired(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "true")
	router := gin.New()
	router.Use(authMiddleware())
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
}

func temporaryAuthTestRouter() *gin.Engine {
	resetTemporaryAuthState()
	router := gin.New()
	router.Use(authMiddleware())
	registerTemporaryAuthRoutes(router)
	protectedHandler := func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"userId": currentUserID(c), "role": c.GetString(authRoleKey)})
	}
	router.GET("/protected", protectedHandler)
	router.POST("/protected", protectedHandler)
	router.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })
	return router
}

func resetTemporaryAuthState() {
	temporaryAuthState.Lock()
	defer temporaryAuthState.Unlock()
	temporaryAuthState.sessions = map[string]temporarySession{}
	temporaryAuthState.attempts = map[string]temporaryLoginAttempts{}
}

func temporaryAuthRequest(router http.Handler, method, path, body, cookie string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Origin", "http://localhost:3000")
	request.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		request.Header.Set("Cookie", cookie)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestTemporaryAuthLoginRejectsInvalidPassword(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("TEMP_AUTH_ENABLED", "true")
	t.Setenv("TEMP_AUTH_EMAIL", "admin@example.test")
	t.Setenv("TEMP_AUTH_PASSWORD", "correct-password")
	t.Setenv("WEB_ORIGIN", "http://localhost:3000")
	router := temporaryAuthTestRouter()
	response := temporaryAuthRequest(router, http.MethodPost, "/api/v1/auth/login", `{"email":"admin@example.test","password":"wrong-password"}`, "")
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", response.Header().Get("Cache-Control"))
	}
	if response.Header().Get("Set-Cookie") != "" {
		t.Fatal("invalid credentials must not create a session cookie")
	}
}

func TestTemporaryAuthSessionLifecycleAndRole(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("TEMP_AUTH_ENABLED", "true")
	t.Setenv("TEMP_AUTH_EMAIL", "admin@example.test")
	t.Setenv("TEMP_AUTH_PASSWORD", "correct-password")
	t.Setenv("WEB_ORIGIN", "http://localhost:3000")
	router := temporaryAuthTestRouter()
	login := temporaryAuthRequest(router, http.MethodPost, "/api/v1/auth/login", `{"email":"admin@example.test","password":"correct-password"}`, "")
	if login.Code != http.StatusOK {
		t.Fatalf("login status = %d, want %d: %s", login.Code, http.StatusOK, login.Body.String())
	}
	cookie := login.Result().Cookies()
	if len(cookie) != 1 || cookie[0].Name != temporarySessionCookie || !cookie[0].HttpOnly || cookie[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("login cookie = %#v, want HttpOnly SameSite=Lax session", cookie)
	}
	value := temporaryAuthRequest(router, http.MethodGet, "/api/v1/auth/session", "", cookie[0].Name+"="+cookie[0].Value)
	if value.Code != http.StatusOK {
		t.Fatalf("session status = %d, want %d", value.Code, http.StatusOK)
	}
	if value.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("session Cache-Control = %q, want no-store", value.Header().Get("Cache-Control"))
	}
	var session struct {
		UserID string `json:"userId"`
		Role   string `json:"role"`
	}
	if err := json.Unmarshal(value.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session.UserID != "admin@example.test" || session.Role != "ADMIN" {
		t.Fatalf("session = %#v, want configured identity with ADMIN role", session)
	}
	protected := temporaryAuthRequest(router, http.MethodGet, "/protected", "", cookie[0].Name+"="+cookie[0].Value)
	if protected.Code != http.StatusOK {
		t.Fatalf("protected status = %d, want %d", protected.Code, http.StatusOK)
	}
	if protected.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("protected API Cache-Control = %q, want no-store", protected.Header().Get("Cache-Control"))
	}
	logout := temporaryAuthRequest(router, http.MethodPost, "/api/v1/auth/logout", "", cookie[0].Name+"="+cookie[0].Value)
	if logout.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want %d", logout.Code, http.StatusNoContent)
	}
	protected = temporaryAuthRequest(router, http.MethodGet, "/protected", "", cookie[0].Name+"="+cookie[0].Value)
	if protected.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d, want %d", protected.Code, http.StatusUnauthorized)
	}
}

func TestTemporaryAuthIgnoresIdentityHeadersAndRequiresSession(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("TEMP_AUTH_ENABLED", "true")
	t.Setenv("TEMP_AUTH_EMAIL", "admin@example.test")
	t.Setenv("TEMP_AUTH_PASSWORD", "correct-password")
	t.Setenv("WEB_ORIGIN", "http://localhost:3000")
	router := temporaryAuthTestRouter()
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("X-Auth-Request-User", "attacker@example.test")
	request.Header.Set("X-Auth-Request-Role", "ADMIN")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("forged identity status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
}

func TestTemporaryAuthMutationsRequireConfiguredOrigin(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("TEMP_AUTH_ENABLED", "true")
	t.Setenv("TEMP_AUTH_EMAIL", "admin@example.test")
	t.Setenv("TEMP_AUTH_PASSWORD", "correct-password")
	t.Setenv("WEB_ORIGIN", "https://docflow.example.test")
	router := temporaryAuthTestRouter()
	response := temporaryAuthRequest(router, http.MethodPost, "/api/v1/auth/login", `{"email":"admin@example.test","password":"correct-password"}`, "")
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestTemporaryAuthConfigurationFailureBlocksProtectedHandler(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("TEMP_AUTH_ENABLED", "true")
	t.Setenv("TEMP_AUTH_EMAIL", "")
	t.Setenv("TEMP_AUTH_PASSWORD", "")
	t.Setenv("WEB_ORIGIN", "http://localhost:3000")
	router := temporaryAuthTestRouter()
	response := temporaryAuthRequest(router, http.MethodGet, "/protected", "", "")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}

func TestTemporaryAuthKeepsHealthCheckPublic(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("TEMP_AUTH_ENABLED", "true")
	t.Setenv("TEMP_AUTH_EMAIL", "admin@example.test")
	t.Setenv("TEMP_AUTH_PASSWORD", "correct-password")
	t.Setenv("WEB_ORIGIN", "http://localhost:3000")
	router := temporaryAuthTestRouter()
	response := temporaryAuthRequest(router, http.MethodGet, "/health", "", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
}

func TestTemporaryAuthRejectsExpiredSession(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("TEMP_AUTH_ENABLED", "true")
	t.Setenv("TEMP_AUTH_EMAIL", "admin@example.test")
	t.Setenv("TEMP_AUTH_PASSWORD", "correct-password")
	t.Setenv("WEB_ORIGIN", "http://localhost:3000")
	router := temporaryAuthTestRouter()
	temporaryAuthState.Lock()
	temporaryAuthState.sessions["expired"] = temporarySession{userID: "admin@example.test", role: "ADMIN", expires: time.Now().Add(-time.Second)}
	temporaryAuthState.Unlock()
	response := temporaryAuthRequest(router, http.MethodGet, "/protected", "", temporarySessionCookie+"=expired")
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
	temporaryAuthState.Lock()
	_, exists := temporaryAuthState.sessions["expired"]
	temporaryAuthState.Unlock()
	if exists {
		t.Fatal("expired session should be removed")
	}
}

func TestTemporaryAuthRejectsCrossOriginAuthenticatedMutation(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("TEMP_AUTH_ENABLED", "true")
	t.Setenv("TEMP_AUTH_EMAIL", "admin@example.test")
	t.Setenv("TEMP_AUTH_PASSWORD", "correct-password")
	t.Setenv("WEB_ORIGIN", "http://localhost:3000")
	router := temporaryAuthTestRouter()
	login := temporaryAuthRequest(router, http.MethodPost, "/api/v1/auth/login", `{"email":"admin@example.test","password":"correct-password"}`, "")
	cookie := login.Result().Cookies()[0]
	request := httptest.NewRequest(http.MethodPost, "/protected", nil)
	request.Header.Set("Cookie", temporarySessionCookie+"="+cookie.Value)
	request.Header.Set("Origin", "https://attacker.example.test")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestTemporaryAuthRateLimitsLoginByRemoteAddress(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("TEMP_AUTH_ENABLED", "true")
	t.Setenv("TEMP_AUTH_EMAIL", "admin@example.test")
	t.Setenv("TEMP_AUTH_PASSWORD", "correct-password")
	t.Setenv("WEB_ORIGIN", "http://localhost:3000")
	router := temporaryAuthTestRouter()
	for attempt := 1; attempt <= temporaryLoginLimit; attempt++ {
		response := temporaryAuthRequest(router, http.MethodPost, "/api/v1/auth/login", `{"email":"admin@example.test","password":"wrong"}`, "")
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want %d", attempt, response.Code, http.StatusUnauthorized)
		}
	}
	response := temporaryAuthRequest(router, http.MethodPost, "/api/v1/auth/login", `{"email":"admin@example.test","password":"wrong"}`, "")
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusTooManyRequests)
	}
}

func TestRequiredSSOTakesPrecedenceOverTemporaryAuth(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "true")
	t.Setenv("TEMP_AUTH_ENABLED", "true")
	t.Setenv("TEMP_AUTH_EMAIL", "admin@example.test")
	t.Setenv("TEMP_AUTH_PASSWORD", "correct-password")
	router := temporaryAuthTestRouter()
	response := temporaryAuthRequest(router, http.MethodGet, "/protected", "", "")
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("protected status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
	response = temporaryAuthRequest(router, http.MethodGet, "/api/v1/auth/session", "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("temporary session endpoint status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

func TestAuthMiddlewareAllowsLocalAdminForDevelopment(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	router := gin.New()
	router.Use(authMiddleware(), requireRole("ADMIN", "STAFF"))
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
}

func TestAuthMiddlewareViewerCannotWrite(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "true")
	router := gin.New()
	router.Use(authMiddleware(), requireRole("ADMIN", "STAFF"))
	router.POST("/", func(c *gin.Context) { c.Status(http.StatusOK) })

	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.Header.Set("X-Auth-Request-User", "viewer@example.ac.th")
	request.Header.Set("X-Auth-Request-Role", "VIEWER")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestAuthMiddlewareUsesConfiguredLocalUser(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("AUTH_LOCAL_USER", "kittayot.m")
	router := gin.New()
	router.Use(authMiddleware())
	router.GET("/", func(c *gin.Context) { c.String(http.StatusOK, currentUserID(c)) })

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Body.String() != "kittayot.m" {
		t.Fatalf("user = %q, want the configured local user", response.Body.String())
	}

	t.Setenv("AUTH_REQUIRED", "true")
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("AUTH_LOCAL_USER must never bypass required SSO, status = %d", response.Code)
	}
}
