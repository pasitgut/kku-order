package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mime/multipart"

	"github.com/gin-gonic/gin"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/robfig/cron/v3"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type Document struct {
	ID                        uint                   `json:"id" gorm:"primaryKey"`
	Title                     string                 `json:"title" gorm:"size:500;not null"`
	OriginalFilename          string                 `json:"originalFilename" gorm:"size:500;not null"`
	DriveWebViewLink          string                 `json:"driveWebViewLink,omitempty" gorm:"size:2048"`
	StoragePath               string                 `json:"-" gorm:"size:1000;not null"`
	ExtractionJSONPath        string                 `json:"-" gorm:"size:1000;not null;default:''"`
	ContentState              string                 `json:"contentState" gorm:"size:20;not null;default:LEGACY"`
	PendingExtractionJSONPath string                 `json:"-" gorm:"size:1000;not null;default:''"`
	ExtractionVersion         string                 `json:"extractionVersion,omitempty" gorm:"-"`
	HasPendingExtraction      bool                   `json:"hasPendingExtraction" gorm:"-"`
	SourceType                string                 `json:"sourceType" gorm:"size:20;not null"`
	MimeType                  string                 `json:"mimeType" gorm:"size:150;not null"`
	OrderType                 string                 `json:"orderType" gorm:"size:50;index"`
	OrderYearBE               int                    `json:"orderYearBE" gorm:"index"`
	Status                    string                 `json:"status" gorm:"size:30;not null;index"`
	OrderNo                   string                 `json:"orderNo" gorm:"size:100;index"`
	Committee                 string                 `json:"committee" gorm:"size:500"`
	SignerName                string                 `json:"signerName" gorm:"size:500"`
	SignerPosition            string                 `json:"signerPosition" gorm:"size:255"`
	Responsibilities          string                 `json:"responsibilities" gorm:"type:text"`
	AdditionalRefs            string                 `json:"additionalReferences" gorm:"type:text"`
	Confidentiality           string                 `json:"confidentiality" gorm:"size:30;index"`
	QualityProfile            string                 `json:"qualityProfile" gorm:"size:30"`
	PageCount                 int                    `json:"pageCount"`
	PersonCount               int                    `json:"personCount"`
	FileSizeBytes             int64                  `json:"fileSizeBytes"`
	FileHash                  string                 `json:"fileHash" gorm:"size:64;index"`
	RetentionUntil            *time.Time             `json:"retentionUntil"`
	ImportSource              string                 `json:"importSource" gorm:"size:30;not null;default:UPLOAD"`
	ProcessingStage           string                 `json:"processingStage" gorm:"size:50"`
	ProcessingStartedAt       *time.Time             `json:"processingStartedAt"`
	ProcessingFinishedAt      *time.Time             `json:"processingFinishedAt"`
	ExtractionAttempts        int                    `json:"extractionAttempts" gorm:"not null;default:0"`
	NextAttemptAt             *time.Time             `json:"nextAttemptAt"`
	ExtractionLastStatus      int                    `json:"-" gorm:"not null;default:0"`
	ProcessingDurationMs      int64                  `json:"processingDurationMs"`
	ReviewNotes               string                 `json:"reviewNotes" gorm:"type:text"`
	IssuedDate                *time.Time             `json:"issuedDate"`
	EffectiveDate             *time.Time             `json:"effectiveDate"`
	ExpiryDate                *time.Time             `json:"expiryDate"`
	Confidence                float32                `json:"confidence"`
	ImportedBy                string                 `json:"importedBy" gorm:"size:255"`
	ConfirmedBy               string                 `json:"confirmedBy" gorm:"size:255"`
	ConfirmedAt               *time.Time             `json:"confirmedAt"`
	CancellationReason        string                 `json:"cancellationReason" gorm:"type:text"`
	ReplacedByOrderNo         string                 `json:"replacedByOrderNo" gorm:"size:100"`
	IssuingUnit               string                 `json:"issuingUnit" gorm:"size:255"`
	CancelledBy               string                 `json:"cancelledBy" gorm:"size:255"`
	CancelledAt               *time.Time             `json:"cancelledAt"`
	OCRProvider               string                 `json:"ocrProvider" gorm:"size:100"`
	OCRText                   string                 `json:"ocrText" gorm:"-"`
	OCRError                  string                 `json:"ocrError" gorm:"type:longtext"`
	Fields                    []ExtractedField       `json:"fields" gorm:"foreignKey:DocumentID"`
	OCRPages                  []OCRPage              `json:"ocrPages" gorm:"-"`
	Appointments              []Appointment          `json:"appointments" gorm:"foreignKey:DocumentID"`
	Confirmations             []DocumentConfirmation `json:"confirmations,omitempty" gorm:"foreignKey:DocumentID"`
	References                []DocumentReference    `json:"references" gorm:"foreignKey:DocumentID"`
	CreatedAt                 time.Time              `json:"createdAt"`
	UpdatedAt                 time.Time              `json:"updatedAt"`
}

// Document is the canonical record for document metadata and review state.
func (Document) TableName() string { return "documents" }

type ExtractedField struct {
	ID              uint       `json:"id" gorm:"primaryKey"`
	DocumentID      uint       `json:"documentId" gorm:"index;not null"`
	FieldKey        string     `json:"fieldKey" gorm:"size:100;not null"`
	FieldLabel      string     `json:"fieldLabel" gorm:"size:255;not null"`
	FieldType       string     `json:"fieldType" gorm:"size:50"`
	Value           string     `json:"value" gorm:"type:text"`
	SourceText      string     `json:"sourceText" gorm:"type:text"`
	Confidence      float32    `json:"confidence"`
	PageNo          int        `json:"pageNo"`
	BoundingBoxJSON string     `json:"boundingBox" gorm:"column:bounding_box;type:json"`
	Verified        bool       `json:"verified"`
	VerifiedBy      string     `json:"verifiedBy" gorm:"size:255"`
	VerifiedAt      *time.Time `json:"verifiedAt"`
	// DateStatus บอกหน้าเว็บว่าข้อความวันที่ในช่องนี้อ่านได้หรือไม่ (คำนวณตอนอ่าน ไม่ได้เก็บ)
	DateStatus string    `json:"dateStatus,omitempty" gorm:"-"`
	ReadDate   string    `json:"readDate,omitempty" gorm:"-"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type OCRPage struct {
	ID          uint      `json:"id" gorm:"primaryKey"`
	DocumentID  uint      `json:"documentId" gorm:"index;not null"`
	PageNo      int       `json:"pageNo"`
	ImageWidth  int       `json:"imageWidth"`
	ImageHeight int       `json:"imageHeight"`
	ImageAngle  float32   `json:"imageAngle"`
	RawText     string    `json:"rawText" gorm:"type:longtext"`
	Status      string    `json:"status" gorm:"size:30"`
	Lines       []OCRLine `json:"lines" gorm:"foreignKey:OCRPageID"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type OCRLine struct {
	ID              uint      `json:"id" gorm:"primaryKey"`
	DocumentID      uint      `json:"documentId" gorm:"index;not null"`
	OCRPageID       uint      `json:"ocrPageId" gorm:"index;not null"`
	PageNo          int       `json:"pageNo"`
	LineIndex       int       `json:"lineIndex"`
	Text            string    `json:"text" gorm:"type:longtext;not null"`
	Confidence      float32   `json:"confidence"`
	BoundingBoxJSON string    `json:"boundingBox" gorm:"column:bounding_box;type:json"`
	RawJSON         string    `json:"-" gorm:"type:json"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type AuditLog struct {
	ID         uint      `json:"id" gorm:"primaryKey"`
	DocumentID *uint     `json:"documentId" gorm:"index"`
	UserID     string    `json:"userId" gorm:"size:255;not null"`
	Action     string    `json:"action" gorm:"size:100;not null"`
	Details    string    `json:"details" gorm:"type:text"`
	CreatedAt  time.Time `json:"createdAt"`
}

func (AuditLog) TableName() string { return "application_audit_logs" }

// Appointment stores the person-level rows extracted from a command.
// DirectoryUserID is optional because OCR may produce a name before a match exists.
type Appointment struct {
	ID               uint             `json:"id" gorm:"primaryKey"`
	DocumentID       uint             `json:"documentId" gorm:"index;not null"`
	DirectoryUserID  *uint            `json:"directoryUserId" gorm:"index"`
	DirectoryUser    *DirectoryUser   `json:"directoryUser,omitempty" gorm:"-"`
	DirectoryPerson  *DirectoryPerson `json:"-" gorm:"foreignKey:DirectoryUserID"`
	FullName         string           `json:"fullName" gorm:"size:500;not null"`
	ConfirmedName    *string          `json:"confirmedName,omitempty" gorm:"-"`
	Position         string           `json:"position" gorm:"size:255"`
	Department       string           `json:"department" gorm:"size:500"`
	CommitteeRole    string           `json:"committeeRole" gorm:"size:255"`
	Responsibilities string           `json:"responsibilities" gorm:"type:text"`
	// ExtraDuties หน้าที่ที่ผู้ตรวจเขียนเพิ่มเอง (บรรทัดละข้อ) แยกจากข้อความตามคำสั่ง หน้าเว็บจึงติดป้าย "เพิ่มเอง" ได้
	ExtraDuties     string `json:"extraDuties" gorm:"type:text"`
	NameMatchMethod string `json:"nameMatchMethod" gorm:"size:50"`
	// Candidates is computed per request, never stored: the directory
	// changes, and a stale suggestion is worse than none.
	Candidates      []directoryCandidate `json:"candidates" gorm:"-"`
	NameMatchScore  float32              `json:"nameMatchScore"`
	Confidence      float32              `json:"confidence"`
	PageNo          int                  `json:"pageNo"`
	BoundingBoxJSON string               `json:"boundingBox" gorm:"column:bounding_box;type:json"`
	Verified        bool                 `json:"verified"`
	VerifiedBy      string               `json:"verifiedBy" gorm:"size:255"`
	VerifiedAt      *time.Time           `json:"verifiedAt"`
	CreatedAt       time.Time            `json:"createdAt"`
	UpdatedAt       time.Time            `json:"updatedAt"`
}

type DocumentReference struct {
	ID              uint      `json:"id" gorm:"primaryKey"`
	DocumentID      uint      `json:"documentId" gorm:"index;not null"`
	ReferenceType   string    `json:"referenceType" gorm:"size:100"`
	ReferenceText   string    `json:"referenceText" gorm:"type:text"`
	PageNo          int       `json:"pageNo"`
	BoundingBoxJSON string    `json:"boundingBox" gorm:"column:bounding_box;type:json"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type DocumentRevision struct {
	ID         uint      `json:"id" gorm:"primaryKey"`
	DocumentID uint      `json:"documentId" gorm:"index;not null"`
	FieldKey   string    `json:"fieldKey" gorm:"size:100;not null"`
	OldValue   string    `json:"oldValue" gorm:"type:text"`
	NewValue   string    `json:"newValue" gorm:"type:text"`
	ChangedBy  string    `json:"changedBy" gorm:"size:255;not null"`
	ChangedAt  time.Time `json:"changedAt"`
}

// DirectoryUser is the local copy of the university user directory returned by the external API.
type DirectoryUser struct {
	ID               uint      `json:"id" gorm:"primaryKey"`
	UserID           string    `json:"userId" gorm:"column:user_id;size:255;index"`
	ExternalID       string    `json:"externalId" gorm:"size:255;uniqueIndex;not null"`
	Prefix           string    `json:"prefix" gorm:"size:100"`
	Username         string    `json:"username" gorm:"size:255;index"`
	FullName         string    `json:"fullName" gorm:"size:500"`
	FirstName        string    `json:"firstName" gorm:"size:255"`
	LastName         string    `json:"lastName" gorm:"size:255"`
	PreviousNames    []string  `json:"-" gorm:"-"`
	Gender           string    `json:"gender" gorm:"size:30"`
	Email            string    `json:"email" gorm:"size:255;index"`
	Phone            string    `json:"phone" gorm:"size:100"`
	PhoneFormatted   string    `json:"phoneFormatted" gorm:"column:tel_format;size:100"`
	Department       string    `json:"department" gorm:"size:255"`
	Faculty          string    `json:"faculty" gorm:"size:255"`
	PositionTitle    string    `json:"positionTitle" gorm:"size:255"`
	JobTitle         string    `json:"jobTitle" gorm:"size:255"`
	PositionEN       string    `json:"positionEn" gorm:"column:position_en;size:255"`
	PositionPrefixEN string    `json:"positionPrefixEn" gorm:"column:prefix_position_en;size:100"`
	ManagePosition   string    `json:"managePosition" gorm:"column:manage_position;size:255"`
	NameEN           string    `json:"nameEn" gorm:"column:name_en;size:500"`
	SuffixEN         string    `json:"suffixEn" gorm:"column:suffix_en;size:100"`
	ScopusID         string    `json:"scopusId" gorm:"column:scopus_id;size:100"`
	ScholarAuthorID  string    `json:"scholarAuthorId" gorm:"column:scholar_author_id;size:255"`
	LabName          string    `json:"labName" gorm:"column:lab_name;size:500"`
	Room             string    `json:"room" gorm:"size:100"`
	CPWebID          string    `json:"cpWebId" gorm:"column:cp_web_id;size:500"`
	RoleID           int64     `json:"roleId" gorm:"column:role_id"`
	RoleName         string    `json:"roleName" gorm:"column:role_name;size:100"`
	Role             string    `json:"role" gorm:"size:100"`
	IsActive         string    `json:"isActive" gorm:"size:20"`
	Source           string    `json:"source" gorm:"size:20;not null;default:SYNCED;index"`
	CreatedBy        string    `json:"createdBy" gorm:"size:255"`
	SourceUpdatedAt  string    `json:"sourceUpdatedAt" gorm:"column:source_updated_at;size:50"`
	RawPayload       string    `json:"-" gorm:"type:json"`
	Fingerprint      string    `json:"-" gorm:"size:64;index"`
	LastSeenAt       time.Time `json:"lastSeenAt"`
	SyncedAt         time.Time `json:"syncedAt"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// DirectoryPerson is the persisted core person record. DirectoryUser remains
// the API shape so existing clients do not have to know the storage schema.
type DirectoryPerson struct {
	ID            uint      `json:"id" gorm:"primaryKey"`
	ExternalID    *int64    `json:"externalId" gorm:"column:external_id;uniqueIndex"`
	Prefix        string    `json:"prefix" gorm:"size:50"`
	FirstName     string    `json:"firstName" gorm:"size:255;not null"`
	LastName      string    `json:"lastName" gorm:"size:255;not null"`
	Email         *string   `json:"email" gorm:"size:255"`
	Phone         *string   `json:"phone" gorm:"size:20"`
	PositionTitle string    `json:"positionTitle" gorm:"size:255"`
	Status        string    `json:"status" gorm:"size:50"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	SyncedAt      time.Time `json:"syncedAt"`

	FullName   string `json:"fullName" gorm:"-"`
	Department string `json:"department,omitempty" gorm:"-"`
	Faculty    string `json:"faculty,omitempty" gorm:"-"`
	Source     string `json:"source" gorm:"-"`
	CreatedBy  string `json:"createdBy,omitempty" gorm:"-"`
	IsActive   string `json:"isActive" gorm:"-"`
}

func (DirectoryPerson) TableName() string { return "directory_people" }

func (person *DirectoryPerson) AfterFind(_ *gorm.DB) error {
	person.FullName = strings.TrimSpace(strings.Join([]string{person.Prefix, person.FirstName, person.LastName}, " "))
	person.Source = sourceSynced
	if person.ExternalID == nil {
		person.Source = sourceManual
	}
	person.IsActive = activeStatusCode(person.Status)
	return nil
}

type DirectoryPersonProfile struct {
	PersonID        uint   `json:"-" gorm:"column:person_id;primaryKey"`
	Department      string `json:"department" gorm:"size:255"`
	Faculty         string `json:"faculty" gorm:"size:255"`
	Source          string `json:"source" gorm:"size:20;not null;default:SYNCED"`
	CreatedBy       string `json:"createdBy" gorm:"size:255"`
	SourceUpdatedAt string `json:"sourceUpdatedAt" gorm:"size:50"`
	RawPayload      string `json:"-" gorm:"type:json"`
	Fingerprint     string `json:"-" gorm:"size:64"`
	// LocalOverrides ระบุฟิลด์ที่เจ้าหน้าที่แก้เอง เพื่อให้ sync ไม่เขียนทับค่าเหล่านั้น
	LocalOverrides *string `json:"-" gorm:"column:local_overrides;type:json"`
}

func (DirectoryPersonProfile) TableName() string { return "directory_person_profiles" }

// PersonNameAlias remembers that a reviewer bound a particular OCR spelling
// to a person, so the next document carrying the same slip matches on its own.
type PersonNameAlias struct {
	ID                uint      `json:"id" gorm:"primaryKey"`
	NormalizedName    string    `json:"normalizedName" gorm:"size:255;uniqueIndex;not null"`
	DirectoryPersonID uint      `json:"directoryUserId" gorm:"column:directory_person_id;index;not null"`
	SourceText        string    `json:"sourceText" gorm:"size:500"`
	CreatedBy         string    `json:"createdBy" gorm:"size:255"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

func (PersonNameAlias) TableName() string { return "person_name_aliases" }

type UserSyncRun struct {
	ID           uint       `json:"id" gorm:"primaryKey"`
	StartedAt    time.Time  `json:"startedAt"`
	CompletedAt  *time.Time `json:"completedAt"`
	Status       string     `json:"status" gorm:"size:30;index"`
	Fetched      int        `json:"fetched"`
	Created      int        `json:"created"`
	Updated      int        `json:"updated"`
	Unchanged    int        `json:"unchanged"`
	ErrorMessage string     `json:"errorMessage" gorm:"type:text"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

func (UserSyncRun) TableName() string { return "user_sync_runs" }

type ExpiryNotification struct {
	ID            uint       `json:"id" gorm:"primaryKey"`
	DocumentID    uint       `json:"documentId" gorm:"index;not null"`
	AppointmentID *uint      `json:"appointmentId" gorm:"index"`
	NoticeType    string     `json:"noticeType" gorm:"size:20;not null"`
	DueAt         time.Time  `json:"dueAt"`
	Status        string     `json:"status" gorm:"size:30;index"`
	SentAt        *time.Time `json:"sentAt"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
}

var allowedExtensions = map[string]bool{".pdf": true, ".docx": true, ".xlsx": true, ".csv": true}

// apiRouteDeps holds the long-lived services the HTTP routes are wired to.
type apiRouteDeps struct {
	db            *gorm.DB
	processor     *DocumentProcessor
	ocrConfig     ocrAPIConfig
	userSync      *UserSyncService
	driveImporter *GoogleDriveImporter
}

// newAPIRouter builds the Gin engine exactly as the server runs it. main() and
// the route tests share it, so a duplicate registration panics in go test too.
func newAPIRouter(deps apiRouteDeps) *gin.Engine {
	db, processor, ocrConfig, userSync, driveImporter := deps.db, deps.processor, deps.ocrConfig, deps.userSync, deps.driveImporter
	router := gin.Default()
	router.MaxMultipartMemory = 50 << 20
	router.Use(corsMiddleware())
	router.Use(authMiddleware())
	registerTemporaryAuthRoutes(router)
	router.GET("/health", healthHandler(db))
	router.GET("/api/v1/dashboard", dashboardHandler(db))
	router.GET("/api/v1/notifications/expiry", listExpiryNotifications(db))
	router.GET("/api/v1/search", searchDocuments(db))
	router.GET("/api/v1/search/suggest", searchSuggestHandler(db))
	router.GET("/api/v1/search/top-people", topPeopleHandler(db))
	router.GET("/api/v1/search/fiscal-years", fiscalYearRangeHandler(db))
	router.GET("/api/v1/search/people/:id", personHistoryHandler(db))
	router.GET("/api/v1/search/names", nameHistoryHandler(db))
	router.GET("/api/v1/reports/workload", workloadReport(db))
	router.GET("/api/v1/reports/appointments", appointmentReportHandler(db))
	router.GET("/api/v1/directory-users", listDirectoryUsers(db))
	router.POST("/api/v1/directory-users", requireRole("ADMIN", "STAFF"), createDirectoryUser(db))
	router.PUT("/api/v1/directory-users/:id", requireRole("ADMIN", "STAFF"), updateDirectoryUser(db))
	router.GET("/api/v1/directory-users/:id/revisions", requireRole("ADMIN", "STAFF"), listDirectoryPersonRevisions(db))
	router.GET("/api/v1/directory-users/:id/positions", requireRole("ADMIN", "STAFF"), listDirectoryPersonPositions(db))
	router.POST("/api/v1/directory-users/:id/positions", requireRole("ADMIN", "STAFF"), addDirectoryPersonPosition(db))
	router.GET("/api/v1/position-holders/vacant", listVacantPositions(db))
	router.GET("/api/v1/position-holders/current", listCurrentPositionHolders(db))
	router.POST("/api/v1/position-holders", requireRole("ADMIN", "STAFF"), setPositionHolder(db))
	router.GET("/api/v1/documents", listDocuments(db))
	router.GET("/api/v1/documents/:id", getDocument(db))
	router.GET("/api/v1/documents/:id/file", documentFile(db))
	router.GET("/api/v1/documents/:id/pages/:page/image", documentPageImage(db))
	router.GET("/api/v1/documents/:id/revisions", listDocumentRevisions(db))
	router.GET("/api/v1/documents/:id/audit", listDocumentAuditLogs(db))
	router.POST("/api/v1/documents", requireRole("ADMIN", "STAFF"), uploadDocument(db, processor))
	router.POST("/api/v1/documents/:id/file", requireRole("ADMIN", "STAFF"), replaceDocumentFile(db, processor))
	router.POST("/api/v1/documents/:id/reprocess", requireRole("ADMIN", "STAFF"), reprocessDocumentHandler(gormReprocessStore{db: db}, processor.Enqueue))
	router.PATCH("/api/v1/documents/:id", requireRole("ADMIN", "STAFF"), updateDocument(db))
	router.DELETE("/api/v1/documents/:id", requireRole("ADMIN", "DEVELOPER"), deleteDocument(db))
	router.POST("/api/v1/documents/:id/cancel", requireRole("ADMIN", "STAFF"), cancelDocument(db))
	router.POST("/api/v1/documents/:id/confirm", requireRole("ADMIN", "STAFF"), confirmDocument(db))
	router.POST("/api/v1/documents/:id/return", requireRole("ADMIN", "STAFF"), returnDocument(db))
	router.POST("/api/v1/sync/users", requireRole("ADMIN", "STAFF"), userSyncHandler(userSync))
	router.GET("/api/v1/sync/runs", listSyncRuns(db))
	settingsStore := NewSettingsStore(db)
	router.GET("/api/v1/settings/ocr", getOCRSettingsHandler(settingsStore, ocrConfig))
	router.PUT("/api/v1/settings/ocr", requireRole("ADMIN"), updateOCRSettingsHandler(settingsStore))
	router.GET("/api/v1/settings/auto-confirm", getAutoConfirmHandler(db, settingsStore))
	router.PUT("/api/v1/settings/auto-confirm", requireRole("ADMIN"), updateAutoConfirmHandler(db, settingsStore))
	router.PUT("/api/v1/settings/ocr/api-key", requireRole("ADMIN"), saveOCRAPIKeyHandler(settingsStore))
	router.DELETE("/api/v1/settings/ocr/api-key", requireRole("ADMIN"), deleteOCRAPIKeyHandler(settingsStore))
	router.POST("/api/v1/settings/ocr/test", requireRole("ADMIN"), testOCRConnectionHandler(settingsStore, ocrConfig))
	router.GET("/api/v1/settings/drive/status", requireRole("ADMIN", "STAFF", "DEVELOPER"), getDriveAutomationStatus(db, settingsStore))
	router.POST("/api/v1/settings/drive/test", requireRole("ADMIN"), func(c *gin.Context) {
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
	router.POST("/api/v1/settings/drive/sync", requireRole("ADMIN"), func(c *gin.Context) {
		if driveImporter == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ยังไม่ได้ตั้งค่า OAuth credential ของบัญชี Google Drive ใน backend"})
			return
		}
		run, err := driveImporter.StartNow()
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, errDriveBusy) {
				status = http.StatusConflict
			}
			c.JSON(status, gin.H{"error": err.Error()})
			return
		}
		if err := db.Create(&AuditLog{UserID: currentUserID(c), Action: "DRIVE_SYNC_STARTED", Details: fmt.Sprintf("runId=%d", run.ID)}).Error; err != nil {
			log.Printf("drive sync audit not written: %v", err)
		}
		c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"runId": run.ID, "status": run.Status}})
	})
	router.GET("/api/v1/settings/system", requireRole("ADMIN", "STAFF", "DEVELOPER"), systemSettingsHandler())
	router.GET("/api/v1/me", meHandler(db))
	router.GET("/api/v1/me/activity", myActivityHandler(db))
	auditStore := gormAuditLogStore{db: db}
	router.GET("/api/v1/audit-logs", requireRole("ADMIN", "DEVELOPER"), listAuditLogsHandler(auditStore))
	router.GET("/api/v1/audit-logs/actions", requireRole("ADMIN", "DEVELOPER"), auditActionsHandler())
	router.GET("/api/v1/audit-logs/export.csv", requireRole("ADMIN", "DEVELOPER"), exportAuditLogsHandler(auditStore))
	router.GET("/api/v1/me/photo", getMyPhotoHandler(db))
	router.PUT("/api/v1/me/photo", uploadMyPhotoHandler(db))
	router.DELETE("/api/v1/me/photo", deleteMyPhotoHandler(db))

	return router
}

func main() {
	checkDB := flag.Bool("check-db", false, "Check database connectivity without starting the API or running migrations")
	flag.Parse()
	logger := log.New(os.Stdout, "[docflow] ", log.LstdFlags|log.LUTC)
	if err := loadLocalEnvironment(); err != nil {
		if *checkDB {
			fmt.Fprintln(os.Stderr, "DATABASE_ERROR: could not load .env.local; check its format and permissions")
			os.Exit(1)
		}
		logger.Printf("local environment file could not be loaded: %v", err)
	}
	dsn := getenv("DB_DSN", "docflow:docflow@tcp(localhost:3307)/docflow?charset=utf8mb4&parseTime=True&loc=Local")
	if *checkDB {
		// Keep driver diagnostics from exposing connection details in the readiness output.
		mysqldriver.SetLogger(log.New(io.Discard, "", 0))
		if err := checkDatabase(dsn); err != nil {
			fmt.Fprintln(os.Stderr, "DATABASE_ERROR:", err)
			os.Exit(1)
		}
		fmt.Println("DATABASE_OK")
		return
	}
	logger.Printf("database target: %s", redactDSN(dsn))
	var db *gorm.DB
	var err error
	for attempt := 1; attempt <= 30; attempt++ {
		db, err = gorm.Open(mysql.Open(dsn), &gorm.Config{})
		if err == nil {
			if sqlDB, pingErr := db.DB(); pingErr == nil && sqlDB.Ping() == nil {
				break
			} else if pingErr != nil {
				err = pingErr
			} else {
				err = errors.New("database ping failed")
			}
		}
		logger.Printf("database is not ready (attempt %d/30): %v", attempt, err)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		panic(fmt.Errorf("connect database: %w", err))
	}
	if err := migrateDatabase(db); err != nil {
		panic(fmt.Errorf("migrate database: %w", err))
	}
	if err := tidyAppointmentNames(db); err != nil {
		logger.Printf("tidy appointment names: %v", err)
	}
	if err := syncPositionHolders(db); err != nil {
		logger.Printf("sync position holders: %v", err)
	}
	if err := backfillIssuingUnits(db); err != nil {
		logger.Printf("backfill issuing units: %v", err)
	}
	if err := refreshPendingMatches(db); err != nil {
		logger.Printf("refresh pending matches: %v", err)
	}
	// เอกสารที่ค้างเพราะมีแต่ชื่อคนนอกคณะ ยืนยันได้ตามกฎใหม่ ถ้าเปิดยืนยันอัตโนมัติไว้
	if _, err := autoConfirmPendingIfEnabled(db); err != nil {
		logger.Printf("auto-confirm pending at startup: %v", err)
	}

	ocrConfig := loadOCRAPIConfigFromEnv()
	processor := NewDocumentProcessor(db, logger, ocrConfig)
	// Recover must run before anything can Enqueue: it resets rows still marked
	// EXTRACTING/PREPARING from a previous process, which would otherwise hit
	// documents this process is already working on.
	workerCtx, stopWorkers := context.WithCancel(context.Background())
	defer stopWorkers()
	processor.Start(workerCtx)
	processor.Recover()
	userSync := NewUserSyncService(db, logger)
	logger.Printf("external users endpoint: %s (api key configured=%t)", userSync.baseURL, strings.TrimSpace(userSync.apiKey) != "")
	location := loadTimezone(getenv("USER_SYNC_TZ", "Asia/Bangkok"), logger)
	folderImporter := NewFolderImporter(db, processor, logger)
	if imported, importErr := folderImporter.ScanIfDue(context.Background()); importErr != nil {
		logger.Printf("initial folder import failed: %v", importErr)
	} else if imported > 0 {
		logger.Printf("initial folder import completed: imported=%d", imported)
	}
	driveImporter, driveErr := NewGoogleDriveImporter(db, logger)
	if driveErr != nil {
		logger.Printf("Google Drive sync disabled: %v", driveErr)
	} else if driveImporter != nil {
		go runGoogleDriveSync(driveImporter, logger, "initial")
	}
	go runDriveOCRQueue(db, processor, logger)
	scheduler := cron.New(cron.WithLocation(location), cron.WithChain(cron.DelayIfStillRunning(cron.DefaultLogger), cron.Recover(cron.DefaultLogger)))
	if _, err := scheduler.AddFunc(getenv("USER_SYNC_CRON", "0 5 * * *"), func() {
		result, syncErr := userSync.SyncUsers(context.Background(), auditSystemUser("user-sync"))
		if syncErr != nil {
			logger.Printf("scheduled user sync failed: %v", syncErr)
			return
		}
		logger.Printf("scheduled user sync completed: fetched=%d created=%d updated=%d unchanged=%d", result.Fetched, result.Created, result.Updated, result.Unchanged)
	}); err != nil {
		panic(fmt.Errorf("configure user sync schedule: %w", err))
	}
	if _, err := scheduler.AddFunc(getenv("EXPIRY_CRON", "10 5 * * *"), func() {
		refreshExpiryNotifications(db, logger)
	}); err != nil {
		panic(fmt.Errorf("configure expiry notification schedule: %w", err))
	}
	// Ticks every minute; the interval itself comes from the OCR settings page.
	if _, err := scheduler.AddFunc(getenv("IMPORT_CRON", "* * * * *"), func() {
		imported, importErr := folderImporter.ScanIfDue(context.Background())
		if importErr != nil {
			logger.Printf("scheduled folder import failed: %v", importErr)
			return
		}
		if imported > 0 {
			logger.Printf("scheduled folder import completed: imported=%d", imported)
		}
	}); err != nil {
		panic(fmt.Errorf("configure folder import schedule: %w", err))
	}
	if _, err := scheduler.AddFunc("* * * * *", processor.Sweep); err != nil {
		panic(fmt.Errorf("schedule sweep: %w", err))
	}
	if driveImporter != nil {
		if _, err := scheduler.AddFunc("* * * * *", func() {
			runGoogleDriveSync(driveImporter, logger, "scheduled")
		}); err != nil {
			panic(fmt.Errorf("configure Google Drive sync schedule: %w", err))
		}
	}
	if _, err := scheduler.AddFunc("* * * * *", func() { runDriveOCRQueue(db, processor, logger) }); err != nil {
		panic(fmt.Errorf("configure Drive processing queue: %w", err))
	}
	refreshExpiryNotifications(db, logger)
	scheduler.Start()
	defer scheduler.Stop()

	router := newAPIRouter(apiRouteDeps{db: db, processor: processor, ocrConfig: ocrConfig, userSync: userSync, driveImporter: driveImporter})
	port := getenv("PORT", "8080")
	_ = router.Run(":" + port)
}

func redactDSN(dsn string) string {
	parts := strings.SplitN(dsn, "@", 2)
	if len(parts) != 2 {
		return "<invalid DB_DSN>"
	}
	credentials := strings.SplitN(parts[0], ":", 2)
	if len(credentials) == 2 && credentials[0] != "" {
		return credentials[0] + ":<redacted>@" + parts[1]
	}
	return "<redacted>@" + parts[1]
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

func listDocuments(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var documents []Document
		query := applyDocumentFilters(documentQuery(db, c.Query("q"), c.Query("status")), c)
		var total int64
		if err := query.Count(&total).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถนับรายการเอกสารได้"})
			return
		}
		query = query.Preload("Fields").Preload("Appointments").Order("created_at DESC").Limit(parseLimit(c)).Offset(parseOffset(c))
		if err := query.Find(&documents).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดเอกสารได้"})
			return
		}
		hydrateUnsavedDocuments(documents)
		c.JSON(http.StatusOK, gin.H{"data": documents, "pagination": gin.H{"total": total, "page": parsePage(c), "limit": parseLimit(c)}})
	}
}

func getDocument(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := documentIDParam(c)
		if !ok {
			return
		}
		var document Document
		if err := db.Preload("Fields").Preload("Appointments").Preload("Appointments.DirectoryPerson").Preload("References").Preload("Confirmations", func(q *gorm.DB) *gorm.DB { return q.Order("id DESC") }).First(&document, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเอกสาร"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดเอกสารได้"})
			return
		}
		document.HasPendingExtraction = document.PendingExtractionJSONPath != ""
		previewPath := ""
		if document.ContentState == "UNSAVED" {
			previewPath = document.ExtractionJSONPath
		} else if c.Query("previewExtraction") == "true" {
			previewPath = document.PendingExtractionJSONPath
			if previewPath == "" {
				c.JSON(http.StatusConflict, gin.H{"error": "ไม่มีผลสแกนใหม่ให้ตรวจสอบ"})
				return
			}
		}
		if previewPath != "" {
			snapshot, err := readExtractionFile(previewPath, document.ID)
			if err != nil || applyExtractionPreview(&document, snapshot, previewPath) != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถอ่านผลสกัดได้"})
				return
			}
		} else if document.ExtractionJSONPath != "" {
			snapshot, err := readExtractionFile(document.ExtractionJSONPath, document.ID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถอ่านผล OCR ได้"})
				return
			}
			if snapshot.OCRPages == nil && len(snapshot.Result.Pages) > 0 {
				text, pages := extractionOCR(buildExtractionRecords(snapshot.Result, 0), document.ID)
				snapshot.OCRPages = pages
				if snapshot.OCRText == "" {
					snapshot.OCRText = text
				}
			}
			document.OCRText, document.OCRPages = snapshot.OCRText, snapshot.OCRPages
		}
		if err := enrichAppointmentDirectoryPeople(db, &document); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดข้อมูลบุคลากรที่ผูกไว้ได้"})
			return
		}
		if previewPath == "" && document.ConfirmedAt != nil && len(document.Confirmations) > 0 {
			confirmed := make(map[uint]string)
			for _, name := range document.Confirmations[0].Names {
				confirmed[name.AppointmentID] = name.displayName()
			}
			for i := range document.Appointments {
				if name, ok := confirmed[document.Appointments[i].ID]; ok {
					document.Appointments[i].ConfirmedName = &name
				}
			}
		}
		attachAppointmentCandidates(db, &document)
		annotateDateFields(document.Fields)
		c.JSON(http.StatusOK, gin.H{"data": document})
	}
}

// attachAppointmentCandidates suggests who each unlinked row might be. It is
// computed per request rather than stored, so a suggestion never outlives the
// directory it came from.
func attachAppointmentCandidates(db *gorm.DB, document *Document) {
	if document.Status == "CONFIRMED" || document.Status == documentCancelled {
		return
	}
	needed := false
	for _, appointment := range document.Appointments {
		if appointment.NameMatchMethod != matchMethodManual && strings.TrimSpace(appointment.FullName) != "" {
			needed = true
			break
		}
	}
	if !needed {
		return
	}
	users, aliases, err := loadDirectory(db)
	if err != nil {
		return
	}
	suggestCandidates(document.Appointments, users, aliases)
}

func uploadDocument(db *gorm.DB, processor *DocumentProcessor) gin.HandlerFunc {
	return func(c *gin.Context) {
		file, header, err := c.Request.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "กรุณาเลือกไฟล์"})
			return
		}
		defer file.Close()
		ext := strings.ToLower(filepath.Ext(header.Filename))
		if !allowedExtensions[ext] {
			c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": "รองรับเฉพาะ PDF, DOCX, XLSX และ CSV"})
			return
		}
		if header.Size > 50<<20 {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "ไฟล์ต้องมีขนาดไม่เกิน 50 MB"})
			return
		}
		if rejectEmptyUpload(c, header.Size) {
			return
		}
		fileHash, err := hashUpload(file)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ไม่สามารถอ่านไฟล์เพื่อตรวจสอบซ้ำได้"})
			return
		}
		if err := validateFileSignature(file, ext); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		var duplicate Document
		if err := db.Where("file_hash = ?", fileHash).First(&duplicate).Error; err == nil {
			if duplicate.Status == documentCancelled {
				writeCancelledConflict(c, errDocumentCancelled)
				return
			}
			if !strings.EqualFold(c.PostForm("overwrite"), "true") {
				writeDuplicateUpload(c, duplicate)
				return
			}
			if duplicate.Status == "PROCESSING" {
				c.JSON(http.StatusConflict, gin.H{"error": "ไฟล์เดิมกำลังประมวลผลอยู่ กรุณารอให้เสร็จก่อนบันทึกทับ", "duplicateDocumentId": duplicate.ID})
				return
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			logUploadFailure("check duplicate", 0, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถตรวจสอบไฟล์ซ้ำได้"})
			return
		}

		storageDir := getenv("UPLOAD_DIR", "./storage")
		if err := os.MkdirAll(storageDir, 0o750); err != nil {
			logUploadFailure("prepare storage", 0, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถเตรียมพื้นที่จัดเก็บได้"})
			return
		}
		storedFilename := safeStoredFileName(header.Filename)
		storagePath := filepath.Join(storageDir, storageFileName(time.Now().UnixNano(), storedFilename))
		if len([]rune(storagePath)) > 1000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ที่อยู่ไฟล์ยาวเกินขนาดที่ฐานข้อมูลรองรับ"})
			return
		}
		if err := c.SaveUploadedFile(header, storagePath); err != nil {
			logUploadFailure("save file", 0, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถบันทึกไฟล์ได้"})
			return
		}

		retentionUntil := time.Now().AddDate(10, 0, 0)
		document := Document{Title: strings.TrimSuffix(storedFilename, filepath.Ext(storedFilename)), OriginalFilename: storedFilename, StoragePath: storagePath, ContentState: "UNSAVED", SourceType: strings.TrimPrefix(ext, "."), MimeType: header.Header.Get("Content-Type"), Status: "PROCESSING", ProcessingStage: "QUEUED", FileSizeBytes: header.Size, FileHash: fileHash, RetentionUntil: &retentionUntil, ImportSource: "UPLOAD", ImportedBy: currentUserID(c), QualityProfile: "STANDARD"}
		if document.MimeType == "" {
			document.MimeType = "application/octet-stream"
		}
		if duplicate.ID != 0 {
			// บันทึกทับคือสแกนไฟล์ใหม่ตั้งแต่ต้น ล้างทุกอย่างที่อ่านจากรอบเดิมเหมือนการอัปโหลดไฟล์ทับ
			updates := replacedFileUpdates(replacementFile{
				Title: document.Title, Filename: storedFilename, StoragePath: storagePath,
				SourceType: document.SourceType, MimeType: document.MimeType, SizeBytes: header.Size, Hash: fileHash,
			}, document.ImportedBy, time.Now())
			updates["import_source"] = "UPLOAD"
			// gorm writes the new storage_path back into duplicate, so the old path is read first.
			previousPath := duplicate.StoragePath
			if err := db.Transaction(func(tx *gorm.DB) error {
				if err := lockEditableDocument(tx, duplicate.ID); err != nil {
					return err
				}
				for _, model := range []any{&ExtractedField{}, &Appointment{}, &DocumentReference{}, &ExpiryNotification{}} {
					if err := tx.Where("document_id = ?", duplicate.ID).Delete(model).Error; err != nil {
						return err
					}
				}
				if err := tx.Model(&duplicate).Updates(updates).Error; err != nil {
					return err
				}
				return tx.Create(&AuditLog{DocumentID: &duplicate.ID, UserID: currentUserID(c), Action: "DOCUMENT_OVERWRITTEN", Details: header.Filename}).Error
			}); err != nil {
				_ = os.Remove(storagePath)
				if writeCancelledConflict(c, err) {
					return
				}
				logUploadFailure("overwrite transaction", duplicate.ID, err)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถบันทึกทับเอกสารได้"})
				return
			}
			removeReplacedUpload(previousPath, storagePath)
			processor.Enqueue(duplicate.ID)
			if err := db.First(&duplicate, duplicate.ID).Error; err != nil {
				logUploadFailure("reload overwritten document", duplicate.ID, err)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดเอกสารที่บันทึกทับได้"})
				return
			}
			c.JSON(http.StatusOK, gin.H{"data": duplicate, "overwritten": true})
			return
		}
		if err := db.Create(&document).Error; err != nil {
			_ = os.Remove(storagePath)
			// อีกคำขอหนึ่งนำเข้าไฟล์เดียวกันไปก่อนระหว่างที่ตรวจซ้ำเสร็จแล้ว ตอบเหมือนเจอไฟล์ซ้ำตั้งแต่แรก
			if isDuplicateKeyError(err) {
				var winner Document
				if findErr := db.Where("file_hash = ?", fileHash).First(&winner).Error; findErr == nil {
					writeDuplicateUpload(c, winner)
					return
				}
			}
			logUploadFailure("create document bundle", 0, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถบันทึกข้อมูลเอกสารได้"})
			return
		}
		_ = db.Create(&AuditLog{DocumentID: &document.ID, UserID: document.ImportedBy, Action: "DOCUMENT_UPLOADED", Details: header.Filename}).Error
		processor.Enqueue(document.ID)
		c.JSON(http.StatusCreated, gin.H{"data": document})
	}
}

// writeDuplicateUpload ตอบ 409 เมื่อไฟล์นี้เคยนำเข้าแล้ว เอกสารที่ยกเลิกแล้วบันทึกทับไม่ได้
func writeDuplicateUpload(c *gin.Context, duplicate Document) {
	if duplicate.Status == documentCancelled {
		writeCancelledConflict(c, errDocumentCancelled)
		return
	}
	c.JSON(http.StatusConflict, gin.H{"error": "พบไฟล์เอกสารที่เคยนำเข้าแล้ว", "duplicateDocumentId": duplicate.ID, "canOverwrite": true})
}

// isDuplicateKeyError บอกว่า MySQL ปฏิเสธเพราะชน unique index (1062)
func isDuplicateKeyError(err error) bool {
	var mysqlErr *mysqldriver.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}

// logUploadFailure records why an upload answered 500, since the client only sees a generic message.
// documentID is 0 while the upload has not created a document yet.
func logUploadFailure(step string, documentID uint, err error) {
	log.Printf("upload failed: step=%s document_id=%d: %v", step, documentID, err)
}

func hashUpload(file multipart.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func confirmDocument(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := documentIDParam(c)
		if !ok {
			return
		}
		var document Document
		if err := db.First(&document, id).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเอกสาร"})
			return
		}
		if document.Status == documentCancelled {
			writeCancelledConflict(c, errDocumentCancelled)
			return
		}
		if document.ContentState == "UNSAVED" {
			c.JSON(http.StatusConflict, gin.H{"error": "กรุณาบันทึกข้อมูลก่อนยืนยัน"})
			return
		}
		if document.Status == "CONFIRMED" {
			c.JSON(http.StatusOK, gin.H{"message": "เอกสารนี้ยืนยันแล้ว", "data": document})
			return
		}
		if document.Status != "REVIEW" && document.Status != "NEEDS_REVIEW" && document.Status != documentReturned {
			c.JSON(http.StatusConflict, gin.H{"error": "เอกสารต้องผ่านขั้นตอนตรวจสอบก่อนยืนยัน", "status": document.Status})
			return
		}
		var dateFields []ExtractedField
		if err := db.Where("document_id = ? AND field_key IN ?", document.ID, []string{"issued_date", "effective_date", "expiry_date"}).Find(&dateFields).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถตรวจสอบวันที่ก่อนยืนยันได้"})
			return
		}
		if problems := unreadableDates(dateFields); len(problems) > 0 {
			c.JSON(http.StatusConflict, gin.H{"error": "อ่านวันที่ไม่ได้ กรุณาแก้ในแท็บข้อมูลคำสั่งก่อนยืนยัน: " + strings.Join(problems, ", "), "unreadableDates": problems})
			return
		}
		confirmed, err := confirmNow(db, document, currentUserID(c), "เจ้าหน้าที่ตรวจสอบและยืนยันข้อมูล")
		if err != nil {
			if errors.Is(err, errDocumentChanged) {
				c.JSON(http.StatusConflict, gin.H{"error": "เอกสารเปลี่ยนแล้ว กรุณาโหลดเอกสารใหม่"})
				return
			}
			if errors.Is(err, errAmbiguousConfirmationName) {
				c.JSON(http.StatusConflict, gin.H{"error": "พบชื่อที่ตรงกับหลายคน กรุณาโหลดเอกสารใหม่และเลือกบุคคลก่อนยืนยัน"})
				return
			}
			if writeCancelledConflict(c, err) {
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถยืนยันเอกสารได้"})
			return
		}
		document = confirmed
		c.JSON(http.StatusOK, gin.H{"message": "ยืนยันข้อมูลเรียบร้อยแล้ว", "data": document})
	}
}

func listDocumentRevisions(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := documentIDParam(c)
		if !ok {
			return
		}
		var revisions []DocumentRevision
		query := db.Where("document_id = ?", id).Order("changed_at DESC").Limit(parseLimit(c))
		if err := query.Find(&revisions).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดประวัติการแก้ไขได้"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": revisions})
	}
}

func listDocumentAuditLogs(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := documentIDParam(c)
		if !ok {
			return
		}
		var logs []AuditLog
		query := db.Where("document_id = ?", id).Order("created_at DESC").Limit(parseLimit(c))
		if err := query.Find(&logs).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดประวัติการทำรายการได้"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": logs})
	}
}

func corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", getenv("WEB_ORIGIN", "http://localhost:3000"))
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

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
