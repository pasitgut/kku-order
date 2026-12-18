package document

import (
	"context"
	"errors"
	"strings"
	"time"

	extractionpkg "document-command-center/backend/internal/extraction"
	modelpkg "document-command-center/backend/internal/model"
	settingspkg "document-command-center/backend/internal/settings"
)

type extractionJobs interface {
	Claim(id uint, now time.Time) (modelpkg.Document, bool, error)
	SaveExtraction(doc *modelpkg.Document, result extractionpkg.ExtractionResult, started time.Time) error
	SaveStructured(doc *modelpkg.Document, result WorkerResult, started time.Time) error
	MarkRetry(doc *modelpkg.Document, plan FailurePlan) error
	MarkFailed(doc *modelpkg.Document, failure extractionpkg.ExtractError, started time.Time) error
	DueForQueue(now time.Time, startup bool) ([]uint, error)
}

// staleBefore คืนเวลาที่ EXTRACTING/PREPARING เก่ากว่านี้ถือว่าค้าง
// ตอน startup ทุกแถวที่ค้างถือว่าค้าง จึงคืนเวลาในอนาคต
func StaleBefore(now time.Time, timeout time.Duration, startup bool) time.Time {
	if startup {
		return now.Add(time.Hour * 24 * 365)
	}
	return now.Add(-(timeout + 2*time.Minute))
}

// Enqueue ส่ง id เข้าคิวแบบไม่บล็อก ถ้าคิวเต็มปล่อยให้ Sweep หยิบภายหลัง
func (p *DocumentProcessor) Enqueue(documentID uint) {
	select {
	case p.Queue <- documentID:
	default:
		p.Logger.Printf("ocr queue full, document %d will be picked up by sweep", documentID)
	}
}

// Start เปิด worker เท่ากับ ocrConfig.Concurrency และหยุดเมื่อ ctx ยกเลิก
func (p *DocumentProcessor) Start(ctx context.Context) {
	n := p.OCRConfig.Concurrency
	if n < 1 {
		n = 1
	}
	for i := 0; i < n; i++ {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case id := <-p.Queue:
					p.ProcessOne(ctx, id)
				}
			}
		}()
	}
}

// Sweep ทำงานทุก 1 นาทีจาก cron
func (p *DocumentProcessor) Sweep() {
	ids, err := p.Jobs.DueForQueue(p.Now(), false)
	if err != nil {
		p.Logger.Printf("sweep failed: %v", err)
		return
	}
	for _, id := range ids {
		p.Enqueue(id)
	}
}

// Recover ทำตอนเริ่มระบบ: งานที่ค้างทุกชนิดถูกหยิบกลับเข้าคิว
func (p *DocumentProcessor) Recover() {
	ids, err := p.Jobs.DueForQueue(p.Now(), true)
	if err != nil {
		p.Logger.Printf("recover failed: %v", err)
		return
	}
	for _, id := range ids {
		p.Enqueue(id)
	}
}

func (p *DocumentProcessor) ProcessOne(ctx context.Context, id uint) {
	now := p.Now()
	doc, ok, err := p.Jobs.Claim(id, now)
	if err != nil {
		p.Logger.Printf("claim document %d: %v", id, err)
		return
	}
	if !ok {
		return
	}
	started := now

	if !strings.EqualFold(doc.SourceType, "pdf") {
		result, err := p.ImportStructured(ctx, doc.StoragePath, doc.SourceType)
		if err != nil {
			p.markExtractionFailed(doc, extractionpkg.ExtractError{Message: "อ่านไฟล์ไม่สำเร็จ: " + err.Error()}, started)
			return
		}
		if err := p.Jobs.SaveStructured(&doc, result, started); err != nil {
			p.markExtractionFailed(doc, extractionpkg.ExtractError{Message: "บันทึกผลการอ่านไม่สำเร็จ"}, started)
		}
		return
	}

	if err := settingspkg.CheckPDFLimits(ctx, doc.StoragePath, p.PageCount); err != nil {
		p.markExtractionFailed(doc, asExtractError(err), started)
		return
	}
	settings, err := p.Settings.LoadOCR()
	if err != nil {
		p.markExtractionFailed(doc, extractionpkg.ExtractError{Message: "อ่านค่าตั้งค่า OCR ไม่ได้"}, started)
		return
	}
	extractor, err := p.BuildExtractor(settings)
	if err != nil {
		p.markExtractionFailed(doc, asExtractError(err), started)
		return
	}

	result, err := extractor.Extract(ctx, doc.StoragePath, doc.OriginalFilename)
	if err != nil {
		plan := PlanExtractionFailure(err, doc.ExtractionAttempts, doc.ExtractionLastStatus, p.Now())
		if plan.Retry {
			if mErr := p.Jobs.MarkRetry(&doc, plan); mErr != nil {
				p.Logger.Printf("mark retry %d: %v", id, mErr)
			}
			return
		}
		p.markExtractionFailed(doc, plan.Failure, started)
		return
	}

	if err := p.Jobs.SaveExtraction(&doc, result, started); err != nil {
		p.markExtractionFailed(doc, extractionpkg.ExtractError{Message: "บันทึกผลการอ่านไม่สำเร็จ"}, started)
	}
}

// markExtractionFailed เป็นจุดเดียวที่ตั้งสถานะ FAILED (งานอีเมลแจ้งแอดมินจะต่อที่นี่)
func (p *DocumentProcessor) markExtractionFailed(doc modelpkg.Document, failure extractionpkg.ExtractError, started time.Time) {
	if err := p.Jobs.MarkFailed(&doc, failure, started); err != nil {
		p.Logger.Printf("mark failed %d: %v", doc.ID, err)
	}
}

func asExtractError(err error) extractionpkg.ExtractError {
	var ee *extractionpkg.ExtractError
	if errors.As(err, &ee) {
		return *ee
	}
	return extractionpkg.ExtractError{Message: err.Error()}
}
