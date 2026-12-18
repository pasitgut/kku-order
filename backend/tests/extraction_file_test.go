package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	documentpkg "document-command-center/backend/internal/document"
	extractionpkg "document-command-center/backend/internal/extraction"
	modelpkg "document-command-center/backend/internal/model"
)

func TestExtractionFileRoundTripAndValidation(t *testing.T) {
	dir := t.TempDir()
	snapshot := documentpkg.ExtractionFile{DocumentID: 42, Result: extractionpkg.ExtractionResult{Engine: "test"}, Fields: []modelpkg.ExtractedField{{FieldKey: "title", Value: "คำสั่ง"}}}
	path, err := documentpkg.WriteExtractionFile(filepath.Join(dir, "original.pdf"), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	got, err := documentpkg.ReadExtractionFile(path, 42)
	if err != nil || got.Result.Engine != "test" || len(got.Fields) != 1 || got.Fields[0].Value != "คำสั่ง" {
		t.Fatalf("snapshot = %#v, error = %v", got, err)
	}
	if _, err := documentpkg.ReadExtractionFile(path, 43); err == nil {
		t.Fatal("accepted another document's extraction")
	}
	if err := os.WriteFile(path, []byte(`{"version":2,"documentId":42}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := documentpkg.ReadExtractionFile(path, 42); err == nil {
		t.Fatal("accepted an unsupported version")
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := documentpkg.ReadExtractionFile(path, 42); err == nil {
		t.Fatal("accepted invalid JSON")
	}
}

func TestExtractionOCRAndSearchFromFile(t *testing.T) {
	result := extractionpkg.ExtractionResult{Pages: []extractionpkg.ExtractedPage{{Page: 1, Width: 100, Height: 100, Lines: []extractionpkg.ExtractedValue{{Text: "ข้อความ OCR"}}}}}
	records := documentpkg.BuildExtractionRecords(result, 0)
	text, pages := documentpkg.ExtractionOCR(records, 42)
	if text != "ข้อความ OCR" || len(pages) != 1 || len(pages[0].Lines) != 1 || pages[0].Lines[0].Text != text {
		t.Fatalf("text = %q, pages = %#v", text, pages)
	}
	path, err := documentpkg.WriteExtractionFile(filepath.Join(t.TempDir(), "original.pdf"), documentpkg.ExtractionFile{DocumentID: 42, Result: result, OCRText: text, OCRPages: pages})
	if err != nil {
		t.Fatal(err)
	}
	got, err := documentpkg.IndexedOCRText(path, 42, false)
	if err != nil || !strings.Contains(got, "ข้อความ") {
		t.Fatalf("search text = %q, error = %v", got, err)
	}
	if _, err := documentpkg.IndexedOCRText(path, 43, false); err == nil {
		t.Fatal("accepted a different document ID from cache")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := documentpkg.IndexedOCRText(path, 42, false); err == nil {
		t.Fatal("accepted a missing cached file")
	}
}

func TestExtractionFileDoesNotLeavePartialFile(t *testing.T) {
	dir := t.TempDir()
	documentPath := filepath.Join(dir, "original.pdf")
	_, err := documentpkg.WriteExtractionFile(documentPath, documentpkg.ExtractionFile{DocumentID: 9, Updates: map[string]any{"invalid": make(chan int)}})
	if err == nil {
		t.Fatal("expected encoding to fail")
	}
	files, err := os.ReadDir(documentpkg.ExtractionDirectory(documentPath, 9))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("partial files remain: %v", files)
	}
}

func TestExtractionPreviewKeepsDocumentIdentityAndAssignsStableIDs(t *testing.T) {
	doc := modelpkg.Document{ID: 42, Title: "เดิม", ContentState: "UNSAVED"}
	snapshot := documentpkg.ExtractionFile{
		DocumentID:   42,
		Fields:       []modelpkg.ExtractedField{{FieldKey: "order_no", Value: "123"}},
		Appointments: []modelpkg.Appointment{{FullName: "สมชาย"}},
		Updates:      map[string]any{"title": "คำสั่งใหม่", "order_no": "123", "order_year_be": 2569},
	}
	if err := documentpkg.ApplyExtractionPreview(&doc, snapshot, "test.json"); err != nil {
		t.Fatal(err)
	}
	if doc.ID != 42 || doc.Title != "คำสั่งใหม่" || doc.OrderNo != "123" || doc.OrderYearBE != 2569 || len(doc.Fields) != 1 || doc.Fields[0].ID != 1 || len(doc.Appointments) != 1 || doc.Appointments[0].ID != 1 || doc.ExtractionVersion != documentpkg.ExtractionVersion("test.json") {
		t.Fatalf("preview = %#v", doc)
	}
	if documentpkg.ExtractionVersion("test.json") == documentpkg.ExtractionVersion("other.json") {
		t.Fatal("different snapshots have the same version")
	}
}

func TestUnsavedExtractionSearchIncludesFieldsAndPeople(t *testing.T) {
	path, err := documentpkg.WriteExtractionFile(filepath.Join(t.TempDir(), "original.pdf"), documentpkg.ExtractionFile{DocumentID: 5, Fields: []modelpkg.ExtractedField{{Value: "123/2569"}}, Appointments: []modelpkg.Appointment{{FullName: "สมชาย ทดสอบ"}}})
	if err != nil {
		t.Fatal(err)
	}
	text, err := documentpkg.IndexedOCRText(path, 5, true)
	if err != nil || !strings.Contains(text, "123/2569") || !strings.Contains(text, "สมชาย") {
		t.Fatalf("text = %q, error = %v", text, err)
	}
}
