package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	authpkg "document-command-center/backend/internal/auth"
	configpkg "document-command-center/backend/internal/config"
	documentpkg "document-command-center/backend/internal/document"
	httpxpkg "document-command-center/backend/internal/httpx"
	modelpkg "document-command-center/backend/internal/model"
	thaipkg "document-command-center/backend/internal/thai"
)

// replaceDocumentFile swaps the source file of a document that is already in
// the system, keeping its id, its revision history and its audit trail, so a
// corrected scan does not become a second record of the same order.
func ReplaceDocumentFile(db *gorm.DB, processor *documentpkg.DocumentProcessor) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		var document modelpkg.Document
		if err := db.First(&document, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเอกสาร"})
				return
			}
			logUploadFailure("load document", id, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดเอกสารได้"})
			return
		}
		if document.Status == modelpkg.DocumentCancelled {
			documentpkg.WriteCancelledConflict(c, documentpkg.ErrDocumentCancelled)
			return
		}
		if document.Status == "PROCESSING" {
			c.JSON(http.StatusConflict, gin.H{"error": "เอกสารกำลังประมวลผลอยู่ กรุณารอให้เสร็จก่อนอัปโหลดทับ"})
			return
		}

		file, header, err := c.Request.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "กรุณาเลือกไฟล์"})
			return
		}
		defer file.Close()
		ext := strings.ToLower(filepath.Ext(header.Filename))
		if !configpkg.AllowedExtensions[ext] {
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
		if err := documentpkg.ValidateFileSignature(file, ext); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		// The same file living under two document ids is the duplicate the
		// upload path already guards against.

		// บันทึกทับคือสแกนไฟล์ใหม่ตั้งแต่ต้น ล้างทุกอย่างที่อ่านจากรอบเดิมเหมือนการอัปโหลดไฟล์ทับ

		// gorm writes the new storage_path back into duplicate, so the old path is read first.

		// อีกคำขอหนึ่งนำเข้าไฟล์เดียวกันไปก่อนระหว่างที่ตรวจซ้ำเสร็จแล้ว ตอบเหมือนเจอไฟล์ซ้ำตั้งแต่แรก

		// writeDuplicateUpload ตอบ 409 เมื่อไฟล์นี้เคยนำเข้าแล้ว เอกสารที่ยกเลิกแล้วบันทึกทับไม่ได้

		// isDuplicateKeyError บอกว่า MySQL ปฏิเสธเพราะชน unique index (1062)

		// logUploadFailure records why an upload answered 500, since the client only sees a generic message.
		// documentID is 0 while the upload has not created a document yet.

		var clash modelpkg.Document
		if err := db.Where("file_hash = ? AND id <> ?", fileHash, document.ID).First(&clash).Error; err == nil {
			c.JSON(http.StatusConflict, gin.H{"error": "ไฟล์นี้ถูกนำเข้าเป็นเอกสารอื่นแล้ว", "duplicateDocumentId": clash.ID})
			return
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			logUploadFailure("check duplicate", document.ID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถตรวจสอบไฟล์ซ้ำได้"})
			return
		}

		storageDir := configpkg.Getenv("UPLOAD_DIR", "./storage")
		if err := os.MkdirAll(storageDir, 0o750); err != nil {
			logUploadFailure("prepare storage", document.ID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถเตรียมพื้นที่จัดเก็บได้"})
			return
		}
		storedFilename := documentpkg.SafeStoredFileName(header.Filename)
		storagePath := filepath.Join(storageDir, documentpkg.StorageFileName(time.Now().UnixNano(), storedFilename))
		if len([]rune(storagePath)) > 1000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ที่อยู่ไฟล์ยาวเกินขนาดที่ฐานข้อมูลรองรับ"})
			return
		}
		if err := c.SaveUploadedFile(header, storagePath); err != nil {
			logUploadFailure("save file", document.ID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถบันทึกไฟล์ได้"})
			return
		}

		mimeType := header.Header.Get("Content-Type")
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		replacedBy := authpkg.CurrentUserID(c)
		previousPath := document.StoragePath
		updates := documentpkg.ReplacedFileUpdates(documentpkg.ReplacementFile{
			Title:       strings.TrimSuffix(storedFilename, filepath.Ext(storedFilename)),
			Filename:    storedFilename,
			StoragePath: storagePath,
			SourceType:  strings.TrimPrefix(ext, "."),
			MimeType:    mimeType,
			SizeBytes:   header.Size,
			Hash:        fileHash,
		}, replacedBy, time.Now())

		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := documentpkg.LockEditableDocument(tx, document.ID); err != nil {
				return err
			}
			for _, model := range []any{&modelpkg.ExtractedField{}, &modelpkg.Appointment{}, &modelpkg.DocumentReference{}, &modelpkg.ExpiryNotification{}} {
				if err := tx.Where("document_id = ?", document.ID).Delete(model).Error; err != nil {
					return err
				}
			}
			if err := tx.Model(&document).Updates(updates).Error; err != nil {
				return err
			}
			return tx.Create(&modelpkg.AuditLog{DocumentID: &document.ID, UserID: replacedBy, Action: "DOCUMENT_FILE_REPLACED", Details: header.Filename}).Error
		}); err != nil {
			_ = os.Remove(storagePath)
			if documentpkg.WriteCancelledConflict(c, err) {
				return
			}
			logUploadFailure("replace transaction", document.ID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถอัปโหลดทับเอกสารได้"})
			return
		}
		documentpkg.RemoveReplacedUpload(previousPath, storagePath)
		processor.Enqueue(document.ID)

		if err := db.First(&document, document.ID).Error; err != nil {
			logUploadFailure("reload replaced document", document.ID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดเอกสารที่อัปโหลดทับได้"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": document, "message": "อัปโหลดไฟล์ใหม่ทับแล้ว ระบบกำลังประมวลผลอีกครั้ง"})
	}
}
func ListDocuments(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var documents []modelpkg.Document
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
		documentpkg.HydrateUnsavedDocuments(documents)
		c.JSON(http.StatusOK, gin.H{"data": documents, "pagination": gin.H{"total": total, "page": parsePage(c), "limit": parseLimit(c)}})
	}
}

func UploadDocument(db *gorm.DB, processor *documentpkg.DocumentProcessor) gin.HandlerFunc {
	return func(c *gin.Context) {
		file, header, err := c.Request.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "กรุณาเลือกไฟล์"})
			return
		}
		defer file.Close()
		ext := strings.ToLower(filepath.Ext(header.Filename))
		if !configpkg.AllowedExtensions[ext] {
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
		if err := documentpkg.ValidateFileSignature(file, ext); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		var duplicate modelpkg.Document
		if err := db.Where("file_hash = ?", fileHash).First(&duplicate).Error; err == nil {
			if duplicate.Status == modelpkg.DocumentCancelled {
				documentpkg.WriteCancelledConflict(c, documentpkg.ErrDocumentCancelled)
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

		storageDir := configpkg.Getenv("UPLOAD_DIR", "./storage")
		if err := os.MkdirAll(storageDir, 0o750); err != nil {
			logUploadFailure("prepare storage", 0, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถเตรียมพื้นที่จัดเก็บได้"})
			return
		}
		storedFilename := documentpkg.SafeStoredFileName(header.Filename)
		storagePath := filepath.Join(storageDir, documentpkg.StorageFileName(time.Now().UnixNano(), storedFilename))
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
		document := modelpkg.Document{Title: strings.TrimSuffix(storedFilename, filepath.Ext(storedFilename)), OriginalFilename: storedFilename, StoragePath: storagePath, ContentState: "UNSAVED", SourceType: strings.TrimPrefix(ext, "."), MimeType: header.Header.Get("Content-Type"), Status: "PROCESSING", ProcessingStage: "QUEUED", FileSizeBytes: header.Size, FileHash: fileHash, RetentionUntil: &retentionUntil, ImportSource: "UPLOAD", ImportedBy: authpkg.CurrentUserID(c), QualityProfile: "STANDARD"}
		if document.MimeType == "" {
			document.MimeType = "application/octet-stream"
		}
		if duplicate.ID != 0 {

			updates := documentpkg.ReplacedFileUpdates(documentpkg.ReplacementFile{
				Title: document.Title, Filename: storedFilename, StoragePath: storagePath,
				SourceType: document.SourceType, MimeType: document.MimeType, SizeBytes: header.Size, Hash: fileHash,
			}, document.ImportedBy, time.Now())
			updates["import_source"] = "UPLOAD"

			previousPath := duplicate.StoragePath
			if err := db.Transaction(func(tx *gorm.DB) error {
				if err := documentpkg.LockEditableDocument(tx, duplicate.ID); err != nil {
					return err
				}
				for _, model := range []any{&modelpkg.ExtractedField{}, &modelpkg.Appointment{}, &modelpkg.DocumentReference{}, &modelpkg.ExpiryNotification{}} {
					if err := tx.Where("document_id = ?", duplicate.ID).Delete(model).Error; err != nil {
						return err
					}
				}
				if err := tx.Model(&duplicate).Updates(updates).Error; err != nil {
					return err
				}
				return tx.Create(&modelpkg.AuditLog{DocumentID: &duplicate.ID, UserID: authpkg.CurrentUserID(c), Action: "DOCUMENT_OVERWRITTEN", Details: header.Filename}).Error
			}); err != nil {
				_ = os.Remove(storagePath)
				if documentpkg.WriteCancelledConflict(c, err) {
					return
				}
				logUploadFailure("overwrite transaction", duplicate.ID, err)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถบันทึกทับเอกสารได้"})
				return
			}
			documentpkg.RemoveReplacedUpload(previousPath, storagePath)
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

			if isDuplicateKeyError(err) {
				var winner modelpkg.Document
				if findErr := db.Where("file_hash = ?", fileHash).First(&winner).Error; findErr == nil {
					writeDuplicateUpload(c, winner)
					return
				}
			}
			logUploadFailure("create document bundle", 0, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถบันทึกข้อมูลเอกสารได้"})
			return
		}
		_ = db.Create(&modelpkg.AuditLog{DocumentID: &document.ID, UserID: document.ImportedBy, Action: "DOCUMENT_UPLOADED", Details: header.Filename}).Error
		processor.Enqueue(document.ID)
		c.JSON(http.StatusCreated, gin.H{"data": document})
	}
}

func writeDuplicateUpload(c *gin.Context, duplicate modelpkg.Document) {
	if duplicate.Status == modelpkg.DocumentCancelled {
		documentpkg.WriteCancelledConflict(c, documentpkg.ErrDocumentCancelled)
		return
	}
	c.JSON(http.StatusConflict, gin.H{"error": "พบไฟล์เอกสารที่เคยนำเข้าแล้ว", "duplicateDocumentId": duplicate.ID, "canOverwrite": true})
}

func isDuplicateKeyError(err error) bool {
	var mysqlErr *mysqldriver.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}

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

func ConfirmDocument(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		var document modelpkg.Document
		if err := db.First(&document, id).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเอกสาร"})
			return
		}
		if document.Status == modelpkg.DocumentCancelled {
			documentpkg.WriteCancelledConflict(c, documentpkg.ErrDocumentCancelled)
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
		if document.Status != "REVIEW" && document.Status != "NEEDS_REVIEW" && document.Status != documentpkg.DocumentReturned {
			c.JSON(http.StatusConflict, gin.H{"error": "เอกสารต้องผ่านขั้นตอนตรวจสอบก่อนยืนยัน", "status": document.Status})
			return
		}
		var dateFields []modelpkg.ExtractedField
		if err := db.Where("document_id = ? AND field_key IN ?", document.ID, []string{"issued_date", "effective_date", "expiry_date"}).Find(&dateFields).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถตรวจสอบวันที่ก่อนยืนยันได้"})
			return
		}
		if problems := thaipkg.UnreadableDates(dateFields); len(problems) > 0 {
			c.JSON(http.StatusConflict, gin.H{"error": "อ่านวันที่ไม่ได้ กรุณาแก้ในแท็บข้อมูลคำสั่งก่อนยืนยัน: " + strings.Join(problems, ", "), "unreadableDates": problems})
			return
		}
		confirmed, err := documentpkg.ConfirmNow(db, document, authpkg.CurrentUserID(c), "เจ้าหน้าที่ตรวจสอบและยืนยันข้อมูล")
		if err != nil {
			if errors.Is(err, documentpkg.ErrDocumentChanged) {
				c.JSON(http.StatusConflict, gin.H{"error": "เอกสารเปลี่ยนแล้ว กรุณาโหลดเอกสารใหม่"})
				return
			}
			if errors.Is(err, modelpkg.ErrAmbiguousConfirmationName) {
				c.JSON(http.StatusConflict, gin.H{"error": "พบชื่อที่ตรงกับหลายคน กรุณาโหลดเอกสารใหม่และเลือกบุคคลก่อนยืนยัน"})
				return
			}
			if documentpkg.WriteCancelledConflict(c, err) {
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถยืนยันเอกสารได้"})
			return
		}
		document = confirmed
		c.JSON(http.StatusOK, gin.H{"message": "ยืนยันข้อมูลเรียบร้อยแล้ว", "data": document})
	}
}

func ListDocumentRevisions(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		var revisions []modelpkg.DocumentRevision
		query := db.Where("document_id = ?", id).Order("changed_at DESC").Limit(parseLimit(c))
		if err := query.Find(&revisions).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดประวัติการแก้ไขได้"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": revisions})
	}
}

func ListDocumentAuditLogs(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		var logs []modelpkg.AuditLog
		query := db.Where("document_id = ?", id).Order("created_at DESC").Limit(parseLimit(c))
		if err := query.Find(&logs).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดประวัติการทำรายการได้"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": logs})
	}
}
