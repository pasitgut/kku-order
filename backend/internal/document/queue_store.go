package document

import (
	auditpkg "document-command-center/backend/internal/audit"
	directorypkg "document-command-center/backend/internal/directory"
	extractionpkg "document-command-center/backend/internal/extraction"
	modelpkg "document-command-center/backend/internal/model"

	// Claim เปลี่ยนเป็น EXTRACTING แบบมีเงื่อนไข ถ้าไม่มีแถวตรงเงื่อนไขคืน ok=false (กันการส่งซ้ำ)
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"gorm.io/gorm"

	settingspkg "document-command-center/backend/internal/settings"
)

type GormExtractionJobs struct {
	DB       *gorm.DB
	Logger   *log.Logger
	Settings settingspkg.SettingsStore
	timeout  time.Duration
}

func (g GormExtractionJobs) Claim(id uint, now time.Time) (modelpkg.Document, bool, error) {
	res := g.DB.Model(&modelpkg.Document{}).
		Where("id = ? AND processing_stage IN ? AND status <> ?", id, []string{"QUEUED", "RETRY_WAIT"}, modelpkg.DocumentCancelled).
		Updates(map[string]any{
			"processing_stage":      "EXTRACTING",
			"status":                "PROCESSING",
			"extraction_attempts":   gorm.Expr("extraction_attempts + 1"),
			"processing_started_at": now,
			"next_attempt_at":       nil,
		})
	if res.Error != nil {
		return modelpkg.Document{}, false, res.Error
	}
	if res.RowsAffected == 0 {
		return modelpkg.Document{}, false, nil
	}
	var doc modelpkg.Document
	if err := g.DB.First(&doc, id).Error; err != nil {
		return modelpkg.Document{}, false, err
	}
	return doc, true, nil
}

// errStaleJob หมายถึงไฟล์ของเอกสารถูกเปลี่ยนหลังงานนี้ถูก claim ผลของงานนี้เป็นของไฟล์เก่า
var errStaleJob = errors.New("document file was replaced after the job was claimed")

// lockClaimedDocument ล็อกแถวแล้วตรวจว่ายังเป็นไฟล์เดียวกับตอน claim (storage_path และ file_hash)
// คืน errDocumentCancelled ถ้าเอกสารถูกยกเลิก และ errStaleJob ถ้าไฟล์ถูกอัปโหลดทับระหว่างทาง
func (g GormExtractionJobs) lockClaimedDocument(tx *gorm.DB, claimed *modelpkg.Document, action string) (modelpkg.Document, error) {
	var current modelpkg.Document
	if err := LockEditableDocument(tx, claimed.ID); err != nil {
		return current, err
	}
	if err := tx.First(&current, claimed.ID).Error; err != nil {
		return current, err
	}
	if current.StoragePath != claimed.StoragePath || current.FileHash != claimed.FileHash {
		if g.Logger != nil {
			g.Logger.Printf("discard stale %s for document %d: file was replaced while it was processed", action, claimed.ID)
		}
		return current, errStaleJob
	}
	return current, nil
}

// ignoreDroppedJob: เอกสารที่ถูกยกเลิกหรือถูกเปลี่ยนไฟล์ไม่ใช่ความผิดพลาดของงาน ทิ้งผลไปเงียบๆ
func ignoreDroppedJob(err error) error {
	if errors.Is(err, ErrDocumentCancelled) || errors.Is(err, errStaleJob) {
		return nil
	}
	return err
}

// MarkRetry ตาม spec: RETRY_WAIT, next_attempt_at, extraction_last_status, ocr_error
// ทำเฉพาะเมื่อเอกสารยังเป็นไฟล์เดียวกับตอน claim ไม่งั้นงานของไฟล์ใหม่จะถูกเลื่อนออกไป
func (g GormExtractionJobs) MarkRetry(doc *modelpkg.Document, plan FailurePlan) error {
	return ignoreDroppedJob(g.DB.Transaction(func(tx *gorm.DB) error {
		if _, err := g.lockClaimedDocument(tx, doc, "retry"); err != nil {
			return err
		}
		return tx.Model(&modelpkg.Document{}).Where("id = ?", doc.ID).Updates(map[string]any{
			"status":                 "PROCESSING",
			"processing_stage":       "RETRY_WAIT",
			"next_attempt_at":        plan.NextAttempt,
			"extraction_last_status": plan.LastStatus,
			"ocr_error":              plan.Failure.Message,
		}).Error
	}))
}

// MarkFailed ตั้ง NEEDS_REVIEW/FAILED และเขียน AuditLog ในทรานแซกชันเดียว
// ทำเฉพาะเมื่อเอกสารยังเป็นไฟล์เดียวกับตอน claim ไม่งั้น Claim จะไม่หยิบงานของไฟล์ใหม่อีก
func (g GormExtractionJobs) MarkFailed(doc *modelpkg.Document, failure extractionpkg.ExtractError, started time.Time) error {
	finished := time.Now()
	docID := doc.ID
	detail, _ := json.Marshal(failure)
	return ignoreDroppedJob(g.DB.Transaction(func(tx *gorm.DB) error {
		if _, err := g.lockClaimedDocument(tx, doc, "failure"); err != nil {
			return err
		}
		if err := tx.Model(&modelpkg.Document{}).Where("id = ?", docID).Updates(map[string]any{
			"status":                 "NEEDS_REVIEW",
			"processing_stage":       "FAILED",
			"next_attempt_at":        nil,
			"extraction_last_status": failure.Status,
			"ocr_error":              failure.Message,
			"processing_finished_at": finished,
			"processing_duration_ms": finished.Sub(started).Milliseconds(),
		}).Error; err != nil {
			return err
		}
		return tx.Create(&modelpkg.AuditLog{DocumentID: &docID, UserID: auditpkg.AuditSystemUser("document-queue"), Action: "DOCUMENT_EXTRACTION_FAILED", Details: string(detail), CreatedAt: finished}).Error
	}))
}

// SaveExtraction เขียนผลตาม extractionRecords ในทรานแซกชันเดียว แล้วล้าง retry state
// ผล OCR เก็บในไฟล์ JSON ส่วนข้อมูลสกัดยังบันทึกลง DB ตาม workflow เดิม
func (g GormExtractionJobs) SaveExtraction(doc *modelpkg.Document, result extractionpkg.ExtractionResult, started time.Time) error {
	threshold := settingspkg.LoadOCRSettingsOrDefault(g.Settings).ReviewThreshold
	rec := BuildExtractionRecords(result, threshold)
	matchRecordAppointments(g.DB, rec.Appointments)
	if holders, err := directorypkg.LoadPositionHolders(g.DB); err == nil {
		var issued *time.Time
		if value, ok := rec.Updates["issued_date"].(time.Time); ok {
			issued = &value
		}
		directorypkg.LinkByPosition(rec.Appointments, holders, issued)
	}
	status, stage := ExtractionStatus(rec, threshold)
	docID := doc.ID

	err := g.DB.Transaction(func(tx *gorm.DB) error {
		// ไฟล์ถูกอัปโหลดทับหลังงานนี้เริ่ม ผลนี้เป็นของไฟล์เก่า ทิ้งไปแล้วปล่อยให้งานของไฟล์ใหม่บันทึกเอง
		current, err := g.lockClaimedDocument(tx, doc, "extraction")
		if err != nil {
			return err
		}
		rec.Updates["status"] = status
		rec.Updates["processing_stage"] = stage
		rec.Updates["ocr_provider"] = result.Engine
		rec.Updates["ocr_error"] = ""
		rec.Updates["processing_finished_at"] = time.Now()
		rec.Updates["processing_duration_ms"] = time.Since(started).Milliseconds()
		for key, value := range RetryResetUpdates() {
			rec.Updates[key] = value
		}
		// หน้าที่ที่ผู้ตรวจเขียนเพิ่มไม่ได้มาจาก OCR สแกนใหม่แล้วต้องยังอยู่กับฝ่ายเดิม
		var previous []modelpkg.Appointment
		if err := tx.Select("department", "extra_duties").Where("document_id = ? AND COALESCE(extra_duties, '') <> ''", docID).Find(&previous).Error; err != nil {
			return err
		}
		CarryExtraDuties(previous, rec.Appointments)
		ocrText, ocrPages := ExtractionOCR(rec, docID)
		path, err := WriteExtractionFile(doc.StoragePath, ExtractionFile{
			DocumentID: docID, Result: result, Fields: rec.Fields,
			Appointments: rec.Appointments, References: rec.References, Updates: rec.Updates,
			OCRText: ocrText, OCRPages: ocrPages,
		})
		if err != nil {
			return err
		}
		updates := map[string]any{
			"status": status, "processing_stage": stage, "ocr_provider": result.Engine,
			"ocr_error": "", "processing_finished_at": rec.Updates["processing_finished_at"],
			"processing_duration_ms": rec.Updates["processing_duration_ms"],
		}
		for key, value := range RetryResetUpdates() {
			updates[key] = value
		}
		if current.ContentState == "UNSAVED" {
			updates["extraction_json_path"] = path
		} else {
			updates["pending_extraction_json_path"] = path
		}
		if err := tx.Model(&modelpkg.Document{}).Where("id = ?", docID).Updates(updates).Error; err != nil {
			return err
		}
		return tx.Create(&modelpkg.AuditLog{DocumentID: &docID, UserID: auditpkg.AuditSystemUser("document-queue"), Action: "DOCUMENT_PROCESSED", Details: fmt.Sprintf("engine=%s pages=%d fields=%d appointments=%d", result.Engine, len(rec.OCRPages), len(rec.Fields), len(rec.Appointments))}).Error
	})
	if err == nil {
		autoConfirmAfterExtraction(g.DB, docID, threshold)
	}
	return ignoreDroppedJob(err)
}

// SaveStructured บันทึกผล DOCX/XLSX/CSV ทางเดียวกับ PDF (engine = structured-import)
func (g GormExtractionJobs) SaveStructured(doc *modelpkg.Document, result WorkerResult, started time.Time) error {
	return g.SaveExtraction(doc, StructuredExtraction(result), started)
}

// matchRecordAppointments จับคู่ชื่อกับ directory ก่อนเขียน; โหลด directory ไม่ได้ก็ข้ามการจับคู่
func matchRecordAppointments(db *gorm.DB, appointments []modelpkg.Appointment) {
	users, aliases, err := directorypkg.LoadDirectory(db)
	if err != nil {
		return
	}
	directorypkg.MatchAppointments(appointments, users, aliases)
}

// DueForQueue ตามกฎ spec: ดึง EXTRACTING/PREPARING ที่ค้างกลับเป็น QUEUED แล้วคืน id ที่ถึงเวลา
func (g GormExtractionJobs) DueForQueue(now time.Time, startup bool) ([]uint, error) {
	cutoff := StaleBefore(now, g.timeout, startup)
	if err := g.DB.Model(&modelpkg.Document{}).
		Where("processing_stage IN ? AND processing_started_at < ?", []string{"EXTRACTING", "PREPARING"}, cutoff).
		Update("processing_stage", "QUEUED").Error; err != nil {
		return nil, err
	}
	var ids []uint
	queuedBefore := now.Add(-time.Minute)
	query := g.DB.Model(&modelpkg.Document{}).Select("id").Where(
		"(processing_stage = ? AND next_attempt_at <= ?) OR (processing_stage = ? AND (updated_at < ? OR ?))",
		"RETRY_WAIT", now, "QUEUED", queuedBefore, startup,
	)
	if err := query.Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}
