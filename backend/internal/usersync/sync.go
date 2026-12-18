package usersync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	authpkg "document-command-center/backend/internal/auth"
	configpkg "document-command-center/backend/internal/config"
	directorypkg "document-command-center/backend/internal/directory"
	modelpkg "document-command-center/backend/internal/model"
	textutilpkg "document-command-center/backend/internal/textutil"
)

type UserSyncResult struct {
	RunID     uint `json:"runId"`
	Fetched   int  `json:"fetched"`
	Created   int  `json:"created"`
	Updated   int  `json:"updated"`
	Unchanged int  `json:"unchanged"`
}

type UserSyncService struct {
	DB      *gorm.DB
	client  *http.Client
	BaseURL string
	APIKey  string
	logger  *log.Logger
	maxBody int64
}

func NewUserSyncService(db *gorm.DB, logger *log.Logger) *UserSyncService {
	return &UserSyncService{
		DB:      db,
		client:  &http.Client{Timeout: 60 * time.Second},
		BaseURL: NormalizeUsersEndpoint(configpkg.Getenv("EXTERNAL_USERS_URL", configpkg.Getenv("EXTERNAL_USERS_BASE_URL", configpkg.DefaultExternalUsersURL))),
		APIKey:  NormalizeAPIKey(configpkg.Getenv("API_KEY", "")),
		logger:  logger,
		maxBody: 20 << 20,
	}
}

// SyncUsers runs one directory sync. actor is the audit UserID: the signed-in
// account for a manual sync, or auditSystemUser("user-sync") for the schedule.
func (s *UserSyncService) SyncUsers(ctx context.Context, actor string) (UserSyncResult, error) {
	started := time.Now()
	run := modelpkg.UserSyncRun{StartedAt: started, Status: "RUNNING"}
	if err := s.DB.Create(&run).Error; err != nil {
		return UserSyncResult{}, fmt.Errorf("create sync run: %w", err)
	}
	result := UserSyncResult{RunID: run.ID}

	finish := func(status string, syncErr error) (UserSyncResult, error) {
		completed := time.Now()
		run.CompletedAt = &completed
		run.Status = status
		run.Fetched = result.Fetched
		run.Created = result.Created
		run.Updated = result.Updated
		run.Unchanged = result.Unchanged
		if syncErr != nil {
			run.ErrorMessage = syncErr.Error()
		}
		if err := s.DB.Save(&run).Error; err != nil && syncErr == nil {
			return result, fmt.Errorf("save sync run: %w", err)
		}
		if err := s.DB.Create(&modelpkg.AuditLog{UserID: actor, Action: "DIRECTORY_SYNCED", Details: SyncRunAuditDetails(result, syncErr)}).Error; err != nil {
			s.logger.Printf("directory sync audit not written: %v", err)
		}
		return result, syncErr
	}

	if strings.TrimSpace(s.APIKey) == "" {
		return finish("FAILED", errors.New("API_KEY is not configured"))
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.BaseURL, nil)
	if err != nil {
		return finish("FAILED", fmt.Errorf("build users request: %w", err))
	}
	request.Header.Set("Authorization", "Bearer "+s.APIKey)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "DocFlow/1.0")
	response, err := s.client.Do(request)
	if err != nil {
		return finish("FAILED", fmt.Errorf("request users API: %w", err))
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4<<10))
		if response.StatusCode == http.StatusForbidden {
			return finish("FAILED", fmt.Errorf("users API returned 403 Forbidden: ตรวจสอบ API_KEY, สิทธิ์ของ key และ IP allowlist ของระบบภายนอก"))
		}
		return finish("FAILED", fmt.Errorf("users API returned %s: %s", response.Status, strings.TrimSpace(string(body))))
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, s.maxBody+1))
	if err != nil {
		return finish("FAILED", fmt.Errorf("read users API response: %w", err))
	}
	if int64(len(body)) > s.maxBody {
		return finish("FAILED", fmt.Errorf("users API response exceeds %d bytes", s.maxBody))
	}

	items, err := NormalizeUserItems(body)
	if err != nil {
		return finish("FAILED", fmt.Errorf("parse users API response: %w", err))
	}
	result.Fetched = len(items)

	for _, item := range items {
		created, updated, err := s.UpsertUser(item)
		if err != nil {
			return finish("FAILED", err)
		}
		if created {
			result.Created++
		} else if updated {
			result.Updated++
		} else {
			result.Unchanged++
		}
	}
	// ตำแหน่งบริหารเปลี่ยนตามข้อมูล sync และเอกสารที่ค้างอยู่ได้ผูกคนให้ทันที
	if err := directorypkg.SyncPositionHolders(s.DB); err != nil {
		s.logger.Printf("sync position holders: %v", err)
	} else if err := directorypkg.RefreshPendingMatches(s.DB); err != nil {
		s.logger.Printf("refresh pending matches after sync: %v", err)
	}
	// คนนอกคณะที่เพิ่งเข้ามาในรายชื่อ ได้ผูกกับชื่อในเอกสารที่เคยหาไม่เจอ รวมเอกสารที่ยืนยันแล้ว
	if _, err := LinkExternalNames(s.DB, "sync"); err != nil {
		s.logger.Printf("link external names after sync: %v", err)
	}
	return finish("SUCCESS", nil)
}

func (s *UserSyncService) UpsertUser(item map[string]any) (created bool, updated bool, err error) {
	now := time.Now()
	raw, err := json.Marshal(item)
	if err != nil {
		return false, false, fmt.Errorf("marshal user payload: %w", err)
	}
	externalIDText := textutilpkg.FirstString(item, "user_id", "userId", "id", "employee_id", "employeeId", "external_id", "externalId")
	if externalIDText == "" {
		return false, false, errors.New("users API item is missing a numeric id required by directory_people.external_id")
	}
	fingerprintHash := sha256.Sum256(raw)
	fingerprint := hex.EncodeToString(fingerprintHash[:])
	externalID, err := strconv.ParseInt(externalIDText, 10, 64)
	if err != nil || externalID <= 0 {
		return false, false, fmt.Errorf("external user id %q cannot be stored in directory_people.external_id (BIGINT)", externalIDText)
	}

	user := DirectoryUserFromPayload(item, externalIDText, string(raw), fingerprint, now)
	if user.FirstName == "" || user.LastName == "" {
		parts := strings.Fields(directorypkg.StripThaiNamePrefixes(user.FullName))
		if len(parts) >= 2 {
			if user.FirstName == "" {
				user.FirstName = strings.Join(parts[:len(parts)-1], " ")
			}
			if user.LastName == "" {
				user.LastName = parts[len(parts)-1]
			}
		}
	}
	if strings.TrimSpace(user.FirstName) == "" || strings.TrimSpace(user.LastName) == "" {
		return false, false, fmt.Errorf("external user %s has no first/last name required by directory_people", externalIDText)
	}
	person := modelpkg.DirectoryPerson{
		ExternalID: &externalID, Prefix: strings.TrimSpace(user.Prefix),
		FirstName: strings.TrimSpace(user.FirstName), LastName: strings.TrimSpace(user.LastName),
		Email: directorypkg.NonEmptySQLValue(user.Email), Phone: directorypkg.NonEmptySQLValue(user.Phone),
		PositionTitle: strings.TrimSpace(user.PositionTitle), Status: directorypkg.NormalizePersonStatus(user.IsActive),
		CreatedAt: now, UpdatedAt: now, SyncedAt: now,
	}
	profile := directorypkg.DirectoryPersonProfileFromPayload(item, modelpkg.SourceSynced, "", fingerprint, string(raw))

	var existing modelpkg.DirectoryPerson
	queryErr := s.DB.Where("external_id = ?", externalID).First(&existing).Error
	if errors.Is(queryErr, gorm.ErrRecordNotFound) {
		if err := s.DB.Transaction(func(tx *gorm.DB) error {
			return directorypkg.CreateDirectoryPersonWithProfile(tx, &person, &profile)
		}); err != nil {
			return false, false, fmt.Errorf("create directory person %s: %w", externalIDText, err)
		}
		return true, false, nil
	}
	if queryErr != nil {
		return false, false, fmt.Errorf("find directory person %s: %w", externalIDText, queryErr)
	}
	var unchanged bool
	if err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&existing, existing.ID).Error; err != nil {
			return err
		}
		var existingProfile modelpkg.DirectoryPersonProfile
		profileErr := tx.First(&existingProfile, "person_id = ?", existing.ID).Error
		if profileErr != nil && !errors.Is(profileErr, gorm.ErrRecordNotFound) {
			return profileErr
		}
		overrides := directorypkg.DecodeDirectoryLocalOverrides(existingProfile.LocalOverrides)
		person.ID = existing.ID
		if overrides["firstName"] {
			person.FirstName = existing.FirstName
		}
		if overrides["lastName"] {
			person.LastName = existing.LastName
		}
		unchanged = (overrides["email"] || sameOptionalString(existing.Email, person.Email)) &&
			(overrides["phone"] || sameOptionalString(existing.Phone, person.Phone)) &&
			(overrides["prefix"] || existing.Prefix == person.Prefix) &&
			existing.FirstName == person.FirstName && existing.LastName == person.LastName &&
			(overrides["positionTitle"] || existing.PositionTitle == person.PositionTitle) &&
			existing.Status == person.Status &&
			(overrides["department"] || existingProfile.Department == profile.Department) &&
			existingProfile.Faculty == profile.Faculty
		if err := directorypkg.RememberPreviousName(tx, existing, person.FirstName, person.LastName, modelpkg.SourceSynced); err != nil {
			return err
		}
		personUpdates := map[string]any{"status": person.Status, "synced_at": now}
		if !overrides["prefix"] {
			personUpdates["prefix"] = person.Prefix
		}
		if !overrides["firstName"] {
			personUpdates["first_name"] = person.FirstName
		}
		if !overrides["lastName"] {
			personUpdates["last_name"] = person.LastName
		}
		if !overrides["email"] {
			personUpdates["email"] = person.Email
		}
		if !overrides["phone"] {
			personUpdates["phone"] = person.Phone
		}
		if !overrides["positionTitle"] {
			personUpdates["position_title"] = person.PositionTitle
		}
		if !unchanged {
			personUpdates["updated_at"] = now
		}
		if err := tx.Model(&modelpkg.DirectoryPerson{}).Where("id = ?", person.ID).Updates(personUpdates).Error; err != nil {
			return err
		}
		profile.PersonID = person.ID
		profileUpdates := map[string]any{
			"faculty": profile.Faculty, "source": modelpkg.SourceSynced,
			"source_updated_at": profile.SourceUpdatedAt, "raw_payload": profile.RawPayload,
			"fingerprint": profile.Fingerprint,
		}
		if errors.Is(profileErr, gorm.ErrRecordNotFound) {
			profileUpdates["department"] = profile.Department
			return tx.Create(&profile).Error
		}
		if !overrides["department"] {
			profileUpdates["department"] = profile.Department
		}
		return tx.Model(&modelpkg.DirectoryPersonProfile{}).Where("person_id = ?", person.ID).Updates(profileUpdates).Error
	}); err != nil {
		return false, false, fmt.Errorf("update directory person %s: %w", externalIDText, err)
	}
	return false, !unchanged, nil
}

func sameOptionalString(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func DirectoryUserFromPayload(item map[string]any, externalID, rawPayload, fingerprint string, now time.Time) modelpkg.DirectoryUser {
	firstName := textutilpkg.FirstString(item, "first_name", "firstName", "given_name", "givenName", "user_fname")
	lastName := textutilpkg.FirstString(item, "last_name", "lastName", "family_name", "familyName", "surname", "user_lname")
	positionTitle := textutilpkg.FirstString(item, "position_title", "positionTitle", "job_title", "jobTitle", "position", "manage_position", "title")
	roleName := textutilpkg.FirstString(item, "role_name", "roleName", "role", "user_role", "userRole", "type")
	return modelpkg.DirectoryUser{
		UserID:           textutilpkg.FirstString(item, "user_id", "userId"),
		ExternalID:       externalID,
		Prefix:           textutilpkg.FirstString(item, "prefix", "title_prefix"),
		Username:         textutilpkg.FirstString(item, "username", "user_name", "login", "account"),
		FullName:         UserFullName(item),
		FirstName:        firstName,
		LastName:         lastName,
		Gender:           textutilpkg.FirstString(item, "gender", "sex"),
		Email:            textutilpkg.FirstString(item, "email", "mail", "email_address", "emailAddress"),
		Phone:            textutilpkg.FirstString(item, "tel", "phone", "telephone", "mobile", "mobile_phone", "mobilePhone"),
		PhoneFormatted:   textutilpkg.FirstString(item, "tel_format", "telFormat", "phone_formatted", "phoneFormatted"),
		Department:       textutilpkg.FirstString(item, "department", "department_name", "departmentName", "unit"),
		Faculty:          textutilpkg.FirstString(item, "faculty", "faculty_name", "facultyName"),
		PositionTitle:    positionTitle,
		JobTitle:         positionTitle,
		PositionEN:       textutilpkg.FirstString(item, "position_en", "positionEn"),
		PositionPrefixEN: textutilpkg.FirstString(item, "prefix_position_en", "positionPrefixEn"),
		ManagePosition:   textutilpkg.FirstString(item, "manage_position", "managePosition"),
		NameEN:           textutilpkg.FirstString(item, "name_en", "nameEn"),
		SuffixEN:         textutilpkg.FirstString(item, "suffix_en", "suffixEn"),
		ScopusID:         textutilpkg.FirstString(item, "scopus_id", "scopusId"),
		ScholarAuthorID:  textutilpkg.FirstString(item, "scholar_author_id", "scholarAuthorId"),
		LabName:          textutilpkg.FirstString(item, "lab_name", "labName"),
		Room:             textutilpkg.FirstString(item, "room"),
		CPWebID:          textutilpkg.FirstString(item, "cp_web_id", "cpWebId"),
		RoleID:           firstInt64(item, "role_id", "roleId"),
		RoleName:         roleName,
		Role:             roleName,
		IsActive:         firstActiveCode(item),
		SourceUpdatedAt:  textutilpkg.FirstString(item, "updated_at", "updatedAt"),
		RawPayload:       rawPayload,
		Fingerprint:      fingerprint,
		LastSeenAt:       now,
		SyncedAt:         now,
	}
}

func UserSyncHandler(service *UserSyncService) gin.HandlerFunc {
	return func(c *gin.Context) {
		result, err := service.SyncUsers(c.Request.Context(), authpkg.CurrentUserID(c))
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error(), "runId": result.RunID})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": result})
	}
}

func ListSyncRuns(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var runs []modelpkg.UserSyncRun
		limit := 20
		if err := db.Order("created_at DESC").Limit(limit).Find(&runs).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดประวัติการ sync ได้"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": runs})
	}
}

func NormalizeUserItems(body []byte) ([]map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var payload any
	if err := decoder.Decode(&payload); err != nil {
		return nil, err
	}
	items := collectUserItems(payload)
	if len(items) == 0 {
		return nil, errors.New("response does not contain a user list")
	}
	return items, nil
}

func collectUserItems(value any) []map[string]any {
	switch typed := value.(type) {
	case []any:
		items := make([]map[string]any, 0, len(typed))
		for _, child := range typed {
			if object, ok := child.(map[string]any); ok {
				items = append(items, object)
			}
		}
		return items
	case map[string]any:
		if looksLikeUser(typed) {
			return []map[string]any{typed}
		}
		for _, key := range []string{"data", "users", "items", "results", "records"} {
			if child, ok := typed[key]; ok {
				if items := collectUserItems(child); len(items) > 0 {
					return items
				}
			}
		}
	}
	return nil
}

func looksLikeUser(item map[string]any) bool {
	for _, key := range []string{"id", "user_id", "userId", "uuid", "username", "cp_web_id", "email", "full_name", "fullName", "first_name", "firstName", "user_fname"} {
		if _, ok := item[key]; ok {
			return true
		}
	}
	return false
}

func FirstBool(item map[string]any, fallback bool, keys ...string) bool {
	for _, key := range keys {
		value, ok := item[key]
		if !ok || value == nil {
			continue
		}
		switch typed := value.(type) {
		case bool:
			return typed
		case json.Number:
			return typed != "0"
		case string:
			switch strings.ToLower(strings.TrimSpace(typed)) {
			case "true", "1", "yes", "active", "a":
				return true
			case "false", "0", "no", "inactive", "i":
				return false
			}
		}
	}
	return fallback
}

func firstInt64(item map[string]any, keys ...string) int64 {
	value := textutilpkg.FirstString(item, keys...)
	if value == "" {
		return 0
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0
	}
	return parsed
}

func firstActiveCode(item map[string]any) string {
	value := strings.TrimSpace(textutilpkg.FirstString(item, "is_active", "isActive", "active", "enabled"))
	if value == "" {
		return "A"
	}
	switch strings.ToLower(value) {
	case "a", "active", "true", "1", "yes", "y":
		return "A"
	case "i", "inactive", "false", "0", "no", "n":
		return "I"
	default:
		return value
	}
}

func NormalizeUsersEndpoint(value string) string {
	value = strings.TrimRight(strings.TrimSpace(value), "/")
	if value == "" {
		return configpkg.DefaultExternalUsersURL
	}
	if strings.HasSuffix(strings.ToLower(value), "/users") {
		return value
	}
	return value + "/users"
}

func NormalizeAPIKey(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 {
		if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
			value = strings.TrimSpace(value[1 : len(value)-1])
		}
	}
	return value
}

func UserFullName(item map[string]any) string {
	if value := textutilpkg.FirstString(item, "full_name", "fullName", "display_name", "displayName", "name", "name_th", "nameEn"); value != "" {
		return value
	}
	prefix := textutilpkg.FirstString(item, "prefix", "title_prefix")
	first := textutilpkg.FirstString(item, "first_name", "firstName", "given_name", "givenName", "user_fname")
	last := textutilpkg.FirstString(item, "last_name", "lastName", "family_name", "familyName", "surname", "user_lname")
	return strings.TrimSpace(strings.Join([]string{prefix, first, last}, " "))
}
