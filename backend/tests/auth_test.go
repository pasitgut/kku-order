package tests

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	authpkg "document-command-center/backend/internal/auth"
	profilepkg "document-command-center/backend/internal/profile"
)

func TestAuthMiddlewareRejectsMissingIdentityWhenRequired(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "true")
	router := gin.New()
	router.Use(authpkg.AuthMiddleware())
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
}

func googleAuthTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	resetGoogleAuthState()
	router := gin.New()
	router.Use(authpkg.AuthMiddleware())
	authpkg.RegisterGoogleAuthRoutes(router)
	protectedHandler := func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"userId": authpkg.CurrentUserID(c), "role": c.GetString(authpkg.AuthRoleKey)})
	}
	router.GET("/protected", protectedHandler)
	router.POST("/protected", protectedHandler)
	router.GET("/api/v1/me", profilepkg.MeHandler(nil))
	router.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })
	return router
}

func resetGoogleAuthState() {
	authpkg.GoogleAuthState.
		Lock()
	defer authpkg.GoogleAuthState.Unlock()
	authpkg.GoogleAuthState.
		Sessions = map[string]authpkg.GoogleSession{}
	authpkg.GoogleAuthState.
		States = map[string]authpkg.GoogleOAuthState{}
}

func configureGoogleAuthEnv(t *testing.T) {
	t.Helper()
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("GOOGLE_AUTH_ENABLED", "true")
	t.Setenv("GOOGLE_AUTH_CLIENT_ID", "test-client-id")
	t.Setenv("GOOGLE_AUTH_CLIENT_SECRET", "test-client-secret")
	t.Setenv("GOOGLE_AUTH_REDIRECT_URL", "")
	t.Setenv("GOOGLE_AUTH_ALLOWED_DOMAINS", "")
	t.Setenv("GOOGLE_AUTH_ALLOWED_EMAILS", "")
	t.Setenv("GOOGLE_AUTH_ADMIN_EMAILS", "")
	t.Setenv("GOOGLE_AUTH_STAFF_EMAILS", "")
	t.Setenv("GOOGLE_AUTH_DEFAULT_ROLE", "")
	t.Setenv("WEB_ORIGIN", "http://localhost:3000")
}

func googleAuthRequest(router http.Handler, method, path string, cookies []*http.Cookie, origin string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func setupMockGoogleOAuth(t *testing.T, onToken func(url.Values) (int, map[string]any), onUserInfo func(string) (int, map[string]any)) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			status, payload := onToken(r.PostForm)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(payload)
		case "/userinfo":
			status, payload := onUserInfo(r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	prevEndpoints := authpkg.GoogleOAuthEndpointConfig
	prevClient := authpkg.GoogleAuthHTTPClient
	authpkg.GoogleOAuthEndpointConfig = authpkg.GoogleOAuthEndpoints{
		AuthURL:     "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:    server.URL + "/token",
		UserInfoURL: server.URL + "/userinfo",
	}
	authpkg.GoogleAuthHTTPClient = server.Client()
	t.Cleanup(func() {
		authpkg.GoogleOAuthEndpointConfig = prevEndpoints
		authpkg.GoogleAuthHTTPClient = prevClient
	})
}

func performGoogleLogin(t *testing.T, router http.Handler) (state string, codeChallenge string, stateCookie *http.Cookie) {
	t.Helper()
	resp := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/login", nil, "")
	if resp.Code != http.StatusFound {
		t.Fatalf("login redirect status = %d, want %d: %s", resp.Code, http.StatusFound, resp.Body.String())
	}
	location, err := url.Parse(resp.Header().Get("Location"))
	if err != nil {
		t.Fatalf("invalid redirect location %q: %v", resp.Header().Get("Location"), err)
	}
	q := location.Query()
	state = q.Get("state")
	codeChallenge = q.Get("code_challenge")
	stateCookie = findCookie(resp.Result().Cookies(), authpkg.GoogleOAuthStateCookie)
	if state == "" || codeChallenge == "" || stateCookie == nil || stateCookie.Value != state {
		t.Fatalf("missing oauth login state or cookie: state=%q cookie=%v", state, stateCookie)
	}
	return state, codeChallenge, stateCookie
}

func TestGoogleAuthRemovedPasswordLoginRoute(t *testing.T) {
	configureGoogleAuthEnv(t)
	router := googleAuthTestRouter()

	unauthResp := googleAuthRequest(router, http.MethodPost, "/api/v1/auth/login", nil, "http://localhost:3000")
	if unauthResp.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST /api/v1/auth/login status = %d, want %d", unauthResp.Code, http.StatusUnauthorized)
	}
	authpkg.GoogleAuthState.
		Lock()
	authpkg.GoogleAuthState.
		Sessions["active"] = authpkg.GoogleSession{UserID: "user@kku.ac.th", Role: "ADMIN", Expires: time.Now().Add(time.Hour)}
	authpkg.GoogleAuthState.
		Unlock()
	authResp := googleAuthRequest(router, http.MethodPost, "/api/v1/auth/login", []*http.Cookie{{Name: authpkg.GoogleSessionCookie, Value: "active"}}, "http://localhost:3000")
	if authResp.Code != http.StatusNotFound {
		t.Fatalf("authenticated POST /api/v1/auth/login status = %d, want %d", authResp.Code, http.StatusNotFound)
	}

	t.Setenv("GOOGLE_AUTH_ENABLED", "false")
	devResp := googleAuthRequest(router, http.MethodPost, "/api/v1/auth/login", nil, "http://localhost:3000")
	if devResp.Code != http.StatusNotFound {
		t.Fatalf("dev-mode POST /api/v1/auth/login status = %d, want %d", devResp.Code, http.StatusNotFound)
	}
}

func TestGoogleAuthLoginRedirectsWithPKCEAndSingleDomainHint(t *testing.T) {
	configureGoogleAuthEnv(t)
	t.Setenv("GOOGLE_AUTH_ALLOWED_DOMAINS", "KKU.AC.TH")
	router := googleAuthTestRouter()

	resp := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/login", nil, "")
	if resp.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", resp.Code, http.StatusFound)
	}
	if resp.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", resp.Header().Get("Cache-Control"))
	}
	location, err := url.Parse(resp.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if location.Host != "accounts.google.com" || location.Path != "/o/oauth2/v2/auth" {
		t.Fatalf("unexpected auth URL: %s", location.String())
	}
	q := location.Query()
	if q.Get("client_id") != "test-client-id" ||
		q.Get("redirect_uri") != "http://localhost:3000/backend/api/v1/auth/google/callback" ||
		q.Get("response_type") != "code" ||
		q.Get("scope") != "openid email profile" ||
		q.Get("code_challenge_method") != "S256" ||
		q.Get("prompt") != "select_account" ||
		q.Get("hd") != "kku.ac.th" {
		t.Fatalf("unexpected auth query params: %v", q)
	}
	stateCookie := findCookie(resp.Result().Cookies(), authpkg.GoogleOAuthStateCookie)
	if stateCookie == nil || !stateCookie.HttpOnly || stateCookie.SameSite != http.SameSiteLaxMode || stateCookie.Value != q.Get("state") {
		t.Fatalf("state cookie = %#v, want HttpOnly SameSite=Lax matching state", stateCookie)
	}

	// Multiple domains must omit hd parameter.
	t.Setenv("GOOGLE_AUTH_ALLOWED_DOMAINS", "kku.ac.th,kkumail.com")
	respMulti := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/login", nil, "")
	locMulti, _ := url.Parse(respMulti.Header().Get("Location"))
	if locMulti.Query().Get("hd") != "" {
		t.Fatalf("hd = %q, want empty when multiple domains configured", locMulti.Query().Get("hd"))
	}

	// Partial credentials (client ID empty, secret set) redirect back to login?error=not_configured.
	t.Setenv("GOOGLE_AUTH_CLIENT_ID", "")
	respUnconfigured := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/login", nil, "")
	if respUnconfigured.Code != http.StatusFound || respUnconfigured.Header().Get("Location") != "http://localhost:3000/login?error=not_configured" {
		t.Fatalf("unconfigured login redirect = %d %q", respUnconfigured.Code, respUnconfigured.Header().Get("Location"))
	}
}

func TestGoogleAuthTestLoginWhenCredentialsUnset(t *testing.T) {
	configureGoogleAuthEnv(t)
	t.Setenv("GOOGLE_AUTH_CLIENT_ID", "")
	t.Setenv("GOOGLE_AUTH_CLIENT_SECRET", "")
	router := googleAuthTestRouter()

	unauthSession := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/session", nil, "")
	if unauthSession.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated test-mode session status = %d, want 401", unauthSession.Code)
	}
	var unauthPayload struct {
		Authenticated bool `json:"authenticated"`
		TestMode      bool `json:"testMode"`
	}
	if err := json.Unmarshal(unauthSession.Body.Bytes(), &unauthPayload); err != nil || unauthPayload.Authenticated || !unauthPayload.TestMode {
		t.Fatalf("unauth session payload = %+v, err=%v", unauthPayload, err)
	}

	loginResp := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/login", nil, "")
	if loginResp.Code != http.StatusFound || loginResp.Header().Get("Location") != "http://localhost:3000/" {
		t.Fatalf("test login = %d %q, want 302 to http://localhost:3000/", loginResp.Code, loginResp.Header().Get("Location"))
	}
	sessionCookie := findCookie(loginResp.Result().Cookies(), authpkg.GoogleSessionCookie)
	if sessionCookie == nil || !sessionCookie.HttpOnly {
		t.Fatalf("expected session cookie from test login, got %#v", sessionCookie)
	}

	protectedResp := googleAuthRequest(router, http.MethodGet, "/protected", []*http.Cookie{sessionCookie}, "")
	if protectedResp.Code != http.StatusOK {
		t.Fatalf("protected status with test session = %d, want 200", protectedResp.Code)
	}
}

func TestGoogleAuthFullLifecycleAndMeHandler(t *testing.T) {
	configureGoogleAuthEnv(t)
	var receivedChallenge string
	setupMockGoogleOAuth(t, func(form url.Values) (int, map[string]any) {
		if form.Get("code") != "auth-code-123" ||
			form.Get("client_id") != "test-client-id" ||
			form.Get("client_secret") != "test-client-secret" ||
			form.Get("redirect_uri") != "http://localhost:3000/backend/api/v1/auth/google/callback" ||
			form.Get("grant_type") != "authorization_code" {
			t.Fatalf("unexpected token form: %v", form)
		}
		sum := sha256.Sum256([]byte(form.Get("code_verifier")))
		gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
		if gotChallenge != receivedChallenge {
			t.Fatalf("PKCE verifier mismatch: got challenge %q, want %q", gotChallenge, receivedChallenge)
		}
		return http.StatusOK, map[string]any{"access_token": "tok-123"}
	}, func(authHeader string) (int, map[string]any) {
		if authHeader != "Bearer tok-123" {
			t.Fatalf("Authorization = %q, want Bearer tok-123", authHeader)
		}
		return http.StatusOK, map[string]any{
			"sub":            "sub-1",
			"email":          "Staff@Example.com",
			"email_verified": true,
			"name":           "สมชาย ใจดี",
		}
	})

	router := googleAuthTestRouter()
	state, challenge, stateCookie := performGoogleLogin(t, router)
	receivedChallenge = challenge

	callbackPath := "/api/v1/auth/google/callback?code=auth-code-123&state=" + url.QueryEscape(state)
	callbackResp := googleAuthRequest(router, http.MethodGet, callbackPath, []*http.Cookie{stateCookie}, "")
	if callbackResp.Code != http.StatusFound || callbackResp.Header().Get("Location") != "http://localhost:3000/" {
		t.Fatalf("callback = %d %q, want 302 to http://localhost:3000/", callbackResp.Code, callbackResp.Header().Get("Location"))
	}
	cookies := callbackResp.Result().Cookies()
	sessionCookie := findCookie(cookies, authpkg.GoogleSessionCookie)
	if sessionCookie == nil || !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.Value == "" {
		t.Fatalf("session cookie = %#v, want HttpOnly SameSite=Lax cookie", sessionCookie)
	}
	clearedState := findCookie(cookies, authpkg.GoogleOAuthStateCookie)
	if clearedState == nil || clearedState.MaxAge >= 0 {
		t.Fatalf("state cookie was not cleared: %#v", clearedState)
	}

	sessionResp := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/session", []*http.Cookie{sessionCookie}, "")
	if sessionResp.Code != http.StatusOK {
		t.Fatalf("session status = %d, want 200: %s", sessionResp.Code, sessionResp.Body.String())
	}
	if sessionResp.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("session Cache-Control = %q, want no-store", sessionResp.Header().Get("Cache-Control"))
	}
	var sessionBody struct {
		Authenticated bool   `json:"authenticated"`
		UserID        string `json:"userId"`
		Role          string `json:"role"`
		DisplayName   string `json:"displayName"`
		Email         string `json:"email"`
	}
	if err := json.Unmarshal(sessionResp.Body.Bytes(), &sessionBody); err != nil {
		t.Fatal(err)
	}
	if !sessionBody.Authenticated || sessionBody.UserID != "staff@example.com" || sessionBody.Role != "ADMIN" || sessionBody.DisplayName != "สมชาย ใจดี" || sessionBody.Email != "staff@example.com" {
		t.Fatalf("session payload = %+v", sessionBody)
	}

	protectedResp := googleAuthRequest(router, http.MethodGet, "/protected", []*http.Cookie{sessionCookie}, "")
	if protectedResp.Code != http.StatusOK || protectedResp.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("protected = %d Cache-Control=%q", protectedResp.Code, protectedResp.Header().Get("Cache-Control"))
	}

	meResp := googleAuthRequest(router, http.MethodGet, "/api/v1/me", []*http.Cookie{sessionCookie}, "")
	if meResp.Code != http.StatusOK {
		t.Fatalf("me status = %d: %s", meResp.Code, meResp.Body.String())
	}
	var mePayload struct {
		Data profilepkg.MeResponse `json:"data"`
	}
	if err := json.Unmarshal(meResp.Body.Bytes(), &mePayload); err != nil {
		t.Fatal(err)
	}
	if mePayload.Data.AuthMode != "google" || mePayload.Data.DisplayName != "สมชาย ใจดี" || mePayload.Data.Email != "staff@example.com" || mePayload.Data.UserID != "staff@example.com" {
		t.Fatalf("me response = %+v", mePayload.Data)
	}

	logoutResp := googleAuthRequest(router, http.MethodPost, "/api/v1/auth/logout", []*http.Cookie{sessionCookie}, "http://localhost:3000")
	if logoutResp.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", logoutResp.Code)
	}
	clearedSession := findCookie(logoutResp.Result().Cookies(), authpkg.GoogleSessionCookie)
	if clearedSession == nil || clearedSession.MaxAge >= 0 {
		t.Fatalf("logout did not clear session cookie: %#v", clearedSession)
	}

	revokedResp := googleAuthRequest(router, http.MethodGet, "/protected", []*http.Cookie{sessionCookie}, "")
	if revokedResp.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d, want 401", revokedResp.Code)
	}
}

func TestGoogleAuthCallbackValidationAndErrors(t *testing.T) {
	configureGoogleAuthEnv(t)
	verified := true
	setupMockGoogleOAuth(t, func(url.Values) (int, map[string]any) {
		return http.StatusOK, map[string]any{"access_token": "tok"}
	}, func(string) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"sub":            "sub-1",
			"email":          "user@kku.ac.th",
			"email_verified": verified,
			"name":           "User",
		}
	})
	router := googleAuthTestRouter()

	// Missing state cookie -> invalid_state.
	state, _, stateCookie := performGoogleLogin(t, router)
	resp := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/callback?code=abc&state="+url.QueryEscape(state), nil, "")
	if resp.Code != http.StatusFound || resp.Header().Get("Location") != "http://localhost:3000/login?error=invalid_state" {
		t.Fatalf("missing cookie redirect = %d %q", resp.Code, resp.Header().Get("Location"))
	}

	// Mismatched state cookie -> invalid_state.
	state, _, stateCookie = performGoogleLogin(t, router)
	resp = googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/callback?code=abc&state=wrong-state", []*http.Cookie{stateCookie}, "")
	if resp.Code != http.StatusFound || resp.Header().Get("Location") != "http://localhost:3000/login?error=invalid_state" {
		t.Fatalf("mismatched state redirect = %d %q", resp.Code, resp.Header().Get("Location"))
	}

	// State replay: first succeeds, second fails with invalid_state.
	state, _, stateCookie = performGoogleLogin(t, router)
	respFirst := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/callback?code=abc&state="+url.QueryEscape(state), []*http.Cookie{stateCookie}, "")
	if respFirst.Code != http.StatusFound || respFirst.Header().Get("Location") != "http://localhost:3000/" {
		t.Fatalf("first callback = %d %q", respFirst.Code, respFirst.Header().Get("Location"))
	}
	respReplay := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/callback?code=abc&state="+url.QueryEscape(state), []*http.Cookie{stateCookie}, "")
	if respReplay.Code != http.StatusFound || respReplay.Header().Get("Location") != "http://localhost:3000/login?error=invalid_state" {
		t.Fatalf("replay redirect = %d %q", respReplay.Code, respReplay.Header().Get("Location"))
	}

	// access_denied -> cancelled.
	state, _, stateCookie = performGoogleLogin(t, router)
	respDenied := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/callback?error=access_denied&state="+url.QueryEscape(state), []*http.Cookie{stateCookie}, "")
	if respDenied.Code != http.StatusFound || respDenied.Header().Get("Location") != "http://localhost:3000/login?error=cancelled" {
		t.Fatalf("access_denied redirect = %d %q", respDenied.Code, respDenied.Header().Get("Location"))
	}

	// Other oauth error -> oauth_failed.
	respErr := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/callback?error=server_error", nil, "")
	if respErr.Code != http.StatusFound || respErr.Header().Get("Location") != "http://localhost:3000/login?error=oauth_failed" {
		t.Fatalf("server_error redirect = %d %q", respErr.Code, respErr.Header().Get("Location"))
	}

	// Unverified email -> unverified_email and no session cookie.
	verified = false
	state, _, stateCookie = performGoogleLogin(t, router)
	respUnverified := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/callback?code=abc&state="+url.QueryEscape(state), []*http.Cookie{stateCookie}, "")
	if respUnverified.Code != http.StatusFound || respUnverified.Header().Get("Location") != "http://localhost:3000/login?error=unverified_email" {
		t.Fatalf("unverified redirect = %d %q", respUnverified.Code, respUnverified.Header().Get("Location"))
	}
	if findCookie(respUnverified.Result().Cookies(), authpkg.GoogleSessionCookie) != nil {
		t.Fatal("unverified email must not issue a session cookie")
	}
}

func TestGoogleAuthAllowlistAndRoles(t *testing.T) {
	configureGoogleAuthEnv(t)
	currentEmail := "anyone@gmail.com"
	setupMockGoogleOAuth(t, func(url.Values) (int, map[string]any) {
		return http.StatusOK, map[string]any{"access_token": "tok"}
	}, func(string) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"sub":            "sub-1",
			"email":          currentEmail,
			"email_verified": true,
			"name":           "Tester",
		}
	})
	router := googleAuthTestRouter()

	callbackWithEmail := func(email string) *httptest.ResponseRecorder {
		currentEmail = email
		state, _, stateCookie := performGoogleLogin(t, router)
		return googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/callback?code=abc&state="+url.QueryEscape(state), []*http.Cookie{stateCookie}, "")
	}
	sessionRole := func(resp *httptest.ResponseRecorder) string {
		cookie := findCookie(resp.Result().Cookies(), authpkg.GoogleSessionCookie)
		if cookie == nil {
			t.Fatalf("expected session cookie for %s", currentEmail)
		}
		sResp := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/session", []*http.Cookie{cookie}, "")
		var payload struct {
			Role string `json:"role"`
		}
		_ = json.Unmarshal(sResp.Body.Bytes(), &payload)
		return payload.Role
	}

	// Open by default when allowlists are empty -> any verified Google account gets ADMIN.
	resp := callbackWithEmail("anyone@gmail.com")
	if resp.Header().Get("Location") != "http://localhost:3000/" || sessionRole(resp) != "ADMIN" {
		t.Fatalf("open default failed: location=%q", resp.Header().Get("Location"))
	}

	// Domain allowlist blocks gmail, permits kku.ac.th and explicit email exception.
	t.Setenv("GOOGLE_AUTH_ALLOWED_DOMAINS", "kku.ac.th,kkumail.com")
	t.Setenv("GOOGLE_AUTH_ALLOWED_EMAILS", "guest@gmail.com")
	respBlocked := callbackWithEmail("stranger@gmail.com")
	if respBlocked.Header().Get("Location") != "http://localhost:3000/login?error=domain_not_allowed" {
		t.Fatalf("disallowed domain redirect = %q", respBlocked.Header().Get("Location"))
	}
	if findCookie(respBlocked.Result().Cookies(), authpkg.GoogleSessionCookie) != nil {
		t.Fatal("disallowed domain must not set session cookie")
	}

	respGuest := callbackWithEmail("guest@gmail.com")
	if respGuest.Header().Get("Location") != "http://localhost:3000/" {
		t.Fatalf("allowed email redirect = %q", respGuest.Header().Get("Location"))
	}

	// Role mapping with admin/staff lists.
	t.Setenv("GOOGLE_AUTH_ADMIN_EMAILS", "admin@kku.ac.th")
	t.Setenv("GOOGLE_AUTH_STAFF_EMAILS", "staff@kku.ac.th")
	if role := sessionRole(callbackWithEmail("admin@kku.ac.th")); role != "ADMIN" {
		t.Fatalf("admin role = %q, want ADMIN", role)
	}
	if role := sessionRole(callbackWithEmail("staff@kku.ac.th")); role != "STAFF" {
		t.Fatalf("staff role = %q, want STAFF", role)
	}
	if role := sessionRole(callbackWithEmail("member@kku.ac.th")); role != "VIEWER" {
		t.Fatalf("default role with lists = %q, want VIEWER", role)
	}

	t.Setenv("GOOGLE_AUTH_DEFAULT_ROLE", "STAFF")
	if role := sessionRole(callbackWithEmail("member@kkumail.com")); role != "STAFF" {
		t.Fatalf("configured default role = %q, want STAFF", role)
	}
}

func TestGoogleAuthIgnoresIdentityHeadersAndRequiresSession(t *testing.T) {
	configureGoogleAuthEnv(t)
	router := googleAuthTestRouter()
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("X-Auth-Request-User", "attacker@example.test")
	request.Header.Set("X-Auth-Request-Role", "ADMIN")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("forged identity status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
}

func TestGoogleAuthRejectsCrossOriginMutations(t *testing.T) {
	configureGoogleAuthEnv(t)
	router := googleAuthTestRouter()
	authpkg.GoogleAuthState.
		Lock()
	authpkg.GoogleAuthState.
		Sessions["valid-token"] = authpkg.GoogleSession{
		UserID:  "user@kku.ac.th",
		Role:    "ADMIN",
		Expires: time.Now().Add(time.Hour),
	}
	authpkg.GoogleAuthState.
		Unlock()
	cookie := &http.Cookie{Name: authpkg.GoogleSessionCookie, Value: "valid-token"}

	resp := googleAuthRequest(router, http.MethodPost, "/protected", []*http.Cookie{cookie}, "https://attacker.example.test")
	if resp.Code != http.StatusForbidden {
		t.Fatalf("cross-origin mutation status = %d, want 403", resp.Code)
	}

	logoutResp := googleAuthRequest(router, http.MethodPost, "/api/v1/auth/logout", []*http.Cookie{cookie}, "https://attacker.example.test")
	if logoutResp.Code != http.StatusForbidden {
		t.Fatalf("cross-origin logout status = %d, want 403", logoutResp.Code)
	}
}

func TestGoogleAuthConfigurationFailureBlocksProtectedHandler(t *testing.T) {
	configureGoogleAuthEnv(t)
	t.Setenv("GOOGLE_AUTH_CLIENT_ID", "only-client-id")
	t.Setenv("GOOGLE_AUTH_CLIENT_SECRET", "")
	router := googleAuthTestRouter()

	protected := googleAuthRequest(router, http.MethodGet, "/protected", nil, "")
	if protected.Code != http.StatusServiceUnavailable {
		t.Fatalf("protected status = %d, want 503", protected.Code)
	}
	session := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/session", nil, "")
	if session.Code != http.StatusServiceUnavailable {
		t.Fatalf("session status = %d, want 503", session.Code)
	}
}

func TestGoogleAuthKeepsHealthCheckPublic(t *testing.T) {
	configureGoogleAuthEnv(t)
	router := googleAuthTestRouter()
	response := googleAuthRequest(router, http.MethodGet, "/health", nil, "")
	if response.Code != http.StatusOK {
		t.Fatalf("health status = %d, want 200", response.Code)
	}
}

func TestGoogleAuthRejectsExpiredSession(t *testing.T) {
	configureGoogleAuthEnv(t)
	router := googleAuthTestRouter()
	authpkg.GoogleAuthState.
		Lock()
	authpkg.GoogleAuthState.
		Sessions["expired"] = authpkg.GoogleSession{
		UserID:  "user@kku.ac.th",
		Role:    "ADMIN",
		Expires: time.Now().Add(-time.Second),
	}
	authpkg.GoogleAuthState.
		Unlock()

	resp := googleAuthRequest(router, http.MethodGet, "/protected", []*http.Cookie{{Name: authpkg.GoogleSessionCookie, Value: "expired"}}, "")
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("expired session status = %d, want 401", resp.Code)
	}
	authpkg.GoogleAuthState.
		Lock()
	_, exists := authpkg.GoogleAuthState.Sessions["expired"]
	authpkg.GoogleAuthState.
		Unlock()
	if exists {
		t.Fatal("expired session should be pruned")
	}
}

func TestRequiredSSOTakesPrecedenceOverGoogleAuth(t *testing.T) {
	configureGoogleAuthEnv(t)
	t.Setenv("AUTH_REQUIRED", "true")
	router := googleAuthTestRouter()

	protected := googleAuthRequest(router, http.MethodGet, "/protected", nil, "")
	if protected.Code != http.StatusUnauthorized {
		t.Fatalf("protected status = %d, want 401", protected.Code)
	}
	session := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/session", nil, "")
	if session.Code != http.StatusNotFound {
		t.Fatalf("session endpoint status = %d, want 404", session.Code)
	}
	login := googleAuthRequest(router, http.MethodGet, "/api/v1/auth/google/login", nil, "")
	if login.Code != http.StatusNotFound {
		t.Fatalf("google login endpoint status = %d, want 404", login.Code)
	}
}

func TestAuthMiddlewareAllowsLocalAdminForDevelopment(t *testing.T) {
	t.Setenv("AUTH_REQUIRED", "false")
	t.Setenv("GOOGLE_AUTH_ENABLED", "false")
	router := gin.New()
	router.Use(authpkg.AuthMiddleware(), authpkg.RequireRole("ADMIN", "STAFF"))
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
	router.Use(authpkg.AuthMiddleware(), authpkg.RequireRole("ADMIN", "STAFF"))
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
	t.Setenv("GOOGLE_AUTH_ENABLED", "false")
	t.Setenv("AUTH_LOCAL_USER", "kittayot.m")
	router := gin.New()
	router.Use(authpkg.AuthMiddleware())
	router.GET("/", func(c *gin.Context) { c.String(http.StatusOK, authpkg.CurrentUserID(c)) })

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
