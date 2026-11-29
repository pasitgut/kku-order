package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	temporarySessionCookie = "docflow_session"
	temporarySessionTTL    = 12 * time.Hour
	temporaryLoginWindow   = 5 * time.Minute
	temporaryLoginLimit    = 5
	temporaryUserKey       = "docflow.auth.temporary"
)

type temporarySession struct {
	userID  string
	role    string
	expires time.Time
}

type temporaryLoginAttempts struct {
	count int
	start time.Time
}

var temporaryAuthState = struct {
	sync.Mutex
	sessions map[string]temporarySession
	attempts map[string]temporaryLoginAttempts
}{sessions: map[string]temporarySession{}, attempts: map[string]temporaryLoginAttempts{}}

func temporaryAuthEnabled() bool {
	value := strings.ToLower(strings.TrimSpace(getenv("TEMP_AUTH_ENABLED", "false")))
	return (value == "1" || value == "true" || value == "yes") && !authRequired()
}

func temporaryAuthEndpoint(path string) bool {
	return path == "/api/v1/auth/login" || path == "/api/v1/auth/session" || path == "/api/v1/auth/logout"
}

func registerTemporaryAuthRoutes(router gin.IRoutes) {
	router.POST("/api/v1/auth/login", temporaryLoginHandler)
	router.GET("/api/v1/auth/session", temporarySessionHandler)
	router.POST("/api/v1/auth/logout", temporaryLogoutHandler)
}

func temporaryNoStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
}

func temporaryConfig(c *gin.Context) (string, string, bool) {
	email := strings.TrimSpace(getenv("TEMP_AUTH_EMAIL", ""))
	password := getenv("TEMP_AUTH_PASSWORD", "")
	if email == "" || password == "" || len(email) > 254 || len(password) > 1024 || !temporaryOriginConfigured() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ยังไม่ได้ตั้งค่าบัญชีชั่วคราวในระบบ"})
		c.Abort()
		return "", "", false
	}
	return email, password, true
}

func temporaryOriginConfigured() bool {
	origin, err := url.Parse(strings.TrimSpace(getenv("WEB_ORIGIN", "http://localhost:3000")))
	if err != nil || origin.Scheme == "" || origin.Host == "" || origin.Path != "" && origin.Path != "/" || origin.RawQuery != "" || origin.Fragment != "" || origin.User != nil {
		return false
	}
	if strings.EqualFold(origin.Scheme, "https") {
		return true
	}
	if !strings.EqualFold(origin.Scheme, "http") {
		return false
	}
	host := strings.ToLower(origin.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func temporaryOriginAllowed(c *gin.Context) bool {
	want, err := url.Parse(strings.TrimSpace(getenv("WEB_ORIGIN", "http://localhost:3000")))
	got, gotErr := url.Parse(strings.TrimSpace(c.GetHeader("Origin")))
	if err != nil || gotErr != nil || !temporaryOriginConfigured() || want.Scheme == "" || want.Host == "" || want.Path != "" && want.Path != "/" || want.RawQuery != "" || want.Fragment != "" {
		return false
	}
	return got.Scheme == want.Scheme && strings.EqualFold(got.Host, want.Host) && got.User == nil && got.Path == "" && got.RawQuery == "" && got.Fragment == ""
}

func temporaryMutationAllowed(c *gin.Context) bool {
	temporaryNoStore(c)
	if !temporaryAuthEnabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเส้นทาง"})
		return false
	}
	if !temporaryOriginAllowed(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "คำขอไม่ตรงกับเว็บไซต์ที่อนุญาต"})
		return false
	}
	return true
}

func temporarySessionForToken(token string, now time.Time) (temporarySession, bool) {
	if token == "" {
		return temporarySession{}, false
	}
	temporaryAuthState.Lock()
	defer temporaryAuthState.Unlock()
	session, ok := temporaryAuthState.sessions[token]
	if !ok {
		return temporarySession{}, false
	}
	if !session.expires.After(now) {
		delete(temporaryAuthState.sessions, token)
		return temporarySession{}, false
	}
	return session, true
}

func temporaryCookieSecure() bool {
	origin, err := url.Parse(strings.TrimSpace(getenv("WEB_ORIGIN", "http://localhost:3000")))
	return err == nil && strings.EqualFold(origin.Scheme, "https")
}

func temporaryLoginClientIP(c *gin.Context) string {
	ip, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err == nil {
		return ip
	}
	return c.Request.RemoteAddr
}

func temporaryLoginAllowed(ip string, now time.Time) bool {
	temporaryAuthState.Lock()
	defer temporaryAuthState.Unlock()
	for key, attempt := range temporaryAuthState.attempts {
		if now.Sub(attempt.start) >= temporaryLoginWindow {
			delete(temporaryAuthState.attempts, key)
		}
	}
	attempt := temporaryAuthState.attempts[ip]
	if attempt.start.IsZero() || now.Sub(attempt.start) >= temporaryLoginWindow {
		attempt = temporaryLoginAttempts{start: now}
	}
	if attempt.count >= temporaryLoginLimit {
		temporaryAuthState.attempts[ip] = attempt
		return false
	}
	attempt.count++
	temporaryAuthState.attempts[ip] = attempt
	return true
}

func temporaryLoginHandler(c *gin.Context) {
	if !temporaryMutationAllowed(c) {
		return
	}
	email, password, ok := temporaryConfig(c)
	if !ok {
		return
	}
	now := time.Now()
	if !temporaryLoginAllowed(temporaryLoginClientIP(c), now) {
		c.Header("Retry-After", "300")
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "ลองเข้าสู่ระบบบ่อยเกินไป กรุณารอสักครู่"})
		return
	}
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	if err := json.NewDecoder(c.Request.Body).Decode(&input); err != nil || len(input.Email) > 254 || len(input.Password) > 1024 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ข้อมูลเข้าสู่ระบบไม่ถูกต้อง"})
		return
	}
	input.Email = strings.TrimSpace(input.Email)
	inputEmailHash := sha256.Sum256([]byte(strings.ToLower(input.Email)))
	configuredEmailHash := sha256.Sum256([]byte(strings.ToLower(email)))
	inputPasswordHash := sha256.Sum256([]byte(input.Password))
	configuredPasswordHash := sha256.Sum256([]byte(password))
	if subtle.ConstantTimeCompare(inputEmailHash[:], configuredEmailHash[:]) != 1 || subtle.ConstantTimeCompare(inputPasswordHash[:], configuredPasswordHash[:]) != 1 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "อีเมลหรือรหัสผ่านไม่ถูกต้อง"})
		return
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ระบบไม่สามารถเริ่มเซสชันได้"})
		return
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	temporaryAuthState.Lock()
	for existing, session := range temporaryAuthState.sessions {
		if !session.expires.After(now) {
			delete(temporaryAuthState.sessions, existing)
		}
	}
	temporaryAuthState.sessions[token] = temporarySession{userID: email, role: "ADMIN", expires: now.Add(temporarySessionTTL)}
	delete(temporaryAuthState.attempts, temporaryLoginClientIP(c))
	temporaryAuthState.Unlock()
	http.SetCookie(c.Writer, &http.Cookie{Name: temporarySessionCookie, Value: token, Path: "/", Expires: now.Add(temporarySessionTTL), MaxAge: int(temporarySessionTTL.Seconds()), HttpOnly: true, Secure: temporaryCookieSecure(), SameSite: http.SameSiteLaxMode})
	c.JSON(http.StatusOK, gin.H{"authenticated": true, "userId": email, "role": "ADMIN"})
}

func temporarySessionHandler(c *gin.Context) {
	temporaryNoStore(c)
	if !temporaryAuthEnabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเส้นทาง"})
		return
	}
	if _, _, ok := temporaryConfig(c); !ok {
		return
	}
	session, ok := temporarySessionForToken(cookieToken(c), time.Now())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"authenticated": false})
		return
	}
	c.JSON(http.StatusOK, gin.H{"authenticated": true, "userId": session.userID, "role": session.role})
}

func temporaryLogoutHandler(c *gin.Context) {
	if !temporaryMutationAllowed(c) {
		return
	}
	if _, _, ok := temporaryConfig(c); !ok {
		return
	}
	token := cookieToken(c)
	temporaryAuthState.Lock()
	delete(temporaryAuthState.sessions, token)
	temporaryAuthState.Unlock()
	http.SetCookie(c.Writer, &http.Cookie{Name: temporarySessionCookie, Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(1, 0), HttpOnly: true, Secure: temporaryCookieSecure(), SameSite: http.SameSiteLaxMode})
	c.Status(http.StatusNoContent)
}

func cookieToken(c *gin.Context) string {
	cookie, err := c.Request.Cookie(temporarySessionCookie)
	if err != nil {
		return ""
	}
	return cookie.Value
}
