package usersync

import "fmt"

// syncRunAuditDetails is the Details of a DIRECTORY_SYNCED row.
func SyncRunAuditDetails(result UserSyncResult, err error) string {
	if err != nil {
		return "สถานะ: ล้มเหลว; " + err.Error()
	}
	return fmt.Sprintf("สถานะ: สำเร็จ; ดึงมา %d, เพิ่ม %d, แก้ไข %d, ไม่เปลี่ยน %d", result.Fetched, result.Created, result.Updated, result.Unchanged)
}
