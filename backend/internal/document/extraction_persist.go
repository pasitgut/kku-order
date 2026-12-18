package document

import (
	directorypkg "document-command-center/backend/internal/directory"
	extractionpkg "document-command-center/backend/internal/extraction"

	// ขนาดคอลัมน์ตาม struct ใน main.go (Document, Appointment)
	"encoding/json"
	"math"
	"strconv"
	"strings"

	modelpkg "document-command-center/backend/internal/model"
	textutilpkg "document-command-center/backend/internal/textutil"
	thaipkg "document-command-center/backend/internal/thai"
)

const (
	ColLimitAppointmentFullName    = 500
	ColLimitAppointmentPosition    = 255
	ColLimitAppointmentRole        = 255
	ColLimitAppointmentDept        = 500
	ColLimitDocumentOrderNo        = 100
	ColLimitDocumentTitle          = 500
	ColLimitDocumentCommittee      = 500
	ColLimitDocumentIssuingUnit    = 255
	ColLimitDocumentSignerName     = 500
	ColLimitDocumentSignerPosition = 255
	ColLimitDocumentOrderType      = 50
)

// extractionRecords คือแถวที่จะเขียนลงฐานข้อมูลจาก ExtractionResult หนึ่งชุด
type ExtractionRecords struct {
	Fields            []modelpkg.ExtractedField
	Appointments      []modelpkg.Appointment
	OCRPages          []modelpkg.OCRPage
	OCRLines          []modelpkg.OCRLine
	References        []modelpkg.DocumentReference
	Updates           map[string]any
	AverageConfidence float32
	MissingConfidence bool
	LowConfidence     bool
}

// pageSize คือขนาดภาพของหน้าเป็นพิกเซล ใช้แปลงกรอบแบบ normalized เป็นพิกเซล
type pageSize struct {
	width  float64
	height float64
}

// pageSizes แยกตามหมายเลขหน้า หน้าที่ไม่รู้ขนาดใช้ 1x1 (กรอบยังคงเป็นค่า normalized)
type pageSizes map[int]pageSize

func newPageSizes(pages []extractionpkg.ExtractedPage) pageSizes {
	sizes := make(pageSizes, len(pages))
	for _, p := range pages {
		sizes[p.Page] = effectivePageSize(p)
	}
	return sizes
}

func effectivePageSize(p extractionpkg.ExtractedPage) pageSize {
	if p.Width <= 0 || p.Height <= 0 {
		return pageSize{width: 1, height: 1}
	}
	return pageSize{width: float64(p.Width), height: float64(p.Height)}
}

func (s pageSizes) of(page int) pageSize {
	if size, ok := s[page]; ok {
		return size
	}
	return pageSize{width: 1, height: 1}
}

// firstBoxJSON แปลงกรอบแรกเป็น [left, top, width, height] ตามพิกเซลของหน้าที่กรอบอยู่ (UI อ่านรูปแบบนี้)
func (s pageSizes) firstBoxJSON(boxes []extractionpkg.Box) string {
	if len(boxes) == 0 {
		return "[]"
	}
	box := boxes[0]
	size := s.of(box.Page)
	values := []float64{
		roundTwoDecimals(box.X0 * size.width),
		roundTwoDecimals(box.Y0 * size.height),
		roundTwoDecimals((box.X1 - box.X0) * size.width),
		roundTwoDecimals((box.Y1 - box.Y0) * size.height),
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func roundTwoDecimals(value float64) float64 {
	return math.Round(value*100) / 100
}

// personLabel ใช้แสดงแถวในรายการ blocker: กรรมการโดยตำแหน่งที่ไม่มีชื่อแสดงเป็นตำแหน่ง
func PersonLabel(a modelpkg.Appointment) string {
	if strings.TrimSpace(a.FullName) != "" {
		return a.FullName
	}
	return a.Position + " (โดยตำแหน่ง)"
}

// buildExtractionRecords แปลง ExtractionResult เป็นแถวที่จะเขียน ไม่แตะ DB
func BuildExtractionRecords(result extractionpkg.ExtractionResult, threshold float64) ExtractionRecords {
	rec := ExtractionRecords{Updates: map[string]any{}}
	var sum float32
	var count int
	sizes := newPageSizes(result.Pages)

	// นับความมั่นใจเฉพาะค่าที่ไม่ว่าง (spec: Department และ Duty ไม่นับ)
	track := func(v extractionpkg.ExtractedValue) {
		if strings.TrimSpace(v.Text) == "" {
			return
		}
		if v.Confidence == nil {
			rec.MissingConfidence = true
			return
		}
		sum += *v.Confidence
		count++
		if float64(*v.Confidence) < threshold {
			rec.LowConfidence = true
		}
	}

	h := result.Header

	refTexts := make([]string, 0, len(h.References))
	for _, ref := range h.References {
		track(ref)
		if strings.TrimSpace(ref.Text) == "" {
			continue
		}
		refTexts = append(refTexts, ref.Text)
		rec.References = append(rec.References, modelpkg.DocumentReference{
			ReferenceType:   "ADDITIONAL_REFERENCE",
			ReferenceText:   ref.Text,
			PageNo:          pageOf(ref),
			BoundingBoxJSON: sizes.firstBoxJSON(ref.Boxes),
		})
	}

	// ทุกคีย์มีแถวเสมอ แม้ค่าว่าง เพื่อให้ผู้ตรวจพิมพ์ค่าที่ OCR พลาดได้ (ข้อยกเว้นของ controller)
	// ค่าว่างไม่นับเข้าเกณฑ์ความมั่นใจ (track ข้ามค่าว่างอยู่แล้ว)
	for _, item := range []struct {
		key, label string
		v          extractionpkg.ExtractedValue
	}{
		{"order_no", "เลขที่คำสั่ง", h.OrderNo},
		{"committee_name", "ชื่อเรื่อง/ชื่อคณะกรรมการ", h.Subject},
		{"issued_by", "ออกโดย", h.IssuedBy},
		{"issued_date", "วันที่ออกคำสั่ง", h.Date},
		{"effective_date", "วันที่มีผล", h.EffectiveDate},
		{"expiry_date", "วันที่สิ้นสุด", h.ExpiryDate},
		{"signer_name", "ผู้ลงนาม", h.Signer},
		{"signer_position", "ตำแหน่งผู้ลงนาม", extractionpkg.ExtractedValue{}},
	} {
		track(item.v)
		rec.Fields = append(rec.Fields, fieldRow(item.key, item.label, headerFieldValue(item.key, item.v.Text), item.v, sizes))
	}
	// อ้างอิงแต่ละรายการถูกนับความมั่นใจไปแล้วด้านบน แถวรวมนี้จึงไม่นับซ้ำ
	rec.Fields = append(rec.Fields, fieldRow("additional_references", "เอกสารอ้างอิง", strings.Join(refTexts, "\n"), extractionpkg.ExtractedValue{Text: strings.Join(refTexts, "\n")}, sizes))

	// คีย์ที่ UI อ่าน (order_type, order_year_be) ได้มาจากค่าในส่วนหัว และใช้กรอบเดียวกับค่าต้นทาง
	orderType := ""
	if strings.TrimSpace(h.IssuedBy.Text) != "" {
		orderType = inferOrderType(h.IssuedBy.Text)
	}
	rec.Fields = append(rec.Fields, fieldRow("order_type", "ประเภทเอกสาร", orderType, h.IssuedBy, sizes))
	issuer := OrderIssuer(h.IssuedBy.Text)
	rec.Fields = append(rec.Fields, fieldRow(IssuingUnitKey, issuingUnitLabel, issuer, h.IssuedBy, sizes))
	orderYear := ""
	if year := findOrderYear(h.OrderNo.Text); year != 0 {
		orderYear = strconv.Itoa(year)
	}
	yearRow := fieldRow("order_year_be", "ปีที่ออกคำสั่ง (พ.ศ.)", orderYear, h.OrderNo, sizes)
	yearRow.FieldType = "number"
	rec.Fields = append(rec.Fields, yearRow)

	rec.Updates["order_no"] = textutilpkg.TruncateRunes(h.OrderNo.Text, ColLimitDocumentOrderNo)
	rec.Updates["title"] = textutilpkg.TruncateRunes(h.Subject.Text, ColLimitDocumentTitle)
	rec.Updates["committee"] = textutilpkg.TruncateRunes(h.IssuedBy.Text, ColLimitDocumentCommittee)
	rec.Updates["signer_name"] = textutilpkg.TruncateRunes(h.Signer.Text, ColLimitDocumentSignerName)
	rec.Updates["additional_refs"] = strings.Join(refTexts, "\n")
	rec.Updates["order_type"] = orderType
	rec.Updates["issuing_unit"] = issuer
	rec.Updates["order_year_be"] = findOrderYear(h.OrderNo.Text)
	rec.Updates["issued_date"] = parseThaiDateOrNil(h.Date.Text)
	rec.Updates["effective_date"] = parseThaiDateOrNil(h.EffectiveDate.Text)
	// "ตั้งแต่บัดนี้เป็นต้นไป" มีผลตั้งแต่วันที่ออกคำสั่ง
	if thaipkg.IsFromNow(h.EffectiveDate.Text) {
		rec.Updates["effective_date"] = rec.Updates["issued_date"]
	}
	if expiry, _ := thaipkg.ParseDateForField("expiry_date", h.ExpiryDate.Text); expiry != nil {
		rec.Updates["expiry_date"] = *expiry
	} else {
		rec.Updates["expiry_date"] = nil
	}

	for _, g := range result.Groups {
		dept := textutilpkg.TruncateRunes(g.Department.Text, ColLimitAppointmentDept)
		for _, m := range g.Members {
			track(m.Prefix)
			track(m.Name)
			track(m.Position)
			track(m.Role)
			// กรอบของสมาชิกที่ชื่อว่าง (กรรมการโดยตำแหน่ง) ใช้กรอบของตำแหน่งแทน
			box := m.Name
			if len(box.Boxes) == 0 {
				box = m.Position
			}
			// ตำแหน่งวิชาการที่ติดมากับชื่อย้ายไปช่องตำแหน่ง ทุกแถวจึงหน้าตาเหมือนกัน
			fullName, position := directorypkg.NameAndPosition(m.Prefix.Text+" "+m.Name.Text, m.Position.Text)
			role := m.Role.Text
			if fullName == "" {
				// แถวโดยตำแหน่ง: OCR มักติด "… เป็นประธานกรรมการ" มาท้ายตำแหน่ง แยกออกเป็นบทบาท
				var tail string
				position, tail = directorypkg.SplitExOfficioPosition(position)
				if strings.TrimSpace(role) == "" {
					role = tail
				}
			}
			rec.Appointments = append(rec.Appointments, modelpkg.Appointment{
				FullName:         textutilpkg.TruncateRunes(fullName, ColLimitAppointmentFullName),
				Position:         textutilpkg.TruncateRunes(position, ColLimitAppointmentPosition),
				CommitteeRole:    textutilpkg.TruncateRunes(role, ColLimitAppointmentRole),
				Department:       dept,
				Responsibilities: g.Duty.Text,
				NameMatchMethod:  matchMethodFor(m.ExOfficio),
				Confidence:       minPresentConfidence(m.Prefix, m.Name, m.Position, m.Role),
				PageNo:           pageOf(box),
				BoundingBoxJSON:  sizes.firstBoxJSON(box.Boxes),
			})
		}
	}

	var allLines []string
	for _, p := range result.Pages {
		pageTexts := make([]string, 0, len(p.Lines))
		for i, line := range p.Lines {
			pageTexts = append(pageTexts, line.Text)
			rec.OCRLines = append(rec.OCRLines, modelpkg.OCRLine{
				PageNo:          p.Page,
				LineIndex:       i,
				Text:            line.Text,
				Confidence:      confidenceOf(line),
				BoundingBoxJSON: sizes.firstBoxJSON(line.Boxes),
			})
		}
		allLines = append(allLines, pageTexts...)
		size := effectivePageSize(p)
		rec.OCRPages = append(rec.OCRPages, modelpkg.OCRPage{
			PageNo:      p.Page,
			ImageWidth:  int(size.width),
			ImageHeight: int(size.height),
			RawText:     strings.Join(pageTexts, "\n"),
			Status:      "COMPLETED",
		})
	}
	rec.Updates["ocr_text"] = strings.Join(allLines, "\n")
	rec.Updates["ocr_provider"] = result.Engine

	if count > 0 {
		rec.AverageConfidence = sum / float32(count)
	}
	rec.Updates["confidence"] = rec.AverageConfidence
	rec.Updates["page_count"] = len(result.Pages)
	rec.Updates["person_count"] = len(rec.Appointments)
	return rec
}

// extractionStatus ตาม spec: ไม่มีค่าความมั่นใจ หรือ needsReview เดิมที่ threshold ให้ NEEDS_REVIEW
func ExtractionStatus(rec ExtractionRecords, threshold float64) (string, string) {
	if rec.MissingConfidence || extractionpkg.NeedsReview(rec.AverageConfidence, rec.LowConfidence, threshold) {
		return "NEEDS_REVIEW", "EXTRACTED"
	}
	return "REVIEW", "EXTRACTED"
}

// minPresentConfidence คือค่าต่ำสุดของค่าที่ไม่ว่างและมีความมั่นใจ ใช้เป็นความมั่นใจของแถว
func minPresentConfidence(values ...extractionpkg.ExtractedValue) float32 {
	var lowest float32
	found := false
	for _, v := range values {
		if strings.TrimSpace(v.Text) == "" || v.Confidence == nil {
			continue
		}
		if !found || *v.Confidence < lowest {
			lowest = *v.Confidence
			found = true
		}
	}
	return lowest
}

// fieldRow สร้างแถวฟิลด์: value คือค่าที่แสดง, src คือค่าต้นทางที่ให้ความมั่นใจ/กรอบ/ข้อความอ้างอิง
func fieldRow(key, label, value string, src extractionpkg.ExtractedValue, sizes pageSizes) modelpkg.ExtractedField {
	return modelpkg.ExtractedField{
		FieldKey:        key,
		FieldLabel:      label,
		Value:           value,
		SourceText:      src.Text,
		Confidence:      confidenceOf(src),
		PageNo:          pageOf(src),
		BoundingBoxJSON: sizes.firstBoxJSON(src.Boxes),
	}
}

func confidenceOf(v extractionpkg.ExtractedValue) float32 {
	if v.Confidence == nil {
		return 0
	}
	return *v.Confidence
}

func pageOf(v extractionpkg.ExtractedValue) int {
	if len(v.Boxes) > 0 {
		return v.Boxes[0].Page
	}
	return 0
}

func matchMethodFor(exOfficio bool) string {
	if exOfficio {
		return directorypkg.MatchMethodExOfficio
	}
	return ""
}

// headerFieldValue เก็บวันที่ที่อ่านออกเป็น YYYY-MM-DD ส่วนข้อความต้นฉบับอยู่ใน SourceText
// วันที่ที่อ่านไม่ออก และคำว่า "บัดนี้" เก็บตามข้อความเดิมไว้ให้ผู้ตรวจและรายงาน
func headerFieldValue(key, text string) string {
	if _, isDate := thaipkg.DateFieldLabels[key]; !isDate || thaipkg.IsFromNow(text) {
		return text
	}
	if parsed, ok := thaipkg.ParseDateForField(key, text); ok && parsed != nil {
		return parsed.Format("2006-01-02")
	}
	return text
}

func parseThaiDateOrNil(text string) any {
	if t := thaipkg.ParseThaiDate(text); t != nil {
		return *t
	}
	return nil
}
