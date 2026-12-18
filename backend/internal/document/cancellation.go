package document

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	authpkg "document-command-center/backend/internal/auth"
	httpxpkg "document-command-center/backend/internal/httpx"
	modelpkg "document-command-center/backend/internal/model"

	// Every workflow writer takes the same row lock as cancellation so an in-flight
	// edit or OCR result cannot restore a cancelled document.
	"time"
	"unicode/utf8"
)

var ErrDocumentCancelled = errors.New("document is cancelled")

func LockEditableDocument(tx *gorm.DB, id uint) error {
	var document modelpkg.Document
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&document, id).Error; err != nil {
		return err
	}
	if document.Status == modelpkg.DocumentCancelled {
		return ErrDocumentCancelled
	}
	return nil
}

func WriteCancelledConflict(c *gin.Context, err error) bool {
	if !errors.Is(err, ErrDocumentCancelled) {
		return false
	}
	c.JSON(http.StatusConflict, gin.H{"error": "เอกสารถูกยกเลิกแล้ว ไม่สามารถแก้ไขหรือยืนยันได้", "status": modelpkg.DocumentCancelled})
	return true
}

func CancelDocument(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		var payload struct {
			Reason            string `json:"reason"`
			ReplacedByOrderNo string `json:"replacedByOrderNo"`
		}
		if err := c.ShouldBindJSON(&payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "กรุณาระบุเหตุผลที่ยกเลิกเอกสาร"})
			return
		}
		reason := strings.TrimSpace(payload.Reason)
		replacedBy := strings.TrimSpace(payload.ReplacedByOrderNo)
		// ถ้ามีคำสั่งใหม่มาแทน เลขที่คำสั่งนั้นก็คือเหตุผล รายงานจะเขียนว่า "ยกเลิก ใช้คำสั่ง … แทน"
		if reason == "" && replacedBy != "" {
			reason = "ใช้คำสั่งเลขที่ " + replacedBy + " แทน"
		}
		if reason == "" || utf8.RuneCountInString(reason) > 2000 || utf8.RuneCountInString(replacedBy) > 100 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "กรุณาระบุเหตุผลที่ยกเลิก 1–2,000 ตัวอักษร หรือเลขที่คำสั่งที่ใช้แทน"})
			return
		}
		actor := authpkg.CurrentUserID(c)
		err := db.Transaction(func(tx *gorm.DB) error {
			var document modelpkg.Document
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&document, id).Error; err != nil {
				return err
			}
			// Retried requests preserve the first reason, actor and timestamp.
			if document.Status == modelpkg.DocumentCancelled {
				return nil
			}
			now := time.Now()
			previousStatus := document.Status
			if err := tx.Model(&document).Updates(map[string]any{
				"status": modelpkg.DocumentCancelled, "cancellation_reason": reason, "replaced_by_order_no": replacedBy,
				"cancelled_by": actor, "cancelled_at": now,
			}).Error; err != nil {
				return err
			}
			if err := tx.Model(&modelpkg.ExpiryNotification{}).Where("document_id = ? AND status = ?", id, "PENDING").Update("status", modelpkg.DocumentCancelled).Error; err != nil {
				return err
			}
			for _, revision := range []modelpkg.DocumentRevision{
				{DocumentID: document.ID, FieldKey: "status", OldValue: previousStatus, NewValue: modelpkg.DocumentCancelled, ChangedBy: actor, ChangedAt: now},
				{DocumentID: document.ID, FieldKey: "cancellation_reason", NewValue: reason, ChangedBy: actor, ChangedAt: now},
			} {
				if err := tx.Create(&revision).Error; err != nil {
					return err
				}
			}
			return tx.Create(&modelpkg.AuditLog{DocumentID: &document.ID, UserID: actor, Action: "DOCUMENT_CANCELLED", Details: reason}).Error
		})
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเอกสาร"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถยกเลิกเอกสารได้"})
			return
		}
		GetDocument(db)(c)
	}
}
