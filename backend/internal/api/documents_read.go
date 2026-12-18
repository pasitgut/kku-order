package api

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	configpkg "document-command-center/backend/internal/config"
	documentpkg "document-command-center/backend/internal/document"
	httpxpkg "document-command-center/backend/internal/httpx"
	modelpkg "document-command-center/backend/internal/model"
	textutilpkg "document-command-center/backend/internal/textutil"
	thaipkg "document-command-center/backend/internal/thai"
)

const errPageNotInDocument = "ไม่พบหน้านี้ในเอกสาร"

// rejectEmptyUpload ตอบ 400 ถ้าไฟล์ว่าง ไฟล์ 0 byte ไม่มีอะไรให้อ่าน
func rejectEmptyUpload(c *gin.Context, size int64) bool {
	if size > 0 {
		return false
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": "ไฟล์ว่างเปล่า กรุณาเลือกไฟล์ที่มีเนื้อหา"})
	return true
}

// awaitingConfirmationStatus คือกลุ่ม "รอยืนยัน" ที่ใช้กรองรายการเอกสาร ตรงกับตัวเลข review + needsReview ในภาพรวม
const AwaitingConfirmationStatus = "AWAITING_CONFIRMATION"

// MarkFailed ตั้งสถานะเป็น NEEDS_REVIEW และ processing_stage = FAILED ไม่มีสถานะ FAILED จริง
// เอกสารที่ OCR ล้มเหลวและยังไม่มีใครพิมพ์ข้อมูลเองนับเป็น "ประมวลผลไม่สำเร็จ" แยกจาก "รอยืนยัน"
const failedScanCondition = "processing_stage = 'FAILED' AND content_state = 'UNSAVED'"

// failedScan เลือกเฉพาะเอกสารที่ OCR ล้มเหลวและยังไม่มีใครพิมพ์ข้อมูลเอง
func failedScan(db *gorm.DB) *gorm.DB {
	return db.Where(failedScanCondition)
}

// notFailedScan ตัดเอกสารที่ OCR ล้มเหลวและยังไม่มีใครพิมพ์ข้อมูลเองออก
// ภาพรวมและรายการ "รอยืนยัน" ในหน้าแรกใช้ตัวกรองเดียวกันนี้ ตัวเลขกับรายการจึงตรงกันเสมอ
func notFailedScan(db *gorm.DB) *gorm.DB {
	return db.Where("NOT (" + failedScanCondition + ")")
}

func DashboardHandler(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var total, processing, review, confirmed, needsReview, returned, failed, expiring int64
		if err := db.Model(&modelpkg.Document{}).Count(&total).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดภาพรวมระบบได้"})
			return
		}
		if err := db.Model(&modelpkg.Document{}).Where("status = ?", "PROCESSING").Count(&processing).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดภาพรวมระบบได้"})
			return
		}
		// เอกสารที่ OCR ล้มเหลวไม่นับใน review/needsReview แต่นับใน failed ส่วนที่ส่งกลับไปตรวจสอบนับอยู่ใน returned อย่างเดียว
		_ = db.Model(&modelpkg.Document{}).Where("status = ?", "REVIEW").Scopes(notFailedScan).Count(&review).Error
		_ = db.Model(&modelpkg.Document{}).Where("status = ?", "CONFIRMED").Count(&confirmed).Error
		_ = db.Model(&modelpkg.Document{}).Where("status = ?", "NEEDS_REVIEW").Scopes(notFailedScan).Count(&needsReview).Error
		_ = db.Model(&modelpkg.Document{}).Where("status = ?", documentpkg.DocumentReturned).Count(&returned).Error
		_ = db.Model(&modelpkg.Document{}).Where("status IN ?", []string{"REVIEW", "NEEDS_REVIEW"}).Scopes(failedScan).Count(&failed).Error
		_ = db.Model(&modelpkg.Document{}).Where("status NOT IN ?", []string{modelpkg.DocumentCancelled, documentpkg.DocumentReturned}).Where("expiry_date IS NOT NULL AND expiry_date BETWEEN CURRENT_TIMESTAMP AND DATE_ADD(CURRENT_TIMESTAMP, INTERVAL 3 MONTH)").Count(&expiring).Error
		c.JSON(http.StatusOK, gin.H{"data": gin.H{
			"total": total, "processing": processing, "review": review, "confirmed": confirmed,
			"needsReview": needsReview, "returned": returned, "failed": failed, "expiring": expiring,
		}})
	}
}

func SearchDocuments(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		query := applyDocumentFilters(documentQuery(db, c.Query("q"), c.Query("status")), c)
		var documents []modelpkg.Document
		if err := query.Preload("Fields").Preload("Appointments").Order("created_at DESC").Limit(parseLimit(c)).Offset(parseOffset(c)).Find(&documents).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถค้นหาข้อมูลได้"})
			return
		}
		documentpkg.HydrateUnsavedDocuments(documents)
		c.JSON(http.StatusOK, gin.H{"data": documents})
	}
}

func DocumentFile(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		var document modelpkg.Document
		if err := db.Select("id", "storage_path", "original_filename", "mime_type").First(&document, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเอกสาร"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดไฟล์เอกสารได้"})
			return
		}
		if _, err := os.Stat(document.StoragePath); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบไฟล์ต้นฉบับ"})
			return
		}
		c.Header("Content-Disposition", `inline; filename="`+strings.ReplaceAll(document.OriginalFilename, `"`, "")+`"`)
		if document.MimeType != "" {
			c.Header("Content-Type", document.MimeType)
		}
		c.File(document.StoragePath)
	}
}

func DocumentPageImage(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		pageNo, err := strconv.Atoi(c.Param("page"))
		if err != nil || pageNo < 1 || pageNo > 100 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "หมายเลขหน้าไม่ถูกต้อง"})
			return
		}
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		var document modelpkg.Document
		if err := db.Select("id", "storage_path", "source_type", "page_count").First(&document, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเอกสาร"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดเอกสารได้"})
			return
		}
		if !strings.EqualFold(document.SourceType, "pdf") {
			c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": "เอกสารนี้ไม่มีหน้า PDF สำหรับแสดงผล"})
			return
		}
		if document.PageCount > 0 && pageNo > document.PageCount {
			c.JSON(http.StatusNotFound, gin.H{"error": errPageNotInDocument})
			return
		}
		if _, err := os.Stat(document.StoragePath); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบไฟล์ต้นฉบับ"})
			return
		}

		tempDir, err := os.MkdirTemp("", "docflow-page-")
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถเตรียมพื้นที่แสดงเอกสารได้"})
			return
		}
		defer os.RemoveAll(tempDir)
		outputBase := filepath.Join(tempDir, "page")
		args := []string{"-png", "-r", configpkg.GetenvInt("OCR_DPI", 200), "-f", strconv.Itoa(pageNo), "-l", strconv.Itoa(pageNo), "-singlefile", document.StoragePath, outputBase}
		if output, err := exec.CommandContext(c.Request.Context(), configpkg.Getenv("PDFTOPPM_BIN", "pdftoppm"), args...).CombinedOutput(); err != nil {
			// page_count ยังเป็น 0 ได้ถ้าเอกสารยังไม่เคยประมวลผล จึงดูข้อความของ pdftoppm ด้วย
			if strings.Contains(string(output), "Wrong page range") {
				c.JSON(http.StatusNotFound, gin.H{"error": errPageNotInDocument})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถ render หน้าเอกสารได้", "details": strings.TrimSpace(string(output))})
			return
		}
		imagePath := outputBase + ".png"
		if _, err := os.Stat(imagePath); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่พบภาพหน้าที่ render แล้ว"})
			return
		}
		c.Header("Cache-Control", "private, max-age=300")
		c.Header("Content-Type", "image/png")
		c.File(imagePath)
	}
}

func documentQuery(db *gorm.DB, rawQuery, rawStatus string) *gorm.DB {
	query := db.Model(&modelpkg.Document{})
	if q := strings.TrimSpace(rawQuery); q != "" {
		like := "%" + q + "%"
		ids, err := documentpkg.SearchOCRFiles(db, q)
		if err != nil {
			query.AddError(err)
			return query
		}
		query = query.Where("title LIKE ? OR order_no LIKE ? OR order_type LIKE ? OR committee LIKE ? OR signer_name LIKE ? OR responsibilities LIKE ? OR additional_refs LIKE ? OR id IN ? OR id IN (?)", like, like, like, like, like, like, like, ids, db.Model(&modelpkg.Appointment{}).Select("document_id").Where("full_name LIKE ? OR position LIKE ? OR committee_role LIKE ? OR responsibilities LIKE ? OR extra_duties LIKE ?", like, like, like, like, like))
	}
	if status := strings.TrimSpace(rawStatus); status == AwaitingConfirmationStatus {
		// กลุ่ม "รอยืนยัน" แบบเดียวกับตัวเลขในภาพรวม ไม่รวมเอกสารที่ OCR ล้มเหลวและยังไม่มีใครพิมพ์ข้อมูล
		query = query.Where("status IN ?", []string{"REVIEW", "NEEDS_REVIEW"}).Scopes(notFailedScan)
	} else if status != "" && status != "ALL" {
		// รับได้หลายสถานะคั่นด้วยจุลภาค เช่น "REVIEW,NEEDS_REVIEW"
		query = query.Where("status IN ?", strings.Split(status, ","))
	}
	return query
}

func applyDocumentFilters(query *gorm.DB, c *gin.Context) *gorm.DB {
	var unsaved []modelpkg.Document
	if c.Query("orderType") != "" || c.Query("position") != "" || c.Query("dateFrom") != "" || c.Query("dateTo") != "" {
		db := query.Session(&gorm.Session{NewDB: true})
		if err := db.Where("content_state = ? AND extraction_json_path <> ?", "UNSAVED", "").Find(&unsaved).Error; err != nil {
			query.AddError(err)
			return query
		}
		documentpkg.HydrateUnsavedDocuments(unsaved)
	}
	if orderType := strings.TrimSpace(c.Query("orderType")); orderType != "" {
		ids := []uint{}
		for _, doc := range unsaved {
			if strings.EqualFold(doc.OrderType, orderType) {
				ids = append(ids, doc.ID)
			}
		}
		query = query.Where("order_type = ? OR id IN ?", orderType, ids)
	}
	if position := strings.TrimSpace(c.Query("position")); position != "" {
		like := "%" + position + "%"
		appointmentQuery := query.Session(&gorm.Session{NewDB: true}).Model(&modelpkg.Appointment{}).Select("document_id").Where("position LIKE ? OR committee_role LIKE ?", like, like)
		ids := []uint{}
		for _, doc := range unsaved {
			for _, appointment := range doc.Appointments {
				if strings.Contains(strings.ToLower(appointment.Position+" "+appointment.CommitteeRole), strings.ToLower(position)) {
					ids = append(ids, doc.ID)
					break
				}
			}
		}
		query = query.Where("id IN (?) OR id IN ?", appointmentQuery, ids)
	}
	if raw := strings.TrimSpace(c.Query("dateFrom")); raw != "" {
		if parsed, err := httpxpkg.ParseDateInput(raw); err == nil && parsed != nil {
			ids := []uint{}
			for _, doc := range unsaved {
				if doc.IssuedDate != nil && !doc.IssuedDate.Before(*parsed) {
					ids = append(ids, doc.ID)
				}
			}
			query = query.Where("issued_date >= ? OR id IN ?", *parsed, ids)
		}
	}
	if raw := strings.TrimSpace(c.Query("dateTo")); raw != "" {
		if parsed, err := httpxpkg.ParseDateInput(raw); err == nil && parsed != nil {
			end := parsed.AddDate(0, 0, 1)
			ids := []uint{}
			for _, doc := range unsaved {
				if doc.IssuedDate != nil && doc.IssuedDate.Before(end) {
					ids = append(ids, doc.ID)
				}
			}
			query = query.Where("issued_date < ? OR id IN ?", end, ids)
		}
	}
	return query
}

func parseLimit(c *gin.Context) int {
	value, _ := strconv.Atoi(c.DefaultQuery("limit", "25"))
	if value < 1 {
		return 25
	}
	if value > 100 {
		return 100
	}
	return value
}

func parsePage(c *gin.Context) int {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		return 1
	}
	return page
}

func parseOffset(c *gin.Context) int {
	return (parsePage(c) - 1) * parseLimit(c)
}

var documentColumnLimits = map[string]int{
	"issuing_unit":    documentpkg.ColLimitDocumentIssuingUnit,
	"order_type":      documentpkg.ColLimitDocumentOrderType,
	"order_no":        documentpkg.ColLimitDocumentOrderNo,
	"title":           documentpkg.ColLimitDocumentTitle,
	"committee":       documentpkg.ColLimitDocumentCommittee,
	"signer_name":     documentpkg.ColLimitDocumentSignerName,
	"signer_position": documentpkg.ColLimitDocumentSignerPosition,
}

// trimToColumn ตัดข้อความให้พอดีคอลัมน์ ข้อความยาวเกินจึงไม่ทำให้บันทึกทั้งหน้าล้ม
func trimToColumn(column, value string) string {
	if limit, ok := documentColumnLimits[column]; ok {
		return textutilpkg.TruncateRunes(value, limit)
	}
	return value
}

// parseOrderYearBE รับ "2569", "๒๕๖๙", "พ.ศ. 2569" หรือปี ค.ศ. แล้วคืนปี พ.ศ.
var fourDigitPattern = regexp.MustCompile(`\d{4}`)

func parseOrderYearBE(value string) int {
	digits := fourDigitPattern.FindString(thaipkg.ReplaceThaiDigits(value))
	year, _ := strconv.Atoi(digits)
	if year > 0 && year < 2400 {
		year += 543
	}
	return year
}
