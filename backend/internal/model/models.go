package model

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	textutilpkg "document-command-center/backend/internal/textutil"
)

type UpdateDocumentRequest struct {
	ExtractionVersion    string                `json:"extractionVersion"`
	Confirm              bool                  `json:"confirm"`
	ExpectedUpdatedAt    *time.Time            `json:"expectedUpdatedAt"`
	Title                *string               `json:"title"`
	OrderNo              *string               `json:"orderNo"`
	OrderYearBE          *int                  `json:"orderYearBE"`
	Committee            *string               `json:"committee"`
	SignerName           *string               `json:"signerName"`
	SignerPosition       *string               `json:"signerPosition"`
	Responsibilities     *string               `json:"responsibilities"`
	AdditionalReferences *string               `json:"additionalReferences"`
	IssuedDate           *string               `json:"issuedDate"`
	EffectiveDate        *string               `json:"effectiveDate"`
	ExpiryDate           *string               `json:"expiryDate"`
	ReviewNotes          *string               `json:"reviewNotes"`
	Fields               *[]FieldUpdateRequest `json:"fields"`
	Appointments         *[]AppointmentRequest `json:"appointments"`
}

type FieldUpdateRequest struct {
	ID         uint   `json:"id"`
	FieldKey   string `json:"fieldKey"`
	FieldLabel string `json:"fieldLabel"`
	Value      string `json:"value"`
	Verified   bool   `json:"verified"`
}

type AppointmentRequest struct {
	ID               uint    `json:"id"`
	DirectoryUserID  *uint   `json:"directoryUserId"`
	ManualMatch      bool    `json:"manualMatch"`
	FullName         string  `json:"fullName" binding:"required"`
	Position         string  `json:"position"`
	Department       string  `json:"department"`
	CommitteeRole    string  `json:"committeeRole"`
	Responsibilities string  `json:"responsibilities"`
	ExtraDuties      string  `json:"extraDuties"`
	Confidence       float32 `json:"confidence"`
	PageNo           int     `json:"pageNo"`
	BoundingBox      string  `json:"boundingBox"`
	Verified         bool    `json:"verified"`
}
type DocumentConfirmation struct {
	ID          uint               `json:"id" gorm:"primaryKey"`
	DocumentID  uint               `json:"-"`
	ConfirmedBy string             `json:"confirmedBy"`
	ConfirmedAt time.Time          `json:"confirmedAt"`
	Names       []ConfirmationName `json:"names" gorm:"serializer:json;type:json"`
}

type ConfirmationName struct {
	AppointmentID     uint   `json:"appointmentId"`
	DirectoryPersonID *uint  `json:"directoryPersonId"`
	DocumentName      string `json:"documentName"`
	Prefix            string `json:"prefix"`
	FirstName         string `json:"firstName"`
	LastName          string `json:"lastName"`
	Position          string `json:"position"`
}

func (name ConfirmationName) DisplayName() string {
	return textutilpkg.ChooseNonEmpty(strings.TrimSpace(name.DocumentName), strings.TrimSpace(strings.Join([]string{name.Prefix, name.FirstName, name.LastName}, " ")))
}

const (
	ActiveUserCode = "A"
	SourceSynced   = "SYNCED"
	SourceManual   = "MANUAL"
)

type DirectoryCandidate struct {
	UserID        uint    `json:"userId"`
	FullName      string  `json:"fullName"`
	PositionTitle string  `json:"positionTitle"`
	Score         float32 `json:"score"`
}

func ActiveStatusCode(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "i", "inactive", "false", "0", "no", "n", "disabled":
		return "I"
	default:
		return ActiveUserCode
	}
}

const DocumentCancelled = "CANCELLED"

var ErrAmbiguousConfirmationName = errors.New("confirmation name matches multiple people")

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
	Candidates      []DirectoryCandidate `json:"candidates" gorm:"-"`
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
	person.Source = SourceSynced
	if person.ExternalID == nil {
		person.Source = SourceManual
	}
	person.IsActive = ActiveStatusCode(person.Status)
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
