package auth

import (
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	configpkg "document-command-center/backend/internal/config"
)

const (
	AuthUserKey        = "docflow.auth.user"
	AuthRoleKey        = "docflow.auth.role"
	AuthModeKey        = "docflow.auth.mode"
	AuthDisplayNameKey = "docflow.auth.displayName"
	AuthEmailKey       = "docflow.auth.email"
)

func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if googleAuthEndpoint(c.Request.URL.Path) {
			c.Next()
			return
		}
		if GoogleAuthEnabled() {
			googleNoStore(c)
			if c.Request.URL.Path == "/health" {
				c.Next()
				return
			}
			if !googleSessionConfigCheck(c) {
				return
			}
			session, ok := googleSessionForToken(namedCookie(c, GoogleSessionCookie), time.Now())
			if !ok {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "กรุณาเข้าสู่ระบบด้วยบัญชี Google"})
				return
			}
			if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead && c.Request.Method != http.MethodOptions && !googleOriginAllowed(c) {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "คำขอไม่ตรงกับเว็บไซต์ที่อนุญาต"})
				return
			}
			c.Set(AuthUserKey, session.UserID)
			c.Set(AuthRoleKey, session.Role)
			c.Set(AuthModeKey, "google")
			c.Set(AuthDisplayNameKey, session.displayName)
			c.Set(AuthEmailKey, session.email)
			c.Next()
			return
		}
		userHeader := configpkg.Getenv("AUTH_USER_HEADER", "X-Auth-Request-User")
		roleHeader := configpkg.Getenv("AUTH_ROLE_HEADER", "X-Auth-Request-Role")
		userID := strings.TrimSpace(c.GetHeader(userHeader))
		role := normalizeRole(c.GetHeader(roleHeader))
		if userID == "" && AuthRequired() {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "กรุณาเข้าสู่ระบบด้วยบัญชีมหาวิทยาลัย"})
			return
		}
		if userID == "" {
			// Only reachable when SSO is not required, i.e. local development.
			userID = configpkg.Getenv("AUTH_LOCAL_USER", "local-user")
		}
		if role == "" {
			fallbackRole := "ADMIN"
			if AuthRequired() {
				fallbackRole = "VIEWER"
			}
			role = normalizeRole(configpkg.Getenv("AUTH_DEFAULT_ROLE", fallbackRole))
		}
		c.Set(AuthUserKey, userID)
		c.Set(AuthRoleKey, role)
		c.Next()
	}
}

func RequireRole(roles ...string) gin.HandlerFunc {
	allowed := make(map[string]bool, len(roles))
	for _, role := range roles {
		allowed[normalizeRole(role)] = true
	}
	return func(c *gin.Context) {
		value, exists := c.Get(AuthRoleKey)
		role, _ := value.(string)
		if !exists || !allowed[normalizeRole(role)] {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "ไม่มีสิทธิ์ดำเนินการนี้"})
			return
		}
		c.Next()
	}
}

func CurrentUserID(c *gin.Context) string {
	if value, exists := c.Get(AuthUserKey); exists {
		if userID, ok := value.(string); ok && userID != "" {
			return userID
		}
	}
	return "local-user"
}

func normalizeRole(value string) string {
	return strings.ToUpper(strings.TrimSpace(value))
}

func AuthRequired() bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv("AUTH_REQUIRED")))
	return value == "1" || value == "true" || value == "yes"
}
