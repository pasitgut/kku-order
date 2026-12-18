package tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	directorypkg "document-command-center/backend/internal/directory"
	documentpkg "document-command-center/backend/internal/document"
	modelpkg "document-command-center/backend/internal/model"
	settingspkg "document-command-center/backend/internal/settings"
)

func postJSON(t *testing.T, handler gin.HandlerFunc, route, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST(route, handler)
	payload, _ := json.Marshal(body)
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func returnRequest(t *testing.T, db *gorm.DB, id uint, note string) *httptest.ResponseRecorder {
	return postJSON(t, documentpkg.ReturnDocument(db), "/api/v1/documents/:id/return", "/api/v1/documents/"+strconv.FormatUint(uint64(id), 10)+"/return", map[string]string{"note": note})
}

// A confirmed order can be sent back to be fixed; it leaves the reports until confirmed again.
func TestSendingAConfirmedDocumentBackForReview(t *testing.T) {
	db := testDatabase(t)
	document, _ := createReviewDocument(t, db, map[string]string{"issued_date": "8 กันยายน 2566"})
	if response := confirmRequest(t, db, document.ID); response.Code != http.StatusOK {
		t.Fatalf("confirm = %d %s", response.Code, response.Body.String())
	}
	response := returnRequest(t, db, document.ID, "วันที่ครบวาระผิด")
	if response.Code != http.StatusOK {
		t.Fatalf("return = %d %s", response.Code, response.Body.String())
	}
	var returned modelpkg.Document
	db.First(&returned, document.ID)
	if returned.Status != documentpkg.DocumentReturned || returned.ConfirmedAt != nil {
		t.Fatalf("returned document = status %q confirmedAt %v", returned.Status, returned.ConfirmedAt)
	}
	var revision modelpkg.DocumentRevision
	if err := db.Where("document_id = ? AND field_key = ?", document.ID, "status").Order("id DESC").First(&revision).Error; err != nil || revision.NewValue != documentpkg.DocumentReturned {
		t.Fatalf("status revision = %+v, %v", revision, err)
	}

	if response := patchDocument(t, db, document.ID, map[string]any{"reviewNotes": "แก้แล้ว"}); response.Code != http.StatusOK {
		t.Fatalf("save = %d %s", response.Code, response.Body.String())
	}
	if response := patchDocument(t, db, document.ID, map[string]any{"fields": []map[string]any{{"fieldKey": "order_no", "value": "1/2569"}}}); response.Code != http.StatusOK {
		t.Fatalf("save = %d %s", response.Code, response.Body.String())
	}
	db.First(&returned, document.ID)
	if returned.Status != documentpkg.DocumentReturned {
		t.Fatalf("saving a returned document should keep it returned, got %q", returned.Status)
	}
	if response := confirmRequest(t, db, document.ID); response.Code != http.StatusOK {
		t.Fatalf("re-confirm = %d %s", response.Code, response.Body.String())
	}
}

func TestCancelledDocumentsCannotBeSentBack(t *testing.T) {
	db := testDatabase(t)
	document, _ := createReviewDocument(t, db, map[string]string{})
	db.Model(&modelpkg.Document{}).Where("id = ?", document.ID).Update("status", modelpkg.DocumentCancelled)
	if response := returnRequest(t, db, document.ID, ""); response.Code != http.StatusConflict {
		t.Fatalf("return cancelled = %d %s", response.Code, response.Body.String())
	}
}

func setFieldConfidence(t *testing.T, db *gorm.DB, documentID uint, key, value string, confidence float32) {
	t.Helper()
	field := modelpkg.ExtractedField{DocumentID: documentID, FieldKey: key, FieldLabel: key, Value: value, SourceText: value, Confidence: confidence, BoundingBoxJSON: "null"}
	if err := db.Create(&field).Error; err != nil {
		t.Fatal(err)
	}
}

func TestAutoConfirmTakesOnlyDocumentsWithNothingToFix(t *testing.T) {
	db := testDatabase(t)
	clean, _ := createReviewDocument(t, db, map[string]string{})
	setFieldConfidence(t, db, clean.ID, "order_no", "1/2569", 0.98)
	setFieldConfidence(t, db, clean.ID, "issued_date", "2026-10-11", 0.97)
	setFieldConfidence(t, db, clean.ID, "effective_date", "ตั้งแต่บัดนี้เป็นต้นไป", 0.95)
	db.Create(&modelpkg.Appointment{DocumentID: clean.ID, FullName: "ดร.สมใจ ตรวจครบ", NameMatchMethod: directorypkg.MatchMethodNotFound, BoundingBoxJSON: "null"})
	// คำสั่งแต่งตั้งที่อ่านรายชื่อไม่ได้เลยต้องให้คนดู ไม่ใช่ยืนยันว่าไม่มีใครถูกแต่งตั้ง
	nobody, _ := createReviewDocument(t, db, map[string]string{})
	setFieldConfidence(t, db, nobody.ID, "order_no", "6/2569", 0.98)
	setFieldConfidence(t, db, nobody.ID, "issued_date", "2026-10-11", 0.98)
	shaky, _ := createReviewDocument(t, db, map[string]string{})
	setFieldConfidence(t, db, shaky.ID, "order_no", "1/2569", 0.98)
	setFieldConfidence(t, db, shaky.ID, "issued_date", "2026-10-11", 0.60)
	unlinked, _ := createReviewDocument(t, db, map[string]string{})
	setFieldConfidence(t, db, unlinked.ID, "order_no", "2/2569", 0.98)
	setFieldConfidence(t, db, unlinked.ID, "issued_date", "2026-10-11", 0.98)
	db.Create(&modelpkg.Appointment{DocumentID: unlinked.ID, FullName: "ดร.วิไล ศรีสุข", NameMatchMethod: directorypkg.MatchMethodNotFound, BoundingBoxJSON: "null"})
	// ชื่อคนนอกคณะที่ผูกไม่ได้ (ไม่เจอ ใกล้เคียง หรือซ้ำ) ไม่ขวางการยืนยันอัตโนมัติ
	readyDocument := func(order string, row modelpkg.Appointment) modelpkg.Document {
		document, _ := createReviewDocument(t, db, map[string]string{})
		setFieldConfidence(t, db, document.ID, "order_no", order, 0.98)
		setFieldConfidence(t, db, document.ID, "issued_date", "2026-10-11", 0.98)
		row.DocumentID, row.BoundingBoxJSON = document.ID, "null"
		db.Create(&row)
		return document
	}
	fuzzy := readyDocument("3/2569", modelpkg.Appointment{FullName: "ดร.วิไร ศรีสุข", NameMatchMethod: directorypkg.MatchMethodFuzzy})
	// แถวโดยตำแหน่งที่ยังไม่มีผู้ดำรง และกรณียังไม่มีฐานบุคลากร ยังต้องรอคนตรวจ
	vacant := readyDocument("4/2569", modelpkg.Appointment{Position: "คณบดี", NameMatchMethod: directorypkg.MatchMethodExOfficio})
	emptyDirectory := readyDocument("5/2569", modelpkg.Appointment{FullName: "ดร.วิไล ศรีสุข", NameMatchMethod: directorypkg.MatchMethodEmpty})
	// ชื่อที่มีแท็บหรือขึ้นบรรทัดใหม่คือ OCR ดึงคอลัมน์อื่นติดมาด้วย
	tabbed := readyDocument("7/2569", modelpkg.Appointment{FullName: "ดร.วิไล ศรีสุข\tประธานกรรมการ", NameMatchMethod: directorypkg.MatchMethodNotFound})
	wrapped := readyDocument("8/2569", modelpkg.Appointment{FullName: "ดร.วิไล ศรีสุข\nกรรมการ", NameMatchMethod: directorypkg.MatchMethodNotFound})

	for _, tc := range []struct {
		name     string
		document modelpkg.Document
		want     bool
	}{{"clean", clean, true}, {"low confidence date", shaky, false}, {"unlinked name", unlinked, true}, {"external fuzzy", fuzzy, true}, {"vacant ex-officio", vacant, false}, {"empty directory", emptyDirectory, false}, {"no appointments", nobody, false}, {"name with a tab", tabbed, false}, {"name over two lines", wrapped, false}} {
		got, err := documentpkg.ReadyToAutoConfirm(db, tc.document.ID, 0.9)
		if err != nil || got != tc.want {
			t.Errorf("%s: readyToAutoConfirm = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}

func TestTurningOnAutoConfirmConfirmsTheReadyBacklog(t *testing.T) {
	db := testDatabase(t)
	ready, _ := createReviewDocument(t, db, map[string]string{})
	setFieldConfidence(t, db, ready.ID, "order_no", "3/2569", 0.99)
	setFieldConfidence(t, db, ready.ID, "issued_date", "2026-10-11", 0.99)
	db.Create(&modelpkg.Appointment{DocumentID: ready.ID, FullName: "ดร.สมใจ ค้างยืนยัน", NameMatchMethod: directorypkg.MatchMethodNotFound, BoundingBoxJSON: "null"})
	confirmed, err := documentpkg.SetAutoConfirm(db, true, "admin@kku.ac.th", 0.9)
	if err != nil || confirmed < 1 {
		t.Fatalf("setAutoConfirm = %d, %v", confirmed, err)
	}
	var document modelpkg.Document
	db.First(&document, ready.ID)
	if document.Status != "CONFIRMED" || document.ConfirmedBy != documentpkg.AutoConfirmActor {
		t.Fatalf("document = %q by %q", document.Status, document.ConfirmedBy)
	}
	if enabled, _ := documentpkg.AutoConfirmEnabled(db); !enabled {
		t.Fatal("setting should be saved as on")
	}
	if _, err := documentpkg.SetAutoConfirm(db, false, "admin@kku.ac.th", 0.9); err != nil {
		t.Fatal(err)
	}
}

func TestAutoConfirmPendingIfEnabledRespectsTheSwitch(t *testing.T) {
	db := testDatabase(t)
	var saved settingspkg.AppSetting
	hadSetting := db.Where("setting_key = ?", documentpkg.AutoConfirmSettingKey).Take(&saved).Error == nil
	t.Cleanup(func() {
		if hadSetting {
			db.Save(&saved)
		} else {
			db.Where("setting_key = ?", documentpkg.AutoConfirmSettingKey).Delete(&settingspkg.AppSetting{})
		}
	})
	setSwitch := func(enabled bool) {
		value, _ := json.Marshal(documentpkg.AutoConfirmSetting{Enabled: enabled})
		if err := db.Save(&settingspkg.AppSetting{SettingKey: documentpkg.AutoConfirmSettingKey, Value: string(value), UpdatedBy: "test", UpdatedAt: time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
	}
	document, _ := createReviewDocument(t, db, map[string]string{})
	setFieldConfidence(t, db, document.ID, "order_no", "9/2569", 0.98)
	setFieldConfidence(t, db, document.ID, "issued_date", "2026-10-11", 0.98)
	db.Create(&modelpkg.Appointment{DocumentID: document.ID, FullName: "ดร.คนนอก คณะอื่น", NameMatchMethod: directorypkg.MatchMethodNotFound, BoundingBoxJSON: "null"})
	statusOf := func() modelpkg.Document {
		var current modelpkg.Document
		if err := db.First(&current, document.ID).Error; err != nil {
			t.Fatal(err)
		}
		return current
	}

	setSwitch(false)
	if _, err := documentpkg.AutoConfirmPendingIfEnabled(db); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(); got.Status != "REVIEW" {
		t.Fatalf("switch off must leave the document alone, got %s", got.Status)
	}

	setSwitch(true)
	if _, err := documentpkg.AutoConfirmPendingIfEnabled(db); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(); got.Status != "CONFIRMED" || got.ConfirmedBy != documentpkg.AutoConfirmActor {
		t.Fatalf("switch on must confirm a document held back only by an external name, got %s by %q", got.Status, got.ConfirmedBy)
	}
}

func TestAutoConfirmIsOnUntilSomeoneTurnsItOff(t *testing.T) {
	db := testDatabase(t)
	var saved settingspkg.AppSetting
	hadSetting := db.Where("setting_key = ?", documentpkg.AutoConfirmSettingKey).Take(&saved).Error == nil
	t.Cleanup(func() {
		if hadSetting {
			db.Save(&saved)
		} else {
			db.Where("setting_key = ?", documentpkg.AutoConfirmSettingKey).Delete(&settingspkg.AppSetting{})
		}
	})
	db.Where("setting_key = ?", documentpkg.AutoConfirmSettingKey).Delete(&settingspkg.AppSetting{})
	if enabled, err := documentpkg.AutoConfirmEnabled(db); err != nil || !enabled {
		t.Fatalf("a fresh install must auto-confirm, got %v, %v", enabled, err)
	}
	value, _ := json.Marshal(documentpkg.AutoConfirmSetting{Enabled: false})
	db.Save(&settingspkg.AppSetting{SettingKey: documentpkg.AutoConfirmSettingKey, Value: string(value), UpdatedBy: "test", UpdatedAt: time.Now()})
	if enabled, err := documentpkg.AutoConfirmEnabled(db); err != nil || enabled {
		t.Fatalf("an admin who turned it off must keep it off, got %v, %v", enabled, err)
	}
}
