package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	googleSessionCookie    = "docflow_session"
	googleOAuthStateCookie = "docflow_oauth_state"
	googleSessionTTL       = 12 * time.Hour
	googleOAuthStateTTL    = 10 * time.Minute
	maxPendingOAuthStates  = 1024
	maxGoogleResponseBytes = 64 << 10
)

type googleOAuthEndpoints struct {
	authURL     string
	tokenURL    string
	userInfoURL string
}

var googleOAuthEndpointConfig = googleOAuthEndpoints{
	authURL:     "https://accounts.google.com/o/oauth2/v2/auth",
	tokenURL:    "https://oauth2.googleapis.com/token",
	userInfoURL: "https://openidconnect.googleapis.com/v1/userinfo",
}

var googleAuthHTTPClient = &http.Client{Timeout: 10 * time.Second}

type googleSession struct {
	userID      string
	role        string
	displayName string
	email       string
	expires     time.Time
}

type googleOAuthState struct {
	codeVerifier string
	expires      time.Time
}

var googleAuthState = struct {
	sync.Mutex
	sessions map[string]googleSession
	states   map[string]googleOAuthState
}{
	sessions: map[string]googleSession{},
	states:   map[string]googleOAuthState{},
}

func googleAuthEnabled() bool {
	value := strings.ToLower(strings.TrimSpace(getenv("GOOGLE_AUTH_ENABLED", "false")))
	return (value == "1" || value == "true" || value == "yes") && !authRequired()
}

func googleAuthEndpoint(path string) bool {
	return path == "/api/v1/auth/google/login" ||
		path == "/api/v1/auth/google/callback" ||
		path == "/api/v1/auth/session" ||
		path == "/api/v1/auth/logout"
}

func registerGoogleAuthRoutes(router gin.IRoutes) {
	router.GET("/api/v1/auth/google/login", googleLoginHandler)
	router.GET("/api/v1/auth/google/callback", googleCallbackHandler)
	router.GET("/api/v1/auth/session", googleSessionHandler)
	router.POST("/api/v1/auth/logout", googleLogoutHandler)
}

func googleNoStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
}

func isAllowedHTTPOriginHost(scheme, hostname string) bool {
	if strings.EqualFold(scheme, "https") {
		return true
	}
	if !strings.EqualFold(scheme, "http") {
		return false
	}
	host := strings.ToLower(hostname)
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func googleOriginConfigured() bool {
	origin, err := url.Parse(strings.TrimSpace(getenv("WEB_ORIGIN", "http://localhost:3000")))
	if err != nil || origin.Scheme == "" || origin.Host == "" || (origin.Path != "" && origin.Path != "/") || origin.RawQuery != "" || origin.Fragment != "" || origin.User != nil {
		return false
	}
	return isAllowedHTTPOriginHost(origin.Scheme, origin.Hostname())
}

func googleWebOrigin() (string, bool) {
	if !googleOriginConfigured() {
		return "", false
	}
	origin, err := url.Parse(strings.TrimSpace(getenv("WEB_ORIGIN", "http://localhost:3000")))
	if err != nil {
		return "", false
	}
	return strings.ToLower(origin.Scheme) + "://" + origin.Host, true
}

func googleOriginAllowed(c *gin.Context) bool {
	want, err := url.Parse(strings.TrimSpace(getenv("WEB_ORIGIN", "http://localhost:3000")))
	got, gotErr := url.Parse(strings.TrimSpace(c.GetHeader("Origin")))
	if err != nil || gotErr != nil || !googleOriginConfigured() || want.Scheme == "" || want.Host == "" || (want.Path != "" && want.Path != "/") || want.RawQuery != "" || want.Fragment != "" {
		return false
	}
	return strings.EqualFold(got.Scheme, want.Scheme) && strings.EqualFold(got.Host, want.Host) && got.User == nil && got.Path == "" && got.RawQuery == "" && got.Fragment == ""
}

func googleCookieSecure() bool {
	origin, err := url.Parse(strings.TrimSpace(getenv("WEB_ORIGIN", "http://localhost:3000")))
	return err == nil && strings.EqualFold(origin.Scheme, "https")
}

func googleRedirectURI() (string, bool) {
	if custom := strings.TrimSpace(getenv("GOOGLE_AUTH_REDIRECT_URL", "")); custom != "" {
		parsed, err := url.Parse(custom)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
			return "", false
		}
		if !isAllowedHTTPOriginHost(parsed.Scheme, parsed.Hostname()) {
			return "", false
		}
		return parsed.String(), true
	}
	webOrigin, ok := googleWebOrigin()
	if !ok {
		return "", false
	}
	return webOrigin + "/backend/api/v1/auth/google/callback", true
}

func googleAuthConfig() (clientID, clientSecret, redirectURI string, ok bool) {
	clientID = strings.TrimSpace(getenv("GOOGLE_AUTH_CLIENT_ID", ""))
	clientSecret = strings.TrimSpace(getenv("GOOGLE_AUTH_CLIENT_SECRET", ""))
	redirectURI, redirectOK := googleRedirectURI()
	if clientID == "" || clientSecret == "" || !googleOriginConfigured() || !redirectOK {
		return "", "", "", false
	}
	return clientID, clientSecret, redirectURI, true
}

func googleTestLoginEnabled() bool {
	return googleAuthEnabled() &&
		googleOriginConfigured() &&
		strings.TrimSpace(getenv("GOOGLE_AUTH_CLIENT_ID", "")) == "" &&
		strings.TrimSpace(getenv("GOOGLE_AUTH_CLIENT_SECRET", "")) == ""
}

func googleSessionConfigCheck(c *gin.Context) bool {
	_, _, _, ok := googleAuthConfig()
	if !ok && !googleTestLoginEnabled() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ยังไม่ได้ตั้งค่าระบบเข้าสู่ระบบด้วย Google"})
		c.Abort()
		return false
	}
	return true
}

func parseCSVList(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.ToLower(strings.TrimSpace(part))
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func googleAllowedDomains() []string {
	rawDomains := parseCSVList(getenv("GOOGLE_AUTH_ALLOWED_DOMAINS", ""))
	domains := make([]string, 0, len(rawDomains))
	for _, domain := range rawDomains {
		cleaned := strings.TrimPrefix(domain, "@")
		if cleaned != "" {
			domains = append(domains, cleaned)
		}
	}
	return domains
}

func googleEmailAllowed(email string) bool {
	normalized := strings.ToLower(strings.TrimSpace(email))
	parts := strings.Split(normalized, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	domain := parts[1]

	allowedDomains := googleAllowedDomains()
	allowedEmails := parseCSVList(getenv("GOOGLE_AUTH_ALLOWED_EMAILS", ""))
	if len(allowedDomains) == 0 && len(allowedEmails) == 0 {
		return true
	}
	for _, candidate := range allowedEmails {
		if normalized == candidate {
			return true
		}
	}
	for _, candidate := range allowedDomains {
		if domain == candidate {
			return true
		}
	}
	return false
}

func googleRoleForEmail(email string) string {
	normalized := strings.ToLower(strings.TrimSpace(email))
	admins := parseCSVList(getenv("GOOGLE_AUTH_ADMIN_EMAILS", ""))
	for _, candidate := range admins {
		if normalized == candidate {
			return "ADMIN"
		}
	}
	staff := parseCSVList(getenv("GOOGLE_AUTH_STAFF_EMAILS", ""))
	for _, candidate := range staff {
		if normalized == candidate {
			return "STAFF"
		}
	}
	defaultRole := normalizeRole(getenv("GOOGLE_AUTH_DEFAULT_ROLE", ""))
	switch defaultRole {
	case "ADMIN", "STAFF", "DEVELOPER", "VIEWER":
		return defaultRole
	}
	if len(admins) == 0 && len(staff) == 0 {
		return "ADMIN"
	}
	return "VIEWER"
}

func namedCookie(c *gin.Context, name string) string {
	cookie, err := c.Request.Cookie(name)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func setGoogleCookie(c *gin.Context, name, value string, expires time.Time, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   googleCookieSecure(),
		SameSite: http.SameSiteLaxMode,
	})
}

func clearGoogleCookie(c *gin.Context, name string) {
	setGoogleCookie(c, name, "", time.Unix(1, 0), -1)
}

func randomBase64Token() (string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(random[:]), nil
}

func storeOAuthState(state, codeVerifier string, now time.Time) {
	googleAuthState.Lock()
	defer googleAuthState.Unlock()
	for existing, entry := range googleAuthState.states {
		if !entry.expires.After(now) {
			delete(googleAuthState.states, existing)
		}
	}
	for len(googleAuthState.states) >= maxPendingOAuthStates {
		var oldestKey string
		var oldestTime time.Time
		for key, entry := range googleAuthState.states {
			if oldestKey == "" || entry.expires.Before(oldestTime) {
				oldestKey = key
				oldestTime = entry.expires
			}
		}
		if oldestKey == "" {
			break
		}
		delete(googleAuthState.states, oldestKey)
	}
	googleAuthState.states[state] = googleOAuthState{
		codeVerifier: codeVerifier,
		expires:      now.Add(googleOAuthStateTTL),
	}
}

func consumeOAuthState(state string, now time.Time) (googleOAuthState, bool) {
	googleAuthState.Lock()
	defer googleAuthState.Unlock()
	entry, ok := googleAuthState.states[state]
	delete(googleAuthState.states, state)
	if !ok || !entry.expires.After(now) {
		return googleOAuthState{}, false
	}
	return entry, true
}

func deleteOAuthState(state string) {
	if state == "" {
		return
	}
	googleAuthState.Lock()
	delete(googleAuthState.states, state)
	googleAuthState.Unlock()
}

func googleSessionForToken(token string, now time.Time) (googleSession, bool) {
	if token == "" {
		return googleSession{}, false
	}
	googleAuthState.Lock()
	defer googleAuthState.Unlock()
	session, ok := googleAuthState.sessions[token]
	if !ok {
		return googleSession{}, false
	}
	if !session.expires.After(now) {
		delete(googleAuthState.sessions, token)
		return googleSession{}, false
	}
	return session, true
}

func googleLoginHandler(c *gin.Context) {
	googleNoStore(c)
	if !googleAuthEnabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเส้นทาง"})
		return
	}
	if googleTestLoginEnabled() {
		webOrigin, originOK := googleWebOrigin()
		if !originOK {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ยังไม่ได้ตั้งค่าระบบเข้าสู่ระบบด้วย Google"})
			return
		}
		sessionToken, err := randomBase64Token()
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ระบบไม่สามารถเริ่มการยืนยันตัวตนได้"})
			return
		}
		now := time.Now()
		email := "admin@kku.ac.th"
		role := googleRoleForEmail(email)
		googleAuthState.Lock()
		for existing, session := range googleAuthState.sessions {
			if !session.expires.After(now) {
				delete(googleAuthState.sessions, existing)
			}
		}
		googleAuthState.sessions[sessionToken] = googleSession{
			userID:      email,
			role:        role,
			displayName: "ผู้ดูแลระบบ (โหมดทดสอบ)",
			email:       email,
			expires:     now.Add(googleSessionTTL),
		}
		googleAuthState.Unlock()
		setGoogleCookie(c, googleSessionCookie, sessionToken, now.Add(googleSessionTTL), int(googleSessionTTL.Seconds()))
		c.Redirect(http.StatusFound, webOrigin+"/")
		return
	}
	clientID, _, redirectURI, ok := googleAuthConfig()
	if !ok {
		if webOrigin, originOK := googleWebOrigin(); originOK {
			c.Redirect(http.StatusFound, webOrigin+"/login?error=not_configured")
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ยังไม่ได้ตั้งค่าระบบเข้าสู่ระบบด้วย Google"})
		return
	}

	state, err := randomBase64Token()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ระบบไม่สามารถเริ่มการยืนยันตัวตนได้"})
		return
	}
	codeVerifier, err := randomBase64Token()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ระบบไม่สามารถเริ่มการยืนยันตัวตนได้"})
		return
	}
	challengeSum := sha256.Sum256([]byte(codeVerifier))
	codeChallenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	now := time.Now()
	storeOAuthState(state, codeVerifier, now)
	setGoogleCookie(c, googleOAuthStateCookie, state, now.Add(googleOAuthStateTTL), int(googleOAuthStateTTL.Seconds()))

	authTarget, err := url.Parse(googleOAuthEndpointConfig.authURL)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ไม่สามารถสร้างลิงก์เข้าสู่ระบบ Google ได้"})
		return
	}
	query := authTarget.Query()
	query.Set("client_id", clientID)
	query.Set("redirect_uri", redirectURI)
	query.Set("response_type", "code")
	query.Set("scope", "openid email profile")
	query.Set("state", state)
	query.Set("code_challenge", codeChallenge)
	query.Set("code_challenge_method", "S256")
	query.Set("prompt", "select_account")
	if domains := googleAllowedDomains(); len(domains) == 1 {
		query.Set("hd", domains[0])
	}
	authTarget.RawQuery = query.Encode()

	c.Redirect(http.StatusFound, authTarget.String())
}

func googleCallbackHandler(c *gin.Context) {
	googleNoStore(c)
	if !googleAuthEnabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเส้นทาง"})
		return
	}
	clientID, clientSecret, redirectURI, ok := googleAuthConfig()
	webOrigin, originOK := googleWebOrigin()
	if !ok || !originOK {
		if originOK {
			c.Redirect(http.StatusFound, webOrigin+"/login?error=not_configured")
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ยังไม่ได้ตั้งค่าระบบเข้าสู่ระบบด้วย Google"})
		return
	}

	clearGoogleCookie(c, googleOAuthStateCookie)
	redirectLoginError := func(code string) {
		c.Redirect(http.StatusFound, webOrigin+"/login?error="+url.QueryEscape(code))
	}

	if oauthErr := strings.TrimSpace(c.Query("error")); oauthErr != "" {
		deleteOAuthState(strings.TrimSpace(c.Query("state")))
		if oauthErr == "access_denied" {
			redirectLoginError("cancelled")
			return
		}
		redirectLoginError("oauth_failed")
		return
	}

	state := strings.TrimSpace(c.Query("state"))
	stateCookie := namedCookie(c, googleOAuthStateCookie)
	if state == "" || stateCookie == "" || subtle.ConstantTimeCompare([]byte(state), []byte(stateCookie)) != 1 {
		deleteOAuthState(state)
		redirectLoginError("invalid_state")
		return
	}

	pending, validState := consumeOAuthState(state, time.Now())
	if !validState {
		redirectLoginError("invalid_state")
		return
	}

	code := strings.TrimSpace(c.Query("code"))
	if code == "" {
		redirectLoginError("oauth_failed")
		return
	}

	form := url.Values{}
	form.Set("code", code)
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("redirect_uri", redirectURI)
	form.Set("grant_type", "authorization_code")
	form.Set("code_verifier", pending.codeVerifier)

	tokenReq, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, googleOAuthEndpointConfig.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		redirectLoginError("oauth_failed")
		return
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenReq.Header.Set("Accept", "application/json")

	tokenResp, err := googleAuthHTTPClient.Do(tokenReq)
	if err != nil {
		redirectLoginError("oauth_failed")
		return
	}
	tokenBody, readErr := io.ReadAll(io.LimitReader(tokenResp.Body, maxGoogleResponseBytes))
	tokenResp.Body.Close()
	if readErr != nil || tokenResp.StatusCode != http.StatusOK {
		redirectLoginError("oauth_failed")
		return
	}

	var tokenPayload struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(tokenBody, &tokenPayload); err != nil || strings.TrimSpace(tokenPayload.AccessToken) == "" {
		redirectLoginError("oauth_failed")
		return
	}

	userReq, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, googleOAuthEndpointConfig.userInfoURL, nil)
	if err != nil {
		redirectLoginError("oauth_failed")
		return
	}
	userReq.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	userReq.Header.Set("Accept", "application/json")

	userResp, err := googleAuthHTTPClient.Do(userReq)
	if err != nil {
		redirectLoginError("oauth_failed")
		return
	}
	userBody, readErr := io.ReadAll(io.LimitReader(userResp.Body, maxGoogleResponseBytes))
	userResp.Body.Close()
	if readErr != nil || userResp.StatusCode != http.StatusOK {
		redirectLoginError("oauth_failed")
		return
	}

	var userInfo struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Sub           string `json:"sub"`
	}
	if err := json.Unmarshal(userBody, &userInfo); err != nil {
		redirectLoginError("oauth_failed")
		return
	}

	email := strings.ToLower(strings.TrimSpace(userInfo.Email))
	if email == "" || !userInfo.EmailVerified {
		redirectLoginError("unverified_email")
		return
	}
	if !googleEmailAllowed(email) {
		redirectLoginError("domain_not_allowed")
		return
	}

	sessionToken, err := randomBase64Token()
	if err != nil {
		redirectLoginError("oauth_failed")
		return
	}

	now := time.Now()
	displayName := strings.TrimSpace(userInfo.Name)
	if displayName == "" {
		displayName = email
	}
	role := googleRoleForEmail(email)

	googleAuthState.Lock()
	for existing, session := range googleAuthState.sessions {
		if !session.expires.After(now) {
			delete(googleAuthState.sessions, existing)
		}
	}
	googleAuthState.sessions[sessionToken] = googleSession{
		userID:      email,
		role:        role,
		displayName: displayName,
		email:       email,
		expires:     now.Add(googleSessionTTL),
	}
	googleAuthState.Unlock()

	setGoogleCookie(c, googleSessionCookie, sessionToken, now.Add(googleSessionTTL), int(googleSessionTTL.Seconds()))
	c.Redirect(http.StatusFound, webOrigin+"/")
}

func googleSessionHandler(c *gin.Context) {
	googleNoStore(c)
	if !googleAuthEnabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเส้นทาง"})
		return
	}
	if !googleSessionConfigCheck(c) {
		return
	}
	testMode := googleTestLoginEnabled()
	session, ok := googleSessionForToken(namedCookie(c, googleSessionCookie), time.Now())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"authenticated": false, "testMode": testMode})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"authenticated": true,
		"userId":        session.userID,
		"role":          session.role,
		"displayName":   session.displayName,
		"email":         session.email,
		"testMode":      testMode,
	})
}

func googleLogoutHandler(c *gin.Context) {
	googleNoStore(c)
	if !googleAuthEnabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเส้นทาง"})
		return
	}
	if !googleOriginAllowed(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "คำขอไม่ตรงกับเว็บไซต์ที่อนุญาต"})
		return
	}
	token := namedCookie(c, googleSessionCookie)
	if token != "" {
		googleAuthState.Lock()
		delete(googleAuthState.sessions, token)
		googleAuthState.Unlock()
	}
	clearGoogleCookie(c, googleSessionCookie)
	c.Status(http.StatusNoContent)
}
