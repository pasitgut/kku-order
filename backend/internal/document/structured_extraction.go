package document

import (
	"strings"

	extractionpkg "document-command-center/backend/internal/extraction"
	thaipkg "document-command-center/backend/internal/thai"
)

const StructuredImportEngine = "structured-import"

// structuredExtraction แปลงผลของ ocr_worker.py (DOCX/XLSX/CSV) เป็น ExtractionResult
// ใช้ extractCommandMetadata แบบไม่มี profile และตั้งความมั่นใจของทุกค่าเป็นค่าเฉลี่ยของเอกสาร
// เพื่อให้กฎ NEEDS_REVIEW ตาม threshold ยังใช้ได้เหมือนเดิม
// เอนจินเดิม committee = ชื่อเรื่อง จึงตั้ง IssuedBy = title
func StructuredExtraction(result WorkerResult) extractionpkg.ExtractionResult {
	pages := result.Pages
	meta := ExtractCommandMetadata(pages, JoinPageText(pages))
	avg := averageOCRConfidence(pages)
	val := func(text string) extractionpkg.ExtractedValue {
		c := avg
		return extractionpkg.ExtractedValue{Text: text, Confidence: &c}
	}

	out := extractionpkg.ExtractionResult{
		Engine: StructuredImportEngine,
		Header: extractionpkg.ExtractedHeader{
			OrderNo:       val(meta.OrderNo),
			Subject:       val(meta.Title),
			IssuedBy:      val(meta.Title),
			Date:          val(thaipkg.ThaiDateText(meta.IssuedDate)),
			EffectiveDate: val(thaipkg.ThaiDateText(meta.EffectiveDate)),
			ExpiryDate:    val(thaipkg.ThaiDateText(meta.ExpiryDate)),
			Signer:        val(meta.Signer),
		},
	}
	if meta.AdditionalRefs != "" {
		out.Header.References = []extractionpkg.ExtractedValue{val(meta.AdditionalRefs)}
	}
	for _, a := range meta.Appointments {
		out.Groups = append(out.Groups, extractionpkg.ExtractedGroup{
			Department: val(a.Department),
			Duty:       val(a.Responsibilities),
			Members: []extractionpkg.ExtractedMember{{
				Name:      val(a.FullName),
				Position:  val(a.Position),
				Role:      val(a.CommitteeRole),
				ExOfficio: strings.TrimSpace(a.FullName) == "" && strings.TrimSpace(a.Position) != "",
			}},
		})
	}
	for _, p := range pages {
		page := extractionpkg.ExtractedPage{Page: p.PageNo, Width: p.ImageWidth, Height: p.ImageHeight}
		for _, line := range p.Lines {
			conf := line.Confidence
			page.Lines = append(page.Lines, extractionpkg.ExtractedValue{Text: line.Text, Confidence: &conf})
		}
		out.Pages = append(out.Pages, page)
	}
	return out
}

func JoinPageText(pages []WorkerPage) string {
	texts := make([]string, 0, len(pages))
	for _, p := range pages {
		texts = append(texts, p.FullText)
	}
	return strings.TrimSpace(strings.Join(texts, "\n"))
}
