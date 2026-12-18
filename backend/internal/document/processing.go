package document

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	configpkg "document-command-center/backend/internal/config"
	extractionpkg "document-command-center/backend/internal/extraction"
	modelpkg "document-command-center/backend/internal/model"
	settingspkg "document-command-center/backend/internal/settings"
	textutilpkg "document-command-center/backend/internal/textutil"
	thaipkg "document-command-center/backend/internal/thai"
)

type DocumentProcessor struct {
	db               *gorm.DB
	Logger           *log.Logger
	Settings         settingspkg.SettingsStore
	Jobs             extractionJobs
	OCRConfig        settingspkg.OCRAPIConfig
	NewExtractor     func(settingspkg.OCRSettings, settingspkg.OCRAPIConfig) (extractionpkg.Extractor, error)
	PageCount        settingspkg.PageCounter
	ImportStructured func(ctx context.Context, path, sourceType string) (WorkerResult, error)
	Now              func() time.Time
	Queue            chan uint
}

type WorkerResult struct {
	Pages []WorkerPage `json:"pages"`
}

type WorkerPage struct {
	PageNo      int          `json:"pageNo"`
	ImageWidth  int          `json:"imageWidth"`
	ImageHeight int          `json:"imageHeight"`
	ImageAngle  float32      `json:"imageAngle"`
	FullText    string       `json:"fullText"`
	Lines       []WorkerLine `json:"lines"`
}

type WorkerLine struct {
	Text        string       `json:"text"`
	Confidence  float32      `json:"confidence"`
	BoundingBox []float64    `json:"boundingBox"`
	Words       []workerWord `json:"words"`
}

type workerWord struct {
	Text        string    `json:"text"`
	Confidence  float32   `json:"confidence"`
	BoundingBox []float64 `json:"boundingBox"`
}

func NewDocumentProcessor(db *gorm.DB, logger *log.Logger, cfg settingspkg.OCRAPIConfig) *DocumentProcessor {
	settings := settingspkg.NewSettingsStore(db)
	p := &DocumentProcessor{
		db:           db,
		Logger:       logger,
		Settings:     settings,
		OCRConfig:    cfg,
		NewExtractor: settingspkg.NewExtractor,
		PageCount:    detectPDFPageCount,
		Now:          time.Now,
		Queue:        make(chan uint, 256),
	}
	p.Jobs = GormExtractionJobs{DB: db, Logger: logger, Settings: settings, timeout: cfg.Timeout}
	p.ImportStructured = p.RunStructuredImport
	return p
}

// buildExtractor reads the effective API key at call time, so a key saved from the web applies without a restart.
func (p *DocumentProcessor) BuildExtractor(settings settingspkg.OCRSettings) (extractionpkg.Extractor, error) {
	cfg := p.OCRConfig
	cfg.APIKey, _ = settingspkg.EffectiveOCRAPIKey(p.Settings, p.OCRConfig)
	return p.NewExtractor(settings, cfg)
}

func (p *DocumentProcessor) RunStructuredImport(ctx context.Context, documentPath, sourceType string) (WorkerResult, error) {
	tempDir, err := os.MkdirTemp("", "docflow-import-")
	if err != nil {
		return WorkerResult{}, fmt.Errorf("สร้างพื้นที่นำเข้าข้อมูล: %w", err)
	}
	defer os.RemoveAll(tempDir)
	outputJSON := filepath.Join(tempDir, "import.json")
	ocrScript := configpkg.Getenv("OCR_SCRIPT", filepath.Join("scripts", "ocr_worker.py"))
	pythonBin := configpkg.Getenv("OCR_PYTHON", "python")
	args := []string{ocrScript, "--input-file", documentPath, "--source-type", strings.ToLower(sourceType), "--output-json", outputJSON}
	command := exec.CommandContext(ctx, pythonBin, args...)
	command.Env = append(os.Environ(), "PYTHONUTF8=1")
	if output, err := command.CombinedOutput(); err != nil {
		// traceback มี path ของเซิร์ฟเวอร์ จึงเก็บไว้ใน log เท่านั้น ผู้ใช้เห็นแค่ข้อความที่ worker ตั้งใจส่งให้
		if p.Logger != nil {
			p.Logger.Printf("structured import %s failed: %v: %s", sourceType, err, strings.TrimSpace(string(output)))
		}
		return WorkerResult{}, fmt.Errorf("นำเข้าข้อมูลจาก %s: %s", sourceType, structuredImportUserError(string(output)))
	}
	contents, err := os.ReadFile(outputJSON)
	if err != nil {
		return WorkerResult{}, fmt.Errorf("อ่านผลลัพธ์การนำเข้าข้อมูล: %w", err)
	}
	var result WorkerResult
	if err := json.Unmarshal(contents, &result); err != nil {
		return WorkerResult{}, fmt.Errorf("แปลงผลลัพธ์การนำเข้าข้อมูล: %w", err)
	}
	if len(result.Pages) == 0 {
		return WorkerResult{}, errors.New("ไม่พบข้อมูลในไฟล์นำเข้า")
	}
	return result, nil
}

const structuredImportErrorPrefix = "DOCFLOW_IMPORT_ERROR: "

// structuredImportUserError ดึงข้อความสำหรับผู้ใช้จาก output ของ ocr_worker.py
// ถ้าไม่มีข้อความนั้น (เช่น python ล้มก่อนเริ่ม) ใช้ข้อความกลางแทน ไม่ส่ง output ดิบออกไป
func structuredImportUserError(output string) string {
	lines := strings.Split(output, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		if message, ok := strings.CutPrefix(strings.TrimSpace(lines[index]), structuredImportErrorPrefix); ok && strings.TrimSpace(message) != "" {
			return strings.TrimSpace(message)
		}
	}
	return "ตัวอ่านไฟล์ทำงานไม่สำเร็จ"
}

func ExtractCommandMetadata(pages []WorkerPage, fullText string) extractionpkg.CommandMetadata {
	metadata := extractionpkg.CommandMetadata{}
	metadata.OrderType = inferOrderType(fullText)
	orderNo := findOrderNo(fullText)
	metadata.OrderNo = orderNo
	metadata.OrderYearBE = findOrderYear(orderNo)
	metadata.Title = extractCommandTitle(pages, fullText)
	metadata.Responsibilities = extractAfterLabel(fullText, "หน้าที่รับผิดชอบ")
	metadata.AdditionalRefs = extractAfterLabel(fullText, "การอ้างอิงประกาศเพิ่มเติม")
	metadata.Signer = extractSigner(fullText)
	metadata.SignerPosition = extractSignerPosition(fullText)
	metadata.IssuedDate = findDateAfterLabels(fullText, "วันที่ออกคำสั่ง", "ลงวันที่", "วันที่")
	if metadata.IssuedDate == nil {
		// คำสั่งส่วนใหญ่มีวันที่เดียวคือวันที่ออกคำสั่ง จึงใช้วันที่แรกในข้อความได้เฉพาะช่องนี้
		metadata.IssuedDate = thaipkg.ParseThaiDate(fullText)
	}
	metadata.EffectiveDate = findDateAfterLabels(fullText, "วันที่เริ่มมีผล", "มีผลตั้งแต่")
	metadata.ExpiryDate = findDateAfterLabels(fullText, "วันหมดอายุ", "วาระการดำรงตำแหน่ง", "หมดวาระ")
	if metadata.EffectiveDate == nil {
		metadata.EffectiveDate = metadata.IssuedDate
	}

	fieldSpecs := []struct {
		key, label, fieldType string
		value                 string
		confidence            float32
		page                  int
	}{
		{"order_type", "ประเภทเอกสาร", "text", metadata.OrderType, confidenceFor(metadata.OrderType), findPage(pages, metadata.OrderType)},
		{"order_no", "เลขที่คำสั่ง", "text", metadata.OrderNo, confidenceFor(metadata.OrderNo), findPage(pages, metadata.OrderNo)},
		{"order_year_be", "ปีที่ออกคำสั่ง (พ.ศ.)", "number", strconv.Itoa(metadata.OrderYearBE), confidenceFor(strconv.Itoa(metadata.OrderYearBE)), findPage(pages, strconv.Itoa(metadata.OrderYearBE))},
		{"committee_name", "ชื่อเรื่อง/ชื่อคณะกรรมการ", "text", metadata.Title, confidenceFor(metadata.Title), findPage(pages, metadata.Title)},
		{"issued_date", "วันที่ออกคำสั่ง", "date", textutilpkg.FormatDate(metadata.IssuedDate), confidenceFor(textutilpkg.FormatDate(metadata.IssuedDate)), findPage(pages, textutilpkg.FormatDate(metadata.IssuedDate))},
		{"effective_date", "วันที่เริ่มมีผล", "date", textutilpkg.FormatDate(metadata.EffectiveDate), confidenceFor(textutilpkg.FormatDate(metadata.EffectiveDate)), findPage(pages, textutilpkg.FormatDate(metadata.EffectiveDate))},
		{"expiry_date", "วันหมดอายุ/วาระการดำรงตำแหน่ง", "date", textutilpkg.FormatDate(metadata.ExpiryDate), confidenceFor(textutilpkg.FormatDate(metadata.ExpiryDate)), findPage(pages, textutilpkg.FormatDate(metadata.ExpiryDate))},
		{"signer_name", "ชื่อผู้ลงนาม", "text", metadata.Signer, confidenceFor(metadata.Signer), findPage(pages, metadata.Signer)},
		{"signer_position", "ตำแหน่งผู้ลงนาม", "text", metadata.SignerPosition, confidenceFor(metadata.SignerPosition), findPage(pages, metadata.SignerPosition)},
		{"responsibilities", "หน้าที่รับผิดชอบ", "text", metadata.Responsibilities, confidenceFor(metadata.Responsibilities), findPage(pages, metadata.Responsibilities)},
		{"additional_references", "การอ้างอิงประกาศเพิ่มเติม", "text", metadata.AdditionalRefs, confidenceFor(metadata.AdditionalRefs), findPage(pages, metadata.AdditionalRefs)},
	}
	for _, spec := range fieldSpecs {
		bbox := findLineBoundingBox(pages, spec.value)
		metadata.Fields = append(metadata.Fields, modelpkg.ExtractedField{DocumentID: 0, FieldKey: spec.key, FieldLabel: spec.label, FieldType: spec.fieldType, Value: spec.value, SourceText: spec.value, Confidence: spec.confidence, PageNo: spec.page, BoundingBoxJSON: bbox, Verified: false})
		if spec.confidence < 0.90 {
			metadata.LowConfidence = true
		}
	}
	for _, page := range pages {
		department := ""
		departmentResponsibilities := ""
		for _, row := range groupOCRRows(page) {
			rowText := strings.Join(cellTexts(row), " ")
			if name, ok := parseRowDepartmentHeader(row, rowText); ok {
				department = name
				departmentResponsibilities = ""
				continue
			}
			if duty := extractDepartmentResponsibility(rowText); duty != "" {
				departmentResponsibilities = duty
				continue
			}
			appointment, ok := parseAppointmentRow(row)
			if !ok {
				continue
			}
			appointment.PageNo = page.PageNo
			appointment.Department = department
			appointment.Responsibilities = departmentResponsibilities
			metadata.Appointments = append(metadata.Appointments, appointment)
			if appointment.Confidence < 0.90 {
				metadata.LowConfidence = true
			}
		}
	}
	for index := range metadata.Fields {
		metadata.Fields[index].DocumentID = 0
	}
	for index := range metadata.Appointments {
		metadata.Appointments[index].DocumentID = 0
	}
	return metadata
}

// ocrCell is an OCR line with its position retained. one-ocr emits line boxes
// as [x, y, width, height], which lets us reconstruct table rows before
// interpreting names and roles.
type ocrCell struct {
	text       string
	confidence float32
	x, y       float64
	width      float64
	height     float64
	// tabular คือเซลล์ที่มาจากแถว CSV/XLSX ซึ่ง ocr_worker.py คั่นคอลัมน์ด้วย tab
	tabular bool
}

func groupOCRRows(page WorkerPage) [][]ocrCell {
	cells := make([]ocrCell, 0, len(page.Lines))
	for index, line := range page.Lines {
		text := strings.TrimSpace(line.Text)
		if text == "" {
			continue
		}
		cell := ocrCell{text: text, confidence: line.Confidence}
		if len(line.BoundingBox) >= 4 {
			cell.x, cell.y, cell.width, cell.height = line.BoundingBox[0], line.BoundingBox[1], line.BoundingBox[2], line.BoundingBox[3]
		} else {
			// Imported structured text may not have coordinates. Keep every line
			// separate so unrelated lines are never merged into one appointment.
			cell.x, cell.y, cell.width, cell.height = 0, float64(index)*1000, 0, 1
			if strings.Contains(text, "\t") {
				// แถวตารางจาก CSV/XLSX: แยกคอลัมน์เป็นเซลล์ในแถวเดียวกัน เรียงตามลำดับคอลัมน์
				for column, value := range strings.Split(text, "\t") {
					if value = strings.TrimSpace(value); value != "" {
						cells = append(cells, ocrCell{text: value, confidence: line.Confidence, x: float64(column), y: cell.y, height: 1, tabular: true})
					}
				}
				continue
			}
		}
		cells = append(cells, cell)
	}
	sort.SliceStable(cells, func(i, j int) bool {
		if cells[i].y == cells[j].y {
			return cells[i].x < cells[j].x
		}
		return cells[i].y < cells[j].y
	})
	rows := make([][]ocrCell, 0)
	for _, cell := range cells {
		placed := false
		for index := range rows {
			row := rows[index]
			rowY := row[0].y
			// Keep the same fixed row tolerance as sample-code. The two test
			// PDFs put the index, name/position, and role in separate OCR boxes
			// whose top edges are commonly 10-18px apart.
			if math.Abs(cell.y-rowY) <= 18.0 {
				rows[index] = append(row, cell)
				placed = true
				break
			}
		}
		if !placed {
			rows = append(rows, []ocrCell{cell})
		}
	}
	for index := range rows {
		sort.SliceStable(rows[index], func(i, j int) bool { return rows[index][i].x < rows[index][j].x })
	}
	return rows
}

func parseAppointmentRow(row []ocrCell) (modelpkg.Appointment, bool) {
	if len(row) == 0 {
		return modelpkg.Appointment{}, false
	}
	if row[0].tabular {
		return parseTabularAppointmentRow(row)
	}
	joined := strings.Join(cellTexts(row), " ")
	normalized := thaipkg.ReplaceThaiDigits(strings.TrimSpace(joined))
	if !regexp.MustCompile(`^\s*\d+\.\d+(?:[.)])?\s*`).MatchString(normalized) {
		return modelpkg.Appointment{}, false
	}
	role := appointmentRole(normalized)
	hasRole := role != ""
	if role == "" {
		// sample-code keeps an indexed member even when the rightmost role
		// column is missed by OCR, then asks the reviewer to verify it.
		role = "กรรมการ"
	}
	roleIndex := strings.Index(normalized, roleMarker(normalized, role))
	beforeRole := normalized
	if hasRole && roleIndex >= 0 {
		beforeRole = strings.TrimSpace(normalized[:roleIndex])
	}
	beforeRole = regexp.MustCompile(`^\s*\d+\.\d+(?:[.)])?\s*`).ReplaceAllString(beforeRole, "")
	name := choosePersonName(row, beforeRole)
	if name == "" || onlyAppointmentNumber(name) || len([]rune(name)) < 3 {
		return modelpkg.Appointment{}, false
	}
	confidence := float32(1)
	for _, cell := range row {
		confidence = textutilpkg.MinConfidence(confidence, cell.confidence)
	}
	box := combinedBoundingBox(row)
	return modelpkg.Appointment{FullName: name, Position: choosePersonPosition(row, name), CommitteeRole: role, Confidence: confidence, BoundingBoxJSON: box, NameMatchMethod: "UNMATCHED"}, true
}

var tabularIndexPattern = regexp.MustCompile(`^\d+(?:\.\d+)*[.)]?$`)

// parseTabularAppointmentRow อ่านแถว CSV/XLSX ที่มีคอลัมน์ ลำดับ | ชื่อ | ตำแหน่ง | บทบาท
// ลำดับเป็นเลขจำนวนเต็มได้ (1, 2, 3) เพราะคอลัมน์แยกกันชัดเจน ไม่ปนกับย่อหน้าเนื้อความแบบ OCR
func parseTabularAppointmentRow(row []ocrCell) (modelpkg.Appointment, bool) {
	if len(row) < 2 || !tabularIndexPattern.MatchString(thaipkg.ReplaceThaiDigits(row[0].text)) {
		return modelpkg.Appointment{}, false
	}
	role := ""
	values := make([]string, 0, len(row)-1)
	nextColumn := row[0].x + 1
	for _, cell := range row[1:] {
		// groupOCRRows ทิ้งเซลล์ว่างแต่เก็บเลขคอลัมน์ไว้ใน x จึงเติมช่องว่างกลับ
		// ไม่ให้ตำแหน่งเลื่อนไปอยู่ในช่องชื่อเมื่อคอลัมน์ชื่อว่าง
		for ; nextColumn < cell.x; nextColumn++ {
			values = append(values, "")
		}
		nextColumn = cell.x + 1
		if role == "" {
			if bare := tabularRole(cell.text); bare != "" {
				role = bare
				continue
			}
		}
		values = append(values, cell.text)
	}
	// คอลัมน์เรียงตามแบบฟอร์มนำเข้า: ชื่อมาก่อนตำแหน่ง ไม่เดาจากคำนำหน้า เพราะ "อาจารย์" เป็นได้ทั้งคำนำหน้าและตำแหน่ง
	name, position := "", ""
	if len(values) > 0 {
		name = values[0]
	}
	if len(values) > 1 {
		position = values[1]
	}
	if name == "" {
		// คอลัมน์ชื่อว่างแต่มีตำแหน่ง คือแต่งตั้งโดยตำแหน่ง เก็บเป็นแถวบทบาทล้วนเหมือนแถวที่ผู้ตรวจเพิ่มเอง
		if position == "" || onlyAppointmentNumber(position) {
			return modelpkg.Appointment{}, false
		}
	} else if len([]rune(name)) < 3 || onlyAppointmentNumber(name) {
		return modelpkg.Appointment{}, false
	}
	if role == "" {
		// เหมือนแถวจาก OCR: ไม่มีคอลัมน์บทบาทก็เก็บไว้เป็นกรรมการ แล้วให้ผู้ตรวจยืนยัน
		role = "กรรมการ"
	}
	confidence := float32(1)
	for _, cell := range row {
		confidence = textutilpkg.MinConfidence(confidence, cell.confidence)
	}
	return modelpkg.Appointment{FullName: name, Position: position, CommitteeRole: role, Confidence: confidence, BoundingBoxJSON: combinedBoundingBox(row), NameMatchMethod: "UNMATCHED"}, true
}

// tabularRole คืนบทบาทเมื่อทั้งเซลล์เป็นคำบทบาท จะมีคำว่า "เป็น" นำหน้าหรือไม่ก็ได้
func tabularRole(text string) string {
	text = strings.TrimPrefix(strings.TrimSpace(text), "เป็น")
	for _, role := range appointmentRoles() {
		if bare := strings.TrimPrefix(role, "เป็น"); text == bare {
			return bare
		}
	}
	return ""
}

// tabularSectionIndexPattern คือลำดับของหัวกลุ่มในตาราง ซึ่งเป็นเลขจำนวนเต็มล้วน
var tabularSectionIndexPattern = regexp.MustCompile(`^\d+$`)

// parseRowDepartmentHeader ใช้กฎของ parseDepartmentHeader กับทุกแถว และกับแถวตาราง CSV/XLSX/DOCX
// ที่มีแค่ ลำดับ | หัวกลุ่ม (เช่น 1 | คณะกรรมการอำนวยการ) ซึ่งลำดับไม่มีจุด แถวนี้ต้องเป็นหัวฝ่าย ไม่ใช่รายชื่อคน
func parseRowDepartmentHeader(row []ocrCell, rowText string) (string, bool) {
	if name, ok := parseDepartmentHeader(rowText); ok {
		return name, true
	}
	if len(row) != 2 || !row[0].tabular {
		return "", false
	}
	index := strings.TrimRight(thaipkg.ReplaceThaiDigits(strings.TrimSpace(row[0].text)), ".)")
	if !tabularSectionIndexPattern.MatchString(index) {
		return "", false
	}
	return parseDepartmentHeader(index + ". " + row[1].text)
}

func parseDepartmentHeader(text string) (string, bool) {
	text = strings.TrimSpace(thaipkg.ReplaceThaiDigits(text))
	match := regexp.MustCompile(`^\s*\d+\.\s*(คณะกรรมการ|คณะทำงาน|ฝ่าย|งาน|ส่วน|หมวด)\s*(.*)$`).FindStringSubmatch(text)
	if len(match) != 3 {
		return "", false
	}
	return strings.TrimSpace(match[1] + " " + match[2]), true
}

func extractDepartmentResponsibility(text string) string {
	text = strings.TrimSpace(text)
	for _, label := range []string{"ภาระหน้าที่", "หน้าที่รับผิดชอบ", "มีหน้าที่รับผิดชอบ", "มีหน้าที่"} {
		if index := strings.Index(text, label); index >= 0 {
			value := strings.TrimSpace(strings.Trim(text[index+len(label):], " :-"))
			if value != "" {
				return value
			}
		}
	}
	return ""
}

func cellTexts(row []ocrCell) []string {
	texts := make([]string, 0, len(row))
	for _, cell := range row {
		texts = append(texts, cell.text)
	}
	return texts
}

func choosePersonName(row []ocrCell, beforeRole string) string {
	for _, cell := range row {
		candidate := cleanAppointmentName(cell.text)
		if hasThaiPersonPrefix(candidate) {
			return candidate
		}
	}
	return cleanAppointmentName(beforeRole)
}

func choosePersonPosition(row []ocrCell, name string) string {
	for _, cell := range row {
		candidate := cleanAppointmentName(cell.text)
		if candidate != "" && candidate != name && !hasThaiPersonPrefix(candidate) && appointmentRole(cell.text) == "" && !strings.Contains(candidate, "หน้าที่") {
			return candidate
		}
	}
	return ""
}

func hasThaiPersonPrefix(text string) bool {
	text = strings.TrimSpace(text)
	for _, prefix := range []string{"นาย", "นางสาว", "นาง", "ดร.", "รศ.", "ผศ.", "ศ.", "อาจารย์"} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func combinedBoundingBox(row []ocrCell) string {
	if len(row) == 0 {
		return "[]"
	}
	left, top := row[0].x, row[0].y
	right, bottom := row[0].x+row[0].width, row[0].y+row[0].height
	for _, cell := range row[1:] {
		left, top = math.Min(left, cell.x), math.Min(top, cell.y)
		right, bottom = math.Max(right, cell.x+cell.width), math.Max(bottom, cell.y+cell.height)
	}
	box, _ := json.Marshal([]float64{left, top, right - left, bottom - top})
	return string(box)
}

func findLineBoundingBox(pages []WorkerPage, value string) string {
	value = normalizeOCRSearchText(value)
	if value == "" {
		return "[]"
	}
	for _, page := range pages {
		for _, line := range page.Lines {
			text := normalizeOCRSearchText(line.Text)
			if strings.Contains(text, value) || strings.Contains(value, text) {
				bbox, err := json.Marshal(line.BoundingBox)
				if err == nil {
					return string(bbox)
				}
			}
		}
	}
	return "[]"
}

func normalizeOCRSearchText(value string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
}

func confidenceFor(value string) float32 {
	if strings.TrimSpace(value) == "" || value == "0" {
		return 0
	}
	return 0.94
}

func inferOrderType(text string) string {
	for _, candidate := range []string{"คำสั่ง", "ประกาศ", "ระเบียบ", "บันทึกข้อความ"} {
		if strings.Contains(text, candidate) {
			return candidate
		}
	}
	return "เอกสารคำสั่ง"
}

func averageOCRConfidence(pages []WorkerPage) float32 {
	var total float32
	count := 0
	for _, page := range pages {
		for _, line := range page.Lines {
			total += line.Confidence
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return total / float32(count)
}

func appointmentRole(text string) string {
	for _, role := range appointmentRoles() {
		if strings.Contains(text, role) {
			return strings.TrimPrefix(role, "เป็น")
		}
	}
	return ""
}

func appointmentRoles() []string {
	return []string{"เป็นกรรมการและผู้ช่วยเลขานุการ", "เป็นกรรมการและเลขานุการ", "เป็นรองประธานกรรมการ", "เป็นประธานกรรมการ", "เป็นผู้ช่วยเลขานุการ", "เป็นเลขานุการ", "เป็นกรรมการ", "เป็นที่ปรึกษา", "เป็นเหรัญญิก"}
}

func roleMarker(text, role string) string {
	marker := "เป็น" + role
	if strings.Contains(text, marker) {
		return marker
	}
	return role
}

func cleanAppointmentName(text string) string {
	text = thaipkg.ReplaceThaiDigits(text)
	name := regexp.MustCompile(`^\s*\d+(?:\.\d+)*[.)]?\s*`).ReplaceAllString(strings.TrimSpace(text), "")
	name = strings.Trim(name, " -:.")
	if appointmentRole(name) != "" || strings.Contains(name, "หน้าที่รับผิดชอบ") || strings.HasPrefix(name, "/") {
		return ""
	}
	return name
}

func onlyAppointmentNumber(text string) bool {
	return regexp.MustCompile(`^\d+(?:\.\d+)*$`).MatchString(strings.TrimSpace(thaipkg.ReplaceThaiDigits(text)))
}

func findOrderNo(text string) string {
	text = thaipkg.ReplaceThaiDigits(text)
	re := regexp.MustCompile(`(?i)(?:เลขที่คำสั่ง|ที่)\s*([\pL\pN./\-\s]{1,30}\d+\s*/\s*(?:25|20)\d{2})`)
	match := re.FindStringSubmatch(text)
	if len(match) < 2 {
		return ""
	}
	return strings.Join(strings.Fields(strings.Trim(match[1], " .")), " ")
}

func findOrderYear(orderNo string) int {
	orderNo = thaipkg.ReplaceThaiDigits(orderNo)
	re := regexp.MustCompile(`(?:25|20)\d{2}`)
	year, _ := strconv.Atoi(re.FindString(orderNo))
	return year
}

func extractAfterLabel(text, label string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "\t") {
			if value := tabularValueAfterLabel(line, label); value != "" {
				return value
			}
			continue
		}
		if index := strings.Index(line, label); index >= 0 {
			value := strings.TrimSpace(strings.Trim(line[index+len(label):], " :-"))
			if value != "" {
				return value
			}
		}
	}
	return ""
}

// tabularValueAfterLabel อ่านค่าจากแถวตาราง: ค่าในเซลล์เดียวกับ label หรือเซลล์ถัดไป
// เมื่อแถวมีแค่สองเซลล์ (ป้ายกับค่า) แถวหัวตารางอย่าง ลำดับ | ชื่อ | ตำแหน่ง | บทบาท จึงไม่ถูกอ่านเป็นค่า
func tabularValueAfterLabel(line, label string) string {
	cells := make([]string, 0)
	for _, cell := range strings.Split(line, "\t") {
		if cell = strings.TrimSpace(cell); cell != "" {
			cells = append(cells, cell)
		}
	}
	for index, cell := range cells {
		position := strings.Index(cell, label)
		if position < 0 {
			continue
		}
		if value := strings.TrimSpace(strings.Trim(cell[position+len(label):], " :-")); value != "" {
			return value
		}
		if len(cells) == 2 && index == 0 {
			return cells[1]
		}
	}
	return ""
}

func extractCommandTitle(pages []WorkerPage, fallbackText string) string {
	lines := make([]string, 0)
	if len(pages) > 0 {
		lines = strings.Split(pages[0].FullText, "\n")
	} else {
		lines = strings.Split(fallbackText, "\n")
	}
	collecting := false
	parts := make([]string, 0, 3)
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		// แถวตารางจาก CSV/XLSX: บรรทัดเรื่องอาจอยู่ในเซลล์ แต่แถวตารางถัดไปไม่ใช่ส่วนของชื่อเรื่อง
		tabular := strings.Contains(line, "\t")
		if tabular {
			if collecting {
				break
			}
			line = strings.Join(strings.Fields(line), " ")
		}
		if !collecting {
			if index := strings.Index(line, "เรื่อง"); index >= 0 {
				line = strings.TrimSpace(strings.Trim(line[index+len("เรื่อง"):], " :-"))
				collecting = true
			} else {
				continue
			}
		}
		if line == "" {
			continue
		}
		if len(parts) > 0 && isCommandBodyMarker(line) {
			break
		}
		parts = append(parts, line)
		if len(parts) >= 4 {
			break
		}
	}
	return strings.Join(parts, " ")
}

func isCommandBodyMarker(line string) bool {
	line = thaipkg.ReplaceThaiDigits(strings.TrimSpace(line))
	if regexp.MustCompile(`^\d+\.\d+`).MatchString(line) {
		return true
	}
	for _, marker := range []string{"เพื่อให้", "เนื่องด้วย", "ด้วย", "อาศัยอำนาจ", "จึงแต่งตั้ง", "1.", "1)"} {
		if strings.HasPrefix(line, marker) {
			return true
		}
	}
	return false
}

func extractSigner(text string) string {
	for _, label := range []string{"ลงชื่อ", "ผู้ลงนาม", "ลงนาม"} {
		if value := extractAfterLabel(text, label); value != "" {
			return value
		}
	}
	return ""
}

func extractSignerPosition(text string) string {
	for _, label := range []string{"ตำแหน่งผู้ลงนาม", "ตำแหน่ง", "ในตำแหน่ง"} {
		if value := extractAfterLabel(text, label); value != "" {
			return value
		}
	}
	return ""
}

func findDateAfterLabels(text string, labels ...string) *time.Time {
	for _, line := range strings.Split(text, "\n") {
		for _, label := range labels {
			if strings.Contains(line, label) {
				if parsed := thaipkg.ParseThaiDate(line); parsed != nil {
					return parsed
				}
			}
		}
	}
	return nil
}

func findPage(pages []WorkerPage, value string) int {
	if strings.TrimSpace(value) == "" {
		return 0
	}
	for _, page := range pages {
		if strings.Contains(page.FullText, value) {
			return page.PageNo
		}
	}
	return 1
}

func detectPDFPageCount(ctx context.Context, path string) int {
	output, err := exec.CommandContext(ctx, configpkg.Getenv("PDFINFO_BIN", "pdfinfo"), path).Output()
	if err != nil {
		return 0
	}
	match := regexp.MustCompile(`(?m)^Pages:\s+(\d+)`).FindSubmatch(output)
	if len(match) != 2 {
		return 0
	}
	count, _ := strconv.Atoi(string(match[1]))
	return count
}
