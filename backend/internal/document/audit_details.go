package document

import (
	"fmt"
	"time"

	auditpkg "document-command-center/backend/internal/audit"
)

// expiryNoticeDetails is the Details of an EXPIRY_NOTICE_CREATED row.
func ExpiryNoticeDetails(noticeType string, dueAt time.Time) string {
	return fmt.Sprintf("แจ้งเตือน %s ครบกำหนด %s", noticeType, dueAt.In(auditpkg.AuditLocation).Format("2006-01-02"))
}
