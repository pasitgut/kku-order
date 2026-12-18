package document

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	directorypkg "document-command-center/backend/internal/directory"
	httpxpkg "document-command-center/backend/internal/httpx"
	modelpkg "document-command-center/backend/internal/model"
	thaipkg "document-command-center/backend/internal/thai"
)

func GetDocument(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		var document modelpkg.Document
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
			snapshot, err := ReadExtractionFile(previewPath, document.ID)
			if err != nil || ApplyExtractionPreview(&document, snapshot, previewPath) != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถอ่านผลสกัดได้"})
				return
			}
		} else if document.ExtractionJSONPath != "" {
			snapshot, err := ReadExtractionFile(document.ExtractionJSONPath, document.ID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถอ่านผล OCR ได้"})
				return
			}
			if snapshot.OCRPages == nil && len(snapshot.Result.Pages) > 0 {
				text, pages := ExtractionOCR(BuildExtractionRecords(snapshot.Result, 0), document.ID)
				snapshot.OCRPages = pages
				if snapshot.OCRText == "" {
					snapshot.OCRText = text
				}
			}
			document.OCRText, document.OCRPages = snapshot.OCRText, snapshot.OCRPages
		}
		if err := directorypkg.EnrichAppointmentDirectoryPeople(db, &document); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดข้อมูลบุคลากรที่ผูกไว้ได้"})
			return
		}
		if previewPath == "" && document.ConfirmedAt != nil && len(document.Confirmations) > 0 {
			confirmed := make(map[uint]string)
			for _, name := range document.Confirmations[0].Names {
				confirmed[name.AppointmentID] = name.DisplayName()
			}
			for i := range document.Appointments {
				if name, ok := confirmed[document.Appointments[i].ID]; ok {
					document.Appointments[i].ConfirmedName = &name
				}
			}
		}
		attachAppointmentCandidates(db, &document)
		thaipkg.AnnotateDateFields(document.Fields)
		c.JSON(http.StatusOK, gin.H{"data": document})
	}
}

// attachAppointmentCandidates suggests who each unlinked row might be. It is
// computed per request rather than stored, so a suggestion never outlives the
// directory it came from.
func attachAppointmentCandidates(db *gorm.DB, document *modelpkg.Document) {
	if document.Status == "CONFIRMED" || document.Status == modelpkg.DocumentCancelled {
		return
	}
	needed := false
	for _, appointment := range document.Appointments {
		if appointment.NameMatchMethod != directorypkg.MatchMethodManual && strings.TrimSpace(appointment.FullName) != "" {
			needed = true
			break
		}
	}
	if !needed {
		return
	}
	users, aliases, err := directorypkg.LoadDirectory(db)
	if err != nil {
		return
	}
	directorypkg.SuggestCandidates(document.Appointments, users, aliases)
}
