package audit

import (
	"fmt"
	"strings"

	modelpkg "document-command-center/backend/internal/model"
)

// auditText renders one audited value. Empty and missing values read "(ว่าง)"
// so a change from nothing is still visible in the log.
func AuditText(value any) string {
	if value == nil {
		return "(ว่าง)"
	}
	text := fmt.Sprint(value)
	if text == "" {
		return "(ว่าง)"
	}
	return text
}

// describeDocumentChanges is the Details of a DOCUMENT_UPDATED row: each
// revised field with its old and new value, and whether the people list changed.
func DescribeDocumentChanges(revisions []modelpkg.DocumentRevision, appointmentsChanged bool) string {
	header := "เจ้าหน้าที่แก้ไขข้อมูลก่อนยืนยัน"
	var parts []string
	for _, revision := range revisions {
		parts = append(parts, fmt.Sprintf("%s: %s → %s", revision.FieldKey, AuditText(revision.OldValue), AuditText(revision.NewValue)))
	}
	if appointmentsChanged {
		parts = append(parts, "รายชื่อผู้เกี่ยวข้องถูกแก้ไข")
	}
	if len(parts) == 0 {
		return header
	}
	return header + ": " + strings.Join(parts, "; ")
}
