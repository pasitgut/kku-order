package tests

import (
	"strings"
	"testing"
	"time"

	documentpkg "document-command-center/backend/internal/document"
	textutilpkg "document-command-center/backend/internal/textutil"
	thaipkg "document-command-center/backend/internal/thai"
)

func TestStructuredExtractionTagsEngineAndKeepsPageSizes(t *testing.T) {
	result := documentpkg.WorkerResult{Pages: []documentpkg.WorkerPage{{
		PageNo: 1, ImageWidth: 1654, ImageHeight: 2339, FullText: "คำสั่งแต่งตั้ง",
		Lines: []documentpkg.WorkerLine{{Text: "คำสั่งแต่งตั้ง", Confidence: 0.9}},
	}}}
	got := documentpkg.StructuredExtraction(result)
	if got.Engine != documentpkg.StructuredImportEngine {
		t.Fatalf("Engine = %q", got.Engine)
	}
	if len(got.Pages) != 1 || got.Pages[0].Width != 1654 || len(got.Pages[0].Lines) != 1 {
		t.Fatalf("Pages = %+v", got.Pages)
	}
	if got.Header.Subject.Confidence == nil {
		t.Fatal("structured values must carry the page average confidence so the threshold rule applies")
	}
}

func TestThaiDateTextRoundTripsThroughParser(t *testing.T) {
	d := time.Date(2026, 10, 1, 0, 0, 0, 0, time.Local)
	got := thaipkg.ParseThaiDate(thaipkg.ThaiDateText(&d))
	if got == nil || !got.Equal(d) {
		t.Fatalf("parseThaiDate(%q) = %v, want %v", thaipkg.ThaiDateText(&d), got, d)
	}
}

// structuredResult สร้างผลแบบเดียวกับที่ ocr_worker.py ส่งมาจาก CSV/XLSX:
// หนึ่งบรรทัดต่อแถว คอลัมน์คั่นด้วย tab และไม่มี bounding box
func structuredResult(rows ...[]string) documentpkg.WorkerResult {
	lines := make([]documentpkg.WorkerLine, 0, len(rows))
	texts := make([]string, 0, len(rows))
	for _, row := range rows {
		text := strings.Join(row, "\t")
		texts = append(texts, text)
		lines = append(lines, documentpkg.WorkerLine{Text: text, Confidence: 1, BoundingBox: []float64{}})
	}
	return documentpkg.WorkerResult{Pages: []documentpkg.WorkerPage{{PageNo: 1, FullText: strings.Join(texts, "\n"), Lines: lines}}}
}

func TestStructuredCSVRowsSplitIntoNamePositionAndRole(t *testing.T) {
	result := structuredResult(
		[]string{"คำสั่งคณะวิทยาการคอมพิวเตอร์ มหาวิทยาลัยขอนแก่น"},
		[]string{"ที่ 124/2568"},
		[]string{"เรื่อง แต่งตั้งคณะกรรมการพัฒนาหลักสูตร QA"},
		[]string{"ลำดับ", "ชื่อ", "ตำแหน่ง", "บทบาท"},
		[]string{"1", "นายสมชาย ใจดี", "รองศาสตราจารย์", "ประธานกรรมการ"},
		[]string{"2", "นางสาวสมหญิง รักเรียน", "ผู้ช่วยศาสตราจารย์", "กรรมการ"},
		[]string{"3", "นายทดสอบ ระบบ", "อาจารย์", "กรรมการและเลขานุการ"},
		[]string{"สั่ง ณ วันที่ 1 มกราคม พ.ศ. 2568"},
	)
	meta := documentpkg.ExtractCommandMetadata(result.Pages, documentpkg.JoinPageText(result.Pages))
	want := []struct{ name, position, role string }{
		{"นายสมชาย ใจดี", "รองศาสตราจารย์", "ประธานกรรมการ"},
		{"นางสาวสมหญิง รักเรียน", "ผู้ช่วยศาสตราจารย์", "กรรมการ"},
		{"นายทดสอบ ระบบ", "อาจารย์", "กรรมการและเลขานุการ"},
	}
	if len(meta.Appointments) != len(want) {
		t.Fatalf("appointments = %+v, want %d rows", meta.Appointments, len(want))
	}
	for i, w := range want {
		got := meta.Appointments[i]
		if got.FullName != w.name || got.Position != w.position || got.CommitteeRole != w.role {
			t.Errorf("row %d = {%q %q %q}, want {%q %q %q}", i+1, got.FullName, got.Position, got.CommitteeRole, w.name, w.position, w.role)
		}
	}
	if meta.Title != "แต่งตั้งคณะกรรมการพัฒนาหลักสูตร QA" {
		t.Errorf("title = %q, table text must not leak into it", meta.Title)
	}
	if strings.Contains(meta.SignerPosition, "บทบาท") || strings.Contains(meta.SignerPosition, "\t") {
		t.Errorf("signerPosition = %q, the table header is not a signer position", meta.SignerPosition)
	}
}

func TestStructuredRowsWithDottedIndexKeepDepartmentAndSplitColumns(t *testing.T) {
	result := structuredResult(
		[]string{"เรื่อง แต่งตั้งคณะกรรมการคอลัมน์ QA"},
		[]string{"1. คณะกรรมการอำนวยการ"},
		[]string{"1.1", "นายสมปอง ทดสอบคอลัมน์", "ผู้ช่วยศาสตราจารย์", "ประธานกรรมการ"},
		[]string{"1.2", "มาลี คอลัมน์สอง", "อาจารย์", "กรรมการและเลขานุการ"},
	)
	meta := documentpkg.ExtractCommandMetadata(result.Pages, documentpkg.JoinPageText(result.Pages))
	if len(meta.Appointments) != 2 {
		t.Fatalf("appointments = %+v", meta.Appointments)
	}
	first, second := meta.Appointments[0], meta.Appointments[1]
	if first.FullName != "นายสมปอง ทดสอบคอลัมน์" || first.Position != "ผู้ช่วยศาสตราจารย์" || first.CommitteeRole != "ประธานกรรมการ" || first.Department != "คณะกรรมการ อำนวยการ" {
		t.Errorf("first = %+v", first)
	}
	if second.FullName != "มาลี คอลัมน์สอง" || second.Position != "อาจารย์" || second.CommitteeRole != "กรรมการและเลขานุการ" {
		t.Errorf("second = %+v", second)
	}
}

func TestOCRRowsStillNeedDottedIndex(t *testing.T) {
	// แถวจาก OCR (มีพิกัด) ที่ขึ้นต้นด้วยเลขจำนวนเต็มเป็นย่อหน้าเนื้อความ ไม่ใช่รายชื่อ
	page := documentpkg.WorkerPage{PageNo: 1, Lines: []documentpkg.WorkerLine{
		{Text: "1 นายสมชาย ใจดี เป็นประธานกรรมการ", Confidence: 0.95, BoundingBox: []float64{10, 100, 500, 20}},
	}}
	meta := documentpkg.ExtractCommandMetadata([]documentpkg.WorkerPage{page}, page.Lines[0].Text)
	if len(meta.Appointments) != 0 {
		t.Fatalf("OCR row without a dotted index must stay a body line, got %+v", meta.Appointments)
	}
}

func TestExpiryAndEffectiveDatesNeedTheirOwnLabel(t *testing.T) {
	text := "เรื่อง แต่งตั้งคณะกรรมการ\nสั่ง ณ วันที่ 15 มกราคม พ.ศ. 2568"
	meta := documentpkg.ExtractCommandMetadata([]documentpkg.WorkerPage{{PageNo: 1, FullText: text}}, text)
	if meta.IssuedDate == nil || textutilpkg.FormatDate(meta.IssuedDate) != "2025-01-15" {
		t.Fatalf("issuedDate = %v", meta.IssuedDate)
	}
	if meta.ExpiryDate != nil {
		t.Errorf("expiryDate = %v, a document without an expiry label has no expiry", meta.ExpiryDate)
	}
	withExpiry := text + "\nหมดวาระ 31 ธันวาคม 2569"
	meta = documentpkg.ExtractCommandMetadata([]documentpkg.WorkerPage{{PageNo: 1, FullText: withExpiry}}, withExpiry)
	if textutilpkg.FormatDate(meta.ExpiryDate) != "2026-12-31" {
		t.Errorf("labelled expiry = %v", meta.ExpiryDate)
	}
}

func TestEffectiveDateDoesNotPickAnUnlabelledDate(t *testing.T) {
	// วันที่แรกในข้อความเป็นวันที่ของเอกสารอ้างอิง ไม่ใช่วันที่มีผล
	text := "ตามหนังสือ 3 มีนาคม 2567\nลงวันที่ 15 มกราคม 2568"
	meta := documentpkg.ExtractCommandMetadata([]documentpkg.WorkerPage{{PageNo: 1, FullText: text}}, text)
	if textutilpkg.FormatDate(meta.EffectiveDate) != textutilpkg.FormatDate(meta.IssuedDate) || textutilpkg.FormatDate(meta.IssuedDate) != "2025-01-15" {
		t.Fatalf("effective = %v issued = %v, an unlabelled order takes effect on its issue date", meta.EffectiveDate, meta.IssuedDate)
	}
}

// แถว ลำดับ | คณะกรรมการ... (มีแค่ลำดับกับหัวกลุ่ม) คือหัวฝ่าย ใช้กฎเดียวกับ parseDepartmentHeader ไม่ใช่รายชื่อคน
func TestTabularSectionHeaderRowIsADepartment(t *testing.T) {
	result := structuredResult(
		[]string{"เรื่อง แต่งตั้งคณะกรรมการจัดงาน"},
		[]string{"1", "คณะกรรมการอำนวยการ"},
		[]string{"1", "นายสมปอง ทดสอบ", "อาจารย์", "ประธานกรรมการ"},
		[]string{"2", "ฝ่ายสถานที่"},
		[]string{"1", "มาลี สอง", "อาจารย์", "กรรมการ"},
		[]string{"2", "นายเดี่ยว คนเดียว"},
	)
	meta := documentpkg.ExtractCommandMetadata(result.Pages, documentpkg.JoinPageText(result.Pages))
	want := []struct{ name, department string }{
		{"นายสมปอง ทดสอบ", "คณะกรรมการ อำนวยการ"},
		{"มาลี สอง", "ฝ่าย สถานที่"},
		{"นายเดี่ยว คนเดียว", "ฝ่าย สถานที่"},
	}
	if len(meta.Appointments) != len(want) {
		t.Fatalf("appointments = %+v, want %d people", meta.Appointments, len(want))
	}
	for i, w := range want {
		if got := meta.Appointments[i]; got.FullName != w.name || got.Department != w.department {
			t.Errorf("row %d = {%q %q}, want {%q %q}", i+1, got.FullName, got.Department, w.name, w.department)
		}
	}
}
