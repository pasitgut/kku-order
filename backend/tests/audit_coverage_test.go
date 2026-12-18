package tests

import (
	apipkg "document-command-center/backend/internal/api"
	profilepkg "document-command-center/backend/internal/profile"

	// TestEveryMutatingRouteDeclaresAuditCoverage walks the real router. A new
	// POST/PUT/PATCH/DELETE route fails here until it is listed as audited (with
	// the actions it writes) or as unaudited (with the reason it changes nothing).
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestEveryMutatingRouteDeclaresAuditCoverage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := apipkg.NewAPIRouter(apipkg.APIRouteDeps{})
	live := map[string]bool{}
	for _, route := range router.Routes() {
		switch route.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			continue
		}
		key := route.Method + " " + route.Path
		live[key] = true
		_, audited := apipkg.AuditedRoutes[key]
		_, unaudited := apipkg.UnauditedRoutes[key]
		if !audited && !unaudited {
			t.Errorf("%s changes data or may, but is neither in auditedRoutes nor unauditedRoutes (audit_coverage.go)", key)
		}
		if audited && unaudited {
			t.Errorf("%s is listed as both audited and unaudited", key)
		}
	}
	for key := range apipkg.AuditedRoutes {
		if !live[key] {
			t.Errorf("auditedRoutes lists %s, which is not a mutating route in newAPIRouter", key)
		}
	}
	for key := range apipkg.UnauditedRoutes {
		if !live[key] {
			t.Errorf("unauditedRoutes lists %s, which is not a mutating route in newAPIRouter", key)
		}
	}
}

func TestEveryDeclaredAuditActionHasThaiLabel(t *testing.T) {
	declared := map[string][]string{}
	for key, actions := range apipkg.AuditedRoutes {
		declared[key] = actions
	}
	for job, actions := range apipkg.AuditedJobs {
		declared["job "+job] = actions
	}
	for owner, actions := range declared {
		if len(actions) == 0 {
			t.Errorf("%s declares no audit actions", owner)
		}
		for _, action := range actions {
			if profilepkg.ActivityLabel(action) == action {
				t.Errorf("%s declares %s, which has no Thai label", owner, action)
			}
		}
	}
}
