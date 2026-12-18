package document

import (
	"strings"

	modelpkg "document-command-center/backend/internal/model"
)

// carryExtraDuties ใส่หน้าที่ที่ผู้ตรวจเขียนเพิ่มไว้กลับให้แถวใหม่ของฝ่ายชื่อเดียวกัน (ใช้ตอนสแกนเอกสารใหม่)
func CarryExtraDuties(previous, fresh []modelpkg.Appointment) {
	extras := map[string]string{}
	for _, row := range previous {
		if key := strings.TrimSpace(row.Department); strings.TrimSpace(row.ExtraDuties) != "" && extras[key] == "" {
			extras[key] = row.ExtraDuties
		}
	}
	for i := range fresh {
		if extra, ok := extras[strings.TrimSpace(fresh[i].Department)]; ok && strings.TrimSpace(fresh[i].ExtraDuties) == "" {
			fresh[i].ExtraDuties = extra
		}
	}
}
