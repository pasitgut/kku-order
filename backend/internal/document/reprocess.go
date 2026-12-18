package document

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	authpkg "document-command-center/backend/internal/auth"
	httpxpkg "document-command-center/backend/internal/httpx"
	modelpkg "document-command-center/backend/internal/model"
)

var (
	ErrDocumentNotFound = errors.New("document not found")
	ErrDocumentBusy     = errors.New("document is being processed")
)

// rescanBusyStages are the stages in which a worker already owns the document;
// a second enqueue there would process the file twice.
var rescanBusyStages = []string{"QUEUED", "EXTRACTING", "PREPARING"}

type reprocessStore interface {
	RequestReprocess(id uint, actor string, now time.Time) error
}

type GormReprocessStore struct {
	DB *gorm.DB
}

// RequestReprocess ประมวลผลไฟล์เดิมใหม่ได้ทุกสถานะ ยกเว้นยกเลิกแล้วและกำลังประมวลผลอยู่
// เอกสารที่ยืนยันแล้วจะออกจากสถานะยืนยัน (PROCESSING แล้วกลับมารอตรวจ) จึงไม่อยู่ในรายงานจนกว่าจะยืนยันใหม่
// แต่ confirmed_by/confirmed_at เดิมยังเก็บไว้ จะถูกล้างเมื่อผู้ใช้เลือกนำผลสแกนใหม่มาบันทึก (ต่างจากอัปโหลดทับที่ล้างทันที)
func (s GormReprocessStore) RequestReprocess(id uint, actor string, now time.Time) error {
	return s.DB.Transaction(func(tx *gorm.DB) error {
		// The row lock also rejects cancelled documents without a race.
		if err := LockEditableDocument(tx, id); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDocumentNotFound
			}
			return err
		}
		var doc modelpkg.Document
		if err := tx.Select("id", "processing_stage").First(&doc, id).Error; err != nil {
			return err
		}
		action := "DOCUMENT_RESCAN_REQUESTED"
		if doc.ProcessingStage == "FAILED" || doc.ProcessingStage == "RETRY_WAIT" {
			action = "DOCUMENT_REPROCESS_REQUESTED"
		}
		// One conditional UPDATE is the gate: a second click finds the stage already QUEUED and changes nothing.
		result := tx.Model(&modelpkg.Document{}).
			Where("id = ? AND status <> ? AND processing_stage NOT IN ?", id, modelpkg.DocumentCancelled, rescanBusyStages).
			Updates(RescanResetUpdates())
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrDocumentBusy
		}
		docID := id
		return tx.Create(&modelpkg.AuditLog{DocumentID: &docID, UserID: actor, Action: action, CreatedAt: now}).Error
	})
}

// rescanResetUpdates คืนค่าที่ทำให้เอกสารกลับเข้าคิวเพื่อสแกนไฟล์เดิมใหม่
// สถานะ PROCESSING ระงับการยืนยัน แต่เก็บข้อมูลเดิมไว้จนกว่าผู้ใช้จะเลือกผลใหม่
func RescanResetUpdates() map[string]any {
	updates := map[string]any{
		"status":                "PROCESSING",
		"processing_stage":      "QUEUED",
		"ocr_error":             "",
		"processing_started_at": nil,
	}
	for key, value := range RetryResetUpdates() {
		updates[key] = value
	}
	return updates
}

func ReprocessDocumentHandler(store reprocessStore, enqueue func(uint)) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		if err := store.RequestReprocess(id, authpkg.CurrentUserID(c), time.Now()); err != nil {
			switch {
			case errors.Is(err, ErrDocumentNotFound):
				c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเอกสาร"})
			case errors.Is(err, ErrDocumentCancelled):
				c.JSON(http.StatusConflict, gin.H{"error": "เอกสารถูกยกเลิกแล้ว ไม่สามารถประมวลผลใหม่ได้", "status": modelpkg.DocumentCancelled})
			case errors.Is(err, ErrDocumentBusy):
				c.JSON(http.StatusConflict, gin.H{"error": "เอกสารกำลังประมวลผลอยู่ กรุณารอให้เสร็จก่อนสแกนใหม่"})
			default:
				c.JSON(http.StatusInternalServerError, gin.H{"error": "ประมวลผลใหม่ไม่สำเร็จ"})
			}
			return
		}
		enqueue(id)
		c.JSON(http.StatusAccepted, gin.H{"id": id, "processingStage": "QUEUED"})
	}
}
