package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	authpkg "document-command-center/backend/internal/auth"
	directorypkg "document-command-center/backend/internal/directory"
	modelpkg "document-command-center/backend/internal/model"
	textutilpkg "document-command-center/backend/internal/textutil"
	usersyncpkg "document-command-center/backend/internal/usersync"
)

func listDirectoryUsers(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		users, _, err := directorypkg.LoadDirectory(db)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดรายชื่อบุคลากรได้"})
			return
		}
		RespondDirectoryUsers(c, users)
	}
}

// Keep the document picker's existing response, and paginate only when requested.
func RespondDirectoryUsers(c *gin.Context, users []modelpkg.DirectoryUser) {
	query := strings.ToLower(strings.TrimSpace(c.Query("q")))
	source := strings.ToUpper(strings.TrimSpace(c.Query("source")))
	if source != "" && source != "ALL" && source != modelpkg.SourceManual && source != modelpkg.SourceSynced {
		c.JSON(http.StatusBadRequest, gin.H{"error": "แหล่งที่มาของรายชื่อไม่ถูกต้อง"})
		return
	}
	filtered := make([]modelpkg.DirectoryUser, 0, len(users))
	nameQuery := directorypkg.NormalizePersonName(query)
	for _, user := range users {
		if (source == modelpkg.SourceManual && user.Source != modelpkg.SourceManual) || (source == modelpkg.SourceSynced && user.Source == modelpkg.SourceManual) {
			continue
		}
		if query != "" {
			values := []string{user.FullName, user.FirstName, user.LastName, user.UserID, user.ExternalID, user.Email, user.Department, user.Faculty, user.PositionTitle, user.Phone}
			matched := false
			for _, value := range values {
				if strings.Contains(strings.ToLower(value), query) {
					matched = true
					break
				}
			}
			for _, oldName := range user.PreviousNames {
				if nameQuery != "" && strings.Contains(oldName, nameQuery) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		filtered = append(filtered, user)
	}
	if _, paginated := c.GetQuery("page"); !paginated {
		c.JSON(http.StatusOK, gin.H{"data": filtered[:textutilpkg.MinInt(len(filtered), 100)]})
		return
	}
	page, pageErr := strconv.Atoi(c.Query("page"))
	limit, limitErr := strconv.Atoi(c.DefaultQuery("limit", "25"))
	if pageErr != nil || limitErr != nil || page < 1 || limit < 1 || limit > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "เลขหน้าหรือจำนวนรายการไม่ถูกต้อง"})
		return
	}
	// New manual entries appear first, with stable ordering across pages.
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].ID > filtered[j].ID })
	total := len(filtered)
	page = textutilpkg.MinInt(page, max(1, (total+limit-1)/limit))
	start := (page - 1) * limit
	c.JSON(http.StatusOK, gin.H{"data": filtered[start:textutilpkg.MinInt(start+limit, total)], "pagination": gin.H{"total": total, "page": page, "limit": limit}})
}

type CreateDirectoryUserRequest struct {
	Prefix        string                                      `json:"prefix"`
	FirstName     string                                      `json:"firstName"`
	LastName      string                                      `json:"lastName"`
	PositionTitle string                                      `json:"positionTitle"`
	Department    string                                      `json:"department"`
	Email         string                                      `json:"email"`
	Phone         string                                      `json:"phone"`
	Positions     []directorypkg.DirectoryPersonPositionInput `json:"positions"`
	// รองรับ client รุ่นเดิมที่ส่งตำแหน่งเดียว
	ManagePosition      string `json:"managePosition"`
	ManagePositionSince string `json:"managePositionSince"`
}

// createDirectoryUser records somebody the university directory does not
// carry - an external committee member, or a colleague from another faculty -
// so an appointment can point at a real row.
func CreateDirectoryUser(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var payload CreateDirectoryUserRequest
		if err := c.ShouldBindJSON(&payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "รูปแบบข้อมูลไม่ถูกต้อง"})
			return
		}
		firstName := strings.TrimSpace(payload.FirstName)
		lastName := strings.TrimSpace(payload.LastName)
		if firstName == "" || lastName == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ต้องระบุชื่อและนามสกุล"})
			return
		}
		if problem := directorypkg.DirectoryPersonLengthProblem(payload.Prefix, firstName, lastName, payload.PositionTitle, payload.Department, payload.Email, payload.Phone); problem != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": problem})
			return
		}

		type normalizedPositionPeriod struct {
			title    string
			startsOn *time.Time
			endsOn   *time.Time
		}
		positionPeriods := make([]normalizedPositionPeriod, 0, len(payload.Positions)+1)
		if len(payload.Positions) > 20 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "เพิ่มช่วงตำแหน่งได้ไม่เกิน 20 รายการ"})
			return
		}
		if len(payload.Positions) > 0 {
			for _, input := range payload.Positions {
				title, startsOn, endsOn, problem := directorypkg.ReadPositionPeriodInput(input)
				if problem != "" {
					c.JSON(http.StatusBadRequest, gin.H{"error": problem})
					return
				}
				positionPeriods = append(positionPeriods, normalizedPositionPeriod{title: title, startsOn: startsOn, endsOn: endsOn})
			}
		} else if strings.TrimSpace(payload.ManagePosition) != "" {
			title, startsOn, endsOn, problem := directorypkg.ReadPositionPeriodInput(directorypkg.DirectoryPersonPositionInput{PositionTitle: payload.ManagePosition, StartsOn: payload.ManagePositionSince})
			if problem != "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": problem})
				return
			}
			positionPeriods = append(positionPeriods, normalizedPositionPeriod{title: title, startsOn: startsOn, endsOn: endsOn})
		}

		users, _, err := directorypkg.LoadDirectory(db)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถตรวจสอบรายชื่อเดิมได้"})
			return
		}
		key := directorypkg.NormalizePersonName(firstName + " " + lastName)
		for _, existing := range users {
			if directorypkg.DirectoryUserKey(existing) == key {
				c.JSON(http.StatusConflict, gin.H{"error": "มีบุคคลชื่อนี้ในระบบแล้ว", "directoryUserId": existing.ID})
				return
			}
		}

		createdBy := authpkg.CurrentUserID(c)
		person, profile, err := NewManualDirectoryPerson(payload, createdBy, time.Now())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถเตรียมข้อมูลบุคคลใหม่ได้"})
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := directorypkg.CreateDirectoryPersonWithProfile(tx, &person, &profile); err != nil {
				return err
			}
			for _, period := range positionPeriods {
				if _, err := directorypkg.PersistManualPositionPeriod(tx, person.ID, period.title, period.startsOn, period.endsOn, createdBy, time.Now()); err != nil {
					return err
				}
			}
			return nil
		}); errors.Is(err, directorypkg.ErrPositionPeriodOverlap) {
			c.JSON(http.StatusConflict, gin.H{"error": "ช่วงเวลาของตำแหน่งเดียวกันทับซ้อนกัน กรุณาตรวจสอบวันที่"})
			return
		} else if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถบันทึกบุคคลใหม่ได้"})
			return
		}
		user := directorypkg.DirectoryPersonAPI(person, profile)
		_ = db.Create(&modelpkg.AuditLog{UserID: createdBy, Action: "DIRECTORY_USER_CREATED", Details: user.FullName}).Error
		linked := 0
		if len(positionPeriods) > 0 {
			// เอกสารที่รอยืนยันและอ้างถึงตำแหน่งนี้ได้คนทันที
			linked, _ = directorypkg.LinkPendingByPosition(db, person.ID)
		}
		// ชื่อในเอกสารที่เคยหาคนนี้ไม่เจอ ได้ผูกทันที รวมเอกสารที่ยืนยันแล้ว
		if external, err := usersyncpkg.LinkExternalNames(db, createdBy); err == nil {
			linked += external
		} else {
			log.Printf("link external names after creating %s: %v", user.FullName, err)
		}
		c.JSON(http.StatusCreated, gin.H{"data": user, "linked": linked})
	}
}

// newManualDirectoryPerson stores core identity fields in directory_people;
// optional fields absent from that schema live in its profile extension row.
func NewManualDirectoryPerson(payload CreateDirectoryUserRequest, createdBy string, now time.Time) (modelpkg.DirectoryPerson, modelpkg.DirectoryPersonProfile, error) {
	firstName := strings.TrimSpace(payload.FirstName)
	lastName := strings.TrimSpace(payload.LastName)
	positionTitle := strings.TrimSpace(payload.PositionTitle)
	raw, err := json.Marshal(map[string]string{
		"prefix": strings.TrimSpace(payload.Prefix), "first_name": firstName, "last_name": lastName,
		"position_title": positionTitle, "department": strings.TrimSpace(payload.Department),
		"email": strings.TrimSpace(payload.Email), "tel": strings.TrimSpace(payload.Phone),
		"manage_position": strings.TrimSpace(payload.ManagePosition), "entered_by": createdBy,
	})
	if err != nil {
		return modelpkg.DirectoryPerson{}, modelpkg.DirectoryPersonProfile{}, err
	}
	person := modelpkg.DirectoryPerson{
		Prefix: strings.TrimSpace(payload.Prefix), FirstName: firstName, LastName: lastName,
		Email: directorypkg.NonEmptySQLValue(payload.Email), Phone: directorypkg.NonEmptySQLValue(payload.Phone),
		PositionTitle: positionTitle, Status: "MANUAL", CreatedAt: now, UpdatedAt: now, SyncedAt: now,
	}
	profile := modelpkg.DirectoryPersonProfile{
		Department: strings.TrimSpace(payload.Department), Source: modelpkg.SourceManual,
		CreatedBy: createdBy, RawPayload: string(raw),
	}
	return person, profile, nil
}

func NewManualDirectoryUser(payload CreateDirectoryUserRequest, createdBy string, now time.Time) (modelpkg.DirectoryUser, error) {
	person, profile, err := NewManualDirectoryPerson(payload, createdBy, now)
	if err != nil {
		return modelpkg.DirectoryUser{}, err
	}
	return directorypkg.DirectoryPersonAPI(person, profile), nil
}
