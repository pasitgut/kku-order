package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	auditpkg "document-command-center/backend/internal/audit"
	authpkg "document-command-center/backend/internal/auth"
	configpkg "document-command-center/backend/internal/config"
	directorypkg "document-command-center/backend/internal/directory"
	documentpkg "document-command-center/backend/internal/document"
	importerpkg "document-command-center/backend/internal/importer"
	modelpkg "document-command-center/backend/internal/model"
	profilepkg "document-command-center/backend/internal/profile"
	reportpkg "document-command-center/backend/internal/report"
	searchpkg "document-command-center/backend/internal/search"
	settingspkg "document-command-center/backend/internal/settings"
	usersyncpkg "document-command-center/backend/internal/usersync"
)

// apiRouteDeps holds the long-lived services the HTTP routes are wired to.
type APIRouteDeps struct {
	DB            *gorm.DB
	Processor     *documentpkg.DocumentProcessor
	OCRConfig     settingspkg.OCRAPIConfig
	UserSync      *usersyncpkg.UserSyncService
	DriveImporter *importerpkg.GoogleDriveImporter
}

// newAPIRouter builds the Gin engine exactly as the server runs it. main() and
// the route tests share it, so a duplicate registration panics in go test too.
func NewAPIRouter(deps APIRouteDeps) *gin.Engine {
	db, processor, ocrConfig, userSync, driveImporter := deps.DB, deps.Processor, deps.OCRConfig, deps.UserSync, deps.DriveImporter
	router := gin.Default()
	router.MaxMultipartMemory = 50 << 20
	router.Use(CorsMiddleware())
	router.Use(authpkg.AuthMiddleware())
	authpkg.RegisterGoogleAuthRoutes(router)
	router.GET("/health", healthHandler(db))
	router.GET("/api/v1/dashboard", DashboardHandler(db))
	router.GET("/api/v1/notifications/expiry", documentpkg.ListExpiryNotifications(db))
	router.GET("/api/v1/search", SearchDocuments(db))
	router.GET("/api/v1/search/suggest", searchpkg.SearchSuggestHandler(db))
	router.GET("/api/v1/search/top-people", searchpkg.TopPeopleHandler(db))
	router.GET("/api/v1/search/fiscal-years", searchpkg.FiscalYearRangeHandler(db))
	router.GET("/api/v1/search/people/:id", searchpkg.PersonHistoryHandler(db))
	router.GET("/api/v1/search/names", searchpkg.NameHistoryHandler(db))
	router.GET("/api/v1/reports/workload", reportpkg.WorkloadReport(db))
	router.GET("/api/v1/reports/appointments", reportpkg.AppointmentReportHandler(db))
	router.GET("/api/v1/directory-users", listDirectoryUsers(db))
	router.POST("/api/v1/directory-users", authpkg.RequireRole("ADMIN", "STAFF"), CreateDirectoryUser(db))
	router.PUT("/api/v1/directory-users/:id", authpkg.RequireRole("ADMIN", "STAFF"), directorypkg.UpdateDirectoryUser(db))
	router.GET("/api/v1/directory-users/:id/revisions", authpkg.RequireRole("ADMIN", "STAFF"), directorypkg.ListDirectoryPersonRevisions(db))
	router.GET("/api/v1/directory-users/:id/positions", authpkg.RequireRole("ADMIN", "STAFF"), directorypkg.ListDirectoryPersonPositions(db))
	router.POST("/api/v1/directory-users/:id/positions", authpkg.RequireRole("ADMIN", "STAFF"), directorypkg.AddDirectoryPersonPosition(db))
	router.GET("/api/v1/position-holders/vacant", directorypkg.ListVacantPositions(db))
	router.GET("/api/v1/position-holders/current", directorypkg.ListCurrentPositionHolders(db))
	router.POST("/api/v1/position-holders", authpkg.RequireRole("ADMIN", "STAFF"), directorypkg.SetPositionHolder(db))
	router.GET("/api/v1/documents", ListDocuments(db))
	router.GET("/api/v1/documents/:id", documentpkg.GetDocument(db))
	router.GET("/api/v1/documents/:id/file", DocumentFile(db))
	router.GET("/api/v1/documents/:id/pages/:page/image", DocumentPageImage(db))
	router.GET("/api/v1/documents/:id/revisions", ListDocumentRevisions(db))
	router.GET("/api/v1/documents/:id/audit", ListDocumentAuditLogs(db))
	router.POST("/api/v1/documents", authpkg.RequireRole("ADMIN", "STAFF"), UploadDocument(db, processor))
	router.POST("/api/v1/documents/:id/file", authpkg.RequireRole("ADMIN", "STAFF"), ReplaceDocumentFile(db, processor))
	router.POST("/api/v1/documents/:id/reprocess", authpkg.RequireRole("ADMIN", "STAFF"), documentpkg.ReprocessDocumentHandler(documentpkg.GormReprocessStore{DB: db}, processor.Enqueue))
	router.PATCH("/api/v1/documents/:id", authpkg.RequireRole("ADMIN", "STAFF"), UpdateDocument(db))
	router.DELETE("/api/v1/documents/:id", authpkg.RequireRole("ADMIN", "DEVELOPER"), DeleteDocument(db))
	router.POST("/api/v1/documents/:id/cancel", authpkg.RequireRole("ADMIN", "STAFF"), documentpkg.CancelDocument(db))
	router.POST("/api/v1/documents/:id/confirm", authpkg.RequireRole("ADMIN", "STAFF"), ConfirmDocument(db))
	router.POST("/api/v1/documents/:id/return", authpkg.RequireRole("ADMIN", "STAFF"), documentpkg.ReturnDocument(db))
	router.POST("/api/v1/sync/users", authpkg.RequireRole("ADMIN", "STAFF"), usersyncpkg.UserSyncHandler(userSync))
	router.GET("/api/v1/sync/runs", usersyncpkg.ListSyncRuns(db))
	settingsStore := settingspkg.NewSettingsStore(db)
	router.GET("/api/v1/settings/ocr", settingspkg.GetOCRSettingsHandler(settingsStore, ocrConfig))
	router.PUT("/api/v1/settings/ocr", authpkg.RequireRole("ADMIN"), settingspkg.UpdateOCRSettingsHandler(settingsStore))
	router.GET("/api/v1/settings/auto-confirm", documentpkg.GetAutoConfirmHandler(db, settingsStore))
	router.PUT("/api/v1/settings/auto-confirm", authpkg.RequireRole("ADMIN"), documentpkg.UpdateAutoConfirmHandler(db, settingsStore))
	router.PUT("/api/v1/settings/ocr/api-key", authpkg.RequireRole("ADMIN"), settingspkg.SaveOCRAPIKeyHandler(settingsStore))
	router.DELETE("/api/v1/settings/ocr/api-key", authpkg.RequireRole("ADMIN"), settingspkg.DeleteOCRAPIKeyHandler(settingsStore))
	router.POST("/api/v1/settings/ocr/test", authpkg.RequireRole("ADMIN"), settingspkg.TestOCRConnectionHandler(settingsStore, ocrConfig))
	router.GET("/api/v1/settings/drive/status", authpkg.RequireRole("ADMIN", "STAFF", "DEVELOPER"), importerpkg.GetDriveAutomationStatus(db, settingsStore))
	router.POST("/api/v1/settings/drive/test", authpkg.RequireRole("ADMIN"), func(c *gin.Context) {
		if driveImporter == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ยังไม่ได้ตั้งค่า OAuth credential ของบัญชี Google Drive ใน backend"})
			return
		}
		var request struct {
			FolderURL string `json:"folderUrl"`
		}
		if err := c.ShouldBindJSON(&request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "กรุณาระบุลิงก์โฟลเดอร์ Google Drive"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		folderName, err := driveImporter.TestConnection(ctx, request.FolderURL)
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"folderName": folderName, "accessible": true}})
	})
	router.POST("/api/v1/settings/drive/sync", authpkg.RequireRole("ADMIN"), func(c *gin.Context) {
		if driveImporter == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ยังไม่ได้ตั้งค่า OAuth credential ของบัญชี Google Drive ใน backend"})
			return
		}
		run, err := driveImporter.StartNow()
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, importerpkg.ErrDriveBusy) {
				status = http.StatusConflict
			}
			c.JSON(status, gin.H{"error": err.Error()})
			return
		}
		if err := db.Create(&modelpkg.AuditLog{UserID: authpkg.CurrentUserID(c), Action: "DRIVE_SYNC_STARTED", Details: fmt.Sprintf("runId=%d", run.ID)}).Error; err != nil {
			log.Printf("drive sync audit not written: %v", err)
		}
		c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"runId": run.ID, "status": run.Status}})
	})
	router.GET("/api/v1/settings/system", authpkg.RequireRole("ADMIN", "STAFF", "DEVELOPER"), settingspkg.SystemSettingsHandler())
	router.GET("/api/v1/me", profilepkg.MeHandler(db))
	router.GET("/api/v1/me/activity", profilepkg.MyActivityHandler(db))
	auditStore := auditpkg.GormAuditLogStore{DB: db}
	router.GET("/api/v1/audit-logs", authpkg.RequireRole("ADMIN", "DEVELOPER"), auditpkg.ListAuditLogsHandler(auditStore))
	router.GET("/api/v1/audit-logs/actions", authpkg.RequireRole("ADMIN", "DEVELOPER"), auditpkg.AuditActionsHandler())
	router.GET("/api/v1/audit-logs/export.csv", authpkg.RequireRole("ADMIN", "DEVELOPER"), auditpkg.ExportAuditLogsHandler(auditStore))
	router.GET("/api/v1/me/photo", profilepkg.GetMyPhotoHandler(db))
	router.PUT("/api/v1/me/photo", profilepkg.UploadMyPhotoHandler(db))
	router.DELETE("/api/v1/me/photo", profilepkg.DeleteMyPhotoHandler(db))

	return router
}

func healthHandler(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		sqlDB, err := db.DB()
		if err != nil || sqlDB.Ping() != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unhealthy"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	}
}

func CorsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", configpkg.Getenv("WEB_ORIGIN", "http://localhost:3000"))
		c.Header("Access-Control-Allow-Credentials", "true")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Auth-Request-User, X-Auth-Request-Role")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
