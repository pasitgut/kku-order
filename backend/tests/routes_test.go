package tests

import (
	apipkg "document-command-center/backend/internal/api"
	documentpkg "document-command-center/backend/internal/document"

	// The router is built by the same function main() uses. Gin panics on a
	// duplicate method+path, so a second registration fails this test.
	"io"
	"log"
	"testing"

	"github.com/gin-gonic/gin"

	settingspkg "document-command-center/backend/internal/settings"
)

func TestAPIRouterRegistersEachRouteOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := log.New(io.Discard, "", 0)
	processor := documentpkg.NewDocumentProcessor(nil, logger, settingspkg.OCRAPIConfig{})
	router := apipkg.NewAPIRouter(apipkg.APIRouteDeps{Processor: processor})

	seen := map[string]bool{}
	for _, route := range router.Routes() {
		key := route.Method + " " + route.Path
		if seen[key] {
			t.Errorf("route registered twice: %s", key)
		}
		seen[key] = true
	}
	if !seen["POST /api/v1/documents/:id/reprocess"] {
		t.Fatalf("reprocess route missing")
	}
}
