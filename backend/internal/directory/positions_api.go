package directory

import (
	authpkg "document-command-center/backend/internal/auth"
	modelpkg "document-command-center/backend/internal/model"
	textutilpkg "document-command-center/backend/internal/textutil"

	// VacantPosition คือตำแหน่งที่เอกสารรอยืนยันอ้างถึง แต่ระบบยังหาผู้ดำรงไม่ได้
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	thaipkg "document-command-center/backend/internal/thai"
)

type VacantPosition struct {
	PositionTitle string `json:"positionTitle"`
	Documents     int    `json:"documents"`
}

// vacantPositions รวมแถวโดยตำแหน่งที่ยังไม่ผูกคน ในเอกสารที่ยังไม่ยืนยันหรือยกเลิก นับเป็นจำนวนเอกสารต่อตำแหน่ง
func VacantPositions(db *gorm.DB) ([]VacantPosition, error) {
	var rows []struct {
		DocumentID uint
		Position   string
	}
	err := db.Table("appointments AS a").Select("a.document_id, a.position").
		Joins("JOIN documents AS d ON d.id = a.document_id").
		Where("d.status NOT IN ?", []string{"CONFIRMED", modelpkg.DocumentCancelled}).
		Where("a.directory_user_id IS NULL AND TRIM(COALESCE(a.full_name, '')) = '' AND TRIM(COALESCE(a.position, '')) <> ''").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	titles := map[string]string{}
	documents := map[string]map[uint]bool{}
	for _, row := range rows {
		if CommitteeRoleOnly(row.Position) {
			continue
		}
		key := PositionKey(row.Position)
		if key == "" {
			continue
		}
		// แสดงชื่อตำแหน่งแบบสั้นที่สุดที่พบ (ตัดชื่อหน่วยงานและบทบาทท้ายออกแล้ว)
		title, _ := SplitExOfficioPosition(row.Position)
		title = strings.TrimSpace(positionSpacing.ReplaceAllString(organisationWords.ReplaceAllString(title, ""), " "))
		if current, ok := titles[key]; !ok || len([]rune(title)) < len([]rune(current)) {
			titles[key] = title
		}
		if documents[key] == nil {
			documents[key] = map[uint]bool{}
		}
		documents[key][row.DocumentID] = true
	}
	vacant := make([]VacantPosition, 0, len(titles))
	for key, title := range titles {
		vacant = append(vacant, VacantPosition{PositionTitle: title, Documents: len(documents[key])})
	}
	sort.Slice(vacant, func(i, j int) bool {
		if vacant[i].Documents != vacant[j].Documents {
			return vacant[i].Documents > vacant[j].Documents
		}
		return vacant[i].PositionTitle < vacant[j].PositionTitle
	})
	return vacant, nil
}

func ListVacantPositions(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		vacant, err := VacantPositions(db)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดตำแหน่งที่ยังไม่มีผู้ดำรงได้"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": vacant})
	}
}

// readPositionHolderInput ตรวจชื่อตำแหน่งและวันที่เริ่มดำรงตำแหน่งที่ผู้ใช้กรอก คืนข้อความ error ภาษาไทยถ้าใช้ไม่ได้
func readPositionHolderInput(title, startsOn string) (string, *time.Time, string) {
	title, _ = SplitExOfficioPosition(title)
	if PositionKey(title) == "" {
		return "", nil, "กรุณาระบุตำแหน่งบริหาร"
	}
	if CommitteeRoleOnly(title) {
		return "", nil, "ตำแหน่งนี้เป็นบทบาทในคณะกรรมการ ระบบดึงคนตามตำแหน่งไม่ได้ ให้เลือกคนในหน้าตรวจเอกสาร"
	}
	since, ok := thaipkg.NormalizeThaiDate(startsOn)
	if !ok {
		return "", nil, "อ่านวันที่เริ่มดำรงตำแหน่งไม่ได้ ลองพิมพ์แบบ 1 ต.ค. 2568"
	}
	return textutilpkg.TruncateRunes(title, 255), since, ""
}

type DirectoryPersonPositionInput struct {
	PositionTitle string `json:"positionTitle"`
	StartsOn      string `json:"startsOn"`
	EndsOn        string `json:"endsOn"`
}

func ReadPositionPeriodInput(input DirectoryPersonPositionInput) (string, *time.Time, *time.Time, string) {
	title, startsOn, problem := readPositionHolderInput(input.PositionTitle, input.StartsOn)
	if problem != "" {
		return "", nil, nil, problem
	}
	if strings.TrimSpace(input.EndsOn) == "" {
		return title, startsOn, nil, ""
	}
	endsOn, valid := thaipkg.NormalizeThaiDate(input.EndsOn)
	if !valid || endsOn == nil {
		return "", nil, nil, "อ่านวันที่สิ้นสุดไม่ได้ ลองเลือกวันที่จากปฏิทิน"
	}
	if endsOn.Before(*startsOn) {
		return "", nil, nil, "วันที่สิ้นสุดต้องไม่อยู่ก่อนวันที่เริ่มดำรงตำแหน่ง"
	}
	return title, startsOn, endsOn, ""
}

func PersistManualPositionPeriod(tx *gorm.DB, personID uint, title string, startsOn, endsOn *time.Time, changedBy string, changedAt time.Time) (PositionHolder, error) {
	var existing []PositionHolder
	if err := tx.Where("position_key = ? AND source = ?", PositionKey(title), PositionSourceManual).Find(&existing).Error; err != nil {
		return PositionHolder{}, err
	}
	changesByPerson := map[uint][]DirectoryPersonChange{}
	for index := range existing {
		previous := &existing[index]
		if previous.StartsOn == nil {
			continue
		}
		if previous.EndsOn == nil && previous.StartsOn.Before(*startsOn) {
			oldValue := positionTimelineValue(*previous)
			lastDay := startsOn.AddDate(0, 0, -1)
			if err := tx.Model(&PositionHolder{}).Where("id = ?", previous.ID).Update("ends_on", lastDay).Error; err != nil {
				return PositionHolder{}, err
			}
			previous.EndsOn = &lastDay
			changesByPerson[previous.DirectoryPersonID] = append(changesByPerson[previous.DirectoryPersonID], DirectoryPersonChange{Field: "positionTimeline", OldValue: oldValue, NewValue: positionTimelineValue(*previous)})
		}
		if positionPeriodsOverlap(startsOn, endsOn, previous.StartsOn, previous.EndsOn) {
			return PositionHolder{}, ErrPositionPeriodOverlap
		}
	}

	created := PositionHolder{
		PositionKey: PositionKey(title), PositionTitle: title, DirectoryPersonID: personID,
		StartsOn: startsOn, EndsOn: endsOn, Source: PositionSourceManual, CreatedBy: changedBy,
	}
	if err := tx.Create(&created).Error; err != nil {
		return PositionHolder{}, err
	}
	changesByPerson[personID] = append(changesByPerson[personID], DirectoryPersonChange{Field: "positionTimeline", OldValue: "", NewValue: positionTimelineValue(created)})
	for changedPersonID, changes := range changesByPerson {
		if err := recordDirectoryPersonRevision(tx, changedPersonID, changes, changedBy, changedAt); err != nil {
			return PositionHolder{}, err
		}
	}
	return created, nil
}

// assignPositionHolder บันทึกผู้ดำรงตำแหน่ง ถ้าตำแหน่งเดียวกันเริ่มวันเดียวกันเคยบันทึกคนอื่นไว้ ถือว่าแก้ไขรายการเดิม
func AssignPositionHolder(tx *gorm.DB, title string, personID uint, startsOn *time.Time, source, createdBy string) error {
	if source == PositionSourceManual && startsOn != nil {
		var previous []PositionHolder
		if err := tx.Where("position_key = ? AND source = ? AND starts_on < ? AND ends_on IS NULL", PositionKey(title), PositionSourceManual, startsOn.Format("2006-01-02")).Find(&previous).Error; err != nil {
			return err
		}
		lastDay := startsOn.AddDate(0, 0, -1)
		for _, holder := range previous {
			if err := tx.Model(&PositionHolder{}).Where("id = ?", holder.ID).Update("ends_on", lastDay).Error; err != nil {
				return err
			}
		}
	}
	replaced := tx.Where("position_key = ? AND source <> ?", PositionKey(title), PositionSourceSync)
	if startsOn == nil {
		replaced = replaced.Where("starts_on IS NULL")
	} else {
		replaced = replaced.Where("starts_on = ?", startsOn.Format("2006-01-02"))
	}
	if err := replaced.Where("directory_person_id <> ?", personID).Delete(&PositionHolder{}).Error; err != nil {
		return err
	}
	return rememberPositionHolder(tx, title, personID, startsOn, source, createdBy)
}

// linkPendingByPosition ผูกแถวโดยตำแหน่งในเอกสารที่รอยืนยัน แล้วคืนจำนวนแถวที่เพิ่งผูกกับคนนี้
func LinkPendingByPosition(db *gorm.DB, personID uint) (int, error) {
	count := func() (int64, error) {
		var total int64
		err := db.Table("appointments AS a").Joins("JOIN documents AS d ON d.id = a.document_id").
			Where("d.status NOT IN ?", []string{"CONFIRMED", modelpkg.DocumentCancelled}).
			Where("a.directory_user_id = ? AND a.name_match_method = ?", personID, MatchMethodPosition).
			Count(&total).Error
		return total, err
	}
	before, err := count()
	if err != nil {
		return 0, err
	}
	if err := RefreshPendingMatches(db); err != nil {
		return 0, err
	}
	after, err := count()
	return int(after - before), err
}

func SetPositionHolder(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var payload struct {
			PositionTitle   string `json:"positionTitle"`
			DirectoryUserID uint   `json:"directoryUserId"`
			StartsOn        string `json:"startsOn"`
		}
		if err := c.ShouldBindJSON(&payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "รูปแบบข้อมูลไม่ถูกต้อง"})
			return
		}
		title, startsOn, problem := readPositionHolderInput(payload.PositionTitle, payload.StartsOn)
		if problem != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": problem})
			return
		}
		var person modelpkg.DirectoryPerson
		if err := db.First(&person, payload.DirectoryUserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบบุคคลนี้ในระบบ"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถตรวจสอบบุคคลได้"})
			return
		}
		createdBy := authpkg.CurrentUserID(c)
		if err := AssignPositionHolder(db, title, person.ID, startsOn, PositionSourceManual, createdBy); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถบันทึกผู้ดำรงตำแหน่งได้"})
			return
		}
		linked, err := LinkPendingByPosition(db, person.ID)
		if err != nil {
			linked = 0
		}
		_ = db.Create(&modelpkg.AuditLog{UserID: createdBy, Action: "POSITION_HOLDER_SET", Details: title + ": " + strings.TrimSpace(person.Prefix+" "+person.FirstName+" "+person.LastName)}).Error
		c.JSON(http.StatusCreated, gin.H{"data": gin.H{"positionTitle": title, "directoryUserId": person.ID, "startsOn": startsOn}, "linked": linked})
	}
}

func ListDirectoryPersonPositions(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		personID, ok := parseDirectoryPersonID(c.Param("id"))
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "รหัสบุคคลไม่ถูกต้อง"})
			return
		}
		var person modelpkg.DirectoryPerson
		if err := db.Select("id").First(&person, personID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบบุคคลนี้ในระบบ"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถตรวจสอบข้อมูลอาจารย์ได้"})
			return
		}
		var positions []PositionHolder
		if err := db.Where("directory_person_id = ?", personID).Order("starts_on DESC").Order("id DESC").Find(&positions).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดประวัติตำแหน่งได้"})
			return
		}
		if positions == nil {
			positions = []PositionHolder{}
		}
		c.JSON(http.StatusOK, gin.H{"data": positions})
	}
}

var ErrPositionPeriodOverlap = errors.New("ช่วงเวลาดำรงตำแหน่งทับซ้อนกับรายการที่มีอยู่")

func AddDirectoryPersonPosition(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		personID, ok := parseDirectoryPersonID(c.Param("id"))
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "รหัสบุคคลไม่ถูกต้อง"})
			return
		}
		var payload DirectoryPersonPositionInput
		if err := c.ShouldBindJSON(&payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "รูปแบบข้อมูลไม่ถูกต้อง"})
			return
		}
		title, startsOn, endsOn, problem := ReadPositionPeriodInput(payload)
		if problem != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": problem})
			return
		}

		var person modelpkg.DirectoryPerson
		if err := db.First(&person, personID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบบุคคลนี้ในระบบ"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถตรวจสอบบุคคลได้"})
			return
		}

		changedBy := authpkg.CurrentUserID(c)
		changedAt := time.Now()
		var created PositionHolder
		err := db.Transaction(func(tx *gorm.DB) error {
			var err error
			created, err = PersistManualPositionPeriod(tx, personID, title, startsOn, endsOn, changedBy, changedAt)
			if err != nil {
				return err
			}
			period := startsOn.Format("2006-01-02") + "–"
			if endsOn == nil {
				period += "ปัจจุบัน"
			} else {
				period += endsOn.Format("2006-01-02")
			}
			name := strings.TrimSpace(strings.Join([]string{person.Prefix, person.FirstName, person.LastName}, " "))
			return tx.Create(&modelpkg.AuditLog{UserID: changedBy, Action: "DIRECTORY_POSITION_ADDED", Details: "personId=" + strconv.FormatUint(uint64(personID), 10) + " title=" + title + " period=" + period + " name=" + name}).Error
		})
		if errors.Is(err, ErrPositionPeriodOverlap) {
			c.JSON(http.StatusConflict, gin.H{"error": "ช่วงเวลานี้ทับซ้อนกับตำแหน่งที่บันทึกไว้แล้ว กรุณาตรวจสอบวันที่เดิม"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถบันทึกประวัติตำแหน่งได้"})
			return
		}
		linked, _ := LinkPendingByPosition(db, personID)
		c.JSON(http.StatusCreated, gin.H{"data": created, "linked": linked})
	}
}

func positionPeriodsOverlap(start, end, otherStart, otherEnd *time.Time) bool {
	if start == nil || otherStart == nil {
		return false
	}
	if end != nil && end.Before(*otherStart) {
		return false
	}
	if otherEnd != nil && start.After(*otherEnd) {
		return false
	}
	return true
}

func positionTimelineValue(position PositionHolder) string {
	period := "ไม่ระบุวันเริ่ม"
	if position.StartsOn != nil {
		period = position.StartsOn.Format("2006-01-02")
	}
	period += "–"
	if position.EndsOn == nil {
		period += "ปัจจุบัน"
	} else {
		period += position.EndsOn.Format("2006-01-02")
	}
	return position.PositionTitle + " · " + period
}
