package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	auditpkg "document-command-center/backend/internal/audit"
	authpkg "document-command-center/backend/internal/auth"
	directorypkg "document-command-center/backend/internal/directory"
	documentpkg "document-command-center/backend/internal/document"
	httpxpkg "document-command-center/backend/internal/httpx"
	modelpkg "document-command-center/backend/internal/model"
	profilepkg "document-command-center/backend/internal/profile"
	textutilpkg "document-command-center/backend/internal/textutil"
	thaipkg "document-command-center/backend/internal/thai"
)

func UpdateDocument(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		var payload modelpkg.UpdateDocumentRequest
		if err := c.ShouldBindJSON(&payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "รูปแบบข้อมูลไม่ถูกต้อง"})
			return
		}
		var document modelpkg.Document
		if err := db.First(&document, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเอกสาร"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดเอกสารได้"})
			return
		}
		if document.Status == modelpkg.DocumentCancelled {
			documentpkg.WriteCancelledConflict(c, documentpkg.ErrDocumentCancelled)
			return
		}
		var preview *documentpkg.ExtractionFile
		previewPath := ""
		// OCR ล้มเหลวจึงไม่มีไฟล์ผลสกัดให้ตรวจ ผู้ตรวจพิมพ์ข้อมูลเองได้ บันทึกลงตารางตรงๆ แล้วกลายเป็นฉบับร่าง
		// เฉพาะเอกสารที่ OCR ล้มเหลวเท่านั้น เอกสารที่ยังรอคิว OCR (IMPORTED/QUEUED/EXTRACTING) ห้ามพิมพ์ทับ ไม่งั้นจะไม่ถูก OCR อีก
		handEntry := document.ContentState == "UNSAVED" && document.ProcessingStage == "FAILED" && document.ExtractionJSONPath == "" && payload.ExtractionVersion == ""
		// การพิมพ์เองต้องส่งเวลาแก้ไขล่าสุดที่โหลดไว้มาด้วยเหมือนการบันทึกผลสกัด ไม่งั้นจะบันทึกทับงานของคนอื่นโดยไม่รู้ตัว
		if handEntry && payload.ExpectedUpdatedAt == nil {
			c.JSON(http.StatusConflict, gin.H{"error": "เอกสารเปลี่ยนแล้ว กรุณาโหลดเอกสารใหม่"})
			return
		}
		// สแกนล้มเหลวและยังไม่มีข้อมูลที่พิมพ์เอง ยืนยันไม่ได้ ไม่งั้นจะได้คำสั่งที่ยืนยันแล้วแต่ว่างเปล่า
		if handEntry && payload.Confirm && !carriesTypedContent(payload) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ยังไม่มีข้อมูลคำสั่ง กรุณากรอกข้อมูลก่อนยืนยัน"})
			return
		}
		if (document.ContentState == "UNSAVED" && !handEntry) || payload.ExtractionVersion != "" {
			previewPath = document.ExtractionJSONPath
			if document.ContentState != "UNSAVED" {
				previewPath = document.PendingExtractionJSONPath
			}
			if previewPath == "" || payload.ExtractionVersion != documentpkg.ExtractionVersion(previewPath) || payload.Fields == nil || payload.Appointments == nil || payload.ExpectedUpdatedAt == nil {
				c.JSON(http.StatusConflict, gin.H{"error": "ผลสกัดเปลี่ยนแล้ว กรุณาโหลดเอกสารใหม่"})
				return
			}
			snapshot, err := documentpkg.ReadExtractionFile(previewPath, document.ID)
			if err != nil || documentpkg.ApplyExtractionPreview(&document, snapshot, previewPath) != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถอ่านผลสกัดได้"})
				return
			}
			preview = &snapshot
		}
		changedBy := authpkg.CurrentUserID(c)
		updates := map[string]any{}
		revisions := make([]modelpkg.DocumentRevision, 0)
		addChange := func(key string, oldValue, newValue string, databaseKey string) {
			if oldValue == newValue {
				return
			}
			newValue = trimToColumn(databaseKey, newValue)
			updates[databaseKey] = newValue
			revisions = append(revisions, modelpkg.DocumentRevision{DocumentID: document.ID, FieldKey: key, OldValue: oldValue, NewValue: newValue, ChangedBy: changedBy, ChangedAt: time.Now()})
		}
		if payload.Title != nil {
			addChange("title", document.Title, *payload.Title, "title")
		}
		if payload.OrderNo != nil {
			addChange("order_no", document.OrderNo, *payload.OrderNo, "order_no")
		}
		if payload.OrderYearBE != nil && document.OrderYearBE != *payload.OrderYearBE {
			updates["order_year_be"] = *payload.OrderYearBE
			revisions = append(revisions, modelpkg.DocumentRevision{DocumentID: document.ID, FieldKey: "order_year_be", OldValue: strconv.Itoa(document.OrderYearBE), NewValue: strconv.Itoa(*payload.OrderYearBE), ChangedBy: changedBy, ChangedAt: time.Now()})
		}
		if payload.Committee != nil {
			addChange("committee", document.Committee, *payload.Committee, "committee")
		}
		if payload.SignerName != nil {
			addChange("signer_name", document.SignerName, *payload.SignerName, "signer_name")
		}
		if payload.SignerPosition != nil {
			addChange("signer_position", document.SignerPosition, *payload.SignerPosition, "signer_position")
		}
		if payload.Responsibilities != nil {
			addChange("responsibilities", document.Responsibilities, *payload.Responsibilities, "responsibilities")
		}
		if payload.AdditionalReferences != nil {
			addChange("additional_references", document.AdditionalRefs, *payload.AdditionalReferences, "additional_refs")
		}
		if payload.ReviewNotes != nil {
			addChange("review_notes", document.ReviewNotes, *payload.ReviewNotes, "review_notes")
		}
		dateUpdates := map[string]*string{"issued_date": payload.IssuedDate, "effective_date": payload.EffectiveDate, "expiry_date": payload.ExpiryDate}
		dateOld := map[string]*time.Time{"issued_date": document.IssuedDate, "effective_date": document.EffectiveDate, "expiry_date": document.ExpiryDate}
		// การยืนยันอ่านวันที่จากแถวฟิลด์ วันที่ที่ส่งมาตรงๆ จึงต้องเขียนลงแถวฟิลด์ด้วย ยกเว้นช่องที่ส่งมาในรายการฟิลด์แล้ว
		dateFieldValues := map[string]string{}
		for key, raw := range dateUpdates {
			if raw == nil {
				continue
			}
			// ช่องวันที่ตรงๆ ใช้กับ API ที่ส่งวันที่มาเอง จึงยังตอบ 400 ถ้าอ่านไม่ออก
			parsed, err := httpxpkg.ParseDateInput(*raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			updates[key] = parsed
			dateFieldValues[key] = textutilpkg.FormatDate(parsed)
			if textutilpkg.FormatDate(dateOld[key]) != textutilpkg.FormatDate(parsed) {
				revisions = append(revisions, modelpkg.DocumentRevision{DocumentID: document.ID, FieldKey: key, OldValue: textutilpkg.FormatDate(dateOld[key]), NewValue: textutilpkg.FormatDate(parsed), ChangedBy: changedBy, ChangedAt: time.Now()})
			}
		}
		// เอกสารที่ถูกส่งกลับไปตรวจสอบคงสถานะ "รอตรวจสอบ" ไว้จนกว่าจะกดยืนยันใหม่
		if (payload.Fields != nil || payload.Appointments != nil) && document.Status != documentpkg.DocumentReturned {
			updates["status"] = "NEEDS_REVIEW"
		}
		fromNow := false
		if payload.Fields != nil {
			for _, input := range *payload.Fields {
				delete(dateFieldValues, input.FieldKey)
				switch input.FieldKey {
				case "order_type":
					updates["order_type"] = trimToColumn("order_type", input.Value)
				case "order_no":
					updates["order_no"] = trimToColumn("order_no", input.Value)
				case "order_year_be":
					if value := parseOrderYearBE(input.Value); value != 0 {
						updates["order_year_be"] = value
					}
				case "committee_name":
					updates["title"] = trimToColumn("title", input.Value)
					updates["committee"] = trimToColumn("committee", input.Value)
				case "issued_date", "expiry_date", "effective_date":
					// ข้อความที่อ่านวันที่ไม่ออกยังเก็บไว้ในแถวฟิลด์ให้ผู้ตรวจแก้ ไม่ขวางการบันทึกทั้งหน้า
					// คอลัมน์วันที่ถูกล้าง จะได้ไม่เหลือวันที่เก่าที่ไม่ตรงกับข้อความ ส่วนการยืนยันจะถามให้แก้ก่อน
					if input.FieldKey == "effective_date" && thaipkg.IsFromNow(input.Value) {
						fromNow = true
						continue
					}
					parsed, _ := thaipkg.ParseDateForField(input.FieldKey, input.Value)
					updates[input.FieldKey] = parsed
				case documentpkg.IssuingUnitKey:
					updates["issuing_unit"] = trimToColumn("issuing_unit", input.Value)
				case "signer_name":
					updates["signer_name"] = trimToColumn("signer_name", input.Value)
				case "signer_position":
					updates["signer_position"] = trimToColumn("signer_position", input.Value)
				case "responsibilities":
					updates["responsibilities"] = input.Value
				case "additional_references":
					updates["additional_refs"] = input.Value
				}
			}
		}
		// "ตั้งแต่บัดนี้เป็นต้นไป" มีผลตั้งแต่วันที่ออกคำสั่ง
		if fromNow {
			if issued, inThisSave := updates["issued_date"]; inThisSave {
				updates["effective_date"] = issued
			} else {
				updates["effective_date"] = document.IssuedDate
			}
		}
		if len(updates) == 0 && !payload.Confirm && payload.Fields == nil && payload.Appointments == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ไม่มีข้อมูลที่เปลี่ยนแปลง"})
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := documentpkg.LockEditableDocument(tx, document.ID); err != nil {
				return err
			}
			var current modelpkg.Document
			if err := tx.First(&current, document.ID).Error; err != nil {
				return err
			}
			if (payload.ExpectedUpdatedAt != nil && !current.UpdatedAt.Equal(*payload.ExpectedUpdatedAt)) ||
				current.Status == "CONFIRMED" || current.Status == "PROCESSING" {
				return documentpkg.ErrDocumentChanged
			}
			if payload.Confirm && current.Status != "REVIEW" && current.Status != "NEEDS_REVIEW" && current.Status != documentpkg.DocumentReturned {
				return documentpkg.ErrDocumentChanged
			}
			if preview != nil {
				currentPath := current.PendingExtractionJSONPath
				if current.ContentState == "UNSAVED" {
					currentPath = current.ExtractionJSONPath
				}
				if currentPath != previewPath {
					return documentpkg.ErrExtractionChanged
				}
				if err := documentpkg.MaterializeExtraction(tx, document.ID, *preview, &payload); err != nil {
					return err
				}
				base := documentpkg.BuildExtractionRecords(preview.Result, 0).Updates
				delete(base, "ocr_text")
				delete(base, "ocr_provider")
				base["extraction_json_path"] = previewPath
				base["pending_extraction_json_path"] = ""
				base["content_state"] = "DRAFT"
				base["confirmed_by"] = ""
				base["confirmed_at"] = nil
				if err := tx.Model(&modelpkg.Document{}).Where("id = ?", document.ID).Updates(base).Error; err != nil {
					return err
				}
			}
			if handEntry {
				// ผล OCR ที่มาถึงระหว่างที่ผู้ตรวจพิมพ์อยู่ต้องให้คนเห็นก่อน ไม่บันทึกทับ
				if current.ContentState != "UNSAVED" || current.ExtractionJSONPath != "" {
					return documentpkg.ErrExtractionChanged
				}
			}
			// บันทึกแค่ชื่อเรื่องหรือหมายเหตุยังไม่ใช่การพิมพ์ข้อมูลคำสั่ง เอกสารยังเป็นการสแกนที่ล้มเหลวอยู่
			if handEntry && carriesTypedContent(payload) {
				typedRevisions, err := saveTypedFields(tx, document.ID, payload.Fields, changedBy)
				if err != nil {
					return err
				}
				revisions = append(revisions, typedRevisions...)
				// มีคนพิมพ์ข้อมูลแล้ว จึงไม่ใช่การสแกนที่ล้มเหลวอีกต่อไป ให้อยู่ขั้นเดียวกับเอกสารที่สกัดเสร็จ
				// หน้าเว็บจะเลิกขึ้น "ประมวลผลไม่สำเร็จ" และการสแกนใหม่ต้องกดยืนยันสองขั้นเหมือนเอกสารอื่น
				if err := tx.Model(&modelpkg.Document{}).Where("id = ?", document.ID).Updates(map[string]any{"content_state": "DRAFT", "processing_stage": "EXTRACTED"}).Error; err != nil {
					return err
				}
			}
			if len(updates) > 0 {
				if err := tx.Model(&modelpkg.Document{}).Where("id = ?", document.ID).Updates(updates).Error; err != nil {
					return err
				}
			}
			if payload.Fields != nil {
				for _, input := range *payload.Fields {
					if input.ID == 0 {
						continue
					}
					var existingField modelpkg.ExtractedField
					if err := tx.Where("id = ? AND document_id = ?", input.ID, document.ID).First(&existingField).Error; err == nil && existingField.Value != input.Value {
						revisions = append(revisions, modelpkg.DocumentRevision{DocumentID: document.ID, FieldKey: input.FieldKey, OldValue: existingField.Value, NewValue: input.Value, ChangedBy: changedBy, ChangedAt: time.Now()})
					}
					if err := tx.Model(&modelpkg.ExtractedField{}).Where("id = ? AND document_id = ?", input.ID, document.ID).Updates(map[string]any{"value": input.Value, "verified": input.Verified, "verified_by": changedBy, "verified_at": time.Now()}).Error; err != nil {
						return err
					}
				}
			}
			for key, value := range dateFieldValues {
				if err := tx.Model(&modelpkg.ExtractedField{}).Where("document_id = ? AND field_key = ?", document.ID, key).Update("value", value).Error; err != nil {
					return err
				}
			}
			if payload.Appointments != nil {
				// Read the rows before they are replaced: their names are what
				// OCR produced, which is the key an alias must be stored under.
				var existingAppointments []modelpkg.Appointment
				if err := tx.Where("document_id = ?", document.ID).Find(&existingAppointments).Error; err != nil {
					return err
				}
				previous := make(map[uint]modelpkg.Appointment, len(existingAppointments))
				for _, row := range existingAppointments {
					previous[row.ID] = row
				}
				if err := tx.Where("document_id = ?", document.ID).Delete(&modelpkg.Appointment{}).Error; err != nil {
					return err
				}
				directoryUsers, aliases, err := directorypkg.LoadDirectory(tx)
				if err != nil {
					return err
				}
				for _, input := range *payload.Appointments {
					appointment := modelpkg.Appointment{DocumentID: document.ID, FullName: textutilpkg.TruncateRunes(input.FullName, documentpkg.ColLimitAppointmentFullName), Position: textutilpkg.TruncateRunes(input.Position, documentpkg.ColLimitAppointmentPosition), Department: textutilpkg.TruncateRunes(input.Department, documentpkg.ColLimitAppointmentDept), CommitteeRole: textutilpkg.TruncateRunes(input.CommitteeRole, documentpkg.ColLimitAppointmentRole), Responsibilities: input.Responsibilities, ExtraDuties: input.ExtraDuties, Confidence: input.Confidence, PageNo: input.PageNo, BoundingBoxJSON: directorypkg.NormalizeBoundingBox(input.BoundingBox), Verified: input.Verified, VerifiedBy: changedBy}
					before := previous[input.ID]
					// แถวที่ไม่มีชื่อตามเอกสารคือแถวโดยตำแหน่ง ไม่ว่าเคยผูกคนด้วยวิธีไหน
					exOfficio := strings.TrimSpace(input.FullName) == ""
					// ผู้ตรวจเอาคนออกจากแถวที่มีชื่อ (หรือเคยเอาออกไว้แล้ว) และไม่ได้แก้ชื่อ: ไม่ผูกกลับด้วยชื่อตรงหรือ alias ที่เคยเรียนไว้
					// มีผลกับเอกสารนี้เท่านั้น alias ที่เรียนไว้ไม่ถูกลบ เอกสารอื่นที่มีชื่อเดียวกันยังผูกกับคนนั้นได้
					removedByReviewer := !exOfficio && before.ID != 0 && !chosePerson(input) &&
						(before.DirectoryUserID != nil || before.NameMatchMethod == directorypkg.MatchMethodManual) && directorypkg.NormalizePersonName(before.FullName) == directorypkg.NormalizePersonName(input.FullName)
					match := directorypkg.ResolveAppointmentMatch(input, before.NameMatchMethod, directoryUsers, aliases)
					if removedByReviewer {
						match = directorypkg.DirectoryMatch{Method: directorypkg.MatchMethodManual}
					}
					if !input.ManualMatch && before.NameMatchMethod != directorypkg.MatchMethodManual && input.DirectoryUserID != nil {
						if currentMatch := directorypkg.MatchDirectoryUser(input.FullName, directoryUsers, aliases); currentMatch.Method == directorypkg.MatchMethodAmbiguous {
							match = currentMatch
						}
					}
					// คนเดิมที่ระบบผูกให้ (ชื่อตรง, เคยผูกไว้, ตามตำแหน่ง) คงที่มาเดิม ป้ายในหน้าเว็บจะได้ไม่กลายเป็น "เลือกเอง"
					keptSystemLink := !input.ManualMatch && match.Method == directorypkg.MatchMethodManual && before.DirectoryUserID != nil && match.User.ID == *before.DirectoryUserID && (before.NameMatchMethod == directorypkg.MatchMethodExact || before.NameMatchMethod == directorypkg.MatchMethodAlias || before.NameMatchMethod == directorypkg.MatchMethodPosition)
					if keptSystemLink {
						match.Method = before.NameMatchMethod
					}
					directorypkg.ApplyMatchToAppointment(&appointment, match)
					if exOfficio && match.Matched {
						// แถวโดยตำแหน่งแสดงชื่อคนจากระบบ ไม่ต้องเขียนชื่อทับลงช่องชื่อตามเอกสาร
						appointment.FullName = ""
					}
					if exOfficio && !match.Matched && before.DirectoryUserID != nil {
						// ผู้ตรวจเอาคนออกเอง ระบบจะไม่ผูกตามตำแหน่งกลับเข้าไปอีก
						appointment.NameMatchMethod = directorypkg.MatchMethodManual
					}
					if err := tx.Create(&appointment).Error; err != nil {
						return err
					}
					if removedByReviewer {
						continue
					}
					if match.Method == directorypkg.MatchMethodManual && exOfficio {
						if err := directorypkg.AssignPositionHolder(tx, input.Position, match.User.ID, document.IssuedDate, directorypkg.PositionSourceLearned, changedBy); err != nil {
							return err
						}
					} else if match.Method == directorypkg.MatchMethodManual {
						if err := directorypkg.RememberNameAlias(tx, before, input, match, changedBy); err != nil {
							return err
						}
					}
				}
			}
			for _, revision := range revisions {
				if err := tx.Create(&revision).Error; err != nil {
					return err
				}
			}
			var updated modelpkg.Document
			if err := tx.First(&updated, document.ID).Error; err != nil {
				return err
			}
			if err := tx.Create(&modelpkg.AuditLog{DocumentID: &document.ID, UserID: changedBy, Action: "DOCUMENT_UPDATED", Details: auditpkg.DescribeDocumentChanges(revisions, payload.Appointments != nil)}).Error; err != nil {
				return err
			}
			if payload.Confirm {
				var dateFields []modelpkg.ExtractedField
				if err := tx.Where("document_id = ? AND field_key IN ?", document.ID, []string{"issued_date", "effective_date", "expiry_date"}).Find(&dateFields).Error; err != nil {
					return err
				}
				if len(thaipkg.UnreadableDates(dateFields)) > 0 {
					return documentpkg.ErrUnreadableExtractionDates
				}
				if _, err := documentpkg.ConfirmNow(tx, updated, changedBy, "เจ้าหน้าที่ตรวจสอบและยืนยันข้อมูล"); err != nil {
					return err
				}
				if err := tx.Model(&modelpkg.Document{}).Where("id = ?", document.ID).Update("content_state", "CONFIRMED").Error; err != nil {
					return err
				}
			}
			updatedAt := time.Now().Truncate(time.Millisecond)
			if !updatedAt.After(current.UpdatedAt) {
				updatedAt = current.UpdatedAt.Add(time.Millisecond)
			}
			return tx.Model(&modelpkg.Document{}).Where("id = ?", document.ID).UpdateColumn("updated_at", updatedAt).Error
		}); err != nil {
			if errors.Is(err, documentpkg.ErrDocumentChanged) {
				c.JSON(http.StatusConflict, gin.H{"error": "เอกสารเปลี่ยนแล้ว กรุณาโหลดเอกสารใหม่"})
				return
			}
			if errors.Is(err, modelpkg.ErrAmbiguousConfirmationName) {
				c.JSON(http.StatusConflict, gin.H{"error": "พบชื่อที่ตรงกับหลายคน กรุณาโหลดเอกสารใหม่และเลือกบุคคลก่อนยืนยัน"})
				return
			}
			if errors.Is(err, documentpkg.ErrUnreadableExtractionDates) {
				c.JSON(http.StatusConflict, gin.H{"error": "อ่านวันที่ไม่ได้ กรุณาแก้ในแท็บข้อมูลคำสั่งก่อนยืนยัน"})
				return
			}
			if errors.Is(err, documentpkg.ErrExtractionChanged) {
				c.JSON(http.StatusConflict, gin.H{"error": "ผลสกัดเปลี่ยนแล้ว กรุณาโหลดเอกสารใหม่"})
				return
			}
			if documentpkg.WriteCancelledConflict(c, err) {
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถบันทึกการแก้ไขได้"})
			return
		}
		documentpkg.GetDocument(db)(c)
	}
}

// carriesTypedContent บอกว่าการบันทึกนี้มีข้อมูลคำสั่งที่ผู้ตรวจพิมพ์เองจริง
// คือมีช่องข้อมูลที่มีค่าอย่างน้อยหนึ่งช่อง หรือมีรายชื่อผู้ได้รับแต่งตั้งอย่างน้อยหนึ่งแถว
func carriesTypedContent(payload modelpkg.UpdateDocumentRequest) bool {
	if payload.Appointments != nil && len(*payload.Appointments) > 0 {
		return true
	}
	if payload.Fields != nil {
		for _, input := range *payload.Fields {
			if strings.TrimSpace(input.Value) != "" {
				return true
			}
		}
	}
	return false
}

// chosePerson บอกว่าผู้ตรวจเลือกคนให้แถวนี้เอง
func chosePerson(input modelpkg.AppointmentRequest) bool {
	return input.DirectoryUserID != nil && *input.DirectoryUserID != 0
}

// saveTypedFields เก็บช่องที่ผู้ตรวจพิมพ์เองในเอกสารที่ OCR ไม่มีผลให้ ช่องที่ส่งมาโดยไม่มีแถว (id 0)
// ถ้าเอกสารมีแถวของ key นั้นอยู่แล้วจะแก้แถวเดิม (และบันทึกประวัติ) ไม่สร้างแถวซ้ำ ถ้ายังไม่มีจึงสร้างแถวใหม่
// การยืนยันและการตรวจวันที่อ่านจากแถวเหล่านี้ ค่าความมั่นใจเป็น 0 เอกสารจึงไม่ถูกยืนยันอัตโนมัติ
func saveTypedFields(tx *gorm.DB, documentID uint, inputs *[]modelpkg.FieldUpdateRequest, changedBy string) ([]modelpkg.DocumentRevision, error) {
	if inputs == nil {
		return nil, nil
	}
	var revisions []modelpkg.DocumentRevision
	seen := map[string]bool{}
	now := time.Now()
	for _, input := range *inputs {
		key := textutilpkg.TruncateRunes(strings.TrimSpace(input.FieldKey), 100)
		if input.ID != 0 || key == "" || seen[key] {
			continue
		}
		seen[key] = true
		var found []modelpkg.ExtractedField
		if err := tx.Where("document_id = ? AND field_key = ?", documentID, key).Order("id").Limit(1).Find(&found).Error; err != nil {
			return nil, err
		}
		if len(found) == 1 {
			existing := found[0]
			if existing.Value != input.Value {
				revisions = append(revisions, modelpkg.DocumentRevision{DocumentID: documentID, FieldKey: key, OldValue: existing.Value, NewValue: input.Value, ChangedBy: changedBy, ChangedAt: now})
			}
			if err := tx.Model(&modelpkg.ExtractedField{}).Where("id = ?", existing.ID).Updates(map[string]any{"value": input.Value, "verified": input.Verified, "verified_by": changedBy, "verified_at": now}).Error; err != nil {
				return nil, err
			}
			continue
		}
		label := textutilpkg.TruncateRunes(strings.TrimSpace(input.FieldLabel), 255)
		if label == "" {
			label = key
		}
		fieldType := "text"
		if _, isDate := thaipkg.DateFieldLabels[key]; isDate {
			fieldType = "date"
		}
		field := modelpkg.ExtractedField{DocumentID: documentID, FieldKey: key, FieldLabel: label, FieldType: fieldType, Value: input.Value, BoundingBoxJSON: "null", Verified: input.Verified, VerifiedBy: changedBy, VerifiedAt: &now}
		if err := tx.Create(&field).Error; err != nil {
			return nil, err
		}
	}
	return revisions, nil
}

func DeleteDocument(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpxpkg.DocumentIDParam(c)
		if !ok {
			return
		}
		var document modelpkg.Document
		if err := db.Select("id", "title", "storage_path", "original_filename").First(&document, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "ไม่พบเอกสาร"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถโหลดเอกสารก่อนลบได้"})
			return
		}

		err := db.Transaction(func(tx *gorm.DB) error {
			// Delete children explicitly because the schema is intentionally
			// portable and does not rely on database-level cascade constraints.
			// Audit rows stay: their document_id is cleared by the foreign key.
			for _, model := range []any{
				&modelpkg.ExtractedField{}, &modelpkg.Appointment{},
				&modelpkg.DocumentReference{}, &modelpkg.DocumentRevision{}, &modelpkg.ExpiryNotification{},
			} {
				if err := tx.Where("document_id = ?", document.ID).Delete(model).Error; err != nil {
					return err
				}
			}
			if err := tx.Delete(&modelpkg.Document{}, document.ID).Error; err != nil {
				return err
			}
			details, err := json.Marshal(profilepkg.DeletedDocumentDetails{Title: document.Title, OriginalFilename: document.OriginalFilename})
			if err != nil {
				return err
			}
			if err := tx.Create(&modelpkg.AuditLog{UserID: authpkg.CurrentUserID(c), Action: "DOCUMENT_DELETED", Details: string(details), CreatedAt: time.Now()}).Error; err != nil {
				return err
			}
			return nil
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ไม่สามารถลบข้อมูลเอกสารได้"})
			return
		}
		if document.StoragePath != "" {
			ocrErr := os.RemoveAll(documentpkg.ExtractionDirectory(document.StoragePath, document.ID))
			fileErr := os.Remove(document.StoragePath)
			if errors.Is(fileErr, os.ErrNotExist) {
				fileErr = nil
			}
			if cleanupErr := errors.Join(ocrErr, fileErr); cleanupErr != nil {
				// The database deletion succeeded. Return success and expose the
				// storage cleanup issue for developer diagnostics.
				c.JSON(http.StatusOK, gin.H{"message": "ลบข้อมูลเอกสารแล้ว แต่ลบไฟล์บางส่วนไม่สำเร็จ", "storageCleanupError": cleanupErr.Error()})
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"message": "ลบข้อมูลเอกสารและข้อมูลที่เกี่ยวข้องแล้ว", "documentId": document.ID})
	}
}
