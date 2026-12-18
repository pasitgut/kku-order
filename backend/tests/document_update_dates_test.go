package tests

import (
	"bytes"

	apipkg "document-command-center/backend/internal/api"
	databasepkg "document-command-center/backend/internal/database"
	directorypkg "document-command-center/backend/internal/directory"
	documentpkg "document-command-center/backend/internal/document"

	// testDatabase connects to a real MySQL when DOCFLOW_TEST_DSN is set, and skips otherwise.
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	modelpkg "document-command-center/backend/internal/model"
)

func testDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("DOCFLOW_TEST_DSN")
	if dsn == "" {
		t.Skip("set DOCFLOW_TEST_DSN to run database-backed tests")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := databasepkg.MigrateDatabase(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func createReviewDocument(t *testing.T, db *gorm.DB, fields map[string]string) (modelpkg.Document, map[string]uint) {
	t.Helper()
	title := "ทดสอบวันที่-" + time.Now().Format("150405.000000000")
	now := time.Now()
	document := modelpkg.Document{Title: title, OriginalFilename: title + ".pdf", StoragePath: "/tmp/" + title + ".pdf", SourceType: "pdf", MimeType: "application/pdf", Status: "REVIEW", ProcessingStage: "COMPLETED", FileHash: title, ImportSource: "UPLOAD", ImportedBy: "tester", QualityProfile: "STANDARD", CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&document).Error; err != nil {
		t.Fatal(err)
	}
	// MySQL ปัด DATETIME(3) เป็นมิลลิวินาที ค่าที่ใช้ทำ optimistic lock ต้องเป็นค่าที่อ่านกลับจากฐาน ไม่ใช่ time.Now()
	if err := db.First(&document, document.ID).Error; err != nil {
		t.Fatal(err)
	}
	ids := map[string]uint{}
	for key, value := range fields {
		field := modelpkg.ExtractedField{DocumentID: document.ID, FieldKey: key, FieldLabel: key, FieldType: "date", Value: value, SourceText: value, BoundingBoxJSON: "null"}
		if err := db.Create(&field).Error; err != nil {
			t.Fatal(err)
		}
		ids[key] = field.ID
	}
	return document, ids
}

func patchDocument(t *testing.T, db *gorm.DB, id uint, body any) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.PATCH("/api/v1/documents/:id", apipkg.UpdateDocument(db))
	payload, _ := json.Marshal(body)
	request := httptest.NewRequest(http.MethodPatch, "/api/v1/documents/"+strconv.FormatUint(uint64(id), 10), bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

// Saving a document whose OCR dates are Thai text used to fail with
// "วันที่ต้องอยู่ในรูปแบบ YYYY-MM-DD" even when nothing was edited.
func TestSavingThaiDatesIsNeverRejected(t *testing.T) {
	db := testDatabase(t)
	document, ids := createReviewDocument(t, db, map[string]string{
		"issued_date":    "8 กันยายน 2566",
		"effective_date": "ตั้งแต่บัดนี้เป็นต้นไป",
		"expiry_date":    "ไม่ระบุ",
	})
	fields := []map[string]any{}
	for key, id := range ids {
		var field modelpkg.ExtractedField
		db.First(&field, id)
		fields = append(fields, map[string]any{"id": id, "fieldKey": key, "value": field.Value})
	}
	response := patchDocument(t, db, document.ID, map[string]any{"fields": fields})
	if response.Code != http.StatusOK {
		t.Fatalf("save status = %d body = %s", response.Code, response.Body.String())
	}
	var saved modelpkg.Document
	if err := db.First(&saved, document.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.IssuedDate == nil || saved.IssuedDate.Format("2006-01-02") != "2023-09-08" {
		t.Fatalf("issued date = %v", saved.IssuedDate)
	}
	if saved.EffectiveDate == nil || saved.EffectiveDate.Format("2006-01-02") != "2023-09-08" {
		t.Fatalf("'from now' should take effect on the issue date, got %v", saved.EffectiveDate)
	}
	if saved.ExpiryDate != nil {
		t.Fatalf("an unreadable expiry must not invent a date, got %v", saved.ExpiryDate)
	}
	var expiry modelpkg.ExtractedField
	db.First(&expiry, ids["expiry_date"])
	if expiry.Value != "ไม่ระบุ" {
		t.Fatalf("the unreadable text must be kept for the reviewer, got %q", expiry.Value)
	}
}

func TestOverlongTextIsTrimmedInsteadOfFailingTheSave(t *testing.T) {
	db := testDatabase(t)
	document, _ := createReviewDocument(t, db, map[string]string{})
	long := ""
	for len([]rune(long)) < 300 {
		long += "ตำแหน่งยาวมาก"
	}
	response := patchDocument(t, db, document.ID, map[string]any{"fields": []map[string]any{{"fieldKey": "signer_position", "value": long}, {"fieldKey": "order_year_be", "value": "พ.ศ. ๒๕๖๙"}}})
	if response.Code != http.StatusOK {
		t.Fatalf("save status = %d body = %s", response.Code, response.Body.String())
	}
	var saved modelpkg.Document
	db.First(&saved, document.ID)
	if len([]rune(saved.SignerPosition)) > documentpkg.ColLimitDocumentSignerPosition {
		t.Fatalf("signer position kept %d characters", len([]rune(saved.SignerPosition)))
	}
	if saved.OrderYearBE != 2569 {
		t.Fatalf("order year = %d", saved.OrderYearBE)
	}
}

func confirmRequest(t *testing.T, db *gorm.DB, id uint) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/api/v1/documents/:id/confirm", apipkg.ConfirmDocument(db))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/documents/"+strconv.FormatUint(uint64(id), 10)+"/confirm", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestConfirmAsksForADateItCannotRead(t *testing.T) {
	db := testDatabase(t)
	document, _ := createReviewDocument(t, db, map[string]string{"issued_date": "8 กันยายน 2566", "expiry_date": "สิ้นปีงบ"})
	response := confirmRequest(t, db, document.ID)
	if response.Code != http.StatusConflict || !bytes.Contains(response.Body.Bytes(), []byte("สิ้นปีงบ")) {
		t.Fatalf("confirm status = %d body = %s", response.Code, response.Body.String())
	}
}

// Names the system could not link are kept as written in the order; they do
// not stop the reviewer confirming, and confirming counts every name as checked.
func TestConfirmWithUnlinkedNamesMarksEveryNameChecked(t *testing.T) {
	db := testDatabase(t)
	document, _ := createReviewDocument(t, db, map[string]string{"issued_date": "8 กันยายน 2566"})
	row := modelpkg.Appointment{DocumentID: document.ID, FullName: "ดร.วิไล ศรีสุข", NameMatchMethod: directorypkg.MatchMethodNotFound, BoundingBoxJSON: "null"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	response := confirmRequest(t, db, document.ID)
	if response.Code != http.StatusOK {
		t.Fatalf("confirm status = %d body = %s", response.Code, response.Body.String())
	}
	db.First(&row, row.ID)
	if !row.Verified {
		t.Fatal("confirming should mark every name in the order as checked")
	}
}

// การยืนยันและการยืนยันอัตโนมัติอ่านวันที่จากแถวฟิลด์ issued_date วันที่ที่ส่งมาใน
// issuedDate ระดับบนสุดจึงต้องลงแถวนั้นด้วย ไม่ใช่ลงแค่คอลัมน์
func TestTopLevelDatesAlsoUpdateTheFieldRows(t *testing.T) {
	db := testDatabase(t)
	document, ids := createReviewDocument(t, db, map[string]string{"issued_date": "2025-03-15", "expiry_date": "2026-03-15"})
	response := patchDocument(t, db, document.ID, map[string]any{"issuedDate": "2025-03-16", "expiryDate": ""})
	if response.Code != http.StatusOK {
		t.Fatalf("save status = %d body = %s", response.Code, response.Body.String())
	}
	for key, want := range map[string]string{"issued_date": "2025-03-16", "expiry_date": ""} {
		var field modelpkg.ExtractedField
		db.First(&field, ids[key])
		if field.Value != want {
			t.Errorf("%s field = %q, want %q", key, field.Value, want)
		}
	}
	// วันที่ที่ส่งมาทั้งสองทางใช้ค่าจากรายการฟิลด์ ซึ่งเป็นค่าที่หน้าตรวจสอบแสดงอยู่
	response = patchDocument(t, db, document.ID, map[string]any{"issuedDate": "2025-03-17", "fields": []map[string]any{{"id": ids["issued_date"], "fieldKey": "issued_date", "value": "2025-03-18"}}})
	if response.Code != http.StatusOK {
		t.Fatalf("save status = %d body = %s", response.Code, response.Body.String())
	}
	var field modelpkg.ExtractedField
	db.First(&field, ids["issued_date"])
	if field.Value != "2025-03-18" {
		t.Errorf("issued_date field = %q, want the field list value", field.Value)
	}
}
